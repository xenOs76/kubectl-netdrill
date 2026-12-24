package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"
	"github.com/xenos76/kubectl-netdrill/internal/image"
	"github.com/xenos76/kubectl-netdrill/internal/k8s"
	mcpsrv "github.com/xenos76/kubectl-netdrill/internal/mcp"
)

const mcpImageRefreshTTL = 10 * time.Minute

var (
	mcpOwner               string
	mcpExecTimeout         time.Duration
	mcpMaxOutputBytes      int64
	mcpInsecureAllowAnyPod bool
	mcpMirrorExecToLogs    bool
	mcpResolveImage        bool

	// runMCP starts the MCP server; overridable in tests.
	runMCP = mcpsrv.Run
	// resolveLatestImage resolves :latest tags; overridable in tests.
	resolveLatestImage = image.ResolveIfLatest
)

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Run Model Context Protocol server for AI agents",
	Long: `Start an MCP server over stdin/stdout that exposes kubectl-netdrill operations
to AI clients. Use --owner to bind create/delete/exec to pods you own.`,
	RunE: func(cmd *cobra.Command, _ []string) error {
		ctx := cmd.Context()

		pullPolicy, err := validateImagePullPolicy(ImagePullPolicy)
		if err != nil {
			return err
		}

		client, restConfig, err := k8s.ClientProvider(ConfigFlags)
		if err != nil {
			return fmt.Errorf("getting client: %w", err)
		}

		namespace, _, err := ConfigFlags.ToRawKubeConfigLoader().Namespace()
		if err != nil {
			return fmt.Errorf("getting namespace: %w", err)
		}

		owner := mcpOwner
		if owner == "" {
			owner = os.Getenv("USER")
		}

		if owner == "" {
			return errors.New("--owner is required when USER is unset")
		}

		podImage := Image
		resolvedTag := Image

		if mcpResolveImage {
			resolveCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()

			resolved, err := resolveLatestImage(resolveCtx, Image, nil)
			if err != nil {
				slog.Warn("netdrill image resolution failed; using configured image",
					"image", Image, "err", err)
			} else if resolved != Image {
				slog.Info("resolved netdrill image", "from", Image, "to", resolved)
				podImage = resolved
				resolvedTag = resolved
			}
		}

		if VerifyImage {
			verifyCtx, cancel := context.WithTimeout(ctx, verifyTimeout)
			defer cancel()

			res, err := verifyImageFn(verifyCtx, image.VerifyOptions{
				Image:      podImage,
				PublicKey:  CosignKey,
				Identity:   CosignIdentity,
				OIDCIssuer: CosignOIDCIssuer,
			})
			if err != nil {
				return fmt.Errorf("cosign verification failed for %s (use --verify=false to skip): %w", podImage, err)
			}

			if res.Status == image.VerifyStatusSkippedMissing {
				slog.Warn("image has no cosign signatures; skipping verification", "image", podImage)
			} else {
				slog.Info("verified cosign signature", "image", podImage, "digest", res.Digest)
				podImage = res.ResolvedRef
			}
		}

		resolver := newMCPImageResolver(Image, resolvedTag, podImage, mcpResolveImage, VerifyImage, image.VerifyOptions{
			PublicKey:  CosignKey,
			Identity:   CosignIdentity,
			OIDCIssuer: CosignOIDCIssuer,
		})

		deps := &mcpsrv.Deps{
			Client: client,
			Config: restConfig,
			Cfg: mcpsrv.Config{
				Image:               podImage,
				ImagePullPolicy:     pullPolicy,
				DefaultNamespace:    namespace,
				Owner:               owner,
				ExecTimeout:         mcpExecTimeout,
				MaxOutputBytes:      mcpMaxOutputBytes,
				InsecureAllowAnyPod: mcpInsecureAllowAnyPod,
				MirrorExecToLogs:    mcpMirrorExecToLogs,
			},
			Guard: mcpsrv.Guard{
				Owner:       owner,
				AllowAnyPod: mcpInsecureAllowAnyPod,
				MaxOutput:   mcpMaxOutputBytes,
			},
			ResolveImage: resolver.Resolve,
		}

		return runMCP(ctx, Version, deps)
	},
}

// mcpImageResolver caches the resolved (and optionally Cosign-verified) image
// for a TTL so long-lived MCP server processes pick up new :latest releases.
type mcpImageResolver struct {
	mu              chan struct{}
	cachedImage     atomic.Pointer[string]
	configuredImage string
	resolvedTag     string
	currentImage    string
	resolveEnabled  bool
	verifyEnabled   bool
	verifyOpts      image.VerifyOptions
	ttl             time.Duration
	expiresAt       time.Time
	now             func() time.Time
	resolveLatest   func(context.Context, string, *image.RegistryClient) (string, error)
	verify          func(context.Context, image.VerifyOptions) (*image.VerifyResult, error)
}

func newMCPImageResolver(
	configuredImage, resolvedTag, currentImage string,
	resolveEnabled, verifyEnabled bool,
	verifyOpts image.VerifyOptions,
) *mcpImageResolver {
	now := time.Now

	r := &mcpImageResolver{
		mu:              make(chan struct{}, 1),
		configuredImage: configuredImage,
		resolvedTag:     resolvedTag,
		currentImage:    currentImage,
		resolveEnabled:  resolveEnabled,
		verifyEnabled:   verifyEnabled,
		verifyOpts:      verifyOpts,
		ttl:             mcpImageRefreshTTL,
		expiresAt:       now().Add(mcpImageRefreshTTL),
		now:             now,
		resolveLatest:   resolveLatestImage,
		verify:          verifyImageFn,
	}
	r.cachedImage.Store(&currentImage)

	return r
}

// Resolve returns the cached image, refreshing from the registry when the TTL
// has expired and falling back to the last known good image on error.
func (r *mcpImageResolver) Resolve(ctx context.Context) string {
	if !r.resolveEnabled || !image.NeedsLatestResolution(r.configuredImage) {
		return r.currentImage
	}

	if ctx.Err() != nil {
		return r.cached()
	}

	select {
	case r.mu <- struct{}{}:
		defer func() { <-r.mu }()
	case <-ctx.Done():
		return r.cached()
	}

	if r.now().Before(r.expiresAt) {
		return r.currentImage
	}

	refreshCtx := context.WithoutCancel(ctx)

	resolveCtx, cancel := context.WithTimeout(refreshCtx, 10*time.Second)
	defer cancel()

	resolved, err := r.resolveLatest(resolveCtx, r.configuredImage, nil)
	if err != nil {
		slog.Warn("netdrill image refresh failed; keeping last known good image",
			"image", r.currentImage, "err", err)
		r.expiresAt = r.now().Add(r.ttl)

		return r.currentImage
	}

	if resolved == r.resolvedTag && (!r.verifyEnabled || strings.Contains(r.currentImage, "@sha256:")) {
		r.expiresAt = r.now().Add(r.ttl)

		return r.currentImage
	}

	nextImage := resolved

	if r.verifyEnabled {
		verifiedImage, ok := r.verifyRefreshCandidate(refreshCtx, resolved)
		if !ok {
			r.expiresAt = r.now().Add(r.ttl)

			return r.currentImage
		}

		nextImage = verifiedImage
	}

	slog.Info("refreshed netdrill image", "from", r.currentImage, "to", nextImage)
	r.resolvedTag = resolved
	r.currentImage = nextImage
	r.cachedImage.Store(&nextImage)
	r.expiresAt = r.now().Add(r.ttl)

	return r.currentImage
}

func (r *mcpImageResolver) cached() string {
	if cached := r.cachedImage.Load(); cached != nil {
		return *cached
	}

	return r.currentImage
}

func (r *mcpImageResolver) verifyRefreshCandidate(ctx context.Context, candidate string) (string, bool) {
	verifyCtx, vCancel := context.WithTimeout(ctx, verifyTimeout)
	defer vCancel()

	opts := r.verifyOpts
	opts.Image = candidate

	res, err := r.verify(verifyCtx, opts)
	if err != nil {
		slog.Warn("cosign verification failed on image refresh; keeping last known good image",
			"candidate", candidate, "fallback", r.currentImage, "err", err)

		return "", false
	}

	if res.Status != image.VerifyStatusSkippedMissing {
		slog.Info("verified cosign signature on refresh", "image", candidate, "digest", res.Digest)

		return res.ResolvedRef, true
	}

	slog.Warn("candidate image has no cosign signatures; refusing unsigned refresh",
		"candidate", candidate, "image", r.currentImage)

	return "", false
}

func init() {
	rootCmd.AddCommand(mcpCmd)

	mcpCmd.Flags().StringVar(&mcpOwner, "owner", "",
		"Owner identity stamped on created pods (default: $USER)")
	mcpCmd.Flags().DurationVar(&mcpExecTimeout, "exec-timeout", 120*time.Second,
		"Timeout for netdrill_pod_exec and netdrill_debug_exec")
	mcpCmd.Flags().Int64Var(&mcpMaxOutputBytes, "max-output-bytes", 1<<20,
		"Maximum combined stdout+stderr bytes per exec")
	mcpCmd.Flags().BoolVar(&mcpInsecureAllowAnyPod, "insecure-allow-any-pod", false,
		"Skip managed/owner label checks (dangerous)")
	mcpCmd.Flags().BoolVar(&mcpMirrorExecToLogs, "mirror-exec-to-logs", false,
		"Mirror exec argv and captured stdout/stderr into container logs (visible to anyone with pods/log)")
	mcpCmd.Flags().BoolVar(&mcpResolveImage, "resolve-image", true,
		"Resolve :latest to the highest semver tag on GHCR (falls back on error)")
}

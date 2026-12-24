package cmd

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xenos76/kubectl-netdrill/internal/image"
	"github.com/xenos76/kubectl-netdrill/internal/k8s"
	mcpsrv "github.com/xenos76/kubectl-netdrill/internal/mcp"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

func TestMcpCmd_ClientError(t *testing.T) {
	origProvider := k8s.ClientProvider
	origSilenceErrors := rootCmd.SilenceErrors
	origSilenceUsage := rootCmd.SilenceUsage

	defer func() {
		k8s.ClientProvider = origProvider
		rootCmd.SilenceErrors = origSilenceErrors
		rootCmd.SilenceUsage = origSilenceUsage

		resetCmdState()
	}()

	resetCmdState()

	k8s.ClientProvider = func(*genericclioptions.ConfigFlags) (kubernetes.Interface, *rest.Config, error) {
		return nil, nil, errors.New("no kube")
	}

	rootCmd.SetArgs([]string{"mcp", "--owner", "alice", "--resolve-image=false"})
	rootCmd.SilenceUsage = true
	rootCmd.SilenceErrors = true

	err := rootCmd.ExecuteContext(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "getting client")
}

func TestMcpCmd_RunWithInjectedServer(t *testing.T) {
	origProvider := k8s.ClientProvider
	origRun := runMCP
	origImage := Image
	origSilenceErrors := rootCmd.SilenceErrors
	origSilenceUsage := rootCmd.SilenceUsage

	defer func() {
		k8s.ClientProvider = origProvider
		runMCP = origRun
		Image = origImage
		rootCmd.SilenceErrors = origSilenceErrors
		rootCmd.SilenceUsage = origSilenceUsage

		resetCmdState()
	}()

	resetCmdState()

	fakeClient := fake.NewSimpleClientset()
	k8s.ClientProvider = func(*genericclioptions.ConfigFlags) (kubernetes.Interface, *rest.Config, error) {
		return fakeClient, &rest.Config{}, nil
	}

	var gotDeps *mcpsrv.Deps

	runMCP = func(_ context.Context, version string, deps *mcpsrv.Deps) error {
		gotDeps = deps

		assert.Equal(t, Version, version)

		return nil
	}

	rootCmd.SetArgs([]string{"mcp", "--owner", "alice", "--resolve-image=false"})
	rootCmd.SilenceUsage = true
	rootCmd.SilenceErrors = true

	require.NoError(t, rootCmd.ExecuteContext(context.Background()))
	require.NotNil(t, gotDeps)
	assert.Equal(t, "alice", gotDeps.Cfg.Owner)
	assert.Equal(t, "alice", gotDeps.Guard.Owner)
	assert.Equal(t, Image, gotDeps.Cfg.Image)
}

func TestMcpCmd_ResolveImageSuccess(t *testing.T) {
	origProvider := k8s.ClientProvider
	origRun := runMCP
	origResolve := resolveLatestImage
	origImage := Image
	origSilenceErrors := rootCmd.SilenceErrors
	origSilenceUsage := rootCmd.SilenceUsage

	defer func() {
		k8s.ClientProvider = origProvider
		runMCP = origRun
		resolveLatestImage = origResolve
		Image = origImage
		rootCmd.SilenceErrors = origSilenceErrors
		rootCmd.SilenceUsage = origSilenceUsage

		resetCmdState()
	}()

	resetCmdState()

	k8s.ClientProvider = func(*genericclioptions.ConfigFlags) (kubernetes.Interface, *rest.Config, error) {
		return fake.NewSimpleClientset(), &rest.Config{}, nil
	}

	resolveLatestImage = func(_ context.Context, _ string, _ *image.RegistryClient) (string, error) {
		return image.DefaultRepo + ":v3.2.1", nil
	}

	var gotImage string

	runMCP = func(_ context.Context, _ string, deps *mcpsrv.Deps) error {
		gotImage = deps.Cfg.Image

		return nil
	}

	Image = image.DefaultRepo + ":latest"
	rootCmd.SetArgs([]string{"mcp", "--owner", "alice", "--resolve-image=true", "--image", Image})
	rootCmd.SilenceUsage = true
	rootCmd.SilenceErrors = true

	require.NoError(t, rootCmd.ExecuteContext(context.Background()))
	assert.Equal(t, image.DefaultRepo+":v3.2.1", gotImage)
}

func TestMcpCmd_ResolveImageWarn(t *testing.T) {
	origProvider := k8s.ClientProvider
	origRun := runMCP
	origResolve := resolveLatestImage
	origImage := Image
	origSilenceErrors := rootCmd.SilenceErrors
	origSilenceUsage := rootCmd.SilenceUsage

	defer func() {
		k8s.ClientProvider = origProvider
		runMCP = origRun
		resolveLatestImage = origResolve
		Image = origImage
		rootCmd.SilenceErrors = origSilenceErrors
		rootCmd.SilenceUsage = origSilenceUsage

		resetCmdState()
	}()

	resetCmdState()

	k8s.ClientProvider = func(*genericclioptions.ConfigFlags) (kubernetes.Interface, *rest.Config, error) {
		return fake.NewSimpleClientset(), &rest.Config{}, nil
	}

	resolveLatestImage = func(_ context.Context, img string, _ *image.RegistryClient) (string, error) {
		return img, errors.New("registry down")
	}

	var gotImage string

	runMCP = func(_ context.Context, _ string, deps *mcpsrv.Deps) error {
		gotImage = deps.Cfg.Image

		return nil
	}

	Image = image.DefaultRepo + ":latest"
	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetErr(buf)
	rootCmd.SetArgs([]string{"mcp", "--owner", "alice", "--resolve-image=true", "--image", Image})
	rootCmd.SilenceUsage = true
	rootCmd.SilenceErrors = true

	require.NoError(t, rootCmd.ExecuteContext(context.Background()))
	assert.Equal(t, Image, gotImage)
}

func TestMcpImageResolver_TTLRefreshAndFallback(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	currentTag := image.DefaultRepo + ":v0.2.3"
	resolveCalls := 0
	verifyCalls := 0

	r := newMCPImageResolver(
		image.DefaultRepo+":latest",
		currentTag,
		image.DefaultRepo+"@sha256:old",
		true,
		true,
		image.VerifyOptions{},
	)
	r.now = func() time.Time { return now }
	r.expiresAt = now.Add(r.ttl)
	r.resolveLatest = func(_ context.Context, _ string, _ *image.RegistryClient) (string, error) {
		resolveCalls++

		return currentTag, nil
	}
	r.verify = func(_ context.Context, _ image.VerifyOptions) (*image.VerifyResult, error) {
		verifyCalls++

		return &image.VerifyResult{
			Status:      image.VerifyStatusVerified,
			Digest:      "sha256:new",
			ResolvedRef: image.DefaultRepo + "@sha256:new",
		}, nil
	}

	// Within TTL: returns cached image without calling registry.
	assert.Equal(t, image.DefaultRepo+"@sha256:old", r.Resolve(t.Context()))
	assert.Equal(t, 0, resolveCalls)

	// Advance past TTL with new tag available: resolves and verifies new digest.
	now = now.Add(r.ttl + time.Second)
	currentTag = image.DefaultRepo + ":v0.3.1"

	assert.Equal(t, image.DefaultRepo+"@sha256:new", r.Resolve(t.Context()))
	assert.Equal(t, 1, resolveCalls)
	assert.Equal(t, 1, verifyCalls)

	// Advance past TTL when registry fails: falls back to last known good image.
	now = now.Add(r.ttl + time.Second)
	r.resolveLatest = func(_ context.Context, img string, _ *image.RegistryClient) (string, error) {
		resolveCalls++

		return img, errors.New("registry down")
	}

	assert.Equal(t, image.DefaultRepo+"@sha256:new", r.Resolve(t.Context()))
	assert.Equal(t, 2, resolveCalls)

	// Advance past TTL when Cosign verification fails: falls back to last known good image.
	now = now.Add(r.ttl + time.Second)
	r.resolveLatest = func(_ context.Context, _ string, _ *image.RegistryClient) (string, error) {
		resolveCalls++

		return image.DefaultRepo + ":v0.3.2", nil
	}
	r.verify = func(_ context.Context, _ image.VerifyOptions) (*image.VerifyResult, error) {
		verifyCalls++

		return nil, errors.New("bad signature")
	}

	assert.Equal(t, image.DefaultRepo+"@sha256:new", r.Resolve(t.Context()))
	assert.Equal(t, 3, resolveCalls)
	assert.Equal(t, 2, verifyCalls)
}

func TestMcpImageResolver_ContextCancelAndDigestPreservation(t *testing.T) {
	t.Parallel()

	now := time.Now()
	r := newMCPImageResolver(
		image.DefaultRepo+":latest",
		image.DefaultRepo+":v0.3.0",
		image.DefaultRepo+"@sha256:verified",
		true,
		true,
		image.VerifyOptions{},
	)
	r.now = func() time.Time { return now }
	r.expiresAt = now

	// Does not downgrade verified digest to unsigned mutable tag.
	now = now.Add(r.ttl + time.Second)
	r.resolveLatest = func(_ context.Context, _ string, _ *image.RegistryClient) (string, error) {
		return image.DefaultRepo + ":v0.3.2", nil
	}
	r.verify = func(_ context.Context, _ image.VerifyOptions) (*image.VerifyResult, error) {
		return &image.VerifyResult{Status: image.VerifyStatusSkippedMissing}, nil
	}
	assert.Equal(t, image.DefaultRepo+"@sha256:verified", r.Resolve(t.Context()))

	// Cancelled caller waiting on an in-flight refresh returns cached image without blocking.
	started := make(chan struct{})
	release := make(chan struct{})
	now = now.Add(r.ttl + time.Second)
	r.resolveLatest = func(_ context.Context, _ string, _ *image.RegistryClient) (string, error) {
		close(started)
		<-release

		return image.DefaultRepo + ":v0.3.3", nil
	}
	r.verify = func(_ context.Context, _ image.VerifyOptions) (*image.VerifyResult, error) {
		return &image.VerifyResult{
			Status:      image.VerifyStatusVerified,
			ResolvedRef: image.DefaultRepo + "@sha256:v033",
		}, nil
	}

	done := make(chan string, 1)
	go func() {
		done <- r.Resolve(context.Background())
	}()

	<-started

	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.Equal(t, image.DefaultRepo+"@sha256:verified", r.Resolve(cancelCtx))

	close(release)
	assert.Equal(t, image.DefaultRepo+"@sha256:v033", <-done)
}

func TestMcpImageResolver_RefusesUnsignedSwitchAndReverifiesUnpinned(t *testing.T) {
	t.Parallel()

	now := time.Now()
	r := newMCPImageResolver(
		image.DefaultRepo+":latest",
		image.DefaultRepo+":v0.3.0",
		image.DefaultRepo+":v0.3.0",
		true,
		true,
		image.VerifyOptions{},
	)
	r.now = func() time.Time { return now }
	r.expiresAt = now

	// Already-cancelled context must not trigger refresh or advance expiresAt.
	cancelledCtx, cancel := context.WithCancel(t.Context())
	cancel()

	r.resolveLatest = func(_ context.Context, _ string, _ *image.RegistryClient) (string, error) {
		t.Fatal("cancelled caller must not invoke resolveLatest")
		return "", nil
	}
	assert.Equal(t, image.DefaultRepo+":v0.3.0", r.Resolve(cancelledCtx))
	assert.Equal(t, now, r.expiresAt)

	// Refuses switching unpinned startup tag to a different unsigned tag.
	r.resolveLatest = func(_ context.Context, _ string, _ *image.RegistryClient) (string, error) {
		return image.DefaultRepo + ":v0.3.2", nil
	}
	r.verify = func(_ context.Context, _ image.VerifyOptions) (*image.VerifyResult, error) {
		return &image.VerifyResult{Status: image.VerifyStatusSkippedMissing}, nil
	}
	assert.Equal(t, image.DefaultRepo+":v0.3.0", r.Resolve(t.Context()))

	// Re-verifies unchanged unpinned tag and upgrades once signed.
	now = now.Add(r.ttl + time.Second)
	r.resolveLatest = func(_ context.Context, _ string, _ *image.RegistryClient) (string, error) {
		return image.DefaultRepo + ":v0.3.0", nil
	}
	r.verify = func(_ context.Context, _ image.VerifyOptions) (*image.VerifyResult, error) {
		return &image.VerifyResult{
			Status:      image.VerifyStatusVerified,
			ResolvedRef: image.DefaultRepo + "@sha256:signed030",
		}, nil
	}
	assert.Equal(t, image.DefaultRepo+"@sha256:signed030", r.Resolve(t.Context()))
}

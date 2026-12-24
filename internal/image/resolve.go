// Package image resolves container image references against OCI registries.
package image

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/blang/semver/v4"
)

const (
	// DefaultRepo is the netdrill image repository without tag.
	DefaultRepo = "ghcr.io/xenos76/netdrill"

	defaultGHCR = "https://ghcr.io"

	// maxTagPages bounds OCI tags/list pagination to guard against infinite loops.
	maxTagPages = 50
)

// RegistryClient fetches tags from an OCI distribution registry (GHCR-compatible).
type RegistryClient struct {
	// BaseURL is the registry API root (for example https://ghcr.io).
	BaseURL string
	// HTTPClient performs registry HTTP requests; defaults to http.DefaultClient when nil.
	HTTPClient *http.Client
}

// DefaultRegistryClient returns a client for the public GitHub Container Registry.
func DefaultRegistryClient() *RegistryClient {
	return &RegistryClient{
		BaseURL: defaultGHCR,
		HTTPClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// defaultRegistryClient is overridable in tests when ResolveIfLatest is called with a nil client.
var defaultRegistryClient = DefaultRegistryClient

// SetDefaultRegistryClient overrides the factory used when ResolveIfLatest gets a nil client.
// It returns a restore function that resets the previous factory.
func SetDefaultRegistryClient(fn func() *RegistryClient) (restore func()) {
	prev := defaultRegistryClient

	if fn == nil {
		fn = DefaultRegistryClient
	}

	defaultRegistryClient = fn

	return func() {
		defaultRegistryClient = prev
	}
}

// ParseReference splits an image reference into repository and tag.
// Digest references (containing @) return the input unchanged as repo with empty tag
// and should not be resolved.
func ParseReference(image string) (repo, tag string) {
	if image == "" {
		return "", ""
	}

	if strings.Contains(image, "@") {
		return image, ""
	}

	lastColon := strings.LastIndex(image, ":")
	if lastColon == -1 {
		return image, ""
	}

	// host:port/... — colon before first slash is part of the host, not a tag.
	slash := strings.Index(image, "/")
	if slash != -1 && lastColon < slash {
		return image, ""
	}

	return image[:lastColon], image[lastColon+1:]
}

// NeedsLatestResolution reports whether the reference should be resolved to a semver tag.
func NeedsLatestResolution(image string) bool {
	if image == "" || strings.Contains(image, "@") {
		return false
	}

	_, tag := ParseReference(image)

	return tag == "" || tag == "latest"
}

// PickLatestSemver returns the highest semver tag from tags (e.g. v0.1.2, 0.1.2).
func PickLatestSemver(tags []string) (string, error) {
	var best semver.Version

	var bestRaw string

	found := false

	for _, raw := range tags {
		v, ok := parseSemverTag(raw)
		if !ok {
			continue
		}

		if !found || v.GT(best) {
			best = v
			bestRaw = raw
			found = true
		}
	}

	if !found {
		return "", errors.New("no semver tags found")
	}

	return bestRaw, nil
}

// parseSemverTag parses raw into a semver version, accepting an optional "v" prefix.
func parseSemverTag(raw string) (semver.Version, bool) {
	s := strings.TrimPrefix(raw, "v")

	v, err := semver.Parse(s)
	if err != nil {
		return semver.Version{}, false
	}

	return v, true
}

// ResolveLatestSemverTag queries the registry for tags and returns the highest semver tag name.
func (c *RegistryClient) ResolveLatestSemverTag(ctx context.Context, repo string) (string, error) {
	if c == nil {
		return "", errors.New("registry client is nil")
	}

	repoPath, err := repoToRegistryPath(repo)
	if err != nil {
		return "", err
	}

	token, err := c.fetchToken(ctx, repoPath)
	if err != nil {
		return "", fmt.Errorf("registry token: %w", err)
	}

	tags, err := c.fetchTags(ctx, repoPath, token)
	if err != nil {
		return "", fmt.Errorf("list tags: %w", err)
	}

	return PickLatestSemver(tags)
}

// repoToRegistryPath converts a full image repository reference to the path used in registry API URLs.
func repoToRegistryPath(repo string) (string, error) {
	repo = strings.TrimPrefix(repo, "https://")
	repo = strings.TrimPrefix(repo, "http://")

	const ghcrHost = "ghcr.io/"
	if strings.HasPrefix(repo, ghcrHost) {
		return strings.TrimPrefix(repo, ghcrHost), nil
	}

	// Allow host/path for tests: registry.example.com/ns/name
	if idx := strings.Index(repo, "/"); idx != -1 {
		host := repo[:idx]

		path := repo[idx+1:]
		if host != "" && path != "" {
			return path, nil
		}
	}

	return "", fmt.Errorf("unsupported repository %q", repo)
}

// isGHCRRepo reports whether repo refers to a GitHub Container Registry image.
func isGHCRRepo(repo string) bool {
	r := strings.TrimPrefix(repo, "https://")
	r = strings.TrimPrefix(r, "http://")

	return strings.HasPrefix(r, "ghcr.io/")
}

// fetchToken obtains a bearer token for read access to repoPath.
func (c *RegistryClient) fetchToken(ctx context.Context, repoPath string) (string, error) {
	base := strings.TrimSuffix(c.BaseURL, "/")
	scope := url.QueryEscape("repository:" + repoPath + ":pull")
	tokenURL := base + "/token?service=ghcr.io&scope=" + scope

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tokenURL, nil)
	if err != nil {
		return "", err
	}

	resp, err := c.http().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", statusError(resp)
	}

	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", err
	}

	if body.Token == "" {
		return "", errors.New("empty registry token")
	}

	return body.Token, nil
}

// fetchTags lists all tag names for repoPath using the given bearer token,
// following OCI Distribution Spec Link rel="next" pagination headers.
func (c *RegistryClient) fetchTags(ctx context.Context, repoPath, token string) ([]string, error) {
	base := strings.TrimSuffix(c.BaseURL, "/")
	tagsURL := base + "/v2/" + repoPath + "/tags/list"

	var allTags []string

	for range maxTagPages {
		page, err := c.fetchTagsPage(ctx, repoPath, tagsURL, token)
		if err != nil {
			return nil, err
		}

		token = page.token

		allTags = append(allTags, page.tags...)

		if page.nextURL == "" {
			return allTags, nil
		}

		tagsURL = page.nextURL
	}

	return nil, fmt.Errorf("exceeded maximum tag pagination limit (%d pages)", maxTagPages)
}

type tagsPage struct {
	tags    []string
	nextURL string
	token   string
}

// fetchTagsPage fetches a single page of tags and returns any next-page URL from the Link header.
// If the registry responds with 401 Unauthorized, it refreshes the bearer token once and retries.
func (c *RegistryClient) fetchTagsPage(ctx context.Context, repoPath, tagsURL, token string) (tagsPage, error) {
	for attempt := range 2 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, tagsURL, nil)
		if err != nil {
			return tagsPage{}, err
		}

		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")

		resp, err := c.http().Do(req)
		if err != nil {
			return tagsPage{}, err
		}

		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			_ = resp.Body.Close()

			refreshed, tokErr := c.fetchToken(ctx, repoPath)
			if tokErr != nil {
				return tagsPage{}, fmt.Errorf("refreshing registry token: %w", tokErr)
			}

			token = refreshed

			continue
		}

		tags, nextURL, err := decodeTagsPageResponse(resp, req.URL)
		_ = resp.Body.Close()

		return tagsPage{tags: tags, nextURL: nextURL, token: token}, err
	}

	return tagsPage{}, errors.New("registry authentication failed")
}

func decodeTagsPageResponse(resp *http.Response, reqURL *url.URL) ([]string, string, error) {
	if resp.StatusCode != http.StatusOK {
		return nil, "", statusError(resp)
	}

	var body struct {
		Tags []string `json:"tags"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, "", err
	}

	nextURL, _ := parseNextLink(resp.Header.Values("Link"), reqURL)

	return body.Tags, nextURL, nil
}

// parseNextLink extracts the target URL for rel="next" from RFC 8288 Link headers
// and resolves it against baseURL. Cross-origin links are ignored.
func parseNextLink(headers []string, baseURL *url.URL) (string, bool) {
	for _, h := range headers {
		if next, ok := parseNextLinkFromHeader(h, baseURL); ok {
			return next, true
		}
	}

	return "", false
}

func parseNextLinkFromHeader(header string, baseURL *url.URL) (string, bool) {
	rest := header
	for len(rest) > 0 {
		lt := strings.IndexByte(rest, '<')
		if lt == -1 {
			return "", false
		}

		gt := strings.IndexByte(rest[lt+1:], '>')
		if gt == -1 {
			return "", false
		}

		rawTarget := strings.TrimSpace(rest[lt+1 : lt+1+gt])
		after := rest[lt+1+gt+1:]

		// Params for this link end at the next comma outside quotes (or end of header).
		params, nextRest := splitLinkParams(after)
		rest = nextRest

		if !hasRelNext(params) || rawTarget == "" {
			continue
		}

		if resolved, ok := resolveSameOriginURL(rawTarget, baseURL); ok {
			return resolved, true
		}
	}

	return "", false
}

func resolveSameOriginURL(rawTarget string, baseURL *url.URL) (string, bool) {
	resolved, err := baseURL.Parse(rawTarget)
	if err != nil {
		return "", false
	}

	if !strings.EqualFold(resolved.Scheme, baseURL.Scheme) ||
		!strings.EqualFold(resolved.Hostname(), baseURL.Hostname()) ||
		effectivePort(resolved) != effectivePort(baseURL) {
		return "", false
	}

	return resolved.String(), true
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}

	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}

func indexOutsideQuotes(s string, sep byte) int {
	inQuotes := false

	for i := 0; i < len(s); i++ {
		switch {
		case inQuotes && s[i] == '\\':
			i++
		case s[i] == '"':
			inQuotes = !inQuotes
		case !inQuotes && s[i] == sep:
			return i
		default:
		}
	}

	return -1
}

func splitLinkParams(s string) (params, rest string) {
	if idx := indexOutsideQuotes(s, ','); idx >= 0 {
		return s[:idx], s[idx+1:]
	}

	return s, ""
}

func hasRelNext(params string) bool {
	for params != "" {
		var part string
		if idx := indexOutsideQuotes(params, ';'); idx >= 0 {
			part = params[:idx]
			params = params[idx+1:]
		} else {
			part = params
			params = ""
		}

		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}

		if !strings.EqualFold(strings.TrimSpace(kv[0]), "rel") {
			continue
		}

		val := strings.TrimSpace(kv[1])
		val = strings.Trim(val, `"`)

		for rel := range strings.FieldsSeq(val) {
			if strings.EqualFold(rel, "next") {
				return true
			}
		}
	}

	return false
}

// http returns the HTTP client to use for registry requests.
func (c *RegistryClient) http() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}

	return http.DefaultClient
}

// statusError builds an error from a non-success registry HTTP response.
func statusError(resp *http.Response) error {
	const maxBody = 512

	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))

	return fmt.Errorf("registry HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
}

// ResolveIfLatest replaces :latest (or untagged) GHCR references with repo:<max-semver-tag>.
// Non-GHCR repositories are returned unchanged. When resolution is not needed or fails,
// the original image is returned with the error (if any).
func ResolveIfLatest(ctx context.Context, image string, client *RegistryClient) (string, error) {
	if !NeedsLatestResolution(image) {
		return image, nil
	}

	repo, _ := ParseReference(image)
	if repo == "" {
		repo = DefaultRepo
	}

	if !isGHCRRepo(repo) {
		return image, nil
	}

	if client == nil {
		client = defaultRegistryClient()
	}

	tag, err := client.ResolveLatestSemverTag(ctx, repo)
	if err != nil {
		return image, err
	}

	return repo + ":" + tag, nil
}

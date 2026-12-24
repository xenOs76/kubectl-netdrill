package image

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseReference_HostPortNoTag(t *testing.T) {
	t.Parallel()

	repo, tag := ParseReference("registry:5000/foo")
	assert.Equal(t, "registry:5000/foo", repo)
	assert.Empty(t, tag)
}

func TestRepoToRegistryPath_Variants(t *testing.T) {
	t.Parallel()

	path, err := repoToRegistryPath("https://ghcr.io/xenos76/netdrill")
	require.NoError(t, err)
	assert.Equal(t, "xenos76/netdrill", path)

	path, err = repoToRegistryPath("registry.example.com/ns/name")
	require.NoError(t, err)
	assert.Equal(t, "ns/name", path)
}

func TestResolveLatestSemverTag_NilClient(t *testing.T) {
	t.Parallel()

	var c *RegistryClient

	_, err := c.ResolveLatestSemverTag(t.Context(), DefaultRepo)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nil")
}

func TestFetchToken_HTTPError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)

	client := &RegistryClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
	_, err := client.fetchToken(t.Context(), "xenos76/netdrill")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "registry HTTP 401")
	assert.Contains(t, err.Error(), "nope")
}

func TestFetchToken_EmptyToken(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"token": ""}))
	}))
	t.Cleanup(srv.Close)

	client := &RegistryClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
	_, err := client.fetchToken(t.Context(), "xenos76/netdrill")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty registry token")
}

func TestFetchToken_BadJSON(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{"))
	}))
	t.Cleanup(srv.Close)

	client := &RegistryClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
	_, err := client.fetchToken(t.Context(), "xenos76/netdrill")
	require.Error(t, err)
}

func TestFetchTags_HTTPErrorAndBadJSON(t *testing.T) {
	t.Parallel()

	t.Run("http", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "tags fail", http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)

		client := &RegistryClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
		_, err := client.fetchTags(t.Context(), "x/y", "tok")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "registry HTTP 500")
	})

	t.Run("json", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("not-json"))
		}))
		t.Cleanup(srv.Close)

		client := &RegistryClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
		_, err := client.fetchTags(t.Context(), "x/y", "tok")
		require.Error(t, err)
	})
}

func TestRegistryClient_http_NilFallsBack(t *testing.T) {
	t.Parallel()

	c := &RegistryClient{}
	assert.Equal(t, http.DefaultClient, c.http())
}

func TestResolveIfLatest_EmptyImageUnchanged(t *testing.T) {
	t.Parallel()

	resolved, err := ResolveIfLatest(context.Background(), "", nil)
	require.NoError(t, err)
	assert.Empty(t, resolved)
}

func TestResolveIfLatest_ResolveErrorReturnsOriginal(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)

	client := &RegistryClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
	img := DefaultRepo + ":latest"
	resolved, err := ResolveIfLatest(context.Background(), img, client)
	require.Error(t, err)
	assert.Equal(t, img, resolved)
}

func TestSetDefaultRegistryClient(t *testing.T) {
	called := false
	restore := SetDefaultRegistryClient(func() *RegistryClient {
		called = true

		return &RegistryClient{BaseURL: "http://example.invalid"}
	})
	c := defaultRegistryClient()

	assert.True(t, called)
	assert.Equal(t, "http://example.invalid", c.BaseURL)
	restore()

	restoreNil := SetDefaultRegistryClient(nil)

	require.NotNil(t, defaultRegistryClient())
	restoreNil()
}

func TestFetchToken_NewRequestError(t *testing.T) {
	t.Parallel()

	client := &RegistryClient{BaseURL: "://bad", HTTPClient: http.DefaultClient}
	_, err := client.fetchToken(t.Context(), "x/y")
	require.Error(t, err)
}

func TestFetchTags_NewRequestError(t *testing.T) {
	t.Parallel()

	client := &RegistryClient{BaseURL: "://bad", HTTPClient: http.DefaultClient}
	_, err := client.fetchTags(t.Context(), "x/y", "tok")
	require.Error(t, err)
}

func TestResolveLatestSemverTag_BadRepo(t *testing.T) {
	t.Parallel()

	client := &RegistryClient{BaseURL: "http://example.invalid", HTTPClient: http.DefaultClient}
	_, err := client.ResolveLatestSemverTag(t.Context(), "invalid")
	require.Error(t, err)
}

func TestDefaultRegistryClient(t *testing.T) {
	t.Parallel()

	c := DefaultRegistryClient()
	require.NotNil(t, c)
	assert.Equal(t, defaultGHCR, c.BaseURL)
	require.NotNil(t, c.HTTPClient)
}

func TestResolveLatestSemverTag_TagsListError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"token": "t"}))

			return
		}

		http.Error(w, "tags down", http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)

	client := &RegistryClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
	_, err := client.ResolveLatestSemverTag(t.Context(), DefaultRepo)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "list tags")
}

func TestFetchTokenAndTags_DoError(t *testing.T) {
	t.Parallel()

	client := &RegistryClient{
		BaseURL: "http://127.0.0.1:1",
		HTTPClient: &http.Client{
			Timeout: 50 * time.Millisecond,
		},
	}
	_, err := client.fetchToken(t.Context(), "x/y")
	require.Error(t, err)

	_, err = client.fetchTags(t.Context(), "x/y", "tok")
	require.Error(t, err)
}

func TestResolveIfLatest_NilClientUsesDefaultHook(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"token": "t"}))
		case "/v2/xenos76/netdrill/tags/list":
			assert.NoError(t, json.NewEncoder(w).Encode(map[string][]string{"tags": {"v9.9.9"}}))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	orig := defaultRegistryClient

	defer func() { defaultRegistryClient = orig }()

	defaultRegistryClient = func() *RegistryClient {
		return &RegistryClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
	}

	resolved, err := ResolveIfLatest(context.Background(), DefaultRepo+":latest", nil)
	require.NoError(t, err)
	assert.Equal(t, DefaultRepo+":v9.9.9", resolved)
}

func TestResolveIfLatest_PaginatedTags(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"token": "tok1"}))
		case "/v2/xenos76/netdrill/tags/list":
			if r.URL.Query().Get("last") == "" {
				w.Header().Set("Link", `</v2/xenos76/netdrill/tags/list?last=v0.2.3&n=0>; rel="next"`)
				assert.NoError(t, json.NewEncoder(w).Encode(map[string][]string{"tags": {"v0.0.4", "v0.2.3"}}))

				return
			}

			assert.Equal(t, "v0.2.3", r.URL.Query().Get("last"))
			assert.NoError(t, json.NewEncoder(w).Encode(map[string][]string{"tags": {"v0.3.0", "v0.3.1", "latest"}}))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := &RegistryClient{BaseURL: srv.URL, HTTPClient: srv.Client()}

	resolved, err := ResolveIfLatest(t.Context(), DefaultRepo+":latest", client)
	require.NoError(t, err)
	assert.Equal(t, DefaultRepo+":v0.3.1", resolved)
}

func TestFetchTags_PaginationEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("ignores malformed and non-next Link headers", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Add("Link", `malformed-no-brackets`)
			w.Header().Add("Link", `</v2/x/y/tags/list?last=a>; rel="prev"`)
			w.Header().Add("Link", `<https://evil.example.com/v2/x/y/tags/list?last=a>; rel="next"`)
			assert.NoError(t, json.NewEncoder(w).Encode(map[string][]string{"tags": {"v0.1.0"}}))
		}))
		t.Cleanup(srv.Close)

		client := &RegistryClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
		tags, err := client.fetchTags(t.Context(), "x/y", "tok")
		require.NoError(t, err)
		assert.Equal(t, []string{"v0.1.0"}, tags)
	})

	t.Run("refreshes token on 401 mid-pagination", func(t *testing.T) {
		t.Parallel()

		tokenCalls := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/token":
				tokenCalls++

				assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"token": "fresh-tok"}))
			case "/v2/x/y/tags/list":
				if r.URL.Query().Get("last") == "" {
					w.Header().Set("Link", `</v2/x/y/tags/list?last=v0.1.0>; rel="next"`)
					assert.NoError(t, json.NewEncoder(w).Encode(map[string][]string{"tags": {"v0.1.0"}}))

					return
				}

				if r.Header.Get("Authorization") != "Bearer fresh-tok" {
					http.Error(w, "expired", http.StatusUnauthorized)

					return
				}

				assert.NoError(t, json.NewEncoder(w).Encode(map[string][]string{"tags": {"v0.2.0"}}))
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)

		client := &RegistryClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
		tags, err := client.fetchTags(t.Context(), "x/y", "stale-tok")
		require.NoError(t, err)
		assert.Equal(t, []string{"v0.1.0", "v0.2.0"}, tags)
		assert.Equal(t, 1, tokenCalls)
	})

	t.Run("stops at maxTagPages guard", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Link", `</v2/x/y/tags/list?last=loop>; rel="next"`)
			assert.NoError(t, json.NewEncoder(w).Encode(map[string][]string{"tags": {"v0.1.0"}}))
		}))
		t.Cleanup(srv.Close)

		client := &RegistryClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
		_, err := client.fetchTags(t.Context(), "x/y", "tok")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "exceeded maximum tag pagination limit")
	})
}

func TestResolveSameOriginURL(t *testing.T) {
	t.Parallel()

	baseHTTPS, err := url.Parse("https://ghcr.io/v2/x/y/tags/list")
	require.NoError(t, err)

	got, ok := resolveSameOriginURL("HTTPS://GHCR.IO:443/v2/x/y/tags/list?last=a", baseHTTPS)
	assert.True(t, ok)
	assert.Contains(t, got, "/v2/x/y/tags/list?last=a")

	_, ok = resolveSameOriginURL("https://ghcr.io:8443/v2/x/y/tags/list", baseHTTPS)
	assert.False(t, ok)

	_, ok = resolveSameOriginURL("http://ghcr.io/v2/x/y/tags/list", baseHTTPS)
	assert.False(t, ok)

	_, ok = resolveSameOriginURL("https://evil.example/v2/x/y/tags/list", baseHTTPS)
	assert.False(t, ok)

	baseHTTP, err := url.Parse("http://registry.local:80/v2/x/y/tags/list")
	require.NoError(t, err)

	_, ok = resolveSameOriginURL("http://REGISTRY.LOCAL/v2/x/y/tags/list?n=10", baseHTTP)
	assert.True(t, ok)
}

func TestParseNextLinkFromHeader_QuotedAndEscaped(t *testing.T) {
	t.Parallel()

	base, err := url.Parse("https://ghcr.io/v2/x/y/tags/list")
	require.NoError(t, err)

	// Semicolon inside quoted param must not split rel="next"; escaped quote must not end quote early.
	hdr := `</prev>; title="a\";rel=next", </next>; title="foo;bar"; rel="next"`
	next, ok := parseNextLinkFromHeader(hdr, base)
	assert.True(t, ok)
	assert.Equal(t, "https://ghcr.io/next", next)

	// Escaped quote before comma inside quoted param must not prematurely split link.
	hdr2 := `</first>; title="a\",b"; rel="prev", </second>; rel="next"`
	next2, ok := parseNextLinkFromHeader(hdr2, base)
	assert.True(t, ok)
	assert.Equal(t, "https://ghcr.io/second", next2)
}

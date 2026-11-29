package exporter

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/githubexporter/github-exporter/config"
	"github.com/google/go-github/v88/github"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeTempRSAKey generates a 2048-bit RSA private key and writes it as a
// PKCS#1 PEM file to a temp path. The file is removed automatically when the
// test finishes.
func writeTempRSAKey(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "test-github-app-key.pem")
	keyPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})
	require.NoError(t, os.WriteFile(path, keyPEM, 0o600))

	return path
}

func newTestExporter(cfg config.Config) *Exporter {
	// NewClient only fails on invalid options, and none are passed
	client, _ := github.NewClient()
	return &Exporter{
		Client: client,
		Config: cfg,
	}
}

// newMockGitHub starts a fake GitHub API serving routes, which are keyed by
// http.ServeMux pattern (e.g. "GET /repos/{owner}/{repo}"). Unmatched requests
// get a 404. It returns the API's base URL and closes it when the test ends.
func newMockGitHub(t *testing.T, routes map[string]http.HandlerFunc) *url.URL {
	t.Helper()

	mux := http.NewServeMux()
	for pattern, handler := range routes {
		mux.HandleFunc(pattern, handler)
	}

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	baseURL, err := url.Parse(server.URL + "/")
	require.NoError(t, err)
	return baseURL
}

// newMockExporter returns an Exporter for cfg whose client talks to a fake
// GitHub API serving routes. See newMockGitHub.
func newMockExporter(t *testing.T, cfg config.Config, routes map[string]http.HandlerFunc) *Exporter {
	t.Helper()
	e := newTestExporter(cfg)
	e.Client = newTestClient(t, newMockGitHub(t, routes))
	return e
}

// newTestClient returns a GitHub client that sends requests to baseURL.
func newTestClient(t *testing.T, baseURL *url.URL) *github.Client {
	t.Helper()
	u := baseURL.String()
	client, err := github.NewClient(github.WithURLs(&u, &u))
	require.NoError(t, err)
	return client
}

// respond returns a handler that writes status and body.
func respond(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, body)
	}
}

// respondJSON returns a handler that writes body with a 200 status.
func respondJSON(body string) http.HandlerFunc {
	return respond(http.StatusOK, body)
}

// TestCollectDoesNotPanic checks that a scrape ends cleanly, with no metrics,
// when a GitHub API response can't be used. A panic in Collect would crash the
// exporter.
func TestCollectDoesNotPanic(t *testing.T) {
	const repo = `{"name":"myRepo","owner":{"login":"myOrg"}}`
	const forbidden = `{"message":"Resource not accessible by personal access token"}`

	responses := map[string]string{
		"/repos/myOrg/myRepo":          repo,
		"/users/myOrg/repos":           "[" + repo + "]",
		"/orgs/myOrg/repos":            "[" + repo + "]",
		"/repos/myOrg/myRepo/releases": "[]",
		"/repos/myOrg/myRepo/pulls":    "[]",
		"/rate_limit":                  `{"resources":{"core":{"limit":1,"remaining":1,"reset":1}}}`,
	}

	tests := []struct {
		name   string
		path   string
		status int
		body   string
	}{
		{"repository forbidden", "/repos/myOrg/myRepo", http.StatusForbidden, forbidden},
		{"user repositories forbidden", "/users/myOrg/repos", http.StatusForbidden, forbidden},
		{"organisation repositories forbidden", "/orgs/myOrg/repos", http.StatusForbidden, forbidden},
		{"releases forbidden", "/repos/myOrg/myRepo/releases", http.StatusForbidden, forbidden},
		{"pull requests forbidden", "/repos/myOrg/myRepo/pulls", http.StatusForbidden, forbidden},
		{"rate limit forbidden", "/rate_limit", http.StatusForbidden, forbidden},
		{"rate limit without resources", "/rate_limit", http.StatusOK, `{}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			routes := map[string]http.HandlerFunc{}
			for path, body := range responses {
				routes[path] = respondJSON(body)
			}
			routes[tt.path] = respond(tt.status, tt.body)

			cfg := config.Config{
				Repositories:             []string{"myOrg/myRepo"},
				Organisations:            []string{"myOrg"},
				Users:                    []string{"myOrg"},
				GitHubRateLimitEnabled:   true,
				FetchRepoReleasesEnabled: true,
				FetchReposConcurrency:    1,
				FetchOrgsConcurrency:     1,
				FetchOrgReposConcurrency: 1,
				FetchUsersConcurrency:    1,
			}
			e := newMockExporter(t, cfg, routes)
			e.APIMetrics = AddMetrics(&cfg)

			ch := make(chan prometheus.Metric, 100)
			assert.NotPanics(t, func() { e.Collect(ch) })
			assert.Empty(t, ch)
		})
	}
}

// concurrencyRoutes serves a fixed set of repositories, owned by "owner",
// for the repo, user and organisation endpoints.
func concurrencyRoutes(repoNames []string) map[string]http.HandlerFunc {
	repoJSON := func(name string) string {
		return fmt.Sprintf(`{"name":%q,"full_name":"owner/%s","owner":{"login":"owner"}}`, name, name)
	}

	listed := make([]string, len(repoNames))
	for i, n := range repoNames {
		listed[i] = repoJSON(n)
	}
	list := "[" + strings.Join(listed, ",") + "]"

	return map[string]http.HandlerFunc{
		"GET /repos/owner/{repo}": func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprint(w, repoJSON(r.PathValue("repo")))
		},
		"GET /repos/owner/{repo}/pulls": respondJSON("[]"),
		"GET /users/owner/repos":        respondJSON(list),
		"GET /orgs/owner/repos":         respondJSON(list),
	}
}

// TestFetchersWithConcurrency checks that every repository is returned when
// the fetchers run with more than one goroutine. Run with -race to catch
// unsynchronised writes to the shared result slice.
func TestFetchersWithConcurrency(t *testing.T) {
	var repoNames []string
	var repoPaths []string
	for i := range 20 {
		name := fmt.Sprintf("repo%02d", i)
		repoNames = append(repoNames, name)
		repoPaths = append(repoPaths, "owner/"+name)
	}

	cfg := config.Config{
		Repositories:             repoPaths,
		Users:                    []string{"owner"},
		Organisations:            []string{"owner"},
		FetchReposConcurrency:    8,
		FetchUsersConcurrency:    8,
		FetchOrgsConcurrency:     8,
		FetchOrgReposConcurrency: 8,
	}

	fetchers := map[string]func(*Exporter, context.Context) ([]*Datum, error){
		"repositories":  (*Exporter).getRepoMetrics,
		"users":         (*Exporter).getUserMetrics,
		"organisations": (*Exporter).getOrgMetrics,
	}

	for name, fetch := range fetchers {
		t.Run(name, func(t *testing.T) {
			e := newMockExporter(t, cfg, concurrencyRoutes(repoNames))

			data, err := fetch(e, context.Background())
			require.NoError(t, err)

			var got []string
			for _, d := range data {
				got = append(got, d.Name)
			}
			sort.Strings(got)
			assert.Equal(t, repoNames, got)
		})
	}
}

// TestFetchersCancelOnError checks that when one fetch fails, in-flight
// requests for sibling repositories are cancelled rather than left to run to
// completion. The "slow" owner's pull request endpoint blocks until its
// request is cancelled; the "bad" owner's endpoint fails once that request is
// in flight.
func TestFetchersCancelOnError(t *testing.T) {
	const blockFor = 5 * time.Second

	cfg := config.Config{
		Repositories:             []string{"bad/repo", "slow/repo"},
		Users:                    []string{"bad", "slow"},
		Organisations:            []string{"bad", "slow"},
		FetchReposConcurrency:    2,
		FetchUsersConcurrency:    2,
		FetchOrgsConcurrency:     2,
		FetchOrgReposConcurrency: 1,
	}

	fetchers := map[string]func(*Exporter, context.Context) ([]*Datum, error){
		"repositories":  (*Exporter).getRepoMetrics,
		"users":         (*Exporter).getUserMetrics,
		"organisations": (*Exporter).getOrgMetrics,
	}

	for name, fetch := range fetchers {
		t.Run(name, func(t *testing.T) {
			pullsInFlight := make(chan struct{})
			var once sync.Once

			fail := func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-pullsInFlight:
				case <-time.After(blockFor):
				}
				http.NotFound(w, r)
			}
			list := `[{"name":"repo","full_name":"slow/repo","owner":{"login":"slow"}}]`

			e := newMockExporter(t, cfg, map[string]http.HandlerFunc{
				"GET /repos/bad/{repo}":  fail,
				"GET /users/bad/repos":   fail,
				"GET /orgs/bad/repos":    fail,
				"GET /users/slow/repos":  respondJSON(list),
				"GET /orgs/slow/repos":   respondJSON(list),
				"GET /repos/slow/{repo}": respondJSON(`{"name":"repo","owner":{"login":"slow"}}`),
				"GET /repos/slow/{repo}/pulls": func(w http.ResponseWriter, r *http.Request) {
					once.Do(func() { close(pullsInFlight) })
					select {
					case <-r.Context().Done():
					case <-time.After(blockFor):
					}
					_, _ = fmt.Fprint(w, "[]")
				},
			})

			start := time.Now()
			_, err := fetch(e, context.Background())
			elapsed := time.Since(start)

			require.Error(t, err)
			assert.Less(t, elapsed, blockFor/2, "sibling request was not cancelled after the first error")
		})
	}
}

func TestRateLimitRefresh(t *testing.T) {
	// Shared rate-limit slices used across sub-tests.
	aboveThreshold := []RateLimit{{Resource: "core", Remaining: 200, Limit: 5000}}
	atThreshold := []RateLimit{{Resource: "core", Remaining: 100, Limit: 5000}}
	belowThreshold := []RateLimit{{Resource: "core", Remaining: 50, Limit: 5000}}
	noCoreEntry := []RateLimit{{Resource: "search", Remaining: 5, Limit: 30}}

	baseCfg := config.Config{
		GitHubResultsPerPage:     100,
		FetchReposConcurrency:    1,
		FetchOrgsConcurrency:     1,
		FetchOrgReposConcurrency: 1,
		FetchUsersConcurrency:    1,
	}

	t.Run("no-op when GitHubRateLimit is zero", func(t *testing.T) {
		cfg := baseCfg
		cfg.GitHubRateLimit = 0
		e := newTestExporter(cfg)
		original := e.Client

		e.rateLimitRefresh(atThreshold)

		assert.Same(t, original, e.Client)
	})

	t.Run("no-op when GitHubRateLimit is negative", func(t *testing.T) {
		cfg := baseCfg
		cfg.GitHubRateLimit = -1
		e := newTestExporter(cfg)
		original := e.Client

		e.rateLimitRefresh(atThreshold)

		assert.Same(t, original, e.Client)
	})

	t.Run("no-op when rates is nil", func(t *testing.T) {
		cfg := baseCfg
		cfg.GitHubRateLimit = 100
		e := newTestExporter(cfg)
		original := e.Client

		e.rateLimitRefresh(nil)

		assert.Same(t, original, e.Client)
	})

	t.Run("no-op when core remaining is above threshold", func(t *testing.T) {
		cfg := baseCfg
		cfg.GitHubRateLimit = 100 // remaining=200 > threshold=100
		e := newTestExporter(cfg)
		original := e.Client

		e.rateLimitRefresh(aboveThreshold)

		assert.Same(t, original, e.Client)
	})

	t.Run("no-op when rates has no core entry", func(t *testing.T) {
		cfg := baseCfg
		cfg.GitHubRateLimit = 100
		e := newTestExporter(cfg)
		original := e.Client

		e.rateLimitRefresh(noCoreEntry)

		assert.Same(t, original, e.Client)
	})

	t.Run("no-op when GitHubApp is false and core is at threshold", func(t *testing.T) {
		cfg := baseCfg
		cfg.GitHubRateLimit = 100 // remaining=100 <= threshold=100
		cfg.GitHubApp = false
		e := newTestExporter(cfg)
		original := e.Client

		e.rateLimitRefresh(atThreshold)

		assert.Same(t, original, e.Client)
	})

	t.Run("no-op when GitHubApp is false and core is below threshold", func(t *testing.T) {
		cfg := baseCfg
		cfg.GitHubRateLimit = 100 // remaining=50 < threshold=100
		cfg.GitHubApp = false
		e := newTestExporter(cfg)
		original := e.Client

		e.rateLimitRefresh(belowThreshold)

		assert.Same(t, original, e.Client)
	})

	t.Run("no-op when GitHubApp is true but GetClient fails", func(t *testing.T) {
		cfg := baseCfg
		cfg.GitHubRateLimit = 100
		cfg.GitHubApp = true
		cfg.GitHubAppConfig = &config.GitHubAppConfig{
			GitHubAppKeyPath:        "/nonexistent/key.pem",
			GitHubAppID:             1,
			GitHubAppInstallationID: 1,
		}
		e := newTestExporter(cfg)
		original := e.Client

		e.rateLimitRefresh(atThreshold)

		assert.Same(t, original, e.Client)
	})

	t.Run("replaces client when GitHubApp is true and core is at threshold", func(t *testing.T) {
		keyPath := writeTempRSAKey(t)
		cfg := baseCfg
		cfg.GitHubRateLimit = 100 // remaining=100 <= threshold=100
		cfg.GitHubApp = true
		cfg.GitHubAppConfig = &config.GitHubAppConfig{
			GitHubAppKeyPath:        keyPath,
			GitHubAppID:             1,
			GitHubAppInstallationID: 1,
		}
		e := newTestExporter(cfg)
		original := e.Client

		e.rateLimitRefresh(atThreshold)

		assert.NotSame(t, original, e.Client, "expected client to be replaced after rate limit refresh")
	})

	t.Run("replaces client when GitHubApp is true and core is below threshold", func(t *testing.T) {
		keyPath := writeTempRSAKey(t)
		cfg := baseCfg
		cfg.GitHubRateLimit = 100 // remaining=50 < threshold=100
		cfg.GitHubApp = true
		cfg.GitHubAppConfig = &config.GitHubAppConfig{
			GitHubAppKeyPath:        keyPath,
			GitHubAppID:             1,
			GitHubAppInstallationID: 1,
		}
		e := newTestExporter(cfg)
		original := e.Client

		e.rateLimitRefresh(belowThreshold)

		assert.NotSame(t, original, e.Client, "expected client to be replaced after rate limit refresh")
	})
}

// TestRateLimitRefreshDuringScrape checks that replacing the client after a
// low rate limit is safe while another scrape is using it. Prometheus can run
// Collect concurrently for overlapping scrapes. Run with -race.
func TestRateLimitRefreshDuringScrape(t *testing.T) {
	// Refreshed clients are built from APIURL, so they use GitHub Enterprise
	// paths and fetch an installation token first.
	routes := map[string]http.HandlerFunc{}
	for _, prefix := range []string{"", "/api/v3"} {
		routes["POST "+prefix+"/app/installations/1/access_tokens"] = respond(http.StatusCreated, `{"token":"test","expires_at":"2099-01-01T00:00:00Z"}`)
		routes["GET "+prefix+"/repos/owner/repo"] = respondJSON(`{"name":"repo","owner":{"login":"owner"}}`)
		routes["GET "+prefix+"/repos/owner/repo/pulls"] = respondJSON("[]")
	}
	baseURL := newMockGitHub(t, routes)

	cfg := config.Config{
		APIURL:                baseURL,
		Repositories:          []string{"owner/repo"},
		FetchReposConcurrency: 1,
		GitHubRateLimit:       100,
		GitHubApp:             true,
		GitHubAppConfig: &config.GitHubAppConfig{
			GitHubAppKeyPath:        writeTempRSAKey(t),
			GitHubAppID:             1,
			GitHubAppInstallationID: 1,
		},
	}
	e := newTestExporter(cfg)
	e.Client = newTestClient(t, baseURL)
	original := e.Client

	low := []RateLimit{{Resource: "core", Remaining: 1, Limit: 5000}}

	var wg sync.WaitGroup
	wg.Go(func() {
		for range 20 {
			_, err := e.getRepoMetrics(context.Background())
			assert.NoError(t, err)
		}
	})
	wg.Go(func() {
		for range 20 {
			e.rateLimitRefresh(low)
		}
	})
	wg.Wait()

	assert.NotSame(t, original, e.client(), "expected client to be replaced after rate limit refresh")
}

// TestRateLimitAccountNameLabel checks that account_name is only added to the
// rate limit metrics when ACCOUNT_NAME is set.
func TestRateLimitAccountNameLabel(t *testing.T) {
	rates := []RateLimit{{Resource: "core", Limit: 5000, Remaining: 100, Reset: 1}}

	tests := []struct {
		name        string
		accountName string
		expected    map[string]string
	}{
		{"unset", "", map[string]string{"resource": "core"}},
		{"set", "my-account", map[string]string{"resource": "core", "account_name": "my-account"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.Config{GitHubRateLimitEnabled: true, AccountName: tt.accountName}
			e := newTestExporter(cfg)
			e.APIMetrics = AddMetrics(&cfg)

			ch := make(chan prometheus.Metric, 10)
			e.processMetrics(nil, rates, ch)
			close(ch)

			count := 0
			for m := range ch {
				var metric dto.Metric
				require.NoError(t, m.Write(&metric))
				labels := map[string]string{}
				for _, l := range metric.GetLabel() {
					labels[l.GetName()] = l.GetValue()
				}
				assert.Equal(t, tt.expected, labels)
				count++
			}
			assert.Equal(t, 3, count)
		})
	}
}

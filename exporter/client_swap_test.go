package exporter

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/githubexporter/github-exporter/config"
	"github.com/stretchr/testify/assert"
)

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

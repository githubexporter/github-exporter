package exporter

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/githubexporter/github-exporter/config"
	"github.com/google/go-github/v88/github"
	"github.com/stretchr/testify/require"
)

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

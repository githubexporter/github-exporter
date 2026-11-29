package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/githubexporter/github-exporter/config"
	"github.com/githubexporter/github-exporter/exporter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestServer returns a Server for an exporter with nothing configured to
// fetch, so scrapes make no GitHub API calls.
func newTestServer(t *testing.T, metricsPath string) *Server {
	t.Helper()
	cfg := config.Config{
		MetricsPath:              metricsPath,
		FetchReposConcurrency:    1,
		FetchUsersConcurrency:    1,
		FetchOrgsConcurrency:     1,
		FetchOrgReposConcurrency: 1,
	}
	exp := &exporter.Exporter{
		APIMetrics: exporter.AddMetrics(&cfg),
		Config:     cfg,
	}
	return NewServer(exp)
}

func get(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	body, err := io.ReadAll(rec.Result().Body)
	require.NoError(t, err)
	return rec.Code, string(body)
}

func TestHomepageLinksToMetricsPath(t *testing.T) {
	s := newTestServer(t, "/custom-metrics")

	code, body := get(t, s.Handler, "/")

	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, "GitHub Prometheus Metrics Exporter")
	assert.Contains(t, body, "href='/custom-metrics'")
}

func TestMetricsEndpoint(t *testing.T) {
	s := newTestServer(t, "/custom-metrics")

	code, body := get(t, s.Handler, "/custom-metrics")

	assert.Equal(t, http.StatusOK, code)
	// Same runtime and handler metrics as the default registry exposes
	assert.Contains(t, body, "go_goroutines ")
	assert.Contains(t, body, "process_start_time_seconds ")
	assert.Contains(t, body, "promhttp_metric_handler_requests_total")
}

// TestNewServerTwice checks that servers don't share a registry, which would
// panic on the second registration of the same collector.
func TestNewServerTwice(t *testing.T) {
	assert.NotPanics(t, func() {
		newTestServer(t, "/metrics")
		newTestServer(t, "/metrics")
	})
}

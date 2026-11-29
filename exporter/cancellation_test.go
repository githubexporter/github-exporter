package exporter

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/githubexporter/github-exporter/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

			mux := http.NewServeMux()
			mux.HandleFunc("GET /repos/bad/{repo}", fail)
			mux.HandleFunc("GET /users/bad/repos", fail)
			mux.HandleFunc("GET /orgs/bad/repos", fail)
			mux.HandleFunc("GET /users/slow/repos", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, list)
			})
			mux.HandleFunc("GET /orgs/slow/repos", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, list)
			})
			mux.HandleFunc("GET /repos/slow/{repo}", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, `{"name":"repo","owner":{"login":"slow"}}`)
			})
			mux.HandleFunc("GET /repos/slow/{repo}/pulls", func(w http.ResponseWriter, r *http.Request) {
				once.Do(func() { close(pullsInFlight) })
				select {
				case <-r.Context().Done():
				case <-time.After(blockFor):
				}
				_, _ = fmt.Fprint(w, "[]")
			})

			server := httptest.NewServer(mux)
			defer server.Close()
			baseURL, err := url.Parse(server.URL + "/")
			require.NoError(t, err)

			e := newTestExporter(cfg)
			e.Client = newTestClient(t, baseURL)

			start := time.Now()
			_, err = fetch(e, context.Background())
			elapsed := time.Since(start)

			require.Error(t, err)
			assert.Less(t, elapsed, blockFor/2, "sibling request was not cancelled after the first error")
		})
	}
}

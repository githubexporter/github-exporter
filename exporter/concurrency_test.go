package exporter

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"

	"github.com/githubexporter/github-exporter/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newConcurrencyTestServer serves a fixed set of repositories, owned by
// "owner", for the repo, user and organisation endpoints.
func newConcurrencyTestServer(t *testing.T, repoNames []string) *httptest.Server {
	t.Helper()

	repoJSON := func(name string) string {
		return fmt.Sprintf(`{"name":%q,"full_name":"owner/%s","owner":{"login":"owner"}}`, name, name)
	}

	listed := make([]string, len(repoNames))
	for i, n := range repoNames {
		listed[i] = repoJSON(n)
	}
	list := "[" + strings.Join(listed, ",") + "]"

	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/owner/{repo}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, repoJSON(r.PathValue("repo")))
	})
	mux.HandleFunc("GET /repos/owner/{repo}/pulls", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "[]")
	})
	mux.HandleFunc("GET /users/owner/repos", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, list)
	})
	mux.HandleFunc("GET /orgs/owner/repos", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, list)
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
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

	server := newConcurrencyTestServer(t, repoNames)
	baseURL, err := url.Parse(server.URL + "/")
	require.NoError(t, err)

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
			e := newTestExporter(cfg)
			e.Client = newTestClient(t, baseURL)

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

package exporter

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/githubexporter/github-exporter/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

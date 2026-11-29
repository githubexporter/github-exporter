package exporter

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/go-github/v76/github"
	"github.com/prometheus/client_golang/prometheus"
	log "github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"
)

// Describe - loops through the API metrics and passes them to prometheus.Describe
func (e *Exporter) Describe(ch chan<- *prometheus.Desc) {
	for _, m := range e.APIMetrics {
		ch <- m
	}
}

// Collect function, called on by Prometheus Client library
// This function is called when a scrape is performed on the /metrics endpoint
func (e *Exporter) Collect(ch chan<- prometheus.Metric) {
	ctx := context.Background()

	log.Info("collecting metrics")
	var data []*Datum

	repoMetrics, err := e.getRepoMetrics(ctx)
	if err != nil {
		log.Errorf("getting repository metrics: %v", err)
		return
	}

	data = append(data, repoMetrics...)

	userMetrics, err := e.getUserMetrics(ctx)
	if err != nil {
		log.Errorf("getting user metrics: %v", err)
		return
	}

	data = append(data, userMetrics...)

	orgMetrics, err := e.getOrgMetrics(ctx)
	if err != nil {
		log.Errorf("getting organisation metrics: %v", err)
		return
	}

	data = append(data, orgMetrics...)

	r, err := e.getRateLimits(ctx)
	if err != nil {
		log.Errorf("getting rate limit metrics: %v", err)
		return
	}

	// Refresh client if rate limit threshold enabled
	e.rateLimitRefresh(r)

	// Set prometheus gauge metrics using the data gathered
	err = e.processMetrics(data, r, ch)
	if err != nil {
		log.Errorf("processing metrics: %v", err)
	}
}

func (e *Exporter) getRateLimits(ctx context.Context) (*[]RateLimit, error) {
	if !e.GitHubRateLimitEnabled {
		return nil, nil
	}

	log.Debug("fetching rate limits")
	rates, _, err := e.client().RateLimit.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetching rate limits: %w", err)
	}
	// A successful response isn't guaranteed to include the resources object
	if rates == nil {
		return nil, fmt.Errorf("fetching rate limits: response did not include rate limit data")
	}

	rateLimits := map[string]*github.Rate{
		"actions_runner_registration": rates.ActionsRunnerRegistration,
		"audit_log":                   rates.AuditLog,
		"code_scanning_upload":        rates.CodeScanningUpload,
		"code_search":                 rates.CodeSearch,
		"core":                        rates.Core,
		"dependency_snapshots":        rates.DependencySnapshots,
		"graphql":                     rates.GraphQL,
		"integration_manifest":        rates.IntegrationManifest,
		"scim":                        rates.SCIM,
		"search":                      rates.Search,
		"source_import":               rates.SourceImport,
	}

	var rls []RateLimit

	for resource, rate := range rateLimits {
		if rate == nil {
			continue
		}
		r := RateLimit{
			Resource:  resource,
			Limit:     float64(rate.Limit),
			Remaining: float64(rate.Remaining),
			Reset:     float64(rate.Reset.Unix()),
		}
		rls = append(rls, r)
	}

	return &rls, nil
}

func (e *Exporter) rateLimitRefresh(rates *[]RateLimit) {
	if e.GitHubRateLimit <= 0 || rates == nil {
		return
	}

	for _, rl := range *rates {
		if rl.Resource == "core" && rl.Remaining <= e.GitHubRateLimit {
			log.Infof("GitHub API core rate limit is low (%.0f remaining, threshold: %.0f)", rl.Remaining, e.GitHubRateLimit)
			if !e.GitHubApp {
				log.Warn("GITHUB_RATE_LIMIT threshold breached but GitHub App auth is not configured; cannot refresh token automatically")
				return
			}

			log.Info("Refreshing GitHub App installation token due to low rate limit")
			newClient, err := e.GetClient()
			if err != nil {
				log.Errorf("refreshing GitHub App client after low rate limit: %v", err)
				return
			}

			e.setClient(newClient)
			return
		}
	}
}

// getRepoMetrics fetches metrics for the configured repositories
func (e *Exporter) getRepoMetrics(ctx context.Context) ([]*Datum, error) {
	var (
		data []*Datum
		mu   sync.Mutex
	)

	gRepos, rCtx := errgroup.WithContext(ctx)
	gRepos.SetLimit(e.FetchReposConcurrency)

	for _, m := range e.Repositories {
		gRepos.Go(func() error {
			// Split the repository string into owner and name
			parts := strings.Split(m, "/")
			if len(parts) != 2 {
				return fmt.Errorf("invalid repository format: %s", m)
			}

			log.Debugf("Fetching data for repository: %s", m)
			repo, _, err := e.client().Repositories.Get(rCtx, parts[0], parts[1])
			if err != nil {
				return fmt.Errorf("fetching repository data: %v", err)
			}

			d, err := e.parseRepo(rCtx, *repo)
			if err != nil {
				return fmt.Errorf("parsing repository data: %v", err)
			}

			mu.Lock()
			data = append(data, d)
			mu.Unlock()
			return nil
		})
	}

	err := gRepos.Wait()
	if err != nil {
		return nil, fmt.Errorf("processing repositories: %v", err)
	}

	return data, nil
}

// getUserMetrics fetches metrics for the configured users
func (e *Exporter) getUserMetrics(ctx context.Context) ([]*Datum, error) {
	var (
		data []*Datum
		mu   sync.Mutex
	)

	gUsers, uCtx := errgroup.WithContext(ctx)
	gUsers.SetLimit(e.FetchUsersConcurrency)

	for _, m := range e.Users {
		gUsers.Go(func() error {
			log.Debugf("Fetching data for user: %s", m)
			repos, _, err := e.client().Repositories.ListByUser(uCtx, m, nil)
			if err != nil {
				return fmt.Errorf("fetching user data: %v", err)
			}

			for _, repo := range repos {
				d, err := e.parseListedRepo(uCtx, repo)
				if err != nil {
					return fmt.Errorf("parsing user repository data: %v", err)
				}

				mu.Lock()
				data = append(data, d)
				mu.Unlock()
			}
			return nil
		})
	}

	err := gUsers.Wait()
	if err != nil {
		return nil, fmt.Errorf("processing users: %v", err)
	}

	return data, nil
}

// getOrgMetrics fetches metrics for the configured organisations
func (e *Exporter) getOrgMetrics(ctx context.Context) ([]*Datum, error) {
	var (
		data []*Datum
		mu   sync.Mutex
	)

	gOrgs, oCtx := errgroup.WithContext(ctx)
	gOrgs.SetLimit(e.FetchOrgsConcurrency)

	for _, m := range e.Organisations {
		gOrgs.Go(func() error {
			log.Debugf("Fetching data for organisation: %s", m)
			repos, _, err := e.client().Repositories.ListByOrg(oCtx, m, nil)
			if err != nil {
				return fmt.Errorf("fetching organisation data: %v", err)
			}

			gRepos, rCtx := errgroup.WithContext(oCtx)
			gRepos.SetLimit(e.FetchOrgReposConcurrency)

			for _, repo := range repos {
				gRepos.Go(func() error {
					d, err := e.parseListedRepo(rCtx, repo)
					if err != nil {
						return fmt.Errorf("parsing organisation repository data: %w", err)
					}

					mu.Lock()
					data = append(data, d)
					mu.Unlock()
					return nil
				})
			}

			err = gRepos.Wait()
			if err != nil {
				return fmt.Errorf("processing organisation repositories: %v", err)
			}
			return nil
		})
	}

	err := gOrgs.Wait()
	if err != nil {
		return nil, fmt.Errorf("processing organisations: %v", err)
	}

	return data, nil
}

// parseListedRepo fetches the full repository before parsing it, as list
// endpoints omit fields such as subscribers_count
func (e *Exporter) parseListedRepo(ctx context.Context, repo *github.Repository) (*Datum, error) {
	log.Debugf("Fetching data for repository: %s", repo.GetFullName())
	fullRepo, _, err := e.client().Repositories.Get(ctx, repo.GetOwner().GetLogin(), repo.GetName())
	if err != nil {
		return nil, fmt.Errorf("fetching repository data: %w", err)
	}

	return e.parseRepo(ctx, *fullRepo)
}

func (e *Exporter) parseRepo(ctx context.Context, repo github.Repository) (*Datum, error) {
	var releases []Release
	var pulls []Pull

	repoOwner := repo.GetOwner().GetLogin()
	repoName := repo.GetName()

	if e.FetchRepoReleasesEnabled {
		log.Debugf("Fetching releases for repository: %s/%s", repoOwner, repoName)
		rel, _, err := e.client().Repositories.ListReleases(ctx, repoOwner, repoName, nil)
		if err != nil {
			return nil, fmt.Errorf("listing releases: %w", err)
		}

		for _, release := range rel {
			var assets []Asset
			for _, asset := range release.Assets {
				a := Asset{
					Name:      asset.GetName(),
					Size:      asset.GetSize(),
					Downloads: asset.GetDownloadCount(),
					CreatedAt: asset.GetCreatedAt().Format(time.RFC3339),
				}
				assets = append(assets, a)
			}

			r := Release{
				Name:   release.GetName(),
				Tag:    release.GetTagName(),
				Assets: assets,
			}
			releases = append(releases, r)
		}
	}

	log.Debugf("Fetching pull requests for repository: %s/%s", repoOwner, repoName)
	pullRequests, _, err := e.client().PullRequests.List(ctx, repoOwner, repoName, nil)
	if err != nil {
		return nil, fmt.Errorf("fetching pull requests: %w", err)
	}
	for _, pr := range pullRequests {
		p := Pull{
			Url: pr.GetURL(),
			User: User{
				Login: pr.GetUser().GetLogin(),
			},
		}
		pulls = append(pulls, p)
	}

	d := &Datum{
		Name: repo.GetName(),
		Owner: User{
			Login: repo.GetOwner().GetLogin(),
		},
		License: License{
			Key: repo.GetLicense().GetKey(),
		},
		Language:   repo.GetLanguage(),
		Archived:   repo.GetArchived(),
		Private:    repo.GetPrivate(),
		Fork:       repo.GetFork(),
		Forks:      repo.GetForksCount(),
		Stars:      repo.GetStargazersCount(),
		OpenIssues: repo.GetOpenIssuesCount(),
		Watchers:   repo.GetSubscribersCount(),
		Size:       repo.GetSize(),
		Releases:   releases,
		Pulls:      pulls,
	}

	return d, nil
}

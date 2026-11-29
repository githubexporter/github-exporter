package exporter

import (
	"fmt"
	"strconv"

	"github.com/githubexporter/github-exporter/config"

	"github.com/prometheus/client_golang/prometheus"
)

// NewExporter returns an Exporter for cfg with its metrics and GitHub client set up.
func NewExporter(cfg *config.Config) (*Exporter, error) {
	client, err := cfg.GetClient()
	if err != nil {
		return nil, fmt.Errorf("getting client: %w", err)
	}

	return &Exporter{
		APIMetrics: AddMetrics(cfg),
		Config:     *cfg,
		Client:     client,
	}, nil
}

// repoLabels are the labels shared by the per-repository gauges. Their values
// come from Datum.repoLabelValues, in the same order.
var repoLabels = []string{"repo", "user", "private", "fork", "archived", "license", "language"}

// AddMetrics - Adds all the metrics to a map of strings, returns the map.
func AddMetrics(cfg *config.Config) map[string]*prometheus.Desc {
	APIMetrics := make(map[string]*prometheus.Desc)

	APIMetrics["Stars"] = prometheus.NewDesc(
		prometheus.BuildFQName("github", "repo", "stars"),
		"Total number of Stars for given repository",
		repoLabels, nil,
	)
	APIMetrics["OpenIssues"] = prometheus.NewDesc(
		prometheus.BuildFQName("github", "repo", "open_issues"),
		"Total number of open issues for given repository",
		repoLabels, nil,
	)
	APIMetrics["PullRequestCount"] = prometheus.NewDesc(
		prometheus.BuildFQName("github", "repo", "pull_request_count"),
		"Total number of pull requests for given repository",
		[]string{"repo", "user"}, nil,
	)
	APIMetrics["Watchers"] = prometheus.NewDesc(
		prometheus.BuildFQName("github", "repo", "watchers"),
		"Total number of watchers/subscribers for given repository",
		repoLabels, nil,
	)
	APIMetrics["Forks"] = prometheus.NewDesc(
		prometheus.BuildFQName("github", "repo", "forks"),
		"Total number of forks for given repository",
		repoLabels, nil,
	)
	APIMetrics["Size"] = prometheus.NewDesc(
		prometheus.BuildFQName("github", "repo", "size_kb"),
		"Size in KB for given repository",
		repoLabels, nil,
	)
	APIMetrics["Releases"] = prometheus.NewDesc(
		prometheus.BuildFQName("github", "repo", "releases"),
		"Total number of releases for given repository",
		[]string{"repo", "user"}, nil,
	)
	APIMetrics["ReleaseDownloads"] = prometheus.NewDesc(
		prometheus.BuildFQName("github", "repo", "release_downloads"),
		"Download count for a given release",
		[]string{"repo", "user", "release", "name", "tag", "created_at"}, nil,
	)

	if cfg.GitHubRateLimitEnabled {
		rateLimitLabels := []string{"resource"}
		// Only add the account_name label when set, so existing series are unchanged
		if cfg.AccountName != "" {
			rateLimitLabels = append(rateLimitLabels, "account_name")
		}
		APIMetrics["Limit"] = prometheus.NewDesc(
			prometheus.BuildFQName("github", "rate", "limit"),
			"Number of API queries allowed in a 60 minute window",
			rateLimitLabels, nil,
		)
		APIMetrics["Remaining"] = prometheus.NewDesc(
			prometheus.BuildFQName("github", "rate", "remaining"),
			"Number of API queries remaining in the current window",
			rateLimitLabels, nil,
		)
		APIMetrics["Reset"] = prometheus.NewDesc(
			prometheus.BuildFQName("github", "rate", "reset"),
			"The time at which the current rate limit window resets in UTC epoch seconds",
			rateLimitLabels, nil,
		)
	}

	return APIMetrics
}

// processMetrics - processes the response data and sets the metrics using it as a source
func (e *Exporter) processMetrics(data []*Datum, rates []RateLimit, ch chan<- prometheus.Metric) {
	processed := make(map[string]struct{})

	for _, x := range data {
		// Repositories can be listed more than once, e.g. via REPOS and ORGS
		repo := x.Owner.Login + "/" + x.Name
		if _, ok := processed[repo]; ok {
			continue
		}
		processed[repo] = struct{}{}

		labels := x.repoLabelValues()
		e.gauge(ch, "Stars", float64(x.Stars), labels...)
		e.gauge(ch, "Forks", float64(x.Forks), labels...)
		e.gauge(ch, "Watchers", float64(x.Watchers), labels...)
		e.gauge(ch, "Size", float64(x.Size), labels...)

		// Only report a release count when releases were fetched, so a
		// disabled fetch isn't reported as zero releases
		if e.FetchRepoReleasesEnabled {
			e.gauge(ch, "Releases", float64(len(x.Releases)), x.Name, x.Owner.Login)
		}

		for _, release := range x.Releases {
			for _, asset := range release.Assets {
				e.gauge(ch, "ReleaseDownloads", float64(asset.Downloads), x.Name, x.Owner.Login, release.Name, asset.Name, release.Tag, asset.CreatedAt)
			}
		}

		// GitHub's open issue count includes open pull requests
		e.gauge(ch, "OpenIssues", float64(x.OpenIssues-len(x.Pulls)), labels...)
		e.gauge(ch, "PullRequestCount", float64(len(x.Pulls)), x.Name, x.Owner.Login)
	}

	// Set Rate limit stats
	if !e.GitHubRateLimitEnabled {
		return
	}
	for _, r := range rates {
		labels := []string{r.Resource}
		if e.AccountName != "" {
			labels = append(labels, e.AccountName)
		}
		e.gauge(ch, "Limit", r.Limit, labels...)
		e.gauge(ch, "Remaining", r.Remaining, labels...)
		e.gauge(ch, "Reset", r.Reset, labels...)
	}
}

// gauge sends a gauge for the named metric in APIMetrics.
func (e *Exporter) gauge(ch chan<- prometheus.Metric, name string, value float64, labels ...string) {
	ch <- prometheus.MustNewConstMetric(e.APIMetrics[name], prometheus.GaugeValue, value, labels...)
}

// repoLabelValues returns the values for repoLabels.
func (d *Datum) repoLabelValues() []string {
	return []string{
		d.Name,
		d.Owner.Login,
		strconv.FormatBool(d.Private),
		strconv.FormatBool(d.Fork),
		strconv.FormatBool(d.Archived),
		d.License.Key,
		d.Language,
	}
}

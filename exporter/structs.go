// Package exporter implements a Prometheus collector for GitHub repository
// and API rate limit metrics.
package exporter

import (
	"sync"

	"github.com/githubexporter/github-exporter/config"

	"github.com/google/go-github/v88/github"
	"github.com/prometheus/client_golang/prometheus"
)

// Exporter is used to store Metrics data and embeds the config struct.
// This is done so that the relevant functions have easy access to the
// user defined runtime configuration when the Collect method is called.
//
// Collect can run concurrently for overlapping scrapes, so once the exporter
// is registered, Client must only be read through client() and replaced
// through setClient().
type Exporter struct {
	APIMetrics map[string]*prometheus.Desc
	Client     *github.Client
	clientMu   sync.RWMutex
	config.Config
}

// client returns the current GitHub client.
func (e *Exporter) client() *github.Client {
	e.clientMu.RLock()
	defer e.clientMu.RUnlock()
	return e.Client
}

// setClient replaces the GitHub client used by subsequent requests.
func (e *Exporter) setClient(c *github.Client) {
	e.clientMu.Lock()
	defer e.clientMu.Unlock()
	e.Client = c
}

// Datum holds the data gathered for a single repository
type Datum struct {
	Name       string
	Owner      User
	License    License
	Language   string
	Archived   bool
	Private    bool
	Fork       bool
	Forks      int
	Stars      int
	OpenIssues int
	Watchers   int
	Size       int
	Releases   []Release
	Pulls      []Pull
}

// License is a repository's license
type License struct {
	Key string
}

// Release is a published release of a repository
type Release struct {
	Name   string
	Assets []Asset
	Tag    string
}

// Pull is an open pull request on a repository
type Pull struct {
	URL  string
	User User
}

// User is a GitHub user or organisation
type User struct {
	Login string
}

// Asset is a file attached to a release
type Asset struct {
	Name      string
	Size      int
	Downloads int
	CreatedAt string
}

// RateLimit is used to store rate limit data into a struct
// This data is later represented as a metric, captured at the end of a scrape
type RateLimit struct {
	Resource  string
	Limit     float64
	Remaining float64
	Reset     float64
}

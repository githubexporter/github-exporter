package exporter

import (
	"sync"

	"github.com/githubexporter/github-exporter/config"

	"github.com/google/go-github/v76/github"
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

// Data is used to store an array of Datums.
// This is useful for the JSON array detection
type Data []Datum

// Datum is used to store data from all the relevant endpoints in the API
type Datum struct {
	Name       string  `json:"name"`
	Owner      User    `json:"owner"`
	License    License `json:"license"`
	Language   string  `json:"language"`
	Archived   bool    `json:"archived"`
	Private    bool    `json:"private"`
	Fork       bool    `json:"fork"`
	Forks      int     `json:"forks"`
	Stars      int     `json:"stargazers_count"`
	OpenIssues int     `json:"open_issues"`
	Watchers   int     `json:"subscribers_count"`
	Size       int     `json:"size"`
	Releases   []Release
	Pulls      []Pull
}

type License struct {
	Key string `json:"key"`
}

type Release struct {
	Name   string  `json:"name"`
	Assets []Asset `json:"assets"`
	Tag    string  `json:"tag_name"`
}

type Pull struct {
	Url  string `json:"url"`
	User User
}

type User struct {
	Login string `json:"login"`
}

type Asset struct {
	Name      string `json:"name"`
	Size      int    `json:"size"`
	Downloads int    `json:"download_count"`
	CreatedAt string `json:"created_at"`
}

// RateLimit is used to store rate limit data into a struct
// This data is later represented as a metric, captured at the end of a scrape
type RateLimit struct {
	Resource  string
	Limit     float64
	Remaining float64
	Reset     float64
}

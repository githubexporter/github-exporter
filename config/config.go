// Package config loads the exporter's runtime configuration from the
// environment and builds the GitHub API client from it.
package config

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/gofri/go-github-pagination/githubpagination"
	"github.com/google/go-github/v88/github"
	"github.com/kelseyhightower/envconfig"
	log "github.com/sirupsen/logrus"
)

// DefaultAPIURL is the public GitHub API, used unless API_URL points at a
// GitHub Enterprise Server instance. Keep in sync with Config.APIURL's default.
const DefaultAPIURL = "https://api.github.com"

// Config struct holds runtime configuration required for the application
type Config struct {
	MetricsPath              string   `envconfig:"METRICS_PATH" required:"false" default:"/metrics"`
	ListenPort               string   `envconfig:"LISTEN_PORT" required:"false" default:"9171"`
	LogLevel                 string   `envconfig:"LOG_LEVEL" required:"false" default:"INFO"`
	APIURL                   *url.URL `envconfig:"API_URL" required:"false" default:"https://api.github.com"`
	Repositories             []string `envconfig:"REPOS" required:"false"`
	Organisations            []string `envconfig:"ORGS" required:"false"`
	Users                    []string `envconfig:"USERS" required:"false"`
	GitHubResultsPerPage     int      `envconfig:"GITHUB_RESULTS_PER_PAGE" required:"false" default:"100"`
	GithubToken              string   `envconfig:"GITHUB_TOKEN" required:"false"`
	GithubTokenFile          string   `envconfig:"GITHUB_TOKEN_FILE" required:"false"`
	GitHubApp                bool     `envconfig:"GITHUB_APP" required:"false" default:"false"`
	GitHubRateLimitEnabled   bool     `envconfig:"GITHUB_RATE_LIMIT_ENABLED" required:"false" default:"true"`
	GitHubRateLimit          float64  `envconfig:"GITHUB_RATE_LIMIT" required:"false" default:"0"`
	AccountName              string   `envconfig:"ACCOUNT_NAME" required:"false"`
	FetchRepoReleasesEnabled bool     `envconfig:"FETCH_REPO_RELEASES_ENABLED" required:"false" default:"true"`
	FetchOrgsConcurrency     int      `envconfig:"FETCH_ORGS_CONCURRENCY" required:"false" default:"1"`
	FetchOrgReposConcurrency int      `envconfig:"FETCH_ORG_REPOS_CONCURRENCY" required:"false" default:"1"`
	FetchReposConcurrency    int      `envconfig:"FETCH_REPOS_CONCURRENCY" required:"false" default:"1"`
	FetchUsersConcurrency    int      `envconfig:"FETCH_USERS_CONCURRENCY" required:"false" default:"1"`
	*GitHubAppConfig         `ignored:"true"`
}

// GitHubAppConfig holds the credentials used when GITHUB_APP is enabled
type GitHubAppConfig struct {
	GitHubAppKeyPath        string `envconfig:"GITHUB_APP_KEY_PATH" required:"false" default:""`
	GitHubAppID             int64  `envconfig:"GITHUB_APP_ID" required:"false" default:""`
	GitHubAppInstallationID int64  `envconfig:"GITHUB_APP_INSTALLATION_ID" required:"false" default:""`
}

// Init populates the Config struct based on environmental runtime configuration
func Init() (*Config, error) {
	var cfg Config
	if err := envconfig.Process("", &cfg); err != nil {
		return nil, fmt.Errorf("processing envconfig: %w", err)
	}

	// Parse and set log level
	level, err := log.ParseLevel(cfg.LogLevel)
	if err != nil {
		return nil, fmt.Errorf("parsing log level: %w", err)
	}
	log.SetLevel(level)

	// Trim whitespace from repositories, organisations, and users
	cfg.Repositories = mapSlice(cfg.Repositories, strings.TrimSpace)
	cfg.Organisations = mapSlice(cfg.Organisations, strings.TrimSpace)
	cfg.Users = mapSlice(cfg.Users, strings.TrimSpace)

	// Process GitHub App config if enabled
	if cfg.GitHubApp {
		var appCfg GitHubAppConfig
		if err := envconfig.Process("", &appCfg); err != nil {
			return nil, fmt.Errorf("processing GitHub App envconfig: %w", err)
		}
		cfg.GitHubAppConfig = &appCfg
	}

	// Read token from file if not set directly
	if cfg.GithubToken == "" && cfg.GithubTokenFile != "" {
		tokenBytes, err := os.ReadFile(cfg.GithubTokenFile)
		if err != nil {
			return nil, fmt.Errorf("reading GitHub token from file: %w", err)
		}
		cfg.GithubToken = strings.TrimSpace(string(tokenBytes))
	}

	return &cfg, nil
}

// GetClient builds a paginating GitHub client, authenticated with either the
// GitHub App installation or the token, and pointed at APIURL.
func (c *Config) GetClient() (*github.Client, error) {
	transport := http.DefaultTransport

	// Add custom transport for GitHub App authentication if enabled
	if c.GitHubApp {
		itr, err := ghinstallation.NewKeyFromFile(
			transport,
			c.GitHubAppID,
			c.GitHubAppInstallationID,
			c.GitHubAppKeyPath,
		)
		if err != nil {
			return nil, fmt.Errorf("creating GitHub App installation transport: %w", err)
		}

		if c.APIURL != nil && c.APIURL.String() != DefaultAPIURL {
			itr.BaseURL = c.APIURL.String()
		}

		transport = itr
	}

	paginator := githubpagination.NewClient(transport,
		githubpagination.WithPerPage(c.GitHubResultsPerPage),
	)

	opts := []github.ClientOptionsFunc{github.WithHTTPClient(paginator)}

	if c.APIURL != nil && c.APIURL.String() != DefaultAPIURL {
		opts = append(opts, github.WithEnterpriseURLs(c.APIURL.String(), c.APIURL.String()))
	}

	if c.GithubToken != "" {
		opts = append(opts, github.WithAuthToken(c.GithubToken))
	}

	client, err := github.NewClient(opts...)
	if err != nil {
		return nil, fmt.Errorf("creating GitHub client: %w", err)
	}

	return client, nil
}

// mapSlice applies a function to each element of a slice and returns a new slice with the results.
func mapSlice[T any, M any](input []T, f func(T) M) []M {
	result := make([]M, len(input))
	for i, e := range input {
		result[i] = f(e)
	}
	return result
}

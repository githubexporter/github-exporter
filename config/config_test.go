package config

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/gofri/go-github-pagination/githubpagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfig(t *testing.T) {
	tests := []struct {
		name        string
		envVars     map[string]string
		expectedCfg *Config
		expectedErr error
	}{
		{
			name: "default config",
			expectedCfg: &Config{
				MetricsPath: "/metrics",
				ListenPort:  "9171",
				LogLevel:    "INFO",
				APIURL: &url.URL{
					Scheme: "https",
					Host:   "api.github.com",
				},
				Repositories:             []string{},
				Organisations:            []string{},
				Users:                    []string{},
				GitHubResultsPerPage:     100,
				GithubToken:              "",
				GithubTokenFile:          "",
				GitHubApp:                false,
				GitHubAppConfig:          nil,
				GitHubRateLimitEnabled:   true,
				GitHubRateLimit:          0,
				FetchRepoReleasesEnabled: true,
				FetchOrgsConcurrency:     1,
				FetchOrgReposConcurrency: 1,
				FetchReposConcurrency:    1,
				FetchUsersConcurrency:    1,
			},
			expectedErr: nil,
		},
		{
			name: "non-default config",
			envVars: map[string]string{
				"METRICS_PATH":                "/otherendpoint",
				"LISTEN_PORT":                 "1111",
				"LOG_LEVEL":                   "DEBUG",
				"API_URL":                     "https://example.com",
				"REPOS":                       "repo1, repo2",
				"ORGS":                        "org1,org2 ",
				"USERS":                       " user1, user2 ",
				"GITHUB_RESULTS_PER_PAGE":     "50",
				"GITHUB_TOKEN":                "token",
				"GITHUB_RATE_LIMIT_ENABLED":   "false",
				"ACCOUNT_NAME":                "my-account",
				"FETCH_REPO_RELEASES_ENABLED": "false",
				"FETCH_ORGS_CONCURRENCY":      "2",
				"FETCH_ORG_REPOS_CONCURRENCY": "3",
				"FETCH_REPOS_CONCURRENCY":     "4",
				"FETCH_USERS_CONCURRENCY":     "5",
			},
			expectedCfg: &Config{
				MetricsPath: "/otherendpoint",
				ListenPort:  "1111",
				LogLevel:    "DEBUG",
				APIURL: &url.URL{
					Scheme: "https",
					Host:   "example.com",
				},
				Repositories: []string{
					"repo1",
					"repo2",
				},
				Organisations: []string{
					"org1",
					"org2",
				},
				Users: []string{
					"user1",
					"user2",
				},
				GitHubResultsPerPage:     50,
				GithubToken:              "token",
				GithubTokenFile:          "",
				GitHubApp:                false,
				GitHubAppConfig:          nil,
				GitHubRateLimitEnabled:   false,
				GitHubRateLimit:          0,
				AccountName:              "my-account",
				FetchRepoReleasesEnabled: false,
				FetchOrgsConcurrency:     2,
				FetchOrgReposConcurrency: 3,
				FetchReposConcurrency:    4,
				FetchUsersConcurrency:    5,
			},
			expectedErr: nil,
		},
		{
			name: "github rate limit threshold config",
			envVars: map[string]string{
				"GITHUB_RATE_LIMIT": "15000",
			},
			expectedCfg: &Config{
				MetricsPath: "/metrics",
				ListenPort:  "9171",
				LogLevel:    "INFO",
				APIURL: &url.URL{
					Scheme: "https",
					Host:   "api.github.com",
				},
				Repositories:             []string{},
				Organisations:            []string{},
				Users:                    []string{},
				GitHubResultsPerPage:     100,
				GithubToken:              "",
				GithubTokenFile:          "",
				GitHubApp:                false,
				GitHubAppConfig:          nil,
				GitHubRateLimitEnabled:   true,
				GitHubRateLimit:          15000,
				FetchRepoReleasesEnabled: true,
				FetchOrgsConcurrency:     1,
				FetchOrgReposConcurrency: 1,
				FetchReposConcurrency:    1,
				FetchUsersConcurrency:    1,
			},
			expectedErr: nil,
		},
		{
			name:        "invalid url",
			expectedCfg: nil,
			envVars: map[string]string{
				"API_URL": "://invalid-url",
			},
			expectedErr: errors.New("processing envconfig: envconfig.Process: assigning API_URL to APIURL: converting '://invalid-url' to type url.URL. details: parse \"://invalid-url\": missing protocol scheme"),
		},
		{
			name:        "invalid github app id",
			expectedCfg: nil,
			envVars: map[string]string{
				"GITHUB_APP":    "true",
				"GITHUB_APP_ID": "not-an-integer",
			},
			expectedErr: errors.New("processing GitHub App envconfig: envconfig.Process: assigning GITHUB_APP_ID to GitHubAppID: converting 'not-an-integer' to type int64. details: strconv.ParseInt: parsing \"not-an-integer\": invalid syntax"),
		},
		{
			name:        "invalid log level",
			expectedCfg: nil,
			envVars: map[string]string{
				"LOG_LEVEL": "boop",
			},
			expectedErr: errors.New("parsing log level: not a valid logrus Level: \"boop\""),
		},
		{
			name: "github token file not found",
			envVars: map[string]string{
				"GITHUB_TOKEN_FILE": "/non/existent/file",
			},
			expectedCfg: nil,
			expectedErr: errors.New("reading GitHub token from file: open /non/existent/file: no such file or directory"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.envVars {
				t.Setenv(k, v)
			}

			cfg, err := Init()

			if tt.expectedErr != nil {
				assert.EqualError(t, err, tt.expectedErr.Error())
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.expectedCfg, cfg)
		})
	}
}

func TestGetClient(t *testing.T) {
	tests := []struct {
		name         string
		envVars      map[string]string
		expectedHost string
		expectedPath string
		expectedErr  error
	}{
		{
			name:         "default config",
			expectedHost: "api.github.com",
			expectedPath: "/",
			expectedErr:  nil,
		},
		{
			name: "non-default config",
			envVars: map[string]string{
				"METRICS_PATH":                "/otherendpoint",
				"LISTEN_PORT":                 "1111",
				"LOG_LEVEL":                   "DEBUG",
				"API_URL":                     "https://example.com",
				"REPOS":                       "repo1, repo2",
				"ORGS":                        "org1,org2 ",
				"USERS":                       " user1, user2 ",
				"GITHUB_RESULTS_PER_PAGE":     "50",
				"GITHUB_TOKEN":                "token",
				"GITHUB_RATE_LIMIT_ENABLED":   "false",
				"FETCH_REPO_RELEASES_ENABLED": "false",
				"FETCH_ORGS_CONCURRENCY":      "2",
				"FETCH_ORG_REPOS_CONCURRENCY": "3",
				"FETCH_REPOS_CONCURRENCY":     "4",
				"FETCH_USERS_CONCURRENCY":     "5",
			},
			expectedHost: "example.com",
			expectedPath: "/api/v3/",
			expectedErr:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.envVars {
				t.Setenv(k, v)
			}

			cfg, _ := Init()
			client, _ := cfg.GetClient()

			baseURL, err := url.Parse(client.BaseURL())
			require.NoError(t, err)
			assert.Equal(t, tt.expectedHost, baseURL.Host)
			assert.Equal(t, tt.expectedPath, baseURL.Path)
		})
	}
}

func TestGetClientGitHubAppEnterpriseTransportBaseURL(t *testing.T) {
	privateKeyPath := writeTempPrivateKeyFile(t)

	t.Setenv("GITHUB_APP", "true")
	t.Setenv("GITHUB_APP_KEY_PATH", privateKeyPath)
	t.Setenv("GITHUB_APP_ID", "1")
	t.Setenv("GITHUB_APP_INSTALLATION_ID", "999999")
	t.Setenv("API_URL", "https://github.enterprise.test/api/v3")

	cfg, err := Init()
	assert.NoError(t, err)

	client, err := cfg.GetClient()
	assert.NoError(t, err)

	paginator, ok := client.Client().Transport.(*githubpagination.GitHubPagination)
	if !assert.True(t, ok) {
		return
	}

	installationTransport, ok := paginator.Base.(*ghinstallation.Transport)
	if !assert.True(t, ok) {
		return
	}

	assert.Equal(t, "https://github.enterprise.test/api/v3", installationTransport.BaseURL)
}

func writeTempPrivateKeyFile(t *testing.T) string {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating rsa key: %v", err)
	}

	keyPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})

	path := filepath.Join(t.TempDir(), "github-app-private-key.pem")
	if err := os.WriteFile(path, keyPEM, 0o600); err != nil {
		t.Fatalf("writing private key file: %v", err)
	}

	return path
}

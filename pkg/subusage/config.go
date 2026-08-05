package subusage

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"time"
)

// Credential is provider authentication supplied explicitly by the consumer.
// Secret values are used only in request headers or bodies and are never copied
// into snapshots or error messages.
type Credential struct {
	AccessToken  string
	RefreshToken string
	ClientId     string
	ClientSecret string
	ExpiresAt    time.Time
}

// CredentialReader resolves a provider credential without environment-variable
// discovery. Implementations commonly read an operating-system credential store.
type CredentialReader interface {
	Credential(context.Context, string) (Credential, error)
}

// CredentialReaderFunc adapts a function to CredentialReader.
type CredentialReaderFunc func(context.Context, string) (Credential, error)

// Credential implements CredentialReader.
func (reader CredentialReaderFunc) Credential(context context.Context, provider string) (Credential, error) {
	return reader(context, provider)
}

// CredentialWriter persists refreshed credentials only when explicitly enabled.
type CredentialWriter interface {
	WriteCredential(context.Context, string, Credential) error
}

// Paths identifies provider-owned local state. Empty fields use documented
// paths beneath Config.HomeDirectory.
type Paths struct {
	CodexSessions      string
	ClaudeDesktopUsage string
	XaiCredentials     string
	KimiCredentials    string
	GeminiCredentials  string
}

// Config wires all filesystem, credential, HTTP, and cadence dependencies.
// HomeDirectory or HomeResolver is required; HOME is never read.
type Config struct {
	HomeDirectory         string
	HomeResolver          func() (string, error)
	Paths                 Paths
	Credentials           CredentialReader
	CredentialWriter      CredentialWriter
	AllowCredentialWrites bool
	HttpClient            *http.Client
	PollInterval          time.Duration
	IdleInterval          time.Duration
	IdleWindow            time.Duration
	Now                   func() time.Time
}

type settings struct {
	home        string
	paths       Paths
	credentials CredentialReader
	writer      CredentialWriter
	allowWrites bool
	httpClient  *http.Client
	poll        time.Duration
	idle        time.Duration
	idleWindow  time.Duration
	now         func() time.Time
}

func normalizeConfig(config Config) (settings, error) {
	home, err := configuredHome(config)
	if err != nil {
		return settings{}, err
	}
	paths := defaultPaths(home, config.Paths)
	client := config.HttpClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return settings{
		home: home, paths: paths, credentials: config.Credentials,
		writer: config.CredentialWriter, allowWrites: config.AllowCredentialWrites,
		httpClient: client, poll: positive(config.PollInterval, time.Minute),
		idle:       positive(config.IdleInterval, 5*time.Minute),
		idleWindow: positive(config.IdleWindow, 5*time.Minute), now: nowFunc(config.Now),
	}, nil
}

func configuredHome(config Config) (string, error) {
	if config.HomeDirectory != "" {
		return filepath.Clean(config.HomeDirectory), nil
	}
	if config.HomeResolver == nil {
		return "", errors.New("subusage: HomeDirectory or HomeResolver is required")
	}
	home, err := config.HomeResolver()
	if err != nil {
		return "", errors.New("subusage: resolve home directory")
	}
	if home == "" {
		return "", errors.New("subusage: home resolver returned an empty path")
	}
	return filepath.Clean(home), nil
}

func defaultPaths(home string, paths Paths) Paths {
	paths.CodexSessions = pathOr(paths.CodexSessions, filepath.Join(home, ".codex", "sessions"))
	paths.ClaudeDesktopUsage = pathOr(paths.ClaudeDesktopUsage, filepath.Join(home, "Library", "Application Support", "Claude", "plan-usage-history.json"))
	paths.XaiCredentials = pathOr(paths.XaiCredentials, filepath.Join(home, ".grok", "auth.json"))
	paths.KimiCredentials = pathOr(paths.KimiCredentials, filepath.Join(home, "Library", "Application Support", "kimi-desktop", "daimon-share", "daimon", "kimi-code-key.json"))
	paths.GeminiCredentials = pathOr(paths.GeminiCredentials, filepath.Join(home, ".gemini", "oauth_creds.json"))
	return paths
}

func pathOr(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

func positive(value, fallback time.Duration) time.Duration {
	if value > 0 {
		return value
	}
	return fallback
}

func nowFunc(value func() time.Time) func() time.Time {
	if value != nil {
		return value
	}
	return time.Now
}

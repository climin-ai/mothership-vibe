// Package config parses and validates the Go sidecar's environment.
//
// Every value is validated at startup and invalid input fails closed: the
// process refuses to boot with a clear error instead of guessing. The Rust
// shell (apps/desktop/src-tauri/src/supervisor.rs) injects these variables at
// launch; developers may override them when running the sidecar directly.
package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config is the validated runtime configuration for the Go API sidecar.
type Config struct {
	// Host is the bind address. It is always loopback: the sidecar is a local
	// service and must never be reachable from another machine.
	Host string
	// Port is the loopback TCP port. 0 asks the OS for a random free port.
	Port int
	// Token is the per-launch bearer token. Empty only in direct dev runs
	// (the auth middleware lands in P0.6 and will require it).
	Token string
	// DataDir holds the SQLite database, attachments and Force state.
	DataDir string
	// ConfigDir holds user preferences.
	ConfigDir string
	// LogLevel is one of debug, info, warn, error.
	LogLevel string
	// DefaultProviderURL and DefaultModel seed the built-in provider on first
	// boot. Climin AI Gateway is the default provider.
	DefaultProviderURL string
	DefaultModel       string
	// ShellEnabled is the deployment toggle for the run_command tool
	// (VIBE_SHELL_ENABLED, strict "true"/"false", default false).
	ShellEnabled bool
	// ShellTimeoutSeconds is the per-call shell timeout in seconds
	// (VIBE_SHELL_TIMEOUT_SECONDS, 1–600, default 60).
	ShellTimeoutSeconds int
	// SandboxMode is the kernel sandbox mode for run_command
	// (VIBE_SANDBOX_MODE: auto | off | bwrap, default auto).
	SandboxMode string
	// GitHubAPIBase is the GitHub REST base URL (VIBE_GITHUB_API_BASE, default
	// https://api.github.com). Tests and live smoke runs point it at a local
	// fake GitHub server.
	GitHubAPIBase string
	// GitHubPushURL overrides the git push target (VIBE_GITHUB_PUSH_URL,
	// default empty = canonical https://github.com/<owner>/<repo>.git). Tests
	// and live smoke runs point it at a local bare repository.
	GitHubPushURL string
	// GitHubClientID is the OAuth app client id for the GitHub device login
	// (VIBE_GITHUB_CLIENT_ID, optional; empty disables device login and keeps
	// the personal-access-token path).
	GitHubClientID string
	// AutomationURL and AutomationToken point at the Python automation sidecar
	// (VIBE_AUTOMATION_URL / VIBE_AUTOMATION_TOKEN, loopback only). Both empty
	// means the automation routes answer 503.
	AutomationURL   string
	AutomationToken string
}

const (
	DefaultHost      = "127.0.0.1"
	DefaultDataDir   = ".local/share/mothership-vibe"
	DefaultConfigDir = ".config/mothership-vibe"
	DefaultLogLevel  = "info"
	// MinTokenLength is the shortest bearer token the sidecar accepts when one
	// is configured.
	MinTokenLength = 16
	// DefaultProviderURL and DefaultModel point at the Climin AI Gateway
	// (the default AI provider) unless overridden by the environment.
	DefaultProviderURL = "https://api.climin.ai/v1"
	DefaultModel       = "climin/code-fast"
	// Shell timeout bounds (ARCHITECTURE.md §6 env table, PRD.md §4).
	DefaultShellTimeoutSeconds = 60
	MinShellTimeoutSeconds     = 1
	MaxShellTimeoutSeconds     = 600
	// DefaultSandboxMode wraps run_command with every available kernel layer.
	DefaultSandboxMode = "auto"
	// DefaultGitHubAPIBase is the public GitHub REST API.
	DefaultGitHubAPIBase = "https://api.github.com"
)

// Load reads the configuration from the given environment lookup function
// (usually os.LookupEnv). It returns an error for any invalid value.
func Load(lookup func(string) (string, bool)) (*Config, error) {
	cfg := &Config{
		Host:               DefaultHost,
		Port:               0,
		LogLevel:           DefaultLogLevel,
		DefaultProviderURL: DefaultProviderURL,
		DefaultModel:       DefaultModel,
	}

	if v, ok := lookup("VIBE_API_HOST"); ok && strings.TrimSpace(v) != "" {
		cfg.Host = strings.TrimSpace(v)
	}
	if err := ValidateLoopbackHost(cfg.Host); err != nil {
		return nil, fmt.Errorf("VIBE_API_HOST: %w", err)
	}

	if v, ok := lookup("VIBE_API_PORT"); ok && strings.TrimSpace(v) != "" {
		p, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || p < 0 || p > 65535 {
			return nil, fmt.Errorf("VIBE_API_PORT: must be an integer between 0 and 65535, got %q", v)
		}
		cfg.Port = p
	}

	stdinLiveness := getEnv(lookup, "VIBE_STDIN_LIVENESS") == "1"
	// The supervisor hands both sidecar tokens over stdin. Ignore inherited
	// environment tokens on that path so a stale shell export cannot disagree
	// with the token returned to the webview.
	if !stdinLiveness {
		if v, ok := lookup("VIBE_API_TOKEN"); ok {
			cfg.Token = v
		}
		if cfg.Token != "" && len(cfg.Token) < MinTokenLength {
			return nil, fmt.Errorf("VIBE_API_TOKEN: must be at least %d characters when set", MinTokenLength)
		}
	}

	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil, fmt.Errorf("cannot resolve home directory: %w", err)
	}

	cfg.DataDir = expandHome(defaultIfEmpty(getEnv(lookup, "VIBE_DATA_DIR"), filepath.Join(home, DefaultDataDir)), home)
	cfg.ConfigDir = expandHome(defaultIfEmpty(getEnv(lookup, "VIBE_CONFIG_DIR"), filepath.Join(home, DefaultConfigDir)), home)

	if v, ok := lookup("VIBE_LOG_LEVEL"); ok && strings.TrimSpace(v) != "" {
		cfg.LogLevel = strings.ToLower(strings.TrimSpace(v))
	}
	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return nil, fmt.Errorf("VIBE_LOG_LEVEL: must be one of debug, info, warn, error; got %q", cfg.LogLevel)
	}

	if v, ok := lookup("VIBE_DEFAULT_PROVIDER_URL"); ok && strings.TrimSpace(v) != "" {
		cfg.DefaultProviderURL = strings.TrimSpace(v)
	}
	if u, err := url.Parse(cfg.DefaultProviderURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("VIBE_DEFAULT_PROVIDER_URL: must be an http(s) URL, got %q", cfg.DefaultProviderURL)
	}
	if v, ok := lookup("VIBE_DEFAULT_MODEL"); ok && strings.TrimSpace(v) != "" {
		cfg.DefaultModel = strings.TrimSpace(v)
	}
	if cfg.DefaultModel == "" {
		return nil, fmt.Errorf("VIBE_DEFAULT_MODEL: must not be empty")
	}

	cfg.ShellEnabled = false
	if v, ok := lookup("VIBE_SHELL_ENABLED"); ok && strings.TrimSpace(v) != "" {
		switch strings.TrimSpace(v) {
		case "true":
			cfg.ShellEnabled = true
		case "false":
			cfg.ShellEnabled = false
		default:
			return nil, fmt.Errorf("VIBE_SHELL_ENABLED: must be exactly true or false, got %q", v)
		}
	}
	cfg.ShellTimeoutSeconds = DefaultShellTimeoutSeconds
	if v, ok := lookup("VIBE_SHELL_TIMEOUT_SECONDS"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < MinShellTimeoutSeconds || n > MaxShellTimeoutSeconds {
			return nil, fmt.Errorf(
				"VIBE_SHELL_TIMEOUT_SECONDS: must be an integer between %d and %d, got %q",
				MinShellTimeoutSeconds, MaxShellTimeoutSeconds, v,
			)
		}
		cfg.ShellTimeoutSeconds = n
	}

	cfg.SandboxMode = DefaultSandboxMode
	if v, ok := lookup("VIBE_SANDBOX_MODE"); ok && strings.TrimSpace(v) != "" {
		switch strings.TrimSpace(v) {
		case "auto", "off", "bwrap":
			cfg.SandboxMode = strings.TrimSpace(v)
		default:
			return nil, fmt.Errorf("VIBE_SANDBOX_MODE: must be one of auto, off, bwrap; got %q", v)
		}
	}

	cfg.GitHubAPIBase = DefaultGitHubAPIBase
	if v, ok := lookup("VIBE_GITHUB_API_BASE"); ok && strings.TrimSpace(v) != "" {
		raw := strings.TrimSpace(v)
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return nil, fmt.Errorf("VIBE_GITHUB_API_BASE: must be an http(s) URL, got %q", v)
		}
		cfg.GitHubAPIBase = strings.TrimRight(raw, "/")
	}
	if v, ok := lookup("VIBE_GITHUB_CLIENT_ID"); ok {
		cfg.GitHubClientID = strings.TrimSpace(v)
	}
	if v, ok := lookup("VIBE_GITHUB_PUSH_URL"); ok && strings.TrimSpace(v) != "" {
		raw := strings.TrimSpace(v)
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || (u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "file") {
			return nil, fmt.Errorf("VIBE_GITHUB_PUSH_URL: must be an https, http or file URL, got %q", v)
		}
		cfg.GitHubPushURL = raw
	}

	// Python automation sidecar (docs/API.md §8.3): optional; when the URL is
	// set it must be loopback http(s) and carry the per-launch bearer token.
	if v, ok := lookup("VIBE_AUTOMATION_URL"); ok && strings.TrimSpace(v) != "" {
		raw := strings.TrimSpace(v)
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("VIBE_AUTOMATION_URL: must be an http(s) URL, got %q", v)
		}
		if err := ValidateLoopbackHost(u.Hostname()); err != nil {
			return nil, fmt.Errorf("VIBE_AUTOMATION_URL: %w", err)
		}
		cfg.AutomationURL = strings.TrimRight(raw, "/")
	}
	if !stdinLiveness {
		if v, ok := lookup("VIBE_AUTOMATION_TOKEN"); ok {
			cfg.AutomationToken = strings.TrimSpace(v)
		}
		if cfg.AutomationURL != "" && cfg.AutomationToken == "" {
			return nil, fmt.Errorf("VIBE_AUTOMATION_TOKEN: required when VIBE_AUTOMATION_URL is set")
		}
	}

	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("VIBE_DATA_DIR: cannot create %s: %w", cfg.DataDir, err)
	}
	if err := os.MkdirAll(cfg.ConfigDir, 0o700); err != nil {
		return nil, fmt.Errorf("VIBE_CONFIG_DIR: cannot create %s: %w", cfg.ConfigDir, err)
	}

	return cfg, nil
}

// ListenAddr returns the host:port string to bind. A zero port becomes :0 and
// the caller reads the chosen port back from the listener.
func (c *Config) ListenAddr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// DBPath returns the SQLite database file path inside DataDir.
func (c *Config) DBPath() string {
	return filepath.Join(c.DataDir, "mothership.db")
}

// ValidateLoopbackHost rejects anything that is not a loopback address.
func ValidateLoopbackHost(host string) error {
	switch strings.ToLower(host) {
	case "127.0.0.1", "::1", "localhost":
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("host %q is not a loopback address (only 127.0.0.1, ::1 or localhost are allowed)", host)
}

func defaultIfEmpty(v string, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return strings.TrimSpace(v)
}

func getEnv(lookup func(string) (string, bool), key string) string {
	v, _ := lookup(key)
	return v
}

func expandHome(path string, home string) string {
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(home, path[2:])
	}
	return path
}

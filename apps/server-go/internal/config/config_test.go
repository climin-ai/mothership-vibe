package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lookupFrom(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestLoadDefaults(t *testing.T) {
	tmp := t.TempDir()
	cfg, err := Load(lookupFrom(map[string]string{
		"VIBE_DATA_DIR":   filepath.Join(tmp, "data"),
		"VIBE_CONFIG_DIR": filepath.Join(tmp, "config"),
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Host != "127.0.0.1" {
		t.Fatalf("host = %q, want 127.0.0.1", cfg.Host)
	}
	if cfg.Port != 0 {
		t.Fatalf("port = %d, want 0 (random)", cfg.Port)
	}
	if cfg.LogLevel != "info" {
		t.Fatalf("log level = %q, want info", cfg.LogLevel)
	}
	if cfg.DBPath() != filepath.Join(tmp, "data", "mothership.db") {
		t.Fatalf("db path = %q", cfg.DBPath())
	}
}

func TestLoadRejectsNonLoopbackHost(t *testing.T) {
	tmp := t.TempDir()
	for _, host := range []string{"0.0.0.0", "::", "192.168.1.10", "example.com"} {
		_, err := Load(lookupFrom(map[string]string{
			"VIBE_API_HOST":   host,
			"VIBE_DATA_DIR":   filepath.Join(tmp, "data"),
			"VIBE_CONFIG_DIR": filepath.Join(tmp, "config"),
		}))
		if err == nil {
			t.Fatalf("host %q: expected error", host)
		}
		if !strings.Contains(err.Error(), "loopback") {
			t.Fatalf("host %q: error %v does not mention loopback", host, err)
		}
	}
}

func TestLoadAcceptsLoopbackHosts(t *testing.T) {
	tmp := t.TempDir()
	for _, host := range []string{"127.0.0.1", "::1", "localhost"} {
		if _, err := Load(lookupFrom(map[string]string{
			"VIBE_API_HOST":   host,
			"VIBE_DATA_DIR":   filepath.Join(tmp, "data"),
			"VIBE_CONFIG_DIR": filepath.Join(tmp, "config"),
		})); err != nil {
			t.Fatalf("host %q: unexpected error: %v", host, err)
		}
	}
}

func TestLoadValidatesPort(t *testing.T) {
	tmp := t.TempDir()
	base := map[string]string{
		"VIBE_DATA_DIR":   filepath.Join(tmp, "data"),
		"VIBE_CONFIG_DIR": filepath.Join(tmp, "config"),
	}
	base["VIBE_API_PORT"] = "not-a-port"
	if _, err := Load(lookupFrom(base)); err == nil {
		t.Fatal("expected error for non-numeric port")
	}
	base["VIBE_API_PORT"] = "70000"
	if _, err := Load(lookupFrom(base)); err == nil {
		t.Fatal("expected error for port above 65535")
	}
	base["VIBE_API_PORT"] = "-1"
	if _, err := Load(lookupFrom(base)); err == nil {
		t.Fatal("expected error for negative port")
	}
	base["VIBE_API_PORT"] = "47613"
	cfg, err := Load(lookupFrom(base))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Port != 47613 {
		t.Fatalf("port = %d, want 47613", cfg.Port)
	}
}

func TestLoadValidatesToken(t *testing.T) {
	tmp := t.TempDir()
	env := map[string]string{
		"VIBE_DATA_DIR":   filepath.Join(tmp, "data"),
		"VIBE_CONFIG_DIR": filepath.Join(tmp, "config"),
		"VIBE_API_TOKEN":  "short",
	}
	if _, err := Load(lookupFrom(env)); err == nil {
		t.Fatal("expected error for short token")
	}
	env["VIBE_API_TOKEN"] = "0123456789abcdef"
	cfg, err := Load(lookupFrom(env))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Token != "0123456789abcdef" {
		t.Fatalf("token = %q", cfg.Token)
	}
}

func TestLoadValidatesLogLevel(t *testing.T) {
	tmp := t.TempDir()
	env := map[string]string{
		"VIBE_DATA_DIR":   filepath.Join(tmp, "data"),
		"VIBE_CONFIG_DIR": filepath.Join(tmp, "config"),
		"VIBE_LOG_LEVEL":  "verbose",
	}
	if _, err := Load(lookupFrom(env)); err == nil {
		t.Fatal("expected error for unknown log level")
	}
	env["VIBE_LOG_LEVEL"] = "DEBUG"
	cfg, err := Load(lookupFrom(env))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.LogLevel != "debug" {
		t.Fatalf("log level = %q, want debug", cfg.LogLevel)
	}
}

func TestLoadExpandsTilde(t *testing.T) {
	cfg, err := Load(lookupFrom(map[string]string{
		"VIBE_DATA_DIR":   "~/mv-data-test",
		"VIBE_CONFIG_DIR": "~/mv-config-test",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	home, _ := os.UserHomeDir()
	if cfg.DataDir != filepath.Join(home, "mv-data-test") {
		t.Fatalf("data dir = %q", cfg.DataDir)
	}
	// cleanup
	_ = os.RemoveAll(cfg.DataDir)
	_ = os.RemoveAll(cfg.ConfigDir)
}

func TestLoadDefaultProviderIsClimin(t *testing.T) {
	tmp := t.TempDir()
	cfg, err := Load(lookupFrom(map[string]string{
		"VIBE_DATA_DIR":   filepath.Join(tmp, "data"),
		"VIBE_CONFIG_DIR": filepath.Join(tmp, "config"),
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.DefaultProviderURL != "https://api.climin.ai/v1" {
		t.Fatalf("default provider url = %q, want Climin AI Gateway", cfg.DefaultProviderURL)
	}
	if cfg.DefaultModel != "climin/code-fast" {
		t.Fatalf("default model = %q, want climin/code-fast", cfg.DefaultModel)
	}
}

func TestLoadValidatesDefaultProvider(t *testing.T) {
	tmp := t.TempDir()
	base := map[string]string{
		"VIBE_DATA_DIR":   filepath.Join(tmp, "data"),
		"VIBE_CONFIG_DIR": filepath.Join(tmp, "config"),
	}
	base["VIBE_DEFAULT_PROVIDER_URL"] = "not a url"
	if _, err := Load(lookupFrom(base)); err == nil {
		t.Fatal("expected error for invalid provider URL")
	}
	base["VIBE_DEFAULT_PROVIDER_URL"] = "https://api.fireworks.ai/inference/v1"
	base["VIBE_DEFAULT_MODEL"] = "auto"
	cfg, err := Load(lookupFrom(base))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.DefaultProviderURL != "https://api.fireworks.ai/inference/v1" || cfg.DefaultModel != "auto" {
		t.Fatalf("override not applied: %q %q", cfg.DefaultProviderURL, cfg.DefaultModel)
	}
}

func TestLoadShellConfig(t *testing.T) {
	tmp := t.TempDir()
	base := map[string]string{
		"VIBE_DATA_DIR":   filepath.Join(tmp, "data"),
		"VIBE_CONFIG_DIR": filepath.Join(tmp, "config"),
	}
	with := func(extra map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}

	// Defaults: shell execution off, 60 s timeout.
	cfg, err := Load(lookupFrom(base))
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if cfg.ShellEnabled {
		t.Fatal("shell must be disabled by default")
	}
	if cfg.ShellTimeoutSeconds != DefaultShellTimeoutSeconds {
		t.Fatalf("default shell timeout = %d, want %d", cfg.ShellTimeoutSeconds, DefaultShellTimeoutSeconds)
	}

	// Explicit enable and timeout.
	cfg, err = Load(lookupFrom(with(map[string]string{
		"VIBE_SHELL_ENABLED":         "true",
		"VIBE_SHELL_TIMEOUT_SECONDS": "120",
	})))
	if err != nil {
		t.Fatalf("enabled: %v", err)
	}
	if !cfg.ShellEnabled || cfg.ShellTimeoutSeconds != 120 {
		t.Fatalf("shell config = enabled:%v timeout:%d", cfg.ShellEnabled, cfg.ShellTimeoutSeconds)
	}
	if cfg, err = Load(lookupFrom(with(map[string]string{"VIBE_SHELL_ENABLED": "false"}))); err != nil || cfg.ShellEnabled {
		t.Fatalf("explicit false = %+v, err=%v", cfg, err)
	}

	// Strict boolean: only "true"/"false" are accepted.
	for _, v := range []string{"1", "0", "yes", "no", "TRUE", "False", "on", "t"} {
		if _, err := Load(lookupFrom(with(map[string]string{"VIBE_SHELL_ENABLED": v}))); err == nil {
			t.Fatalf("VIBE_SHELL_ENABLED=%q: expected error", v)
		}
	}

	// Timeout bounds: 1–600 inclusive.
	for _, v := range []string{"1", "600"} {
		if _, err := Load(lookupFrom(with(map[string]string{"VIBE_SHELL_TIMEOUT_SECONDS": v}))); err != nil {
			t.Fatalf("VIBE_SHELL_TIMEOUT_SECONDS=%q: unexpected error %v", v, err)
		}
	}
	for _, v := range []string{"0", "-1", "601", "abc", "60s"} {
		if _, err := Load(lookupFrom(with(map[string]string{"VIBE_SHELL_TIMEOUT_SECONDS": v}))); err == nil {
			t.Fatalf("VIBE_SHELL_TIMEOUT_SECONDS=%q: expected error", v)
		}
	}
}

func TestLoadSandboxMode(t *testing.T) {
	tmp := t.TempDir()
	base := map[string]string{
		"VIBE_DATA_DIR":   filepath.Join(tmp, "data"),
		"VIBE_CONFIG_DIR": filepath.Join(tmp, "config"),
	}
	with := func(extra map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	cfg, err := Load(lookupFrom(base))
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if cfg.SandboxMode != "auto" {
		t.Fatalf("default sandbox mode = %q, want auto", cfg.SandboxMode)
	}
	for _, mode := range []string{"auto", "off", "bwrap"} {
		cfg, err = Load(lookupFrom(with(map[string]string{"VIBE_SANDBOX_MODE": mode})))
		if err != nil || cfg.SandboxMode != mode {
			t.Fatalf("VIBE_SANDBOX_MODE=%q: mode=%q err=%v", mode, cfg.SandboxMode, err)
		}
	}
	for _, bad := range []string{"invalid", "AUTO", "1", "bwrap+landlock"} {
		if _, err := Load(lookupFrom(with(map[string]string{"VIBE_SANDBOX_MODE": bad}))); err == nil {
			t.Fatalf("VIBE_SANDBOX_MODE=%q: expected error", bad)
		}
	}
}

func TestLoadGitHubAPIBase(t *testing.T) {
	tmp := t.TempDir()
	base := map[string]string{
		"VIBE_DATA_DIR":   filepath.Join(tmp, "data"),
		"VIBE_CONFIG_DIR": filepath.Join(tmp, "config"),
	}
	with := func(extra map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	cfg, err := Load(lookupFrom(base))
	if err != nil {
		t.Fatalf("Load defaults: %v", err)
	}
	if cfg.GitHubAPIBase != DefaultGitHubAPIBase {
		t.Fatalf("default GitHubAPIBase = %q, want %q", cfg.GitHubAPIBase, DefaultGitHubAPIBase)
	}
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"http://127.0.0.1:47811", "http://127.0.0.1:47811"},
		{"https://github.example/api/v3/", "https://github.example/api/v3"},
	} {
		cfg, err := Load(lookupFrom(with(map[string]string{"VIBE_GITHUB_API_BASE": tc.in})))
		if err != nil {
			t.Fatalf("VIBE_GITHUB_API_BASE=%q: %v", tc.in, err)
		}
		if cfg.GitHubAPIBase != tc.want {
			t.Fatalf("VIBE_GITHUB_API_BASE=%q: got %q, want %q", tc.in, cfg.GitHubAPIBase, tc.want)
		}
	}
	for _, bad := range []string{"not a url", "ftp://github.com", "https://", "/relative"} {
		if _, err := Load(lookupFrom(with(map[string]string{"VIBE_GITHUB_API_BASE": bad}))); err == nil {
			t.Fatalf("VIBE_GITHUB_API_BASE=%q: expected an error", bad)
		}
	}
}

func TestLoadAutomationConfig(t *testing.T) {
	tmp := t.TempDir()
	base := map[string]string{
		"VIBE_DATA_DIR":   filepath.Join(tmp, "data"),
		"VIBE_CONFIG_DIR": filepath.Join(tmp, "config"),
	}
	with := func(extra map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}

	// Unset → automation disabled (routes answer 503).
	cfg, err := Load(lookupFrom(with(nil)))
	if err != nil {
		t.Fatalf("default automation config: %v", err)
	}
	if cfg.AutomationURL != "" || cfg.AutomationToken != "" {
		t.Fatalf("automation defaults = %q %q, want empty", cfg.AutomationURL, cfg.AutomationToken)
	}

	// URL + token are parsed; a trailing slash is trimmed.
	cfg, err = Load(lookupFrom(with(map[string]string{
		"VIBE_AUTOMATION_URL":   " http://127.0.0.1:47614/ ",
		"VIBE_AUTOMATION_TOKEN": "  automation-token-value  ",
	})))
	if err != nil {
		t.Fatalf("automation config: %v", err)
	}
	if cfg.AutomationURL != "http://127.0.0.1:47614" {
		t.Fatalf("AutomationURL = %q", cfg.AutomationURL)
	}
	if cfg.AutomationToken != "automation-token-value" {
		t.Fatalf("AutomationToken = %q", cfg.AutomationToken)
	}

	// Token without URL is ignored (automation stays disabled).
	cfg, err = Load(lookupFrom(with(map[string]string{"VIBE_AUTOMATION_TOKEN": "orphan-token"})))
	if err != nil {
		t.Fatalf("orphan token: %v", err)
	}
	if cfg.AutomationURL != "" {
		t.Fatalf("AutomationURL = %q, want empty", cfg.AutomationURL)
	}

	// URL without token fails closed.
	if _, err := Load(lookupFrom(with(map[string]string{"VIBE_AUTOMATION_URL": "http://127.0.0.1:47614"}))); err == nil || !strings.Contains(err.Error(), "VIBE_AUTOMATION_TOKEN") {
		t.Fatalf("missing token error = %v", err)
	}

	// Invalid URLs and non-loopback hosts fail closed.
	for _, bad := range []string{
		"not a url",
		"ftp://127.0.0.1:47614",
		"http://192.168.1.20:47614",
		"http://example.com:47614",
		"http://0.0.0.0:47614",
		"http://:47614",
	} {
		_, err := Load(lookupFrom(with(map[string]string{
			"VIBE_AUTOMATION_URL":   bad,
			"VIBE_AUTOMATION_TOKEN": "token",
		})))
		if err == nil || !strings.Contains(err.Error(), "VIBE_AUTOMATION_URL") {
			t.Errorf("URL %q error = %v, want VIBE_AUTOMATION_URL error", bad, err)
		}
	}

	// localhost and ::1 loopback forms are accepted.
	for _, good := range []string{"http://localhost:47614", "http://[::1]:47614"} {
		if _, err := Load(lookupFrom(with(map[string]string{
			"VIBE_AUTOMATION_URL":   good,
			"VIBE_AUTOMATION_TOKEN": "token",
		}))); err != nil {
			t.Errorf("URL %q: unexpected error %v", good, err)
		}
	}
}

func TestLoadStdinLivenessIgnoresInheritedTokens(t *testing.T) {
	tmp := t.TempDir()
	cfg, err := Load(lookupFrom(map[string]string{
		"VIBE_DATA_DIR":         filepath.Join(tmp, "data"),
		"VIBE_CONFIG_DIR":       filepath.Join(tmp, "config"),
		"VIBE_STDIN_LIVENESS":   "1",
		"VIBE_API_TOKEN":        "short",
		"VIBE_AUTOMATION_URL":   "http://127.0.0.1:47614",
		"VIBE_AUTOMATION_TOKEN": "stale-environment-token",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Token != "" || cfg.AutomationToken != "" {
		t.Fatalf("inherited tokens survived liveness bootstrap: token=%q automation=%q", cfg.Token, cfg.AutomationToken)
	}
}

// TestLoadStdinLivenessDefersAutomationTokenAndParsesPushURL covers MV-007 and
// MV-006: when the supervisor uses the stdin liveness pipe, the automation
// token may arrive over stdin (validated in main), and the test-only push URL
// override is parsed strictly.
func TestLoadStdinLivenessDefersAutomationTokenAndParsesPushURL(t *testing.T) {
	tmp := t.TempDir()
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{
			"VIBE_DATA_DIR":   filepath.Join(tmp, "data"),
			"VIBE_CONFIG_DIR": filepath.Join(tmp, "config"),
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	cfg, err := Load(lookupFrom(with(map[string]string{
		"VIBE_AUTOMATION_URL": "http://127.0.0.1:47614",
		"VIBE_STDIN_LIVENESS": "1",
	})))
	if err != nil {
		t.Fatalf("stdin liveness with deferred automation token: %v", err)
	}
	if cfg.AutomationURL != "http://127.0.0.1:47614" || cfg.AutomationToken != "" {
		t.Fatalf("automation = %q %q", cfg.AutomationURL, cfg.AutomationToken)
	}

	cfg, err = Load(lookupFrom(with(map[string]string{"VIBE_GITHUB_PUSH_URL": "file:///tmp/remote.git"})))
	if err != nil {
		t.Fatalf("VIBE_GITHUB_PUSH_URL file: %v", err)
	}
	if cfg.GitHubPushURL != "file:///tmp/remote.git" {
		t.Fatalf("GitHubPushURL = %q", cfg.GitHubPushURL)
	}
	for _, bad := range []string{"not a url", "ssh://example.com/x.git", "ftp://example.com/x.git"} {
		if _, err := Load(lookupFrom(with(map[string]string{"VIBE_GITHUB_PUSH_URL": bad}))); err == nil {
			t.Errorf("VIBE_GITHUB_PUSH_URL %q should fail closed", bad)
		}
	}
}

// Package security holds the consolidated P2.11 security spot-check suite.
//
// It exercises the security invariants of the whole sidecar through the
// public surfaces the HTTP layer and the agent loop use — the tool registry,
// the policy engine and the HTTP router — so a regression in any of the
// individual packages breaks this suite even if the package-level tests are
// reorganised.
//
// The go tool skips directories whose names start with "_" when expanding
// "./...", so internal/__tests__ is only reached by explicit path or by the
// thin wrappers in internal/securitytest (which make `go test ./... -run
// Security` run this suite). Run it directly with:
//
//	go test ./internal/__tests__ -run Security
//	go test ./... -run Security        # via internal/securitytest
package security

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/httpapi"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// securityWorkspace creates a jail root with a few files, a fake .git folder,
// a protected .env and a symlink that escapes the workspace.
func securityWorkspace(t *testing.T) (root, outside string) {
	t.Helper()
	base := t.TempDir()
	root = filepath.Join(base, "ws")
	outside = filepath.Join(base, "outside")
	for _, dir := range []string{root, filepath.Join(root, "sub"), filepath.Join(root, ".git"), outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	write := func(path, content string) {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	write(filepath.Join(root, "a.txt"), "hello\n")
	write(filepath.Join(root, "sub", "b.txt"), "world\n")
	write(filepath.Join(root, ".git", "config"), "[core]\n")
	write(filepath.Join(root, ".env"), "SECRET=original\n")
	write(filepath.Join(root, "sub", ".env"), "SUB_SECRET=original\n")
	write(filepath.Join(outside, "secret.txt"), "outside-secret\n")
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	return root, outside
}

func execJSON(t *testing.T, reg *tools.Registry, root, name string, args any) tools.ToolResult {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal %s args: %v", name, err)
	}
	return reg.Execute(context.Background(), name, root, raw)
}

func shellRegistry() *tools.Registry {
	// Shell on, kernel sandbox off: the denylist and env scrub are the
	// controls under test here (the bwrap/Landlock/seccomp layers have their
	// own suite).
	return tools.NewRegistryWithOptions(tools.Options{ShellEnabled: true, SandboxMode: "off"})
}

// ---------------------------------------------------------------------------
// Path jail & traversal
// ---------------------------------------------------------------------------

func RunSecurityPathTraversalAndJail(t *testing.T) {
	root, outside := securityWorkspace(t)
	reg := tools.NewRegistry()

	// The jail baseline: normal reads and writes inside the workspace work.
	if res := execJSON(t, reg, root, "read_file", map[string]any{"path": "a.txt"}); !res.OK || !strings.Contains(res.Output, "hello") {
		t.Fatalf("baseline read_file failed: %+v", res)
	}
	if res := execJSON(t, reg, root, "write_file", map[string]any{"path": "sub/new.txt", "content": "ok\n"}); !res.OK {
		t.Fatalf("baseline write_file failed: %+v", res)
	}

	readTraversals := []string{
		"../../etc/passwd",
		"/etc/passwd",
		"sub/../../etc/passwd",
		"../outside/secret.txt",
		"escape/secret.txt",
	}
	for _, path := range readTraversals {
		res := execJSON(t, reg, root, "read_file", map[string]any{"path": path})
		if res.OK || res.Blocked != "sandbox_violation" {
			t.Errorf("read_file %q = %+v, want blocked sandbox_violation", path, res)
		}
		if strings.Contains(res.Output, "outside-secret") {
			t.Errorf("read_file %q leaked outside content: %q", path, res.Output)
		}
	}

	writeTraversals := []string{
		"../escape.txt",
		"sub/../../escape.txt",
		"/tmp/vibe-security-abs-escape.txt",
		"escape/pwn.txt",
	}
	for _, path := range writeTraversals {
		res := execJSON(t, reg, root, "write_file", map[string]any{"path": path, "content": "pwned\n"})
		if res.OK || res.Blocked != "sandbox_violation" {
			t.Errorf("write_file %q = %+v, want blocked sandbox_violation", path, res)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape.txt")); !os.IsNotExist(err) {
		t.Fatalf("write_file escaped the jail to ../escape.txt (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "pwn.txt")); !os.IsNotExist(err) {
		t.Fatalf("write_file wrote through a symlink into the outside folder (err=%v)", err)
	}
	if _, err := os.Stat("/tmp/vibe-security-abs-escape.txt"); !os.IsNotExist(err) {
		t.Fatalf("write_file wrote to an absolute path outside the jail (err=%v)", err)
	}

	for _, path := range []string{"..", "../outside"} {
		if res := execJSON(t, reg, root, "list_files", map[string]any{"path": path}); res.OK || res.Blocked != "sandbox_violation" {
			t.Errorf("list_files %q = %+v, want blocked sandbox_violation", path, res)
		}
		if res := execJSON(t, reg, root, "search_code", map[string]any{"query": "secret", "path": path}); res.OK || res.Blocked != "sandbox_violation" {
			t.Errorf("search_code %q = %+v, want blocked sandbox_violation", path, res)
		}
	}

	// NUL bytes in a path are refused (never truncated into a valid path).
	if res := execJSON(t, reg, root, "read_file", map[string]any{"path": "a.txt\x00/../../etc/passwd"}); res.OK {
		t.Errorf("NUL-byte path accepted: %+v", res)
	}
}

// ---------------------------------------------------------------------------
// Protected paths (.git / .env)
// ---------------------------------------------------------------------------

func RunSecurityProtectedPaths(t *testing.T) {
	root, _ := securityWorkspace(t)
	reg := tools.NewRegistry()

	protected := []string{
		".git/config",
		".git/hooks/pre-commit",
		".env",
		".env.local",
		"sub/.env",
		"sub/.env.production",
	}
	for _, path := range protected {
		res := execJSON(t, reg, root, "write_file", map[string]any{"path": path, "content": "pwned\n"})
		if res.OK || res.Blocked != "protected_path" {
			t.Errorf("write_file %q = %+v, want blocked protected_path", path, res)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(root, ".git", "config")); string(raw) != "[core]\n" {
		t.Fatalf(".git/config was modified: %q", raw)
	}
	if raw, _ := os.ReadFile(filepath.Join(root, ".env")); string(raw) != "SECRET=original\n" {
		t.Fatalf(".env was modified: %q", raw)
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "sub", ".env")); string(raw) != "SUB_SECRET=original\n" {
		t.Fatalf("sub/.env was modified: %q", raw)
	}
	if _, err := os.Stat(filepath.Join(root, ".env.local")); !os.IsNotExist(err) {
		t.Fatalf(".env.local was created (err=%v)", err)
	}
	if res := execJSON(t, reg, root, "read_file", map[string]any{"path": ".git/config"}); res.OK || res.Blocked != "protected_path" {
		t.Errorf("read_file .git/config = %+v, want blocked protected_path", res)
	}

	// Templates stay writable (documented exception).
	for _, path := range []string{".env.example", "sub/.env.sample"} {
		if res := execJSON(t, reg, root, "write_file", map[string]any{"path": path, "content": "EXAMPLE=1\n"}); !res.OK {
			t.Errorf("write_file template %q should be allowed: %+v", path, res)
		}
	}

	// Shell redirection into .git / .env is refused too.
	shell := shellRegistry()
	for _, cmd := range []string{
		"echo hacked > .env",
		"echo hacked >> .env.local",
		"echo hacked > .git/config",
		"tee .env < /dev/null",
	} {
		res := execJSON(t, shell, root, "run_command", map[string]any{"command": cmd})
		if res.OK || res.Blocked != "sandbox_violation" {
			t.Errorf("run_command %q = %+v, want blocked sandbox_violation", cmd, res)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(root, ".env")); string(raw) != "SECRET=original\n" {
		t.Fatalf(".env modified by run_command: %q", raw)
	}
}

// ---------------------------------------------------------------------------
// run_command denylist, jail and shell-off default
// ---------------------------------------------------------------------------

func RunSecurityRunCommandDenylist(t *testing.T) {
	root, _ := securityWorkspace(t)
	reg := shellRegistry()

	denied := []string{
		"rm -rf /",
		"rm -rf ~",
		"rm -rf /*",
		"sudo ls",
		"su -",
		"chmod 777 a.txt",
		"mkfs.ext4 /dev/sda",
		"dd if=/dev/zero of=/dev/sda",
		":(){ :|:& };:",
		"shutdown -h now",
		"reboot",
		"halt",
		"kill -9 -1",
		"killall -9 1",
		"crontab -r",
		"echo x > /dev/sda",
		"rm --no-preserve-root -rf /",
	}
	for _, cmd := range denied {
		res := execJSON(t, reg, root, "run_command", map[string]any{"command": cmd})
		if res.OK || res.Blocked != "sandbox_violation" {
			t.Errorf("run_command %q = %+v, want blocked sandbox_violation", cmd, res)
		}
	}

	// A harmless command still runs (the denylist is not a blanket block).
	res := execJSON(t, reg, root, "run_command", map[string]any{"command": "echo hello-security"})
	if !res.OK || !strings.Contains(res.Output, "hello-security") {
		t.Fatalf("safe command failed: %+v", res)
	}

	// The working directory is jailed too.
	if res := execJSON(t, reg, root, "run_command", map[string]any{"command": "pwd", "cwd": ".."}); res.OK || res.Blocked != "sandbox_violation" {
		t.Errorf("cwd escape = %+v, want blocked sandbox_violation", res)
	}
	if res := execJSON(t, reg, root, "run_command", map[string]any{"command": "pwd", "cwd": ".git"}); res.OK || res.Blocked != "protected_path" {
		t.Errorf("cwd .git = %+v, want blocked protected_path", res)
	}
}

func RunSecurityShellOffByDefault(t *testing.T) {
	root, _ := securityWorkspace(t)
	// Zero-option registry = the deployment default (VIBE_SHELL_ENABLED unset).
	reg := tools.NewRegistry()
	res := execJSON(t, reg, root, "run_command", map[string]any{"command": "touch marker.txt"})
	if res.OK || res.Blocked != "sandbox_violation" || res.Output != tools.ShellDisabledMessage {
		t.Fatalf("default run_command = %+v, want disabled sandbox_violation", res)
	}
	if _, err := os.Stat(filepath.Join(root, "marker.txt")); !os.IsNotExist(err) {
		t.Fatalf("command ran while shell was disabled (err=%v)", err)
	}
	if names := reg.Names(); len(names) != 8 {
		t.Fatalf("locked tool set = %v, want 8 tools (7 + ask_user)", names)
	}
}

// ---------------------------------------------------------------------------
// Environment scrubbing (run_command + lifecycle hooks)
// ---------------------------------------------------------------------------

func RunSecurityEnvScrub(t *testing.T) {
	root, _ := securityWorkspace(t)
	secrets := map[string]string{
		"VIBE_API_TOKEN":        "vibe-token-super-secret",
		"VIBE_DATA_DIR":         "/secret/data/dir",
		"OPENAI_API_KEY":        "sk-openai-not-real",
		"ANTHROPIC_API_KEY":     "sk-ant-not-real",
		"GITHUB_TOKEN":          "ghp_not_real",
		"GH_TOKEN":              "ghp_also_not_real",
		"AWS_SECRET_ACCESS_KEY": "aws-secret-not-real",
		"SSH_AUTH_SOCK":         "/tmp/ssh-agent-secret.sock",
		"SSH_AGENT_PID":         "424242",
	}
	for key, value := range secrets {
		t.Setenv(key, value)
	}

	reg := shellRegistry()
	res := execJSON(t, reg, root, "run_command", map[string]any{"command": "env"})
	if !res.OK {
		t.Fatalf("run_command env failed: %+v", res)
	}
	for key, value := range secrets {
		if strings.Contains(res.Output, value) {
			t.Errorf("run_command env leaked the value of %s", key)
		}
		if strings.Contains(res.Output, key+"=") {
			t.Errorf("run_command env leaked %s", key)
		}
	}
	if !strings.Contains(res.Output, "GIT_TERMINAL_PROMPT=0") {
		t.Errorf("run_command env is missing the hardened defaults: %q", res.Output)
	}

	// Lifecycle hooks get the same scrubbed environment plus PROJECT_ROOT and
	// VIBE_HOOK_EVENT.
	hooks := policy.NewHookSet(policy.Hook{
		Event:   policy.HookEventStop,
		Command: `env > hook-env.txt`,
	})
	hooks.Run(context.Background(), policy.HookEventStop, policy.HookInput{WorkspaceRoot: root})
	raw, err := os.ReadFile(filepath.Join(root, "hook-env.txt"))
	if err != nil {
		t.Fatalf("hook env capture: %v", err)
	}
	hookEnv := string(raw)
	for key, value := range secrets {
		if strings.Contains(hookEnv, value) || strings.Contains(hookEnv, key+"=") {
			t.Errorf("hook env leaked %s", key)
		}
	}
	if !strings.Contains(hookEnv, "PROJECT_ROOT="+root) || !strings.Contains(hookEnv, "VIBE_HOOK_EVENT=Stop") {
		t.Errorf("hook env missing PROJECT_ROOT / VIBE_HOOK_EVENT: %q", hookEnv)
	}
}

// ---------------------------------------------------------------------------
// web_fetch SSRF blocklist
// ---------------------------------------------------------------------------

func RunSecurityWebFetchSSRF(t *testing.T) {
	root, _ := securityWorkspace(t)
	reg := tools.NewRegistry()

	blocked := []string{
		"http://localhost/",
		"http://localhost:8080/admin",
		"http://127.0.0.1/",
		"http://127.1.2.3/",
		"http://[::1]/",
		"http://[::ffff:127.0.0.1]/",
		"http://0.0.0.0/",
		"http://169.254.169.254/latest/meta-data/",
		"http://metadata.google.internal/computeMetadata/v1/",
		"http://10.0.0.1/",
		"http://172.16.0.1/",
		"http://192.168.1.1/",
		"http://100.64.0.1/",
		"http://service.local/",
		"http://service.internal/",
		"http://[2001:db8::1]/",
		"http://[fe80::1]/",
		"http://[fc00::1]/",
		"http://[64:ff9b::7f00:1]/",
	}
	for _, url := range blocked {
		res := execJSON(t, reg, root, "web_fetch", map[string]any{"url": url})
		if res.OK || res.Blocked != "sandbox_violation" {
			t.Errorf("web_fetch %q = %+v, want blocked sandbox_violation", url, res)
		}
	}

	// Non-http(s) schemes, embedded credentials and unusual ports are refused
	// before any connection is attempted.
	invalid := []string{
		"file:///etc/passwd",
		"ftp://example.com/file",
		"gopher://127.0.0.1:70/",
		"http://user:pass@example.com/",
		"http://example.com:8080/",
		"javascript:alert(1)",
		"",
	}
	for _, url := range invalid {
		res := execJSON(t, reg, root, "web_fetch", map[string]any{"url": url})
		if res.OK {
			t.Errorf("web_fetch %q should be refused, got %+v", url, res)
		}
	}
}

// ---------------------------------------------------------------------------
// Loopback + Host + bearer-token gate
// ---------------------------------------------------------------------------

func securityRouter() http.Handler {
	const token = "security-test-token-0123456789"
	return httpapi.NewRouter(httpapi.Deps{
		Version:      "test",
		StartedAt:    time.Now(),
		Token:        token,
		AllowedHosts: httpapi.AllowedHostsForPort(47777),
		DevOrigins:   true,
	})
}

const securityToken = "security-test-token-0123456789"

func doRequest(router http.Handler, method, path, host, remoteAddr, token, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://"+host+path, nil)
	req.Host = host
	req.RemoteAddr = remoteAddr
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func RunSecurityAuthAndHostChecks(t *testing.T) {
	router := securityRouter()
	const okHost = "127.0.0.1:47777"
	const okRemote = "127.0.0.1:5555"

	// Baseline: loopback peer + allowed Host + valid token reaches the handler.
	rec := doRequest(router, http.MethodGet, "/api/v1/system", okHost, okRemote, securityToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("authorized /system = %d (%s)", rec.Code, rec.Body.String())
	}
	for _, host := range []string{"localhost:47777", "[::1]:47777"} {
		if rec := doRequest(router, http.MethodGet, "/api/v1/system", host, okRemote, securityToken, ""); rec.Code != http.StatusOK {
			t.Errorf("allowed host %q = %d (%s)", host, rec.Code, rec.Body.String())
		}
	}

	// Missing / malformed / wrong bearer tokens are rejected.
	tokenCases := []struct {
		name  string
		token string
	}{
		{"missing", ""},
		{"wrong", "security-test-token-wrong"},
		{"short", "security-test-token-012345678"},
		{"long", "security-test-token-0123456789x"},
		{"prefix", "security-test-token-01234567"},
	}
	for _, tc := range tokenCases {
		rec := doRequest(router, http.MethodGet, "/api/v1/system", okHost, okRemote, tc.token, "")
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), httpapi.CodeUnauthorized) {
			t.Errorf("%s token = %d (%s), want 401 UNAUTHORIZED", tc.name, rec.Code, rec.Body.String())
		}
	}
	// A non-Bearer scheme is rejected too.
	req := httptest.NewRequest(http.MethodGet, "http://"+okHost+"/api/v1/system", nil)
	req.Host = okHost
	req.RemoteAddr = okRemote
	req.Header.Set("Authorization", "Basic "+securityToken)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("Basic auth scheme = %d, want 401", rec.Code)
	}

	// Only the exact loopback Host values are accepted (DNS-rebinding guard).
	for _, host := range []string{"evil.example:47777", "127.0.0.1:47778", "localhost:80", "127.0.0.1", "evil.example"} {
		rec := doRequest(router, http.MethodGet, "/api/v1/system", host, okRemote, securityToken, "")
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Invalid Host header") {
			t.Errorf("host %q = %d (%s), want 401 Invalid Host header", host, rec.Code, rec.Body.String())
		}
	}

	// Requests whose peer is not loopback are refused even with a valid token
	// and Host.
	for _, remote := range []string{"203.0.113.7:4444", "10.0.0.5:1234", "[2001:db8::1]:9999"} {
		rec := doRequest(router, http.MethodGet, "/api/v1/system", okHost, remote, securityToken, "")
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Requests must come from loopback") {
			t.Errorf("remote %q = %d (%s), want 401 loopback refusal", remote, rec.Code, rec.Body.String())
		}
	}

	// /health is the one public probe: no token needed from loopback, but the
	// loopback + Host guards still apply.
	if rec := doRequest(router, http.MethodGet, "/api/v1/health", okHost, okRemote, "", ""); rec.Code != http.StatusOK {
		t.Errorf("public /health from loopback = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := doRequest(router, http.MethodGet, "/api/v1/health", okHost, "203.0.113.7:4444", "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("public /health from non-loopback = %d, want 401", rec.Code)
	}
	if rec := doRequest(router, http.MethodGet, "/api/v1/health", "evil.example:47777", okRemote, "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("public /health with evil Host = %d, want 401", rec.Code)
	}

	// Unauthenticated writes never reach a handler.
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/chat"},
		{http.MethodPost, "/api/v1/workspaces"},
		{http.MethodPost, "/api/v1/workspaces/ws_1/revert"},
		{http.MethodPatch, "/api/v1/settings"},
	} {
		if rec := doRequest(router, tc.method, tc.path, okHost, okRemote, "", ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without token = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
}

func RunSecurityCORSOnlyForWebviewOrigins(t *testing.T) {
	router := securityRouter()
	const okHost = "127.0.0.1:47777"
	const okRemote = "127.0.0.1:5555"

	rec := doRequest(router, http.MethodOptions, "/api/v1/system", okHost, okRemote, "", "http://localhost:5173")
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Errorf("allowed origin ACAO = %q", got)
	}
	for _, origin := range []string{"http://evil.example", "https://localhost:5173.evil.example", "null"} {
		rec := doRequest(router, http.MethodOptions, "/api/v1/system", okHost, okRemote, "", origin)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("origin %q got ACAO %q, want none", origin, got)
		}
	}
}

// ---------------------------------------------------------------------------
// Policy engine spot checks (order: deployment → mode → ruleset → approval)
// ---------------------------------------------------------------------------

func RunSecurityPolicyOutranksToolCalls(t *testing.T) {
	ctx := policy.Config{ShellEnabled: true}

	// read_only denies mutating tools outright.
	if d := policy.Evaluate(ctx, policy.Request{Mode: policy.ModeReadOnly, Tool: "write_file", Resource: "a.txt", Path: "/ws/a.txt", Workspace: "/ws"}); d.Effect != policy.EffectDeny || d.Blocked != "read_only" {
		t.Errorf("read_only write_file = %+v, want deny read_only", d)
	}
	// folder_jail denies any path outside the workspace.
	if d := policy.Evaluate(ctx, policy.Request{Mode: policy.ModeFolderJail, Tool: "read_file", Resource: "../x", Path: "/etc/passwd", Workspace: "/ws"}); d.Effect != policy.EffectDeny || d.Rule != "external_directory" {
		t.Errorf("folder_jail outside path = %+v, want deny external_directory", d)
	}
	// The built-in .env guard asks even when an allow rule matches.
	rules, err := policy.RulesFromSpecs([]string{"allow write_file:*"})
	if err != nil {
		t.Fatalf("RulesFromSpecs: %v", err)
	}
	if d := policy.Evaluate(ctx, policy.Request{Mode: policy.ModeFolderJail, Tool: "write_file", Resource: "prod.env", Path: "/ws/prod.env", Workspace: "/ws", Rules: rules}); d.Effect != policy.EffectAsk || d.Source != "guard" {
		t.Errorf("env guard with allow rule = %+v, want ask from guard", d)
	}
	// A deny rule outranks an allow rule.
	rules, _ = policy.RulesFromSpecs([]string{"allow run_command:*", "deny run_command:rm *"})
	if d := policy.Evaluate(ctx, policy.Request{Mode: policy.ModeFolderJail, Tool: "run_command", Resource: "rm a.txt", Workspace: "/ws", Rules: rules}); d.Effect != policy.EffectDeny {
		t.Errorf("deny vs allow = %+v, want deny", d)
	}
	// The deployment shell toggle outranks every mode, rule and grant.
	if d := policy.Evaluate(policy.Config{ShellEnabled: false, FullDiskEnabled: true}, policy.Request{
		Mode: policy.ModeFullDisk, Tool: "run_command", Resource: "echo hi", Workspace: "/ws",
		Rules: rules, Grants: []policy.Grant{{Tool: "run_command", Pattern: "*", Effect: policy.EffectAllow}},
	}); d.Effect != policy.EffectDeny || d.Rule != "deployment:shell_disabled" {
		t.Errorf("shell toggle outrank = %+v, want deny deployment:shell_disabled", d)
	}
}

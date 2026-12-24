package tools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func requireRG(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("ripgrep (rg) not installed")
	}
}

func TestSearchCodeMatchesAndExcludes(t *testing.T) {
	requireRG(t)
	root, _ := setupJail(t)
	reg := tools.NewRegistry()

	_ = os.MkdirAll(filepath.Join(root, "src"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "src", "retry.ts"), []byte("export function retry() {}\n// retry helper\n"), 0o644)
	// Files that must NOT be searched: protected .env, node_modules, .git.
	_ = os.WriteFile(filepath.Join(root, ".env"), []byte("needle=1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, ".env.local"), []byte("needle=2\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(root, "node_modules", "pkg"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "node_modules", "pkg", "x.js"), []byte("needle\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, ".git", "config"), []byte("needle\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "hooks.json"), []byte(`{"hooks":{"PreToolUse":[{"command":"SECRET=needle"}]}}`+"\n"), 0o644)

	res := execTool(t, reg, root, "search_code", map[string]any{"query": "retry"})
	if !res.OK || res.Truncated {
		t.Fatalf("search retry = %+v", res)
	}
	lines := strings.Split(res.Output, "\n")
	if len(lines) != 2 {
		t.Fatalf("matches = %d, want 2: %q", len(lines), res.Output)
	}
	if !strings.HasPrefix(lines[0], "src/retry.ts:1:") || !strings.HasPrefix(lines[1], "src/retry.ts:2:") {
		t.Fatalf("match format = %q", res.Output)
	}

	// Protected / ignored files never appear.
	res = execTool(t, reg, root, "search_code", map[string]any{"query": "needle"})
	if res.OK && res.Output != "" {
		t.Fatalf("protected/ignored files leaked into search: %q", res.Output)
	}

	// No matches -> ok with empty output.
	res = execTool(t, reg, root, "search_code", map[string]any{"query": "zzz_no_such_symbol"})
	if !res.OK || res.Output != "" || res.Truncated {
		t.Fatalf("no-match search = %+v", res)
	}

	// Path filter: search only in sub (no retry.ts there).
	res = execTool(t, reg, root, "search_code", map[string]any{"query": "retry", "path": "sub"})
	if !res.OK || res.Output != "" {
		t.Fatalf("path-filtered search = %+v", res)
	}

	// Invalid args.
	if res = execTool(t, reg, root, "search_code", map[string]any{"query": ""}); res.OK {
		t.Fatalf("empty query = %+v, want error", res)
	}
	if res = execTool(t, reg, root, "search_code", map[string]any{"query": "x", "extra": 1}); res.OK {
		t.Fatalf("unknown field = %+v, want error", res)
	}
	if res = execTool(t, reg, root, "search_code", map[string]any{"query": "x", "path": "../outside"}); res.OK || res.Blocked != "sandbox_violation" {
		t.Fatalf("traversal = %+v, want sandbox_violation", res)
	}
}

func TestSearchCodeMatchCap(t *testing.T) {
	requireRG(t)
	root := t.TempDir()
	var b strings.Builder
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&b, "match line %d\n", i)
	}
	_ = os.WriteFile(filepath.Join(root, "many.txt"), []byte(b.String()), 0o644)
	reg := tools.NewRegistry()

	res := execTool(t, reg, root, "search_code", map[string]any{"query": "match line"})
	if !res.OK || !res.Truncated {
		t.Fatalf("capped search = ok:%v truncated:%v", res.OK, res.Truncated)
	}
	lines := strings.Split(res.Output, "\n")
	if len(lines) != tools.SearchCodeMaxMatches {
		t.Fatalf("matches = %d, want %d", len(lines), tools.SearchCodeMaxMatches)
	}
}

func TestSearchCodeCancelledContext(t *testing.T) {
	requireRG(t)
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello\n"), 0o644)
	reg := tools.NewRegistry()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := reg.Execute(ctx, "search_code", root, json.RawMessage(`{"query":"hello"}`))
	if res.OK {
		t.Fatalf("cancelled search = %+v, want error", res)
	}
}

func TestRegistry(t *testing.T) {
	reg := tools.NewRegistry()
	names := reg.Names()
	want := map[string]bool{
		"list_files":  true,
		"read_file":   true,
		"write_file":  true,
		"search_code": true,
		"run_command": true,
		"git_diff":    true,
		"web_fetch":   true,
		"ask_user":    true,
	}
	if len(names) != len(want) {
		t.Fatalf("names = %v", names)
	}
	for _, n := range names {
		if !want[n] {
			t.Fatalf("unexpected tool %q", n)
		}
	}
	res := reg.Execute(context.Background(), "nope", t.TempDir(), json.RawMessage(`{}`))
	if res.OK || !strings.Contains(res.Output, "unknown tool") {
		t.Fatalf("unknown tool result = %+v", res)
	}
	// Empty args are treated as {}.
	res = reg.Execute(context.Background(), "list_files", t.TempDir(), nil)
	if !res.OK {
		t.Fatalf("empty args list_files = %+v", res)
	}
}

// TestSearchCodeIgnoresRipgrepConfig covers MV-014: the rg subprocess gets the
// scrubbed allowlist environment, so RIPGREP_CONFIG_PATH cannot change search
// behavior (for example disabling line numbers or re-including hidden files).
func TestSearchCodeIgnoresRipgrepConfig(t *testing.T) {
	requireRG(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.ts"), []byte("first\nneedle here\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	cfg := filepath.Join(t.TempDir(), "ripgreprc")
	if err := os.WriteFile(cfg, []byte("--no-line-number\n--no-filename\n"), 0o644); err != nil {
		t.Fatalf("write rc: %v", err)
	}
	t.Setenv("RIPGREP_CONFIG_PATH", cfg)
	reg := tools.NewRegistry()
	res := execTool(t, reg, root, "search_code", map[string]any{"query": "needle"})
	if !res.OK {
		t.Fatalf("search = %+v", res)
	}
	if !strings.Contains(res.Output, "a.ts:2:needle here") {
		t.Fatalf("rg honored RIPGREP_CONFIG_PATH (missing file:line:match): %q", res.Output)
	}
}

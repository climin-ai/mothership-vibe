package tools_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func TestListFilesTree(t *testing.T) {
	root, _ := setupJail(t)
	reg := tools.NewRegistry()
	// Add ignored + protected + nested entries.
	_ = os.MkdirAll(filepath.Join(root, "node_modules", "pkg"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "node_modules", "pkg", "index.js"), []byte("x"), 0o644)
	_ = os.MkdirAll(filepath.Join(root, "src", "nested"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "src", "nested", "deep.ts"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "README.md"), []byte("x"), 0o644)

	res := execTool(t, reg, root, "list_files", map[string]any{})
	if !res.OK || res.Truncated {
		t.Fatalf("list = %+v", res)
	}
	out := res.Output
	// Present: src/, src/app.ts, src/nested/, src/nested/deep.ts, sub/, README.md
	for _, want := range []string{"src/", "src/app.ts", "src/nested/", "src/nested/deep.ts", "README.md"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n%s", want, out)
		}
	}
	// Absent: .git, node_modules, .env, .env.local (the .env.example template
	// is intentionally visible).
	for _, bad := range []string{".git", "node_modules", ".env.local", "sub/.env"} {
		if strings.Contains(out, bad) {
			t.Errorf("output must not include %q\n%s", bad, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if line == ".env" {
			t.Errorf("output must not list .env\n%s", out)
		}
	}

	// maxDepth=1 lists only top-level entries (no nested children).
	res = execTool(t, reg, root, "list_files", map[string]any{"maxDepth": 1})
	if !res.OK {
		t.Fatalf("maxDepth=1 = %+v", res)
	}
	if !strings.Contains(res.Output, "src/") || strings.Contains(res.Output, "src/app.ts") {
		t.Fatalf("maxDepth=1 output = %q", res.Output)
	}

	// Subdirectory listing.
	res = execTool(t, reg, root, "list_files", map[string]any{"path": "src"})
	if !res.OK || !strings.Contains(res.Output, "app.ts") || strings.Contains(res.Output, "src/") {
		t.Fatalf("src listing = %+v", res)
	}

	// Invalid depth, traversal, file path.
	if res = execTool(t, reg, root, "list_files", map[string]any{"maxDepth": 11}); res.OK {
		t.Fatalf("maxDepth 11 = %+v, want error", res)
	}
	if res = execTool(t, reg, root, "list_files", map[string]any{"path": "../outside"}); res.OK || res.Blocked != "sandbox_violation" {
		t.Fatalf("traversal = %+v, want sandbox_violation", res)
	}
	if res = execTool(t, reg, root, "list_files", map[string]any{"path": "README.md"}); res.OK {
		t.Fatalf("list file = %+v, want error", res)
	}
	if res = execTool(t, reg, root, "list_files", map[string]any{"path": "nope"}); res.OK {
		t.Fatalf("list missing = %+v, want error", res)
	}
}

func TestListFilesEntryCap(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "many")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	for i := 0; i < tools.ListFilesMaxEntries+5; i++ {
		name := filepath.Join(dir, fmt.Sprintf("f%05d.txt", i))
		if err := os.WriteFile(name, nil, 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	reg := tools.NewRegistry()
	res := execTool(t, reg, root, "list_files", map[string]any{"path": "many"})
	if !res.OK || !res.Truncated {
		t.Fatalf("cap list = ok:%v truncated:%v", res.OK, res.Truncated)
	}
	lines := strings.Split(res.Output, "\n")
	if len(lines) != tools.ListFilesMaxEntries {
		t.Fatalf("entries = %d, want %d", len(lines), tools.ListFilesMaxEntries)
	}
}

package tools_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func TestIsProtectedSegment(t *testing.T) {
	cases := []struct {
		seg  string
		want bool
	}{
		{".git", true},
		{".gitignore", false},
		{".gitmodules", false},
		{".env", true},
		{".env.local", true},
		{".env.production", true},
		{"env", false},
		{"my.env", false},
		{".env.example", false},
		{".env.sample", false},
		{".envrc", true},
		{".envrc.local", true},
		{".gitconfig", true},
		{"hooks.json", true},
		{"hooks.json.bak", true},
		{".ENV", true},
		{".Env.Local", true},
		{".GIT", true},
		{".GITCONFIG", true},
		{".ENV.EXAMPLE", false},
		{"src", false},
		{"README.md", false},
	}
	for _, tc := range cases {
		if got := tools.IsProtectedSegment(tc.seg); got != tc.want {
			t.Errorf("IsProtectedSegment(%q) = %v, want %v", tc.seg, got, tc.want)
		}
	}
}

func setupJail(t *testing.T) (root string, outside string) {
	t.Helper()
	base := t.TempDir()
	root = filepath.Join(base, "workspace")
	outside = filepath.Join(base, "outside")
	for _, d := range []string{filepath.Join(root, "src"), filepath.Join(root, "sub"), filepath.Join(root, ".git"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	write := func(p, content string) {
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	write(filepath.Join(root, "src", "app.ts"), "export const app = 1;\n")
	write(filepath.Join(root, ".env"), "SECRET=1\n")
	write(filepath.Join(root, ".env.local"), "SECRET=2\n")
	write(filepath.Join(root, ".env.example"), "SECRET=\n")
	write(filepath.Join(root, ".git", "config"), "[core]\n")
	write(filepath.Join(root, "sub", ".env"), "SECRET=3\n")
	write(filepath.Join(outside, "secret.txt"), "top secret\n")
	// symlink inside -> outside (escape) and inside -> inside (allowed)
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "link-out")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "src", "app.ts"), filepath.Join(root, "link-in")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	return root, outside
}

func TestResolvePath(t *testing.T) {
	root, outside := setupJail(t)
	realRoot, _ := filepath.EvalSymlinks(root)

	cases := []struct {
		name     string
		rel      string
		wantErr  error
		wantPath string
	}{
		{"empty is root", "", nil, realRoot},
		{"nested file", "src/app.ts", nil, filepath.Join(realRoot, "src", "app.ts")},
		{"dot prefix", "./src/app.ts", nil, filepath.Join(realRoot, "src", "app.ts")},
		{"template allowed", ".env.example", nil, filepath.Join(realRoot, ".env.example")},
		{"template sample allowed", ".env.sample", nil, filepath.Join(realRoot, ".env.sample")},
		{"new file in existing dir", "src/new.ts", nil, filepath.Join(realRoot, "src", "new.ts")},
		{"symlink inside root allowed", "link-in", nil, filepath.Join(realRoot, "src", "app.ts")},
		{"traversal", "../outside/secret.txt", tools.ErrSandboxViolation, ""},
		{"nested traversal", "src/../../outside/secret.txt", tools.ErrSandboxViolation, ""},
		{"absolute path", "/etc/passwd", tools.ErrSandboxViolation, ""},
		{"symlink escape", "link-out", tools.ErrSandboxViolation, ""},
		{"missing parent", "missing/file.txt", tools.ErrSandboxViolation, ""},
		{"protected .env", ".env", tools.ErrProtectedPath, ""},
		{"protected .env.local", ".env.local", tools.ErrProtectedPath, ""},
		{"protected nested .env", "sub/.env", tools.ErrProtectedPath, ""},
		{"protected .git", ".git/config", tools.ErrProtectedPath, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tools.ResolvePath(root, tc.rel)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ResolvePath(%q) err = %v, want %v", tc.rel, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolvePath(%q) unexpected err: %v", tc.rel, err)
			}
			if got != tc.wantPath {
				t.Fatalf("ResolvePath(%q) = %q, want %q", tc.rel, got, tc.wantPath)
			}
		})
	}
	_ = outside
}

// TestProtectedConfigFilesAreJailed covers MV-010: .envrc, .gitconfig and
// hooks.json are protected for reads and writes like .git and .env*.
func TestProtectedConfigFilesAreJailed(t *testing.T) {
	root, _ := setupJail(t)
	reg := tools.NewRegistry()
	for _, name := range []string{".envrc", ".gitconfig", "hooks.json"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("original"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	for _, name := range []string{".envrc", ".gitconfig", "hooks.json"} {
		if res := execTool(t, reg, root, "read_file", map[string]any{"path": name}); res.OK || res.Blocked != "protected_path" {
			t.Errorf("read_file %s = %+v, want blocked protected_path", name, res)
		}
		if res := execTool(t, reg, root, "write_file", map[string]any{"path": name, "content": "x"}); res.OK || res.Blocked != "protected_path" {
			t.Errorf("write_file %s = %+v, want blocked protected_path", name, res)
		}
		if raw, _ := os.ReadFile(filepath.Join(root, name)); string(raw) != "original" {
			t.Errorf("%s was modified: %q", name, raw)
		}
	}
	// Case-insensitive mounts must not bypass the check either.
	if res := execTool(t, reg, root, "read_file", map[string]any{"path": ".ENV"}); res.OK || res.Blocked != "protected_path" {
		t.Errorf("read_file .ENV = %+v, want blocked protected_path", res)
	}
}

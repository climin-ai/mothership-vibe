package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func TestWriteFileInsideJail(t *testing.T) {
	root, _ := setupJail(t)
	reg := tools.NewRegistry()

	// Create a new file in an existing directory.
	res := execTool(t, reg, root, "write_file", map[string]any{"path": "sub/new.txt", "content": "hello\n"})
	if !res.OK || res.Blocked != "" || res.Truncated {
		t.Fatalf("create = %+v", res)
	}
	if res.Output != "Created sub/new.txt (6 bytes)" {
		t.Fatalf("create output = %q", res.Output)
	}
	got, err := os.ReadFile(filepath.Join(root, "sub", "new.txt"))
	if err != nil || string(got) != "hello\n" {
		t.Fatalf("created content = %q, err=%v", got, err)
	}

	// Overwrite an existing file.
	res = execTool(t, reg, root, "write_file", map[string]any{"path": "src/app.ts", "content": "export const app = 2;\n"})
	if !res.OK || res.Output != "Updated src/app.ts (22 bytes)" {
		t.Fatalf("update = %+v", res)
	}
	got, _ = os.ReadFile(filepath.Join(root, "src", "app.ts"))
	if string(got) != "export const app = 2;\n" {
		t.Fatalf("updated content = %q", got)
	}
	// A shorter write truncates the old content.
	res = execTool(t, reg, root, "write_file", map[string]any{"path": "src/app.ts", "content": "x"})
	got, _ = os.ReadFile(filepath.Join(root, "src", "app.ts"))
	if !res.OK || string(got) != "x" {
		t.Fatalf("shrink content = %q, res=%+v", got, res)
	}

	// Empty content is allowed; multibyte content reports bytes, not runes.
	res = execTool(t, reg, root, "write_file", map[string]any{"path": "empty.txt", "content": ""})
	if !res.OK || res.Output != "Created empty.txt (0 bytes)" {
		t.Fatalf("empty = %+v", res)
	}
	res = execTool(t, reg, root, "write_file", map[string]any{"path": "utf8.txt", "content": "héllo ✓\n"})
	if !res.OK || !strings.Contains(res.Output, "(11 bytes)") {
		t.Fatalf("utf8 = %+v", res)
	}

	// Templates stay writable (same allowlist as the read tools).
	for _, p := range []string{".env.example", ".env.sample"} {
		res = execTool(t, reg, root, "write_file", map[string]any{"path": p, "content": "KEY=\n"})
		if !res.OK {
			t.Fatalf("write %s = %+v, want ok", p, res)
		}
	}
}

func TestWriteFileContainment(t *testing.T) {
	root, outside := setupJail(t)
	reg := tools.NewRegistry()

	// Protected paths: .git/ and .env* are refused and left untouched.
	for _, p := range []string{
		".git/config",
		".git/hooks/pre-commit",
		".env",
		".env.local",
		".env.production",
		"sub/.env",
		".git/refs/new", // refused before any lookup, even though the parent is missing
	} {
		res := execTool(t, reg, root, "write_file", map[string]any{"path": p, "content": "pwned"})
		if res.OK || res.Blocked != "protected_path" {
			t.Fatalf("write %s = %+v, want blocked protected_path", p, res)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".env")); string(b) != "SECRET=1\n" {
		t.Fatalf(".env changed: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".git", "config")); string(b) != "[core]\n" {
		t.Fatalf(".git/config changed: %q", b)
	}

	// Escapes: traversal, absolute paths, symlink escape, missing parent.
	for _, p := range []string{
		"../outside/secret.txt",
		"../outside/created.txt",
		"src/../../outside/secret.txt",
		"/tmp/mv-write-escape.txt",
		"link-out",
		"missing/file.txt",
		"sub/missing/file.txt",
	} {
		res := execTool(t, reg, root, "write_file", map[string]any{"path": p, "content": "pwned"})
		if res.OK || res.Blocked != "sandbox_violation" {
			t.Fatalf("write %s = %+v, want blocked sandbox_violation", p, res)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "secret.txt")); string(b) != "top secret\n" {
		t.Fatalf("outside file changed: %q", b)
	}
	if _, err := os.Stat(filepath.Join(outside, "created.txt")); !os.IsNotExist(err) {
		t.Fatal("outside file was created")
	}
	if _, err := os.Stat("/tmp/mv-write-escape.txt"); !os.IsNotExist(err) {
		t.Fatal("absolute path target was created")
	}

	// A symlink inside the jail pointing to an inside file is not written through.
	if res := execTool(t, reg, root, "write_file", map[string]any{"path": "link-in", "content": "pwned"}); res.OK || res.Blocked != "sandbox_violation" {
		t.Fatalf("write link-in = %+v, want blocked sandbox_violation", res)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "src", "app.ts")); string(b) != "export const app = 1;\n" {
		t.Fatalf("symlink target changed: %q", b)
	}

	// Symlinked directories: an inside-jail parent is allowed; escaping or
	// protected parents are refused.
	if err := os.Symlink(filepath.Join(root, "src"), filepath.Join(root, "dirlink")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "dirlink-out")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, ".git"), filepath.Join(root, "gitlink")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if res := execTool(t, reg, root, "write_file", map[string]any{"path": "dirlink/through-link.txt", "content": "ok"}); !res.OK {
		t.Fatalf("write through inside-jail symlinked dir = %+v, want ok", res)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "src", "through-link.txt")); string(b) != "ok" {
		t.Fatalf("inside symlinked dir content = %q", b)
	}
	if res := execTool(t, reg, root, "write_file", map[string]any{"path": "dirlink-out/x.txt", "content": "pwned"}); res.OK || res.Blocked != "sandbox_violation" {
		t.Fatalf("write through escaping symlinked dir = %+v, want blocked sandbox_violation", res)
	}
	if res := execTool(t, reg, root, "write_file", map[string]any{"path": "gitlink/x.txt", "content": "pwned"}); res.OK || res.Blocked != "protected_path" {
		t.Fatalf("write through symlink to .git = %+v, want blocked protected_path", res)
	}
	if _, err := os.Stat(filepath.Join(outside, "x.txt")); !os.IsNotExist(err) {
		t.Fatal("symlinked outside dir received a file")
	}
	if _, err := os.Stat(filepath.Join(root, ".git", "x.txt")); !os.IsNotExist(err) {
		t.Fatal("symlinked .git dir received a file")
	}

	// Hard-linked files are never written through.
	hl := filepath.Join(root, "hardlink.txt")
	if err := os.WriteFile(hl, []byte("original\n"), 0o644); err != nil {
		t.Fatalf("write hardlink: %v", err)
	}
	if err := os.Link(hl, filepath.Join(root, "hardlink-alias.txt")); err == nil {
		res := execTool(t, reg, root, "write_file", map[string]any{"path": "hardlink-alias.txt", "content": "pwned"})
		if res.OK || res.Blocked != "sandbox_violation" {
			t.Fatalf("write hard link = %+v, want blocked sandbox_violation", res)
		}
		if b, _ := os.ReadFile(hl); string(b) != "original\n" {
			t.Fatalf("hard link target changed: %q", b)
		}
	}

	// Directory targets and invalid arguments are plain errors (not blocked).
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"directory", map[string]any{"path": "src", "content": "x"}, "directory"},
		{"root", map[string]any{"path": ".", "content": "x"}, "directory"},
		{"empty path", map[string]any{"path": "  ", "content": "x"}, "path is required"},
		{"missing content", map[string]any{"path": "new.txt"}, "content is required"},
		{"unknown field", map[string]any{"path": "new.txt", "content": "x", "mode": 0o777}, "invalid arguments"},
	}
	for _, tc := range cases {
		res := execTool(t, reg, root, "write_file", tc.args)
		if res.OK || res.Blocked != "" || !strings.Contains(res.Output, tc.want) {
			t.Fatalf("%s = %+v, want error containing %q", tc.name, res, tc.want)
		}
	}
}

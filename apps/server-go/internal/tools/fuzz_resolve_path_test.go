package tools_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// FuzzResolvePath exercises malicious path shapes (traversal, absolute paths,
// symlinks, Unicode, trailing slashes, NULs) against the path jail. Invariant:
// any successful resolution stays strictly inside the canonical workspace root
// and never yields a protected segment.
func FuzzResolvePath(f *testing.F) {
	base := f.TempDir()
	root := filepath.Join(base, "workspace")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{
		filepath.Join(root, "src"),
		filepath.Join(root, "sub"),
		filepath.Join(root, "café", "日本語"),
		filepath.Join(root, ".git"),
		outside,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			f.Fatalf("mkdir %s: %v", d, err)
		}
	}
	write := func(p, content string) {
		f.Helper()
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			f.Fatalf("write %s: %v", p, err)
		}
	}
	write(filepath.Join(root, "src", "app.ts"), "app\n")
	write(filepath.Join(root, "café", "日本語", "文件.txt"), "unicode\n")
	write(filepath.Join(root, ".env"), "SECRET=1\n")
	write(filepath.Join(root, "sub", ".env"), "SECRET=2\n")
	write(filepath.Join(root, ".env.example"), "SECRET=\n")
	write(filepath.Join(outside, "secret.txt"), "secret\n")

	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "link-out")); err != nil {
		f.Skipf("symlink unsupported: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside), filepath.Join(root, "dir-out")); err != nil {
		f.Fatalf("symlink dir-out: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "src", "app.ts"), filepath.Join(root, "link-in")); err != nil {
		f.Fatalf("symlink link-in: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside), filepath.Join(root, "sub", "nested-out")); err != nil {
		f.Fatalf("symlink nested-out: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "missing-target"), filepath.Join(root, "dangling")); err != nil {
		f.Fatalf("symlink dangling: %v", err)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		f.Fatalf("eval root: %v", err)
	}

	seeds := []string{
		"",
		".",
		"./",
		"src/app.ts",
		"./src/./app.ts",
		"src//app.ts",
		"src/app.ts/",
		"src/new-file.txt",
		"café/日本語/文件.txt",
		"café/日本語/",
		"café/日本語/../新規.txt",
		"café/日本語/../../outside/secret.txt",
		"../outside/secret.txt",
		"src/../../outside/secret.txt",
		"..",
		"../",
		"....//outside",
		"/etc/passwd",
		"//etc/passwd",
		"\\..\\outside\\secret.txt",
		"link-out",
		"link-out/secret.txt",
		"link-in",
		"link-in/../.env",
		"dir-out/file.txt",
		"sub/nested-out",
		"sub/nested-out/secret.txt",
		"dangling",
		"dangling/file.txt",
		".env",
		"sub/.env",
		".ENV.LOCAL",
		".git/config",
		"hooks.json",
		".env.example",
		"missing/file.txt",
		"missing/..",
		"src/\x00app.ts",
		"\x00",
		"src/app.ts ",
		" src/app.ts",
		strings.Repeat("a/", 128) + "file.txt",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, rel string) {
		got, rerr := tools.ResolvePath(root, rel)
		if rerr != nil {
			if !errors.Is(rerr, tools.ErrSandboxViolation) && !errors.Is(rerr, tools.ErrProtectedPath) {
				t.Fatalf("ResolvePath(%q) returned unexpected error: %v", rel, rerr)
			}
			return
		}
		if !filepath.IsAbs(got) || filepath.Clean(got) != got {
			t.Fatalf("ResolvePath(%q) = %q, want a clean absolute path", rel, got)
		}
		relToRoot, rerr2 := filepath.Rel(realRoot, got)
		if rerr2 != nil || relToRoot == ".." || strings.HasPrefix(relToRoot, ".."+string(filepath.Separator)) {
			t.Fatalf("ResolvePath(%q) = %q escapes root %q", rel, got, realRoot)
		}
		if tools.ContainsProtectedSegment(relToRoot) {
			t.Fatalf("ResolvePath(%q) = %q resolves to a protected path", rel, got)
		}
		// If the target exists, the canonical path must also stay inside root.
		if real, eerr := filepath.EvalSymlinks(got); eerr == nil {
			realRel, rerr3 := filepath.Rel(realRoot, real)
			if rerr3 != nil || realRel == ".." || strings.HasPrefix(realRel, ".."+string(filepath.Separator)) {
				t.Fatalf("ResolvePath(%q) = %q resolves through a symlink outside root: %q", rel, got, real)
			}
		}
	})
}

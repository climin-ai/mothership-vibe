package tools_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

const cleanDiffMessage = "Working tree clean — no changes against HEAD"

// gitRepo creates a disposable git repository with a committed baseline.
func gitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Smoke", "GIT_AUTHOR_EMAIL=smoke@example.invalid",
			"GIT_COMMITTER_NAME=Smoke", "GIT_COMMITTER_EMAIL=smoke@example.invalid",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	run("init", "-b", "main")
	write("README.md", "# repo\n")
	write("src/app.ts", "export const app = 1;\n")
	write(".env", "SECRET=old\n")
	write(".env.example", "SECRET=\n")
	run("add", "-A")
	run("commit", "-m", "init")
	return dir
}

func TestGitDiffCleanAndModified(t *testing.T) {
	dir := gitRepo(t)
	reg := tools.NewRegistry()

	res := execTool(t, reg, dir, "git_diff", map[string]any{})
	if !res.OK || res.Truncated || res.Output != cleanDiffMessage {
		t.Fatalf("clean diff = %+v", res)
	}

	// Untracked files do not appear in git diff.
	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatalf("write untracked: %v", err)
	}
	res = execTool(t, reg, dir, "git_diff", map[string]any{})
	if !res.OK || res.Output != cleanDiffMessage {
		t.Fatalf("untracked diff = %+v", res)
	}

	// Modify a tracked file.
	if err := os.WriteFile(filepath.Join(dir, "src", "app.ts"), []byte("export const app = 2;\n"), 0o644); err != nil {
		t.Fatalf("write app: %v", err)
	}
	res = execTool(t, reg, dir, "git_diff", map[string]any{})
	if !res.OK || res.Truncated {
		t.Fatalf("modified diff = %+v", res)
	}
	for _, want := range []string{
		"diff --git a/src/app.ts b/src/app.ts",
		"--- a/src/app.ts",
		"+++ b/src/app.ts",
		"-export const app = 1;",
		"+export const app = 2;",
	} {
		if !strings.Contains(res.Output, want) {
			t.Fatalf("diff missing %q:\n%s", want, res.Output)
		}
	}

	// staged: true shows the index diff only; the working-tree diff is separate.
	cmd := exec.Command("git", "add", "src/app.ts")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "app.ts"), []byte("export const app = 3;\n"), 0o644); err != nil {
		t.Fatalf("write app: %v", err)
	}
	staged := execTool(t, reg, dir, "git_diff", map[string]any{"staged": true})
	if !staged.OK || !strings.Contains(staged.Output, "+export const app = 2;") || strings.Contains(staged.Output, "app = 3") {
		t.Fatalf("staged diff = %+v", staged)
	}
	work := execTool(t, reg, dir, "git_diff", map[string]any{})
	if !work.OK || !strings.Contains(work.Output, "+export const app = 3;") || !strings.Contains(work.Output, "-export const app = 2;") {
		t.Fatalf("working diff after stage = %+v", work)
	}
}

func TestGitDiffHidesProtectedPaths(t *testing.T) {
	dir := gitRepo(t)
	reg := tools.NewRegistry()

	// Only protected files changed → the diff is clean from the model's view.
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=new-value\n"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env.local"), []byte("SECRET=local\n"), 0o644); err != nil {
		t.Fatalf("write .env.local: %v", err)
	}
	res := execTool(t, reg, dir, "git_diff", map[string]any{})
	if !res.OK || res.Output != cleanDiffMessage {
		t.Fatalf("protected-only diff = %+v", res)
	}

	// Mixed change: the normal file shows, the protected ones never leak.
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# repo\nupdated\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	res = execTool(t, reg, dir, "git_diff", map[string]any{})
	if !res.OK || !strings.Contains(res.Output, "README.md") || !strings.Contains(res.Output, "+updated") {
		t.Fatalf("mixed diff = %+v", res)
	}
	if strings.Contains(res.Output, "SECRET") || strings.Contains(res.Output, ".env") {
		t.Fatalf("diff leaked a protected path:\n%s", res.Output)
	}

	// Templates are not protected: a modified .env.example stays visible.
	if err := os.WriteFile(filepath.Join(dir, ".env.example"), []byte("SECRET=placeholder\n"), 0o644); err != nil {
		t.Fatalf("write .env.example: %v", err)
	}
	res = execTool(t, reg, dir, "git_diff", map[string]any{})
	if !res.OK || !strings.Contains(res.Output, ".env.example") || !strings.Contains(res.Output, "+SECRET=placeholder") {
		t.Fatalf("template diff = %+v", res)
	}
}

func TestGitDiffSubdirectoryWorkspace(t *testing.T) {
	dir := gitRepo(t)
	reg := tools.NewRegistry()

	// The workspace is a subdirectory of a larger repository: changes outside
	// it are hidden and paths are reported relative to the workspace.
	sub := filepath.Join(dir, "src")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# repo\nchanged outside\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sub, "app.ts"), []byte("export const app = 2;\n"), 0o644); err != nil {
		t.Fatalf("write app: %v", err)
	}
	res := execTool(t, reg, sub, "git_diff", map[string]any{})
	if !res.OK || res.Truncated {
		t.Fatalf("subdir diff = %+v", res)
	}
	if !strings.Contains(res.Output, "diff --git a/app.ts b/app.ts") {
		t.Fatalf("subdir diff missing relative header:\n%s", res.Output)
	}
	if strings.Contains(res.Output, "README.md") || strings.Contains(res.Output, "changed outside") {
		t.Fatalf("subdir diff leaked a file outside the workspace:\n%s", res.Output)
	}
}

func TestGitDiffTruncatesAt50KB(t *testing.T) {
	dir := gitRepo(t)
	reg := tools.NewRegistry()

	var b strings.Builder
	b.WriteString("export const big = [\n")
	line := "  'line-of-text-0123456789abcdefghijklmnopqrstuvwxyz-0123456789',\n"
	for i := 0; i < 2000; i++ {
		b.WriteString(line)
	}
	b.WriteString("];\n")
	if err := os.WriteFile(filepath.Join(dir, "src", "app.ts"), []byte(b.String()), 0o644); err != nil {
		t.Fatalf("write big file: %v", err)
	}

	res := execTool(t, reg, dir, "git_diff", map[string]any{})
	if !res.OK || !res.Truncated {
		t.Fatalf("big diff = ok:%v truncated:%v", res.OK, res.Truncated)
	}
	marker := "\n[diff truncated at 50 KB — inspect specific files with read_file]"
	if !strings.HasSuffix(res.Output, marker) {
		t.Fatalf("truncated diff does not end with the marker: %q", res.Output[len(res.Output)-120:])
	}
	body := strings.TrimSuffix(res.Output, marker)
	if len(body) != tools.GitDiffMaxBytes {
		t.Fatalf("clipped body = %d bytes, want %d", len(body), tools.GitDiffMaxBytes)
	}
	if !strings.HasPrefix(body, "diff --git a/src/app.ts b/src/app.ts") {
		t.Fatalf("clipped body does not start with the diff header: %q", body[:min(80, len(body))])
	}
}

func TestGitDiffErrorsAndReadOnly(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	reg := tools.NewRegistry()

	// Outside a repository the tool reports a plain error.
	res := execTool(t, reg, t.TempDir(), "git_diff", map[string]any{})
	if res.OK || !strings.Contains(res.Output, "not a git repository") {
		t.Fatalf("non-repo diff = %+v", res)
	}

	// git_diff never touches the index or working tree.
	dir := gitRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# repo\nchanged\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	indexBefore, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	res = execTool(t, reg, dir, "git_diff", map[string]any{})
	if !res.OK {
		t.Fatalf("diff = %+v", res)
	}
	indexAfter, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	if !bytes.Equal(indexBefore, indexAfter) {
		t.Fatal("git_diff modified .git/index")
	}
	status := exec.Command("git", "status", "--porcelain")
	status.Dir = dir
	out, err := status.CombinedOutput()
	if err != nil {
		t.Fatalf("git status: %v\n%s", err, out)
	}
	if string(out) != " M README.md\n" {
		t.Fatalf("working tree changed by git_diff: %q", out)
	}

	// Unknown fields are rejected; nil/empty args mean "{}".
	res = execTool(t, reg, dir, "git_diff", map[string]any{"staged": true, "bogus": 1})
	if res.OK || !strings.Contains(res.Output, "invalid arguments") {
		t.Fatalf("bad args = %+v", res)
	}
	res = reg.Execute(context.Background(), "git_diff", dir, nil)
	if !res.OK {
		t.Fatalf("nil args = %+v", res)
	}
}

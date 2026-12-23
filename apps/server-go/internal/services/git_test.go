package services

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGitEnvScrubsRedirectingVariables(t *testing.T) {
	t.Setenv("GIT_DIR", "/tmp/evil")
	t.Setenv("GIT_WORK_TREE", "/tmp/evil")
	t.Setenv("GIT_INDEX_FILE", "/tmp/evil-index")
	t.Setenv("GIT_TERMINAL_PROMPT", "1")
	t.Setenv("GIT_EXTERNAL_DIFF", "/tmp/evil-diff")

	env := GitEnv("EXTRA=1")
	values := make(map[string]string)
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		values[key] = value
	}
	for _, blocked := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		if _, ok := values[blocked]; ok {
			t.Fatalf("%s leaked into the git environment", blocked)
		}
	}
	// GIT_EXTERNAL_DIFF is forced empty so no external diff program can run.
	if values["GIT_EXTERNAL_DIFF"] != "" {
		t.Fatalf("GIT_EXTERNAL_DIFF = %q, want empty", values["GIT_EXTERNAL_DIFF"])
	}
	if values["GIT_TERMINAL_PROMPT"] != "0" || values["GIT_PAGER"] != "cat" ||
		values["GIT_OPTIONAL_LOCKS"] != "0" || values["EXTRA"] != "1" {
		t.Fatalf("git env overrides = %+v", values)
	}
}

func TestGitBinaryDefaultsToGit(t *testing.T) {
	if GitBinary("") != "git" || GitBinary("  ") != "git" || GitBinary("/usr/bin/git") != "/usr/bin/git" {
		t.Fatal("GitBinary fallback broken")
	}
}

func TestRunGitErrorAndTimeoutMessages(t *testing.T) {
	ctx := context.Background()
	_, stderr, err := RunGit(ctx, "git", t.TempDir(), time.Second, nil, "rev-parse", "--show-toplevel")
	if err == nil {
		t.Fatal("expected an error outside a git repository")
	}
	if !strings.Contains(err.Error(), "not a git repository") || stderr == "" {
		t.Fatalf("err = %v, stderr = %q", err, stderr)
	}

	// A context that is already cancelled surfaces context.Canceled.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, _, err = RunGit(cancelled, "git", t.TempDir(), time.Second, nil, "status")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled RunGit err = %v, want context.Canceled", err)
	}

	// A command that outlives its timeout reports "git <subcommand> timed out".
	// RunGit always prepends git hardening flags, so use a small fake git
	// executable that ignores them and blocks instead of a non-git binary.
	if _, err := exec.LookPath("sh"); err == nil {
		fakeGit := filepath.Join(t.TempDir(), "fake-git")
		script := "#!/bin/sh\nexec sleep 5\n"
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake git: %v", err)
		}
		_, _, err = RunGit(ctx, fakeGit, t.TempDir(), 50*time.Millisecond, nil, "status")
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("timed-out RunGit err = %v", err)
		}
	}
}

func TestGitRepoHelpers(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()

	plain := t.TempDir()
	if _, err := RepoRoot(ctx, "git", plain); !errors.Is(err, ErrNotGitRepository) {
		t.Fatalf("RepoRoot(plain) = %v, want ErrNotGitRepository", err)
	}

	repo := initRepo(t)
	root, err := RepoRoot(ctx, "git", repo)
	if err != nil {
		t.Fatalf("RepoRoot: %v", err)
	}
	if resolved, _ := filepath.EvalSymlinks(repo); root != resolved && root != repo {
		t.Fatalf("RepoRoot = %q, want %q", root, repo)
	}
	head, err := HeadCommit(ctx, "git", repo)
	if err != nil || len(head) != 40 {
		t.Fatalf("HeadCommit = %q, %v", head, err)
	}

	// Clean tree, then unstaged, staged, untracked and ignored changes.
	dirty, err := IsWorkTreeDirty(ctx, "git", repo)
	if err != nil || dirty {
		t.Fatalf("fresh repo dirty = %v, %v", dirty, err)
	}
	writeFile(t, repo, "a.txt", "changed\n")
	if dirty, _ := IsWorkTreeDirty(ctx, "git", repo); !dirty {
		t.Fatal("modified tracked file not detected as dirty")
	}
	gitOut(t, repo, "add", "a.txt")
	if dirty, _ := IsWorkTreeDirty(ctx, "git", repo); !dirty {
		t.Fatal("staged change not detected as dirty")
	}
	gitOut(t, repo, "checkout", "--", "a.txt")
	writeFile(t, repo, "untracked.txt", "x\n")
	if dirty, _ := IsWorkTreeDirty(ctx, "git", repo); !dirty {
		t.Fatal("untracked file not detected as dirty")
	}
	if err := os.Remove(filepath.Join(repo, "untracked.txt")); err != nil {
		t.Fatalf("remove: %v", err)
	}
	writeFile(t, repo, ".gitignore", "*.log\n")
	gitOut(t, repo, "add", ".gitignore")
	gitOut(t, repo, "commit", "-q", "-m", "ignore logs")
	writeFile(t, repo, "noise.log", "ignored\n")
	if dirty, err := IsWorkTreeDirty(ctx, "git", repo); err != nil || dirty {
		t.Fatalf("ignored file counted as dirty: %v, %v", dirty, err)
	}

	// Branches: existence, listing and deletion.
	if exists, err := BranchExists(ctx, "git", repo, "main"); err != nil || !exists {
		t.Fatalf("BranchExists(main) = %v, %v", exists, err)
	}
	if exists, err := BranchExists(ctx, "git", repo, "vibe/force-fr_1/worker-1"); err != nil || exists {
		t.Fatalf("BranchExists(missing) = %v, %v", exists, err)
	}
	gitOut(t, repo, "branch", "vibe/force-fr_1/worker-1")
	gitOut(t, repo, "branch", "vibe/force-fr_1/worker-2")
	gitOut(t, repo, "branch", "other")
	branches, err := ListBranches(ctx, "git", repo, "vibe/force-fr_1/*")
	if err != nil || len(branches) != 2 || branches[0] != "vibe/force-fr_1/worker-1" || branches[1] != "vibe/force-fr_1/worker-2" {
		t.Fatalf("ListBranches = %v, %v", branches, err)
	}
	if err := DeleteBranch(ctx, "git", repo, "vibe/force-fr_1/worker-1"); err != nil {
		t.Fatalf("DeleteBranch: %v", err)
	}
	if exists, _ := BranchExists(ctx, "git", repo, "vibe/force-fr_1/worker-1"); exists {
		t.Fatal("branch still exists after DeleteBranch")
	}
	// DeleteBranch on a missing branch is an error.
	if err := DeleteBranch(ctx, "git", repo, "vibe/force-fr_1/worker-1"); err == nil {
		t.Fatal("DeleteBranch(missing) should error")
	}

	// Worktrees: add via git directly, list, prune.
	wt := filepath.Join(t.TempDir(), "wt")
	gitOut(t, repo, "worktree", "add", "-q", "-b", "vibe/force-fr_2/worker-1", wt, "HEAD")
	paths, err := ListWorktrees(ctx, "git", repo)
	if err != nil || len(paths) != 2 || !strings.HasSuffix(paths[1], "wt") {
		t.Fatalf("ListWorktrees = %v, %v", paths, err)
	}
	if err := os.RemoveAll(wt); err != nil {
		t.Fatalf("remove worktree dir: %v", err)
	}
	if err := PruneWorktrees(ctx, "git", repo); err != nil {
		t.Fatalf("PruneWorktrees: %v", err)
	}
	if paths, _ := ListWorktrees(ctx, "git", repo); len(paths) != 1 {
		t.Fatalf("worktrees after prune = %v", paths)
	}

	// Unborn HEAD: a fresh repository with no commits returns "".
	unborn := filepath.Join(t.TempDir(), "unborn")
	if err := os.MkdirAll(unborn, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	gitOut(t, unborn, "init", "-q", "-b", "main")
	if head, err := HeadCommit(ctx, "git", unborn); err != nil || head != "" {
		t.Fatalf("HeadCommit(unborn) = %q, %v; want empty", head, err)
	}
}

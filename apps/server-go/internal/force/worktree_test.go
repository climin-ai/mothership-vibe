package force

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// initWorktreeRepo creates a git repository with one commit on main and
// returns its folder.
func initWorktreeRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	runGit(t, dir, "init", "-q", "-b", "main")
	writeRepoFile(t, dir, "a.txt", "alpha\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "initial")
	return dir
}

func writeRepoFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

// runGit runs git in dir and returns trimmed combined output.
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func runGitErr(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func serviceErrKind(t *testing.T, err error) error {
	t.Helper()
	var svcErr *services.ServiceError
	if !errors.As(err, &svcErr) {
		t.Fatalf("error %v is not a *services.ServiceError", err)
	}
	return svcErr.Kind
}

func assertExists(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Stat(path)
	if want && err != nil {
		t.Fatalf("expected %s to exist: %v", path, err)
	}
	if !want && err == nil {
		t.Fatalf("expected %s to be gone", path)
	}
}

func branchNames(t *testing.T, repo, pattern string) []string {
	t.Helper()
	out := runGit(t, repo, "branch", "--list", "--format=%(refname:short)", pattern)
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

func worktreePaths(t *testing.T, repo string) []string {
	t.Helper()
	out := runGit(t, repo, "worktree", "list", "--porcelain")
	paths := make([]string, 0)
	for _, line := range strings.Split(out, "\n") {
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			paths = append(paths, strings.TrimSpace(path))
		}
	}
	return paths
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func TestWorktreePathsAndBranchNames(t *testing.T) {
	m := NewWorktreeManager("/data/vibe")
	if got := BranchName("fr_abc", "worker-1"); got != "vibe/force-fr_abc/worker-1" {
		t.Fatalf("BranchName = %q", got)
	}
	if got := m.RunDir("fr_abc"); got != "/data/vibe/force/fr_abc" {
		t.Fatalf("RunDir = %q", got)
	}
	if got := m.WorktreePath("fr_abc", "worker-2"); got != "/data/vibe/force/fr_abc/worktrees/worker-2" {
		t.Fatalf("WorktreePath = %q", got)
	}
	if got := m.WorktreesDir("fr_abc"); got != "/data/vibe/force/fr_abc/worktrees" {
		t.Fatalf("WorktreesDir = %q", got)
	}
}

func TestCreateRunCreatesThreeWorktrees(t *testing.T) {
	repo := initWorktreeRepo(t)
	head := runGit(t, repo, "rev-parse", "HEAD")
	dataDir := filepath.Join(t.TempDir(), "data")
	m := NewWorktreeManager(dataDir)
	ctx := context.Background()

	workers := []string{"worker-1", "worker-2", "worker-3"}
	worktrees, err := m.CreateRun(ctx, repo, "fr_test", workers)
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if len(worktrees) != 3 {
		t.Fatalf("worktrees = %d, want 3", len(worktrees))
	}
	expectedBranches := []string{
		"vibe/force-fr_test/worker-1",
		"vibe/force-fr_test/worker-2",
		"vibe/force-fr_test/worker-3",
	}
	for i, wt := range worktrees {
		if wt.RunID != "fr_test" || wt.WorkerName != workers[i] || wt.BaseCommit != head {
			t.Fatalf("worktree[%d] = %+v", i, wt)
		}
		if wt.Branch != expectedBranches[i] {
			t.Fatalf("branch = %q, want %q", wt.Branch, expectedBranches[i])
		}
		if wt.Path != filepath.Join(dataDir, "force", "fr_test", "worktrees", workers[i]) {
			t.Fatalf("path = %q", wt.Path)
		}
		// The worktree is a real checkout at HEAD on its own branch.
		if got := runGit(t, wt.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != expectedBranches[i] {
			t.Fatalf("worktree branch = %q, want %q", got, expectedBranches[i])
		}
		if got := runGit(t, wt.Path, "rev-parse", "HEAD"); got != head {
			t.Fatalf("worktree HEAD = %q, want %q", got, head)
		}
		if content, err := os.ReadFile(filepath.Join(wt.Path, "a.txt")); err != nil || string(content) != "alpha\n" {
			t.Fatalf("worktree file = %q, %v", content, err)
		}
		info, err := os.Stat(filepath.Join(wt.Path, ".git"))
		if err != nil || info.IsDir() {
			t.Fatalf(".git should be a worktree pointer file: %v, isDir=%v", err, err == nil && info.IsDir())
		}
		// Every branch exists in the repository and is registered as a worktree.
		if !contains(branchNames(t, repo, "vibe/force-fr_test/*"), expectedBranches[i]) {
			t.Fatalf("branch %s missing", expectedBranches[i])
		}
		if !contains(worktreePaths(t, repo), wt.Path) {
			t.Fatalf("worktree %s not registered", wt.Path)
		}
	}

	// Workers are isolated: a commit in worker-1 does not touch main or worker-2.
	writeRepoFile(t, worktrees[0].Path, "worker1.txt", "only here\n")
	runGit(t, worktrees[0].Path, "add", "-A")
	runGit(t, worktrees[0].Path, "commit", "-q", "-m", "worker-1 work")
	if out := runGit(t, repo, "status", "--porcelain"); out != "" {
		t.Fatalf("main repo dirty after worker commit: %q", out)
	}
	assertExists(t, filepath.Join(worktrees[1].Path, "worker1.txt"), false)
	if got := runGit(t, repo, "rev-parse", "main"); got != head {
		t.Fatalf("main moved to %q", got)
	}
	if got := runGit(t, repo, "rev-parse", expectedBranches[0]); got == head {
		t.Fatal("worker-1 branch did not record the commit")
	}
	// The workspace itself stays clean.
	dirty, err := services.IsWorkTreeDirty(ctx, "git", repo)
	if err != nil || dirty {
		t.Fatalf("workspace dirty = %v, %v", dirty, err)
	}
}

func TestCreateRunCheckpointsDirtyTree(t *testing.T) {
	// Continuous work without mutating HEAD: a dirty work tree (staged,
	// unstaged or untracked non-secret changes) is captured in a detached
	// temporary-index commit object so every worktree starts from ALL local
	// non-secret work while the user's branch HEAD, working tree and index stay
	// untouched — and protected files (.env*, hooks.json) are never snapshotted.
	cases := []struct {
		name    string
		dirty   func(t *testing.T, repo string)
		checkIn func(t *testing.T, worktreePath string)
	}{
		{"modified tracked file", func(t *testing.T, repo string) {
			writeRepoFile(t, repo, "a.txt", "changed\n")
		}, func(t *testing.T, worktreePath string) {
			if got := readRepoFile(t, worktreePath, "a.txt"); got != "changed\n" {
				t.Fatalf("worktree a.txt = %q", got)
			}
		}},
		{"staged change", func(t *testing.T, repo string) {
			writeRepoFile(t, repo, "a.txt", "staged\n")
			runGit(t, repo, "add", "a.txt")
		}, func(t *testing.T, worktreePath string) {
			if got := readRepoFile(t, worktreePath, "a.txt"); got != "staged\n" {
				t.Fatalf("worktree a.txt = %q", got)
			}
		}},
		{"untracked file", func(t *testing.T, repo string) {
			writeRepoFile(t, repo, "new.txt", "untracked\n")
		}, func(t *testing.T, worktreePath string) {
			assertExists(t, filepath.Join(worktreePath, "new.txt"), true)
		}},
		{"untracked secret excluded while template kept", func(t *testing.T, repo string) {
			writeRepoFile(t, repo, ".env", "SECRET=nope\n")
			writeRepoFile(t, repo, ".env.local", "SECRET=nope2\n")
			writeRepoFile(t, repo, ".env.example", "SECRET=placeholder\n")
		}, func(t *testing.T, worktreePath string) {
			assertExists(t, filepath.Join(worktreePath, ".env"), false)
			assertExists(t, filepath.Join(worktreePath, ".env.local"), false)
			assertExists(t, filepath.Join(worktreePath, ".env.example"), true)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := initWorktreeRepo(t)
			base := runGit(t, repo, "rev-parse", "HEAD")
			tc.dirty(t, repo)
			statusBefore := runGit(t, repo, "status", "--porcelain")
			m := NewWorktreeManager(filepath.Join(t.TempDir(), "data"))
			worktrees, err := m.CreateRun(context.Background(), repo, "fr_dirty", []string{"worker-1", "worker-2"})
			if err != nil {
				t.Fatalf("CreateRun on a dirty tree: %v", err)
			}
			if len(worktrees) != 2 {
				t.Fatalf("worktrees = %d, want 2", len(worktrees))
			}
			// User's branch HEAD and working tree MUST NOT move or be cleaned.
			head := runGit(t, repo, "rev-parse", "HEAD")
			if head != base {
				t.Fatalf("HEAD moved from %s to %s; detached snapshot must not mutate user branch", base, head)
			}
			if statusAfter := runGit(t, repo, "status", "--porcelain"); statusAfter != statusBefore {
				t.Fatalf("workspace status changed from %q to %q", statusBefore, statusAfter)
			}
			for _, worktree := range worktrees {
				tc.checkIn(t, worktree.Path)
				if worktree.BaseCommit == base {
					t.Fatalf("worktree %s BaseCommit equals old HEAD; expected detached snapshot", worktree.WorkerName)
				}
				if got := runGit(t, worktree.Path, "rev-parse", "HEAD"); got != worktree.BaseCommit {
					t.Fatalf("worktree %s HEAD = %s, want detached snapshot %s", worktree.WorkerName, got, worktree.BaseCommit)
				}
				if parent := runGit(t, worktree.Path, "rev-parse", "HEAD^"); parent != base {
					t.Fatalf("worktree %s detached snapshot parent = %s, want user HEAD %s", worktree.WorkerName, parent, base)
				}
			}
		})
	}

	// Only protected secret files dirty -> HEAD reused, no secret committed.
	repo := initWorktreeRepo(t)
	base := runGit(t, repo, "rev-parse", "HEAD")
	writeRepoFile(t, repo, ".env", "SECRET=keep-out\n")
	m := NewWorktreeManager(filepath.Join(t.TempDir(), "data"))
	wts, err := m.CreateRun(context.Background(), repo, "fr_envonly", []string{"worker-1"})
	if err != nil {
		t.Fatalf("CreateRun with .env only: %v", err)
	}
	if wts[0].BaseCommit != base {
		t.Fatalf("expected clean HEAD reuse when only .env is untracked, got %s vs %s", wts[0].BaseCommit, base)
	}
	assertExists(t, filepath.Join(wts[0].Path, ".env"), false)

	// A clean tree is not committed again.
	repo = initWorktreeRepo(t)
	head := runGit(t, repo, "rev-parse", "HEAD")
	m = NewWorktreeManager(filepath.Join(t.TempDir(), "data"))
	wts, err = m.CreateRun(context.Background(), repo, "fr_clean", []string{"worker-1"})
	if err != nil {
		t.Fatalf("CreateRun on a clean tree: %v", err)
	}
	if got := runGit(t, repo, "rev-parse", "HEAD"); got != head || wts[0].BaseCommit != head {
		t.Fatalf("clean tree HEAD moved or created snapshot: head=%s base=%s", got, wts[0].BaseCommit)
	}

	// Ignored files do not make the tree dirty (no snapshot, no changes).
	repo = initWorktreeRepo(t)
	writeRepoFile(t, repo, ".gitignore", "*.log\n")
	runGit(t, repo, "add", ".gitignore")
	runGit(t, repo, "commit", "-q", "-m", "gitignore")
	head = runGit(t, repo, "rev-parse", "HEAD")
	writeRepoFile(t, repo, "noise.log", "ignored\n")
	m = NewWorktreeManager(filepath.Join(t.TempDir(), "data"))
	wts, err = m.CreateRun(context.Background(), repo, "fr_ignored", []string{"worker-1"})
	if err != nil {
		t.Fatalf("CreateRun with only ignored files: %v", err)
	}
	if wts[0].BaseCommit != head {
		t.Fatalf("ignored file triggered detached snapshot: got %s, want %s", wts[0].BaseCommit, head)
	}
}

func worktreePathsCount(t *testing.T, repo string) int {
	t.Helper()
	return len(worktreePaths(t, repo))
}

func TestCreateRunRejectsNonGitAndUnbornReposWith422(t *testing.T) {
	ctx := context.Background()
	m := NewWorktreeManager(filepath.Join(t.TempDir(), "data"))

	plain := t.TempDir()
	_, err := m.CreateRun(ctx, plain, "fr_nogit", []string{"worker-1"})
	if kind := serviceErrKind(t, err); kind != services.ErrUnprocessable {
		t.Fatalf("non-git kind = %v, want ErrUnprocessable", kind)
	}
	if !strings.Contains(err.Error(), "not a git repository") {
		t.Fatalf("non-git message = %q", err.Error())
	}

	missing := filepath.Join(t.TempDir(), "does-not-exist")
	_, err = m.CreateRun(ctx, missing, "fr_missing", []string{"worker-1"})
	if kind := serviceErrKind(t, err); kind != services.ErrUnprocessable {
		t.Fatalf("missing folder kind = %v, want ErrUnprocessable", kind)
	}

	// A git repository with no commits yet.
	if _, lookErr := exec.LookPath("git"); lookErr == nil {
		unborn := filepath.Join(t.TempDir(), "unborn")
		if err := os.MkdirAll(unborn, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		runGit(t, unborn, "init", "-q", "-b", "main")
		_, err = m.CreateRun(ctx, unborn, "fr_unborn", []string{"worker-1"})
		if kind := serviceErrKind(t, err); kind != services.ErrUnprocessable {
			t.Fatalf("unborn kind = %v, want ErrUnprocessable", kind)
		}
		if !strings.Contains(err.Error(), "no commits yet") {
			t.Fatalf("unborn message = %q", err.Error())
		}
	}

	// A relative path is a validation error (400).
	_, err = m.CreateRun(ctx, "relative/path", "fr_rel", []string{"worker-1"})
	if kind := serviceErrKind(t, err); kind != services.ErrValidation {
		t.Fatalf("relative path kind = %v, want ErrValidation", kind)
	}
}

func TestCreateRunValidation(t *testing.T) {
	repo := initWorktreeRepo(t)
	m := NewWorktreeManager(filepath.Join(t.TempDir(), "data"))
	ctx := context.Background()

	bad := []struct {
		name    string
		runID   string
		workers []string
	}{
		{"empty run id", "", []string{"worker-1"}},
		{"run id traversal", "../escape", []string{"worker-1"}},
		{"run id slash", "fr/1", []string{"worker-1"}},
		{"run id too long", strings.Repeat("a", 65), []string{"worker-1"}},
		{"no workers", "fr_ok", nil},
		{"empty worker", "fr_ok", []string{""}},
		{"worker traversal", "fr_ok", []string{"../x"}},
		{"worker slash", "fr_ok", []string{"worker/1"}},
		{"worker uppercase", "fr_ok", []string{"Worker-1"}},
		{"duplicate worker", "fr_ok", []string{"worker-1", "worker-1"}},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			_, err := m.CreateRun(ctx, repo, tc.runID, tc.workers)
			if err == nil {
				t.Fatal("expected a validation error")
			}
			if kind := serviceErrKind(t, err); kind != services.ErrValidation {
				t.Fatalf("kind = %v, want ErrValidation", kind)
			}
		})
	}
	// Nothing was created by any of the rejected calls.
	entries, err := os.ReadDir(filepath.Join(m.dataDir, "force"))
	if err == nil && len(entries) != 0 {
		t.Fatalf("rejected calls left run directories: %v", entries)
	}
}

func TestCreateRunAllOrNothingOnFailure(t *testing.T) {
	ctx := context.Background()
	repo := initWorktreeRepo(t)
	m := NewWorktreeManager(filepath.Join(t.TempDir(), "data"))

	// Pre-create worker-2's branch so the second worktree fails after worker-1
	// was already created.
	runGit(t, repo, "branch", "vibe/force-fr_fail/worker-2")
	_, err := m.CreateRun(ctx, repo, "fr_fail", []string{"worker-1", "worker-2"})
	if err == nil {
		t.Fatal("expected an error when the branch already exists")
	}
	if kind := serviceErrKind(t, err); kind != services.ErrConflict {
		t.Fatalf("kind = %v, want ErrConflict", kind)
	}
	// worker-1 was rolled back: worktree, branch and directories are gone.
	assertExists(t, m.WorktreePath("fr_fail", "worker-1"), false)
	assertExists(t, m.WorktreesDir("fr_fail"), false)
	assertExists(t, m.RunDir("fr_fail"), false)
	if branches := branchNames(t, repo, "vibe/force-fr_fail/*"); len(branches) != 1 || branches[0] != "vibe/force-fr_fail/worker-2" {
		t.Fatalf("branches after rollback = %v, want only the pre-existing worker-2", branches)
	}
	if paths := worktreePaths(t, repo); len(paths) != 1 {
		t.Fatalf("worktrees after rollback = %v, want main only", paths)
	}

	// An existing directory at the target path is a conflict too.
	repo2 := initWorktreeRepo(t)
	m2 := NewWorktreeManager(filepath.Join(t.TempDir(), "data"))
	if err := os.MkdirAll(m2.WorktreePath("fr_dup", "worker-2"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	_, err = m2.CreateRun(ctx, repo2, "fr_dup", []string{"worker-1", "worker-2"})
	if err == nil || serviceErrKind(t, err) != services.ErrConflict {
		t.Fatalf("existing path error = %v, want ErrConflict", err)
	}
	if branches := branchNames(t, repo2, "vibe/force-fr_dup/*"); len(branches) != 0 {
		t.Fatalf("branches after path conflict = %v", branches)
	}
	if paths := worktreePaths(t, repo2); len(paths) != 1 {
		t.Fatalf("worktrees after path conflict = %v, want main only", paths)
	}
}

func TestRemoveRunRemovesWorktreesAndKeepsBranches(t *testing.T) {
	ctx := context.Background()
	repo := initWorktreeRepo(t)
	dataDir := filepath.Join(t.TempDir(), "data")
	m := NewWorktreeManager(dataDir)
	workers := []string{"worker-1", "worker-2", "worker-3"}
	worktrees, err := m.CreateRun(ctx, repo, "fr_clean", workers)
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	// Commit in worker-1 so we can prove the branch keeps its work.
	writeRepoFile(t, worktrees[0].Path, "done.txt", "committed work\n")
	runGit(t, worktrees[0].Path, "add", "-A")
	runGit(t, worktrees[0].Path, "commit", "-q", "-m", "worker-1 commit")
	workerCommit := runGit(t, worktrees[0].Path, "rev-parse", "HEAD")

	removed, err := m.RemoveRun(ctx, repo, "fr_clean")
	if err != nil {
		t.Fatalf("RemoveRun: %v", err)
	}
	if removed != 3 {
		t.Fatalf("removed = %d, want 3", removed)
	}
	for _, wt := range worktrees {
		assertExists(t, wt.Path, false)
	}
	assertExists(t, m.WorktreesDir("fr_clean"), false)
	assertExists(t, m.RunDir("fr_clean"), false)
	if paths := worktreePaths(t, repo); len(paths) != 1 {
		t.Fatalf("worktrees after cleanup = %v, want main only", paths)
	}
	// Branches are kept, including worker-1's commit.
	branches := branchNames(t, repo, "vibe/force-fr_clean/*")
	if len(branches) != 3 {
		t.Fatalf("branches after cleanup = %v, want 3", branches)
	}
	for _, wt := range worktrees {
		if !contains(branches, wt.Branch) {
			t.Fatalf("branch %s was deleted by cleanup", wt.Branch)
		}
	}
	if got := runGit(t, repo, "rev-parse", "vibe/force-fr_clean/worker-1"); got != workerCommit {
		t.Fatalf("worker-1 branch = %q, want %q", got, workerCommit)
	}
	// Cleanup is idempotent.
	if removed, err := m.RemoveRun(ctx, repo, "fr_clean"); err != nil || removed != 0 {
		t.Fatalf("second RemoveRun = %d, %v; want 0, nil", removed, err)
	}
	// Invalid run IDs are rejected.
	if _, err := m.RemoveRun(ctx, repo, "../x"); serviceErrKind(t, err) != services.ErrValidation {
		t.Fatalf("bad run id error = %v", err)
	}
}

func TestRemoveRunKeepsRunFilesAndWorksWithoutRepo(t *testing.T) {
	ctx := context.Background()
	repo := initWorktreeRepo(t)
	dataDir := filepath.Join(t.TempDir(), "data")
	m := NewWorktreeManager(dataDir)
	if _, err := m.CreateRun(ctx, repo, "fr_keep", []string{"worker-1", "worker-2"}); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	// P5.3 will write board.jsonl / members.json into the run directory; they
	// must survive worktree cleanup.
	boardFile := filepath.Join(m.RunDir("fr_keep"), "board.jsonl")
	if err := os.WriteFile(boardFile, []byte(`{"seq":1}`+"\n"), 0o600); err != nil {
		t.Fatalf("write board: %v", err)
	}
	removed, err := m.RemoveRun(ctx, repo, "fr_keep")
	if err != nil || removed != 2 {
		t.Fatalf("RemoveRun = %d, %v", removed, err)
	}
	assertExists(t, m.WorktreesDir("fr_keep"), false)
	assertExists(t, boardFile, true)

	// When the workspace folder is gone, RemoveRun still removes the
	// worktree directories.
	if _, err := m.CreateRun(ctx, repo, "fr_gone", []string{"worker-1"}); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if err := os.RemoveAll(repo); err != nil {
		t.Fatalf("remove repo: %v", err)
	}
	removed, err = m.RemoveRun(ctx, repo, "fr_gone")
	if err != nil || removed != 1 {
		t.Fatalf("RemoveRun without repo = %d, %v", removed, err)
	}
	assertExists(t, m.WorktreePath("fr_gone", "worker-1"), false)
	assertExists(t, m.RunDir("fr_gone"), false)
}

func TestRemoveWorkerRemovesOneWorktreeAndKeepsBranch(t *testing.T) {
	ctx := context.Background()
	repo := initWorktreeRepo(t)
	m := NewWorktreeManager(filepath.Join(t.TempDir(), "data"))
	worktrees, err := m.CreateRun(ctx, repo, "fr_one", []string{"worker-1", "worker-2"})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if err := m.RemoveWorker(ctx, repo, "fr_one", "worker-1"); err != nil {
		t.Fatalf("RemoveWorker: %v", err)
	}
	assertExists(t, worktrees[0].Path, false)
	assertExists(t, worktrees[1].Path, true)
	paths := worktreePaths(t, repo)
	if len(paths) != 2 || !contains(paths, worktrees[1].Path) {
		t.Fatalf("worktrees after RemoveWorker = %v", paths)
	}
	branches := branchNames(t, repo, "vibe/force-fr_one/*")
	if len(branches) != 2 || !contains(branches, "vibe/force-fr_one/worker-1") {
		t.Fatalf("branches after RemoveWorker = %v", branches)
	}
	// Removing a worker that has no worktree is a no-op; bad names are rejected.
	if err := m.RemoveWorker(ctx, repo, "fr_one", "worker-9"); err != nil {
		t.Fatalf("RemoveWorker missing = %v", err)
	}
	if err := m.RemoveWorker(ctx, repo, "fr_one", "../x"); serviceErrKind(t, err) != services.ErrValidation {
		t.Fatalf("bad worker error = %v", err)
	}
	// Removing the last worker leaves the run directory clean.
	if err := m.RemoveWorker(ctx, repo, "fr_one", "worker-2"); err != nil {
		t.Fatalf("RemoveWorker last: %v", err)
	}
	assertExists(t, m.RunDir("fr_one"), false)
	if paths := worktreePaths(t, repo); len(paths) != 1 {
		t.Fatalf("worktrees after removing all workers = %v", paths)
	}
}

func TestGuardWorkspace(t *testing.T) {
	ctx := context.Background()
	m := NewWorktreeManager(filepath.Join(t.TempDir(), "data"))
	repo := initWorktreeRepo(t)
	root, err := m.GuardWorkspace(ctx, repo)
	if err != nil {
		t.Fatalf("GuardWorkspace: %v", err)
	}
	if root == "" {
		t.Fatal("GuardWorkspace returned an empty root")
	}
	// A subdirectory of the repo resolves to the same root.
	sub := filepath.Join(repo, "nested")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if root2, err := m.GuardWorkspace(ctx, sub); err != nil || root2 != root {
		t.Fatalf("subdir root = %q, %v; want %q", root2, err, root)
	}
}

func TestGuardWorkspaceRejectsSymlinkedGit(t *testing.T) {
	ctx := context.Background()
	repo := initWorktreeRepo(t)
	fakeDir := filepath.Join(t.TempDir(), "symlink-repo")
	if err := os.MkdirAll(fakeDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Symlink(filepath.Join(repo, ".git"), filepath.Join(fakeDir, ".git")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	m := NewWorktreeManager(filepath.Join(t.TempDir(), "data"))
	_, err := m.GuardWorkspace(ctx, fakeDir)
	if err == nil {
		t.Fatal("expected symlinked .git to be rejected")
	}
	if kind := serviceErrKind(t, err); kind != services.ErrUnprocessable {
		t.Fatalf("kind = %v, want ErrUnprocessable", kind)
	}
}

func TestRemoveRunRefusesDirtyOrSymlinkedWithoutForce(t *testing.T) {
	ctx := context.Background()
	repo := initWorktreeRepo(t)
	dataDir := filepath.Join(t.TempDir(), "data")
	m := NewWorktreeManager(dataDir)

	wts, err := m.CreateRun(ctx, repo, "fr_guard", []string{"worker-1", "worker-2"})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	// Dirty worktree refused unless RemoveRunForce is called.
	writeRepoFile(t, wts[0].Path, "uncommitted.txt", "keep me\n")
	if _, err := m.RemoveRun(ctx, repo, "fr_guard"); err == nil {
		t.Fatal("expected RemoveRun to refuse uncommitted worktree")
	}
	assertExists(t, wts[0].Path, true)

	// Symlinked entry inside worker-2 also refused without force.
	if err := os.Symlink(filepath.Join(repo, "a.txt"), filepath.Join(wts[1].Path, "link.txt")); err == nil {
		if err := m.RemoveWorker(ctx, repo, "fr_guard", "worker-2"); err == nil {
			t.Fatal("expected RemoveWorker to refuse symlinked contents")
		}
		assertExists(t, wts[1].Path, true)
	}

	// Explicit force removal succeeds cleanly.
	if removed, err := m.RemoveRunForce(ctx, repo, "fr_guard"); err != nil || removed != 2 {
		t.Fatalf("RemoveRunForce = %d, %v; want 2, nil", removed, err)
	}
	assertExists(t, wts[0].Path, false)
	assertExists(t, wts[1].Path, false)
}

// Package force implements the multi-agent Force runtime: per-worker git
// worktrees (P5.2), the shared board and Force tools (P5.3), budgets and the
// run lifecycle (P5.4), and apply-selected (P5.6).
package force

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

const (
	// BranchPrefix is the shared Force branch prefix (packages/shared
	// FORCE_BRANCH_PREFIX): worker branches are vibe/force-<run>/<worker>.
	BranchPrefix = "vibe/force"

	// worktreesSubdir is the directory under <VIBE_DATA_DIR>/force/<run>/ that
	// holds the worker worktrees (docs/ARCHITECTURE.md §4.5).
	worktreesSubdir = "worktrees"

	defaultWorktreeGitTimeout = 30 * time.Second
)

// Run IDs are generated internally (fr_<hex>); worker names are
// major / captain / private-<n>. Both are validated before they become path
// segments or branch names.
var (
	runIDPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	workerPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
)

// Worktree describes one worker's isolated checkout for a Force run.
type Worktree struct {
	RunID      string `json:"run_id"`
	WorkerName string `json:"worker_name"`
	Branch     string `json:"branch_name"`
	Path       string `json:"worktree_path"`
	BaseCommit string `json:"base_commit"`
}

// WorktreeManager creates and removes per-worker git worktrees for a Force run.
//
// Layout (docs/ARCHITECTURE.md §4.5):
//
//	<VIBE_DATA_DIR>/force/<run_id>/worktrees/<worker_name>   — worker worktree
//	vibe/force-<run_id>/<worker_name>                        — worker branch
//
// Branches are created at the workspace's current HEAD commit and are kept
// after cleanup so committed work stays recoverable (P5.6 apply/diffs).
type WorktreeManager struct {
	dataDir   string
	gitBinary string
	timeout   time.Duration
}

// NewWorktreeManager wires the manager rooted at VIBE_DATA_DIR.
func NewWorktreeManager(dataDir string) *WorktreeManager {
	return &WorktreeManager{
		dataDir:   dataDir,
		gitBinary: "git",
		timeout:   defaultWorktreeGitTimeout,
	}
}

// WithGitBinary overrides the git executable (tests / unusual installations).
func (m *WorktreeManager) WithGitBinary(binary string) *WorktreeManager {
	m.gitBinary = binary
	return m
}

// BranchName returns the worker branch vibe/force-<run>/<worker>.
func BranchName(runID, workerName string) string {
	return fmt.Sprintf("%s-%s/%s", BranchPrefix, runID, workerName)
}

// RunDir returns <VIBE_DATA_DIR>/force/<run_id>.
func (m *WorktreeManager) RunDir(runID string) string {
	return filepath.Join(m.dataDir, "force", runID)
}

// WorktreesDir returns <VIBE_DATA_DIR>/force/<run_id>/worktrees.
func (m *WorktreeManager) WorktreesDir(runID string) string {
	return filepath.Join(m.RunDir(runID), worktreesSubdir)
}

// WorktreePath returns <VIBE_DATA_DIR>/force/<run_id>/worktrees/<worker>.
func (m *WorktreeManager) WorktreePath(runID, workerName string) string {
	return filepath.Join(m.WorktreesDir(runID), workerName)
}

func validateRunID(runID string) error {
	if !runIDPattern.MatchString(runID) {
		return services.ValidationErr("run_id must match ^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$")
	}
	return nil
}

func validateWorkerName(name string) error {
	if !workerPattern.MatchString(name) {
		return services.ValidationErr("worker name must match ^[a-z0-9][a-z0-9-]{0,31}$")
	}
	return nil
}

// GuardWorkspace verifies that workspacePath is a git repository with at
// least one commit (without following a symlinked .git entry) and returns the
// repository root. A dirty working tree is NOT refused — CreateRun captures a
// detached temporary-index snapshot commit instead of mutating HEAD. Failures
// are *services.ServiceError: 400 for a non-absolute path, 422 for a missing
// folder, a symlinked .git, a non-git folder or an unborn HEAD (docs/API.md §9.1).
func (m *WorktreeManager) GuardWorkspace(ctx context.Context, workspacePath string) (string, error) {
	dir := strings.TrimSpace(workspacePath)
	if dir == "" || !filepath.IsAbs(dir) {
		return "", services.ValidationErr("workspace path must be an absolute path")
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", services.UnprocessableErr("Workspace folder does not exist")
	}
	if err := rejectSymlinkedGit(dir); err != nil {
		return "", err
	}
	repoRoot, err := services.RepoRoot(ctx, m.gitBinary, dir)
	if err != nil {
		if errors.Is(err, services.ErrNotGitRepository) {
			return "", services.UnprocessableErr("Workspace is not a git repository")
		}
		return "", services.UnprocessableErr("git repository could not be inspected: %v", err)
	}
	if err := rejectSymlinkedGit(repoRoot); err != nil {
		return "", err
	}
	head, err := services.HeadCommit(ctx, m.gitBinary, repoRoot)
	if err != nil {
		return "", services.UnprocessableErr("git repository could not be inspected: %v", err)
	}
	if head == "" {
		return "", services.UnprocessableErr("Workspace has no commits yet; make an initial commit before starting a Force run")
	}
	return repoRoot, nil
}

// rejectSymlinkedGit refuses a directory whose `.git` entry is a symlink.
func rejectSymlinkedGit(dir string) error {
	info, err := os.Lstat(filepath.Join(dir, ".git"))
	if err != nil {
		return nil
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return services.UnprocessableErr("Symlinked .git is not supported for Force worktrees")
	}
	return nil
}

// verifyWorktreeBacklink checks that a worktree's `.git` entry is a regular
// file (not a symlink or directory) whose `gitdir:` target resolves inside the
// repository's canonical common git directory's `worktrees/` folder.
func (m *WorktreeManager) verifyWorktreeBacklink(ctx context.Context, repoRoot, wtPath string) error {
	dotGit := filepath.Join(wtPath, ".git")
	info, err := os.Lstat(dotGit)
	if err != nil {
		return fmt.Errorf("worktree .git missing: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return errors.New("worktree .git must be a regular pointer file")
	}
	data, err := os.ReadFile(dotGit)
	if err != nil {
		return fmt.Errorf("read worktree .git: %w", err)
	}
	gitDirLine := ""
	for _, line := range strings.Split(string(data), "\n") {
		if target, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:"); ok {
			gitDirLine = strings.TrimSpace(target)
			break
		}
	}
	if gitDirLine == "" {
		return errors.New("worktree .git pointer is missing gitdir target")
	}
	if !filepath.IsAbs(gitDirLine) {
		gitDirLine = filepath.Join(wtPath, gitDirLine)
	}
	realTarget, err := filepath.EvalSymlinks(gitDirLine)
	if err != nil {
		return fmt.Errorf("worktree gitdir target cannot be resolved: %w", err)
	}
	commonOut, _, err := services.RunGit(ctx, m.gitBinary, repoRoot, m.timeout, nil, "rev-parse", "--git-common-dir")
	if err != nil {
		return fmt.Errorf("resolve repository common dir: %w", err)
	}
	commonDir := strings.TrimSpace(commonOut)
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(repoRoot, commonDir)
	}
	realCommon, err := filepath.EvalSymlinks(commonDir)
	if err != nil {
		return fmt.Errorf("repository common dir cannot be resolved: %w", err)
	}
	expectedParent := filepath.Join(filepath.Clean(realCommon), "worktrees") + string(filepath.Separator)
	if !strings.HasPrefix(filepath.Clean(realTarget)+string(filepath.Separator), expectedParent) {
		return fmt.Errorf("worktree backlink %q escapes repository worktrees dir", realTarget)
	}
	return nil
}

// CreateRun creates one worktree and branch per worker name, all based on the
// workspace's current HEAD commit. The workspace is checked with
// GuardWorkspace first (git repo, clean tree, at least one commit).
//
// It is all-or-nothing: when any worktree cannot be created, every worktree and
// branch created by this call is removed again before the error is returned.
func (m *WorktreeManager) CreateRun(ctx context.Context, workspacePath, runID string, workers []string) ([]Worktree, error) {
	if err := validateRunID(runID); err != nil {
		return nil, err
	}
	if len(workers) == 0 {
		return nil, services.ValidationErr("at least one worker is required")
	}
	seen := make(map[string]bool, len(workers))
	for _, name := range workers {
		if err := validateWorkerName(name); err != nil {
			return nil, err
		}
		if seen[name] {
			return nil, services.ValidationErr("duplicate worker name %q", name)
		}
		seen[name] = true
	}
	repoRoot, err := m.GuardWorkspace(ctx, workspacePath)
	if err != nil {
		return nil, err
	}
	// Continuous work without mutating HEAD: capture staged, unstaged and
	// untracked non-secret changes into a detached commit object using a
	// temporary index (never touching the user's branch or real index, and
	// excluding protected files such as .env* / hooks.json).
	base, _, err := services.DetachedSnapshotCommit(ctx, m.gitBinary, repoRoot,
		"Force base snapshot (detached): local work before the run\n\nCreated with a temporary index by Mothership Vibe so worker worktrees start from local non-secret changes without moving HEAD or modifying the index.",
		tools.ContainsProtectedSegment)
	if err != nil {
		return nil, services.UnprocessableErr("Force base snapshot failed: %v", err)
	}
	worktreesDir := m.WorktreesDir(runID)
	if err := os.MkdirAll(worktreesDir, 0o700); err != nil {
		return nil, fmt.Errorf("create worktrees directory: %w", err)
	}
	created := make([]Worktree, 0, len(workers))
	rollback := func() {
		cleanupCtx := context.WithoutCancel(ctx)
		for i := len(created) - 1; i >= 0; i-- {
			_ = m.removeWorktree(cleanupCtx, repoRoot, created[i].Path, true)
			_ = services.DeleteBranch(cleanupCtx, m.gitBinary, repoRoot, created[i].Branch)
		}
		_ = services.PruneWorktrees(cleanupCtx, m.gitBinary, repoRoot)
		m.forgetRun(runID)
		_ = os.RemoveAll(worktreesDir)
		_ = os.Remove(m.RunDir(runID)) // only when empty
	}
	for _, name := range workers {
		path := m.WorktreePath(runID, name)
		branch := BranchName(runID, name)
		if _, err := os.Lstat(path); err == nil {
			rollback()
			return nil, services.ConflictErr("Worktree for %s already exists", name)
		}
		exists, err := services.BranchExists(ctx, m.gitBinary, repoRoot, branch)
		if err != nil {
			rollback()
			return nil, fmt.Errorf("inspect branch %s: %w", branch, err)
		}
		if exists {
			rollback()
			return nil, services.ConflictErr("Branch %s already exists", branch)
		}
		if _, _, err := services.RunGit(ctx, m.gitBinary, repoRoot, m.timeout, nil,
			"worktree", "add", "-b", branch, path, base); err != nil {
			rollback()
			return nil, fmt.Errorf("create worktree %s: %w", name, err)
		}
		if err := m.verifyWorktreeBacklink(ctx, repoRoot, path); err != nil {
			_ = m.removeWorktree(context.WithoutCancel(ctx), repoRoot, path, true)
			_ = services.DeleteBranch(context.WithoutCancel(ctx), m.gitBinary, repoRoot, branch)
			rollback()
			return nil, fmt.Errorf("verify worktree %s: %w", name, err)
		}
		wt := Worktree{
			RunID:      runID,
			WorkerName: name,
			Branch:     branch,
			Path:       path,
			BaseCommit: base,
		}
		created = append(created, wt)
		m.recordWorktree(repoRoot, wt)
	}
	return created, nil
}

// WorkerSpec describes one existing member's worktree for EnsureRun.
type WorkerSpec struct {
	Name   string
	Branch string
	Path   string
}

// EnsureRun makes sure every worker's worktree exists for a resumed run
// (POST /force/{id}/continue): a registered worktree is kept as it is; a
// missing worktree whose branch survives is re-checked out FROM that branch,
// keeping the committed work; a worktree whose branch is gone is recreated
// from the workspace's current HEAD. The workspace must still be a git repo
// with at least one commit (GuardWorkspace). A dirty main tree is fine and is
// NOT checkpointed here — the resumed members work in their existing
// worktrees/branches, not off the main HEAD.
func (m *WorktreeManager) EnsureRun(ctx context.Context, workspacePath, runID string, workers []WorkerSpec) error {
	if err := validateRunID(runID); err != nil {
		return err
	}
	if len(workers) == 0 {
		return services.ValidationErr("at least one worker is required")
	}
	seen := make(map[string]bool, len(workers))
	for _, w := range workers {
		if err := validateWorkerName(w.Name); err != nil {
			return err
		}
		if seen[w.Name] {
			return services.ValidationErr("duplicate worker name %q", w.Name)
		}
		seen[w.Name] = true
		expectedPath := filepath.Clean(m.WorktreePath(runID, w.Name))
		if filepath.Clean(w.Path) != expectedPath || hasSymlinkComponent(m.dataDir, expectedPath) {
			return services.ValidationErr("worker %s worktree path is not app-owned", w.Name)
		}
		if w.Branch != BranchName(runID, w.Name) {
			return services.ValidationErr("worker %s branch is not app-owned", w.Name)
		}
	}
	repoRoot, err := m.GuardWorkspace(ctx, workspacePath)
	if err != nil {
		return err
	}
	// Drop stale registrations (a worktree dir deleted behind our back) so
	// `worktree list` and `worktree add` agree.
	_ = services.PruneWorktrees(ctx, m.gitBinary, repoRoot)
	registered := map[string]bool{}
	if list, lerr := services.ListWorktrees(ctx, m.gitBinary, repoRoot); lerr == nil {
		for _, wt := range list {
			registered[wt] = true
		}
	}
	worktreesDir := m.WorktreesDir(runID)
	if err := os.MkdirAll(worktreesDir, 0o700); err != nil {
		return fmt.Errorf("create worktrees directory: %w", err)
	}
	for _, w := range workers {
		registeredHere := registered[w.Path]
		if _, err := os.Lstat(w.Path); err == nil && !registeredHere {
			// A directory survives but git no longer knows it: clear it so the
			// checkout below can recreate the worktree.
			_ = os.RemoveAll(w.Path)
		}
		branchExists, berr := services.BranchExists(ctx, m.gitBinary, repoRoot, w.Branch)
		if berr != nil {
			return fmt.Errorf("inspect branch %s: %w", w.Branch, berr)
		}
		if registeredHere || (branchExists && w.Path != "") {
			// (Re-)checkout from the surviving branch keeps prior work.
			if _, err := os.Lstat(w.Path); err != nil {
				if !branchExists {
					return services.UnprocessableErr("Worktree for %s is missing and its branch no longer exists", w.Name)
				}
				if _, _, err := services.RunGit(ctx, m.gitBinary, repoRoot, m.timeout, nil,
					"worktree", "add", w.Path, w.Branch); err != nil {
					return fmt.Errorf("re-create worktree %s: %w", w.Name, err)
				}
				if err := m.verifyWorktreeBacklink(ctx, repoRoot, w.Path); err != nil {
					_ = m.removeWorktree(context.WithoutCancel(ctx), repoRoot, w.Path, true)
					return fmt.Errorf("verify worktree %s: %w", w.Name, err)
				}
				m.recordWorktree(repoRoot, Worktree{RunID: runID, WorkerName: w.Name, Branch: w.Branch, Path: w.Path})
			}
			continue
		}
		// No branch either: start this worker over from the current HEAD.
		base, err := services.HeadCommit(ctx, m.gitBinary, repoRoot)
		if err != nil || base == "" {
			return services.UnprocessableErr("Workspace HEAD could not be resolved")
		}
		if _, _, err := services.RunGit(ctx, m.gitBinary, repoRoot, m.timeout, nil,
			"worktree", "add", "-b", w.Branch, w.Path, base); err != nil {
			return fmt.Errorf("create worktree %s: %w", w.Name, err)
		}
		if err := m.verifyWorktreeBacklink(ctx, repoRoot, w.Path); err != nil {
			_ = m.removeWorktree(context.WithoutCancel(ctx), repoRoot, w.Path, true)
			_ = services.DeleteBranch(context.WithoutCancel(ctx), m.gitBinary, repoRoot, w.Branch)
			return fmt.Errorf("verify worktree %s: %w", w.Name, err)
		}
		m.recordWorktree(repoRoot, Worktree{RunID: runID, WorkerName: w.Name, Branch: w.Branch, Path: w.Path, BaseCommit: base})
	}
	return nil
}

// RemoveRun removes every worktree under <VIBE_DATA_DIR>/force/<run_id>/worktrees
// and keeps worker branches so committed work stays recoverable. It refuses
// recursive deletion of worktrees containing uncommitted changes or symlinks
// (use RemoveRunForce when explicitly confirmed). Other files in the run
// directory (board.jsonl, members.json) are left in place, and the run
// directory itself is removed only when empty. It is idempotent: a run with no
// worktrees returns 0, nil.
func (m *WorktreeManager) RemoveRun(ctx context.Context, workspacePath, runID string) (int, error) {
	return m.removeRun(ctx, workspacePath, runID, false)
}

// RemoveRunForce removes every worktree for runID even when a worktree holds
// uncommitted changes or symlinks. Call only after explicit confirmation.
func (m *WorktreeManager) RemoveRunForce(ctx context.Context, workspacePath, runID string) (int, error) {
	return m.removeRun(ctx, workspacePath, runID, true)
}

func (m *WorktreeManager) removeRun(ctx context.Context, workspacePath, runID string, force bool) (int, error) {
	if err := validateRunID(runID); err != nil {
		return 0, err
	}
	worktreesDir := m.WorktreesDir(runID)
	entries, err := os.ReadDir(worktreesDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	// The workspace may be gone, blank or no longer a repo; then only the
	// directories are removed (subject to symlink safety unless force=true).
	repoRoot := ""
	if strings.TrimSpace(workspacePath) != "" {
		if root, rerr := services.RepoRoot(ctx, m.gitBinary, workspacePath); rerr == nil {
			repoRoot = root
		}
	}
	removed := 0
	for _, entry := range entries {
		path := filepath.Join(worktreesDir, entry.Name())
		if repoRoot != "" {
			if err := m.removeWorktree(ctx, repoRoot, path, force); err != nil {
				return removed, err
			}
		} else if err := safeRemoveWorktreeDir(path, force); err != nil {
			return removed, err
		}
		removed++
	}
	if repoRoot != "" {
		_ = services.PruneWorktrees(ctx, m.gitBinary, repoRoot)
	}
	if err := os.Remove(worktreesDir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return removed, err
	}
	m.forgetRun(runID)
	_ = os.Remove(m.RunDir(runID)) // only when empty (keeps board.jsonl / members.json)
	return removed, nil
}

// RemoveWorker removes one worker's worktree and keeps its branch. It refuses
// recursive deletion of uncommitted or symlinked contents unless explicitly
// confirmed via RemoveWorkerForce. Removing a worker that has no worktree is a
// no-op.
func (m *WorktreeManager) RemoveWorker(ctx context.Context, workspacePath, runID, workerName string) error {
	return m.removeWorker(ctx, workspacePath, runID, workerName, false)
}

// RemoveWorkerForce removes one worker's worktree even when it contains
// uncommitted changes or symlinks. Call only after explicit confirmation.
func (m *WorktreeManager) RemoveWorkerForce(ctx context.Context, workspacePath, runID, workerName string) error {
	return m.removeWorker(ctx, workspacePath, runID, workerName, true)
}

func (m *WorktreeManager) removeWorker(ctx context.Context, workspacePath, runID, workerName string, force bool) error {
	if err := validateRunID(runID); err != nil {
		return err
	}
	if err := validateWorkerName(workerName); err != nil {
		return err
	}
	path := m.WorktreePath(runID, workerName)
	repoRoot := ""
	if strings.TrimSpace(workspacePath) != "" {
		root, err := services.RepoRoot(ctx, m.gitBinary, workspacePath)
		if err != nil {
			if !errors.Is(err, services.ErrNotGitRepository) {
				return err
			}
		} else {
			repoRoot = root
		}
	}
	if repoRoot == "" {
		if rmErr := safeRemoveWorktreeDir(path, force); rmErr != nil {
			return rmErr
		}
	} else {
		if err := m.removeWorktree(ctx, repoRoot, path, force); err != nil {
			return err
		}
		_ = services.PruneWorktrees(ctx, m.gitBinary, repoRoot)
	}
	m.forgetWorker(runID, workerName)
	_ = os.Remove(m.WorktreesDir(runID)) // only when empty
	_ = os.Remove(m.RunDir(runID))       // only when empty
	return nil
}

// removeWorktree unregisters and deletes one worktree. Before removing, it
// rejects symlinked roots and (unless force is true) refuses to delete a
// worktree containing uncommitted changes or symlinks. Directories removed via
// fallback are renamed aside first so open file handles do not leave a
// half-deleted worktree at the live path.
func (m *WorktreeManager) removeWorktree(ctx context.Context, repoRoot, path string, force bool) error {
	info, lerr := os.Lstat(path)
	if errors.Is(lerr, os.ErrNotExist) {
		return nil
	}
	if lerr != nil {
		return lerr
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return services.ConflictErr("Refusing to remove symlinked worktree path %s", path)
	}
	if !force {
		if dirty, err := services.IsWorkTreeDirty(ctx, m.gitBinary, path); err == nil && dirty {
			return services.ConflictErr("Worktree %s has uncommitted changes; confirm force removal to delete", filepath.Base(path))
		}
		if hasSym, err := dirContainsSymlink(path); err == nil && hasSym {
			return services.ConflictErr("Worktree %s contains symlinks; confirm force removal to delete", filepath.Base(path))
		}
	}
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, path)
	if _, _, err := services.RunGit(ctx, m.gitBinary, repoRoot, m.timeout, nil, args...); err != nil {
		return safeRemoveWorktreeDir(path, force)
	}
	return nil
}

// safeRemoveWorktreeDir refuses symlinked roots and (unless force is true)
// trees containing symlinks, then renames the directory aside before removing
// it so open descriptors cannot leave a partial tree at the original path.
func safeRemoveWorktreeDir(path string, force bool) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return services.ConflictErr("Refusing to remove symlinked worktree path %s", path)
	}
	if !force {
		if hasSym, serr := dirContainsSymlink(path); serr == nil && hasSym {
			return services.ConflictErr("Worktree %s contains symlinks; confirm force removal to delete", filepath.Base(path))
		}
	}
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	aside := filepath.Join(filepath.Dir(path), fmt.Sprintf(".removing-%s-%s", filepath.Base(path), hex.EncodeToString(rnd[:])))
	if renameErr := os.Rename(path, aside); renameErr == nil {
		return os.RemoveAll(aside)
	}
	return os.RemoveAll(path)
}

// dirContainsSymlink reports whether any entry strictly under root is a symlink.
func dirContainsSymlink(root string) (bool, error) {
	found := false
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found, err
}

// Package force implements the multi-agent Force runtime: per-worker git
// worktrees (P5.2), the shared board and Force tools (P5.3), budgets and the
// run lifecycle (P5.4), and apply-selected (P5.6).
package force

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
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
// least one commit and returns the repository root. A dirty working tree is
// NOT refused — CreateRun checkpoints it into a local commit first
// (continuous work). Failures are *services.ServiceError: 400 for a
// non-absolute path, 422 for a missing folder, a non-git folder or an unborn
// HEAD (docs/API.md §9.1).
func (m *WorktreeManager) GuardWorkspace(ctx context.Context, workspacePath string) (string, error) {
	dir := strings.TrimSpace(workspacePath)
	if dir == "" || !filepath.IsAbs(dir) {
		return "", services.ValidationErr("workspace path must be an absolute path")
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", services.UnprocessableErr("Workspace folder does not exist")
	}
	repoRoot, err := services.RepoRoot(ctx, m.gitBinary, dir)
	if err != nil {
		if errors.Is(err, services.ErrNotGitRepository) {
			return "", services.UnprocessableErr("Workspace is not a git repository")
		}
		return "", services.UnprocessableErr("git repository could not be inspected: %v", err)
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
	// Continuous work: commit staged, unstaged and untracked changes to the
	// local HEAD as one checkpoint (never pushed) so every worktree starts
	// from ALL of the user's current work.
	checkpointed, err := services.CheckpointCommit(ctx, m.gitBinary, repoRoot,
		"Force checkpoint: local work before the run\n\nAuto-committed by Mothership Vibe when the Force run started so the worktrees start from every local change. Nothing is pushed; reset to undo.")
	if err != nil {
		return nil, services.UnprocessableErr("Force checkpoint commit failed: %v", err)
	}
	_ = checkpointed
	base, err := services.HeadCommit(ctx, m.gitBinary, repoRoot)
	if err != nil || base == "" {
		return nil, services.UnprocessableErr("Workspace HEAD could not be resolved")
	}
	worktreesDir := m.WorktreesDir(runID)
	if err := os.MkdirAll(worktreesDir, 0o700); err != nil {
		return nil, fmt.Errorf("create worktrees directory: %w", err)
	}
	created := make([]Worktree, 0, len(workers))
	rollback := func() {
		cleanupCtx := context.WithoutCancel(ctx)
		for i := len(created) - 1; i >= 0; i-- {
			_ = m.removeWorktree(cleanupCtx, repoRoot, created[i].Path)
			_ = services.DeleteBranch(cleanupCtx, m.gitBinary, repoRoot, created[i].Branch)
		}
		_ = services.PruneWorktrees(cleanupCtx, m.gitBinary, repoRoot)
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
		created = append(created, Worktree{
			RunID:      runID,
			WorkerName: name,
			Branch:     branch,
			Path:       path,
			BaseCommit: base,
		})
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
	}
	return nil
}

// RemoveRun removes every worktree under <VIBE_DATA_DIR>/force/<run_id>/worktrees
// (git worktree remove --force + prune) and deletes the worktrees directory.
// Worker branches are kept so committed work stays recoverable. Other files in
// the run directory (board.jsonl, members.json) are left in place, and the run
// directory itself is removed only when empty. It is idempotent: a run with no
// worktrees returns 0, nil.
func (m *WorktreeManager) RemoveRun(ctx context.Context, workspacePath, runID string) (int, error) {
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
	// directories are removed (best effort).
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
			_ = m.removeWorktree(ctx, repoRoot, path)
		} else if err := os.RemoveAll(path); err != nil {
			return removed, err
		}
		removed++
	}
	if repoRoot != "" {
		_ = services.PruneWorktrees(ctx, m.gitBinary, repoRoot)
	}
	if err := os.RemoveAll(worktreesDir); err != nil {
		return removed, err
	}
	_ = os.Remove(m.RunDir(runID)) // only when empty (keeps board.jsonl / members.json)
	return removed, nil
}

// RemoveWorker removes one worker's worktree (git worktree remove --force +
// prune) and keeps its branch. Removing a worker that has no worktree is a
// no-op.
func (m *WorktreeManager) RemoveWorker(ctx context.Context, workspacePath, runID, workerName string) error {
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
		if rmErr := os.RemoveAll(path); rmErr != nil {
			return rmErr
		}
	} else {
		if err := m.removeWorktree(ctx, repoRoot, path); err != nil {
			return err
		}
		_ = services.PruneWorktrees(ctx, m.gitBinary, repoRoot)
	}
	_ = os.Remove(m.WorktreesDir(runID)) // only when empty
	_ = os.Remove(m.RunDir(runID))       // only when empty
	return nil
}

// removeWorktree unregisters and deletes one worktree. When git refuses (the
// worktree is not registered any more, or the repository is gone), the
// directory is deleted directly so cleanup still succeeds.
func (m *WorktreeManager) removeWorktree(ctx context.Context, repoRoot, path string) error {
	if _, _, err := services.RunGit(ctx, m.gitBinary, repoRoot, m.timeout, nil,
		"worktree", "remove", "--force", path); err != nil {
		if rmErr := os.RemoveAll(path); rmErr != nil {
			return rmErr
		}
	}
	return nil
}

package force

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

const worktreeManifestFile = "worktrees-manifest.json"

// WorktreeManifestEntry tracks one active Force worktree on disk so crashes
// can be reconciled on server startup.
type WorktreeManifestEntry struct {
	RunID      string `json:"run_id"`
	WorkerName string `json:"worker_name"`
	RepoRoot   string `json:"repo_root"`
	Path       string `json:"path"`
	Branch     string `json:"branch"`
	CreatedAt  string `json:"created_at"`
}

type worktreeManifest struct {
	SchemaVersion int                     `json:"schema_version"`
	Entries       []WorktreeManifestEntry `json:"entries"`
}

// OrphanReport summarizes one startup orphan-worktree reconciliation pass.
type OrphanReport struct {
	Removed int      `json:"removed"`
	Kept    []string `json:"kept,omitempty"`
}

var manifestMu sync.Mutex

// ManifestPath returns <dataDir>/force/worktrees-manifest.json.
func (m *WorktreeManager) ManifestPath() string {
	return filepath.Join(m.dataDir, "force", worktreeManifestFile)
}

func (m *WorktreeManager) loadManifestLocked() worktreeManifest {
	mf := worktreeManifest{SchemaVersion: 1}
	data, err := os.ReadFile(m.ManifestPath())
	if err != nil {
		return mf
	}
	if err := json.Unmarshal(data, &mf); err != nil {
		return worktreeManifest{SchemaVersion: 1}
	}
	if mf.SchemaVersion == 0 {
		mf.SchemaVersion = 1
	}
	return mf
}

func (m *WorktreeManager) saveManifestLocked(mf worktreeManifest) error {
	path := m.ManifestPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".manifest-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func (m *WorktreeManager) recordWorktree(repoRoot string, wt Worktree) {
	if _, ok := m.appOwnedWorktreePath(wt.RunID, wt.WorkerName, wt.Path); !ok {
		return
	}
	repoRoot = validateRepoRoot(repoRoot)
	if repoRoot == "" {
		return
	}
	manifestMu.Lock()
	defer manifestMu.Unlock()
	mf := m.loadManifestLocked()
	filtered := mf.Entries[:0]
	for _, e := range mf.Entries {
		if e.RunID == wt.RunID && e.WorkerName == wt.WorkerName {
			continue
		}
		filtered = append(filtered, e)
	}
	mf.Entries = append(filtered, WorktreeManifestEntry{
		RunID:      wt.RunID,
		WorkerName: wt.WorkerName,
		RepoRoot:   repoRoot,
		Path:       wt.Path,
		Branch:     wt.Branch,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
	})
	_ = m.saveManifestLocked(mf)
}

func (m *WorktreeManager) forgetRun(runID string) {
	manifestMu.Lock()
	defer manifestMu.Unlock()
	mf := m.loadManifestLocked()
	out := mf.Entries[:0]
	for _, e := range mf.Entries {
		if e.RunID == runID {
			continue
		}
		out = append(out, e)
	}
	if len(out) == len(mf.Entries) {
		return
	}
	mf.Entries = out
	_ = m.saveManifestLocked(mf)
}

func (m *WorktreeManager) forgetWorker(runID, workerName string) {
	manifestMu.Lock()
	defer manifestMu.Unlock()
	mf := m.loadManifestLocked()
	out := mf.Entries[:0]
	for _, e := range mf.Entries {
		if e.RunID == runID && e.WorkerName == workerName {
			continue
		}
		out = append(out, e)
	}
	if len(out) == len(mf.Entries) {
		return
	}
	mf.Entries = out
	_ = m.saveManifestLocked(mf)
}

// pathWithin reports whether candidate is root or a descendant of root.
func pathWithin(root, candidate string) bool {
	root = filepath.Clean(root)
	candidate = filepath.Clean(candidate)
	if candidate == root {
		return true
	}
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// hasSymlinkComponent reports whether any component strictly below root down
// to target (inclusive) is a symlink. It uses Lstat and never follows links;
// a missing component is safe because nothing below it can exist without `..`.
func hasSymlinkComponent(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	if !pathWithin(root, target) {
		return true
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return true
	}
	if rel == "." {
		return false
	}
	cur := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." || part == ".." {
			return true
		}
		cur = filepath.Join(cur, part)
		info, lerr := os.Lstat(cur)
		if errors.Is(lerr, os.ErrNotExist) {
			return false
		}
		if lerr != nil {
			return true
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// appOwnedWorktreePath validates that runID and workerName are well-formed and
// that path is exactly the app-owned worktree path for them. Traversal,
// foreign paths and symlink components below dataDir are rejected so cleanup
// can never delete outside <dataDir>/force/<run_id>/worktrees/<worker>.
func (m *WorktreeManager) appOwnedWorktreePath(runID, workerName, path string) (string, bool) {
	if validateRunID(runID) != nil || validateWorkerName(workerName) != nil {
		return "", false
	}
	expected := filepath.Clean(m.WorktreePath(runID, workerName))
	if filepath.Clean(path) != expected {
		return "", false
	}
	if hasSymlinkComponent(m.dataDir, expected) {
		return "", false
	}
	return expected, true
}

// validateRepoRoot accepts only an absolute path from persisted metadata;
// callers still resolve it through git before using it.
func validateRepoRoot(repoRoot string) string {
	repoRoot = strings.TrimSpace(repoRoot)
	if repoRoot == "" || !filepath.IsAbs(repoRoot) {
		return ""
	}
	return filepath.Clean(repoRoot)
}

// ReconcileOrphans removes clean, unregistered/orphaned Force worktrees left
// behind after a crash, while preserving any run in knownRunIDs and refusing
// to delete dirty or symlink-containing directories (which are reported in
// OrphanReport.Kept instead). Only app-owned worktree paths with valid run and
// worker names are touched; worker branches are never deleted.
func (m *WorktreeManager) ReconcileOrphans(ctx context.Context, knownRunIDs map[string]bool) (OrphanReport, error) {
	var report OrphanReport

	manifestMu.Lock()
	mf := m.loadManifestLocked()
	manifestEntries := append([]WorktreeManifestEntry(nil), mf.Entries...)
	manifestMu.Unlock()

	knownRepos := make(map[string]string)
	keptEntries := make([]WorktreeManifestEntry, 0, len(manifestEntries))
	seenPaths := make(map[string]bool, len(manifestEntries))

	for _, e := range manifestEntries {
		// Ignore tampered/corrupt entries instead of trusting their paths.
		if validateRunID(e.RunID) != nil || validateWorkerName(e.WorkerName) != nil {
			report.Kept = append(report.Kept, "invalid manifest entry skipped")
			continue
		}
		path := filepath.Clean(m.WorktreePath(e.RunID, e.WorkerName))
		if filepath.Clean(e.Path) != path {
			report.Kept = append(report.Kept, "foreign manifest path skipped")
			continue
		}
		if hasSymlinkComponent(m.dataDir, path) {
			report.Kept = append(report.Kept, fmt.Sprintf("%s (symlink in worktree path)", path))
			keptEntries = append(keptEntries, e)
			continue
		}
		seenPaths[path] = true
		repoRoot := validateRepoRoot(e.RepoRoot)
		if repoRoot != "" {
			knownRepos[e.RunID] = repoRoot
		}
		if knownRunIDs[e.RunID] {
			keptEntries = append(keptEntries, e)
			continue
		}
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			if repoRoot != "" {
				_ = services.PruneWorktrees(ctx, m.gitBinary, repoRoot)
			}
			continue
		}
		var rmErr error
		if repoRoot != "" {
			if root, rerr := services.RepoRoot(ctx, m.gitBinary, repoRoot); rerr == nil {
				rmErr = m.removeWorktree(ctx, root, path, false)
				if rmErr == nil {
					_ = services.PruneWorktrees(ctx, m.gitBinary, root)
				}
			} else {
				rmErr = safeRemoveWorktreeDir(path, false)
			}
		} else {
			rmErr = safeRemoveWorktreeDir(path, false)
		}
		if rmErr != nil {
			report.Kept = append(report.Kept, fmt.Sprintf("%s (%v)", path, rmErr))
			keptEntries = append(keptEntries, e)
			continue
		}
		report.Removed++
		_ = os.Remove(m.WorktreesDir(e.RunID))
		_ = os.Remove(m.RunDir(e.RunID))
	}

	// Scan <dataDir>/force/*/worktrees/* for directories missing from the manifest
	// (e.g. SIGKILL before the manifest write finished).
	forceRoot := filepath.Join(m.dataDir, "force")
	runDirs, err := os.ReadDir(forceRoot)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return report, err
	}
	for _, runDir := range runDirs {
		if !runDir.IsDir() {
			continue
		}
		runID := runDir.Name()
		if knownRunIDs[runID] || !runIDPattern.MatchString(runID) {
			continue
		}
		wtDir := m.WorktreesDir(runID)
		if hasSymlinkComponent(m.dataDir, wtDir) {
			continue
		}
		workers, rerr := os.ReadDir(wtDir)
		if rerr != nil {
			continue
		}
		repoRoot := ""
		if raw := knownRepos[runID]; raw != "" {
			if root, rerr := services.RepoRoot(ctx, m.gitBinary, raw); rerr == nil {
				repoRoot = root
			}
		}
		for _, w := range workers {
			// Only app-owned worker directories are eligible.
			if !w.IsDir() || !workerPattern.MatchString(w.Name()) {
				continue
			}
			p, ok := m.appOwnedWorktreePath(runID, w.Name(), filepath.Join(wtDir, w.Name()))
			if !ok || seenPaths[p] {
				continue
			}
			var rmErr error
			if repoRoot != "" {
				rmErr = m.removeWorktree(ctx, repoRoot, p, false)
				if rmErr == nil {
					_ = services.PruneWorktrees(ctx, m.gitBinary, repoRoot)
				}
			} else {
				rmErr = safeRemoveWorktreeDir(p, false)
			}
			if rmErr != nil {
				report.Kept = append(report.Kept, fmt.Sprintf("%s (%v)", p, rmErr))
				continue
			}
			report.Removed++
		}
		_ = os.Remove(wtDir)
		_ = os.Remove(m.RunDir(runID))
	}

	manifestMu.Lock()
	mf.Entries = keptEntries
	saveErr := m.saveManifestLocked(mf)
	manifestMu.Unlock()
	return report, saveErr
}

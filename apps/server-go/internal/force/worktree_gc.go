package force

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

// ReconcileOrphans removes clean, unregistered/orphaned Force worktrees left
// behind after a crash, while preserving any run in knownRunIDs and refusing
// to delete dirty or symlink-containing directories (which are reported in
// OrphanReport.Kept instead).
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
		seenPaths[e.Path] = true
		if e.RepoRoot != "" {
			knownRepos[e.RunID] = e.RepoRoot
		}
		if knownRunIDs[e.RunID] {
			keptEntries = append(keptEntries, e)
			continue
		}
		if _, err := os.Lstat(e.Path); errors.Is(err, os.ErrNotExist) {
			if e.RepoRoot != "" {
				_ = services.PruneWorktrees(ctx, m.gitBinary, e.RepoRoot)
			}
			continue
		}
		var rmErr error
		if e.RepoRoot != "" {
			if root, rerr := services.RepoRoot(ctx, m.gitBinary, e.RepoRoot); rerr == nil {
				rmErr = m.removeWorktree(ctx, root, e.Path, false)
				if rmErr == nil {
					_ = services.PruneWorktrees(ctx, m.gitBinary, root)
				}
			} else {
				rmErr = safeRemoveWorktreeDir(e.Path, false)
			}
		} else {
			rmErr = safeRemoveWorktreeDir(e.Path, false)
		}
		if rmErr != nil {
			report.Kept = append(report.Kept, fmt.Sprintf("%s (%v)", e.Path, rmErr))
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
		workers, rerr := os.ReadDir(wtDir)
		if rerr != nil {
			continue
		}
		repoRoot := knownRepos[runID]
		for _, w := range workers {
			p := filepath.Join(wtDir, w.Name())
			if seenPaths[p] {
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

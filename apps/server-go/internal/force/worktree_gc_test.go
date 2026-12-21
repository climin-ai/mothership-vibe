package force

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestReconcileOrphansCleansCleanAndKeepsKnownOrDirty(t *testing.T) {
	ctx := context.Background()
	repo := initWorktreeRepo(t)
	dataDir := filepath.Join(t.TempDir(), "data")
	m := NewWorktreeManager(dataDir)

	if _, err := m.CreateRun(ctx, repo, "fr_keep", []string{"worker-1"}); err != nil {
		t.Fatalf("CreateRun fr_keep: %v", err)
	}
	if _, err := m.CreateRun(ctx, repo, "fr_orphan", []string{"worker-1"}); err != nil {
		t.Fatalf("CreateRun fr_orphan: %v", err)
	}
	dirtyWTs, err := m.CreateRun(ctx, repo, "fr_dirty", []string{"worker-1"})
	if err != nil {
		t.Fatalf("CreateRun fr_dirty: %v", err)
	}
	writeRepoFile(t, dirtyWTs[0].Path, "unsaved.txt", "keep\n")

	// Also plant an untracked directory missing from the manifest.
	untracked := filepath.Join(dataDir, "force", "fr_ghost", "worktrees", "worker-1")
	if err := os.MkdirAll(untracked, 0o700); err != nil {
		t.Fatalf("mkdir untracked: %v", err)
	}

	report, err := m.ReconcileOrphans(ctx, map[string]bool{"fr_keep": true})
	if err != nil {
		t.Fatalf("ReconcileOrphans: %v", err)
	}
	if report.Removed != 2 {
		t.Fatalf("Removed = %d, want 2 (fr_orphan + fr_ghost); report=%+v", report.Removed, report)
	}
	if len(report.Kept) != 1 {
		t.Fatalf("Kept = %v, want 1 (fr_dirty)", report.Kept)
	}
	assertExists(t, m.WorktreePath("fr_keep", "worker-1"), true)
	assertExists(t, m.WorktreePath("fr_orphan", "worker-1"), false)
	assertExists(t, untracked, false)
	assertExists(t, dirtyWTs[0].Path, true)
	assertExists(t, m.ManifestPath(), true)
}

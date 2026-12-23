package force

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	// GC removes worktrees but never app-owned worker branches (committed
	// work stays recoverable).
	if branches := branchNames(t, repo, "vibe/force-fr_orphan/*"); len(branches) != 1 {
		t.Fatalf("orphan worker branches = %v, want 1 kept", branches)
	}
}

func writeManifest(t *testing.T, m *WorktreeManager, entries []WorktreeManifestEntry) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(m.ManifestPath()), 0o700); err != nil {
		t.Fatalf("mkdir manifest dir: %v", err)
	}
	data, err := json.Marshal(worktreeManifest{SchemaVersion: 1, Entries: entries})
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(m.ManifestPath(), data, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}

// HD-9: a tampered manifest cannot direct orphan cleanup outside the
// app-owned worktree layout.
func TestReconcileOrphansRejectsForeignAndInvalidManifestPaths(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	m := NewWorktreeManager(dataDir)
	victim := filepath.Join(base, "victim")
	if err := os.MkdirAll(filepath.Join(victim, "nested"), 0o700); err != nil {
		t.Fatalf("mkdir victim: %v", err)
	}
	writeRepoFile(t, victim, "keep.txt", "precious\n")

	writeManifest(t, m, []WorktreeManifestEntry{
		// Valid run/worker names but a foreign path.
		{RunID: "fr_foreign", WorkerName: "worker-1", Path: victim},
		// Traversal in the run id.
		{RunID: "../../victim", WorkerName: "worker-1", Path: victim},
		// Traversal in the worker name.
		{RunID: "fr_escape", WorkerName: "../victim", Path: victim},
		// Valid shape, but path points at a sibling run's worktree.
		{RunID: "fr_cross", WorkerName: "worker-1", Path: filepath.Join(dataDir, "force", "fr_other", "worktrees", "worker-1")},
	})

	report, err := m.ReconcileOrphans(ctx, map[string]bool{})
	if err != nil {
		t.Fatalf("ReconcileOrphans: %v", err)
	}
	if report.Removed != 0 {
		t.Fatalf("Removed = %d, want 0; report=%+v", report.Removed, report)
	}
	assertExists(t, victim, true)
	assertExists(t, filepath.Join(victim, "nested"), true)
	assertExists(t, filepath.Join(victim, "keep.txt"), true)
	// Invalid entries are dropped from the manifest instead of retained.
	manifestMu.Lock()
	mf := m.loadManifestLocked()
	manifestMu.Unlock()
	if len(mf.Entries) != 0 {
		t.Fatalf("manifest entries after cleanup = %+v, want empty", mf.Entries)
	}
}

// HD-9: symlinked worktree components are never followed or deleted through.
func TestReconcileOrphansRefusesSymlinkedWorktrees(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	m := NewWorktreeManager(dataDir)
	victim := filepath.Join(base, "victim")
	if err := os.MkdirAll(filepath.Join(victim, "worker-1"), 0o700); err != nil {
		t.Fatalf("mkdir victim: %v", err)
	}
	writeRepoFile(t, filepath.Join(victim, "worker-1"), "keep.txt", "precious\n")

	// Manifest entry whose valid-looking app path resolves through a symlinked
	// `worktrees` directory into the victim.
	symRun := filepath.Join(dataDir, "force", "fr_sym")
	if err := os.MkdirAll(symRun, 0o700); err != nil {
		t.Fatalf("mkdir sym run: %v", err)
	}
	if err := os.Symlink(victim, filepath.Join(symRun, "worktrees")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	writeManifest(t, m, []WorktreeManifestEntry{
		{RunID: "fr_sym", WorkerName: "worker-1", Path: m.WorktreePath("fr_sym", "worker-1")},
	})

	// Manifest-less scan with another symlinked worktrees directory.
	scanRun := filepath.Join(dataDir, "force", "fr_scan")
	if err := os.MkdirAll(scanRun, 0o700); err != nil {
		t.Fatalf("mkdir scan run: %v", err)
	}
	if err := os.Symlink(victim, filepath.Join(scanRun, "worktrees")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	report, err := m.ReconcileOrphans(ctx, map[string]bool{})
	if err != nil {
		t.Fatalf("ReconcileOrphans: %v", err)
	}
	if report.Removed != 0 {
		t.Fatalf("Removed = %d, want 0; report=%+v", report.Removed, report)
	}
	assertExists(t, filepath.Join(victim, "worker-1", "keep.txt"), true)
	// The symlinked worktree path itself is kept and reported.
	if len(report.Kept) == 0 {
		t.Fatalf("Kept = %v, want the symlinked manifest entry", report.Kept)
	}
	// The symlink itself is untouched.
	info, err := os.Lstat(filepath.Join(symRun, "worktrees"))
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("worktrees symlink changed: info=%v err=%v", info, err)
	}
}

// HD-9: untracked scan only deletes valid worker directories under an
// app-owned worktrees directory; foreign names, files and symlinks stay.
func TestReconcileOrphansScansOnlyWorkerDirectories(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	m := NewWorktreeManager(dataDir)
	wtDir := filepath.Join(dataDir, "force", "fr_scan", "worktrees")
	if err := os.MkdirAll(wtDir, 0o700); err != nil {
		t.Fatalf("mkdir wt dir: %v", err)
	}
	valid := filepath.Join(wtDir, "worker-1")
	if err := os.MkdirAll(valid, 0o700); err != nil {
		t.Fatalf("mkdir valid worker: %v", err)
	}
	// Invalid worker name (underscore is not allowed by workerPattern).
	invalidName := filepath.Join(wtDir, "bad_name")
	if err := os.MkdirAll(invalidName, 0o700); err != nil {
		t.Fatalf("mkdir invalid worker: %v", err)
	}
	// A regular file is not a worktree directory.
	fileEntry := filepath.Join(wtDir, "worker-2")
	if err := os.WriteFile(fileEntry, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write file entry: %v", err)
	}
	// A symlink named like a worker points outside and must not be followed.
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatalf("mkdir outside: %v", err)
	}
	writeRepoFile(t, outside, "keep.txt", "precious\n")
	if err := os.Symlink(outside, filepath.Join(wtDir, "worker-3")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	report, err := m.ReconcileOrphans(ctx, map[string]bool{})
	if err != nil {
		t.Fatalf("ReconcileOrphans: %v", err)
	}
	if report.Removed != 1 {
		t.Fatalf("Removed = %d, want 1 (valid worker dir); report=%+v", report.Removed, report)
	}
	assertExists(t, valid, false)
	assertExists(t, invalidName, true)
	assertExists(t, fileEntry, true)
	assertExists(t, filepath.Join(outside, "keep.txt"), true)
	info, err := os.Lstat(filepath.Join(wtDir, "worker-3"))
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("worker symlink changed: info=%v err=%v", info, err)
	}
}

// HD-9: a resumed run cannot be pointed at a foreign path or branch through
// persisted worker metadata.
func TestEnsureRunRejectsForeignWorkerPathsAndBranches(t *testing.T) {
	ctx := context.Background()
	repo := initWorktreeRepo(t)
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	m := NewWorktreeManager(dataDir)
	victim := filepath.Join(base, "victim")
	if err := os.MkdirAll(victim, 0o700); err != nil {
		t.Fatalf("mkdir victim: %v", err)
	}
	writeRepoFile(t, victim, "keep.txt", "precious\n")

	cases := []struct {
		name string
		spec WorkerSpec
	}{
		{
			name: "foreign path",
			spec: WorkerSpec{Name: "worker-1", Branch: BranchName("fr_resume", "worker-1"), Path: victim},
		},
		{
			name: "foreign branch",
			spec: WorkerSpec{Name: "worker-1", Branch: "main", Path: m.WorktreePath("fr_resume", "worker-1")},
		},
		{
			name: "missing branch",
			spec: WorkerSpec{Name: "worker-1", Branch: "", Path: m.WorktreePath("fr_resume", "worker-1")},
		},
		{
			name: "traversal worker",
			spec: WorkerSpec{Name: "../victim", Branch: BranchName("fr_resume", "worker-1"), Path: victim},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := m.EnsureRun(ctx, repo, "fr_resume", []WorkerSpec{tc.spec})
			if err == nil {
				t.Fatalf("EnsureRun(%+v) succeeded, want validation error", tc.spec)
			}
			if !strings.Contains(err.Error(), "app-owned") && !strings.Contains(err.Error(), "worker name") {
				t.Fatalf("EnsureRun(%+v) err = %v, want ownership/validation error", tc.spec, err)
			}
			assertExists(t, filepath.Join(victim, "keep.txt"), true)
		})
	}
}

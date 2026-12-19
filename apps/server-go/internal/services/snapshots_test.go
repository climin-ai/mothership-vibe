package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

type snapshotTestEnv struct {
	svc       *SnapshotService
	q         *db.Queries
	wsID      string
	sessionID string
	runID     string
	dir       string
}

// initRepo creates a git repository with committed a.txt, keep.txt and old.txt
// and returns its folder.
func initRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	runGitCmd(t, dir, "init", "-q", "-b", "main")
	writeFile(t, dir, "a.txt", "alpha\n")
	writeFile(t, dir, "keep.txt", "keep\n")
	writeFile(t, dir, "old.txt", "old\n")
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-q", "-m", "initial")
	return dir
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func readFile(t *testing.T, dir, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(raw)
}

func exists(dir, rel string) bool {
	_, err := os.Stat(filepath.Join(dir, rel))
	return err == nil
}

// gitOut runs git in dir and returns trimmed stdout.
func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newSnapshotTestEnv(t *testing.T, dir string) *snapshotTestEnv {
	t.Helper()
	env := newProviderTestEnv(t, nil)
	ctx := context.Background()
	wsSvc := NewWorkspaceService(env.q, env.secrets)
	ws, err := wsSvc.Create(ctx, CreateWorkspaceInput{LocalPath: dir})
	if err != nil {
		t.Fatalf("workspace create: %v", err)
	}
	sessSvc := NewSessionService(env.q)
	prov := "prov_climin"
	sess, err := sessSvc.Create(ctx, CreateSessionInput{WorkspaceID: &ws.ID, Kind: "code", ProviderID: &prov})
	if err != nil {
		t.Fatalf("session create: %v", err)
	}
	runID := "run_test_1"
	if err := env.q.CreateRun(ctx, &db.RunRecord{ID: runID, SessionID: sess.ID, ProviderID: &prov, ModelID: "m", Status: "running"}); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	return &snapshotTestEnv{svc: NewSnapshotService(env.q), q: env.q, wsID: ws.ID, sessionID: sess.ID, runID: runID, dir: dir}
}

func TestSnapshotCaptureAndRevertRestoresTreeAndIndex(t *testing.T) {
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()

	// Pre-turn state: a.txt is staged as "staged-version" and then modified to
	// "working-version" (index and working tree differ); pre.txt is untracked.
	writeFile(t, dir, "a.txt", "staged-version\n")
	runGitCmd(t, dir, "add", "a.txt")
	writeFile(t, dir, "a.txt", "working-version\n")
	writeFile(t, dir, "pre.txt", "pre\n")
	headBefore := gitOut(t, dir, "rev-parse", "HEAD")

	snap, err := te.svc.Capture(ctx, te.wsID, te.sessionID, te.runID)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if !strings.HasPrefix(snap.ID, "ts_") || snap.WorkspaceID != te.wsID || snap.SessionID != te.sessionID ||
		snap.RunID == nil || *snap.RunID != te.runID || snap.BaseHead != headBefore ||
		snap.RevertedAt != nil || len(snap.SnapshotRef) != 40 {
		t.Fatalf("snapshot DTO = %+v", snap)
	}
	row, err := te.q.GetTurnSnapshot(ctx, snap.ID)
	if err != nil {
		t.Fatalf("GetTurnSnapshot: %v", err)
	}
	if row.SnapshotRef != snap.SnapshotRef || row.BaseHead != headBefore || row.RevertedAt != nil {
		t.Fatalf("row = %+v", row)
	}
	// The snapshot commit's tree is the pre-turn working tree; its second
	// parent is the pre-turn index commit.
	if got := gitOut(t, dir, "show", snap.SnapshotRef+":a.txt"); got != "working-version" {
		t.Fatalf("snapshot working tree a.txt = %q", got)
	}
	if got := gitOut(t, dir, "show", snap.SnapshotRef+"^2:a.txt"); got != "staged-version" {
		t.Fatalf("snapshot index a.txt = %q", got)
	}
	if got := gitOut(t, dir, "show", snap.SnapshotRef+":pre.txt"); got != "pre" {
		t.Fatalf("snapshot untracked pre.txt = %q", got)
	}

	// --- Simulate an agent turn: modify, delete, add (untracked + staged) ------
	writeFile(t, dir, "a.txt", "agent\n")
	writeFile(t, dir, "keep.txt", "agent keep\n")
	if err := os.Remove(filepath.Join(dir, "old.txt")); err != nil {
		t.Fatalf("remove old.txt: %v", err)
	}
	writeFile(t, dir, "new.txt", "agent new\n")
	writeFile(t, dir, "newdir/added.txt", "agent added\n")
	runGitCmd(t, dir, "add", "new.txt")

	// Diff since the snapshot shows exactly the turn's changes.
	diff, err := te.svc.Diff(ctx, te.wsID, DiffOptions{TurnSnapshotID: snap.ID})
	if err != nil {
		t.Fatalf("Diff(turn): %v", err)
	}
	if diff.Clean || diff.TurnSnapshotID != snap.ID || !strings.HasPrefix(diff.SnapshotID, "snap_") {
		t.Fatalf("diff meta = %+v", diff)
	}
	gotPaths := sortedPaths(diff.Files)
	wantPaths := []string{"a.txt", "keep.txt", "new.txt", "newdir/added.txt", "old.txt"}
	if strings.Join(gotPaths, ",") != strings.Join(wantPaths, ",") {
		t.Fatalf("diff paths = %v, want %v", gotPaths, wantPaths)
	}
	for _, f := range diff.Files {
		switch f.Path {
		case "a.txt", "keep.txt":
			if f.Status != "modified" || f.Additions == 0 || f.Deletions == 0 {
				t.Fatalf("%s = %+v", f.Path, f)
			}
		case "old.txt":
			if f.Status != "deleted" || f.Deletions != 1 {
				t.Fatalf("old.txt = %+v", f)
			}
		case "new.txt", "newdir/added.txt":
			if f.Status != "added" || f.Additions != 1 {
				t.Fatalf("%s = %+v", f.Path, f)
			}
		}
	}

	// --- Revert ---------------------------------------------------------------
	res, err := te.svc.Revert(ctx, te.wsID, RevertInput{TurnSnapshotID: snap.ID, Confirm: true})
	if err != nil {
		t.Fatalf("Revert: %v", err)
	}
	if res.TurnSnapshotID != snap.ID || res.RevertedAt == "" || res.Head != headBefore || res.Clean {
		t.Fatalf("revert result = %+v", res)
	}
	// Working tree restored exactly, including the pre-turn staged/unstaged
	// split and untracked file.
	if got := readFile(t, dir, "a.txt"); got != "working-version\n" {
		t.Fatalf("a.txt = %q, want working-version", got)
	}
	if got := gitOut(t, dir, "show", ":a.txt"); got != "staged-version" {
		t.Fatalf("index a.txt = %q, want staged-version", got)
	}
	if got := readFile(t, dir, "keep.txt"); got != "keep\n" {
		t.Fatalf("keep.txt = %q", got)
	}
	if got := readFile(t, dir, "old.txt"); got != "old\n" {
		t.Fatalf("old.txt = %q", got)
	}
	if got := readFile(t, dir, "pre.txt"); got != "pre\n" {
		t.Fatalf("pre.txt = %q", got)
	}
	for _, gone := range []string{"new.txt", "newdir/added.txt", "newdir"} {
		if exists(dir, gone) {
			t.Fatalf("%s should have been removed by revert", gone)
		}
	}
	// HEAD untouched.
	if got := gitOut(t, dir, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("HEAD = %q, want %q", got, headBefore)
	}

	// Row marked reverted_at.
	row, err = te.q.GetTurnSnapshot(ctx, snap.ID)
	if err != nil {
		t.Fatalf("GetTurnSnapshot after revert: %v", err)
	}
	if row.RevertedAt == nil || *row.RevertedAt != res.RevertedAt {
		t.Fatalf("reverted_at = %v, want %q", row.RevertedAt, res.RevertedAt)
	}

	// Diff since snapshot is clean again.
	diff, err = te.svc.Diff(ctx, te.wsID, DiffOptions{TurnSnapshotID: snap.ID})
	if err != nil {
		t.Fatalf("Diff(turn) after revert: %v", err)
	}
	if !diff.Clean || len(diff.Files) != 0 || len(diff.CollapsedFiles) != 0 {
		t.Fatalf("diff after revert = %+v", diff)
	}

	// A second revert is a conflict.
	if _, err := te.svc.Revert(ctx, te.wsID, RevertInput{TurnSnapshotID: snap.ID, Confirm: true}); !errors.Is(err, ErrConflict) {
		t.Fatalf("second revert err = %v, want conflict", err)
	}
}

func TestSnapshotRevertCleanTurn(t *testing.T) {
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()
	snap, err := te.svc.Capture(ctx, te.wsID, te.sessionID, te.runID)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	writeFile(t, dir, "a.txt", "agent\n")
	writeFile(t, dir, "added.txt", "new\n")
	res, err := te.svc.Revert(ctx, te.wsID, RevertInput{TurnSnapshotID: snap.ID, Confirm: true})
	if err != nil {
		t.Fatalf("Revert: %v", err)
	}
	if !res.Clean {
		t.Fatalf("clean = false after reverting to a clean tree: %+v", res)
	}
	if got := readFile(t, dir, "a.txt"); got != "alpha\n" {
		t.Fatalf("a.txt = %q", got)
	}
	if exists(dir, "added.txt") {
		t.Fatal("added.txt should be gone")
	}
	if status := gitOut(t, dir, "status", "--porcelain"); status != "" {
		t.Fatalf("git status = %q, want clean", status)
	}
}

func TestSnapshotUnbornHead(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := filepath.Join(t.TempDir(), "fresh")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	runGitCmd(t, dir, "init", "-q", "-b", "main")
	writeFile(t, dir, "draft.txt", "v1\n")
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()

	snap, err := te.svc.Capture(ctx, te.wsID, te.sessionID, te.runID)
	if err != nil {
		t.Fatalf("Capture (unborn HEAD): %v", err)
	}
	if snap.BaseHead != "" {
		t.Fatalf("base_head = %q, want empty for unborn HEAD", snap.BaseHead)
	}
	writeFile(t, dir, "draft.txt", "v2\n")
	writeFile(t, dir, "extra.txt", "x\n")
	if _, err := te.svc.Revert(ctx, te.wsID, RevertInput{TurnSnapshotID: snap.ID, Confirm: true}); err != nil {
		t.Fatalf("Revert: %v", err)
	}
	if got := readFile(t, dir, "draft.txt"); got != "v1\n" {
		t.Fatalf("draft.txt = %q", got)
	}
	if exists(dir, "extra.txt") {
		t.Fatal("extra.txt should be gone")
	}
	// Diff (no HEAD yet) compares the working tree against the empty tree, so
	// every file is reported as added.
	writeFile(t, dir, "extra.txt", "x\n")
	diff, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if diff.Clean || len(diff.Files) != 2 {
		t.Fatalf("diff = %+v", diff)
	}
	if got := strings.Join(sortedPaths(diff.Files), ","); got != "draft.txt,extra.txt" {
		t.Fatalf("diff paths = %q", got)
	}
	for _, f := range diff.Files {
		if f.Status != "added" {
			t.Fatalf("%s status = %q, want added", f.Path, f.Status)
		}
	}
}

func TestSnapshotRevertGuards(t *testing.T) {
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()

	snap, err := te.svc.Capture(ctx, te.wsID, te.sessionID, te.runID)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}

	// confirm false → validation error.
	if _, err := te.svc.Revert(ctx, te.wsID, RevertInput{TurnSnapshotID: snap.ID, Confirm: false}); !errors.Is(err, ErrValidation) {
		t.Fatalf("confirm false err = %v, want validation", err)
	}
	// missing id → validation error.
	if _, err := te.svc.Revert(ctx, te.wsID, RevertInput{Confirm: true}); !errors.Is(err, ErrValidation) {
		t.Fatalf("missing id err = %v, want validation", err)
	}
	// unknown snapshot → not found.
	if _, err := te.svc.Revert(ctx, te.wsID, RevertInput{TurnSnapshotID: "ts_nope", Confirm: true}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown snapshot err = %v, want not found", err)
	}
	// unknown workspace → not found.
	if _, err := te.svc.Revert(ctx, "ws_nope", RevertInput{TurnSnapshotID: snap.ID, Confirm: true}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown workspace err = %v, want not found", err)
	}

	// Snapshot from another workspace (same DB) → conflict.
	otherDir := initRepo(t)
	otherWS, err := NewWorkspaceService(te.q, nil).Create(ctx, CreateWorkspaceInput{LocalPath: otherDir})
	if err != nil {
		t.Fatalf("other workspace: %v", err)
	}
	otherProv := "prov_climin"
	otherSess, err := NewSessionService(te.q).Create(ctx, CreateSessionInput{WorkspaceID: &otherWS.ID, Kind: "code", ProviderID: &otherProv})
	if err != nil {
		t.Fatalf("other session: %v", err)
	}
	otherSnap, err := te.svc.Capture(ctx, otherWS.ID, otherSess.ID, "")
	if err != nil {
		t.Fatalf("other Capture: %v", err)
	}
	if _, err := te.svc.Revert(ctx, te.wsID, RevertInput{TurnSnapshotID: otherSnap.ID, Confirm: true}); !errors.Is(err, ErrConflict) {
		t.Fatalf("foreign snapshot err = %v, want conflict", err)
	}
	if _, err := te.svc.Diff(ctx, te.wsID, DiffOptions{TurnSnapshotID: otherSnap.ID}); !errors.Is(err, ErrConflict) {
		t.Fatalf("foreign snapshot diff err = %v, want conflict", err)
	}

	// HEAD moved since the snapshot → conflict, tree untouched.
	writeFile(t, dir, "a.txt", "turn edit\n")
	runGitCmd(t, dir, "commit", "-q", "-am", "moved")
	if _, err := te.svc.Revert(ctx, te.wsID, RevertInput{TurnSnapshotID: snap.ID, Confirm: true}); !errors.Is(err, ErrConflict) {
		t.Fatalf("moved HEAD err = %v, want conflict", err)
	}
	if got := readFile(t, dir, "a.txt"); got != "turn edit\n" {
		t.Fatalf("a.txt changed by a rejected revert: %q", got)
	}
	// Reset the branch back so the next guard can be exercised.
	runGitCmd(t, dir, "reset", "-q", "--hard", snap.BaseHead)

	// A newer un-reverted snapshot blocks reverting an older one.
	writeFile(t, dir, "a.txt", "turn 1\n")
	snap2, err := te.svc.Capture(ctx, te.wsID, te.sessionID, te.runID)
	if err != nil {
		t.Fatalf("Capture 2: %v", err)
	}
	if _, err := te.svc.Revert(ctx, te.wsID, RevertInput{TurnSnapshotID: snap.ID, Confirm: true}); !errors.Is(err, ErrConflict) {
		t.Fatalf("older snapshot err = %v, want conflict", err)
	}
	// The latest snapshot reverts fine.
	if _, err := te.svc.Revert(ctx, te.wsID, RevertInput{TurnSnapshotID: snap2.ID, Confirm: true}); err != nil {
		t.Fatalf("latest Revert: %v", err)
	}
	// Now the older one can be reverted too.
	if _, err := te.svc.Revert(ctx, te.wsID, RevertInput{TurnSnapshotID: snap.ID, Confirm: true}); err != nil {
		t.Fatalf("older Revert after latest: %v", err)
	}
}

func TestSnapshotObjectsMissingConflict(t *testing.T) {
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()
	snap, err := te.svc.Capture(ctx, te.wsID, te.sessionID, te.runID)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	// Snapshot commits are unreferenced; aggressive GC prunes them.
	gitOut(t, dir, "reflog", "expire", "--expire=now", "--all")
	gitOut(t, dir, "gc", "--prune=now", "--quiet")
	if _, err := te.svc.Revert(ctx, te.wsID, RevertInput{TurnSnapshotID: snap.ID, Confirm: true}); !errors.Is(err, ErrConflict) {
		t.Fatalf("missing objects err = %v, want conflict", err)
	}
	if _, err := te.svc.Diff(ctx, te.wsID, DiffOptions{TurnSnapshotID: snap.ID}); !errors.Is(err, ErrConflict) {
		t.Fatalf("missing objects diff err = %v, want conflict", err)
	}
}

func TestSnapshotNonGitWorkspace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()
	if _, err := te.svc.Capture(ctx, te.wsID, te.sessionID, te.runID); !errors.Is(err, ErrUnprocessable) {
		t.Fatalf("Capture non-git err = %v, want unprocessable", err)
	}
	if _, err := te.svc.Diff(ctx, te.wsID, DiffOptions{}); !errors.Is(err, ErrUnprocessable) {
		t.Fatalf("Diff non-git err = %v, want unprocessable", err)
	}
}

func TestSnapshotDiff(t *testing.T) {
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()

	// Clean tree.
	clean, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff clean: %v", err)
	}
	if !clean.Clean || len(clean.Files) != 0 || len(clean.CollapsedFiles) != 0 || clean.Truncated ||
		!strings.HasPrefix(clean.SnapshotID, "snap_") || clean.Branch != "main" || clean.Head == "" {
		t.Fatalf("clean diff = %+v", clean)
	}

	// Modify a file and add an untracked one: default = working tree vs HEAD.
	writeFile(t, dir, "a.txt", "alpha\nbeta\n")
	writeFile(t, dir, "new.txt", "new\n")
	diff, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if diff.Clean || len(diff.Files) != 2 {
		t.Fatalf("diff = %+v", diff)
	}
	byPath := map[string]DiffFile{}
	for _, f := range diff.Files {
		byPath[f.Path] = f
	}
	a := byPath["a.txt"]
	if a.Status != "modified" || a.Additions != 1 || a.Deletions != 0 || len(a.Hunks) != 1 {
		t.Fatalf("a.txt = %+v", a)
	}
	if !strings.HasPrefix(a.Hunks[0].Header, "@@ ") {
		t.Fatalf("hunk header = %q", a.Hunks[0].Header)
	}
	sawAdd := false
	for _, l := range a.Hunks[0].Lines {
		if l.Kind == "add" && l.Text == "beta" {
			sawAdd = true
		}
	}
	if !sawAdd {
		t.Fatalf("hunk lines = %+v", a.Hunks[0].Lines)
	}
	if n := byPath["new.txt"]; n.Status != "added" || n.Additions != 1 {
		t.Fatalf("new.txt = %+v", n)
	}
	// Snapshot id is stable for the same tree and changes when a file changes.
	diff2, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff again: %v", err)
	}
	if diff2.SnapshotID != diff.SnapshotID {
		t.Fatalf("snapshot_id changed for the same tree: %q vs %q", diff.SnapshotID, diff2.SnapshotID)
	}
	writeFile(t, dir, "new.txt", "changed\n")
	diff3, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff after change: %v", err)
	}
	if diff3.SnapshotID == diff.SnapshotID {
		t.Fatalf("snapshot_id did not change after a file change: %q", diff3.SnapshotID)
	}

	// Staged diff: only a.txt is in the index; new.txt is untracked.
	runGitCmd(t, dir, "add", "a.txt")
	staged, err := te.svc.Diff(ctx, te.wsID, DiffOptions{Staged: true})
	if err != nil {
		t.Fatalf("Diff staged: %v", err)
	}
	if len(staged.Files) != 1 || staged.Files[0].Path != "a.txt" {
		t.Fatalf("staged diff files = %+v", staged.Files)
	}

	// Lockfile collapse: counted, hunks omitted.
	writeFile(t, dir, "pnpm-lock.yaml", "lockfileVersion: 9\npackages:\n  a: 1\n")
	writeFile(t, dir, "package-lock.json", "{\n  \"lockfileVersion\": 3\n}\n")
	lockDiff, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff lockfiles: %v", err)
	}
	if len(lockDiff.CollapsedFiles) != 2 {
		t.Fatalf("collapsed = %+v", lockDiff.CollapsedFiles)
	}
	for _, f := range lockDiff.CollapsedFiles {
		if !f.Collapsed || len(f.Hunks) != 0 || f.Additions == 0 {
			t.Fatalf("collapsed entry = %+v", f)
		}
		if f.Path == "pnpm-lock.yaml" || f.Path == "package-lock.json" {
			continue
		}
		t.Fatalf("unexpected collapsed file %q", f.Path)
	}
	for _, f := range lockDiff.Files {
		if f.Path == "pnpm-lock.yaml" || f.Path == "package-lock.json" {
			t.Fatalf("lockfile %s should not be in files", f.Path)
		}
	}

	// Protected paths: .env is filtered, .env.example stays visible.
	writeFile(t, dir, ".env", "SECRET=1\n")
	writeFile(t, dir, ".env.example", "SECRET=\n")
	protDiff, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff protected: %v", err)
	}
	sawEnvExample := false
	for _, f := range protDiff.Files {
		if f.Path == ".env" {
			t.Fatalf(".env must be filtered from the diff: %+v", f)
		}
		if f.Path == ".env.example" {
			sawEnvExample = true
		}
	}
	if !sawEnvExample {
		t.Fatal(".env.example should stay visible")
	}

	// Deleted file status.
	if err := os.Remove(filepath.Join(dir, "keep.txt")); err != nil {
		t.Fatalf("remove keep.txt: %v", err)
	}
	delDiff, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff deleted: %v", err)
	}
	foundDel := false
	for _, f := range delDiff.Files {
		if f.Path == "keep.txt" && f.Status == "deleted" && f.Deletions == 1 {
			foundDel = true
		}
	}
	if !foundDel {
		t.Fatalf("keep.txt deletion missing: %+v", delDiff.Files)
	}
}

func TestSnapshotDiffPreviewCap(t *testing.T) {
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()
	var big strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&big, "line %05d with some padding to exceed the preview cap\n", i)
	}
	writeFile(t, dir, "big.txt", big.String())
	diff, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff big: %v", err)
	}
	if !diff.Truncated {
		t.Fatalf("truncated = false, bytes = %d", diff.Bytes)
	}
	if diff.Bytes <= DiffPreviewCapBytes {
		t.Fatalf("bytes = %d, want > %d", diff.Bytes, DiffPreviewCapBytes)
	}
	if len(diff.Files) != 1 || diff.Files[0].Path != "big.txt" {
		t.Fatalf("files = %d", len(diff.Files))
	}
	if diff.Clean {
		t.Fatal("clean should be false")
	}
}

func TestParseUnifiedDiff(t *testing.T) {
	diff := strings.Join([]string{
		"diff --git a/src/app.ts b/src/app.ts",
		"index 1111111..2222222 100644",
		"--- a/src/app.ts",
		"+++ b/src/app.ts",
		"@@ -1,2 +1,3 @@",
		" const a = 1;",
		"-const b = 2;",
		"+const b = 3;",
		"+const c = 4;",
		"\\ No newline at end of file",
		"diff --git a/gone.txt b/gone.txt",
		"deleted file mode 100644",
		"index e69de29..0000000",
		"--- a/gone.txt",
		"+++ /dev/null",
		"@@ -1 +0,0 @@",
		"-bye",
		"diff --git a/pnpm-lock.yaml b/pnpm-lock.yaml",
		"new file mode 100644",
		"--- /dev/null",
		"+++ b/pnpm-lock.yaml",
		"@@ -0,0 +1,2 @@",
		"+lockfileVersion: 9",
		"+x: 1",
		"diff --git a/.env b/.env",
		"new file mode 100644",
		"--- /dev/null",
		"+++ b/.env",
		"@@ -0,0 +1 @@",
		"+SECRET=1",
		"diff --git a/image.png b/image.png",
		"new file mode 100644",
		"Binary files /dev/null and b/image.png differ",
		"",
	}, "\n")
	files, collapsed := parseUnifiedDiff(diff)
	if len(files) != 3 {
		t.Fatalf("files = %+v", files)
	}
	app := files[0]
	if app.Path != "src/app.ts" || app.Status != "modified" || app.Additions != 2 || app.Deletions != 1 ||
		len(app.Hunks) != 1 || len(app.Hunks[0].Lines) != 4 {
		t.Fatalf("app = %+v", app)
	}
	if app.Hunks[0].Lines[0].Kind != "context" || app.Hunks[0].Lines[1].Kind != "del" || app.Hunks[0].Lines[2].Kind != "add" {
		t.Fatalf("lines = %+v", app.Hunks[0].Lines)
	}
	gone := files[1]
	if gone.Path != "gone.txt" || gone.Status != "deleted" || gone.Deletions != 1 || gone.Additions != 0 {
		t.Fatalf("gone = %+v", gone)
	}
	if bin := files[2]; bin.Path != "image.png" || bin.Status != "added" || len(bin.Hunks) != 0 {
		t.Fatalf("binary file = %+v", bin)
	}
	if len(collapsed) != 1 || collapsed[0].Path != "pnpm-lock.yaml" || collapsed[0].Status != "added" ||
		!collapsed[0].Collapsed || collapsed[0].Additions != 2 || len(collapsed[0].Hunks) != 0 {
		t.Fatalf("collapsed = %+v", collapsed)
	}
}

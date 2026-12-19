package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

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

func TestDiffStagedUnstagedAndNew(t *testing.T) {
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()

	// Unstaged modification: visible in the working-tree diff, not in staged.
	writeFile(t, dir, "a.txt", "alpha unstaged\n")
	working, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff working: %v", err)
	}
	if got := sortedPaths(working.Files); strings.Join(got, ",") != "a.txt" {
		t.Fatalf("working files = %v", got)
	}
	staged, err := te.svc.Diff(ctx, te.wsID, DiffOptions{Staged: true})
	if err != nil {
		t.Fatalf("Diff staged: %v", err)
	}
	if !staged.Clean || len(staged.Files) != 0 {
		t.Fatalf("staged diff should be clean before anything is staged: %+v", staged)
	}

	// Stage a.txt and add an untracked file + an unstaged edit elsewhere.
	runGitCmd(t, dir, "add", "a.txt")
	writeFile(t, dir, "new.txt", "brand new\n")
	writeFile(t, dir, "keep.txt", "keep unstaged\n")

	staged, err = te.svc.Diff(ctx, te.wsID, DiffOptions{Staged: true})
	if err != nil {
		t.Fatalf("Diff staged: %v", err)
	}
	if got := sortedPaths(staged.Files); strings.Join(got, ",") != "a.txt" {
		t.Fatalf("staged files = %v, want only the staged a.txt", got)
	}
	if staged.Files[0].Status != "modified" || staged.Files[0].Additions != 1 || staged.Files[0].Deletions != 1 {
		t.Fatalf("staged a.txt = %+v", staged.Files[0])
	}

	working, err = te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff working: %v", err)
	}
	got := sortedPaths(working.Files)
	if strings.Join(got, ",") != "a.txt,keep.txt,new.txt" {
		t.Fatalf("working files = %v, want staged + unstaged + new", got)
	}
	byPath := map[string]DiffFile{}
	for _, f := range working.Files {
		byPath[f.Path] = f
	}
	if byPath["new.txt"].Status != "added" || byPath["new.txt"].Additions != 1 {
		t.Fatalf("new.txt = %+v", byPath["new.txt"])
	}
	if byPath["keep.txt"].Status != "modified" || byPath["keep.txt"].Additions != 1 {
		t.Fatalf("keep.txt = %+v", byPath["keep.txt"])
	}
	if working.Head != gitOut(t, dir, "rev-parse", "HEAD") || working.Branch != "main" {
		t.Fatalf("head/branch = %q/%q", working.Head, working.Branch)
	}
}

func TestDiffSnapshotIDBinding(t *testing.T) {
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()

	first, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !first.Clean || !strings.HasPrefix(first.SnapshotID, "snap_") || len(first.SnapshotID) != len("snap_")+16 {
		t.Fatalf("first diff = %+v", first)
	}
	// Same tree twice → identical snapshot_id.
	again, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff again: %v", err)
	}
	if again.SnapshotID != first.SnapshotID {
		t.Fatalf("snapshot_id not stable for the same tree: %q vs %q", first.SnapshotID, again.SnapshotID)
	}

	// A file change → new snapshot_id; restoring the exact content → the original id.
	writeFile(t, dir, "a.txt", "changed\n")
	changed, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff changed: %v", err)
	}
	if changed.SnapshotID == first.SnapshotID {
		t.Fatalf("snapshot_id did not change after a file edit: %q", changed.SnapshotID)
	}
	writeFile(t, dir, "a.txt", "alpha\n")
	restored, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff restored: %v", err)
	}
	if restored.SnapshotID != first.SnapshotID {
		t.Fatalf("snapshot_id should be content-addressed: %q vs %q", restored.SnapshotID, first.SnapshotID)
	}

	// HEAD is part of the binding: an empty commit changes the id even though
	// every file is identical.
	runGitCmd(t, dir, "commit", "-q", "--allow-empty", "-m", "head moves")
	movedHead, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff after empty commit: %v", err)
	}
	if movedHead.SnapshotID == first.SnapshotID {
		t.Fatalf("snapshot_id ignored HEAD: %q", movedHead.SnapshotID)
	}

	// The workspace is part of the binding: every input contributes to the hash.
	if computeSnapshotID("ws_a", "h", "b", "t", "ls") == computeSnapshotID("ws_b", "h", "b", "t", "ls") {
		t.Fatal("snapshot_id ignores the workspace id")
	}
	for _, pair := range [][2]string{
		{computeSnapshotID("ws", "h1", "b", "t", "ls"), computeSnapshotID("ws", "h2", "b", "t", "ls")},
		{computeSnapshotID("ws", "h", "b1", "t", "ls"), computeSnapshotID("ws", "h", "b2", "t", "ls")},
		{computeSnapshotID("ws", "h", "b", "t1", "ls"), computeSnapshotID("ws", "h", "b", "t2", "ls")},
		{computeSnapshotID("ws", "h", "b", "t", "ls1"), computeSnapshotID("ws", "h", "b", "t", "ls2")},
	} {
		if pair[0] == pair[1] {
			t.Fatalf("snapshot_id ignores an input: %q", pair[0])
		}
	}
	// A second workspace with its own repo gets its own stable id.
	otherDir := initRepo(t)
	otherWS, err := NewWorkspaceService(te.q, nil).Create(ctx, CreateWorkspaceInput{LocalPath: otherDir})
	if err != nil {
		t.Fatalf("other workspace: %v", err)
	}
	otherDiff, err := te.svc.Diff(ctx, otherWS.ID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff other workspace: %v", err)
	}
	otherAgain, err := te.svc.Diff(ctx, otherWS.ID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff other again: %v", err)
	}
	if otherDiff.SnapshotID == "" || otherDiff.SnapshotID != otherAgain.SnapshotID {
		t.Fatalf("other workspace snapshot_id unstable: %q vs %q", otherDiff.SnapshotID, otherAgain.SnapshotID)
	}
}

func TestSnapshotDiscardRestoresHead(t *testing.T) {
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()

	// Reviewable changes: modify a.txt, delete keep.txt, add an untracked file
	// and a new directory.
	writeFile(t, dir, "a.txt", "agent change\n")
	if err := os.Remove(filepath.Join(dir, "keep.txt")); err != nil {
		t.Fatalf("remove keep.txt: %v", err)
	}
	writeFile(t, dir, "new.txt", "new\n")
	writeFile(t, dir, "newdir/added.txt", "added\n")
	review, err := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}

	res, err := te.svc.Discard(ctx, te.wsID, review.SnapshotID)
	if err != nil {
		t.Fatalf("Discard: %v", err)
	}
	if !res.Reverted || res.WorkspaceID != te.wsID || res.SnapshotID != review.SnapshotID {
		t.Fatalf("discard result = %+v", res)
	}
	if got := strings.Join(sortedStrings(res.RevertedPaths), ","); got != "a.txt,keep.txt,new.txt,newdir/added.txt" {
		t.Fatalf("reverted_paths = %v", res.RevertedPaths)
	}
	if got := readFile(t, dir, "a.txt"); got != "alpha\n" {
		t.Fatalf("a.txt = %q, want HEAD content", got)
	}
	if got := readFile(t, dir, "keep.txt"); got != "keep\n" {
		t.Fatalf("keep.txt = %q, want restored", got)
	}
	for _, gone := range []string{"new.txt", "newdir/added.txt", "newdir"} {
		if exists(dir, gone) {
			t.Fatalf("%s should have been removed by discard", gone)
		}
	}
	if status := gitOut(t, dir, "status", "--porcelain"); status != "" {
		t.Fatalf("git status after discard = %q, want clean", status)
	}

	// Stale snapshot: files changed after the review → 409, tree untouched.
	writeFile(t, dir, "a.txt", "first edit\n")
	staleDiff, derr := te.svc.Diff(ctx, te.wsID, DiffOptions{})
	if derr != nil {
		t.Fatalf("Diff: %v", derr)
	}
	stale := staleDiff.SnapshotID
	writeFile(t, dir, "a.txt", "second edit\n")
	if _, err := te.svc.Discard(ctx, te.wsID, stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale discard err = %v, want conflict", err)
	}
	if got := readFile(t, dir, "a.txt"); got != "second edit\n" {
		t.Fatalf("stale discard touched the tree: %q", got)
	}

	// Validation / not found.
	if _, err := te.svc.Discard(ctx, te.wsID, "  "); !errors.Is(err, ErrValidation) {
		t.Fatalf("empty snapshot err = %v, want validation", err)
	}
	if _, err := te.svc.Discard(ctx, "ws_nope", "snap_x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown workspace err = %v, want not found", err)
	}
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

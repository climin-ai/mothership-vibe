package force

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func readRepoFile(t *testing.T, dir, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(raw)
}

func finishedRun(t *testing.T, env *runtimeTestEnv, llm *forceFakeLLM, workers int) *RunDTO {
	t.Helper()
	dto, err := env.rt.Start(context.Background(), LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: workers})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitRun(t, env, dto.ID)
	final, err := env.rt.Get(context.Background(), dto.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if final.Status != "completed" {
		t.Fatalf("run status = %q, want completed", final.Status)
	}
	return final
}

func TestWorkerWorkIsCommittedToBranch(t *testing.T) {
	llm := newForceFakeLLM(t)
	env := newRuntimeTestEnv(t, llm.baseURL())
	run := finishedRun(t, env, llm, 2)
	w1 := memberByName(t, run, "private-1")
	w2 := memberByName(t, run, "private-2")

	for _, tc := range []struct {
		branch string
		file   string
		want   string
	}{
		{*w1.BranchName, "private-1.txt", "work by private-1"},
		{*w2.BranchName, "private-2.txt", "work by private-2"},
	} {
		content := runGit(t, env.repo, "show", tc.branch+":"+tc.file)
		if content != tc.want {
			t.Fatalf("%s:%s = %q, want %q", tc.branch, tc.file, content, tc.want)
		}
	}
	// The commit message names the run and the worker.
	msg := runGit(t, env.repo, "log", "-1", "--format=%s", *w1.BranchName)
	if msg != "force("+run.ID+"): private-1 work" {
		t.Fatalf("commit subject = %q", msg)
	}
	// The worker worktree is clean after the commit and the main tree is untouched.
	if out := runGit(t, *w1.WorktreePath, "status", "--porcelain"); out != "" {
		t.Fatalf("private-1 worktree dirty: %q", out)
	}
	if out := runGit(t, env.repo, "status", "--porcelain"); out != "" {
		t.Fatalf("main tree dirty: %q", out)
	}
}

func TestCommitWorkerWorkSkipsProtectedPaths(t *testing.T) {
	llm := newForceFakeLLM(t)
	env := newRuntimeTestEnv(t, llm.baseURL())
	run := finishedRun(t, env, llm, 1)
	w1 := memberByName(t, run, "private-1")
	// Simulate a worker that also left a protected file in its worktree.
	writeRepoFile(t, *w1.WorktreePath, ".env", "SECRET=1\n")
	writeRepoFile(t, *w1.WorktreePath, "extra.txt", "more work\n")

	row, err := env.q.GetForceMember(context.Background(), w1.ID)
	if err != nil {
		t.Fatalf("GetForceMember: %v", err)
	}
	rr := &runtimeRun{r: env.rt, plan: &runPlan{runID: run.ID}}
	m := &memberCtx{root: *w1.WorktreePath, row: *row}
	rr.commitWorkerWork(m)

	if content := runGit(t, env.repo, "show", *w1.BranchName+":extra.txt"); content != "more work" {
		t.Fatalf("extra.txt on branch = %q", content)
	}
	if _, err := runGitErr(env.repo, "cat-file", "-e", *w1.BranchName+":.env"); err == nil {
		t.Fatal(".env must never be committed to a worker branch")
	}
	// The protected file is still uncommitted in the worktree.
	status := runGit(t, *w1.WorktreePath, "status", "--porcelain")
	if !strings.Contains(status, "?? .env") {
		t.Fatalf("worktree status = %q, want untracked .env", status)
	}
}

func TestDiffsPerWorkerAndMerged(t *testing.T) {
	llm := newForceFakeLLM(t)
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()
	run := finishedRun(t, env, llm, 2)

	diffs, err := env.rt.Diffs(ctx, run.ID)
	if err != nil {
		t.Fatalf("Diffs: %v", err)
	}
	if len(diffs.Workers) != 2 || diffs.Workers[0].Name != "private-1" || diffs.Workers[1].Name != "private-2" {
		t.Fatalf("workers = %+v", diffs.Workers)
	}
	for i, w := range diffs.Workers {
		want := run.Members[2+i] // [major, captain, private-1, private-2]
		if w.MemberID != want.ID || w.BranchName != *want.BranchName {
			t.Fatalf("worker[%d] identity = %+v", i, w)
		}
		if w.FilesChanged != 1 || w.Additions != 1 || w.Deletions != 0 {
			t.Fatalf("worker[%d] stats = %d files, +%d -%d", i, w.FilesChanged, w.Additions, w.Deletions)
		}
		if !strings.HasPrefix(w.Diff.SnapshotID, "snap_") || len(w.Diff.Files) != 1 {
			t.Fatalf("worker[%d] diff = %+v", i, w.Diff)
		}
		file := w.Diff.Files[0]
		if file.Path != w.Name+".txt" || file.Status != "added" || file.Additions != 1 || file.Deletions != 0 {
			t.Fatalf("worker[%d] file = %+v", i, file)
		}
		if len(file.Hunks) != 1 || len(file.Hunks[0].Lines) != 1 || file.Hunks[0].Lines[0].Text != "work by "+w.Name {
			t.Fatalf("worker[%d] hunks = %+v", i, file.Hunks)
		}
	}
	if diffs.Workers[0].Diff.SnapshotID == diffs.Workers[1].Diff.SnapshotID {
		t.Fatal("different worker diffs must have different snapshot ids")
	}
	merged := diffs.Merged
	if merged == nil || merged.FilesChanged != 2 || merged.Additions != 2 || merged.Deletions != 0 || len(merged.Conflicts) != 0 {
		t.Fatalf("merged = %+v", merged)
	}

	// A run that is still active → 409; a missing run → 404.
	llm.setBlockAfter(0)
	active, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "active", WorkerCount: 1})
	if err != nil {
		t.Fatalf("Start active: %v", err)
	}
	defer func() {
		env.rt.Stop(active.ID)
		waitRun(t, env, active.ID)
	}()
	if _, err := env.rt.Diffs(ctx, active.ID); serviceKind(t, err) != services.ErrConflict {
		t.Fatalf("Diffs active = %v, want ErrConflict", err)
	}
	if _, err := env.rt.Diffs(ctx, "fr_missing"); serviceKind(t, err) != services.ErrNotFound {
		t.Fatalf("Diffs missing = %v, want ErrNotFound", err)
	}
}

func TestApplyTwoCleanWorkers(t *testing.T) {
	llm := newForceFakeLLM(t)
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()
	run := finishedRun(t, env, llm, 2)
	w1 := memberByName(t, run, "private-1")
	w2 := memberByName(t, run, "private-2")
	baseHead := runGit(t, env.repo, "rev-parse", "HEAD")

	// Duplicate ids are deduplicated.
	res, err := env.rt.Apply(ctx, run.ID, []string{w1.ID, w2.ID, w1.ID})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if res.ForceRunID != run.ID || len(res.AppliedMembers) != 2 || res.AppliedMembers[0] != w1.ID || res.AppliedMembers[1] != w2.ID {
		t.Fatalf("apply result = %+v", res)
	}
	if res.FilesChanged != 2 || len(res.Conflicts) != 0 || !strings.HasPrefix(res.SnapshotID, "snap_") || !strings.HasPrefix(res.TurnSnapshotID, "ts_") {
		t.Fatalf("apply result = %+v", res)
	}
	// The main tree now has both workers' files (uncommitted changes).
	if got := readRepoFile(t, env.repo, "private-1.txt"); got != "work by private-1" {
		t.Fatalf("private-1.txt = %q", got)
	}
	if got := readRepoFile(t, env.repo, "private-2.txt"); got != "work by private-2" {
		t.Fatalf("private-2.txt = %q", got)
	}
	if status := runGit(t, env.repo, "status", "--porcelain"); status != "?? private-1.txt\n?? private-2.txt" {
		t.Fatalf("main status = %q", status)
	}
	// The returned snapshot id is the review snapshot of the applied tree.
	diff, err := env.rt.deps.Snapshots.Diff(ctx, "ws_1", services.DiffOptions{})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if diff.SnapshotID != res.SnapshotID || len(diff.Files) != 2 {
		t.Fatalf("diff snapshot = %q (want %q), files = %d", diff.SnapshotID, res.SnapshotID, len(diff.Files))
	}
	// A turn_snapshots row recorded the pre-apply state so the whole apply can
	// be reverted as one turn.
	snap, err := env.q.GetTurnSnapshot(ctx, res.TurnSnapshotID)
	if err != nil {
		t.Fatalf("GetTurnSnapshot: %v", err)
	}
	if snap.Label != "Before Force apply" || snap.Kind != "auto" || snap.WorkspaceID != "ws_1" || snap.SessionID != *run.CoordinatorSessionID || snap.BaseHead != baseHead || snap.RevertedAt != nil || snap.RunID != nil {
		t.Fatalf("turn snapshot = %+v", snap)
	}
	// The worker branches are untouched by apply.
	if tip := runGit(t, env.repo, "rev-parse", *w1.BranchName); tip == baseHead {
		t.Fatal("private-1 branch moved")
	}
	reverted, err := env.rt.deps.Snapshots.Revert(ctx, "ws_1", services.RevertInput{TurnSnapshotID: res.TurnSnapshotID, Confirm: true})
	if err != nil {
		t.Fatalf("Revert apply snapshot: %v", err)
	}
	if !reverted.Clean {
		t.Fatalf("tree not clean after reverting the apply: %+v", reverted)
	}
	if _, err := os.Stat(filepath.Join(env.repo, "private-1.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("private-1.txt still present after revert: %v", err)
	}
	if head := runGit(t, env.repo, "rev-parse", "HEAD"); head != baseHead {
		t.Fatalf("HEAD moved: %s -> %s", baseHead, head)
	}

	// Applying only one worker applies only its files.
	run2 := finishedRun(t, env, llm, 2)
	w1b := memberByName(t, run2, "private-1")
	res2, err := env.rt.Apply(ctx, run2.ID, []string{w1b.ID})
	if err != nil {
		t.Fatalf("Apply single: %v", err)
	}
	if res2.FilesChanged != 1 || len(res2.AppliedMembers) != 1 {
		t.Fatalf("single apply = %+v", res2)
	}
	if _, err := os.Stat(filepath.Join(env.repo, "private-1.txt")); err != nil {
		t.Fatalf("private-1.txt missing after single apply: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.repo, "private-2.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("private-2.txt must not be applied: %v", err)
	}
}

func TestApplyConflictsReturn409AndLeaveTreeUntouched(t *testing.T) {
	llm := newForceFakeLLM(t)
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()
	run := finishedRun(t, env, llm, 2)
	w1 := memberByName(t, run, "private-1")
	w2 := memberByName(t, run, "private-2")

	// Both workers edit the same tracked file and commit it on their branches.
	for _, tc := range []struct {
		wt      string
		content string
	}{{*w1.WorktreePath, "from private-1\n"}, {*w2.WorktreePath, "from private-2\n"}} {
		writeRepoFile(t, tc.wt, "a.txt", tc.content)
		runGit(t, tc.wt, "add", "a.txt")
		runGit(t, tc.wt, "commit", "-q", "-m", "edit a.txt")
	}
	diffs, err := env.rt.Diffs(ctx, run.ID)
	if err != nil {
		t.Fatalf("Diffs: %v", err)
	}
	if len(diffs.Merged.Conflicts) != 1 || diffs.Merged.Conflicts[0].Path != "a.txt" ||
		len(diffs.Merged.Conflicts[0].Members) != 2 || diffs.Merged.Conflicts[0].Members[0] != w1.ID || diffs.Merged.Conflicts[0].Members[1] != w2.ID {
		t.Fatalf("merged conflicts = %+v", diffs.Merged.Conflicts)
	}
	if diffs.Merged.FilesChanged != 3 { // a.txt + private-1.txt + private-2.txt
		t.Fatalf("merged files_changed = %d, want 3", diffs.Merged.FilesChanged)
	}
	for i, w := range diffs.Workers {
		if w.FilesChanged != 2 {
			t.Fatalf("worker[%d] files_changed = %d, want 2 (a.txt + own file)", i, w.FilesChanged)
		}
	}

	// Apply both → 409 with the conflict report; the main tree is untouched.
	_, err = env.rt.Apply(ctx, run.ID, []string{w1.ID, w2.ID})
	if err == nil {
		t.Fatal("expected a conflict error")
	}
	if kind := serviceKind(t, err); kind != services.ErrConflict {
		t.Fatalf("kind = %v, want ErrConflict", kind)
	}
	var svcErr *services.ServiceError
	if !errors.As(err, &svcErr) {
		t.Fatalf("error is not a *ServiceError: %v", err)
	}
	conflicts, ok := svcErr.Details["conflicts"].([]ApplyConflict)
	if !ok || len(conflicts) != 1 || conflicts[0].Path != "a.txt" || len(conflicts[0].Members) != 2 {
		t.Fatalf("details.conflicts = %#v", svcErr.Details["conflicts"])
	}
	if got := readRepoFile(t, env.repo, "a.txt"); got != "alpha\n" {
		t.Fatalf("main a.txt = %q, must be untouched", got)
	}
	if status := runGit(t, env.repo, "status", "--porcelain"); status != "" {
		t.Fatalf("main tree dirty after conflict: %q", status)
	}
	if snaps, err := env.q.ListTurnSnapshots(ctx, *run.CoordinatorSessionID); err != nil || len(snaps) != 0 {
		t.Fatalf("conflict must not record a turn snapshot: %+v, %v", snaps, err)
	}

	// Applying only worker-1 succeeds; applying worker-2 afterwards fails on the
	// dirty main tree.
	res, err := env.rt.Apply(ctx, run.ID, []string{w1.ID})
	if err != nil {
		t.Fatalf("Apply worker-1: %v", err)
	}
	if res.FilesChanged != 2 {
		t.Fatalf("files_changed = %d, want 2", res.FilesChanged)
	}
	if got := readRepoFile(t, env.repo, "a.txt"); got != "from private-1\n" {
		t.Fatalf("main a.txt = %q", got)
	}
	if _, err := env.rt.Apply(ctx, run.ID, []string{w2.ID}); serviceKind(t, err) != services.ErrConflict {
		t.Fatalf("Apply on dirty tree = %v, want ErrConflict", err)
	}
}

func TestApplyDeletionAndProtectedPath(t *testing.T) {
	llm := newForceFakeLLM(t)
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()
	run := finishedRun(t, env, llm, 1)
	w1 := memberByName(t, run, "private-1")

	// Worker-1 deletes a tracked file and commits.
	if err := os.Remove(filepath.Join(*w1.WorktreePath, "a.txt")); err != nil {
		t.Fatalf("remove: %v", err)
	}
	runGit(t, *w1.WorktreePath, "add", "-A")
	runGit(t, *w1.WorktreePath, "commit", "-q", "-m", "delete a.txt")
	diffs, err := env.rt.Diffs(ctx, run.ID)
	if err != nil {
		t.Fatalf("Diffs: %v", err)
	}
	var sawDeleted bool
	for _, f := range diffs.Workers[0].Diff.Files {
		if f.Path == "a.txt" && f.Status == "deleted" && f.Deletions == 1 {
			sawDeleted = true
		}
	}
	if !sawDeleted {
		t.Fatalf("worker diff files = %+v, want deleted a.txt", diffs.Workers[0].Diff.Files)
	}
	res, err := env.rt.Apply(ctx, run.ID, []string{w1.ID})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if res.FilesChanged != 2 {
		t.Fatalf("files_changed = %d, want 2 (private-1.txt + deleted a.txt)", res.FilesChanged)
	}
	if _, err := os.Stat(filepath.Join(env.repo, "a.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a.txt must be deleted in the main tree: %v", err)
	}

	// Revert the apply so the next check starts clean.
	if _, err := env.rt.deps.Snapshots.Revert(ctx, "ws_1", services.RevertInput{TurnSnapshotID: res.TurnSnapshotID, Confirm: true}); err != nil {
		t.Fatalf("Revert: %v", err)
	}

	// A branch that changes a protected path (.env) is refused.
	run2 := finishedRun(t, env, llm, 1)
	w := memberByName(t, run2, "private-1")
	writeRepoFile(t, *w.WorktreePath, ".env", "SECRET=1\n")
	runGit(t, *w.WorktreePath, "add", "-A")
	runGit(t, *w.WorktreePath, "commit", "-q", "-m", "add env")
	_, err = env.rt.Apply(ctx, run2.ID, []string{w.ID})
	if serviceKind(t, err) != services.ErrConflict || !strings.Contains(err.Error(), "protected path") {
		t.Fatalf("Apply protected path = %v, want ErrConflict", err)
	}
	if _, err := os.Stat(filepath.Join(env.repo, ".env")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(".env must not be written into the main tree: %v", err)
	}
	if status := runGit(t, env.repo, "status", "--porcelain"); status != "" {
		t.Fatalf("main tree dirty: %q", status)
	}
}

func TestApplyValidation(t *testing.T) {
	llm := newForceFakeLLM(t)
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()

	run := finishedRun(t, env, llm, 1)
	w1 := memberByName(t, run, "private-1")
	coord := memberByName(t, run, "major")
	captain := memberByName(t, run, "captain")

	if _, err := env.rt.Apply(ctx, "fr_missing", []string{w1.ID}); serviceKind(t, err) != services.ErrNotFound {
		t.Fatalf("missing run = %v", err)
	}
	if _, err := env.rt.Apply(ctx, run.ID, nil); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("empty worker_ids = %v", err)
	}
	if _, err := env.rt.Apply(ctx, run.ID, []string{" "}); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("blank worker id = %v", err)
	}
	if _, err := env.rt.Apply(ctx, run.ID, []string{"fm_missing"}); serviceKind(t, err) != services.ErrNotFound {
		t.Fatalf("unknown member = %v", err)
	}
	if _, err := env.rt.Apply(ctx, run.ID, []string{coord.ID}); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("major id = %v", err)
	}
	if _, err := env.rt.Apply(ctx, run.ID, []string{captain.ID}); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("captain id = %v", err)
	}
	// A dirty main tree blocks apply.
	writeRepoFile(t, env.repo, "dirty.txt", "x\n")
	if _, err := env.rt.Apply(ctx, run.ID, []string{w1.ID}); serviceKind(t, err) != services.ErrConflict {
		t.Fatalf("dirty tree = %v", err)
	}
	if err := os.Remove(filepath.Join(env.repo, "dirty.txt")); err != nil {
		t.Fatalf("clean: %v", err)
	}

	// A private that made no changes has no commits to apply (422).
	llm.workerFn = func(worker string, msgs []agent.Message) []string {
		return llm.textFrames("nothing to do", 5)
	}
	idle := finishedRun(t, env, llm, 1)
	wIdle := memberByName(t, idle, "private-1")
	diffs, err := env.rt.Diffs(ctx, idle.ID)
	if err != nil {
		t.Fatalf("Diffs idle: %v", err)
	}
	if len(diffs.Workers) != 1 || diffs.Workers[0].FilesChanged != 0 || len(diffs.Workers[0].Diff.Files) != 0 || diffs.Merged.FilesChanged != 0 {
		t.Fatalf("idle diffs = %+v", diffs)
	}
	if _, err := env.rt.Apply(ctx, idle.ID, []string{wIdle.ID}); serviceKind(t, err) != services.ErrUnprocessable {
		t.Fatalf("apply idle private = %v, want ErrUnprocessable", err)
	}

	// An active run cannot be applied (409) and a stopped run is not completed.
	llm.setBlockAfter(0)
	active, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "active", WorkerCount: 1})
	if err != nil {
		t.Fatalf("Start active: %v", err)
	}
	if _, err := env.rt.Apply(ctx, active.ID, []string{w1.ID}); serviceKind(t, err) != services.ErrConflict {
		t.Fatalf("apply active run = %v", err)
	}
	env.rt.Stop(active.ID)
	waitRun(t, env, active.ID)
	if _, err := env.rt.Apply(ctx, active.ID, []string{w1.ID}); serviceKind(t, err) != services.ErrConflict {
		t.Fatalf("apply stopped run = %v", err)
	}
}

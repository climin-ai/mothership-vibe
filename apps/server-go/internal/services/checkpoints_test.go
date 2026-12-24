package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func TestCheckpointRoundTrip(t *testing.T) {
	ctx := context.Background()
	e := newSnapshotTestEnv(t, initRepo(t))
	if err := e.q.FinishRun(ctx, &db.RunRecord{ID: e.runID, Status: "completed"}); err != nil {
		t.Fatal(err)
	}
	head := gitOut(t, e.dir, "rev-parse", "HEAD")
	var first string
	for i, label := range []string{"Login\nprivate details", "Tests", "Layout"} {
		snap, err := e.svc.CaptureTurn(ctx, e.wsID, e.sessionID, "", label)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = snap.ID
		}
		writeFile(t, e.dir, "a.txt", label)
	}
	runGitCmd(t, e.dir, "add", "a.txt")
	writeFile(t, e.dir, "a.txt", "unstaged")
	writeFile(t, e.dir, "extra", "untracked")
	if _, err := e.svc.RestoreCheckpoint(ctx, e.sessionID, first, false); err == nil {
		t.Fatal("no confirmation")
	}
	runGitCmd(t, e.dir, "gc", "--prune=now")
	undo, err := e.svc.RestoreCheckpoint(ctx, e.sessionID, first, true)
	if err != nil {
		t.Fatal(err)
	}
	if readFile(t, e.dir, "a.txt") != "alpha\n" || exists(e.dir, "extra") || gitOut(t, e.dir, "status", "--porcelain") != "" {
		t.Fatal("old tree not restored")
	}
	if _, err = e.svc.RestoreCheckpoint(ctx, e.sessionID, undo, true); err != nil {
		t.Fatal(err)
	}
	if readFile(t, e.dir, "a.txt") != "unstaged" || readFile(t, e.dir, "extra") != "untracked" || gitOut(t, e.dir, "show", ":a.txt") != "Layout" || gitOut(t, e.dir, "rev-parse", "HEAD") != head {
		t.Fatal("working tree, index or HEAD lost")
	}
	items, err := e.svc.Checkpoints(ctx, e.sessionID)
	if err != nil || len(items) != 5 || items[4].Label != "Login" {
		t.Fatalf("%+v %v", items, err)
	}
}
func TestCheckpointIgnoredCollision(t *testing.T) {
	ctx := context.Background()
	e := newSnapshotTestEnv(t, initRepo(t))
	if err := e.q.FinishRun(ctx, &db.RunRecord{ID: e.runID, Status: "completed"}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, e.dir, "cache", "old")
	snap, err := e.svc.SaveCheckpoint(ctx, e.sessionID, "Named", "manual")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, e.dir, ".gitignore", "cache\n")
	writeFile(t, e.dir, "cache", "ignored")
	if _, err = e.svc.RestoreCheckpoint(ctx, e.sessionID, snap.ID, true); !errors.Is(err, ErrConflict) || readFile(t, e.dir, "cache") != "ignored" {
		t.Fatalf("ignored file collision %v", err)
	}

}
func TestCheckpointsBeforeCommands(t *testing.T) {
	e := newSnapshotTestEnv(t, initRepo(t))
	ctx := e.svc.WithCommandCheckpoints(context.Background(), e.wsID, e.sessionID, "")
	for _, cmd := range []string{"ls", "pnpm add example", "pip install example"} {
		if err := tools.BeforeCommand(ctx, cmd); err != nil {
			t.Fatal(err)
		}
	}
	items, err := e.svc.Checkpoints(ctx, e.sessionID)
	if err != nil || len(items) != 3 || items[2].Label != "Before command" || items[1].Label != "Before installing packages" || items[0].Label != items[1].Label {
		t.Fatal(items, err)
	}
}
func TestCheckpointPlanProgress(t *testing.T) {
	e := newSnapshotTestEnv(t, initRepo(t))
	ctx := context.Background()
	p := &db.PlanRecord{ID: "plan", SessionID: e.sessionID, Status: "approved", PlanJSON: `{"steps":[{"id":"a","title":"Login"},{"id":"b","title":"Tests"}]}`}
	if err := e.q.CreatePlan(ctx, p); err != nil {
		t.Fatal(err)
	}
	plans := NewPlansService(e.q, nil)
	plans.SetSnapshots(e.svc)
	for _, done := range [][]string{{"a", "a", "unknown"}, {"a"}, {"a", "b"}} {
		if _, err := plans.Progress(ctx, e.sessionID, p.ID, done); err != nil {
			t.Fatal(err)
		}
	}
	items, err := e.svc.Checkpoints(ctx, e.sessionID)
	if err != nil || len(items) != 2 || items[0].Kind != "plan_step" || items[0].Label != "After Tests" || items[1].Label != "After Login" {
		t.Fatal(items, err)
	}
}

func TestInjectApprovedPromptShowsDoneSteps(t *testing.T) {
	e := newSnapshotTestEnv(t, initRepo(t))
	ctx := context.Background()
	p := &db.PlanRecord{ID: "plan_prompt", SessionID: e.sessionID, Status: "approved", PlanJSON: `{"goal":"Build it","steps":[{"id":"a","title":"Login"},{"id":"b","title":"Tests"}]}`}
	if err := e.q.CreatePlan(ctx, p); err != nil {
		t.Fatal(err)
	}
	plans := NewPlansService(e.q, nil)
	if _, err := plans.Progress(ctx, e.sessionID, p.ID, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	record, err := e.q.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	prompt := plans.InjectApprovedPrompt(record)
	if !strings.Contains(prompt, "[x] a: Login") || !strings.Contains(prompt, "[ ] b: Tests") {
		t.Fatalf("approved prompt lost progress: %q", prompt)
	}
}

func TestTimelineIsolation(t *testing.T) {
	ctx := context.Background()
	e := newSnapshotTestEnv(t, initRepo(t))
	turn, err := e.svc.Capture(ctx, e.wsID, e.sessionID, e.runID)
	if err != nil {
		t.Fatal(err)
	}
	manual, err := e.svc.SaveCheckpoint(ctx, e.sessionID, "Name", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.svc.RestoreCheckpoint(ctx, e.sessionID, manual.ID, true); !errors.Is(err, ErrConflict) {
		t.Fatal("active run", err)
	}
	if _, err = e.svc.Revert(ctx, e.wsID, RevertInput{TurnSnapshotID: manual.ID, Confirm: true}); !errors.Is(err, ErrConflict) {
		t.Fatal("revert accepted timeline-only row", err)
	}
	if _, err = e.svc.Revert(ctx, e.wsID, RevertInput{TurnSnapshotID: turn.ID, Confirm: true}); err != nil {
		t.Fatal("manual save blocked turn revert", err)
	}
}

func TestCheckpointCommandOrdering(t *testing.T) {
	e := newSnapshotTestEnv(t, initRepo(t))
	ctx := e.svc.WithCommandCheckpoints(context.Background(), e.wsID, e.sessionID, "")
	reg := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: true})
	// A local installer stand-in keeps this test offline and deterministic.
	for _, args := range []string{
		`{"command":"printf first > a.txt"}`,
		`{"command":"npm() { printf second > a.txt; }; npm install"}`,
	} {
		result := reg.Execute(ctx, "run_command", e.dir, []byte(args))
		if !result.OK {
			t.Fatal(result)
		}
	}
	rows, err := e.q.WorkspaceCheckpoints(ctx, e.wsID)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	if rows[0].Label != "Before installing packages" || gitOut(t, e.dir, "show", rows[0].SnapshotRef+":a.txt") != "first" || gitOut(t, e.dir, "show", rows[1].SnapshotRef+":a.txt") != "alpha" || readFile(t, e.dir, "a.txt") != "second" {
		t.Fatal("command snapshots out of order")
	}
}

func TestCheckpointAfterPlanStep(t *testing.T) {
	e := newSnapshotTestEnv(t, initRepo(t))
	ctx := context.Background()
	if err := e.q.FinishRun(ctx, &db.RunRecord{ID: e.runID, Status: "completed"}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, e.dir, "slice.txt", "built\n")
	if _, err := e.svc.SavePlanStepCheckpoint(ctx, e.wsID, e.runID, "1.2 — API client"); err != nil {
		t.Fatalf("SavePlanStepCheckpoint: %v", err)
	}
	items, err := e.svc.Checkpoints(ctx, e.sessionID)
	if err != nil || len(items) != 1 {
		t.Fatalf("checkpoints = %+v, %v", items, err)
	}
	if items[0].Kind != "plan_step" || items[0].Label != "After 1.2 — API client" {
		t.Fatalf("plan step checkpoint = %+v", items[0])
	}
	// The checkpoint captures the finished slice's files.
	row, rerr := e.q.GetTurnSnapshot(ctx, items[0].ID)
	if rerr != nil || gitOut(t, e.dir, "show", row.SnapshotRef+":slice.txt") != "built" {
		t.Fatalf("checkpoint did not capture slice.txt: %v", rerr)
	}
	// Unknown run IDs are a no-op (old callers) and never fail completion.
	snap, err := e.svc.SavePlanStepCheckpoint(ctx, e.wsID, "run_missing", "ignored")
	if err != nil || snap != nil {
		t.Fatalf("missing run = %v, %v; want nil, nil", snap, err)
	}
}

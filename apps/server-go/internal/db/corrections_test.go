package db

import (
	"context"
	"testing"
	"time"
)

func TestRunCorrectionsMigrationAndAtomicBudgetPersistence(t *testing.T) {
	conn := openTestDB(t)
	ctx := context.Background()
	idx := migrationIndex(t, "028_add_run_corrections")
	if err := Run(ctx, conn, Migrations[:idx]); err != nil {
		t.Fatalf("pre-028 migrations: %v", err)
	}
	q := NewQueries(conn)
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	wsID := "ws_corr"
	if err := q.CreateWorkspace(ctx, &Workspace{ID: wsID, LocalPath: t.TempDir(), Name: "corr", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if err := q.CreateSession(ctx, &Session{
		ID: "sess_corr", WorkspaceID: &wsID, Kind: "code", Title: "corr", ModelID: "m",
		Mode: "build", CreatedAt: now, UpdatedAt: now, LastActivityAt: now,
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := q.CreateRun(ctx, &RunRecord{
		ID: "run_corr", SessionID: "sess_corr", ModelID: "m", Status: "completed",
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("CreateRun pre-028: %v", err)
	}
	if err := Run(ctx, conn, Migrations); err != nil {
		t.Fatalf("full migrations: %v", err)
	}
	run, err := q.GetRun(ctx, "run_corr")
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.CorrectionLimit != 0 || run.CorrectionsUsed != 0 || run.CorrectionsRemaining != 0 ||
		run.CorrectionInFlight || run.CorrectionUpdatedAt != nil {
		t.Fatalf("legacy run correction defaults = %+v", run)
	}

	// Initialize once; clamp above 2. A later restart-style ensure with a
	// different limit must not reset persisted remaining attempts.
	state, err := q.EnsureRunCorrectionState(ctx, "run_corr", 5)
	if err != nil {
		t.Fatalf("EnsureRunCorrectionState: %v", err)
	}
	if state.Limit != 2 || state.Used != 0 || state.Remaining != 2 || state.InFlight || state.UpdatedAt == "" {
		t.Fatalf("initial state = %+v", state)
	}
	again, err := q.EnsureRunCorrectionState(ctx, "run_corr", 0)
	if err != nil {
		t.Fatalf("EnsureRunCorrectionState second: %v", err)
	}
	if again.Limit != 2 || again.Remaining != 2 {
		t.Fatalf("restart ensure reset state = %+v", again)
	}

	reserved, ok, err := q.ReserveRunCorrection(ctx, "run_corr", "sha256:cand1", "c1:not_met")
	if err != nil || !ok {
		t.Fatalf("Reserve first = %v ok=%v err=%v", reserved, ok, err)
	}
	if reserved.Used != 1 || reserved.Remaining != 1 || !reserved.InFlight ||
		reserved.LastCandidateDigest != "sha256:cand1" || reserved.LastFindingSignature != "c1:not_met" {
		t.Fatalf("reserved first = %+v", reserved)
	}
	// Concurrent/in-flight reservation is rejected until the round completes.
	if _, ok, err := q.ReserveRunCorrection(ctx, "run_corr", "sha256:cand1", "c1:not_met"); err != nil || ok {
		t.Fatalf("in-flight reserve ok=%v err=%v", ok, err)
	}
	reserved.InFlight = false
	reserved.Verdict = "failed"
	if err := q.UpdateRunCorrectionState(ctx, reserved); err != nil {
		t.Fatalf("UpdateRunCorrectionState: %v", err)
	}
	// New query handle simulates restart against the same DB.
	q2 := NewQueries(conn)
	persisted, err := q2.EnsureRunCorrectionState(ctx, "run_corr", 2)
	if err != nil {
		t.Fatalf("Ensure after restart: %v", err)
	}
	if persisted.Used != 1 || persisted.Remaining != 1 || persisted.InFlight || persisted.Verdict != "failed" {
		t.Fatalf("persisted state = %+v", persisted)
	}
	second, ok, err := q2.ReserveRunCorrection(ctx, "run_corr", "sha256:cand2", "c1:not_met")
	if err != nil || !ok || second.Used != 2 || second.Remaining != 0 {
		t.Fatalf("Reserve second = %+v ok=%v err=%v", second, ok, err)
	}
	second.InFlight = false
	if err := q2.UpdateRunCorrectionState(ctx, second); err != nil {
		t.Fatalf("Update second: %v", err)
	}
	third, ok, err := q2.ReserveRunCorrection(ctx, "run_corr", "sha256:cand3", "c1:not_met")
	if err != nil || ok || third.Remaining != 0 || third.Used != 2 {
		t.Fatalf("Reserve exhausted = %+v ok=%v err=%v", third, ok, err)
	}
}

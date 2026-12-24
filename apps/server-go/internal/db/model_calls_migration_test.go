package db

import (
	"context"
	"testing"
	"time"
)

func TestModelCallsMigrationBackfillsLegacyRunsAndSupportsFallbackLinks(t *testing.T) {
	conn := openTestDB(t)
	ctx := context.Background()
	idx := migrationIndex(t, "027_add_model_calls")
	if err := Run(ctx, conn, Migrations[:idx]); err != nil {
		t.Fatalf("pre-027 migrations: %v", err)
	}
	q := NewQueries(conn)
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	if err := q.CreateProvider(ctx, &Provider{
		ID: "prov_legacy_mc", Name: "Legacy", Slug: "legacy-mc", BaseURL: "http://127.0.0.1:1/v1",
		DefaultModel: "legacy-model",
	}); err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	if err := q.CreateWorkspace(ctx, &Workspace{ID: "ws_legacy_mc", LocalPath: t.TempDir(), Name: "legacy", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	wsID := "ws_legacy_mc"
	if err := q.CreateSession(ctx, &Session{
		ID: "sess_legacy_mc", WorkspaceID: &wsID, Kind: "code", ProviderID: stringPtr("prov_legacy_mc"),
		Title: "legacy", ModelID: "legacy-model", Mode: "build", CreatedAt: now, UpdatedAt: now, LastActivityAt: now,
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := q.CreateRun(ctx, &RunRecord{
		ID: "run_legacy_mc", SessionID: "sess_legacy_mc", ProviderID: stringPtr("prov_legacy_mc"),
		ModelID: "legacy-model", Status: "completed", InputTokens: 100, OutputTokens: 20,
		CacheReadTokens: 5, CacheCreationTokens: 2, CostUSD: 0, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if err := Run(ctx, conn, Migrations); err != nil {
		t.Fatalf("full migrations: %v", err)
	}
	legacy, err := q.GetModelCall(ctx, "mc_legacy_run_legacy_mc")
	if err != nil {
		t.Fatalf("GetModelCall legacy: %v", err)
	}
	if legacy.SessionID != "sess_legacy_mc" || legacy.ParentRunID != "run_legacy_mc" ||
		legacy.Role != "executor" || legacy.Attempt != 1 || legacy.ModelID != "legacy-model" ||
		legacy.Status != "completed" || legacy.InputTokens != 100 || legacy.OutputTokens != 20 ||
		legacy.CacheReadTokens != 5 || legacy.CacheCreationTokens != 2 || legacy.CostUSD != nil {
		t.Fatalf("backfilled legacy call = %+v", legacy)
	}

	// New call rows round-trip failed status, reported usage, priced cost and
	// the fallback relationship.
	cost := 0.42
	primary := &ModelCallRecord{
		ID: "mc_primary", SessionID: "sess_legacy_mc", ParentRunID: "run_legacy_mc",
		Role: "executor", Attempt: 1, ProviderID: stringPtr("prov_legacy_mc"), ModelID: "primary-model",
		Status: "failed", InputTokens: 12, OutputTokens: 3,
	}
	if err := q.CreateModelCall(ctx, primary); err != nil {
		t.Fatalf("CreateModelCall primary: %v", err)
	}
	fallback := &ModelCallRecord{
		ID: "mc_fallback", SessionID: "sess_legacy_mc", ParentRunID: "run_legacy_mc",
		Role: "executor", Attempt: 1, ProviderID: stringPtr("prov_legacy_mc"), ModelID: "fallback-model",
		Status: "completed", InputTokens: 20, OutputTokens: 4, CostUSD: &cost,
		FallbackOfCallID: stringPtr("mc_primary"),
	}
	if err := q.CreateModelCall(ctx, fallback); err != nil {
		t.Fatalf("CreateModelCall fallback: %v", err)
	}
	got, err := q.GetModelCall(ctx, "mc_fallback")
	if err != nil {
		t.Fatalf("GetModelCall fallback: %v", err)
	}
	if got.FallbackOfCallID == nil || *got.FallbackOfCallID != "mc_primary" || got.CostUSD == nil || *got.CostUSD != 0.42 {
		t.Fatalf("fallback call = %+v", got)
	}
	all, err := q.ListModelCalls(ctx, "sess_legacy_mc")
	if err != nil || len(all) != 3 {
		t.Fatalf("ListModelCalls = %d, err=%v", len(all), err)
	}
}

func stringPtr(s string) *string { return &s }

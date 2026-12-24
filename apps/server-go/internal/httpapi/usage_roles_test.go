package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

func seedModelCallUsageFixture(t *testing.T, q *db.Queries) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	wsID := "ws_roles_usage"
	if err := q.CreateWorkspace(ctx, &db.Workspace{
		ID: wsID, LocalPath: filepath.Join(t.TempDir(), "app"), Name: "roles usage",
		CreatedAt: now.Format(usageLayout), UpdatedAt: now.Format(usageLayout),
	}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	mkProvider := func(id, name, slug string) {
		if err := q.CreateProvider(ctx, &db.Provider{
			ID: id, Name: name, Slug: slug, BaseURL: "http://127.0.0.1:1/v1", DefaultModel: "m-" + id,
		}); err != nil {
			t.Fatalf("CreateProvider(%s): %v", id, err)
		}
	}
	mkProvider("prov_plan", "Planner Gateway", "planner")
	mkProvider("prov_exec", "Executor One", "executor")
	mkProvider("prov_fb", "Fallback Gateway", "fallback")

	mkSession := func(id, kind string) {
		if err := q.CreateSession(ctx, &db.Session{
			ID: id, WorkspaceID: &wsID, Kind: kind, Title: kind + " roles usage",
			CreatedAt: now.Format(usageLayout), UpdatedAt: now.Format(usageLayout),
			LastActivityAt: now.Format(usageLayout),
		}); err != nil {
			t.Fatalf("CreateSession(%s): %v", id, err)
		}
	}
	mkSession("sess_roles_code", "code")
	mkSession("sess_roles_chat", "chat")
	if err := q.InsertMessage(ctx, &db.Message{
		ID: "msg_secret", SessionID: "sess_roles_code", Role: "user",
		Content:   "the usage response must never echo this prompt or tool output",
		CreatedAt: now.Format(usageLayout),
	}); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}

	// Parent turn row carries a deliberately wrong total to prove it is
	// skipped when model_calls rows exist for it.
	if err := q.CreateRun(ctx, &db.RunRecord{
		ID: "run_roles_parent", SessionID: "sess_roles_code", ProviderID: strPtr("prov_exec"),
		ModelID: "exec-model", Status: "completed", InputTokens: 999, OutputTokens: 999,
		CreatedAt: now.Add(-2 * time.Hour).Format(usageLayout),
		UpdatedAt: now.Add(-2 * time.Hour).Format(usageLayout),
	}); err != nil {
		t.Fatalf("CreateRun parent: %v", err)
	}
	// Legacy run without model_calls rows is still counted once as executor.
	if err := q.CreateRun(ctx, &db.RunRecord{
		ID: "run_roles_legacy", SessionID: "sess_roles_chat", ProviderID: strPtr("prov_exec"),
		ModelID: "legacy-model", Status: "completed", InputTokens: 7, OutputTokens: 3,
		CreatedAt: now.Add(-1 * time.Hour).Format(usageLayout),
		UpdatedAt: now.Add(-1 * time.Hour).Format(usageLayout),
	}); err != nil {
		t.Fatalf("CreateRun legacy: %v", err)
	}

	cost := 0.5
	calls := []*db.ModelCallRecord{
		{
			ID: "mc_plan_1", SessionID: "sess_roles_code", ParentRunID: "run_roles_parent",
			Role: "orchestrator", Attempt: 1, ProviderID: strPtr("prov_plan"), ModelID: "plan-model",
			Status: "completed", InputTokens: 100, OutputTokens: 20, CacheReadTokens: 5,
			CreatedAt: now.Add(-2 * time.Hour).Format(usageLayout),
		},
		{
			ID: "mc_exec_fail", SessionID: "sess_roles_code", ParentRunID: "run_roles_parent",
			Role: "executor", Attempt: 1, ProviderID: strPtr("prov_exec"), ModelID: "exec-model",
			Status: "failed", InputTokens: 30, OutputTokens: 5, CacheReadTokens: 1,
			CreatedAt: now.Add(-110 * time.Minute).Format(usageLayout),
		},
		{
			ID: "mc_exec_fallback", SessionID: "sess_roles_code", ParentRunID: "run_roles_parent",
			Role: "executor", Attempt: 1, ProviderID: strPtr("prov_fb"), ModelID: "fb-model",
			Status: "completed", InputTokens: 40, OutputTokens: 10, CacheReadTokens: 2,
			CostUSD: &cost, FallbackOfCallID: strPtr("mc_exec_fail"),
			CreatedAt: now.Add(-105 * time.Minute).Format(usageLayout),
		},
		{
			ID: "mc_plan_repair", SessionID: "sess_roles_code", ParentRunID: "run_roles_parent",
			Role: "orchestrator", Attempt: 2, ProviderID: strPtr("prov_plan"), ModelID: "plan-model",
			Status: "failed", InputTokens: 10, OutputTokens: 0,
			CreatedAt: now.Add(-100 * time.Minute).Format(usageLayout),
		},
	}
	for _, call := range calls {
		if err := q.CreateModelCall(ctx, call); err != nil {
			t.Fatalf("CreateModelCall(%s): %v", call.ID, err)
		}
	}
}

type usageTotalsShape struct {
	Runs         int      `json:"runs"`
	InputTokens  int64    `json:"input_tokens"`
	OutputTokens int64    `json:"output_tokens"`
	CacheRead    int64    `json:"cache_read_tokens"`
	Cost         *float64 `json:"cost"`
}

type usageSliceShape struct {
	Key          string   `json:"key"`
	Label        string   `json:"label"`
	Runs         int      `json:"runs"`
	InputTokens  int64    `json:"input_tokens"`
	OutputTokens int64    `json:"output_tokens"`
	Cost         *float64 `json:"cost"`
}

type usageSummaryShape struct {
	Totals     usageTotalsShape  `json:"totals"`
	ByProvider []usageSliceShape `json:"by_provider"`
	ByModel    []usageSliceShape `json:"by_model"`
	ByMode     []usageSliceShape `json:"by_mode"`
	ByRole     []usageSliceShape `json:"by_role"`
}

func sumUsageSlices(slices []usageSliceShape) (runs int, in, out int64) {
	for _, slice := range slices {
		runs += slice.Runs
		in += slice.InputTokens
		out += slice.OutputTokens
	}
	return runs, in, out
}

func sliceByKey(slices []usageSliceShape, key string) *usageSliceShape {
	for i := range slices {
		if slices[i].Key == key {
			return &slices[i]
		}
	}
	return nil
}

func TestUsageSummaryByRoleCallsFallbacksFailedCallsAndReconciliation(t *testing.T) {
	router, q := newUsageRouter(t)
	seedModelCallUsageFixture(t, q)

	rec, summary := getUsage(t, router, "?range=all")
	if rec.Code != http.StatusOK || summary == nil {
		t.Fatalf("summary = %d %v", rec.Code, rec.Body.String())
	}
	var got usageSummaryShape
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	// 4 model calls (failed calls and fallback included once) + 1 legacy run.
	if got.Totals.Runs != 5 || got.Totals.InputTokens != 187 || got.Totals.OutputTokens != 38 ||
		got.Totals.CacheRead != 8 {
		t.Fatalf("totals = %+v", got.Totals)
	}
	if got.Totals.Cost == nil || *got.Totals.Cost != 0.5 {
		t.Fatalf("totals cost = %v, want 0.5 (unknown costs null, priced summed)", got.Totals.Cost)
	}

	// Provider view: failed executor call under its actual provider; fallback
	// under its own provider; legacy run under executor provider; priced cost
	// only on the fallback provider group.
	planProv := sliceByKey(got.ByProvider, "prov_plan")
	execProv := sliceByKey(got.ByProvider, "prov_exec")
	fbProv := sliceByKey(got.ByProvider, "prov_fb")
	if planProv == nil || planProv.Label != "Planner Gateway" || planProv.Runs != 2 ||
		planProv.InputTokens != 110 || planProv.OutputTokens != 20 || planProv.Cost != nil {
		t.Fatalf("planner provider slice = %+v", planProv)
	}
	if execProv == nil || execProv.Label != "Executor One" || execProv.Runs != 2 ||
		execProv.InputTokens != 37 || execProv.OutputTokens != 8 || execProv.Cost != nil {
		t.Fatalf("executor provider slice = %+v", execProv)
	}
	if fbProv == nil || fbProv.Label != "Fallback Gateway" || fbProv.Runs != 1 ||
		fbProv.InputTokens != 40 || fbProv.OutputTokens != 10 ||
		fbProv.Cost == nil || *fbProv.Cost != 0.5 {
		t.Fatalf("fallback provider slice = %+v", fbProv)
	}

	// Role view preserves logical role for fallback calls; planner attempts 1
	// and 2 are separate counted calls under Orchestrator.
	orch := sliceByKey(got.ByRole, "orchestrator")
	exec := sliceByKey(got.ByRole, "executor")
	if orch == nil || orch.Label != "Orchestrator" || orch.Runs != 2 ||
		orch.InputTokens != 110 || orch.OutputTokens != 20 || orch.Cost != nil {
		t.Fatalf("orchestrator role slice = %+v", orch)
	}
	if exec == nil || exec.Label != "Executor" || exec.Runs != 3 ||
		exec.InputTokens != 77 || exec.OutputTokens != 18 ||
		exec.Cost == nil || *exec.Cost != 0.5 {
		t.Fatalf("executor role slice = %+v", exec)
	}

	// Mode/model views and provider/role totals reconcile with the totals.
	code := sliceByKey(got.ByMode, "code")
	chat := sliceByKey(got.ByMode, "chat")
	if code == nil || code.Runs != 4 || code.InputTokens != 180 || code.OutputTokens != 35 {
		t.Fatalf("code mode = %+v", code)
	}
	if chat == nil || chat.Runs != 1 || chat.InputTokens != 7 || chat.OutputTokens != 3 || chat.Cost != nil {
		t.Fatalf("chat mode = %+v", chat)
	}
	for name, slices := range map[string][]usageSliceShape{
		"by_provider": got.ByProvider,
		"by_model":    got.ByModel,
		"by_mode":     got.ByMode,
		"by_role":     got.ByRole,
	} {
		runs, in, out := sumUsageSlices(slices)
		if runs != got.Totals.Runs || in != got.Totals.InputTokens || out != got.Totals.OutputTokens {
			t.Fatalf("%s does not reconcile: runs=%d in=%d out=%d vs totals=%+v", name, runs, in, out, got.Totals)
		}
	}

	// No prompt/response/tool text in the response or usage columns.
	if body := rec.Body.String(); strings.Contains(body, "never echo this prompt") || strings.Contains(body, "tool output") {
		t.Fatalf("usage response leaked text: %s", body)
	}
	rows, err := q.DB().QueryContext(context.Background(), `PRAGMA table_info(model_calls)`)
	if err != nil {
		t.Fatalf("PRAGMA table_info: %v", err)
	}
	defer rows.Close()
	forbidden := map[string]bool{"prompt": true, "response": true, "content": true, "tool_output": true, "text": true, "messages": true}
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull int
		var dflt any
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		if forbidden[strings.ToLower(name)] {
			t.Fatalf("model_calls unexpectedly has text column %q", name)
		}
	}

	// Clearing usage excludes model_calls rows too; rows themselves survive.
	clearRec := httptest.NewRecorder()
	router.ServeHTTP(clearRec, authedRequest(http.MethodDelete, "/api/v1/usage", ""))
	if clearRec.Code != http.StatusOK {
		t.Fatalf("clear = %d (%s)", clearRec.Code, clearRec.Body.String())
	}
	_, cleared := getUsage(t, router, "?range=all")
	if cleared.Totals.Runs != 0 || cleared.Totals.InputTokens != 0 || cleared.Totals.CostUSD != nil {
		t.Fatalf("cleared summary = %+v", cleared.Totals)
	}
	allCalls, err := q.ListModelCalls(context.Background(), "sess_roles_code")
	if err != nil || len(allCalls) != 4 {
		t.Fatalf("model_calls after clear = %d, err=%v", len(allCalls), err)
	}
}

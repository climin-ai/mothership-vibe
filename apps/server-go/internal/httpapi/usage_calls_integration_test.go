package httpapi

import (
	"context"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func TestChatTurnRecordsPlannerAndExecutorModelCalls(t *testing.T) {
	brief := plannerBriefJSON("Add retry helper", nil)
	plannerFrames := []string{
		sseContentFrame(brief),
		`{"choices":[],"usage":{"prompt_tokens":11,"completion_tokens":3}}`,
	}
	execFrames := []string{
		sseContentFrame("executor done"),
		`{"choices":[],"usage":{"prompt_tokens":22,"completion_tokens":4}}`,
	}
	f := newPlannerRouteFixture(t,
		[][]string{plannerFrames},
		[][]string{execFrames},
	)
	sessionID := f.createCodeSession(t, f.orchestratorRoles())
	rec := f.postChat(t, sessionID, "Add a retry helper", nil)
	if rec.Code != 200 {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}

	calls, err := f.env.q.ListModelCalls(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("ListModelCalls: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("model calls = %+v, want 2", calls)
	}
	var orchestratorCall, executorCall db.ModelCallRecord
	for _, call := range calls {
		switch call.Role {
		case "orchestrator":
			orchestratorCall = call
		case "executor":
			executorCall = call
		}
	}
	if orchestratorCall.ID == "" || executorCall.ID == "" {
		t.Fatalf("missing role calls: %+v", calls)
	}
	if orchestratorCall.Role != "orchestrator" || orchestratorCall.Attempt != 1 ||
		orchestratorCall.ProviderID == nil || *orchestratorCall.ProviderID != f.plannerProvider ||
		orchestratorCall.ModelID != "fake-model" || orchestratorCall.Status != "completed" ||
		orchestratorCall.InputTokens != 11 || orchestratorCall.OutputTokens != 3 {
		t.Fatalf("orchestrator call = %+v", orchestratorCall)
	}
	if executorCall.Role != "executor" || executorCall.Attempt != 1 ||
		executorCall.ProviderID == nil || *executorCall.ProviderID != f.execProvider ||
		executorCall.ModelID != "fake-model" || executorCall.Status != "completed" ||
		executorCall.InputTokens != 22 || executorCall.OutputTokens != 4 {
		t.Fatalf("executor call = %+v", executorCall)
	}
	if orchestratorCall.ParentRunID == "" || orchestratorCall.ParentRunID != executorCall.ParentRunID {
		t.Fatalf("calls not linked to one parent run: %+v / %+v", orchestratorCall, executorCall)
	}
	runs, _, err := f.env.q.ListRuns(context.Background(), sessionID, db.ListParams{Limit: 10})
	if err != nil || len(runs) != 1 || runs[0].ID != orchestratorCall.ParentRunID {
		t.Fatalf("parent run link = %+v err=%v", runs, err)
	}

	summary, err := services.NewUsageService(f.env.q).Summary(context.Background(), "all")
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if summary.Totals.Runs != 2 || summary.Totals.InputTokens != 33 || summary.Totals.OutputTokens != 7 {
		t.Fatalf("usage totals = %+v", summary.Totals)
	}
	if len(summary.ByRole) != 2 {
		t.Fatalf("usage by_role = %+v", summary.ByRole)
	}
	if len(summary.ByProvider) != 2 {
		t.Fatalf("usage by_provider = %+v", summary.ByProvider)
	}
}

func TestChatFallbackRecordsPrimaryFailureAndFallbackLink(t *testing.T) {
	f := newFallbackRouteFixture(t)
	sessionID := f.createCodeSession(t, true)
	rec := f.postChat(t, sessionID, nil)
	if rec.Code != 200 {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	calls, err := f.env.q.ListModelCalls(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("ListModelCalls: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("model calls = %+v, want 2 (failed primary + fallback)", calls)
	}
	var primary, fallback db.ModelCallRecord
	for _, call := range calls {
		if call.FallbackOfCallID == nil {
			primary = call
		} else {
			fallback = call
		}
	}
	if primary.ID == "" || fallback.ID == "" {
		t.Fatalf("missing primary/fallback calls: %+v", calls)
	}
	if primary.Role != "executor" || primary.Attempt != 1 || primary.Status != "failed" ||
		primary.ProviderID == nil || *primary.ProviderID != f.primaryID ||
		primary.ModelID != "primary-model" || primary.FallbackOfCallID != nil ||
		primary.ParentRunID == "" {
		t.Fatalf("primary call = %+v", primary)
	}
	if fallback.Role != "executor" || fallback.Attempt != 1 || fallback.Status != "completed" ||
		fallback.ProviderID == nil || *fallback.ProviderID != f.fallbackID ||
		fallback.ModelID != "fallback-model" || fallback.ParentRunID != primary.ParentRunID ||
		fallback.FallbackOfCallID == nil || *fallback.FallbackOfCallID != primary.ID {
		t.Fatalf("fallback call = %+v", fallback)
	}
	summary, err := services.NewUsageService(f.env.q).Summary(context.Background(), "all")
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if summary.Totals.Runs != 2 || len(summary.ByRole) != 1 || summary.ByRole[0].Key != "executor" {
		t.Fatalf("fallback usage summary = %+v", summary)
	}
	if len(summary.ByProvider) != 2 {
		t.Fatalf("by_provider = %+v", summary.ByProvider)
	}
	if summary.Totals.CostUSD != nil {
		t.Fatalf("unknown cost must stay null, got %v", *summary.Totals.CostUSD)
	}
}

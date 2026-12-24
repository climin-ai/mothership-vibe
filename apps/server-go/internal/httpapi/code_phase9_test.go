package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func TestVerifiedCodeTurnVerifiesJudgesReportsPassAndStalesNonGit(t *testing.T) {
	brief := plannerBriefJSON("Add retry helper", nil)
	judge := `{"summary":"Requirement verified.","findings":[` +
		`{"criterion_id":"c1","status":"met","finding":"check passed","evidence_refs":["c1:unit:1"]}]}`
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(brief)}, {sseContentFrame(judge)}},
		[][]string{{sseContentFrame("executor done")}},
	)
	if err := os.WriteFile(filepath.Join(f.workspaceDir, "package.json"), []byte(`{"name":"fixture","scripts":{"test":"true"}}`), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}
	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: true, SandboxMode: tools.SandboxModeOff})
	reports := services.NewReportsService(f.env.q, f.env.snapshots)
	f.env.chat.deps.Registry = registry
	f.env.chat.deps.Orchestrator = agent.NewOrchestrator(agent.NewOpenAIClient(), registry)
	f.env.chat.deps.Reports = reports

	sessionID := f.createCodeSession(t, f.verifiedRoles())
	rec := f.postChat(t, sessionID, "Add a retry helper", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	for _, typ := range []string{"data-verification", "data-evaluation", "data-review"} {
		if streamDataEvent(t, events, typ) == nil {
			t.Fatalf("missing %s event: %s", typ, rec.Body.String())
		}
	}
	review := streamDataEvent(t, events, "data-review")
	if review["status"] != services.ReportStatusPassed || review["verdict_valid"] != true {
		t.Fatalf("data-review = %+v", review)
	}
	reportID, _ := review["id"].(string)
	report, err := reports.Get(context.Background(), reportID)
	if err != nil {
		t.Fatalf("Get report: %v", err)
	}
	if report.Status != services.ReportStatusPassed || report.Evidence == nil || report.Evaluation == nil ||
		report.Evidence.Status != agent.VerificationStatusPassed ||
		report.Evaluation.Verdict != agent.EvaluationVerdictVerified ||
		len(report.Criteria) != 1 || report.Criteria[0].Status != agent.FindingStatusMet ||
		len(report.MissingChecks) != 0 || len(report.Evidence.Checks) != 1 ||
		report.Corrections.Used != 0 || report.Corrections.Remaining != 2 {
		t.Fatalf("report = %+v", report)
	}
	// This workspace is not a git repository; a file edit must still stale it
	// through the content digest and reject review acceptance.
	if err := os.WriteFile(filepath.Join(f.workspaceDir, "a.txt"), []byte("changed after report\n"), 0o644); err != nil {
		t.Fatalf("edit workspace: %v", err)
	}
	stale, err := reports.Get(context.Background(), reportID)
	if err != nil || !stale.Stale || stale.VerdictValid || stale.StaleReason != "diff_changed" {
		t.Fatalf("stale = %+v err=%v", stale, err)
	}
	_, err = reports.Review(context.Background(), reportID, services.ReviewActionAccept, "")
	var se *services.ServiceError
	if !errors.As(err, &se) || !errors.Is(se.Kind, services.ErrConflict) {
		t.Fatalf("stale review error = %v", err)
	}
	if len(f.plannerLLM.requests) < 2 || f.plannerLLM.requests[1].Model != "fake-model" {
		t.Fatalf("judge did not call planner provider: %+v", f.plannerLLM.requests)
	}
}

func TestFinalReportKeepsBreakerOpenFallbackEvent(t *testing.T) {
	brief := plannerBriefJSON("Add retry helper", nil)
	judge := `{"summary":"Requirement verified.","findings":[` +
		`{"criterion_id":"c1","status":"met","finding":"check passed","evidence_refs":["c1:unit:1"]}]}`
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(brief)}, {sseContentFrame("fallback executor done")}, {sseContentFrame(judge)}},
		[][]string{},
	)
	if err := os.WriteFile(filepath.Join(f.workspaceDir, "package.json"), []byte(`{"name":"fixture","scripts":{"test":"true"}}`), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}
	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: true, SandboxMode: tools.SandboxModeOff})
	reports := services.NewReportsService(f.env.q, f.env.snapshots)
	f.env.chat.deps.Registry = registry
	f.env.chat.deps.Orchestrator = agent.NewOrchestrator(agent.NewOpenAIClient(), registry)
	f.env.chat.deps.Reports = reports
	f.env.chat.fallbackBreaker.Open(f.execProvider)

	roles := f.verifiedRoles()
	roles["fallback"] = map[string]any{"provider_id": f.plannerProvider, "model_id": "fake-model"}
	sessionID := f.createCodeSession(t, roles)
	rec := f.postChat(t, sessionID, "Add a retry helper", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	review := streamDataEvent(t, events, "data-review")
	if review == nil || review["status"] != services.ReportStatusPassed {
		t.Fatalf("data-review = %+v body=%s", review, rec.Body.String())
	}
	calls, _ := review["fallback_calls"].([]any)
	if len(calls) == 0 {
		t.Fatalf("report lost breaker-open fallback call: %+v", review)
	}
	first, _ := calls[0].(map[string]any)
	if first["reason"] != "breaker_open" || first["skipped"] != false {
		t.Fatalf("fallback call = %+v", first)
	}
	dest, _ := first["destination"].(map[string]any)
	if dest["provider_id"] != f.plannerProvider || dest["model_id"] != "fake-model" {
		t.Fatalf("fallback destination = %+v", dest)
	}
}

func sseToolCallFrame(id, name, args string) string {
	payload := map[string]any{
		"choices": []any{map[string]any{
			"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": id, "type": "function",
				"function": map[string]any{"name": name, "arguments": args},
			}}},
			"finish_reason": "tool_calls",
		}},
	}
	raw, _ := json.Marshal(payload)
	return string(raw)
}

func TestVerifiedCodeTurnCorrectionFixesFailedCheck(t *testing.T) {
	brief := plannerBriefJSON("Fix the missing file", nil)
	notMet := `{"summary":"Missing fix.","findings":[` +
		`{"criterion_id":"c1","status":"not_met","finding":"check failed","evidence_refs":["c1:unit:1"]}]}`
	met := `{"summary":"Fixed.","findings":[` +
		`{"criterion_id":"c1","status":"met","finding":"check passed","evidence_refs":["c1:unit:1"]}]}`
	correctionTool := sseToolCallFrame("call_fix", "write_file", `{"path":"fixed.txt","content":"fixed\n"}`)
	correctionDone := sseContentFrame("fixed the check")
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(brief)}, {sseContentFrame(notMet)}, {sseContentFrame(met)}},
		[][]string{{sseContentFrame("initial executor done")}, {correctionTool}, {correctionDone}},
	)
	if err := os.WriteFile(filepath.Join(f.workspaceDir, "package.json"), []byte(`{"name":"fixture","scripts":{"test":"sh check.sh"}}`), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(f.workspaceDir, "check.sh"), []byte("if [ -f fixed.txt ]; then echo fixed; exit 0; fi\necho missing; exit 1\n"), 0o644); err != nil {
		t.Fatalf("write check.sh: %v", err)
	}
	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: true, SandboxMode: tools.SandboxModeOff})
	reports := services.NewReportsService(f.env.q, f.env.snapshots)
	f.env.chat.deps.Registry = registry
	f.env.chat.deps.Orchestrator = agent.NewOrchestrator(agent.NewOpenAIClient(), registry)
	f.env.chat.deps.Reports = reports

	sessionID := f.createCodeSession(t, f.verifiedRoles())
	rec := f.postChat(t, sessionID, "Fix the missing file", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	review := streamDataEvent(t, events, "data-review")
	if review == nil || review["status"] != services.ReportStatusPassed {
		t.Fatalf("data-review = %+v body=%s", review, rec.Body.String())
	}
	reportID, _ := review["id"].(string)
	report, err := reports.Get(context.Background(), reportID)
	if err != nil {
		t.Fatalf("Get report: %v", err)
	}
	if report.Status != services.ReportStatusPassed || report.Evaluation == nil ||
		report.Evaluation.Verdict != agent.EvaluationVerdictVerified ||
		report.Corrections.Used != 1 || report.Corrections.Remaining != 1 ||
		len(report.Corrections.Events) != 2 ||
		report.Corrections.Events[0].Status != agent.CorrectionStatusDispatched ||
		report.Corrections.Events[1].Status != agent.CorrectionStatusVerified {
		t.Fatalf("report = %+v", report)
	}
	if _, err := os.Stat(filepath.Join(f.workspaceDir, "fixed.txt")); err != nil {
		t.Fatalf("correction did not create fixed.txt: %v", err)
	}
}

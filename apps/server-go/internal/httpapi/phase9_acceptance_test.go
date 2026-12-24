package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func phase9ContentUsage(content string, in, out int) []string {
	return []string{
		sseContentFrame(content),
		fmt.Sprintf(`{"choices":[],"usage":{"prompt_tokens":%d,"completion_tokens":%d}}`, in, out),
	}
}

func phase9ToolUsage(id, name, args string, in, out int) []string {
	return []string{
		sseToolCallFrame(id, name, args),
		fmt.Sprintf(`{"choices":[],"usage":{"prompt_tokens":%d,"completion_tokens":%d}}`, in, out),
	}
}

func TestPhase9AcceptanceCodeTurnFallbackCorrectionReviewAndLesson(t *testing.T) {
	brief := plannerBriefJSON("Fix the missing file", nil)
	notMet := `{"summary":"Missing fix.","findings":[` +
		`{"criterion_id":"c1","status":"not_met","finding":"check failed","evidence_refs":["c1:unit:1"]}]}`
	met := `{"summary":"Fixed.","findings":[` +
		`{"criterion_id":"c1","status":"met","finding":"check passed","evidence_refs":["c1:unit:1"]}]}`
	lesson := `{"useful":true,"root_cause":"The fix file was never written.","proven_fix":"Write fixed.txt before verification.","prevention_rule":"Require the check to cover the missing artifact.","evidence_refs":["c1:unit:1"]}`
	f := newPlannerRouteFixture(t,
		[][]string{
			phase9ContentUsage(brief, 10, 2),                                                             // planner
			phase9ContentUsage("initial executor done", 20, 4),                                           // initial executor via fallback
			phase9ContentUsage(notMet, 11, 3),                                                            // judge 1
			phase9ToolUsage("call_fix", "write_file", `{"path":"fixed.txt","content":"fixed\n"}`, 30, 6), // correction step 1
			phase9ContentUsage("fixed the check", 40, 8),                                                 // correction step 2
			phase9ContentUsage(met, 17, 5),                                                               // judge 2
			phase9ContentUsage(lesson, 12, 4),                                                            // memory lesson
		},
		[][]string{},
	)
	// The executor's primary endpoint is unavailable; the explicit fallback
	// provider (the same opted-in planner provider) serves all executor calls.
	f.execLLM.srv.Close()
	if err := os.WriteFile(filepath.Join(f.workspaceDir, "package.json"), []byte(`{"name":"fixture","scripts":{"test":"sh check.sh"}}`), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(f.workspaceDir, "check.sh"), []byte("if [ -f fixed.txt ]; then echo fixed; exit 0; fi\necho missing; exit 1\n"), 0o644); err != nil {
		t.Fatalf("write check.sh: %v", err)
	}

	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: true, SandboxMode: tools.SandboxModeOff})
	orch := agent.NewOrchestrator(agent.NewOpenAIClient(), registry)
	receiver := agent.NewMemoryLessonReceiver()
	reports := services.NewReportsService(f.env.q, f.env.snapshots)
	reports.ConfigureLessons(services.LessonRuntime{
		Orchestrator: orch, Secrets: f.env.chat.deps.Secrets,
		Providers: f.env.chat.deps.Providers, Receiver: receiver,
	})
	f.env.chat.deps.Registry = registry
	f.env.chat.deps.Orchestrator = orch
	f.env.chat.deps.Reports = reports
	f.env.router = NewRouter(Deps{
		Version: "test", Token: routeTestToken, AllowedHosts: AllowedHostsForPort(testPort),
		Secrets: f.env.chat.deps.Secrets, Providers: f.env.chat.deps.Providers,
		Workspaces: services.NewWorkspaceService(f.env.q, f.env.chat.deps.Secrets),
		Sessions:   services.NewSessionService(f.env.q), Chat: f.env.chat,
		Snapshots: f.env.snapshots, Attachments: f.env.attachments,
		Plans: f.env.chat.deps.Plans, Safety: f.env.chat.deps.Safety, Reports: reports,
	})

	roles := f.verifiedRoles()
	roles["fallback"] = map[string]any{"provider_id": f.plannerProvider, "model_id": "fake-model"}
	roles["memory"] = map[string]any{"provider_id": f.plannerProvider, "model_id": "fake-model"}
	sessionID := f.createCodeSession(t, roles)
	rec := f.postChat(t, sessionID, "Fix the missing file", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	if streamDataEvent(t, events, "data-fallback") == nil {
		t.Fatalf("missing data-fallback event: %s", rec.Body.String())
	}
	if len(streamDataEvents(events, "data-verification")) != 2 || len(streamDataEvents(events, "data-evaluation")) != 2 {
		t.Fatalf("verification/reassessment events missing: %s", rec.Body.String())
	}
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
		report.Evaluation.Verdict != agent.EvaluationVerdictVerified || report.Evaluation.Attempt != 2 ||
		report.Evidence == nil || report.Evidence.Status != agent.VerificationStatusPassed ||
		report.Corrections.Used != 1 || report.Corrections.Remaining != 1 ||
		len(report.Corrections.Events) != 2 ||
		report.Corrections.Events[0].Status != agent.CorrectionStatusDispatched ||
		report.Corrections.Events[1].Status != agent.CorrectionStatusVerified {
		t.Fatalf("verified correction report = %+v", report)
	}
	// Fallback is visible with the unavailable primary and explicit fallback.
	var sawFallback bool
	for _, call := range report.FallbackCalls {
		if call.Source != nil && call.Source.ProviderID == f.execProvider &&
			call.Destination.ProviderID == f.plannerProvider {
			sawFallback = true
		}
	}
	if !sawFallback {
		t.Fatalf("report fallback calls = %+v", report.FallbackCalls)
	}
	// Exact usage: one failed primary + 3 fallback executor calls + 2 judge + planner.
	if report.Usage.InputTokens != 128 || report.Usage.OutputTokens != 28 ||
		report.Usage.CostUSD != nil || len(report.Usage.Calls) != 7 {
		t.Fatalf("report usage = %+v", report.Usage)
	}
	var failedPrimary int
	var memoryBefore int
	for _, call := range report.Usage.Calls {
		if call.Role == agent.ModelRoleMemory {
			memoryBefore++
		}
		if call.Status == agent.ModelCallStatusFailed && call.ProviderID == f.execProvider && call.FallbackOfCallID == "" {
			failedPrimary++
		}
	}
	if memoryBefore != 0 || failedPrimary != 1 {
		t.Fatalf("usage calls = %+v", report.Usage.Calls)
	}
	if data, err := os.ReadFile(filepath.Join(f.workspaceDir, "fixed.txt")); err != nil || string(data) != "fixed\n" {
		t.Fatalf("correction file = %q err=%v", data, err)
	}

	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		f.env.router.ServeHTTP(rec, authedRequest(method, path, body))
		return rec
	}
	if rec := do(http.MethodPost, "/api/v1/reports/"+reportID+"/lesson", `{}`); rec.Code != http.StatusConflict {
		t.Fatalf("lesson before review = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodPost, "/api/v1/reports/"+reportID+"/review", `{"action":"accept","note":"Reviewed"}`); rec.Code != http.StatusOK {
		t.Fatalf("review = %d (%s)", rec.Code, rec.Body.String())
	}
	before, _ := os.ReadFile(filepath.Join(f.workspaceDir, "fixed.txt"))
	rec = do(http.MethodPost, "/api/v1/reports/"+reportID+"/lesson", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("lesson = %d (%s)", rec.Code, rec.Body.String())
	}
	var lessonBody struct {
		Proposal *agent.LessonProposal `json:"proposal"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &lessonBody); err != nil {
		t.Fatalf("decode lesson: %v", err)
	}
	if lessonBody.Proposal == nil || lessonBody.Proposal.ReportID != reportID ||
		lessonBody.Proposal.RootCause != "The fix file was never written." ||
		len(receiver.Proposals()) != 1 {
		t.Fatalf("lesson = %+v receiver=%+v", lessonBody.Proposal, receiver.Proposals())
	}
	after, _ := os.ReadFile(filepath.Join(f.workspaceDir, "fixed.txt"))
	if string(before) != string(after) {
		t.Fatal("review/lesson changed the workspace fix")
	}
	if _, err := os.Stat(filepath.Join(f.workspaceDir, "MEMORY.md")); !os.IsNotExist(err) {
		t.Fatalf("lesson action created MEMORY.md: %v", err)
	}
	// Overall usage includes the memory proposal call under the same parent run.
	summary, err := services.NewUsageService(f.env.q).Summary(context.Background(), "all")
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if summary.Totals.InputTokens != 140 || summary.Totals.OutputTokens != 32 || summary.Totals.CostUSD != nil {
		t.Fatalf("usage totals = %+v", summary.Totals)
	}
	var memoryRole bool
	for _, role := range summary.ByRole {
		if role.Key == agent.ModelRoleMemory && role.InputTokens == 12 && role.OutputTokens == 4 {
			memoryRole = true
		}
	}
	if !memoryRole {
		t.Fatalf("usage by_role missing memory call: %+v", summary.ByRole)
	}
	if calls, err := f.env.q.ListModelCallsByParentRun(context.Background(), report.RunID); err != nil || len(calls) != 8 {
		t.Fatalf("parent model calls = %+v err=%v", calls, err)
	}
}

func TestPhase9AcceptanceRolesOffParity(t *testing.T) {
	llm := newFakeLLM(t, phase9ContentUsage("plain roles-off answer", 7, 3))
	env := newChatTestEnv(t)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, workspaceID, "Say hello")))
	if rec.Code != http.StatusOK {
		t.Fatalf("roles-off chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	for _, typ := range []string{"data-brief", "data-verification", "data-evaluation", "data-correction", "data-review", "data-fallback"} {
		if streamDataEvent(t, events, typ) != nil {
			t.Fatalf("roles-off turn unexpectedly emitted %s: %s", typ, rec.Body.String())
		}
	}
	if !strings.Contains(rec.Body.String(), "plain roles-off answer") {
		t.Fatalf("roles-off output missing: %s", rec.Body.String())
	}
	calls, err := env.q.ListModelCalls(context.Background(), sessionID)
	if err != nil || len(calls) != 1 || calls[0].Role != agent.ModelRoleExecutor ||
		calls[0].Status != agent.ModelCallStatusCompleted || calls[0].InputTokens != 7 || calls[0].OutputTokens != 3 {
		t.Fatalf("roles-off model calls = %+v err=%v", calls, err)
	}
	// No report persisted for roles-off sessions.
	reports, err := env.q.ListReportsBySession(context.Background(), sessionID, 10)
	if err != nil || len(reports) != 0 {
		t.Fatalf("roles-off reports = %+v err=%v", reports, err)
	}
}

func streamDataEvents(events []map[string]any, typ string) []map[string]any {
	var out []map[string]any
	for _, ev := range events {
		if ev["type"] == typ {
			data, _ := ev["data"].(map[string]any)
			out = append(out, data)
		}
	}
	return out
}

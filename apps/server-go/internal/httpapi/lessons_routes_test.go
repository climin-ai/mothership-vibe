package httpapi

import (
	"context"
	"encoding/json"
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

func TestReportLessonActionProposesFromAcceptedPassedReportAndRejectsPendingOrStale(t *testing.T) {
	brief := plannerBriefJSON("Add retry helper", nil)
	judge := `{"summary":"Requirement verified.","findings":[` +
		`{"criterion_id":"c1","status":"met","finding":"check passed","evidence_refs":["c1:unit:1"]}]}`
	lesson := `{"useful":true,"root_cause":"Retry logic skipped the check.","proven_fix":"Run the retry helper before saving.","prevention_rule":"Cover the retry path with a unit check.","evidence_refs":["c1:unit:1"]}`
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(brief)}, {sseContentFrame(judge)}, {sseContentFrame(lesson)}},
		[][]string{{sseContentFrame("executor done")}},
	)
	if err := os.WriteFile(filepath.Join(f.workspaceDir, "package.json"), []byte(`{"name":"fixture","scripts":{"test":"true"}}`), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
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
	roles["memory"] = map[string]any{"provider_id": f.plannerProvider, "model_id": "fake-model"}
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
	reportID, _ := review["id"].(string)
	if reportID == "" {
		t.Fatalf("missing report id: %+v", review)
	}
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		f.env.router.ServeHTTP(rec, authedRequest(method, path, body))
		return rec
	}

	// Pending review rejects before calling Memory.
	rec = do(http.MethodPost, "/api/v1/reports/"+reportID+"/lesson", `{}`)
	if rec.Code != http.StatusConflict || errorCode(t, rec) != CodeConflict {
		t.Fatalf("pending lesson = %d (%s)", rec.Code, rec.Body.String())
	}
	if len(receiver.Proposals()) != 0 || len(f.plannerLLM.requests) != 2 {
		t.Fatalf("pending lesson called Memory: proposals=%d requests=%d", len(receiver.Proposals()), len(f.plannerLLM.requests))
	}

	// Accepting the human review enables the optional Memory proposal.
	rec = do(http.MethodPost, "/api/v1/reports/"+reportID+"/review", `{"action":"accept","note":"Looks right"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("accept = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/v1/reports/"+reportID+"/lesson", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("lesson = %d (%s)", rec.Code, rec.Body.String())
	}
	var body struct {
		Proposal *agent.LessonProposal `json:"proposal"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode lesson: %v", err)
	}
	if body.Proposal == nil || body.Proposal.ReportID != reportID ||
		body.Proposal.SessionID != sessionID || body.Proposal.RunID == "" ||
		body.Proposal.CandidateDigest == "" || body.Proposal.Attempt < 1 ||
		body.Proposal.RootCause != "Retry logic skipped the check." ||
		body.Proposal.ProvenFix != "Run the retry helper before saving." ||
		body.Proposal.PreventionRule != "Cover the retry path with a unit check." ||
		len(body.Proposal.EvidenceRefs) != 1 || body.Proposal.EvidenceRefs[0] != "c1:unit:1" {
		t.Fatalf("lesson proposal = %+v", body.Proposal)
	}
	if received := receiver.Proposals(); len(received) != 1 || received[0].ID != body.Proposal.ID {
		t.Fatalf("in-memory receiver = %+v", received)
	}
	// Proposal only: no MEMORY.md or lesson persistence.
	if _, err := os.Stat(filepath.Join(f.workspaceDir, "MEMORY.md")); !os.IsNotExist(err) {
		t.Fatalf("lesson action created MEMORY.md: %v", err)
	}
	report, err := reports.Get(context.Background(), reportID)
	if err != nil {
		t.Fatalf("Get report: %v", err)
	}
	if report.Review.Status != services.ReviewStatusAccepted || report.Review.Note != "Looks right" {
		t.Fatalf("review changed: %+v", report.Review)
	}
	rawReport, _ := json.Marshal(report)
	if strings.Contains(string(rawReport), "root_cause") || strings.Contains(string(rawReport), body.Proposal.ID) {
		t.Fatalf("lesson proposal was persisted into the report: %s", rawReport)
	}
	// Memory usage is recorded under the real parent turn with the memory role.
	calls, err := f.env.q.ListModelCallsByParentRun(context.Background(), report.RunID)
	if err != nil {
		t.Fatalf("ListModelCallsByParentRun: %v", err)
	}
	foundMemory := false
	for _, call := range calls {
		if call.Role == agent.ModelRoleMemory && call.ModelID == "fake-model" {
			foundMemory = true
		}
	}
	if !foundMemory {
		t.Fatalf("Memory model call not recorded: %+v", calls)
	}

	// A changed candidate invalidates the report and rejects the lesson action.
	if err := os.WriteFile(filepath.Join(f.workspaceDir, "a.txt"), []byte("changed after review\n"), 0o644); err != nil {
		t.Fatalf("edit workspace: %v", err)
	}
	rec = do(http.MethodPost, "/api/v1/reports/"+reportID+"/lesson", `{}`)
	if rec.Code != http.StatusConflict || errorCode(t, rec) != CodeConflict || !strings.Contains(rec.Body.String(), "diff_changed") {
		t.Fatalf("stale lesson = %d (%s)", rec.Code, rec.Body.String())
	}
}

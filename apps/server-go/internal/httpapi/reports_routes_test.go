package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/force"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func TestReportRoutesUnavailableWithoutService(t *testing.T) {
	router := NewRouter(Deps{
		Version: "test", Token: routeTestToken, AllowedHosts: AllowedHostsForPort(testPort),
	})
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/reports/rep_1", ""},
		{http.MethodPost, "/api/v1/reports/rep_1/review", `{"action":"accept"}`},
		{http.MethodPost, "/api/v1/reports/rep_1/lesson", `{}`},
		{http.MethodGet, "/api/v1/sessions/sess_1/reports", ""},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(tc.method, tc.path, tc.body))
		if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != CodeServiceUnavailable {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestReportRoutesListReviewReopenAndStale409(t *testing.T) {
	llm := newForceRouteLLM(t)
	env := newForceRouteEnv(t, llm)
	launched := env.launch(t, jsonBody(map[string]any{
		"workspace_id": "ws_1", "goal": "Report route run", "worker_count": 2,
		"provider_id": "prov_fake", "model_id": "fake-model",
	}))
	env.waitRun(t, launched.ID)

	// POST /force/{id}/report builds (or reopens) the final report.
	rec := env.do(t, http.MethodPost, "/api/v1/force/"+launched.ID+"/report", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST force report = %d (%s)", rec.Code, rec.Body.String())
	}
	var report services.ReportDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if report.Kind != services.ReportKindForce || report.ForceRunID != launched.ID ||
		report.Status != services.ReportStatusPassed || report.CaptainVerdict != "pass" ||
		len(report.ChangedFiles) != 2 || len(report.Criteria) != 0 || report.Usage.InputTokens == 0 ||
		report.Review.Status != services.ReviewStatusPending {
		t.Fatalf("report = %+v", report)
	}
	if !strings.Contains(report.CandidateDiff, "private-1.txt") || !strings.Contains(report.CandidateDiff, "private-2.txt") {
		t.Fatalf("candidate diff missing private files: %q", report.CandidateDiff)
	}
	// Reopening with the same selection returns the same persisted report.
	rec = env.do(t, http.MethodPost, "/api/v1/force/"+launched.ID+"/report", `{"worker_ids":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("reopen force report = %d (%s)", rec.Code, rec.Body.String())
	}
	var reopened services.ReportDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &reopened)
	if reopened.ID != report.ID {
		t.Fatalf("reopen id = %s, want %s", reopened.ID, report.ID)
	}
	// GET /force/{id}/report and GET /reports/{id} return it too.
	for _, path := range []string{"/api/v1/force/" + launched.ID + "/report", "/api/v1/reports/" + report.ID} {
		rec = env.do(t, http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d (%s)", path, rec.Code, rec.Body.String())
		}
	}
	// GET /sessions/{id}/reports lists reports for the coordinator session.
	run := env.rt.Get // keep env.rt used
	_ = run
	detail, err := env.rt.Get(context.Background(), launched.ID)
	if err != nil || detail.CoordinatorSessionID == nil {
		t.Fatalf("Get run: %+v err=%v", detail, err)
	}
	rec = env.do(t, http.MethodGet, "/api/v1/sessions/"+*detail.CoordinatorSessionID+"/reports", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), report.ID) {
		t.Fatalf("list session reports = %d (%s)", rec.Code, rec.Body.String())
	}

	// Accept records review state only; private branch files are still not in
	// the main tree and HEAD/status are untouched.
	headBefore := forceRouteGit(t, env.repo, "rev-parse", "HEAD")
	statusBefore := forceRouteGit(t, env.repo, "status", "--porcelain")
	rec = env.do(t, http.MethodPost, "/api/v1/reports/"+report.ID+"/review", `{"action":"accept","note":"Ship review approved"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("review accept = %d (%s)", rec.Code, rec.Body.String())
	}
	var accepted services.ReportDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &accepted)
	if accepted.Review.Status != services.ReviewStatusAccepted || accepted.Review.Note != "Ship review approved" {
		t.Fatalf("accepted = %+v", accepted.Review)
	}
	if forceRouteGit(t, env.repo, "rev-parse", "HEAD") != headBefore ||
		forceRouteGit(t, env.repo, "status", "--porcelain") != statusBefore {
		t.Fatal("acceptance changed the workspace or HEAD")
	}
	for _, path := range []string{"private-1.txt", "private-2.txt"} {
		if _, err := os.Stat(filepath.Join(env.repo, path)); !os.IsNotExist(err) {
			t.Fatalf("acceptance applied %s", path)
		}
	}
	// Invalid review body/action errors.
	if rec = env.do(t, http.MethodPost, "/api/v1/reports/"+report.ID+"/review", `{"action":"ship"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid review action = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec = env.do(t, http.MethodGet, "/api/v1/reports/rep_missing", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing report = %d (%s)", rec.Code, rec.Body.String())
	}

	// A changed selection creates a new report and invalidates the old verdict.
	detail, _ = env.rt.Get(context.Background(), launched.ID)
	var private1 force.MemberDTO
	for _, member := range detail.Members {
		if member.Name == "private-1" {
			private1 = member
		}
	}
	rec = env.do(t, http.MethodPost, "/api/v1/force/"+launched.ID+"/report", jsonBody(map[string]any{
		"worker_ids": []string{private1.ID},
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("selection report = %d (%s)", rec.Code, rec.Body.String())
	}
	var subset services.ReportDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &subset)
	if subset.ID == report.ID || len(subset.ChangedFiles) != 1 || subset.ChangedFiles[0] != "private-1.txt" {
		t.Fatalf("subset report = %+v", subset)
	}
	rec = env.do(t, http.MethodPost, "/api/v1/reports/"+report.ID+"/review", `{"action":"request_changes","note":"late"}`)
	if rec.Code != http.StatusConflict || errorCode(t, rec) != CodeConflict ||
		!strings.Contains(rec.Body.String(), "selection_changed") {
		t.Fatalf("stale selection review = %d (%s)", rec.Code, rec.Body.String())
	}

	// A changed branch diff invalidates the subset report and rejects accept.
	wt := t.TempDir()
	if private1.WorktreePath != nil && strings.TrimSpace(*private1.WorktreePath) != "" {
		wt = *private1.WorktreePath
	}
	if err := os.WriteFile(filepath.Join(wt, "private-1.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatalf("write branch file: %v", err)
	}
	forceRouteGit(t, wt, "add", "-A")
	forceRouteGit(t, wt, "commit", "-q", "-m", "branch change")
	rec = env.do(t, http.MethodPost, "/api/v1/reports/"+subset.ID+"/review", `{"action":"accept"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "diff_changed") {
		t.Fatalf("stale diff review = %d (%s)", rec.Code, rec.Body.String())
	}
}

func forceRouteGit(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestChatRolesTurnEmitsAndPersistsFinalReport(t *testing.T) {
	brief := plannerBriefJSON("Add retry helper", nil)
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(brief)}},
		[][]string{{sseContentFrame("executor done")}},
	)
	// Surface the report service on ChatDeps and the router for this turn.
	reports := services.NewReportsService(f.env.q, services.NewSnapshotService(f.env.q))
	chat := NewChatHandler(ChatDeps{
		Queries: f.env.q, Secrets: f.env.chat.deps.Secrets, Providers: services.NewProviderService(f.env.q, f.env.chat.deps.Secrets, nil),
		Orchestrator: f.env.chat.deps.Orchestrator, Registry: f.env.chat.deps.Registry,
		Approvals: f.env.chat.deps.Approvals, Policy: f.env.chat.deps.Policy,
		Snapshots: f.env.snapshots, Attachments: f.env.attachments, Sessions: services.NewSessionService(f.env.q),
		Plans: f.env.chat.deps.Plans, Safety: f.env.chat.deps.Safety, Reports: reports,
	})
	// Reuse the same router by wrapping the chat handler? Build a fresh router
	// with the same dependencies is simpler than mutating internals.
	router := NewRouter(Deps{
		Version: "test", Token: routeTestToken, AllowedHosts: AllowedHostsForPort(testPort),
		Secrets: f.env.chat.deps.Secrets, Providers: services.NewProviderService(f.env.q, f.env.chat.deps.Secrets, nil),
		Workspaces: services.NewWorkspaceService(f.env.q, f.env.chat.deps.Secrets),
		Sessions:   services.NewSessionService(f.env.q), Chat: chat,
		Snapshots: f.env.snapshots, Attachments: f.env.attachments,
		Plans: f.env.chat.deps.Plans, Safety: f.env.chat.deps.Safety, Reports: reports,
	})
	f.env.router = router
	sessionID := f.createCodeSession(t, f.orchestratorRoles())
	rec := f.postChat(t, sessionID, "Add a retry helper", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	reviewEv := streamDataEvent(t, events, "data-review")
	if reviewEv == nil {
		t.Fatalf("missing data-review event: %s", rec.Body.String())
	}
	if reviewEv["status"] != services.ReportStatusIncomplete || reviewEv["verdict_valid"] != true {
		t.Fatalf("data-review = %+v", reviewEv)
	}
	reportID, _ := reviewEv["id"].(string)
	if reportID == "" {
		t.Fatalf("data-review missing id: %+v", reviewEv)
	}
	// The report is persisted and reopened after a fresh service.
	reopened, err := services.NewReportsService(f.env.q, services.NewSnapshotService(f.env.q)).Get(context.Background(), reportID)
	if err != nil || reopened.ID != reportID || len(reopened.Criteria) != 1 ||
		reopened.Review.Status != services.ReviewStatusPending {
		t.Fatalf("reopened report = %+v err=%v", reopened, err)
	}
	// The marker part persisted in history for reload.
	stored, _, err := f.env.q.ListMessages(context.Background(), sessionID, db.ListParams{Limit: 200})
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	foundMarker := false
	for _, m := range stored {
		if m.PartsJSON != nil && strings.Contains(*m.PartsJSON, `"type":"data-review"`) && strings.Contains(*m.PartsJSON, reportID) {
			foundMarker = true
		}
	}
	if !foundMarker {
		t.Fatal("data-review marker was not persisted")
	}
}

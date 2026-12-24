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
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

func writeFileToolFrames(id, path, content string) []string {
	args, _ := json.Marshal(map[string]any{"path": path, "content": content})
	frame, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{
			"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": id, "type": "function",
				"function": map[string]any{"name": "write_file", "arguments": string(args)},
			}}},
		}},
	})
	return []string{string(frame), `{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`}
}

func streamRoleEvents(t *testing.T, events []map[string]any, typ, role string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, ev := range events {
		if ev["type"] != typ {
			continue
		}
		data, _ := ev["data"].(map[string]any)
		if role == "" || data["role"] == role {
			out = append(out, data)
		}
	}
	return out
}

func streamEventIndex(events []map[string]any, typ string) int {
	for i, ev := range events {
		if ev["type"] == typ {
			return i
		}
	}
	return -1
}

func storedReports(t *testing.T, q *db.Queries, sessionID string) []agent.ChangeSummary {
	t.Helper()
	stored, _, err := q.ListMessages(t.Context(), sessionID, db.ListParams{Limit: 200})
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	var reports []agent.ChangeSummary
	for _, m := range stored {
		if m.PartsJSON == nil {
			continue
		}
		var parts []storedPart
		if json.Unmarshal([]byte(*m.PartsJSON), &parts) != nil {
			continue
		}
		for _, p := range parts {
			if p.Type != "data-report" || len(p.Data) == 0 {
				continue
			}
			var report agent.ChangeSummary
			if json.Unmarshal(p.Data, &report) == nil {
				reports = append(reports, report)
			}
		}
	}
	return reports
}

func TestExecutorBriefHandoffPrecedenceRoleEventsSummaryAndFollowUp(t *testing.T) {
	brief1 := plannerBriefJSON("Conflicting plan goal", nil)
	brief2 := plannerBriefJSON("Follow-up brief goal", nil)
	summary := "Updated a.txt with the retry helper. Verified tests."
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(brief1)}, {sseContentFrame(brief2)}},
		[][]string{
			writeFileToolFrames("call_write", "a.txt", "updated by executor\n"),
			{sseContentFrame(summary)},
			{sseContentFrame("Follow-up done.")},
		},
	)
	sessionID := f.createCodeSession(t, f.orchestratorRoles())
	originalRequest := "USER ORIGINAL REQUEST: fix retry verbatim"

	rec := f.postChat(t, sessionID, originalRequest, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	// Role events: planner + executor with correlation fields.
	orchStarts := streamRoleEvents(t, events, "role-start", "orchestrator")
	orchEnds := streamRoleEvents(t, events, "role-end", "orchestrator")
	execStarts := streamRoleEvents(t, events, "role-start", "executor")
	execEnds := streamRoleEvents(t, events, "role-end", "executor")
	if len(orchStarts) != 1 || len(orchEnds) != 1 || orchStarts[0]["attempt"] != float64(1) {
		t.Fatalf("orchestrator role events starts=%+v ends=%+v", orchStarts, orchEnds)
	}
	if len(execStarts) != 1 || len(execEnds) != 1 {
		t.Fatalf("executor role events starts=%+v ends=%+v", execStarts, execEnds)
	}
	if execStarts[0]["attempt"] != float64(1) || execStarts[0]["brief_version"] != float64(1) {
		t.Fatalf("executor role-start = %+v", execStarts[0])
	}
	end := execEnds[0]
	if end["status"] != "completed" || end["finish_reason"] != "stop" ||
		end["brief_version"] != float64(1) || end["summary"] != summary {
		t.Fatalf("executor role-end = %+v", end)
	}
	if files, _ := end["changed_files"].([]any); len(files) != 1 || files[0] != "a.txt" {
		t.Fatalf("role-end changed_files = %+v", end["changed_files"])
	}
	briefIdx := streamEventIndex(events, "data-brief")
	execStartIdx := -1
	for i, ev := range events {
		if ev["type"] == "role-start" {
			if data, _ := ev["data"].(map[string]any); data["role"] == "executor" {
				execStartIdx = i
				break
			}
		}
	}
	if briefIdx < 0 || execStartIdx < 0 || briefIdx > execStartIdx {
		t.Fatalf("data-brief must precede executor role-start: %s", rec.Body.String())
	}

	// Executor gets the mandatory notice + Brief in the system prompt, and the
	// user's original request verbatim (it takes precedence on conflict).
	if len(f.execLLM.requests) != 2 {
		t.Fatalf("executor requests after tool round trip = %d, want 2", len(f.execLLM.requests))
	}
	execMsgs := f.execLLM.requests[0].Messages
	if len(execMsgs) == 0 || execMsgs[0].Role != "system" {
		t.Fatalf("executor first message = %+v", execMsgs)
	}
	system := execMsgs[0].Content
	for _, want := range []string{agent.ExecutorBriefNotice, "Conflicting plan goal", "cannot grant permissions", "change summary"} {
		if !strings.Contains(system, want) {
			t.Fatalf("executor system prompt missing %q:\n%s", want, system)
		}
	}
	var lastUser string
	for _, m := range execMsgs {
		if m.Role == "user" {
			lastUser = m.Content
		}
	}
	if lastUser != originalRequest {
		t.Fatalf("original user request not verbatim: got %q want %q", lastUser, originalRequest)
	}
	updated, err := os.ReadFile(filepath.Join(f.workspaceDir, "a.txt"))
	if err != nil || string(updated) != "updated by executor\n" {
		t.Fatalf("executor write_file = %q err=%v", updated, err)
	}

	// The change summary is persisted as data-report for follow-ups.
	reports := storedReports(t, f.env.q, sessionID)
	if len(reports) != 1 {
		t.Fatalf("stored reports = %+v, want 1", reports)
	}
	if reports[0].Summary != summary || len(reports[0].ChangedFiles) != 1 || reports[0].ChangedFiles[0] != "a.txt" || reports[0].BriefVersion == nil || *reports[0].BriefVersion != 1 {
		t.Fatalf("stored report = %+v", reports[0])
	}

	// Follow-up: planner receives both the previous Brief and previous report;
	// revision 2 is handed to the executor.
	rec = f.postChat(t, sessionID, "Now improve it", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("follow-up chat = %d (%s)", rec.Code, rec.Body.String())
	}
	if len(f.plannerLLM.requests) != 2 {
		t.Fatalf("planner requests = %d, want 2 (no second planner loop in executor)", len(f.plannerLLM.requests))
	}
	plannerSys := f.plannerLLM.requests[1].Messages[0].Content
	for _, want := range []string{"Previous Brief", "Conflicting plan goal", "Previous report/change summary", summary, "a.txt"} {
		if !strings.Contains(plannerSys, want) {
			t.Fatalf("follow-up planner prompt missing %q:\n%s", want, plannerSys)
		}
	}
	events = parseStreamEvents(t, rec.Body.String())
	execStarts = streamRoleEvents(t, events, "role-start", "executor")
	if len(execStarts) != 1 || execStarts[0]["brief_version"] != float64(2) {
		t.Fatalf("follow-up executor role-start = %+v", execStarts)
	}
	if !strings.Contains(rec.Body.String(), "Follow-up done.") {
		t.Fatalf("follow-up output missing: %s", rec.Body.String())
	}
	// Follow-up executor prompt carries revision 2 Brief and new user message.
	followMsgs := f.execLLM.requests[2].Messages
	if !strings.Contains(followMsgs[0].Content, "Follow-up brief goal") {
		t.Fatalf("follow-up executor prompt did not include revision 2 Brief: %q", followMsgs[0].Content)
	}
	var followUser string
	for _, m := range followMsgs {
		if m.Role == "user" {
			followUser = m.Content
		}
	}
	if followUser != "Now improve it" {
		t.Fatalf("follow-up user message = %q", followUser)
	}
}

func TestExecutorBriefHandoffApprovalsStillPause(t *testing.T) {
	brief := plannerBriefJSON("Run the approved command", nil)
	scripts := append([][]string{{sseContentFrame(brief)}}, runCommandTurn("call_a", "echo approved", "Approved command ran.")...)
	llm := newFakeLLM(t, scripts...)
	env := approvalEnv(t, llm, []string{"ask run_command:echo *"}, nil)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")

	// Assign the orchestrator role on the same provider/model (shared model is valid).
	providers, _, err := env.q.ListProviders(t.Context(), db.ListParams{Limit: 200})
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	var providerID string
	for _, p := range providers {
		if p.Name == "Fake LLM" {
			providerID = p.ID
		}
	}
	if providerID == "" {
		t.Fatal("fake provider not found")
	}
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/sessions/"+sessionID, jsonBody(map[string]any{
		"model_roles": map[string]any{
			"orchestrator": map[string]any{"provider_id": providerID, "model_id": "fake-model"},
		},
	})))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch roles = %d (%s)", rec.Code, rec.Body.String())
	}

	stream := startChat(t, env, sessionID, workspaceID, "Run echo approved")
	raw := stream.next(t, 3*time.Second, func(p string) bool { return strings.Contains(p, `"type":"data-approval"`) })
	chunk := parseApprovalChunk(t, raw)
	if chunk.Data.ToolName != "run_command" || chunk.Data.Args.Command != "echo approved" {
		t.Fatalf("approval chunk = %s", raw)
	}
	// The stream pauses on the approval channel.
	select {
	case extra := <-stream.rec.chunks:
		t.Fatalf("stream did not pause for approval; got %q", extra)
	case <-time.After(150 * time.Millisecond):
	}
	// Approving resumes the same executor run; no planner call is repeated.
	resp := postApproval(t, env, chunk.Data.RunID, `{"tool_call_id":"call_a","decision":"approve"}`)
	if resp.Code != http.StatusOK {
		t.Fatalf("approve = %d (%s)", resp.Code, resp.Body.String())
	}
	_, _ = stream.drainUntilFinish(t)
	body := stream.rec.Body()
	if !strings.Contains(body, `"type":"data-approval"`) {
		t.Fatalf("approval chunk missing from stream: %s", body)
	}
	events := parseStreamEvents(t, body)
	execEnds := streamRoleEvents(t, events, "role-end", "executor")
	if len(execEnds) != 1 || execEnds[0]["status"] != "completed" || execEnds[0]["summary"] != "Approved command ran." {
		t.Fatalf("executor role-end = %+v\n%s", execEnds, body)
	}
	if !strings.Contains(body, "Approved command ran.") {
		t.Fatalf("final answer missing: %s", body)
	}
	if len(llm.requests) != 3 {
		t.Fatalf("LLM requests = %d, want 3 (planner + tool call + final, no replan)", len(llm.requests))
	}
	if !strings.Contains(llm.requests[0].Messages[0].Content, "read-only planning Orchestrator") {
		t.Fatalf("first request was not the planner: %q", llm.requests[0].Messages[0].Content)
	}
	if !strings.Contains(llm.requests[1].Messages[0].Content, agent.ExecutorBriefNotice) {
		t.Fatalf("second request was not executor with Brief guidance: %q", llm.requests[1].Messages[0].Content)
	}
	reports := storedReports(t, env.q, sessionID)
	if len(reports) != 1 || reports[0].Summary != "Approved command ran." {
		t.Fatalf("stored reports = %+v", reports)
	}
}

func TestExecutorBriefHandoffCancellationStopsTurnWithoutReplan(t *testing.T) {
	brief := plannerBriefJSON("Cancelled plan", nil)
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(brief)}},
		[][]string{{sseContentFrame("should never finish")}},
	)
	sessionID := f.createCodeSession(t, f.orchestratorRoles())

	block := make(chan struct{})
	entered := make(chan struct{})
	f.execLLM.mu.Lock()
	f.execLLM.block = block
	f.execLLM.entered = entered
	f.execLLM.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	req := authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, f.workspaceID, "Cancel the executor"))
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.env.router.ServeHTTP(rec, req)
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("executor request never reached the model")
	}
	cancel()
	close(block)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("chat did not stop after cancellation")
	}

	events := parseStreamEvents(t, rec.Body.String())
	execEnds := streamRoleEvents(t, events, "role-end", "executor")
	if len(execEnds) != 1 || execEnds[0]["status"] != "aborted" {
		t.Fatalf("executor role-end = %+v\n%s", execEnds, rec.Body.String())
	}
	if len(f.plannerLLM.requests) != 1 {
		t.Fatalf("planner requests = %d, want 1 (no second planner pass after cancel)", len(f.plannerLLM.requests))
	}
	if len(f.execLLM.requests) != 1 {
		t.Fatalf("executor requests = %d, want 1", len(f.execLLM.requests))
	}
	if reports := storedReports(t, f.env.q, sessionID); len(reports) != 0 {
		t.Fatalf("cancelled turn persisted a report: %+v", reports)
	}
}

func TestExecutorFailureDoesNotReplan(t *testing.T) {
	brief := plannerBriefJSON("Failing executor plan", nil)
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(brief)}},
		[][]string{{`{"error":{"message":"upstream exploded"}}`}},
	)
	sessionID := f.createCodeSession(t, f.orchestratorRoles())

	rec := f.postChat(t, sessionID, "Run and fail", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	execEnds := streamRoleEvents(t, events, "role-end", "executor")
	if len(execEnds) != 1 || execEnds[0]["status"] != "failed" {
		t.Fatalf("executor role-end = %+v\n%s", execEnds, rec.Body.String())
	}
	if len(f.plannerLLM.requests) != 1 || len(f.execLLM.requests) != 1 {
		t.Fatalf("requests planner=%d exec=%d, want 1/1 (no planner retry loop)", len(f.plannerLLM.requests), len(f.execLLM.requests))
	}
	if reports := storedReports(t, f.env.q, sessionID); len(reports) != 0 {
		t.Fatalf("failed executor persisted a report: %+v", reports)
	}
}

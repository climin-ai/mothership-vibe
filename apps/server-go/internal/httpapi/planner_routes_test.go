package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

type plannerRouteFixture struct {
	env             *chatTestEnv
	plannerLLM      *fakeLLM
	execLLM         *fakeLLM
	plannerProvider string
	execProvider    string
	workspaceID     string
	workspaceDir    string
}

func sseContentFrame(content string) string {
	payload, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{
			"delta":         map[string]any{"content": content},
			"finish_reason": "stop",
		}},
	})
	return string(payload)
}

func plannerBriefJSON(goal string, questions []string) string {
	if questions == nil {
		questions = []string{}
	}
	body := map[string]any{
		"version": 1,
		"goal":    goal,
		"context": map[string]any{
			"files": []any{
				map[string]any{"path": "a.txt", "why": "main file"},
				map[string]any{"path": ".env", "why": "protected path"},
			},
			"notes": "keep it small",
		},
		"steps": []any{map[string]any{
			"id": "s1", "title": "Do the work", "detail": "change a.txt",
			"files": []any{"a.txt", ".env"}, "done_when": "test passes",
		}},
		"constraints": []any{"Do not change the public API"},
		"acceptance":  []any{"Requirement works"},
		"criteria": []any{map[string]any{
			"id": "c1", "step_id": "s1", "kind": "unit", "required": true,
			"expected": "Requirement works", "evidence": "unit test",
		}},
		"risks":     []any{map[string]any{"level": "low", "note": "small"}},
		"questions": questions,
	}
	raw, _ := json.Marshal(body)
	return string(raw)
}

func newPlannerRouteFixture(t *testing.T, plannerScripts, execScripts [][]string) *plannerRouteFixture {
	t.Helper()
	plannerLLM := newFakeLLM(t, plannerScripts...)
	execLLM := newFakeLLM(t, execScripts...)
	env := newChatTestEnv(t)

	createProvider := func(name, slug, baseURL, key string) string {
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/providers", jsonBody(map[string]any{
			"name": name, "slug": slug, "base_url": baseURL, "api_key": key, "default_model": "fake-model",
		})))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create provider %s = %d (%s)", slug, rec.Code, rec.Body.String())
		}
		var prov services.ProviderDTO
		_ = json.Unmarshal(rec.Body.Bytes(), &prov)
		return prov.ID
	}
	plannerProvider := createProvider("Planner LLM", "planner-llm", plannerLLM.baseURL(), "plan-key")
	execProvider := createProvider("Executor LLM", "executor-llm", execLLM.baseURL(), "exec-key")

	dir := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello world\n"), 0o644); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": dir})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create workspace = %d (%s)", rec.Code, rec.Body.String())
	}
	var ws services.WorkspaceDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &ws)

	return &plannerRouteFixture{
		env: env, plannerLLM: plannerLLM, execLLM: execLLM,
		plannerProvider: plannerProvider, execProvider: execProvider,
		workspaceID: ws.ID, workspaceDir: dir,
	}
}

func (f *plannerRouteFixture) createCodeSession(t *testing.T, roles map[string]any) string {
	t.Helper()
	body := map[string]any{
		"workspace_id": f.workspaceID, "kind": "code",
		"provider_id": f.execProvider, "model_id": "fake-model",
	}
	if roles != nil {
		body["model_roles"] = roles
	}
	rec := httptest.NewRecorder()
	f.env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create code session = %d (%s)", rec.Code, rec.Body.String())
	}
	var sess services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)
	return sess.ID
}

func (f *plannerRouteFixture) orchestratorRoles() map[string]any {
	return map[string]any{
		"orchestrator": map[string]any{"provider_id": f.plannerProvider, "model_id": "fake-model"},
	}
}

func (f *plannerRouteFixture) verifiedRoles() map[string]any {
	return map[string]any{
		"orchestrator": map[string]any{"provider_id": f.plannerProvider, "model_id": "fake-model"},
		"verifier":     map[string]any{"provider_id": f.plannerProvider, "model_id": "fake-model"},
		"judge":        map[string]any{"provider_id": f.plannerProvider, "model_id": "fake-model"},
	}
}

func (f *plannerRouteFixture) postChat(t *testing.T, sessionID, text string, extra map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body := map[string]any{
		"session_id":   sessionID,
		"workspace_id": f.workspaceID,
		"messages": []map[string]any{{
			"id": "u1", "role": "user", "parts": []map[string]any{{"type": "text", "text": text}},
		}},
	}
	for k, v := range extra {
		body[k] = v
	}
	rec := httptest.NewRecorder()
	f.env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", jsonBody(body)))
	return rec
}

func parseStreamEvents(t *testing.T, body string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		out = append(out, ev)
	}
	return out
}

func streamDataEvent(t *testing.T, events []map[string]any, typ string) map[string]any {
	t.Helper()
	var found map[string]any
	for _, ev := range events {
		if ev["type"] == typ {
			data, _ := ev["data"].(map[string]any)
			found = data
		}
	}
	return found
}

func streamFinishReason(events []map[string]any) string {
	for _, ev := range events {
		if ev["type"] == "finish" {
			reason, _ := ev["finishReason"].(string)
			return reason
		}
	}
	return ""
}

func TestPlannerProducesValidatedBriefThenExecutes(t *testing.T) {
	brief := plannerBriefJSON("Add retry helper", nil)
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(brief)}},
		[][]string{{sseContentFrame("executor done")}},
	)
	sessionID := f.createCodeSession(t, f.verifiedRoles())

	rec := f.postChat(t, sessionID, "Add a retry helper", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	briefEv := streamDataEvent(t, events, "data-brief")
	if briefEv == nil || briefEv["status"] != "ready" || briefEv["evaluation_available"] != true {
		t.Fatalf("data-brief = %+v", briefEv)
	}
	briefObj, _ := briefEv["brief"].(map[string]any)
	if briefObj["goal"] != "Add retry helper" || briefObj["version"] != float64(1) {
		t.Fatalf("brief payload = %+v", briefObj)
	}
	// Protected context/step paths are dropped by validation.
	contextObj, _ := briefObj["context"].(map[string]any)
	files, _ := contextObj["files"].([]any)
	if len(files) != 1 || files[0].(map[string]any)["path"] != "a.txt" {
		t.Fatalf("context files = %+v", files)
	}
	steps, _ := briefObj["steps"].([]any)
	stepFiles, _ := steps[0].(map[string]any)["files"].([]any)
	if len(stepFiles) != 1 || stepFiles[0] != "a.txt" {
		t.Fatalf("step files = %+v", stepFiles)
	}
	if !strings.Contains(rec.Body.String(), "executor done") {
		t.Fatalf("executor output missing: %s", rec.Body.String())
	}
	if streamFinishReason(events) != "stop" {
		t.Fatalf("finish reason = %q", streamFinishReason(events))
	}
	if len(f.plannerLLM.requests) != 1 || len(f.execLLM.requests) != 1 {
		t.Fatalf("requests planner=%d exec=%d, want 1/1", len(f.plannerLLM.requests), len(f.execLLM.requests))
	}
	// The planner is advertised only the read-only workspace tools.
	var gotTools []string
	for _, tool := range f.plannerLLM.requests[0].Tools {
		gotTools = append(gotTools, tool.Function.Name)
	}
	if strings.Join(gotTools, ",") != "list_files,read_file,search_code,git_diff" {
		t.Fatalf("planner tools = %v", gotTools)
	}
	// Planner system prompt includes the JSON-only Brief contract; executor
	// keeps the original request in MR-3 (handoff arrives in MR-4).
	plannerSys := f.plannerLLM.requests[0].Messages[0].Content
	if !strings.Contains(plannerSys, "ONE JSON object") || !strings.Contains(plannerSys, "16 KiB") {
		t.Fatalf("planner system prompt missing contract: %q", plannerSys)
	}
}

func TestPlannerQuestionsPauseAndFollowUpUsesPreviousBrief(t *testing.T) {
	first := plannerBriefJSON("Add feature", []string{"Which file should change?"})
	second := plannerBriefJSON("Add feature to a.txt", nil)
	f := newPlannerRouteFixture(t,
		[][]string{
			{sseContentFrame(first)},
			{sseContentFrame(second)},
		},
		[][]string{{sseContentFrame("implemented after answer")}},
	)
	sessionID := f.createCodeSession(t, f.orchestratorRoles())

	rec := f.postChat(t, sessionID, "Add a feature", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("questions chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	briefEv := streamDataEvent(t, events, "data-brief")
	if briefEv == nil || briefEv["status"] != "questions" || briefEv["evaluation_available"] != false {
		t.Fatalf("questions data-brief = %+v", briefEv)
	}
	questions := briefEv["brief"].(map[string]any)["questions"].([]any)
	if len(questions) != 1 || questions[0] != "Which file should change?" {
		t.Fatalf("questions = %+v", questions)
	}
	if streamFinishReason(events) != "questions" {
		t.Fatalf("finish reason = %q, want questions", streamFinishReason(events))
	}
	if len(f.execLLM.requests) != 0 {
		t.Fatalf("executor must not run while questions are open: %d", len(f.execLLM.requests))
	}
	// The data-brief event is persisted for reload and follow-up context.
	stored, _, err := f.env.q.ListMessages(t.Context(), sessionID, db.ListParams{Limit: 200})
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	foundMarker := false
	for _, m := range stored {
		if m.PartsJSON != nil && strings.Contains(*m.PartsJSON, `"data-brief"`) &&
			strings.Contains(*m.PartsJSON, "Which file should change?") {
			foundMarker = true
		}
	}
	if !foundMarker {
		t.Fatal("data-brief marker not persisted")
	}

	// The answer is a follow-up: the planner gets the previous Brief and
	// creates revision 2, then execution proceeds.
	rec = f.postChat(t, sessionID, "Use a.txt", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("follow-up chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events = parseStreamEvents(t, rec.Body.String())
	briefEv = streamDataEvent(t, events, "data-brief")
	if briefEv == nil || briefEv["status"] != "ready" {
		t.Fatalf("follow-up data-brief = %+v", briefEv)
	}
	briefObj := briefEv["brief"].(map[string]any)
	if briefObj["version"] != float64(2) || briefObj["goal"] != "Add feature to a.txt" {
		t.Fatalf("follow-up brief = %+v", briefObj)
	}
	if !strings.Contains(rec.Body.String(), "implemented after answer") {
		t.Fatalf("executor output missing: %s", rec.Body.String())
	}
	if len(f.plannerLLM.requests) != 2 || len(f.execLLM.requests) != 1 {
		t.Fatalf("requests planner=%d exec=%d, want 2/1", len(f.plannerLLM.requests), len(f.execLLM.requests))
	}
	followUpContext := false
	for _, m := range f.plannerLLM.requests[1].Messages {
		if strings.Contains(m.Content, "Previous Brief") && strings.Contains(m.Content, "Which file should change?") {
			followUpContext = true
		}
	}
	if !followUpContext {
		t.Fatal("follow-up planner request did not include previous Brief context")
	}
}

func TestPlannerBriefReviewPausesAndValidation(t *testing.T) {
	first := plannerBriefJSON("Reviewed goal", nil)
	second := plannerBriefJSON("Reviewed goal confirmed", nil)
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(first)}, {sseContentFrame(second)}},
		[][]string{{sseContentFrame("executed after review")}},
	)
	sessionID := f.createCodeSession(t, f.orchestratorRoles())

	rec := f.postChat(t, sessionID, "Plan and review this", map[string]any{"brief_review": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("review chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	briefEv := streamDataEvent(t, events, "data-brief")
	if briefEv == nil || briefEv["status"] != "review" {
		t.Fatalf("review data-brief = %+v", briefEv)
	}
	if streamFinishReason(events) != "review" || len(f.execLLM.requests) != 0 {
		t.Fatalf("review pause finish=%q exec=%d", streamFinishReason(events), len(f.execLLM.requests))
	}

	// Confirming on the next turn (without brief_review) re-plans as revision 2
	// and proceeds to execution.
	rec = f.postChat(t, sessionID, "Looks good, proceed", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events = parseStreamEvents(t, rec.Body.String())
	briefEv = streamDataEvent(t, events, "data-brief")
	if briefEv == nil || briefEv["brief"].(map[string]any)["version"] != float64(2) {
		t.Fatalf("confirmed data-brief = %+v", briefEv)
	}
	if len(f.execLLM.requests) != 1 || streamFinishReason(events) != "stop" {
		t.Fatalf("confirmed exec=%d finish=%q", len(f.execLLM.requests), streamFinishReason(events))
	}

	// brief_review is Code-only: Chat and Vibe reject it with 422.
	for _, kind := range []string{"chat", "vibe"} {
		body := map[string]any{"kind": kind, "provider_id": f.execProvider}
		if kind == "vibe" {
			body["workspace_id"] = f.workspaceID
		}
		createRec := httptest.NewRecorder()
		f.env.router.ServeHTTP(createRec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(body)))
		if createRec.Code != http.StatusCreated {
			t.Fatalf("create %s = %d (%s)", kind, createRec.Code, createRec.Body.String())
		}
		var sess services.SessionDTO
		_ = json.Unmarshal(createRec.Body.Bytes(), &sess)
		chatBody := map[string]any{
			"session_id":   sess.ID,
			"brief_review": true,
			"messages": []map[string]any{{
				"id": "u1", "role": "user", "parts": []map[string]any{{"type": "text", "text": "hi"}},
			}},
		}
		if kind == "vibe" {
			chatBody["workspace_id"] = f.workspaceID
		}
		rec := httptest.NewRecorder()
		f.env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", jsonBody(chatBody)))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s brief_review = %d (%s), want 422", kind, rec.Code, rec.Body.String())
		}
	}
}

func TestPlannerDirectBypassIsOneTurn(t *testing.T) {
	brief := plannerBriefJSON("Planned second turn", nil)
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(brief)}},
		[][]string{{sseContentFrame("direct one")}, {sseContentFrame("planned two")}},
	)
	sessionID := f.createCodeSession(t, f.orchestratorRoles())

	rec := f.postChat(t, sessionID, "Do it directly", map[string]any{"skip_planner": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("direct chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	if streamDataEvent(t, events, "data-brief") != nil {
		t.Fatalf("bypass turn emitted data-brief: %s", rec.Body.String())
	}
	if len(f.plannerLLM.requests) != 0 || len(f.execLLM.requests) != 1 {
		t.Fatalf("/direct requests planner=%d exec=%d, want 0/1", len(f.plannerLLM.requests), len(f.execLLM.requests))
	}
	if !strings.Contains(rec.Body.String(), "direct one") {
		t.Fatalf("direct output missing: %s", rec.Body.String())
	}

	rec = f.postChat(t, sessionID, "Now plan it", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("next chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events = parseStreamEvents(t, rec.Body.String())
	if streamDataEvent(t, events, "data-brief") == nil {
		t.Fatalf("next turn should plan again: %s", rec.Body.String())
	}
	if len(f.plannerLLM.requests) != 1 || len(f.execLLM.requests) != 2 {
		t.Fatalf("next turn requests planner=%d exec=%d, want 1/2", len(f.plannerLLM.requests), len(f.execLLM.requests))
	}
}

func TestPlannerFormatRepair(t *testing.T) {
	invalid := `{"version":1,"goal":"Bad","permissions":{"mode":"full_disk"}}`
	valid := plannerBriefJSON("Repaired goal", nil)
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(invalid)}, {sseContentFrame(valid)}},
		[][]string{{sseContentFrame("done after repair")}},
	)
	sessionID := f.createCodeSession(t, f.orchestratorRoles())

	rec := f.postChat(t, sessionID, "Repair this", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	briefEv := streamDataEvent(t, events, "data-brief")
	if briefEv == nil || briefEv["status"] != "ready" || briefEv["brief"].(map[string]any)["goal"] != "Repaired goal" {
		t.Fatalf("repaired data-brief = %+v", briefEv)
	}
	if len(f.plannerLLM.requests) != 2 || len(f.execLLM.requests) != 1 {
		t.Fatalf("repair requests planner=%d exec=%d, want 2/1", len(f.plannerLLM.requests), len(f.execLLM.requests))
	}
	repairPrompt := ""
	for _, m := range f.plannerLLM.requests[1].Messages {
		if strings.Contains(m.Content, "previous planning Brief output was invalid") {
			repairPrompt = m.Content
		}
	}
	if !strings.Contains(repairPrompt, "unknown field") || !strings.Contains(repairPrompt, "permissions") {
		t.Fatalf("repair prompt did not explain unknown field: %q", repairPrompt)
	}
	if !strings.Contains(rec.Body.String(), "done after repair") {
		t.Fatalf("executor output missing: %s", rec.Body.String())
	}
}

func TestPlannerInvalidAfterRepairUsesRawPromptFallback(t *testing.T) {
	// Second invalid response exceeds the 20-step limit.
	steps := make([]any, 0, 21)
	for i := 0; i < 21; i++ {
		steps = append(steps, map[string]any{"id": fmt.Sprintf("s%d", i), "title": "step"})
	}
	tooManySteps, _ := json.Marshal(map[string]any{
		"version": 1, "goal": "Too many steps", "steps": steps,
	})
	invalid1 := `{"version":1,"goal":"Bad","tools":["run_command"]}`
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(string(tooManySteps))}, {sseContentFrame(invalid1)}},
		[][]string{{sseContentFrame("raw execution done")}},
	)
	sessionID := f.createCodeSession(t, f.orchestratorRoles())

	rec := f.postChat(t, sessionID, "Fall back to raw prompt", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	briefEv := streamDataEvent(t, events, "data-brief")
	if briefEv == nil || briefEv["status"] != "raw_prompt" || briefEv["evaluation_available"] != false || briefEv["brief"] != nil {
		t.Fatalf("raw-prompt data-brief = %+v", briefEv)
	}
	message, _ := briefEv["message"].(string)
	if !strings.Contains(strings.ToLower(message), "evaluation is unavailable") || !strings.Contains(strings.ToLower(message), "original request") {
		t.Fatalf("raw-prompt disclosure message = %q", message)
	}
	if len(f.plannerLLM.requests) != 2 || len(f.execLLM.requests) != 1 {
		t.Fatalf("raw fallback requests planner=%d exec=%d, want 2/1", len(f.plannerLLM.requests), len(f.execLLM.requests))
	}
	if !strings.Contains(rec.Body.String(), "raw execution done") {
		t.Fatalf("raw execution output missing: %s", rec.Body.String())
	}
	repairPrompt := ""
	for _, m := range f.plannerLLM.requests[1].Messages {
		if strings.Contains(m.Content, "previous planning Brief output was invalid") {
			repairPrompt = m.Content
		}
	}
	if !strings.Contains(repairPrompt, "20") {
		t.Fatalf("repair prompt did not mention step limit: %q", repairPrompt)
	}
}

func TestPlannerIsReadOnlyAndCannotChangePermissions(t *testing.T) {
	toolCallFrames := []string{}
	for _, call := range []struct {
		id   string
		name string
		args map[string]any
	}{
		{"call_write", "write_file", map[string]any{"path": "created.txt", "content": "pwned"}},
		{"call_shell", "run_command", map[string]any{"command": "touch shell.txt"}},
	} {
		args, _ := json.Marshal(call.args)
		frame, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{
				"delta": map[string]any{"tool_calls": []any{map[string]any{
					"index": 0, "id": call.id, "type": "function",
					"function": map[string]any{"name": call.name, "arguments": string(args)},
				}}},
			}},
		})
		toolCallFrames = append(toolCallFrames, string(frame), `{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
	}
	// The planner first tries mutating tools (must be denied), then returns a
	// valid Brief containing a protected path (must be dropped).
	f := newPlannerRouteFixture(t,
		[][]string{
			{toolCallFrames[0], toolCallFrames[1]},
			{toolCallFrames[2], toolCallFrames[3]},
			{sseContentFrame(plannerBriefJSON("Read-only plan", nil))},
		},
		[][]string{{sseContentFrame("executed safely")}},
	)
	sessionID := f.createCodeSession(t, f.orchestratorRoles())

	rec := f.postChat(t, sessionID, "Check read-only planning", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	briefEv := streamDataEvent(t, events, "data-brief")
	if briefEv == nil || briefEv["status"] != "ready" {
		t.Fatalf("data-brief = %+v", briefEv)
	}
	for _, forbidden := range []string{"created.txt", "shell.txt"} {
		if _, err := os.Stat(filepath.Join(f.workspaceDir, forbidden)); !os.IsNotExist(err) {
			t.Fatalf("planner mutated workspace: %s exists (err=%v)", forbidden, err)
		}
	}
	// The planner saw blocked tool results and then produced the Brief.
	if len(f.plannerLLM.requests) != 3 {
		t.Fatalf("planner requests = %d, want 3 (two denied tool turns + Brief)", len(f.plannerLLM.requests))
	}
	sawDenied := false
	for _, m := range f.plannerLLM.requests[2].Messages {
		if m.Role == "tool" && strings.Contains(m.Content, "blocked (read_only)") {
			sawDenied = true
		}
	}
	if !sawDenied {
		t.Fatal("planner did not receive blocked read_only tool results")
	}
}

func TestPlannerHonorsSixTurnLimit(t *testing.T) {
	readFrames := []string{}
	for i := 0; i < 10; i++ {
		frame, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{
				"delta": map[string]any{"tool_calls": []any{map[string]any{
					"index": 0, "id": fmt.Sprintf("call_%d", i), "type": "function",
					"function": map[string]any{"name": "read_file", "arguments": `{"path":"a.txt"}`},
				}}},
			}},
		})
		readFrames = append(readFrames, string(frame), `{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
	}
	// The planner keeps calling a tool forever: the initial run stops after 6
	// turns, the single repair call is turn 7 and produces no JSON, so the
	// turn discloses raw-prompt fallback and executes normally.
	scripts := make([][]string, 0, 8)
	for i := 0; i < 8; i++ {
		scripts = append(scripts, readFrames)
	}
	f := newPlannerRouteFixture(t, scripts, [][]string{{sseContentFrame("raw after six turns")}})
	sessionID := f.createCodeSession(t, f.orchestratorRoles())

	rec := f.postChat(t, sessionID, "Keep reading forever", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	briefEv := streamDataEvent(t, events, "data-brief")
	if briefEv == nil || briefEv["status"] != "raw_prompt" {
		t.Fatalf("six-turn data-brief = %+v", briefEv)
	}
	if len(f.plannerLLM.requests) != 7 {
		t.Fatalf("planner requests = %d, want 7 (6 initial turns + 1 repair)", len(f.plannerLLM.requests))
	}
	if len(f.execLLM.requests) != 1 {
		t.Fatalf("exec requests = %d, want 1", len(f.execLLM.requests))
	}
}

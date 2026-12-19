package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// webFetchTurn returns fake LLM frames for a chat turn that calls web_fetch on
// a loopback URL (refused by the SSRF guard without any network access) and
// then answers.
func webFetchTurn(id, url, finalText string) [][]string {
	args, _ := json.Marshal(map[string]string{"url": url})
	toolArgs, _ := json.Marshal(string(args))
	return [][]string{
		{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"` + id + `","type":"function","function":{"name":"web_fetch","arguments":` + string(toolArgs) + `}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
		},
		{
			`{"choices":[{"delta":{"content":"` + finalText + `"}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
		},
	}
}

func TestChatModeAdvertisesOnlyWebFetch(t *testing.T) {
	scripts := webFetchTurn("call_wf", "http://localhost/secret", "Chat reply: I could not fetch that URL.")
	llm := newFakeLLM(t, scripts...)
	env := newChatTestEnv(t)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "chat")
	if workspaceID != "" {
		t.Fatalf("chat session must not have a workspace, got %q", workspaceID)
	}
	ctx := context.Background()

	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, "", "Summarize this repo")))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat status = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"type":"tool-input-available"`, `"toolName":"web_fetch"`, `"blocked":"sandbox_violation"`, "Chat reply: I could not fetch that URL."} {
		if !strings.Contains(body, want) {
			t.Errorf("stream missing %q\n%s", want, body)
		}
	}

	// The provider was advertised exactly one tool: web_fetch.
	llm.mu.Lock()
	reqs := llm.requests
	llm.mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(reqs))
	}
	for i, req := range reqs {
		if len(req.Tools) != 1 || req.Tools[0].Function.Name != "web_fetch" {
			t.Fatalf("request %d tools = %+v, want only web_fetch", i, req.Tools)
		}
	}
	// The chat system prompt carries no workspace or permission data.
	if len(reqs[0].Messages) == 0 || reqs[0].Messages[0].Role != "system" {
		t.Fatalf("request 0 missing system prompt: %+v", reqs[0].Messages)
	}
	system := reqs[0].Messages[0].Content
	for _, want := range []string{"Mode: Chat", "no repository workspace", "web_fetch"} {
		if !strings.Contains(system, want) {
			t.Errorf("chat system prompt missing %q:\n%s", want, system)
		}
	}
	for _, unwanted := range []string{"Workspace path", "Workspace name", "Git branch", "Permission mode", "Work only inside the workspace folder"} {
		if strings.Contains(system, unwanted) {
			t.Errorf("chat system prompt leaked %q:\n%s", unwanted, system)
		}
	}

	// Persistence: tool call recorded as web_fetch; no turn snapshot for chat.
	msgs, _, err := env.q.ListMessages(ctx, sessionID, db.ListParams{Limit: 50})
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	var runID string
	for _, m := range msgs {
		if m.RunID != nil {
			runID = *m.RunID
		}
	}
	if runID == "" {
		t.Fatal("no run id on assistant messages")
	}
	tcs, err := env.q.ListToolCalls(ctx, runID)
	if err != nil || len(tcs) != 1 || tcs[0].ToolName != "web_fetch" {
		t.Fatalf("tool calls = %+v (err=%v)", tcs, err)
	}
	if tcs[0].Status != "blocked" || tcs[0].ApprovalStatus != "not_required" {
		t.Fatalf("web_fetch row = %+v, want blocked/not_required", tcs[0])
	}
	snaps, err := env.q.ListTurnSnapshots(ctx, sessionID)
	if err != nil {
		t.Fatalf("ListTurnSnapshots: %v", err)
	}
	if len(snaps) != 0 {
		t.Fatalf("chat session captured turn snapshots: %+v", snaps)
	}
}

func TestChatModeCodingToolsAreRefused(t *testing.T) {
	// The model tries to call coding tools it was never offered.
	scripts := [][]string{
		{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_read","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"README.md\"}"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_write","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"x.txt\",\"content\":\"x\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
		},
		{
			`{"choices":[{"delta":{"content":"I cannot access local files in Chat Mode."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
		},
	}
	llm := newFakeLLM(t, scripts...)
	env := newChatTestEnv(t)
	sessionID, _ := env.setupSession(t, llm.baseURL(), "chat")
	ctx := context.Background()

	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, "", "Read README.md")))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat status = %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "I cannot access local files in Chat Mode.") {
		t.Fatalf("stream missing final reply:\n%s", rec.Body.String())
	}
	llm.mu.Lock()
	tools := llm.requests[0].Tools
	llm.mu.Unlock()
	if len(tools) != 1 || tools[0].Function.Name != "web_fetch" {
		t.Fatalf("advertised tools = %+v, want only web_fetch", tools)
	}
	// Even if called, coding tools have no workspace to act on: both fail and
	// never succeed (nothing read or written).
	msgs, _, _ := env.q.ListMessages(ctx, sessionID, db.ListParams{Limit: 50})
	var runID string
	for _, m := range msgs {
		if m.RunID != nil {
			runID = *m.RunID
		}
	}
	tcs, err := env.q.ListToolCalls(ctx, runID)
	if err != nil || len(tcs) != 2 {
		t.Fatalf("tool calls = %+v (err=%v)", tcs, err)
	}
	for _, tc := range tcs {
		if tc.Status == "success" {
			t.Errorf("coding tool %s succeeded in Chat Mode: %+v", tc.ToolName, tc)
		}
	}
}

func TestChatModeFiveStepLimit(t *testing.T) {
	// Every step requests web_fetch again (distinct URLs so the doom-loop
	// prompt does not fire); the loop must stop after 5 steps.
	makeStep := func(i int) []string {
		args, _ := json.Marshal(map[string]string{"url": fmt.Sprintf("http://localhost/step-%d", i)})
		toolArgs, _ := json.Marshal(string(args))
		return []string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_loop_` + fmt.Sprint(i) + `","type":"function","function":{"name":"web_fetch","arguments":` + string(toolArgs) + `}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2}}`,
		}
	}
	llm := newFakeLLM(t, makeStep(1), makeStep(2), makeStep(3), makeStep(4), makeStep(5), makeStep(6))
	env := newChatTestEnv(t)
	sessionID, _ := env.setupSession(t, llm.baseURL(), "chat")
	ctx := context.Background()

	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, "", "Loop forever")))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat status = %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"finishReason":"max_steps"`) {
		t.Fatalf("stream should finish with max_steps:\n%s", rec.Body.String())
	}
	llm.mu.Lock()
	requestCount := len(llm.requests)
	llm.mu.Unlock()
	if requestCount != agent.ChatMaxSteps {
		t.Fatalf("provider requests = %d, want ChatMaxSteps=%d", requestCount, agent.ChatMaxSteps)
	}
	if agent.ChatMaxSteps != 5 {
		t.Fatalf("ChatMaxSteps = %d, want 5", agent.ChatMaxSteps)
	}
	msgs, _, _ := env.q.ListMessages(ctx, sessionID, db.ListParams{Limit: 50})
	var runID string
	for _, m := range msgs {
		if m.RunID != nil {
			runID = *m.RunID
		}
	}
	tcs, err := env.q.ListToolCalls(ctx, runID)
	if err != nil || len(tcs) != agent.ChatMaxSteps {
		t.Fatalf("tool calls = %d, want %d (err=%v)", len(tcs), agent.ChatMaxSteps, err)
	}
	run, err := env.q.GetRun(ctx, runID)
	if err != nil || run.Status != "completed" {
		t.Fatalf("run = %+v (err=%v)", run, err)
	}
}

func TestChatModeIgnoresPermissionAndRejectsWorkspaceOrMode(t *testing.T) {
	llm := newFakeLLM(t, webFetchTurn("call_wf", "http://localhost/", "Chat done.")...)
	env := newChatTestEnv(t)
	sessionID, _ := env.setupSession(t, llm.baseURL(), "chat")

	// A stored full_disk permission and a full_disk request must not prompt:
	// chat turns always evaluate as read_only, and web_fetch is read-only.
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/sessions/"+sessionID, jsonBody(map[string]any{"permission_mode": "full_disk"})))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch permission = %d (%s)", rec.Code, rec.Body.String())
	}
	body := map[string]any{
		"session_id":      sessionID,
		"mode":            "chat",
		"permission_mode": "full_disk",
		"messages":        []map[string]any{{"id": "u1", "role": "user", "parts": []map[string]any{{"type": "text", "text": "hi"}}}},
	}
	raw, _ := json.Marshal(body)
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", string(raw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat with full_disk = %d (%s)", rec.Code, rec.Body.String())
	}
	stream := rec.Body.String()
	if strings.Contains(stream, `"type":"data-approval"`) {
		t.Fatalf("chat turn asked for approval:\n%s", stream)
	}
	if !strings.Contains(stream, "Chat done.") {
		t.Fatalf("chat turn did not finish:\n%s", stream)
	}

	// A chat session rejects a workspace target and non-chat modes.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, "ws_1", "hi")))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), CodeValidationError) {
		t.Fatalf("chat with workspace_id = %d (%s), want 400", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", jsonBody(map[string]any{
		"session_id": sessionID,
		"mode":       "build",
		"messages":   []map[string]any{{"id": "u1", "role": "user", "parts": []map[string]any{{"type": "text", "text": "hi"}}}},
	})))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), CodeValidationError) {
		t.Fatalf("chat with mode build = %d (%s), want 400", rec.Code, rec.Body.String())
	}
}

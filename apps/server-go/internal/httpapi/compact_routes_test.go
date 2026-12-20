package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func compactSummaryScript(summary string) []string {
	return []string{
		`{"choices":[{"delta":{"content":` + mustJSON(summary) + `}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":900,"completion_tokens":100,"prompt_tokens_details":{"cached_tokens":40}}}`,
	}
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func TestCompactCreatesContinuationSession(t *testing.T) {
	env := newChatTestEnv(t)
	llm := newFakeLLM(t,
		compactSummaryScript("## Summary\n- added retry helper"),
		[]string{
			`{"choices":[{"delta":{"content":"Continuing."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":300,"completion_tokens":10}}`,
		},
	)
	sessionID, _ := env.setupSession(t, llm.baseURL(), "chat")
	ctx := context.Background()

	// Transcript: an old turn with a bulky read_file output, then two recent
	// turns (the tool output must be pruned before the summary call).
	big := strings.Repeat("L", 5000)
	toolParts, _ := json.Marshal([]storedPart{{
		Type: "tool-read_file", ToolCallID: "c_old", State: "output-available",
		Input:  json.RawMessage(`{"path":"a.txt"}`),
		Output: json.RawMessage(mustJSON(map[string]any{"ok": true, "output": big})),
	}})
	toolPartsJSON := string(toolParts)
	userParts, _ := json.Marshal([]uiPart{{Type: "text", Text: "Read a.txt"}})
	userPartsJSON := string(userParts)
	seed := []db.Message{
		{ID: "m1", SessionID: sessionID, Role: "user", Content: "Read a.txt", PartsJSON: &userPartsJSON, CreatedAt: "2026-12-19T10:00:00.000Z"},
		{ID: "m2", SessionID: sessionID, Role: "assistant", Content: "", PartsJSON: &toolPartsJSON, CreatedAt: "2026-12-19T10:00:01.000Z"},
		{ID: "m3", SessionID: sessionID, Role: "assistant", Content: "Read it.", CreatedAt: "2026-12-19T10:00:02.000Z"},
		{ID: "m4", SessionID: sessionID, Role: "user", Content: "Second turn", CreatedAt: "2026-12-19T10:00:03.000Z"},
		{ID: "m5", SessionID: sessionID, Role: "assistant", Content: "Done.", CreatedAt: "2026-12-19T10:00:04.000Z"},
	}
	for i := range seed {
		if err := env.q.InsertMessage(ctx, &seed[i]); err != nil {
			t.Fatalf("insert %s: %v", seed[i].ID, err)
		}
	}

	// --- Compact -------------------------------------------------------------
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sessionID+"/compact", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("compact = %d (%s)", rec.Code, rec.Body.String())
	}
	var resp struct {
		SessionID             string              `json:"session_id"`
		ContinuationSessionID string              `json:"continuation_session_id"`
		SummaryMessageID      string              `json:"summary_message_id"`
		TokensUsed            int                 `json:"tokens_used"`
		Session               services.SessionDTO `json:"session"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode compact response: %v", err)
	}
	if resp.SessionID != sessionID {
		t.Fatalf("session_id = %q, want %q", resp.SessionID, sessionID)
	}
	if resp.ContinuationSessionID == "" || resp.ContinuationSessionID == sessionID {
		t.Fatalf("continuation_session_id = %q", resp.ContinuationSessionID)
	}
	if resp.SummaryMessageID == "" {
		t.Fatal("summary_message_id is empty")
	}
	if resp.TokensUsed != 1000 {
		t.Fatalf("tokens_used = %d, want 1000", resp.TokensUsed)
	}
	cont := resp.Session
	if cont.ID != resp.ContinuationSessionID || cont.ParentSessionID == nil || *cont.ParentSessionID != sessionID {
		t.Fatalf("continuation session = %+v", cont)
	}
	if cont.Kind != "chat" || cont.Mode != "chat" || cont.ModelID != "fake-model" || cont.Title != "New chat (continued)" {
		t.Fatalf("continuation session fields = %+v", cont)
	}
	if cont.TotalTokens != 0 || cont.CompactedAt != nil {
		t.Fatalf("continuation totals/compacted_at = %+v", cont)
	}

	// --- Parent session state -------------------------------------------------
	parent, err := env.q.GetSession(ctx, sessionID)
	if err != nil {
		t.Fatalf("get parent: %v", err)
	}
	if parent.CompactedAt == nil {
		t.Fatal("parent compacted_at not set")
	}
	if parent.TotalTokens != 1000 {
		t.Fatalf("parent total_tokens = %d, want 1000 (sum of runs)", parent.TotalTokens)
	}

	// --- Continuation summary message ------------------------------------------
	msgs, _, err := env.q.ListMessages(ctx, resp.ContinuationSessionID, db.ListParams{})
	if err != nil {
		t.Fatalf("list continuation messages: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("continuation messages = %d, want 1", len(msgs))
	}
	summary := msgs[0]
	if summary.Role != "user" || summary.ID != resp.SummaryMessageID {
		t.Fatalf("summary message = %+v", summary)
	}
	if !strings.HasPrefix(summary.Content, agent.CompactSummaryPrefix) ||
		!strings.Contains(summary.Content, "## Summary\n- added retry helper") {
		t.Fatalf("summary content = %q", summary.Content)
	}
	if summary.PartsJSON == nil || !strings.Contains(*summary.PartsJSON, `"type":"text"`) {
		t.Fatalf("summary parts_json = %v", summary.PartsJSON)
	}

	// --- Summarizer request: pruned transcript, no tools ------------------------
	if len(llm.requests) != 1 {
		t.Fatalf("provider requests = %d, want 1 (the compact summary call)", len(llm.requests))
	}
	compactReq := llm.requests[0]
	if len(compactReq.Tools) != 0 {
		t.Fatalf("compact call advertised tools: %+v", compactReq.Tools)
	}
	if len(compactReq.Messages) != 2 || compactReq.Messages[0].Role != "system" ||
		compactReq.Messages[0].Content != agent.CompactSystemPrompt {
		t.Fatalf("compact request messages = %+v", compactReq.Messages)
	}
	transcript := compactReq.Messages[1].Content
	if !strings.Contains(transcript, "### User\nRead a.txt") || !strings.Contains(transcript, "Second turn") {
		t.Fatalf("transcript missing user messages: %q", transcript)
	}
	if strings.Contains(transcript, big) {
		t.Fatal("bulky old tool output reached the summarizer unpruned")
	}
	if !strings.Contains(transcript, "[pruned: read_file output (5000 chars) removed from context") {
		t.Fatalf("pruned tombstone missing from transcript: %q", transcript)
	}

	// --- Telemetry matches runs ------------------------------------------------
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/runs", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("runs = %d (%s)", rec.Code, rec.Body.String())
	}
	var runsResp struct {
		Items []services.RunDTO `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &runsResp)
	if len(runsResp.Items) != 1 {
		t.Fatalf("parent runs = %d, want 1 (the compact run)", len(runsResp.Items))
	}
	run := runsResp.Items[0]
	if run.Status != "completed" || run.ModelID != "fake-model" ||
		run.InputTokens != 900 || run.OutputTokens != 100 || run.CacheReadTokens != 40 {
		t.Fatalf("compact run = %+v", run)
	}
	if run.ContextTokens == nil || *run.ContextTokens != 1000 {
		t.Fatalf("run context_tokens = %v, want 1000", run.ContextTokens)
	}
	if run.ContextLimit == nil || *run.ContextLimit != 128000 {
		t.Fatalf("run context_limit = %v, want 128000", run.ContextLimit)
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID, ""))
	var parentDTO services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &parentDTO)
	if parentDTO.TotalTokens != run.InputTokens+run.OutputTokens {
		t.Fatalf("session total_tokens %d != runs input+output %d", parentDTO.TotalTokens, run.InputTokens+run.OutputTokens)
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+resp.ContinuationSessionID+"/runs", ""))
	var contRuns struct {
		Items []services.RunDTO `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &contRuns)
	if len(contRuns.Items) != 0 {
		t.Fatalf("continuation runs = %d, want 0", len(contRuns.Items))
	}

	// --- The continuation's next chat turn sees the summary --------------------
	chatBody := jsonBody(map[string]any{
		"session_id": resp.ContinuationSessionID,
		"messages": []map[string]any{{
			"id": "u1", "role": "user",
			"parts": []map[string]any{{"type": "text", "text": "Continue please"}},
		}},
	})
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat on continuation = %d (%s)", rec.Code, rec.Body.String())
	}
	if len(llm.requests) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(llm.requests))
	}
	followUp := llm.requests[1].Messages
	// system prompt + summary user message + the new user message.
	if len(followUp) != 3 {
		t.Fatalf("follow-up history = %d messages: %+v", len(followUp), followUp)
	}
	if followUp[0].Role != "system" {
		t.Fatalf("first follow-up message role = %q", followUp[0].Role)
	}
	if followUp[1].Role != "user" || !strings.HasPrefix(followUp[1].Content, agent.CompactSummaryPrefix) {
		t.Fatalf("summary not replayed as history: %+v", followUp[1])
	}
	if followUp[2].Role != "user" || followUp[2].Content != "Continue please" {
		t.Fatalf("new user message = %+v", followUp[2])
	}
	// The continuation's own run was recorded on the continuation only.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+resp.ContinuationSessionID+"/runs", ""))
	_ = json.Unmarshal(rec.Body.Bytes(), &contRuns)
	if len(contRuns.Items) != 1 || contRuns.Items[0].Status != "completed" {
		t.Fatalf("continuation runs after chat = %+v", contRuns.Items)
	}
}

func TestCompactValidationAndErrors(t *testing.T) {
	env := newChatTestEnv(t)
	llm := newFakeLLM(t, compactSummaryScript("summary"))
	sessionID, _ := env.setupSession(t, llm.baseURL(), "chat")
	ctx := context.Background()

	// 401 without token.
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, loopbackRequest(http.MethodPost, "/api/v1/sessions/"+sessionID+"/compact"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated compact = %d, want 401", rec.Code)
	}

	// 404 unknown session.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/sess_missing/compact", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session = %d, want 404 (%s)", rec.Code, rec.Body.String())
	}

	// 400 malformed body.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sessionID+"/compact", "{not json"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body = %d, want 400", rec.Code)
	}

	// 400 empty session (no messages yet).
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sessionID+"/compact", "{}"))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "no messages") {
		t.Fatalf("empty session = %d (%s), want 400 no messages", rec.Code, rec.Body.String())
	}

	// Seed one message so the remaining cases reach provider resolution.
	if err := env.q.InsertMessage(ctx, &db.Message{
		ID: "m1", SessionID: sessionID, Role: "user", Content: "hello", CreatedAt: "2026-12-19T10:00:00.000Z",
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// 404 unknown provider override.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sessionID+"/compact",
		jsonBody(map[string]any{"provider_id": "prov_missing"})))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown provider = %d, want 404 (%s)", rec.Code, rec.Body.String())
	}

	// 422 provider without an API key (built-in prov_climin).
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(map[string]any{
		"kind": "chat", "provider_id": "prov_climin",
	})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create prov_climin session = %d (%s)", rec.Code, rec.Body.String())
	}
	var noKeySession services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &noKeySession)
	_ = env.q.InsertMessage(ctx, &db.Message{
		ID: "m2", SessionID: noKeySession.ID, Role: "user", Content: "hello", CreatedAt: "2026-12-19T10:00:00.000Z",
	})
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+noKeySession.ID+"/compact", ""))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "no API key") {
		t.Fatalf("no-key provider = %d (%s), want 422", rec.Code, rec.Body.String())
	}

	// 409 while a run is active for the session.
	env.chat.mu.Lock()
	env.chat.active[sessionID] = true
	env.chat.mu.Unlock()
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sessionID+"/compact", ""))
	env.chat.mu.Lock()
	delete(env.chat.active, sessionID)
	env.chat.mu.Unlock()
	if rec.Code != http.StatusConflict {
		t.Fatalf("active run = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
	if len(llm.requests) != 0 {
		t.Fatalf("rejected compactions called the provider %d times", len(llm.requests))
	}
}

func TestCompactProviderUnreachable(t *testing.T) {
	env := newChatTestEnv(t)
	// A provider whose base URL refuses connections (port 1 on loopback).
	sessionID, _ := env.setupSession(t, "http://127.0.0.1:1/v1", "chat")
	ctx := context.Background()
	if err := env.q.InsertMessage(ctx, &db.Message{
		ID: "m1", SessionID: sessionID, Role: "user", Content: "hello", CreatedAt: "2026-12-19T10:00:00.000Z",
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	// The retry backoff is 250+500+1000 ms on the default client.
	start := time.Now()
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sessionID+"/compact", ""))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unreachable provider = %d (%s), want 503", rec.Code, rec.Body.String())
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("compact took too long: %v", time.Since(start))
	}
	// No continuation was created and the parent is not marked compacted.
	parent, _ := env.q.GetSession(ctx, sessionID)
	if parent.CompactedAt != nil {
		t.Fatal("failed compact marked the parent compacted")
	}
	sessions, _, _ := env.q.ListSessions(ctx, db.ListParams{}, db.SessionFilter{Kind: "chat"})
	if len(sessions) != 1 {
		t.Fatalf("sessions after failed compact = %d, want 1 (no continuation)", len(sessions))
	}
	// The failed summarization run is recorded on the parent.
	runs, _, _ := env.q.ListRuns(ctx, sessionID, db.ListParams{})
	if len(runs) != 1 || runs[0].Status != "failed" || runs[0].ErrorCode == nil {
		t.Fatalf("failed compact runs = %+v", runs)
	}
}

func TestCompactForceSessionRejected(t *testing.T) {
	env := newChatTestEnv(t)
	llm := newFakeLLM(t, compactSummaryScript("summary"))
	_, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	ctx := context.Background()
	if err := env.q.CreateForceRun(ctx, &db.ForceRun{ID: "fr_1", WorkspaceID: workspaceID, Title: "Force", Goal: "goal"}); err != nil {
		t.Fatalf("create force run: %v", err)
	}
	forceRunID, forceRole := "fr_1", "coordinator"
	force := &db.Session{
		ID: "sess_force1", WorkspaceID: &workspaceID, Kind: "force", Title: "Force",
		ForceRunID: &forceRunID, ForceRole: &forceRole,
		ModelID: "fake-model", Mode: "force", PermissionMode: "folder_jail",
	}
	if err := env.q.CreateSession(ctx, force); err != nil {
		t.Fatalf("create force session: %v", err)
	}
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+force.ID+"/compact", ""))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("force session compact = %d (%s), want 400", rec.Code, rec.Body.String())
	}
}

func TestContinuationTitle(t *testing.T) {
	if got := continuationTitle("Fix retry logic"); got != "Fix retry logic (continued)" {
		t.Fatalf("title = %q", got)
	}
	long := strings.Repeat("é", 130)
	got := continuationTitle(long)
	if n := len([]rune(got)); n != 120 {
		t.Fatalf("long title runes = %d, want 120", n)
	}
	if !strings.HasSuffix(got, " (continued)") {
		t.Fatalf("long title = %q", got)
	}
	if got := continuationTitle("   "); got != "Session (continued)" {
		t.Fatalf("blank title = %q", got)
	}
}

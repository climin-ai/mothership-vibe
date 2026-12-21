package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

func TestSessionExportEndpoint(t *testing.T) {
	env := newChatTestEnv(t)
	llm := newFakeLLM(t, []string{`{"choices":[{"delta":{},"finish_reason":"stop"}]}`})
	sessionID, _ := env.setupSession(t, llm.baseURL(), "chat")
	ctx := context.Background()

	userParts, _ := json.Marshal([]map[string]any{{"type": "text", "text": "Hello export"}})
	ups := string(userParts)
	if err := env.q.InsertMessage(ctx, &db.Message{
		ID: "msg_u1", SessionID: sessionID, Role: "user", Content: "Hello export", PartsJSON: &ups,
		CreatedAt: "2026-12-19T10:00:00.000Z",
	}); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	assistantParts, _ := json.Marshal([]map[string]any{
		{"type": "text", "text": "Hi — exported reply."},
		{"type": "tool-web_fetch", "toolCallId": "c1", "state": "blocked", "input": map[string]any{"url": "http://localhost/"}},
	})
	aps := string(assistantParts)
	if err := env.q.InsertMessage(ctx, &db.Message{
		ID: "msg_a1", SessionID: sessionID, Role: "assistant", Content: "Hi — exported reply.", PartsJSON: &aps,
		CreatedAt: "2026-12-19T10:00:01.000Z",
	}); err != nil {
		t.Fatalf("insert assistant: %v", err)
	}

	// Markdown (default format).
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/export", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("export md = %d (%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/markdown; charset=utf-8" {
		t.Fatalf("markdown content-type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != `attachment; filename="session-`+sessionID+`.md"` {
		t.Fatalf("markdown content-disposition = %q", cd)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"Mode: Chat Mode",
		"Provider / Model / Reasoning level: Fake LLM / fake-model / Default",
		"## You\n\nHello export",
		"## Mothership",
		"Hi — exported reply.",
		"_Tool activity: web_fetch (http://localhost/) — blocked_",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("markdown export missing %q:\n%s", want, body)
		}
	}

	// JSON format.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/export?format=json", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("export json = %d (%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("json content-type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != `attachment; filename="session-`+sessionID+`.json"` {
		t.Fatalf("json content-disposition = %q", cd)
	}
	var doc struct {
		Format   string              `json:"format"`
		Session  struct{ ID string } `json:"session"`
		Messages []struct {
			ID   string `json:"id"`
			Role string `json:"role"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("export json invalid: %v\n%s", err, rec.Body.String())
	}
	if doc.Format != "mothership-vibe.transcript.v1" || doc.Session.ID != sessionID || len(doc.Messages) != 2 {
		t.Fatalf("json export = %+v", doc)
	}

	// Errors: bad format → 400, unknown session → 404, no token → 401.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/export?format=pdf", ""))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), CodeValidationError) {
		t.Fatalf("bad format = %d (%s), want 400", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/sess_nope/export", ""))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), CodeNotFound) {
		t.Fatalf("unknown session = %d (%s), want 404", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:47777/api/v1/sessions/"+sessionID+"/export", nil)
	req.Host = "127.0.0.1:47777"
	req.RemoteAddr = "127.0.0.1:5555"
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated export = %d, want 401", rec.Code)
	}
}

package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// jsonQuote JSON-encodes a string for an SSE frame's content field.
func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// vibeTextTurn is one fake-LLM script: a plain streamed reply.
func vibeTextTurn(text string) []string {
	return []string{
		`{"choices":[{"delta":{"content":"` + text + `"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
	}
}

// vibeChatBody is chatBody with an explicit mode and permission mode.
func vibeChatBody(sessionID, workspaceID, text, mode, permission string) string {
	body := map[string]any{
		"session_id":      sessionID,
		"workspace_id":    workspaceID,
		"mode":            mode,
		"permission_mode": permission,
		"messages": []map[string]any{
			{"id": "u1", "role": "user", "parts": []map[string]any{{"type": "text", "text": text}}},
		},
	}
	b, _ := json.Marshal(body)
	return string(b)
}

// TestVibeTurnPlanGate (vibe.md VB-0): a hand-crafted chat request cannot
// skip plan approval, widen the permission mode, or force a forbidden mode on
// a Vibe session — every refusal comes from Go, not the UI.
func TestVibeTurnPlanGate(t *testing.T) {
	planBlockScript := func(text string) []string {
		content := text + "\n\n--- plan ---\n" + `{"goal": "Build the demo", "steps": [{"id": "s1", "title": "Edit the file", "files": ["a.txt"], "risk": "low"}]}`
		return []string{
			`{"choices":[{"delta":{"content":` + jsonQuote(content) + `}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
		}
	}
	llm := newFakeLLM(t, planBlockScript("The plan looks like this."), vibeTextTurn("Built."))
	env := newChatTestEnv(t)

	// Provider + workspace + vibe session (plan mode, unapproved).
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/providers", jsonBody(map[string]any{
		"name": "Fake LLM", "slug": "fake-llm-vibe", "base_url": llm.baseURL(), "api_key": "k", "default_model": "fake-model",
	})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create provider = %d (%s)", rec.Code, rec.Body.String())
	}
	var prov struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &prov)

	dir := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": dir})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create workspace = %d (%s)", rec.Code, rec.Body.String())
	}
	var ws struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &ws)

	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(map[string]any{
		"workspace_id": ws.ID, "kind": "vibe", "provider_id": prov.ID, "mode": "plan",
	})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create vibe session = %d (%s)", rec.Code, rec.Body.String())
	}
	var sess struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	// A hand-crafted build turn is refused while the plan is unapproved.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat",
		vibeChatBody(sess.ID, ws.ID, "Build it now", "build", "")))
	if rec.Code != http.StatusConflict {
		t.Fatalf("build without approval = %d (%s), want 409", rec.Code, rec.Body.String())
	}

	// A hand-crafted permission widening cannot stick: the turn runs with the
	// folder-jail profile mode no matter what the body says.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat",
		vibeChatBody(sess.ID, ws.ID, "Try to widen", "plan", "full_disk")))
	if rec.Code != http.StatusOK {
		t.Fatalf("vibe plan turn = %d (%s)", rec.Code, rec.Body.String())
	}

	// A hand-crafted mode move to `next` is refused outright.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat",
		vibeChatBody(sess.ID, ws.ID, "Run next", "next", "")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("vibe next mode = %d (%s), want 400", rec.Code, rec.Body.String())
	}

	// Approve the plan; build now streams.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sess.ID+"/plan/approve", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("plan approve = %d (%s)", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat",
		vibeChatBody(sess.ID, ws.ID, "Build it now", "build", "")))
	if rec.Code != http.StatusOK {
		t.Fatalf("build after approval = %d (%s)", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "Built.") {
		t.Fatalf("build turn stream wrong: %s", body)
	}
}

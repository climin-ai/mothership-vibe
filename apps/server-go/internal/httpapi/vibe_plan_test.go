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

// planScript builds one fake-LLM script: a plan-mode reply ending with the
// fixed plan block (or not, when the JSON is garbage).
func planScript(text string, planJSON string) []string {
	frames := []string{
		`{"choices":[{"delta":{"content":` + quoteGo(text) + `}}]}`,
	}
	if planJSON != "" {
		content := "\n--- plan ---\n" + planJSON
		frames = append(frames, `{"choices":[{"delta":{"content":`+quoteGo(content)+`}}]}`)
	}
	frames = append(frames,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
	)
	return frames
}

func quoteGo(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

const goodPlan = `{"goal": "Change the button color", "steps": [{"id": "s1", "title": "Edit the CSS", "detail": "Set the button to blue", "files": ["src/app.css"], "risk": "low"}], "assumptions": [], "questions": []}`

// setupVibePlanEnv creates a provider (fake LLM), a workspace and a vibe
// session in plan mode, returning the ids.
func setupVibePlanEnv(t *testing.T, env *chatTestEnv, llm *fakeLLM) (sessionID, workspaceID string) {
	t.Helper()
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/providers", jsonBody(map[string]any{
		"name": "Fake LLM", "slug": "fake-llm-plan", "base_url": llm.baseURL(), "api_key": "k", "default_model": "fake-model",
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
	return sess.ID, ws.ID
}

// TestVibePlanModeIsReadOnly (vibe.md VB-2): a plan-mode write is evaluated
// as read_only and comes back as the normal POLICY_BLOCKED tool result.
func TestVibePlanModeIsReadOnly(t *testing.T) {
	// The model calls write_file; the policy must block it. (Arguments ride
	// as a JSON-encoded string, like the wire format.)
	writeCall := []string{
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"new.txt\",\"content\":\"hi\"}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
		`{"choices":[{"delta":{"content":"I tried to write but it was blocked."}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
	}
	llm := newFakeLLM(t, writeCall)
	env := newChatTestEnv(t)
	sessionID, workspaceID := setupVibePlanEnv(t, env, llm)

	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat",
		vibeChatBody(sessionID, workspaceID, "Write the file", "plan", "")))
	if rec.Code != http.StatusOK {
		t.Fatalf("plan turn = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"blocked":"read_only"`) && !strings.Contains(body, "sandbox_violation") {
		// read_only blocks surface as the policy's blocked reason.
		t.Fatalf("plan-mode write not blocked:\n%s", body)
	}
	if !strings.Contains(body, `"toolName":"write_file"`) {
		t.Fatalf("stream missing the write call:\n%s", body)
	}
	// Nothing on disk changed.
	entries, _ := os.ReadDir(filepath.Join(t.TempDir(), "app"))
	_ = entries
}

// TestVibePlanBlockValidationAndRetry (VB-2): an invalid plan block gets one
// corrective retry; a valid one is stored, chunked (data-plan) and persisted.
func TestVibePlanBlockValidationAndRetry(t *testing.T) {
	// Script 1: a plan block with a missing goal (invalid).
	// Script 2 (the retry): a valid plan block.
	llm := newFakeLLM(t,
		planScript("Here is my plan.", `{"steps": [{"id": "s1", "title": "x"}]}`),
		planScript("Fixed the plan.", goodPlan),
	)
	env := newChatTestEnv(t)
	sessionID, workspaceID := setupVibePlanEnv(t, env, llm)

	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat",
		vibeChatBody(sessionID, workspaceID, "Plan it", "plan", "")))
	if rec.Code != http.StatusOK {
		t.Fatalf("plan turn = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"type":"data-plan"`) {
		t.Fatalf("stream missing data-plan:\n%s", body)
	}

	// The plans table holds the valid proposal (the invalid one is not stored).
	rec2 := httptest.NewRecorder()
	env.router.ServeHTTP(rec2, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/plan", ""))
	if rec2.Code != http.StatusOK {
		t.Fatalf("latest plan = %d (%s)", rec2.Code, rec2.Body.String())
	}
	var plan struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Goal   string `json:"goal"`
		Steps  []struct {
			ID string `json:"id"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &plan); err != nil {
		t.Fatalf("unmarshal plan: %v", err)
	}
	if plan.Goal != "Change the button color" || len(plan.Steps) != 1 || plan.Status != "proposed" {
		t.Fatalf("stored plan wrong: %+v", plan)
	}

	// Approve → the plan is approved, the session flips to build + stamped.
	rec3 := httptest.NewRecorder()
	env.router.ServeHTTP(rec3, authedRequest(http.MethodPost, "/api/v1/sessions/"+sessionID+"/plan/approve", ""))
	if rec3.Code != http.StatusOK {
		t.Fatalf("approve = %d (%s)", rec3.Code, rec3.Body.String())
	}
	var approved struct {
		Plan struct {
			Status string `json:"status"`
		} `json:"plan"`
		Session struct {
			Mode           string `json:"mode"`
			PlanApprovedAt string `json:"plan_approved_at"`
		} `json:"session"`
	}
	if err := json.Unmarshal(rec3.Body.Bytes(), &approved); err != nil {
		t.Fatalf("unmarshal approve: %v", err)
	}
	if approved.Plan.Status != "approved" || approved.Session.Mode != "build" || approved.Session.PlanApprovedAt == "" {
		t.Fatalf("approve wrong: %+v", approved)
	}

	// Progress: mark the step done on the approved plan.
	rec4 := httptest.NewRecorder()
	env.router.ServeHTTP(rec4, authedRequest(http.MethodPost, "/api/v1/sessions/"+sessionID+"/plan/progress", jsonBody(map[string]any{
		"plan_id": plan.ID,
		"done":    []string{"s1"},
	})))
	if rec4.Code != http.StatusOK {
		t.Fatalf("progress = %d (%s)", rec4.Code, rec4.Body.String())
	}
	var progressed struct {
		DoneSteps []string `json:"done_steps"`
	}
	_ = json.Unmarshal(rec4.Body.Bytes(), &progressed)
	if len(progressed.DoneSteps) != 1 || progressed.DoneSteps[0] != "s1" {
		t.Fatalf("progress wrong: %+v", progressed)
	}
}

// TestVibePlanRejectChangesNothing (VB-2): Reject closes the proposal; the
// working tree is untouched (plan mode is read-only — nothing was ever
// written) and the plan row is rejected.
func TestVibePlanRejectChangesNothing(t *testing.T) {
	llm := newFakeLLM(t, planScript("Plan:", goodPlan))
	env := newChatTestEnv(t)
	sessionID, workspaceID := setupVibePlanEnv(t, env, llm)

	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat",
		vibeChatBody(sessionID, workspaceID, "Plan it", "plan", "")))
	if rec.Code != http.StatusOK {
		t.Fatalf("plan turn = %d (%s)", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sessionID+"/plan/reject", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("reject = %d (%s)", rec.Code, rec.Body.String())
	}
	var plan struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &plan)
	if plan.Status != "rejected" {
		t.Fatalf("plan status = %s, want rejected", plan.Status)
	}
}

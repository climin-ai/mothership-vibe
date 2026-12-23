package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func safetyChatEnv(t *testing.T) *chatTestEnv {
	t.Helper()
	return newChatTestEnvWithDeps(t, nil, func(deps *ChatDeps) {
		deps.Safety = services.NewSafetyService(deps.Queries, deps.Snapshots)
	})
}

func fakeProviderID(t *testing.T, env *chatTestEnv) string {
	t.Helper()
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/providers", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("list providers = %d (%s)", rec.Code, rec.Body.String())
	}
	var list struct {
		Items []services.ProviderDTO `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode providers: %v", err)
	}
	for _, p := range list.Items {
		if p.Slug == "fake-llm" {
			return p.ID
		}
	}
	t.Fatalf("fake-llm provider not found: %+v", list.Items)
	return ""
}

func TestShipReviewRouteDetectsSecretAndClearsAfterFix(t *testing.T) {
	llm := newFakeLLM(t, vibeTextTurn("unused"))
	env := safetyChatEnv(t)
	dir := initGitWorkspace(t)
	_, workspaceID := setupGitSession(t, env, llm.baseURL(), dir)

	fakeKey := "sk-proj-" + strings.Repeat("K3m4", 6)
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "config.ts"), []byte("export const key = \""+fakeKey+"\";\n"), 0o644); err != nil {
		t.Fatalf("write secret: %v", err)
	}

	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/ship-review", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("ship-review = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, fakeKey) || strings.Contains(body, "K3m4K3m4") {
		t.Fatalf("ship-review leaked secret: %s", body)
	}
	var review services.ShipReview
	if err := json.Unmarshal(rec.Body.Bytes(), &review); err != nil {
		t.Fatalf("decode review: %v", err)
	}
	if !review.Blocked || len(review.Findings) == 0 {
		t.Fatalf("review = %+v", review)
	}
	found := false
	for _, finding := range review.Findings {
		if finding.Kind == services.SafetyKindSecret && finding.Severity == services.SafetySeverityHigh &&
			finding.File == "src/config.ts" && finding.Line == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("secret finding missing: %+v", review.Findings)
	}

	// Fixing the file and re-running clears the block.
	if err := os.WriteFile(filepath.Join(dir, "src", "config.ts"), []byte("export const key = process.env.API_KEY;\n"), 0o644); err != nil {
		t.Fatalf("write fixed: %v", err)
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/ship-review", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("ship-review fixed = %d (%s)", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &review); err != nil {
		t.Fatalf("decode fixed review: %v", err)
	}
	if review.Blocked {
		t.Fatalf("fixed review still blocked: %+v", review)
	}
}

func TestShipReviewAuditRouteReturnsFixedShapeFindings(t *testing.T) {
	llm := newFakeLLM(t, []string{
		`{"choices":[{"delta":{"content":"[{\"severity\":\"medium\",\"file\":\"a.txt\",\"line\":1,\"title\":\"Check input\",\"plain_explanation\":\"Input is not validated.\",\"suggested_fix\":\"Validate input before use.\"}]"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
	})
	env := safetyChatEnv(t)
	dir := initGitWorkspace(t)
	_, workspaceID := setupGitSession(t, env, llm.baseURL(), dir)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("alpha changed\n"), 0o644); err != nil {
		t.Fatalf("write change: %v", err)
	}

	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ship-review/audit", "{}"))
	if rec.Code != http.StatusOK {
		t.Fatalf("audit = %d (%s)", rec.Code, rec.Body.String())
	}
	var body struct {
		WorkspaceID string                   `json:"workspace_id"`
		Findings    []services.SafetyFinding `json:"findings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode audit: %v", err)
	}
	if body.WorkspaceID != workspaceID || len(body.Findings) != 1 {
		t.Fatalf("audit body = %+v", body)
	}
	f := body.Findings[0]
	if f.Severity != services.SafetySeverityMedium || f.File != "a.txt" || f.Line != 1 || f.Title != "Check input" ||
		f.PlainExplanation != "Input is not validated." || f.SuggestedFix != "Validate input before use." || f.Kind != services.SafetyKindAudit {
		t.Fatalf("audit finding = %+v", f)
	}
}

func TestShipReviewAuditIsReadOnly(t *testing.T) {
	args, _ := json.Marshal(map[string]string{"path": "evil.txt", "content": "hacked"})
	toolArgs, _ := json.Marshal(string(args))
	llm := newFakeLLM(t, []string{
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_write","type":"function","function":{"name":"write_file","arguments":` + string(toolArgs) + `}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
	}, []string{
		`{"choices":[{"delta":{"content":"[]"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":2}}`,
	})
	env := safetyChatEnv(t)
	dir := initGitWorkspace(t)
	_, workspaceID := setupGitSession(t, env, llm.baseURL(), dir)

	providerID := fakeProviderID(t, env)
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ship-review/audit", jsonBody(map[string]any{"provider_id": providerID})))
	if rec.Code != http.StatusOK {
		t.Fatalf("audit = %d (%s)", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); !os.IsNotExist(err) {
		t.Fatalf("read-only audit wrote evil.txt (err=%v)", err)
	}
	// The model was told it is a read-only reviewer and only read tools were advertised.
	llm.mu.Lock()
	defer llm.mu.Unlock()
	if len(llm.requests) == 0 {
		t.Fatal("audit did not call the model")
	}
	for _, tool := range llm.requests[0].Tools {
		switch tool.Function.Name {
		case "write_file", "run_command":
			t.Fatalf("mutating tool advertised to audit model: %+v", tool)
		}
	}
}

func TestShipReviewRouteUnavailableAndUnknownWorkspace(t *testing.T) {
	// Without the safety service the route answers 503.
	bare := newChatTestEnv(t)
	rec := httptest.NewRecorder()
	bare.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/ws_x/ship-review", ""))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no safety service = %d, want 503", rec.Code)
	}

	env := safetyChatEnv(t)
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/ws_missing/ship-review", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown workspace = %d (%s), want 404", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/ws_missing/ship-review/audit", "{}"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("audit unknown workspace = %d (%s), want 404", rec.Code, rec.Body.String())
	}
}

func TestWorkspacePRRouteBlockedByHighSeveritySecret(t *testing.T) {
	env := safetyChatEnv(t)
	gh := newFakeGitHubHTTP(t, nil)
	env.prs.GitHubAPIBase = gh.srv.URL
	env.prs.RetryBase = time.Millisecond
	workspaceID, sessionID, dir, _ := setupPRWorkspace(t, env, true)

	fakeKey := "sk-proj-" + strings.Repeat("V2b3", 6)
	if err := os.WriteFile(filepath.Join(dir, "config.ts"), []byte("export const key = \""+fakeKey+"\";\n"), 0o644); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	snapshotID := getDiffSnapshotID(t, env, workspaceID)
	rec := postPR(t, env, workspaceID, jsonBody(map[string]any{
		"snapshot_id": snapshotID, "title": "Ship secret", "session_id": sessionID,
	}), "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /pr with secret = %d (%s), want 403", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), fakeKey) {
		t.Fatalf("403 body leaked secret: %s", rec.Body.String())
	}
	var envErr errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &envErr); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if envErr.Error.Code != CodePolicyBlocked || envErr.Error.Details["stage"] != "safety_review" || envErr.Error.Details["blocked"] != true {
		t.Fatalf("error envelope = %+v", envErr.Error)
	}
	if gh.callCount() != 0 {
		t.Fatalf("blocked PR called GitHub %d times", gh.callCount())
	}
	if got := runGitHTTP(t, dir, "branch", "--list", "vibe/repo"); got != "" {
		t.Fatalf("blocked PR created branch: %q", got)
	}

	// Fixing the file clears the block on the next review + PR attempt.
	if err := os.WriteFile(filepath.Join(dir, "config.ts"), []byte("export const key = process.env.APP_KEY;\n"), 0o644); err != nil {
		t.Fatalf("write fixed: %v", err)
	}
	fixedSnapshot := getDiffSnapshotID(t, env, workspaceID)
	rec = postPR(t, env, workspaceID, jsonBody(map[string]any{
		"snapshot_id": fixedSnapshot, "title": "Ship fixed code", "session_id": sessionID,
	}), "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /pr after fix = %d (%s)", rec.Code, rec.Body.String())
	}
}

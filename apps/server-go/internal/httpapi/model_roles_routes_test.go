package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func TestSessionModelRolesRoutes(t *testing.T) {
	router := newSessionsRouter(t)

	dir := filepath.Join(t.TempDir(), "app")
	_ = os.MkdirAll(dir, 0o755)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": dir})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("workspace create = %d (%s)", rec.Code, rec.Body.String())
	}
	var ws services.WorkspaceDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &ws)

	roles := map[string]any{
		"orchestrator": map[string]any{"provider_id": "prov_climin", "model_id": "climin/code-fast"},
		"executor":     map[string]any{"provider_id": "prov_climin", "model_id": "climin/code-fast"},
		"verifier":     map[string]any{"provider_id": "prov_fireworks", "model_id": "auto"},
		"judge":        map[string]any{"provider_id": "prov_fireworks", "model_id": "auto"},
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(map[string]any{
		"workspace_id": ws.ID, "kind": "code", "provider_id": "prov_climin", "model_id": "climin/code-fast",
		"model_roles": roles,
	})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create code with roles = %d (%s)", rec.Code, rec.Body.String())
	}
	var code services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &code)
	if len(code.AllowedRoles) != 6 || code.ModelRoles == nil || code.ModelRoles.Orchestrator == nil ||
		code.ModelRoles.Verifier == nil || code.ModelRoles.Judge == nil {
		t.Fatalf("code session roles = %+v allowed=%v", code.ModelRoles, code.AllowedRoles)
	}
	if code.ModelRoles.Executor == nil || code.ModelRoles.Executor.ProviderID != "prov_climin" ||
		code.ModelRoles.Executor.ModelID != "climin/code-fast" {
		t.Fatalf("executor not kept as session model: %+v", code.ModelRoles.Executor)
	}

	// Invalid role assignments and Chat/Vibe overrides are 422.
	cases := []struct {
		name   string
		method string
		path   string
		body   any
		code   int
	}{
		{"incomplete assignment", http.MethodPost, "/api/v1/sessions", map[string]any{
			"workspace_id": ws.ID, "kind": "code",
			"model_roles": map[string]any{"orchestrator": map[string]any{"provider_id": "prov_climin"}},
		}, http.StatusUnprocessableEntity},
		{"unknown role", http.MethodPost, "/api/v1/sessions", map[string]any{
			"workspace_id": ws.ID, "kind": "code",
			"model_roles": map[string]any{"planner": map[string]any{"provider_id": "prov_climin", "model_id": "m"}},
		}, http.StatusUnprocessableEntity},
		{"chat create roles", http.MethodPost, "/api/v1/sessions", map[string]any{
			"kind": "chat", "model_roles": roles,
		}, http.StatusUnprocessableEntity},
		{"vibe create roles", http.MethodPost, "/api/v1/sessions", map[string]any{
			"workspace_id": ws.ID, "kind": "vibe", "model_roles": roles,
		}, http.StatusUnprocessableEntity},
		{"code patch incomplete", http.MethodPatch, "/api/v1/sessions/" + code.ID, map[string]any{
			"model_roles": map[string]any{"verifier": map[string]any{"provider_id": "prov_climin"}},
		}, http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(tc.method, tc.path, jsonBody(tc.body)))
		if rec.Code != tc.code {
			t.Fatalf("%s = %d (%s), want %d", tc.name, rec.Code, rec.Body.String(), tc.code)
		}
	}

	// Create Chat and Vibe sessions, then confirm PATCH /sessions/{id} rejects
	// role overrides on both with 422.
	for _, kind := range []string{"chat", "vibe"} {
		body := map[string]any{"kind": kind}
		if kind == "vibe" {
			body["workspace_id"] = ws.ID
		}
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(body)))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s = %d (%s)", kind, rec.Code, rec.Body.String())
		}
		var sess services.SessionDTO
		_ = json.Unmarshal(rec.Body.Bytes(), &sess)
		if len(sess.AllowedRoles) != 0 || sess.ModelRoles != nil {
			t.Fatalf("%s allowed/model roles = %v / %+v", kind, sess.AllowedRoles, sess.ModelRoles)
		}
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/sessions/"+sess.ID, jsonBody(map[string]any{
			"model_roles": map[string]any{"fallback": map[string]any{"provider_id": "prov_climin", "model_id": "m"}},
		})))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s patch roles = %d (%s), want 422", kind, rec.Code, rec.Body.String())
		}
	}

	// PATCH round-trip and explicit null clear.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/sessions/"+code.ID, jsonBody(map[string]any{
		"model_roles": map[string]any{
			"orchestrator": map[string]any{"provider_id": "prov_climin", "model_id": "climin/code-fast"},
		},
	})))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch roles = %d (%s)", rec.Code, rec.Body.String())
	}
	var patched services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &patched)
	if patched.ModelRoles == nil || patched.ModelRoles.Orchestrator == nil || patched.ModelRoles.Verifier != nil {
		t.Fatalf("patched roles = %+v", patched.ModelRoles)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/sessions/"+code.ID, `{"model_roles":null}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("clear roles = %d (%s)", rec.Code, rec.Body.String())
	}
	var cleared services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &cleared)
	if cleared.ModelRoles != nil {
		t.Fatalf("cleared roles = %+v", cleared.ModelRoles)
	}
}

func TestSettingsModelRolesDefaultRoutes(t *testing.T) {
	router, _, _ := newSettingsTestRouter(t, defaultTestSettings())

	roles := map[string]any{
		"orchestrator": map[string]any{"provider_id": "prov_climin", "model_id": "climin/code-fast"},
		"verifier":     map[string]any{"provider_id": "prov_climin", "model_id": "climin/code-fast"},
		"judge":        map[string]any{"provider_id": "prov_climin", "model_id": "climin/code-fast"},
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/settings", jsonBody(map[string]any{
		"model_roles_default": roles,
	})))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings roles = %d (%s)", rec.Code, rec.Body.String())
	}
	var settings services.Settings
	_ = json.Unmarshal(rec.Body.Bytes(), &settings)
	if settings.ModelRolesDefault == nil || settings.ModelRolesDefault.Orchestrator == nil ||
		settings.ModelRolesDefault.Verifier == nil {
		t.Fatalf("settings model_roles_default = %+v", settings.ModelRolesDefault)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/settings", ""))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"model_roles_default"`) {
		t.Fatalf("GET settings roles = %d (%s)", rec.Code, rec.Body.String())
	}
	// Incomplete default -> 422; null clears.
	for _, body := range []string{
		`{"model_roles_default":{"verifier":{"provider_id":"prov_climin"}}}`,
		`{"model_roles_default":{"planner":{"provider_id":"prov_climin","model_id":"m"}}}`,
	} {
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/settings", body))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid settings roles %s = %d (%s), want 422", body, rec.Code, rec.Body.String())
		}
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/settings", `{"model_roles_default":null}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("clear settings roles = %d (%s)", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &settings)
	if settings.ModelRolesDefault != nil {
		t.Fatalf("cleared settings roles = %+v", settings.ModelRolesDefault)
	}
}

func TestChatModelRolesOverrideRoutes(t *testing.T) {
	llm := newFakeLLM(t, []string{`{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`})
	env := newChatTestEnv(t)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")

	// Find the provider the fake LLM session uses so chat/vibe sessions also
	// have a usable key and reach role validation.
	providers, _, err := env.q.ListProviders(t.Context(), db.ListParams{Limit: 200})
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	providerID := ""
	for _, p := range providers {
		if p.Name == "Fake LLM" {
			providerID = p.ID
		}
	}
	if providerID == "" {
		t.Fatal("fake LLM provider not found")
	}
	createSession := func(body map[string]any) string {
		t.Helper()
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(body)))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create session = %d (%s)", rec.Code, rec.Body.String())
		}
		var sess services.SessionDTO
		_ = json.Unmarshal(rec.Body.Bytes(), &sess)
		return sess.ID
	}
	chatID := createSession(map[string]any{"kind": "chat", "provider_id": providerID})
	vibeID := createSession(map[string]any{"kind": "vibe", "workspace_id": workspaceID, "provider_id": providerID})

	postChat := func(sessionID, workspaceID string, extra map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		body := map[string]any{
			"session_id": sessionID,
			"messages": []map[string]any{{
				"id": "u1", "role": "user", "parts": []map[string]any{{"type": "text", "text": "hi"}},
			}},
		}
		if workspaceID != "" {
			body["workspace_id"] = workspaceID
		}
		for k, v := range extra {
			body[k] = v
		}
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", jsonBody(body)))
		return rec
	}

	// Chat/Vibe overrides (roles or skip_planner) are 422.
	for _, tc := range []struct {
		sessionID   string
		workspaceID string
		extra       map[string]any
	}{
		{chatID, "", map[string]any{"model_roles": map[string]any{"orchestrator": map[string]any{"provider_id": "prov_climin", "model_id": "m"}}}},
		{chatID, "", map[string]any{"skip_planner": true}},
		{vibeID, workspaceID, map[string]any{"model_roles": map[string]any{"fallback": map[string]any{"provider_id": "prov_climin", "model_id": "m"}}}},
	} {
		rec := postChat(tc.sessionID, tc.workspaceID, tc.extra)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("non-code override = %d (%s), want 422", rec.Code, rec.Body.String())
		}
	}

	// Code invalid override -> 422.
	rec := postChat(sessionID, workspaceID, map[string]any{
		"model_roles": map[string]any{"verifier": map[string]any{"provider_id": "prov_climin", "model_id": "m"}},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code incomplete override = %d (%s), want 422", rec.Code, rec.Body.String())
	}
	// Code valid override + skip_planner -> approved and streamed.
	rec = postChat(sessionID, workspaceID, map[string]any{
		"skip_planner": true,
		"model_roles":  map[string]any{"orchestrator": map[string]any{"provider_id": "prov_climin", "model_id": "m"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("code valid override = %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"finish"`) {
		t.Fatalf("stream missing finish: %s", rec.Body.String())
	}
}

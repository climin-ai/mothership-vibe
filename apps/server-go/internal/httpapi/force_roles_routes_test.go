package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/force"
)

func forceRouteAddProvider(t *testing.T, env *forceRouteEnv, id, defaultModel string) {
	t.Helper()
	ctx := context.Background()
	base, err := env.q.GetProvider(ctx, "prov_fake")
	if err != nil {
		t.Fatalf("GetProvider(prov_fake): %v", err)
	}
	if err := env.q.CreateProvider(ctx, &db.Provider{
		ID: id, Name: "Provider " + id, Slug: "force-route-" + id, BaseURL: env.llm.baseURL(),
		APIKeyEncrypted: base.APIKeyEncrypted, DefaultModel: defaultModel,
	}); err != nil {
		t.Fatalf("CreateProvider(%s): %v", id, err)
	}
}

func TestForceLaunchRoutesRolesBriefAndValidation(t *testing.T) {
	llm := newForceRouteLLM(t)
	env := newForceRouteEnv(t, llm)
	forceRouteAddProvider(t, env, "prov_plan", "plan-model")
	forceRouteAddProvider(t, env, "prov_exec", "exec-model")
	forceRouteAddProvider(t, env, "prov_verify", "verify-model")

	roles := map[string]any{
		"orchestrator": map[string]any{"provider_id": "prov_plan", "model_id": "plan-model"},
		"executor":     map[string]any{"provider_id": "prov_exec", "model_id": "exec-model"},
		"verifier":     map[string]any{"provider_id": "prov_verify", "model_id": "verify-model"},
		"judge":        map[string]any{"provider_id": "prov_verify", "model_id": "verify-model"},
	}
	brief := map[string]any{
		"version": 1,
		"goal":    "Map Force ranks",
		"context": map[string]any{"files": []any{}, "notes": ""},
		"steps": []any{
			map[string]any{"id": "s1", "title": "Add retry helper", "detail": "", "files": []any{}, "done_when": ""},
			map[string]any{"id": "s2", "title": "Add retry tests", "detail": "", "files": []any{}, "done_when": ""},
		},
		"constraints": []any{}, "acceptance": []any{},
		"criteria": []any{
			map[string]any{"id": "c1", "step_id": "s1", "kind": "unit", "required": true, "expected": "works", "evidence": "test"},
		},
		"risks": []any{}, "questions": []any{},
	}
	launched := env.launch(t, jsonBody(map[string]any{
		"workspace_id": "ws_1", "goal": "Add retry logic", "worker_count": 2,
		"provider_id": "prov_exec", "model_id": "exec-model",
		"model_roles": roles, "brief": brief,
	}))
	env.waitRun(t, launched.ID)

	rec := env.do(t, http.MethodGet, "/api/v1/force/"+launched.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET detail = %d (%s)", rec.Code, rec.Body.String())
	}
	var detail force.RunDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.Verdict == nil || *detail.Verdict != "pass" {
		t.Fatalf("verdict = %v", detail.Verdict)
	}
	want := map[string][3]string{
		"major":     {"orchestrator", "prov_plan", "plan-model"},
		"captain":   {"verifier", "prov_verify", "verify-model"},
		"private-1": {"executor", "prov_exec", "exec-model"},
		"private-2": {"executor", "prov_exec", "exec-model"},
	}
	for _, member := range detail.Members {
		expected := want[member.Name]
		if member.ModelRole != expected[0] || member.ProviderID == nil || *member.ProviderID != expected[1] || member.ModelID != expected[2] {
			t.Fatalf("member %s = %+v, want %v", member.Name, member, expected)
		}
	}

	// Per-route validation matches MR-1 rules: unsupported roles and Briefs
	// return 422 UNPROCESSABLE.
	invalid := []map[string]any{
		{"workspace_id": "ws_1", "goal": "g", "model_roles": map[string]any{
			"verifier": map[string]any{"provider_id": "prov_verify", "model_id": "verify-model"},
		}},
		{"workspace_id": "ws_1", "goal": "g", "provider_id": "prov_fake", "model_id": "fake-model", "model_roles": roles},
		{"workspace_id": "ws_1", "goal": "g", "model_roles": map[string]any{"orchestrator": map[string]any{"provider_id": "prov_missing", "model_id": "m"}}},
		{"workspace_id": "ws_1", "goal": "g", "model_roles": map[string]any{"orchestrator": map[string]any{"provider_id": "prov_plan", "model_id": "plan-model", "extra": true}}},
		{"workspace_id": "ws_1", "goal": "g", "brief": map[string]any{"version": 1, "goal": " "}},
		{"workspace_id": "ws_1", "goal": "g", "brief": func() map[string]any {
			b := map[string]any{}
			for k, v := range brief {
				b[k] = v
			}
			b["questions"] = []any{"Which file?"}
			return b
		}()},
	}
	for i, body := range invalid {
		rec := env.do(t, http.MethodPost, "/api/v1/force", jsonBody(body))
		if rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != CodeUnprocessable {
			t.Fatalf("invalid launch %d = %d %s, want 422 UNPROCESSABLE", i, rec.Code, rec.Body.String())
		}
	}
}

func TestForceLaunchInvalidModelRolesFieldIs422(t *testing.T) {
	llm := newForceRouteLLM(t)
	env := newForceRouteEnv(t, llm)
	// Unknown keys inside model_roles are decoded by agent.ModelRolesOption so
	// the service layer returns the documented 422.
	rec := env.do(t, http.MethodPost, "/api/v1/force", jsonBody(map[string]any{
		"workspace_id": "ws_1", "goal": "g",
		"model_roles": map[string]any{"planner": map[string]any{"provider_id": "prov_fake", "model_id": "fake-model"}},
	}))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown role key = %d (%s)", rec.Code, rec.Body.String())
	}
}

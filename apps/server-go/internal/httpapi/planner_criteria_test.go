package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
)

func plannerLoginBriefJSON(goal string, version int) string {
	body := map[string]any{
		"version": version,
		"goal":    goal,
		"context": map[string]any{"files": []any{}, "notes": ""},
		"steps": []any{
			map[string]any{"id": "s1", "title": "Add login validation", "detail": "validate inputs", "files": []any{}, "done_when": "tests pass"},
		},
		"constraints": []any{},
		"acceptance":  []any{"Covers success, invalid credentials, empty inputs and regressions"},
		"criteria": []any{
			map[string]any{
				"id": "c-success", "step_id": "s1", "kind": "unit", "category": "correctness", "required": true,
				"expected": "Valid credentials sign in",
				"checks":   []any{map[string]any{"type": "unit", "target": "tests/login.test.ts"}},
				"evidence": "", "evidence_requirements": []any{"login success test output"},
			},
			map[string]any{
				"id": "c-invalid", "step_id": "s1", "kind": "integration", "category": "edge_case", "required": true,
				"expected":              "Invalid credentials rejected",
				"checks":                []any{map[string]any{"type": "integration", "target": "tests/login-invalid.test.ts"}},
				"evidence_requirements": []any{"invalid credentials integration output"},
			},
			map[string]any{
				"id": "c-empty", "step_id": "s1", "kind": "unit", "category": "edge_case", "required": true,
				"expected":              "Empty inputs rejected",
				"checks":                []any{map[string]any{"type": "unit", "target": "tests/login-empty.test.ts"}},
				"evidence_requirements": []any{"empty input output"},
			},
			map[string]any{
				"id": "c-regression", "step_id": "s1", "kind": "e2e", "category": "regression", "required": true,
				"expected":              "Existing auth flows still work",
				"checks":                []any{map[string]any{"type": "e2e", "target": "e2e/login.spec.ts"}},
				"evidence_requirements": []any{"regression e2e output"},
			},
		},
		"risks":     []any{},
		"questions": []any{},
	}
	raw, _ := json.Marshal(body)
	return string(raw)
}

func TestPlannerFreezesCriteriaAndChangedObjectiveVersion(t *testing.T) {
	first := plannerLoginBriefJSON("Add login validation", 1)
	second := plannerLoginBriefJSON("Add login validation with MFA", 1)
	f := newPlannerRouteFixture(t,
		[][]string{{sseContentFrame(first)}, {sseContentFrame(second)}},
		[][]string{{sseContentFrame("first execution")}, {sseContentFrame("second execution")}},
	)
	sessionID := f.createCodeSession(t, f.verifiedRoles())

	rec := f.postChat(t, sessionID, "Add login validation", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events := parseStreamEvents(t, rec.Body.String())
	briefEv := streamDataEvent(t, events, "data-brief")
	if briefEv == nil || briefEv["status"] != "ready" || briefEv["frozen"] != true {
		t.Fatalf("data-brief = %+v", briefEv)
	}
	firstHash, _ := briefEv["objective_hash"].(string)
	if !strings.HasPrefix(firstHash, "sha256:") {
		t.Fatalf("objective_hash = %q", firstHash)
	}
	briefObj := briefEv["brief"].(map[string]any)
	criteria := briefObj["criteria"].([]any)
	if len(criteria) != 4 || criteria[0].(map[string]any)["category"] != "correctness" ||
		criteria[0].(map[string]any)["check_type"] != "unit" {
		t.Fatalf("criteria payload = %+v", criteria)
	}
	if !strings.Contains(rec.Body.String(), "first execution") {
		t.Fatalf("executor did not run: %s", rec.Body.String())
	}

	// A changed objective requires revision 2 and produces a different
	// objective hash (invalidating evidence bound to revision 1).
	rec = f.postChat(t, sessionID, "Now add MFA", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second chat = %d (%s)", rec.Code, rec.Body.String())
	}
	events = parseStreamEvents(t, rec.Body.String())
	briefEv = streamDataEvent(t, events, "data-brief")
	if briefEv == nil || briefEv["frozen"] != true {
		t.Fatalf("second data-brief = %+v", briefEv)
	}
	secondObj := briefEv["brief"].(map[string]any)
	if secondObj["version"] != float64(2) || secondObj["goal"] != "Add login validation with MFA" {
		t.Fatalf("second brief = %+v", secondObj)
	}
	secondHash, _ := briefEv["objective_hash"].(string)
	if secondHash == "" || secondHash == firstHash {
		t.Fatalf("objective hash did not change: %q -> %q", firstHash, secondHash)
	}
	if agent.ObjectiveHash("Add login validation") == agent.ObjectiveHash("Add login validation with MFA") {
		t.Fatal("ObjectiveHash helper did not change")
	}
}

package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loginBriefJSON(t *testing.T, mutate func(map[string]any)) string {
	t.Helper()
	body := map[string]any{
		"version": 1,
		"goal":    "Add login validation",
		"context": map[string]any{
			"files": []any{map[string]any{"path": "login.ts", "why": "login logic"}},
			"notes": "existing login form",
		},
		"steps": []any{map[string]any{
			"id": "s1", "title": "Validate login input", "detail": "handle success and errors",
			"files": []any{"login.ts"}, "done_when": "login tests pass",
		}},
		"constraints": []any{"No new dependencies"},
		"acceptance":  []any{"Login covers success, invalid credentials, empty inputs and regressions"},
		"criteria": []any{
			map[string]any{
				"id": "c-success", "step_id": "s1", "kind": "unit", "category": "correctness",
				"required": true, "expected": "Valid credentials sign the user in",
				"checks":                []any{map[string]any{"type": "unit", "target": "tests/login.test.ts"}},
				"evidence_requirements": []any{"login success test output"},
			},
			map[string]any{
				"id": "c-invalid", "step_id": "s1", "kind": "integration", "category": "edge_case",
				"required": true, "expected": "Invalid credentials are rejected without a session",
				"checks":                []any{map[string]any{"type": "integration", "target": "tests/login-invalid.test.ts"}},
				"evidence_requirements": []any{"invalid credentials integration output"},
			},
			map[string]any{
				"id": "c-empty", "step_id": "s1", "kind": "unit", "category": "edge_case",
				"required": true, "expected": "Empty username and password are rejected",
				"checks":                []any{map[string]any{"type": "unit", "target": "tests/login-empty.test.ts"}},
				"evidence_requirements": []any{"empty input validation output"},
			},
			map[string]any{
				"id": "c-regression", "step_id": "s1", "kind": "e2e", "category": "regression",
				"required": true, "expected": "Existing login and logout flows still work",
				"checks": []any{
					map[string]any{"type": "e2e", "target": "e2e/login.spec.ts"},
				},
				"evidence_requirements": []any{"regression e2e output"},
			},
		},
		"risks":     []any{map[string]any{"level": "med", "note": "session fixation"}},
		"questions": []any{},
	}
	if mutate != nil {
		mutate(body)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(raw)
}

func loginWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"login-fixture"}`), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "login.ts"), []byte("export function login() {}\n"), 0o644); err != nil {
		t.Fatalf("write login.ts: %v", err)
	}
	return root
}

func TestLoginFixtureCriteriaAndPermittedRunnerMapping(t *testing.T) {
	root := loginWorkspace(t)
	brief, err := ParseBrief(loginBriefJSON(t, nil), BriefValidationOptions{WorkspaceRoot: root, Verified: true})
	if err != nil {
		t.Fatalf("ParseBrief login fixture: %v", err)
	}
	if len(brief.Criteria) != 4 {
		t.Fatalf("criteria = %d, want 4", len(brief.Criteria))
	}
	wantCategories := map[string]string{
		"c-success": "correctness", "c-invalid": "edge_case",
		"c-empty": "edge_case", "c-regression": "regression",
	}
	for _, criterion := range brief.Criteria {
		if criterion.Category != wantCategories[criterion.ID] {
			t.Fatalf("criterion %s category = %q, want %q", criterion.ID, criterion.Category, wantCategories[criterion.ID])
		}
		if !criterion.Required || len(criterion.Checks) == 0 || len(criterion.EvidenceRequirements) == 0 {
			t.Fatalf("criterion %s not normalized: %+v", criterion.ID, criterion)
		}
		if criterion.CheckType == "" || criterion.CheckType != criterion.Checks[0].Type {
			t.Fatalf("criterion %s check type = %q checks=%+v", criterion.ID, criterion.CheckType, criterion.Checks)
		}
		if criterion.Evidence == "" {
			t.Fatalf("criterion %s missing legacy evidence sync", criterion.ID)
		}
	}

	plan, err := MapBriefChecks(brief, root)
	if err != nil {
		t.Fatalf("MapBriefChecks: %v", err)
	}
	if len(plan) != 4 {
		t.Fatalf("mapped checks = %d, want 4", len(plan))
	}
	byID := map[string]MappedCheck{}
	for _, item := range plan {
		byID[item.CriterionID] = item
		if !item.Available || item.Runner == "" || len(item.Command) == 0 {
			t.Fatalf("mapped check unavailable: %+v", item)
		}
		if strings.Contains(strings.Join(item.Command, " "), "sh -c") || item.Command[0] != "pnpm" {
			t.Fatalf("unexpected runner argv: %+v", item.Command)
		}
	}
	if byID["c-success"].Runner != "pnpm-test" || byID["c-invalid"].Runner != "pnpm-test" ||
		byID["c-empty"].Runner != "pnpm-test" || byID["c-regression"].Runner != "pnpm-test-e2e" {
		t.Fatalf("runner mapping = %+v", byID)
	}
	if byID["c-regression"].Category != "regression" || !byID["c-regression"].Required ||
		len(byID["c-regression"].EvidenceRequirements) != 1 {
		t.Fatalf("regression mapping = %+v", byID["c-regression"])
	}
	// The target is passed as a fixed argument to the permitted runner, never
	// interpreted as a shell command.
	if got := strings.Join(byID["c-success"].Command, " "); got != "pnpm test -- tests/login.test.ts" {
		t.Fatalf("success command = %q", got)
	}
}

func TestMapBriefChecksMarksUnavailableWhenNoRunnerDetected(t *testing.T) {
	brief, err := ParseBrief(loginBriefJSON(t, nil), BriefValidationOptions{WorkspaceRoot: loginWorkspace(t), Verified: true})
	if err != nil {
		t.Fatalf("ParseBrief: %v", err)
	}
	plan, err := MapBriefChecks(brief, t.TempDir())
	if err != nil {
		t.Fatalf("MapBriefChecks: %v", err)
	}
	for _, item := range plan {
		if item.Available || item.Runner != "" || len(item.Command) != 0 || item.UnavailableReason == "" {
			t.Fatalf("expected unavailable check, got %+v", item)
		}
	}
}

func TestBriefCriteriaRejectArbitraryCommandsAndDuplicateIDs(t *testing.T) {
	root := loginWorkspace(t)
	cases := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{"criterion command field", loginBriefJSON(t, func(b map[string]any) {
			b["criteria"].([]any)[0].(map[string]any)["command"] = "rm -rf /"
		}), "unknown field"},
		{"check command field", loginBriefJSON(t, func(b map[string]any) {
			b["criteria"].([]any)[0].(map[string]any)["checks"] = []any{
				map[string]any{"type": "unit", "command": "curl http://evil"},
			}
		}), "unknown field"},
		{"shell check type", loginBriefJSON(t, func(b map[string]any) {
			b["criteria"].([]any)[0].(map[string]any)["checks"] = []any{
				map[string]any{"type": "shell", "target": "login"},
			}
		}), "unsupported check type"},
		{"arbitrary kind", loginBriefJSON(t, func(b map[string]any) {
			b["criteria"].([]any)[0].(map[string]any)["kind"] = "rm -rf /"
		}), "unsupported kind"},
		{"shell target", loginBriefJSON(t, func(b map[string]any) {
			b["criteria"].([]any)[0].(map[string]any)["checks"] = []any{
				map[string]any{"type": "unit", "target": "tests/login.test.ts;rm -rf /"},
			}
		}), "unsupported characters"},
		{"escape target", loginBriefJSON(t, func(b map[string]any) {
			b["criteria"].([]any)[0].(map[string]any)["checks"] = []any{
				map[string]any{"type": "unit", "target": "../escape.test.ts"},
			}
		}), "invalid"},
		{"protected target", loginBriefJSON(t, func(b map[string]any) {
			b["criteria"].([]any)[0].(map[string]any)["checks"] = []any{
				map[string]any{"type": "unit", "target": ".env"},
			}
		}), "protected"},
		{"empty checks", loginBriefJSON(t, func(b map[string]any) {
			c := b["criteria"].([]any)[0].(map[string]any)
			c["checks"] = []any{}
		}), "empty checks"},
		{"duplicate criterion id", loginBriefJSON(t, func(b map[string]any) {
			criteria := b["criteria"].([]any)
			dup := map[string]any{}
			for k, v := range criteria[0].(map[string]any) {
				dup[k] = v
			}
			b["criteria"] = append(criteria, dup)
		}), "duplicate criterion"},
		{"missing evidence requirement", loginBriefJSON(t, func(b map[string]any) {
			c := b["criteria"].([]any)[0].(map[string]any)
			c["evidence"] = ""
			c["evidence_requirements"] = []any{}
		}), "evidence requirement"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseBrief(tc.raw, BriefValidationOptions{WorkspaceRoot: root, Verified: true}); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestBriefObjectiveRevisionFreezeAndEvidenceInvalidation(t *testing.T) {
	root := loginWorkspace(t)
	first, err := ParseBrief(loginBriefJSON(t, nil), BriefValidationOptions{WorkspaceRoot: root, Verified: true})
	if err != nil {
		t.Fatalf("ParseBrief first: %v", err)
	}
	first.Version = 1
	frozen, err := FreezeBrief(first)
	if err != nil {
		t.Fatalf("FreezeBrief: %v", err)
	}
	if !frozen.Frozen || frozen.Version != 1 || frozen.ObjectiveHash == "" || frozen.CriteriaDigest == "" {
		t.Fatalf("frozen = %+v", frozen)
	}
	binding := frozen.Binding
	if !EvidenceValidForBrief(first, binding) {
		t.Fatal("evidence bound to the frozen version should be valid")
	}
	// Mutating the source after freeze must not change the frozen snapshot.
	first.Goal = "mutated after freeze"
	if frozen.Brief.Goal != "Add login validation" {
		t.Fatalf("frozen snapshot mutated: %q", frozen.Brief.Goal)
	}

	// Same objective with a newer revision: prior evidence still only matches
	// the frozen v1 binding.
	sameRaw := loginBriefJSON(t, nil)
	same, err := ParseBrief(sameRaw, BriefValidationOptions{WorkspaceRoot: root, Verified: true})
	if err != nil {
		t.Fatalf("ParseBrief same: %v", err)
	}
	same.Version = 2
	if err := ValidateBriefRevision(frozen.Brief, same); err != nil {
		t.Fatalf("same objective revision: %v", err)
	}
	if EvidenceValidForBrief(same, binding) {
		t.Fatal("v1 evidence must not validate against a different version")
	}

	// Changed objective without a newer version is rejected.
	changedRaw := loginBriefJSON(t, func(b map[string]any) {
		b["goal"] = "Add login validation with MFA"
	})
	changedV1, err := ParseBrief(changedRaw, BriefValidationOptions{WorkspaceRoot: root, Verified: true})
	if err != nil {
		t.Fatalf("ParseBrief changed: %v", err)
	}
	changedV1.Version = 1
	if err := ValidateBriefRevision(frozen.Brief, changedV1); err == nil || !strings.Contains(err.Error(), "new Brief version") {
		t.Fatalf("changed objective same version err = %v", err)
	}
	changedV2 := *changedV1
	changedV2.Version = 2
	if err := ValidateBriefRevision(frozen.Brief, &changedV2); err != nil {
		t.Fatalf("changed objective v2: %v", err)
	}
	if EvidenceValidForBrief(&changedV2, binding) {
		t.Fatal("prior evidence must be invalidated by a changed objective")
	}
	if ObjectiveHash("Add login validation") == ObjectiveHash("Add login validation with MFA") {
		t.Fatal("objective hash did not change")
	}
}

func TestBriefMappingRejectsCommandLikeTargetsBeforeMapping(t *testing.T) {
	brief := &Brief{
		Version: 1, Goal: "g",
		Criteria: []BriefCriterion{{
			ID: "c1", StepID: "s1", Kind: "unit", Category: "correctness", Required: true,
			Expected: "works", Checks: []BriefCheck{{Type: "unit", Target: "login; rm -rf /"}},
			EvidenceRequirements: []string{"output"},
		}},
	}
	if _, err := MapBriefChecks(brief, loginWorkspace(t)); err == nil {
		t.Fatal("MapBriefChecks accepted a command-like target")
	}
}

package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func briefJSON(t *testing.T, mutate func(map[string]any)) string {
	t.Helper()
	body := map[string]any{
		"version": 1,
		"goal":    "Add retry with backoff",
		"context": map[string]any{
			"files": []any{map[string]any{"path": "a.txt", "why": "main file"}},
			"notes": "existing notes",
		},
		"steps": []any{map[string]any{
			"id": "s1", "title": "Extract retry helper", "detail": "move retry logic",
			"files": []any{"a.txt"}, "done_when": "helper has tests",
		}},
		"constraints": []any{"Do not change the public API"},
		"acceptance":  []any{"Honor Retry-After on 429"},
		"criteria": []any{map[string]any{
			"id": "c1", "step_id": "s1", "kind": "unit", "required": true,
			"expected": "The retry respects Retry-After", "evidence": "retry test result",
		}},
		"risks":     []any{map[string]any{"level": "med", "note": "Idempotency replay nearby"}},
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

func briefTestWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "b.txt"), []byte("world\n"), 0o644); err != nil {
		t.Fatalf("write b.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	return root
}

func TestParseBriefValidAndDropsUnsafePaths(t *testing.T) {
	root := briefTestWorkspace(t)
	raw := briefJSON(t, func(b map[string]any) {
		b["context"].(map[string]any)["files"] = []any{
			map[string]any{"path": "a.txt", "why": "allowed"},
			map[string]any{"path": ".env", "why": "protected"},
			map[string]any{"path": ".git/config", "why": "protected"},
			map[string]any{"path": "../escape.txt", "why": "escape"},
			map[string]any{"path": "sub/b.txt", "why": "allowed nested"},
			map[string]any{"path": "missing/x.txt", "why": "missing parent"},
		}
		b["steps"].([]any)[0].(map[string]any)["files"] = []any{"a.txt", ".env", "../escape.txt", "sub/b.txt", "missing/x.txt"}
	})
	brief, err := ParseBrief(raw, BriefValidationOptions{WorkspaceRoot: root, Verified: true})
	if err != nil {
		t.Fatalf("ParseBrief: %v", err)
	}
	if brief.Goal != "Add retry with backoff" || brief.Version != 1 || len(brief.Criteria) != 1 {
		t.Fatalf("brief = %+v", brief)
	}
	if len(brief.Context.Files) != 2 || brief.Context.Files[0].Path != "a.txt" || brief.Context.Files[1].Path != "sub/b.txt" {
		t.Fatalf("context files = %+v", brief.Context.Files)
	}
	if got := strings.Join(brief.Steps[0].Files, ","); got != "a.txt,sub/b.txt" {
		t.Fatalf("step files = %q", got)
	}
	if strings.Contains(raw, ".env") && strings.Contains(strings.Join(brief.Steps[0].Files, ","), ".env") {
		t.Fatal("protected path remained in Brief")
	}
}

func TestParseBriefEnforcesLimits(t *testing.T) {
	root := briefTestWorkspace(t)
	manySteps := make([]any, 0, MaxBriefSteps+1)
	for i := 0; i < MaxBriefSteps+1; i++ {
		manySteps = append(manySteps, map[string]any{"id": "s" + string(rune('a'+i)), "title": "step"})
	}
	manyFiles := make([]any, 0, MaxBriefContextFiles+1)
	for i := 0; i < MaxBriefContextFiles+1; i++ {
		manyFiles = append(manyFiles, map[string]any{"path": "a.txt", "why": "same"})
	}
	manyCriteria := make([]any, 0, MaxBriefCriteria+1)
	for i := 0; i < MaxBriefCriteria+1; i++ {
		manyCriteria = append(manyCriteria, map[string]any{
			"id": "c" + string(rune('a'+i)), "step_id": "s1", "kind": "unit", "required": true, "expected": "ok",
		})
	}
	cases := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{"too large", briefJSON(t, func(b map[string]any) {
			b["context"].(map[string]any)["notes"] = strings.Repeat("x", MaxBriefBytes)
		}), "16 KiB"},
		{"too many steps", briefJSON(t, func(b map[string]any) { b["steps"] = manySteps }), "20"},
		{"too many context files", briefJSON(t, func(b map[string]any) {
			b["context"].(map[string]any)["files"] = manyFiles
		}), "30"},
		{"too many criteria", briefJSON(t, func(b map[string]any) { b["criteria"] = manyCriteria }), "40"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseBrief(tc.raw, BriefValidationOptions{WorkspaceRoot: root}); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestParseBriefRejectsUnknownFieldsAndInvalidShape(t *testing.T) {
	root := briefTestWorkspace(t)
	cases := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{"top-level permissions", briefJSON(t, func(b map[string]any) {
			b["permissions"] = map[string]any{"mode": "full_disk"}
		}), "unknown field"},
		{"top-level tools", briefJSON(t, func(b map[string]any) {
			b["tools"] = []any{"run_command"}
		}), "unknown field"},
		{"skip approvals", briefJSON(t, func(b map[string]any) {
			b["skip_approvals"] = true
		}), "unknown field"},
		{"nested context extra field", briefJSON(t, func(b map[string]any) {
			b["context"].(map[string]any)["files"] = []any{map[string]any{"path": "a.txt", "why": "x", "write": true}}
		}), "unknown field"},
		{"nested step extra field", briefJSON(t, func(b map[string]any) {
			b["steps"].([]any)[0].(map[string]any)["run_command"] = "rm -rf"
		}), "unknown field"},
		{"missing expected", briefJSON(t, func(b map[string]any) {
			b["criteria"].([]any)[0].(map[string]any)["expected"] = "  "
		}), "expected"},
		{"duplicate step id", briefJSON(t, func(b map[string]any) {
			b["steps"] = []any{
				map[string]any{"id": "s1", "title": "one"},
				map[string]any{"id": "s1", "title": "two"},
			}
		}), "duplicate step"},
		{"duplicate criterion id", briefJSON(t, func(b map[string]any) {
			c1 := b["criteria"].([]any)[0].(map[string]any)
			c2 := map[string]any{"id": "c1", "step_id": "s1", "kind": "regression", "required": true, "expected": "ok"}
			b["criteria"] = []any{c1, c2}
		}), "duplicate criterion"},
		{"unknown step", briefJSON(t, func(b map[string]any) {
			b["criteria"].([]any)[0].(map[string]any)["step_id"] = "s9"
		}), "unknown step"},
		{"zero version", briefJSON(t, func(b map[string]any) { b["version"] = 0 }), "version"},
		{"empty goal", briefJSON(t, func(b map[string]any) { b["goal"] = " " }), "goal"},
		{"bad risk level", briefJSON(t, func(b map[string]any) {
			b["risks"] = []any{map[string]any{"level": "critical", "note": "x"}}
		}), "level"},
		{"empty question", briefJSON(t, func(b map[string]any) { b["questions"] = []any{" "} }), "questions"},
		{"not json", "not a brief", "JSON object"},
		{"trailing data", briefJSON(t, nil) + ` {}`, "trailing"},
		{"null", "null", "JSON object"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseBrief(tc.raw, BriefValidationOptions{WorkspaceRoot: root}); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestParseBriefVerifiedModeRequiresCriteria(t *testing.T) {
	root := briefTestWorkspace(t)
	raw := briefJSON(t, func(b map[string]any) { b["criteria"] = []any{} })
	if _, err := ParseBrief(raw, BriefValidationOptions{WorkspaceRoot: root, Verified: false}); err != nil {
		t.Fatalf("non-verified empty criteria should be allowed: %v", err)
	}
	if _, err := ParseBrief(raw, BriefValidationOptions{WorkspaceRoot: root, Verified: true}); err == nil || !strings.Contains(err.Error(), "criteria") {
		t.Fatalf("verified empty criteria err = %v", err)
	}
}

func TestParseBriefAcceptsFencedJSON(t *testing.T) {
	root := briefTestWorkspace(t)
	fenced := "```json\n" + briefJSON(t, nil) + "\n```"
	brief, err := ParseBrief(fenced, BriefValidationOptions{WorkspaceRoot: root})
	if err != nil || brief == nil || brief.Goal == "" {
		t.Fatalf("fenced Brief = %+v, err=%v", brief, err)
	}
}

func TestBuildPlannerSystemPromptIncludesContractAndPreviousBrief(t *testing.T) {
	prev := &Brief{Version: 1, Goal: "Original goal", Questions: []string{"Which file?"}}
	prompt := BuildPlannerSystemPrompt(PlannerPromptOptions{
		WorkspacePath: "/tmp/ws", WorkspaceName: "Demo", Mode: "build",
		Verified: true, PreviousBrief: prev,
	})
	for _, want := range []string{
		"ONE JSON object", "16 KiB", "read-only", "Previous Brief",
		"Original goal", "Which file?", "Do not weaken existing criteria",
		"never add fields such as permissions", "Verifier and Judge",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("planner prompt missing %q:\n%s", want, prompt)
		}
	}
}

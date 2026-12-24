package force

import (
	"context"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
)

func forceCorrectionBrief(t *testing.T, workspaceRoot string) *agent.Brief {
	t.Helper()
	raw := `{"version":1,"goal":"Fix two features","context":{"files":[],"notes":""},` +
		`"steps":[{"id":"s1","title":"Feature one","detail":"","files":["one.txt"],"done_when":""},{"id":"s2","title":"Feature two","detail":"","files":["two.txt"],"done_when":""}],` +
		`"constraints":[],"acceptance":[],"criteria":[` +
		`{"id":"c-one","step_id":"s1","kind":"unit","category":"correctness","required":true,"expected":"One works","check_type":"unit","evidence_requirements":["output"]},` +
		`{"id":"c-two","step_id":"s2","kind":"unit","category":"correctness","required":true,"expected":"Two works","check_type":"unit","evidence_requirements":["output"]}],` +
		`"risks":[],"questions":[]}`
	brief, err := agent.ParseBrief(raw, agent.BriefValidationOptions{WorkspaceRoot: workspaceRoot, Verified: true})
	if err != nil {
		t.Fatalf("ParseBrief: %v", err)
	}
	frozen, err := agent.FreezeBrief(brief)
	if err != nil {
		t.Fatalf("FreezeBrief: %v", err)
	}
	return frozen.Brief
}

func TestResolveCorrectionAssignmentsRoutesToOwningPrivates(t *testing.T) {
	env := newRuntimeTestEnv(t, "http://127.0.0.1:1")
	commitVerificationFixture(t, env.repo)
	memberIDs, _ := seedVerifyRun(t, env, "fr_correct", [][2]string{
		{"one.txt", "one fixed\n"},
		{"two.txt", "two fixed\n"},
	})
	brief := forceCorrectionBrief(t, env.repo)
	findings := []agent.ActionableFinding{
		{CorrectionFinding: agent.CorrectionFinding{CriterionID: "c-one", Status: agent.FindingStatusNotMet, Finding: "one is broken", Required: true, EvidenceRefs: []string{"vr#c-one:unit:1"}}},
		{CorrectionFinding: agent.CorrectionFinding{CriterionID: "c-two", Status: agent.FindingStatusNotMet, Finding: "two is broken", Required: true, EvidenceRefs: []string{"vr#c-two:unit:1"}}},
	}
	assignments, err := env.rt.ResolveCorrectionAssignments(context.Background(), "fr_correct", brief, findings)
	if err != nil {
		t.Fatalf("ResolveCorrectionAssignments: %v", err)
	}
	if len(assignments) != 2 {
		t.Fatalf("assignments = %+v, want two owning privates", assignments)
	}
	byMember := map[string]agent.CorrectionAssignment{}
	for _, a := range assignments {
		byMember[a.Target.MemberID] = a
		if a.Target.Kind != "private" || a.Target.Role != "private" {
			t.Fatalf("target = %+v", a.Target)
		}
	}
	if got := byMember[memberIDs[0]]; len(got.Findings) != 1 || got.Findings[0].CriterionID != "c-one" || got.Target.MemberName != "private-1" {
		t.Fatalf("private-1 assignment = %+v", got)
	}
	if got := byMember[memberIDs[1]]; len(got.Findings) != 1 || got.Findings[0].CriterionID != "c-two" || got.Target.MemberName != "private-2" {
		t.Fatalf("private-2 assignment = %+v", got)
	}
	prompt := BuildPrivateCorrectionPrompt("private-1", byMember[memberIDs[0]].Findings)
	for _, want := range []string{"private-1", "c-one", "one is broken", "Do not replay prior tool calls", "frozen Brief criteria"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("correction prompt missing %q: %s", want, prompt)
		}
	}
	// Captain is never a correction target.
	for _, a := range assignments {
		if a.Target.MemberName == "captain" || a.Target.MemberName == "major" {
			t.Fatalf("non-private correction target: %+v", a.Target)
		}
	}
}

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func evaluationBrief(t *testing.T, includeMobile bool) *Brief {
	t.Helper()
	criteria := []any{
		map[string]any{
			"id": "c-success", "step_id": "s1", "kind": "unit", "category": "correctness", "required": true,
			"expected": "Valid credentials sign in", "check_type": "unit", "evidence_requirements": []any{"success output"},
		},
		map[string]any{
			"id": "c-invalid", "step_id": "s1", "kind": "integration", "category": "edge_case", "required": true,
			"expected": "Invalid credentials rejected", "check_type": "integration", "evidence_requirements": []any{"invalid output"},
		},
		map[string]any{
			"id": "c-regression", "step_id": "s1", "kind": "unit", "category": "regression", "required": true,
			"expected": "Existing auth flows pass", "check_type": "unit", "evidence_requirements": []any{"regression output"},
		},
	}
	if includeMobile {
		criteria = append(criteria, map[string]any{
			"id": "c-mobile", "step_id": "s1", "kind": "unit", "category": "correctness", "required": true,
			"expected": "Login layout works on mobile", "check_type": "unit", "evidence_requirements": []any{"mobile layout evidence"},
		})
	}
	body := map[string]any{
		"version": 1, "goal": "Add login validation",
		"context":     map[string]any{"files": []any{}, "notes": ""},
		"steps":       []any{map[string]any{"id": "s1", "title": "Validate login", "detail": "", "files": []any{}, "done_when": "tests pass"}},
		"constraints": []any{}, "acceptance": []any{"Login works"}, "criteria": criteria,
		"risks": []any{}, "questions": []any{},
	}
	raw, _ := json.Marshal(body)
	brief, err := ParseBrief(string(raw), BriefValidationOptions{Verified: true})
	if err != nil {
		t.Fatalf("ParseBrief: %v", err)
	}
	frozen, err := FreezeBrief(brief)
	if err != nil {
		t.Fatalf("FreezeBrief: %v", err)
	}
	return frozen.Brief
}

func evaluationCandidate() CandidateIdentity {
	return CandidateIdentity{
		Kind: "workspace", WorkspaceID: "ws_1", BaseCommit: "abc123",
		CandidateDigest: "sha256:candidate", WorkingDiffDigest: "sha256:candidate",
	}
}

func evaluationEvidence(_ *testing.T, brief *Brief, statuses map[string]string, reportStatus string) *VerificationReport {
	candidate := evaluationCandidate()
	candidate.BriefVersion = brief.Version
	candidate.ObjectiveHash = ObjectiveHash(brief.Goal)
	candidate.CriteriaDigest = CriteriaDigest(brief.Criteria)
	report := &VerificationReport{
		ID: "vr_1", RunID: "run_1", Attempt: 1, BriefVersion: brief.Version,
		Candidate: candidate, Status: reportStatus,
		StartedAt: "2026-12-24T10:00:00.000Z", FinishedAt: "2026-12-24T10:00:01.000Z", DurationMS: 1000,
	}
	for i, criterion := range brief.Criteria {
		status := statuses[criterion.ID]
		if status == "" {
			status = EvidenceStatusPassed
		}
		check := EvidenceCheck{
			ID: fmt.Sprintf("%s:unit:%d", criterion.ID, i+1), CriterionID: criterion.ID, StepID: criterion.StepID,
			Attempt: 1, Category: criterionCategoryForScore(criterion), Required: criterion.Required,
			CheckType: CheckTypeUnit, Status: status, EvidenceRef: fmt.Sprintf("vr_1#%s:unit:%d", criterion.ID, i+1),
			CandidateDigest: candidate.CandidateDigest,
		}
		if status == EvidenceStatusPassed {
			exit := 0
			check.ExitCode = &exit
		}
		report.Checks = append(report.Checks, check)
	}
	return report
}

func assessmentFor(brief *Brief, statuses map[string]string, score float64) *JudgeAssessment {
	evidence := evaluationEvidence(nil, brief, map[string]string{}, VerificationStatusPassed)
	findings := make([]JudgeFinding, 0, len(brief.Criteria))
	for i, criterion := range brief.Criteria {
		status := FindingStatusMet
		if statuses != nil && statuses[criterion.ID] != "" {
			status = statuses[criterion.ID]
		}
		findings = append(findings, JudgeFinding{
			CriterionID: criterion.ID, Status: status, Finding: "Assessed " + criterion.Expected,
			EvidenceRefs: []string{evidence.Checks[i].EvidenceRef},
		})
	}
	return &JudgeAssessment{
		Summary: "All criteria assessed.", Findings: findings,
		Scores: &EvaluationScores{
			Correctness: floatPtr(score), EdgeCases: floatPtr(score), Coverage: floatPtr(score),
			CodeQuality: floatPtr(score), Regressions: floatPtr(score),
		},
	}
}

func floatPtr(v float64) *float64 { return &v }

func evaluationRequest(brief *Brief, evidence *VerificationReport) EvaluationRequest {
	return EvaluationRequest{
		RunID: "run_1", Attempt: 1, OriginalRequest: "Add login validation with forms",
		Brief: brief, Candidate: evaluationCandidate(), CandidateDiff: "diff --git a/login.ts b/login.ts\n+validate()",
		Evidence: evidence,
	}
}

func TestEvaluateJudgeAssessmentVerifiedAndScoresSupportedOnly(t *testing.T) {
	brief := evaluationBrief(t, false)
	evidence := evaluationEvidence(t, brief, nil, VerificationStatusPassed)
	assessment := assessmentFor(brief, nil, 95)
	report, err := EvaluateJudgeAssessment(evaluationRequest(brief, evidence), assessment)
	if err != nil {
		t.Fatalf("EvaluateJudgeAssessment: %v", err)
	}
	if report.Verdict != EvaluationVerdictVerified || len(report.Findings) != len(brief.Criteria) ||
		report.EvidenceID != "vr_1" || report.ObjectiveHash != ObjectiveHash(brief.Goal) ||
		report.CriteriaDigest != CriteriaDigest(brief.Criteria) {
		t.Fatalf("report = %+v", report)
	}
	// Scores are advisory and restricted to supported categories: no
	// regressions score because no regression criterion? (fixture has one),
	// all criteria are covered and diff exists, so all categories are kept.
	if report.Scores == nil || report.Scores.Correctness == nil || *report.Scores.Correctness != 95 ||
		report.Scores.Regressions == nil || report.Scores.Coverage == nil || *report.Scores.Coverage != 95 ||
		report.Scores.CodeQuality == nil {
		t.Fatalf("supported scores = %+v", report.Scores)
	}
}

func TestEvaluateJudgeAssessmentCatchesMissingRequirementDespiteGreenTests(t *testing.T) {
	brief := evaluationBrief(t, true)
	evidence := evaluationEvidence(t, brief, nil, VerificationStatusPassed) // all checks green
	assessment := assessmentFor(brief, map[string]string{"c-mobile": FindingStatusNotMet}, 100)
	report, err := EvaluateJudgeAssessment(evaluationRequest(brief, evidence), assessment)
	if err != nil {
		t.Fatalf("EvaluateJudgeAssessment: %v", err)
	}
	if report.Verdict != EvaluationVerdictFailed || !strings.Contains(report.Reason, "c-mobile") {
		t.Fatalf("missing requirement report = %+v", report)
	}
	if report.Scores == nil || report.Scores.Correctness == nil || *report.Scores.Correctness != 100 {
		t.Fatalf("advisory score should remain visible but not override verdict: %+v", report.Scores)
	}
}

func TestEvaluateJudgeAssessmentRejectsInventedOutdatedAndMalformedEvidence(t *testing.T) {
	brief := evaluationBrief(t, false)
	evidence := evaluationEvidence(t, brief, nil, VerificationStatusPassed)
	req := evaluationRequest(brief, evidence)

	// Invented evidence ref.
	invented := assessmentFor(brief, nil, 90)
	invented.Findings[0].EvidenceRefs = []string{"vr_1#does-not-exist"}
	if _, err := EvaluateJudgeAssessment(req, invented); err == nil || !strings.Contains(err.Error(), "invented evidence") {
		t.Fatalf("invented evidence err = %v", err)
	}

	// Evidence from another criterion (login passing test cannot establish a
	// different criterion).
	wrongCriterion := assessmentFor(brief, nil, 90)
	wrongCriterion.Findings[0].EvidenceRefs = []string{evidence.Checks[1].EvidenceRef}
	if _, err := EvaluateJudgeAssessment(req, wrongCriterion); err == nil || !strings.Contains(err.Error(), "belonging to criterion") {
		t.Fatalf("wrong criterion evidence err = %v", err)
	}

	// Outdated evidence: changed candidate digest / brief version / objective.
	outdated := *evidence
	outdated.Candidate = evidence.Candidate
	outdated.Candidate.CandidateDigest = "sha256:old"
	if _, err := EvaluateJudgeAssessment(evaluationRequest(brief, &outdated), assessmentFor(brief, nil, 90)); err == nil ||
		!strings.Contains(err.Error(), "different candidate") {
		t.Fatalf("outdated digest err = %v", err)
	}
	oldVersion := *evidence
	oldVersion.BriefVersion = 0
	if _, err := EvaluateJudgeAssessment(evaluationRequest(brief, &oldVersion), assessmentFor(brief, nil, 90)); err != nil {
		// zero is unspecified for older fixtures; explicit mismatching version fails below
		t.Fatalf("zero evidence version err = %v", err)
	}
	oldVersion.BriefVersion = 99
	if _, err := EvaluateJudgeAssessment(evaluationRequest(brief, &oldVersion), assessmentFor(brief, nil, 90)); err == nil ||
		!strings.Contains(err.Error(), "outdated") {
		t.Fatalf("outdated brief version err = %v", err)
	}
	oldObjective := *evidence
	oldObjective.Candidate.ObjectiveHash = ObjectiveHash("Old objective")
	if _, err := EvaluateJudgeAssessment(evaluationRequest(brief, &oldObjective), assessmentFor(brief, nil, 90)); err == nil ||
		!strings.Contains(err.Error(), "outdated") {
		t.Fatalf("outdated objective err = %v", err)
	}

	// Malformed assessments.
	for _, raw := range []string{
		`not json`,
		`{"summary":"x","findings":[{"criterion_id":"c-success","status":"met","finding":"x","evidence_refs":["` + evidence.Checks[0].EvidenceRef + `"]}],"extra":1}`,
		`{"summary":"x","findings":[{"criterion_id":"c-success","status":"maybe","finding":"x","evidence_refs":["` + evidence.Checks[0].EvidenceRef + `"]}]}`,
		`{"summary":"x","findings":[{"criterion_id":"c-success","status":"met","finding":"x","evidence_refs":["` + evidence.Checks[0].EvidenceRef + `"]},{"criterion_id":"c-success","status":"met","finding":"y","evidence_refs":["` + evidence.Checks[0].EvidenceRef + `"]}]}`,
		`{"summary":"x","findings":[{"criterion_id":"c-success","status":"met","finding":"x","evidence_refs":["` + evidence.Checks[0].EvidenceRef + `"]}],"scores":{"correctness":101}}`,
	} {
		if _, err := ParseJudgeAssessment(raw); err == nil {
			t.Fatalf("malformed assessment accepted: %s", raw)
		}
	}
	unknownCriterion := assessmentFor(brief, nil, 90)
	unknownCriterion.Findings[0].CriterionID = "c-unknown"
	if _, err := EvaluateJudgeAssessment(req, unknownCriterion); err == nil || !strings.Contains(err.Error(), "unknown criterion") {
		t.Fatalf("unknown criterion err = %v", err)
	}
}

func TestEvaluateJudgeAssessmentMissingCoverageIsIncomplete(t *testing.T) {
	brief := evaluationBrief(t, false)
	evidence := evaluationEvidence(t, brief, nil, VerificationStatusPassed)
	assessment := assessmentFor(brief, nil, 90)
	assessment.Findings = assessment.Findings[:len(assessment.Findings)-1]
	report, err := EvaluateJudgeAssessment(evaluationRequest(brief, evidence), assessment)
	if err != nil {
		t.Fatalf("EvaluateJudgeAssessment: %v", err)
	}
	if report.Verdict != EvaluationVerdictIncomplete || len(report.MissingCriteria) != 1 ||
		report.MissingCriteria[0] != brief.Criteria[len(brief.Criteria)-1].ID {
		t.Fatalf("missing coverage report = %+v", report)
	}
	// Coverage score is omitted when coverage is incomplete.
	if report.Scores != nil && report.Scores.Coverage != nil {
		t.Fatalf("coverage score should be omitted when findings are missing: %+v", report.Scores)
	}
}

func TestEvaluateJudgeAssessmentRequiredFailureAndBlockedOverrideHighScores(t *testing.T) {
	brief := evaluationBrief(t, false)
	// All required checks pass but Judge says one required criterion is
	// unverified -> incomplete, not verified.
	unverified := assessmentFor(brief, map[string]string{"c-invalid": FindingStatusUnverified}, 100)
	report, err := EvaluateJudgeAssessment(evaluationRequest(brief, evaluationEvidence(t, brief, nil, VerificationStatusPassed)), unverified)
	if err != nil || report.Verdict != EvaluationVerdictIncomplete {
		t.Fatalf("unverified report = %+v, err=%v", report, err)
	}

	// Go-recorded required failure overrides all "met" findings and score 100.
	failedEvidence := evaluationEvidence(t, brief, map[string]string{"c-invalid": EvidenceStatusFailed}, VerificationStatusFailed)
	failedReport, err := EvaluateJudgeAssessment(
		evaluationRequest(brief, failedEvidence), assessmentFor(brief, nil, 100))
	if err != nil {
		t.Fatalf("failed Evaluate: %v", err)
	}
	if failedReport.Verdict != EvaluationVerdictFailed {
		t.Fatalf("required failure verdict = %q, want failed (%+v)", failedReport.Verdict, failedReport)
	}

	// Denied check / policy violation -> blocked regardless of scores.
	blockedEvidence := evaluationEvidence(t, brief, map[string]string{"c-invalid": EvidenceStatusDenied}, VerificationStatusBlocked)
	blockedReport, err := EvaluateJudgeAssessment(
		evaluationRequest(brief, blockedEvidence), assessmentFor(brief, nil, 100))
	if err != nil {
		t.Fatalf("blocked Evaluate: %v", err)
	}
	if blockedReport.Verdict != EvaluationVerdictBlocked {
		t.Fatalf("blocked verdict = %q, want blocked (%+v)", blockedReport.Verdict, blockedReport)
	}

	// Cancellation is terminal.
	cancelEvidence := evaluationEvidence(t, brief, map[string]string{"c-success": EvidenceStatusCancelled}, VerificationStatusCancelled)
	cancelReport, err := EvaluateJudgeAssessment(
		evaluationRequest(brief, cancelEvidence), assessmentFor(brief, nil, 100))
	if err != nil || cancelReport.Verdict != EvaluationVerdictCancelled {
		t.Fatalf("cancelled report = %+v, err=%v", cancelReport, err)
	}
}

func TestRunJudgeUsesFreshReadOnlyContext(t *testing.T) {
	brief := evaluationBrief(t, false)
	evidence := evaluationEvidence(t, brief, nil, VerificationStatusPassed)
	req := evaluationRequest(brief, evidence)
	assessment := assessmentFor(brief, nil, 88)
	rawAssessment, _ := json.Marshal(assessment)

	var requested struct {
		Messages []Message `json:"messages"`
		Tools    []any     `json:"tools"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&requested)
		w.Header().Set("Content-Type", "text/event-stream")
		frame, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{
				"delta":         map[string]any{"content": string(rawAssessment)},
				"finish_reason": "stop",
			}},
		})
		fmt.Fprintf(w, "data: %s\n\ndata: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5}}\n\ndata: [DONE]\n\n", frame)
	}))
	defer srv.Close()
	client := testClient()
	client.MaxRetries = 0
	orch := NewOrchestrator(client, toolsRegistryForEvaluation())
	var events []Event
	var modelCalls []ModelCallRecord
	report, err := RunJudge(context.Background(), JudgeRunRequest{
		EvaluationRequest: req,
		Orchestrator:      orch,
		ProviderBaseURL:   srv.URL + "/v1",
		Model:             "judge-model",
		SessionID:         "sess_judge",
		OnModelCall:       func(rec ModelCallRecord) { modelCalls = append(modelCalls, rec) },
		OnEvent:           func(ev Event) { events = append(events, ev) },
	})
	if err != nil {
		t.Fatalf("RunJudge: %v", err)
	}
	if report.Verdict != EvaluationVerdictVerified || report.Scores == nil || report.Scores.Correctness == nil {
		t.Fatalf("report = %+v", report)
	}
	if len(requested.Tools) != 0 {
		t.Fatalf("Judge was advertised tools: %+v", requested.Tools)
	}
	if len(requested.Messages) != 2 {
		t.Fatalf("Judge context messages = %d, want fresh system+user only: %+v", len(requested.Messages), requested.Messages)
	}
	system := requested.Messages[0].Content
	user := requested.Messages[1].Content
	for _, want := range []string{"read-only Judge", "verification evidence", "not provided"} {
		if !strings.Contains(system, want) {
			t.Fatalf("Judge system prompt missing %q: %s", want, system)
		}
	}
	for _, want := range []string{
		"Add login validation with forms", "c-success", "c-invalid",
		"diff --git a/login.ts b/login.ts", "vr_1#c-success:unit:1", "Verification evidence report",
	} {
		if !strings.Contains(user, want) {
			t.Fatalf("Judge user prompt missing %q: %s", want, user)
		}
	}
	var sawJudgeStart, sawJudgeEnd bool
	for _, ev := range events {
		if ev.Type == "role_start" && ev.Role == ModelRoleJudge {
			sawJudgeStart = true
		}
		if ev.Type == "role_end" && ev.Role == ModelRoleJudge {
			sawJudgeEnd = true
		}
	}
	if !sawJudgeStart || !sawJudgeEnd {
		t.Fatalf("Judge role events missing: %+v", events)
	}
	if len(modelCalls) == 0 || modelCalls[0].SessionID != "sess_judge" || modelCalls[0].ParentRunID != req.RunID ||
		modelCalls[0].Role != ModelRoleJudge {
		t.Fatalf("Judge model call metadata = %+v", modelCalls)
	}
}

// Avoid importing extra test helpers just for an empty registry.
func toolsRegistryForEvaluation() *tools.Registry { return tools.NewRegistry() }

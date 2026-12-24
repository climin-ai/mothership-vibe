package services

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

func reportTestBrief(t *testing.T) *agent.Brief {
	t.Helper()
	raw := `{"version":1,"goal":"Fix login","context":{"files":[],"notes":""},` +
		`"steps":[{"id":"s1","title":"Login","detail":"","files":[],"done_when":""}],` +
		`"constraints":[],"acceptance":[],"criteria":[` +
		`{"id":"c1","step_id":"s1","kind":"unit","category":"correctness","required":true,"expected":"Valid credentials sign in","check_type":"unit","evidence_requirements":["test output"]},` +
		`{"id":"c2","step_id":"s1","kind":"unit","category":"regression","required":true,"expected":"Mobile layout works","check_type":"unit","evidence_requirements":["layout evidence"]}],` +
		`"risks":[],"questions":[]}`
	brief, err := agent.ParseBrief(raw, agent.BriefValidationOptions{Verified: true})
	if err != nil {
		t.Fatalf("ParseBrief: %v", err)
	}
	frozen, err := agent.FreezeBrief(brief)
	if err != nil {
		t.Fatalf("FreezeBrief: %v", err)
	}
	return frozen.Brief
}

func reportTestEvidence(t *testing.T, brief *agent.Brief, candidate agent.CandidateIdentity, statuses map[string]string) *agent.VerificationReport {
	t.Helper()
	candidate.BriefVersion = brief.Version
	candidate.ObjectiveHash = agent.ObjectiveHash(brief.Goal)
	candidate.CriteriaDigest = agent.CriteriaDigest(brief.Criteria)
	report := &agent.VerificationReport{
		ID: "vr_report", RunID: "run_report", Attempt: 1, BriefVersion: brief.Version,
		Candidate: candidate, Status: agent.VerificationStatusPassed,
		StartedAt: "2026-12-24T10:00:00.000Z", FinishedAt: "2026-12-24T10:00:01.000Z", DurationMS: 1000,
	}
	for _, criterion := range brief.Criteria {
		status := agent.EvidenceStatusPassed
		if statuses != nil && statuses[criterion.ID] != "" {
			status = statuses[criterion.ID]
		}
		check := agent.EvidenceCheck{
			ID: criterion.ID + ":unit:1", CriterionID: criterion.ID, StepID: criterion.StepID,
			Attempt: 1, Required: criterion.Required, CheckType: agent.CheckTypeUnit, Status: status,
			EvidenceRef: "vr_report#" + criterion.ID + ":unit:1", CandidateDigest: candidate.CandidateDigest,
		}
		if status == agent.EvidenceStatusPassed {
			exit := 0
			check.ExitCode = &exit
		} else {
			report.Status = agent.VerificationStatusFailed
			check.Reason = "check failed"
		}
		report.Checks = append(report.Checks, check)
	}
	return report
}

func reportTestEvaluation(t *testing.T, brief *agent.Brief, evidence *agent.VerificationReport, findingStatuses map[string]string, summary string) *agent.EvaluationReport {
	t.Helper()
	req := agent.EvaluationRequest{
		RunID: "run_report", Attempt: 1, OriginalRequest: "Fix login", Brief: brief,
		Candidate: evidence.Candidate, CandidateDiff: "diff --git a/login.ts b/login.ts\n+fix",
		Evidence: evidence,
	}
	findings := make([]agent.JudgeFinding, 0, len(brief.Criteria))
	for _, criterion := range brief.Criteria {
		status := agent.FindingStatusMet
		if findingStatuses != nil && findingStatuses[criterion.ID] != "" {
			status = findingStatuses[criterion.ID]
		}
		ref := ""
		for _, check := range evidence.Checks {
			if check.CriterionID == criterion.ID {
				ref = check.EvidenceRef
			}
		}
		findings = append(findings, agent.JudgeFinding{
			CriterionID: criterion.ID, Status: status, Finding: "Assessed " + criterion.ID, EvidenceRefs: []string{ref},
		})
	}
	report, err := agent.EvaluateJudgeAssessment(req, &agent.JudgeAssessment{Summary: summary, Findings: findings})
	if err != nil {
		t.Fatalf("EvaluateJudgeAssessment: %v", err)
	}
	return report
}

func reportTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newReportTestEnv(t *testing.T) (*db.Queries, *SnapshotService, *ReportsService, string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(context.Background(), conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	q := db.NewQueries(conn)
	ctx := context.Background()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	reportTestGit(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "login.ts"), []byte("export function login() {}\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	reportTestGit(t, repo, "add", "-A")
	reportTestGit(t, repo, "commit", "-q", "-m", "initial")
	now := reportNow()
	if err := q.CreateWorkspace(ctx, &db.Workspace{
		ID: "ws_report", Name: "app", Slug: "app", LocalPath: repo,
		DefaultBranch: "main", IsGitRepo: true, DefaultPermissionMode: "folder_jail",
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	wsID := "ws_report"
	if err := q.CreateSession(ctx, &db.Session{
		ID: "sess_report", WorkspaceID: &wsID, Kind: "code", Title: "Report", ModelID: "m",
		Mode: "build", CreatedAt: now, UpdatedAt: now, LastActivityAt: now,
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := q.CreateRun(ctx, &db.RunRecord{
		ID: "run_report", SessionID: "sess_report", ModelID: "m", Status: "completed",
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	for _, prov := range []struct{ id, name, slug string }{
		{"prov_a", "Provider A", "report-a"}, {"prov_b", "Provider B", "report-b"},
	} {
		if err := q.CreateProvider(ctx, &db.Provider{
			ID: prov.id, Name: prov.name, Slug: prov.slug, BaseURL: "http://127.0.0.1:1/v1",
			DefaultModel: "m", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("CreateProvider(%s): %v", prov.id, err)
		}
	}
	snapshots := NewSnapshotService(q)
	return q, snapshots, NewReportsService(q, snapshots), repo, wsID
}

func TestReportCreatePersistsReviewReopensAndStaleCandidateRejects(t *testing.T) {
	q, snapshots, svc, repo, wsID := newReportTestEnv(t)
	ctx := context.Background()
	// Make a working-tree candidate diff (untracked file) and pin it.
	if err := os.WriteFile(filepath.Join(repo, "new.ts"), []byte("export const x = 1\n"), 0o644); err != nil {
		t.Fatalf("write new.ts: %v", err)
	}
	diff, err := snapshots.Diff(ctx, wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	candidate := agent.CandidateIdentity{
		Kind: "workspace", WorkspaceID: wsID, BaseCommit: diff.Head,
		CandidateDigest: diff.SnapshotID, WorkingDiffDigest: diff.SnapshotID,
	}
	brief := reportTestBrief(t)
	evidence := reportTestEvidence(t, brief, candidate, nil)
	evaluation := reportTestEvaluation(t, brief, evidence, nil, "All criteria verified.")
	// Seed usage rows: a failed primary and a fallback call with priced cost.
	provPrimary, provFallback := "prov_a", "prov_b"
	cost := 0.25
	if err := q.CreateModelCall(ctx, &db.ModelCallRecord{
		ID: "mc_primary", SessionID: "sess_report", ParentRunID: "run_report", Role: "executor", Attempt: 1,
		ProviderID: &provPrimary, ModelID: "primary", Status: "failed", InputTokens: 10, OutputTokens: 1,
	}); err != nil {
		t.Fatalf("CreateModelCall primary: %v", err)
	}
	if err := q.CreateModelCall(ctx, &db.ModelCallRecord{
		ID: "mc_fallback", SessionID: "sess_report", ParentRunID: "run_report", Role: "executor", Attempt: 1,
		ProviderID: &provFallback, ModelID: "fallback", Status: "completed", InputTokens: 20, OutputTokens: 5,
		CostUSD: &cost,
	}); err != nil {
		t.Fatalf("CreateModelCall fallback: %v", err)
	}
	// Correct the fallback relationship to the primary call id.
	if _, err := q.DB().ExecContext(ctx, `UPDATE model_calls SET fallback_of_call_id = 'mc_primary' WHERE id = 'mc_fallback'`); err != nil {
		t.Fatalf("fix fallback relation: %v", err)
	}
	corrections := &ReportCorrections{
		Limit: 2, Used: 1, Remaining: 1, StopReason: agent.CorrectionStopExhausted,
		Events: []agent.CorrectionEvent{{
			ID: "cor_1", RunID: "run_report", Attempt: 1, BriefVersion: brief.Version,
			Status: agent.CorrectionStatusStopped, Reason: agent.CorrectionStopNoProgress,
			CorrectionLimit: 2, CorrectionsUsed: 1, CorrectionsRemaining: 1,
			Findings: []agent.CorrectionFinding{}, Assignments: []agent.CorrectionAssignment{},
			StartedAt: "2026-12-24T10:00:00.000Z",
		}},
	}
	report, err := svc.Create(ctx, ReportInput{
		Kind: ReportKindCode, SessionID: "sess_report", RunID: "run_report",
		WorkspaceID: wsID, SnapshotID: diff.SnapshotID, Goal: brief.Goal,
		Brief: brief, Candidate: candidate,
		CandidateDiff: "diff --git a/new.ts b/new.ts\n+export const x = 1",
		ChangedFiles:  []string{"new.ts"}, Evidence: evidence, Evaluation: evaluation,
		Corrections: corrections,
	})
	if err != nil {
		t.Fatalf("Create report: %v", err)
	}
	if report.Status != ReportStatusPassed || report.VerdictValid != true || report.Stale ||
		len(report.Criteria) != 2 || len(report.MissingChecks) != 0 ||
		report.Criteria[0].Status != agent.FindingStatusMet || len(report.Criteria[0].Checks) != 1 ||
		report.Evaluation == nil || report.Evaluation.Verdict != agent.EvaluationVerdictVerified ||
		report.Corrections.Limit != 2 || report.Corrections.Used != 1 || report.Corrections.Remaining != 1 ||
		report.Corrections.StopReason != agent.CorrectionStopExhausted ||
		len(report.FallbackCalls) != 1 || report.FallbackCalls[0].Source == nil ||
		report.FallbackCalls[0].Source.ModelID != "primary" || report.FallbackCalls[0].Destination.ModelID != "fallback" {
		t.Fatalf("created report = %+v", report)
	}
	var fallbackCall *ReportUsageCall
	for i := range report.Usage.Calls {
		if report.Usage.Calls[i].ID == "mc_fallback" {
			fallbackCall = &report.Usage.Calls[i]
		}
	}
	if report.Usage.InputTokens != 30 || report.Usage.OutputTokens != 6 ||
		report.Usage.CostUSD == nil || *report.Usage.CostUSD != 0.25 ||
		len(report.Usage.Calls) != 2 || fallbackCall == nil || fallbackCall.FallbackOfCallID != "mc_primary" {
		t.Fatalf("report usage = %+v", report.Usage)
	}

	// Reopen after restart with fresh handles.
	restartedQ := db.NewQueries(q.DB())
	restarted := NewReportsService(restartedQ, NewSnapshotService(restartedQ))
	reopened, err := restarted.Get(ctx, report.ID)
	if err != nil {
		t.Fatalf("Get after restart: %v", err)
	}
	if reopened.ID != report.ID || reopened.Review.Status != ReviewStatusPending ||
		reopened.Status != ReportStatusPassed || reopened.Candidate.CandidateDigest != diff.SnapshotID {
		t.Fatalf("reopened report = %+v", reopened)
	}
	list, err := restarted.ListBySession(ctx, "sess_report")
	if err != nil || len(list) != 1 || list[0].ID != report.ID {
		t.Fatalf("ListBySession = %+v err=%v", list, err)
	}

	// Accept records the decision only — workspace files, status and HEAD stay
	// exactly as they were (no commit, push or apply).
	headBefore := reportTestGit(t, repo, "rev-parse", "HEAD")
	statusBefore := reportTestGit(t, repo, "status", "--porcelain")
	accepted, err := restarted.Review(ctx, report.ID, ReviewActionAccept, "Looks good")
	if err != nil {
		t.Fatalf("Review accept: %v", err)
	}
	if accepted.Review.Status != ReviewStatusAccepted || accepted.Review.Note != "Looks good" || accepted.Review.ReviewedAt == "" {
		t.Fatalf("accepted report = %+v", accepted.Review)
	}
	if headAfter := reportTestGit(t, repo, "rev-parse", "HEAD"); headAfter != headBefore {
		t.Fatalf("acceptance changed HEAD: %s -> %s", headBefore, headAfter)
	}
	if statusAfter := reportTestGit(t, repo, "status", "--porcelain"); statusAfter != statusBefore {
		t.Fatalf("acceptance changed workspace status: %q -> %q", statusBefore, statusAfter)
	}
	// Reopen yet again: the review state persisted.
	reopenedAgain, err := NewReportsService(restartedQ, NewSnapshotService(restartedQ)).Get(ctx, report.ID)
	if err != nil || reopenedAgain.Review.Status != ReviewStatusAccepted || reopenedAgain.Review.Note != "Looks good" {
		t.Fatalf("reopened review = %+v err=%v", reopenedAgain, err)
	}

	// A changed workspace diff invalidates the verdict and rejects review.
	if err := os.WriteFile(filepath.Join(repo, "new.ts"), []byte("export const x = 2\n"), 0o644); err != nil {
		t.Fatalf("modify new.ts: %v", err)
	}
	stale, err := restarted.Get(ctx, report.ID)
	if err != nil {
		t.Fatalf("Get stale: %v", err)
	}
	if !stale.Stale || stale.VerdictValid || stale.StaleReason != "diff_changed" {
		t.Fatalf("stale report = %+v", stale)
	}
	_, err = restarted.Review(ctx, report.ID, ReviewActionRequestChanges, "Please revise")
	var se *ServiceError
	if !errors.As(err, &se) || !errors.Is(se.Kind, ErrConflict) {
		t.Fatalf("stale review err = %v", err)
	}
	if details, _ := se.Details["stale_reason"].(string); details != "diff_changed" {
		t.Fatalf("stale details = %+v", se.Details)
	}
	// The stored review remains the last valid decision and was not overwritten.
	afterStale, _ := restarted.Get(ctx, report.ID)
	if afterStale.Review.Status != ReviewStatusAccepted {
		t.Fatalf("stale report overwrote review: %+v", afterStale.Review)
	}
}

func TestReportFailedAndIncompleteStatesExplainMissingChecks(t *testing.T) {
	_, _, svc, _, _ := newReportTestEnv(t)
	ctx := context.Background()
	brief := reportTestBrief(t)
	candidate := agent.CandidateIdentity{Kind: "workspace", CandidateDigest: "sha256:cand"}
	evidence := reportTestEvidence(t, brief, candidate, map[string]string{"c2": agent.EvidenceStatusFailed})
	evaluation := reportTestEvaluation(t, brief, evidence, map[string]string{"c2": agent.FindingStatusNotMet}, "Mobile layout missing despite green login tests.")
	failed, err := svc.Create(ctx, ReportInput{
		Kind: ReportKindCode, Goal: brief.Goal, Brief: brief, Candidate: candidate,
		Evidence: evidence, Evaluation: evaluation,
	})
	if err != nil {
		t.Fatalf("Create failed report: %v", err)
	}
	if failed.Status != ReportStatusFailed || failed.Reason == "" ||
		len(failed.MissingChecks) != 1 || failed.MissingChecks[0].CriterionID != "c2" ||
		failed.MissingChecks[0].Status != agent.EvidenceStatusFailed ||
		failed.Criteria[1].Status != agent.FindingStatusNotMet || failed.VerdictValid != true {
		t.Fatalf("failed report = %+v", failed)
	}

	// Evidence passed but no Judge finding / evidence missing => incomplete,
	// with missing checks explained in text.
	incomplete, err := svc.Create(ctx, ReportInput{
		Kind: ReportKindCode, Goal: brief.Goal, Brief: brief, Candidate: candidate,
		Evidence: nil, Evaluation: nil,
	})
	if err != nil {
		t.Fatalf("Create incomplete report: %v", err)
	}
	if incomplete.Status != ReportStatusIncomplete || len(incomplete.MissingChecks) != 2 ||
		incomplete.MissingChecks[0].Status != agent.EvidenceStatusUnavailable ||
		!strings.Contains(incomplete.Reason, "unavailable") || incomplete.Evaluation != nil {
		t.Fatalf("incomplete report = %+v", incomplete)
	}
	// Missing coverage from the Judge (only one finding) is incomplete too.
	partialEvidence := reportTestEvidence(t, brief, candidate, nil)
	req := agent.EvaluationRequest{
		RunID: "run_report", Attempt: 1, OriginalRequest: "Fix login", Brief: brief,
		Candidate: candidate, CandidateDiff: "diff", Evidence: partialEvidence,
	}
	partial, err := agent.EvaluateJudgeAssessment(req, &agent.JudgeAssessment{
		Summary: "Partial",
		Findings: []agent.JudgeFinding{{
			CriterionID: "c1", Status: agent.FindingStatusMet, Finding: "ok",
			EvidenceRefs: []string{partialEvidence.Checks[0].EvidenceRef},
		}},
	})
	if err != nil {
		t.Fatalf("partial evaluation: %v", err)
	}
	missingJudgment, err := svc.Create(ctx, ReportInput{
		Kind: ReportKindCode, Goal: brief.Goal, Brief: brief, Candidate: candidate,
		Evidence: partialEvidence, Evaluation: partial,
	})
	if err != nil {
		t.Fatalf("Create missing-judgment report: %v", err)
	}
	if missingJudgment.Status != ReportStatusIncomplete || missingJudgment.Criteria[1].Missing != true ||
		len(missingJudgment.MissingChecks) < 1 {
		t.Fatalf("missing-judgment report = %+v", missingJudgment)
	}
}

func TestReportValidationErrorsAndFallbackCallEventShapes(t *testing.T) {
	_, _, svc, _, _ := newReportTestEnv(t)
	ctx := context.Background()
	if _, err := svc.Create(ctx, ReportInput{Kind: ReportKindCode}); err == nil {
		t.Fatal("expected candidate validation error")
	}
	if _, err := svc.Get(ctx, "rep_missing"); err == nil {
		t.Fatal("expected not found")
	}
	if _, err := svc.Review(ctx, "rep_missing", "bogus", ""); err == nil {
		t.Fatal("expected validation error")
	}
	// Report payload marshals to the shared report JSON shape (strict keys).
	report, err := svc.Create(ctx, ReportInput{
		Kind: ReportKindCode, Goal: "goal", Candidate: agent.CandidateIdentity{Kind: "workspace", CandidateDigest: "sha256:x"},
		FallbackEvents: []agent.FallbackEvent{{
			Role:        agent.ModelRoleExecutor,
			Source:      agent.FallbackEndpoint{ProviderID: "p1", ModelID: "m1"},
			Destination: agent.FallbackEndpoint{ProviderID: "p2", ModelID: "m2"},
			Reason:      agent.FallbackReasonConnection,
		}},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(report.FallbackCalls) != 1 || report.FallbackCalls[0].Reason != agent.FallbackReasonConnection ||
		report.FallbackCalls[0].Source.ProviderID != "p1" || report.FallbackCalls[0].Skipped {
		t.Fatalf("fallback calls = %+v", report.FallbackCalls)
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal report: %v", err)
	}
	if decoded["status"] != ReportStatusIncomplete || decoded["verdict_valid"] != true {
		t.Fatalf("report payload = %+v", decoded)
	}
}

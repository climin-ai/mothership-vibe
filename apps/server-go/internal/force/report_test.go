package force

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func forceReportBrief(t *testing.T) *agent.Brief {
	t.Helper()
	raw := `{"version":1,"goal":"Fix two features","context":{"files":[],"notes":""},` +
		`"steps":[{"id":"s1","title":"Feature one","detail":"","files":["one.txt"],"done_when":""},{"id":"s2","title":"Feature two","detail":"","files":["two.txt"],"done_when":""}],` +
		`"constraints":[],"acceptance":[],"criteria":[` +
		`{"id":"c-one","step_id":"s1","kind":"unit","category":"correctness","required":true,"expected":"One works","check_type":"unit","evidence_requirements":["output"]},` +
		`{"id":"c-two","step_id":"s2","kind":"unit","category":"correctness","required":true,"expected":"Two works","check_type":"unit","evidence_requirements":["output"]}],` +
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

func TestForceReportBuildsReviewReopensStalesAndNeverApplies(t *testing.T) {
	env := newRuntimeTestEnv(t, "http://127.0.0.1:1")
	commitVerificationFixture(t, env.repo)
	memberIDs, branches := seedVerifyRun(t, env, "fr_report", [][2]string{
		{"one.txt", "one\n"},
		{"two.txt", "two\n"},
	})
	ctx := context.Background()
	brief := forceReportBrief(t)
	if err := env.rt.persistBriefMarker(ctx, "sess_v_major", "fr_report", brief, true); err != nil {
		t.Fatalf("persistBriefMarker: %v", err)
	}
	if _, err := env.q.SetForceRunVerdict(ctx, "fr_report", "pass"); err != nil {
		t.Fatalf("SetForceRunVerdict: %v", err)
	}

	report, err := env.rt.BuildReport(ctx, "fr_report", memberIDs)
	if err != nil {
		t.Fatalf("BuildReport: %v", err)
	}
	if report.Kind != services.ReportKindForce || report.ForceRunID != "fr_report" ||
		report.SessionID != "sess_v_major" || report.WorkspaceID != "ws_1" ||
		report.Goal != "verify candidate" || report.BriefVersion != brief.Version ||
		report.CaptainVerdict != "pass" || report.Status != services.ReportStatusIncomplete ||
		report.VerdictValid != true || report.Stale {
		t.Fatalf("force report = %+v", report)
	}
	if report.Candidate.Kind != "force" || report.Candidate.CandidateDigest == "" ||
		len(report.Candidate.Branches) != 2 || len(report.Selection.WorkerIDs) != 2 ||
		report.Selection.Digest == "" {
		t.Fatalf("force report candidate/selection = %+v / %+v", report.Candidate, report.Selection)
	}
	if len(report.ChangedFiles) != 2 || report.ChangedFiles[0] != "one.txt" || report.ChangedFiles[1] != "two.txt" {
		t.Fatalf("changed files = %+v", report.ChangedFiles)
	}
	if !strings.Contains(report.CandidateDiff, "one.txt") || !strings.Contains(report.CandidateDiff, "+one") ||
		!strings.Contains(report.CandidateDiff, "two.txt") || !strings.Contains(report.CandidateDiff, "+two") {
		t.Fatalf("candidate diff = %q", report.CandidateDiff)
	}
	if len(report.Criteria) != 2 || len(report.MissingChecks) != 2 ||
		report.Criteria[0].Status != agent.FindingStatusUnverified ||
		!strings.Contains(report.Reason, "unavailable") {
		t.Fatalf("criteria/missing = %+v / %+v reason=%q", report.Criteria, report.MissingChecks, report.Reason)
	}
	// Brief marker plus report marker in coordinator session; no Apply occurred.
	for _, path := range []string{"one.txt", "two.txt"} {
		if _, err := os.Stat(filepath.Join(env.repo, path)); !os.IsNotExist(err) {
			t.Fatalf("Force report applied %s to workspace", path)
		}
	}
	if out := runGit(t, env.repo, "status", "--porcelain"); out != "" {
		t.Fatalf("Force report mutated workspace: %q", out)
	}

	// Reopen after a fresh service/query handle and accept; acceptance records
	// the decision only and never applies/commits.
	restarted := services.NewReportsService(env.q, services.NewSnapshotService(env.q))
	reopened, err := restarted.Get(ctx, report.ID)
	if err != nil || reopened.ID != report.ID || reopened.Review.Status != services.ReviewStatusPending {
		t.Fatalf("reopen = %+v err=%v", reopened, err)
	}
	accepted, err := restarted.Review(ctx, report.ID, services.ReviewActionAccept, "Reviewed")
	if err != nil || accepted.Review.Status != services.ReviewStatusAccepted {
		t.Fatalf("accept = %+v err=%v", accepted, err)
	}
	if out := runGit(t, env.repo, "status", "--porcelain"); out != "" {
		t.Fatalf("acceptance applied workspace changes: %q", out)
	}
	for _, path := range []string{"one.txt", "two.txt"} {
		if _, err := os.Stat(filepath.Join(env.repo, path)); !os.IsNotExist(err) {
			t.Fatalf("acceptance applied %s to workspace", path)
		}
	}

	// A changed selection invalidates the verdict and makes the old report reject
	// further review actions.
	subset, err := env.rt.BuildReport(ctx, "fr_report", memberIDs[:1])
	if err != nil {
		t.Fatalf("BuildReport subset: %v", err)
	}
	if subset.ID == report.ID || len(subset.Selection.WorkerIDs) != 1 || subset.Selection.WorkerIDs[0] != memberIDs[0] {
		t.Fatalf("subset report = %+v", subset.Selection)
	}
	oldAfterSelection, err := restarted.Get(ctx, report.ID)
	if err != nil || !oldAfterSelection.Stale || oldAfterSelection.VerdictValid || oldAfterSelection.StaleReason != "selection_changed" {
		t.Fatalf("old report after selection change = %+v err=%v", oldAfterSelection, err)
	}
	_, err = restarted.Review(ctx, report.ID, services.ReviewActionRequestChanges, "Change it")
	var se *services.ServiceError
	if !errors.As(err, &se) || !errors.Is(se.Kind, services.ErrConflict) {
		t.Fatalf("stale selection review err = %v", err)
	}

	// A changed branch tip/diff invalidates the subset report too.
	wt := filepath.Join(t.TempDir(), "change-branch")
	runGit(t, env.repo, "worktree", "add", "-q", wt, branches[0])
	writeRepoFile(t, wt, "one.txt", "one changed\n")
	runGit(t, wt, "add", "-A")
	runGit(t, wt, "commit", "-q", "-m", "correction commit")
	runGit(t, env.repo, "worktree", "remove", "--force", wt)
	afterDiff, err := restarted.Get(ctx, subset.ID)
	if err != nil || !afterDiff.Stale || afterDiff.StaleReason != "diff_changed" || afterDiff.VerdictValid {
		t.Fatalf("subset report after diff change = %+v err=%v", afterDiff, err)
	}
	_, err = restarted.Review(ctx, subset.ID, services.ReviewActionAccept, "")
	if !errors.As(err, &se) || !errors.Is(se.Kind, services.ErrConflict) {
		t.Fatalf("stale diff review err = %v", err)
	}
	if out := runGit(t, env.repo, "status", "--porcelain"); out != "" {
		t.Fatalf("stale review mutated workspace: %q", out)
	}
}

func TestForceReportPassFailStatesAndConflict(t *testing.T) {
	env := newRuntimeTestEnv(t, "http://127.0.0.1:1")
	commitVerificationFixture(t, env.repo)
	ctx := context.Background()

	passIDs, _ := seedVerifyRun(t, env, "fr_pass", [][2]string{{"one.txt", "one\n"}})
	if _, err := env.q.SetForceRunVerdict(ctx, "fr_pass", "pass"); err != nil {
		t.Fatalf("SetForceRunVerdict pass: %v", err)
	}
	passed, err := env.rt.BuildReport(ctx, "fr_pass", passIDs)
	if err != nil {
		t.Fatalf("BuildReport pass: %v", err)
	}
	if passed.Status != services.ReportStatusPassed || passed.CaptainVerdict != "pass" || passed.VerdictValid != true {
		t.Fatalf("passed report = %+v", passed)
	}

	failEnv := newRuntimeTestEnv(t, "http://127.0.0.1:1")
	commitVerificationFixture(t, failEnv.repo)
	failIDs, _ := seedVerifyRun(t, failEnv, "fr_fail", [][2]string{{"one.txt", "one\n"}})
	if _, err := failEnv.q.SetForceRunVerdict(ctx, "fr_fail", "fail"); err != nil {
		t.Fatalf("SetForceRunVerdict fail: %v", err)
	}
	failed, err := failEnv.rt.BuildReport(ctx, "fr_fail", failIDs)
	if err != nil {
		t.Fatalf("BuildReport fail: %v", err)
	}
	if failed.Status != services.ReportStatusFailed || failed.CaptainVerdict != "fail" {
		t.Fatalf("failed report = %+v", failed)
	}

	conflictEnv := newRuntimeTestEnv(t, "http://127.0.0.1:1")
	commitVerificationFixture(t, conflictEnv.repo)
	conflictIDs, _ := seedVerifyRun(t, conflictEnv, "fr_conf", [][2]string{
		{"shared.txt", "one\n"},
		{"shared.txt", "two\n"},
	})
	_, err = conflictEnv.rt.BuildReport(ctx, "fr_conf", conflictIDs)
	var se *services.ServiceError
	if !errors.As(err, &se) || !errors.Is(se.Kind, services.ErrConflict) {
		t.Fatalf("conflict BuildReport err = %v", err)
	}
	if out := runGit(t, conflictEnv.repo, "status", "--porcelain"); out != "" {
		t.Fatalf("conflict report mutated workspace: %q", out)
	}
}

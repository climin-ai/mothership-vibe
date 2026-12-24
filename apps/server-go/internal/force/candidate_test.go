package force

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func createCandidateBranch(t *testing.T, repo, branch, rel, content string) {
	t.Helper()
	head := runGit(t, repo, "rev-parse", "HEAD")
	runGit(t, repo, "branch", branch, head)
	wt := filepath.Join(t.TempDir(), "wt")
	runGit(t, repo, "worktree", "add", "-q", wt, branch)
	writeRepoFile(t, wt, rel, content)
	runGit(t, wt, "add", "-A")
	runGit(t, wt, "commit", "-q", "-m", "work on "+branch)
	runGit(t, repo, "worktree", "remove", "--force", wt)
}

func seedVerifyRun(t *testing.T, env *runtimeTestEnv, runID string, branchFiles [][2]string) ([]string, []string) {
	t.Helper()
	ctx := context.Background()
	now := timestamp()
	if err := env.q.CreateForceRun(ctx, &db.ForceRun{
		ID: runID, WorkspaceID: "ws_1", Title: "verify", Goal: "verify candidate",
		Status: "completed", WorkerCount: len(branchFiles), MaxTurnsPerWorker: 20, WallClockSeconds: 1800,
	}); err != nil {
		t.Fatalf("CreateForceRun: %v", err)
	}
	createSession := func(id, role, permission string, branch *string) {
		if err := env.q.CreateSession(ctx, &db.Session{
			ID: id, WorkspaceID: strPtr("ws_1"), Kind: "force", ForceRunID: strPtr(runID),
			ForceRole: strPtr(role), BranchName: branch, WorktreePath: strPtr(filepath.Join(t.TempDir(), id)),
			Title: role, ModelID: "fake-model", Mode: "force", PermissionMode: permission,
			CreatedAt: now, UpdatedAt: now, LastActivityAt: now,
		}); err != nil {
			t.Fatalf("CreateSession(%s): %v", id, err)
		}
	}
	createSession("sess_v_major", "major", "folder_jail", nil)
	createSession("sess_v_captain", "captain", "read_only", nil)
	if err := env.q.CreateForceMember(ctx, &db.ForceMember{
		ID: "fm_v_major", ForceRunID: runID, SessionID: "sess_v_major", Name: "major", Role: "major", Status: "done",
	}); err != nil {
		t.Fatalf("CreateForceMember major: %v", err)
	}
	if err := env.q.CreateForceMember(ctx, &db.ForceMember{
		ID: "fm_v_captain", ForceRunID: runID, SessionID: "sess_v_captain", Name: "captain", Role: "captain", Status: "done",
	}); err != nil {
		t.Fatalf("CreateForceMember captain: %v", err)
	}
	memberIDs := make([]string, 0, len(branchFiles))
	branches := make([]string, 0, len(branchFiles))
	for i, spec := range branchFiles {
		name := "private-" + string(rune('1'+i))
		memberID := "fm_v_" + name
		sessionID := "sess_v_" + name
		branch := BranchName(runID, name)
		createCandidateBranch(t, env.repo, branch, spec[0], spec[1])
		createSession(sessionID, "private", "folder_jail", strPtr(branch))
		if err := env.q.CreateForceMember(ctx, &db.ForceMember{
			ID: memberID, ForceRunID: runID, SessionID: sessionID, Name: name, Role: "private", Status: "done",
			BranchName: strPtr(branch), WorktreePath: strPtr(filepath.Join(t.TempDir(), name)),
		}); err != nil {
			t.Fatalf("CreateForceMember %s: %v", name, err)
		}
		memberIDs = append(memberIDs, memberID)
		branches = append(branches, branch)
	}
	return memberIDs, branches
}

func verificationBriefForCheck(t *testing.T, category, checkType string) *agent.Brief {
	t.Helper()
	raw := `{"version":1,"goal":"Verify combined candidate","context":{"files":[],"notes":""},` +
		`"steps":[{"id":"s1","title":"Check","detail":"","files":[],"done_when":""}],` +
		`"constraints":[],"acceptance":[],"criteria":[{"id":"c1","step_id":"s1","kind":"` + checkType + `","category":"` + category + `","required":true,"expected":"Integration passes","check_type":"` + checkType + `","evidence_requirements":["test output"]}],` +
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

func commitVerificationFixture(t *testing.T, repo string) {
	t.Helper()
	writeRepoFile(t, repo, "package.json", `{"name":"force-verify-fixture","scripts":{"test":"sh check.sh"}}`)
	// Individually each branch passes; combined (both marker files present)
	// the integration check fails.
	writeRepoFile(t, repo, "check.sh", "if [ -f one.txt ] && [ -f two.txt ]; then echo 'integration bug across branches'; exit 1; fi\necho 'integration ok'\n")
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-q", "-m", "verification fixture")
}

func TestPrepareForceCandidateCombinesSelectedBranchesAndCatchesIntegrationFailure(t *testing.T) {
	env := newRuntimeTestEnv(t, "http://127.0.0.1:1")
	commitVerificationFixture(t, env.repo)
	memberIDs, branches := seedVerifyRun(t, env, "fr_verify", [][2]string{
		{"one.txt", "one\n"},
		{"two.txt", "two\n"},
	})
	ctx := context.Background()
	head := runGit(t, env.repo, "rev-parse", "HEAD")

	// Direct preparation: disposable combined snapshot contains both branch
	// changes, not .git, and leaves the workspace untouched.
	prepared, err := env.rt.PrepareVerificationCandidate(ctx, "fr_verify", memberIDs)
	if err != nil {
		t.Fatalf("PrepareVerificationCandidate: %v", err)
	}
	root := prepared.Root
	identity := prepared.Identity
	if identity.Kind != "force" || identity.WorkspaceID != "ws_1" || identity.BaseCommit != head ||
		identity.CandidateDigest == "" || len(identity.Branches) != 2 {
		t.Fatalf("candidate identity = %+v", identity)
	}
	for i, branch := range branches {
		if identity.Branches[i].MemberID != memberIDs[i] || identity.Branches[i].Branch != branch ||
			identity.Branches[i].TipCommit == "" {
			t.Fatalf("branch identity[%d] = %+v", i, identity.Branches[i])
		}
	}
	for _, name := range []string{"one.txt", "two.txt", "package.json", "check.sh"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("combined candidate missing %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
		t.Fatal("disposable candidate unexpectedly contains .git")
	}
	if out := runGit(t, env.repo, "status", "--porcelain"); out != "" {
		t.Fatalf("workspace mutated by candidate preparation: %q", out)
	}
	if got := runGit(t, env.repo, "rev-parse", "HEAD"); got != head {
		t.Fatalf("workspace HEAD moved: %s -> %s", head, got)
	}
	if _, err := os.Stat(filepath.Join(env.repo, "one.txt")); !os.IsNotExist(err) {
		t.Fatal("branch file applied to workspace")
	}
	if err := prepared.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("disposable candidate not removed after Close: %v", err)
	}

	brief := verificationBriefForCheck(t, "regression", "unit")
	// Each branch individually passes its check.
	for _, id := range memberIDs {
		report, err := env.rt.VerifyCandidate(ctx, "fr_verify", []string{id}, agent.VerificationRequest{
			Brief: brief, Policy: policy.Config{ShellEnabled: true}, SandboxMode: tools.SandboxModeOff,
		})
		if err != nil {
			t.Fatalf("VerifyCandidate(%s): %v", id, err)
		}
		if report.Status != agent.VerificationStatusPassed || len(report.Checks) != 1 ||
			report.Checks[0].Status != agent.EvidenceStatusPassed {
			t.Fatalf("individual %s report = %+v", id, report)
		}
		if report.Candidate.Kind != "force" || len(report.Candidate.Branches) != 1 {
			t.Fatalf("individual identity = %+v", report.Candidate)
		}
	}

	// Combined candidate fails the integration check even though each branch
	// passed individually.
	combined, err := env.rt.VerifyCandidate(ctx, "fr_verify", nil, agent.VerificationRequest{
		Brief: brief, Policy: policy.Config{ShellEnabled: true}, SandboxMode: tools.SandboxModeOff,
	})
	if err != nil {
		t.Fatalf("combined VerifyCandidate: %v", err)
	}
	if combined.Status != agent.VerificationStatusFailed || len(combined.Checks) != 1 ||
		combined.Checks[0].Status != agent.EvidenceStatusFailed || combined.Checks[0].ExitCode == nil ||
		*combined.Checks[0].ExitCode != 1 || !strings.Contains(combined.Checks[0].Output, "integration bug") {
		t.Fatalf("combined report = %+v", combined)
	}
	if len(combined.Candidate.Branches) != 2 || combined.Candidate.CandidateDigest == "" {
		t.Fatalf("combined identity = %+v", combined.Candidate)
	}
	// No automatic Apply and no workspace mutation; Captain stays read-only.
	if out := runGit(t, env.repo, "status", "--porcelain"); out != "" {
		t.Fatalf("workspace mutated by verification: %q", out)
	}
	if _, err := os.Stat(filepath.Join(env.repo, "one.txt")); !os.IsNotExist(err) {
		t.Fatal("verification applied branch files to workspace")
	}
	captain, err := env.q.GetSession(ctx, "sess_v_captain")
	if err != nil || captain.PermissionMode != "read_only" {
		t.Fatalf("Captain session = %+v, err=%v", captain, err)
	}
}

func TestPrepareForceCandidateConflictAndCancellationCleanup(t *testing.T) {
	env := newRuntimeTestEnv(t, "http://127.0.0.1:1")
	commitVerificationFixture(t, env.repo)
	memberIDs, _ := seedVerifyRun(t, env, "fr_conflict", [][2]string{
		{"shared.txt", "branch one\n"},
		{"shared.txt", "branch two\n"},
	})
	ctx := context.Background()
	_, err := env.rt.PrepareVerificationCandidate(ctx, "fr_conflict", memberIDs)
	if err == nil {
		t.Fatal("expected conflict error for branches changing the same path")
	}
	var svcErr *services.ServiceError
	if !errors.As(err, &svcErr) || !errors.Is(svcErr.Kind, services.ErrConflict) {
		t.Fatalf("conflict error = %v", err)
	}
	details, _ := svcErr.Details["conflicts"].([]ApplyConflict)
	if len(details) != 1 || details[0].Path != "shared.txt" || len(details[0].Members) != 2 {
		t.Fatalf("conflict details = %#v", svcErr.Details)
	}
	if out := runGit(t, env.repo, "status", "--porcelain"); out != "" {
		t.Fatalf("workspace mutated by failed candidate preparation: %q", out)
	}

	// Cancellation during verification still cleans the disposable candidate.
	env2 := newRuntimeTestEnv(t, "http://127.0.0.1:1")
	commitVerificationFixture(t, env2.repo)
	singleIDs, _ := seedVerifyRun(t, env2, "fr_cancel", [][2]string{{"one.txt", "one\n"}})
	prepared, err := env2.rt.PrepareVerificationCandidate(ctx, "fr_cancel", singleIDs)
	if err != nil {
		t.Fatalf("PrepareVerificationCandidate: %v", err)
	}
	root := prepared.Root
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	report, err := agent.VerifyCandidate(cancelCtx, agent.VerificationRequest{
		Prepared: prepared, Policy: policy.Config{ShellEnabled: true}, SandboxMode: tools.SandboxModeOff,
		Checks: []agent.MappedCheck{{
			CriterionID: "c1", Required: true, CheckType: "unit", Runner: "test",
			Command: []string{"sh", "-c", "true"}, Available: true,
		}},
	})
	if err != nil {
		t.Fatalf("cancelled VerifyCandidate: %v", err)
	}
	if report.Status != agent.VerificationStatusCancelled || report.Checks[0].Status != agent.EvidenceStatusCancelled {
		t.Fatalf("cancelled report = %+v", report)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("disposable candidate was not cleaned up after cancellation: %v", err)
	}
}

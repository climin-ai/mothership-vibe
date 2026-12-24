package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func verificationWorkspace(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	return root
}

func verificationBrief(t *testing.T, rawCriteria []any) *Brief {
	t.Helper()
	body := map[string]any{
		"version": 1, "goal": "Verify candidate",
		"context":     map[string]any{"files": []any{}, "notes": ""},
		"steps":       []any{map[string]any{"id": "s1", "title": "Check", "detail": "", "files": []any{}, "done_when": ""}},
		"constraints": []any{}, "acceptance": []any{},
		"criteria": rawCriteria, "risks": []any{}, "questions": []any{},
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

func mappedVerificationCheck(criterion, checkType string, required bool, argv ...string) MappedCheck {
	return MappedCheck{
		CriterionID: criterion, StepID: "s1", Category: "correctness", Required: required,
		CheckType: checkType, Runner: "test", Command: argv, Available: true,
	}
}

func TestVerifyCandidatePassesWithBoundedRedactedEvidence(t *testing.T) {
	root := verificationWorkspace(t, map[string]string{
		"package.json": `{"name":"login-fixture","scripts":{"test":"sh check.sh"}}`,
		"check.sh":     "printf 'Authorization: Bearer sk-supersecret123456789\\n'; i=0; while [ $i -lt 80 ]; do printf x; i=$((i+1)); done; exit 0\n",
	})
	brief := verificationBrief(t, []any{
		map[string]any{
			"id": "c1", "step_id": "s1", "kind": "unit", "category": "correctness", "required": true,
			"expected": "Login works", "check_type": "unit", "evidence_requirements": []any{"test output"},
		},
	})
	report, err := VerifyWorkspaceCandidate(context.Background(), "ws_login", root, VerificationRequest{
		RunID: "run_login", Brief: brief, Policy: policy.Config{ShellEnabled: true},
		Mode: policy.ModeFolderJail, SandboxMode: tools.SandboxModeOff, OutputLimit: 80,
	})
	if err != nil {
		t.Fatalf("VerifyWorkspaceCandidate: %v", err)
	}
	if report.Status != VerificationStatusPassed || len(report.Checks) != 1 {
		t.Fatalf("report = %+v", report)
	}
	check := report.Checks[0]
	if check.Status != EvidenceStatusPassed || check.ExitCode == nil || *check.ExitCode != 0 ||
		check.CriterionID != "c1" || check.CheckType != "unit" || check.Runner == "" ||
		check.EvidenceRef == "" || check.CandidateDigest == "" || check.CandidateDigest != report.Candidate.CandidateDigest {
		t.Fatalf("check = %+v", check)
	}
	if strings.Contains(check.Output, "sk-supersecret") || !strings.Contains(check.Output, "[redacted]") {
		t.Fatalf("output not redacted: %q", check.Output)
	}
	if !check.Truncated || len(check.Output) > 80 {
		t.Fatalf("output not bounded: len=%d truncated=%v", len(check.Output), check.Truncated)
	}
	if report.Candidate.Kind != "workspace" || report.Candidate.WorkspaceID != "ws_login" ||
		report.Candidate.BriefVersion != 1 || report.Candidate.ObjectiveHash == "" ||
		report.Candidate.CriteriaDigest == "" || report.BriefVersion != 1 {
		t.Fatalf("candidate identity = %+v", report.Candidate)
	}
	if check.SandboxLayer != tools.SandboxLayerNone {
		t.Fatalf("sandbox layer = %q", check.SandboxLayer)
	}
}

func TestVerifyCandidateFailureStatusAndUnavailableRunner(t *testing.T) {
	root := verificationWorkspace(t, map[string]string{
		"package.json": `{"name":"login-fixture","scripts":{"test":"echo invalid credentials >&2; exit 3"}}`,
	})
	brief := verificationBrief(t, []any{
		map[string]any{
			"id": "c-invalid", "step_id": "s1", "kind": "unit", "category": "edge_case", "required": true,
			"expected": "Invalid credentials rejected", "check_type": "unit", "evidence_requirements": []any{"output"},
		},
	})
	report, err := VerifyWorkspaceCandidate(context.Background(), "ws_login", root, VerificationRequest{
		Brief: brief, Policy: policy.Config{ShellEnabled: true}, SandboxMode: tools.SandboxModeOff,
	})
	if err != nil {
		t.Fatalf("VerifyWorkspaceCandidate: %v", err)
	}
	if report.Status != VerificationStatusFailed || len(report.Checks) != 1 {
		t.Fatalf("report = %+v", report)
	}
	check := report.Checks[0]
	if check.Status != EvidenceStatusFailed || check.ExitCode == nil || *check.ExitCode != 3 ||
		!strings.Contains(check.Output, "invalid credentials") {
		t.Fatalf("failed check = %+v", check)
	}

	// No supported marker file -> the declarative runner is unavailable, not
	// guessed or executed.
	plain := verificationWorkspace(t, map[string]string{"a.txt": "hello\n"})
	plainReport, err := VerifyWorkspaceCandidate(context.Background(), "ws_plain", plain, VerificationRequest{
		Brief: brief, Policy: policy.Config{ShellEnabled: true}, SandboxMode: tools.SandboxModeOff,
	})
	if err != nil {
		t.Fatalf("VerifyWorkspaceCandidate plain: %v", err)
	}
	if plainReport.Status != VerificationStatusIncomplete || len(plainReport.Checks) != 1 ||
		plainReport.Checks[0].Status != EvidenceStatusUnavailable || plainReport.Checks[0].Reason == "" {
		t.Fatalf("unavailable report = %+v", plainReport)
	}

	// Browser checks are explicitly unavailable until BR-4.
	browserReport, err := VerifyCandidate(context.Background(), VerificationRequest{
		CandidateRoot: root, Policy: policy.Config{ShellEnabled: true}, SandboxMode: tools.SandboxModeOff,
		Checks: []MappedCheck{mappedVerificationCheck("c-browser", "browser", true, "true")},
	})
	if err != nil {
		t.Fatalf("browser VerifyCandidate: %v", err)
	}
	if browserReport.Status != VerificationStatusIncomplete || browserReport.Checks[0].Status != EvidenceStatusUnavailable ||
		!strings.Contains(browserReport.Checks[0].Reason, "BR-4") {
		t.Fatalf("browser report = %+v", browserReport)
	}
}

func TestVerifyCandidateDeniedByPolicyAndApproval(t *testing.T) {
	root := verificationWorkspace(t, map[string]string{"a.txt": "hello\n"})
	check := mappedVerificationCheck("c1", "unit", true, "sh", "-c", "touch verification-write.txt")

	// Deployment shell toggle off -> denied before any process runs.
	denied, err := VerifyCandidate(context.Background(), VerificationRequest{
		CandidateRoot: root, Policy: policy.Config{ShellEnabled: false}, SandboxMode: tools.SandboxModeOff,
		Checks: []MappedCheck{check},
	})
	if err != nil {
		t.Fatalf("shell-off VerifyCandidate: %v", err)
	}
	if denied.Status != VerificationStatusBlocked || denied.Checks[0].Status != EvidenceStatusDenied ||
		!strings.Contains(strings.ToLower(denied.Checks[0].Reason), "disabled") {
		t.Fatalf("shell-off report = %+v", denied)
	}
	if _, err := os.Stat(filepath.Join(root, "verification-write.txt")); !os.IsNotExist(err) {
		t.Fatal("denied check wrote into workspace")
	}

	// Rule deny -> denied.
	rules, _ := policy.RulesFromSpecs([]string{"deny run_command:*"})
	ruleDenied, err := VerifyCandidate(context.Background(), VerificationRequest{
		CandidateRoot: root, Policy: policy.Config{ShellEnabled: true}, Rules: rules,
		SandboxMode: tools.SandboxModeOff, Checks: []MappedCheck{check},
	})
	if err != nil {
		t.Fatalf("rule-denied VerifyCandidate: %v", err)
	}
	if ruleDenied.Status != VerificationStatusBlocked || ruleDenied.Checks[0].Status != EvidenceStatusDenied {
		t.Fatalf("rule-denied report = %+v", ruleDenied)
	}

	// Policy ask + approval callback denied -> denied, no process.
	askRules, _ := policy.RulesFromSpecs([]string{"ask run_command:*"})
	approvalDenied, err := VerifyCandidate(context.Background(), VerificationRequest{
		CandidateRoot: root, Policy: policy.Config{ShellEnabled: true}, Rules: askRules,
		SandboxMode: tools.SandboxModeOff, Checks: []MappedCheck{check},
		OnApproval: func(context.Context, ApprovalRequest) ApprovalResult {
			return ApprovalResult{Approved: false, Blocked: "approval_required", Reason: "Approval denied by the user"}
		},
	})
	if err != nil {
		t.Fatalf("approval-denied VerifyCandidate: %v", err)
	}
	if approvalDenied.Checks[0].Status != EvidenceStatusDenied ||
		!strings.Contains(approvalDenied.Checks[0].Reason, "denied") {
		t.Fatalf("approval-denied report = %+v", approvalDenied)
	}

	// Policy ask + approval callback approved -> runs in disposable candidate.
	approved, err := VerifyCandidate(context.Background(), VerificationRequest{
		CandidateRoot: root, Policy: policy.Config{ShellEnabled: true}, Rules: askRules,
		SandboxMode: tools.SandboxModeOff, Checks: []MappedCheck{check},
		OnApproval: func(_ context.Context, req ApprovalRequest) ApprovalResult {
			if req.ToolName != "run_command" || req.ToolCallID == "" {
				t.Fatalf("approval request = %+v", req)
			}
			return ApprovalResult{Approved: true, ApprovalStatus: "approved"}
		},
	})
	if err != nil {
		t.Fatalf("approval-approved VerifyCandidate: %v", err)
	}
	if approved.Status != VerificationStatusPassed || approved.Checks[0].Status != EvidenceStatusPassed {
		t.Fatalf("approval-approved report = %+v", approved)
	}
	if _, err := os.Stat(filepath.Join(root, "verification-write.txt")); !os.IsNotExist(err) {
		t.Fatal("check mutated the original workspace root")
	}
}

func TestVerifyCandidateUsesExistingApprovalManagerPath(t *testing.T) {
	root := verificationWorkspace(t, map[string]string{"a.txt": "hello\n"})
	askRules, _ := policy.RulesFromSpecs([]string{"ask run_command:*"})
	approvals := policy.NewApprovalManager(5 * time.Second)
	check := mappedVerificationCheck("c1", "unit", true, "sh", "-c", "true")
	done := make(chan *VerificationReport, 1)
	errCh := make(chan error, 1)
	go func() {
		report, err := VerifyCandidate(context.Background(), VerificationRequest{
			RunID: "run_verify", SessionID: "sess_verify", CandidateRoot: root,
			Policy: policy.Config{ShellEnabled: true},
			Rules:  askRules, SandboxMode: tools.SandboxModeOff, Checks: []MappedCheck{check},
			Approvals: approvals,
		})
		if err != nil {
			errCh <- err
			return
		}
		done <- report
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, pending := approvals.FindPending("run_verify", "c1:unit:1"); pending {
			break
		}
		select {
		case err := <-errCh:
			t.Fatalf("VerifyCandidate failed before approval: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("verification approval was never requested")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, outcome, err := approvals.ResolveCall("run_verify", "c1:unit:1", policy.DecisionApprove); err != nil || outcome != policy.ResolveAccepted {
		t.Fatalf("ResolveCall = %v, %v", outcome, err)
	}
	select {
	case err := <-errCh:
		t.Fatalf("VerifyCandidate: %v", err)
	case report := <-done:
		if report.Status != VerificationStatusPassed || report.Checks[0].Status != EvidenceStatusPassed {
			t.Fatalf("report = %+v", report)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("VerifyCandidate did not finish after approval")
	}
	_ = root
}

func TestVerifyCandidateTimeoutCancellationAndCleanup(t *testing.T) {
	root := verificationWorkspace(t, map[string]string{"a.txt": "original\n"})
	sleepCheck := mappedVerificationCheck("c1", "unit", true, "sh", "-c", "sleep 5")

	prepared, err := PrepareWorkspaceCandidate(context.Background(), "ws_timeout", root)
	if err != nil {
		t.Fatalf("PrepareWorkspaceCandidate: %v", err)
	}
	candidateRoot := prepared.Root
	timeoutReport, err := VerifyCandidate(context.Background(), VerificationRequest{
		Prepared: prepared, Policy: policy.Config{ShellEnabled: true}, SandboxMode: tools.SandboxModeOff,
		Checks: []MappedCheck{sleepCheck}, Timeout: 150 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("timeout VerifyCandidate: %v", err)
	}
	if timeoutReport.Status != VerificationStatusFailed || timeoutReport.Checks[0].Status != EvidenceStatusTimedOut {
		t.Fatalf("timeout report = %+v", timeoutReport)
	}
	if timeoutReport.DurationMS > 3000 {
		t.Fatalf("timeout took too long: %dms", timeoutReport.DurationMS)
	}
	if _, err := os.Stat(candidateRoot); !os.IsNotExist(err) {
		t.Fatalf("disposable candidate was not cleaned after timeout: %v", err)
	}

	// Cancellation while a check is running.
	prepared, err = PrepareWorkspaceCandidate(context.Background(), "ws_cancel", root)
	if err != nil {
		t.Fatalf("PrepareWorkspaceCandidate: %v", err)
	}
	candidateRoot = prepared.Root
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(120 * time.Millisecond)
		cancel()
	}()
	cancelReport, err := VerifyCandidate(ctx, VerificationRequest{
		Prepared: prepared, Policy: policy.Config{ShellEnabled: true}, SandboxMode: tools.SandboxModeOff,
		Checks: []MappedCheck{sleepCheck}, Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("cancel VerifyCandidate: %v", err)
	}
	if cancelReport.Status != VerificationStatusCancelled || cancelReport.Checks[0].Status != EvidenceStatusCancelled {
		t.Fatalf("cancel report = %+v", cancelReport)
	}
	if _, err := os.Stat(candidateRoot); !os.IsNotExist(err) {
		t.Fatalf("disposable candidate was not cleaned after cancellation: %v", err)
	}
	data, rerr := os.ReadFile(filepath.Join(root, "a.txt"))
	if rerr != nil || string(data) != "original\n" {
		t.Fatalf("original workspace mutated: %q, %v", data, rerr)
	}
}

func TestVerifyCandidateNeverMutatesWorkspaceAndCleansUp(t *testing.T) {
	root := verificationWorkspace(t, map[string]string{"a.txt": "original\n"})
	check := mappedVerificationCheck("c1", "unit", true, "sh", "-c", "printf mutated > a.txt; printf new > mutation.txt")
	prepared, err := PrepareWorkspaceCandidate(context.Background(), "ws_mutation", root)
	if err != nil {
		t.Fatalf("PrepareWorkspaceCandidate: %v", err)
	}
	candidateRoot := prepared.Root
	// The local workspace has an eligible untracked local change that must be
	// copied into the candidate, not the reverse.
	if err := os.WriteFile(filepath.Join(root, "local.txt"), []byte("local change\n"), 0o644); err != nil {
		t.Fatalf("write local: %v", err)
	}
	report, err := VerifyCandidate(context.Background(), VerificationRequest{
		Prepared: prepared, Policy: policy.Config{ShellEnabled: true}, SandboxMode: tools.SandboxModeOff,
		Checks: []MappedCheck{check},
	})
	if err != nil {
		t.Fatalf("VerifyCandidate: %v", err)
	}
	if report.Status != VerificationStatusPassed {
		t.Fatalf("report = %+v", report)
	}
	data, _ := os.ReadFile(filepath.Join(root, "a.txt"))
	if string(data) != "original\n" {
		t.Fatalf("original a.txt mutated: %q", data)
	}
	if _, err := os.Stat(filepath.Join(root, "mutation.txt")); !os.IsNotExist(err) {
		t.Fatal("mutation.txt leaked into original workspace")
	}
	if _, err := os.Stat(candidateRoot); !os.IsNotExist(err) {
		t.Fatalf("disposable candidate was not cleaned up: %v", err)
	}
}

func TestVerifyCandidateRunsThroughExistingSandboxPath(t *testing.T) {
	caps := tools.DetectSandboxCapabilities()
	if !caps.Bwrap {
		t.Skip("bubblewrap not installed")
	}
	root := verificationWorkspace(t, map[string]string{"a.txt": "sandbox\n"})
	check := mappedVerificationCheck("c1", "unit", true, "sh", "-c", "test -f a.txt && printf ok")
	report, err := VerifyCandidate(context.Background(), VerificationRequest{
		CandidateRoot: root, Policy: policy.Config{ShellEnabled: true},
		Checks: []MappedCheck{check},
	})
	if err != nil {
		t.Fatalf("VerifyCandidate sandbox: %v", err)
	}
	if report.Status != VerificationStatusPassed || report.Checks[0].Status != EvidenceStatusPassed {
		t.Fatalf("sandbox report = %+v", report)
	}
	if !strings.Contains(report.Checks[0].SandboxLayer, "bwrap") {
		t.Fatalf("sandbox layer = %q, want bwrap layer", report.Checks[0].SandboxLayer)
	}
}

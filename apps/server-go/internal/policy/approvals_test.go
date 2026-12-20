package policy_test

import (
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
)

func receiveDecision(t *testing.T, ch <-chan policy.ApprovalDecision, timeout time.Duration) policy.ApprovalDecision {
	t.Helper()
	select {
	case decision, ok := <-ch:
		if !ok {
			t.Fatal("decision channel closed without a decision")
		}
		// The channel must close after the single decision (exactly once).
		select {
		case _, stillOpen := <-ch:
			if stillOpen {
				t.Fatal("decision channel delivered more than one value")
			}
		default:
			t.Fatal("decision channel was not closed after the decision")
		}
		return decision
	case <-time.After(timeout):
		t.Fatal("timed out waiting for an approval decision")
		return ""
	}
}

func TestApprovalManagerApproveOnce(t *testing.T) {
	m := policy.NewApprovalManager(time.Second)
	approval, ch := m.Request("run_1", "sess_1", "run_command", policy.ModeFolderJail, "git status", "Run git status")
	if approval.ID == "" || approval.RunID != "run_1" || approval.SessionID != "sess_1" || approval.Tool != "run_command" {
		t.Fatalf("approval = %+v", approval)
	}
	if approval.Pattern != "git status" {
		t.Fatalf("approval pattern = %q, want git status", approval.Pattern)
	}
	if m.PendingCount() != 1 {
		t.Fatalf("pending = %d, want 1", m.PendingCount())
	}

	outcome, err := m.Resolve(approval.ID, "run_1", policy.DecisionApprove)
	if err != nil || outcome != policy.ResolveAccepted {
		t.Fatalf("approve resolve = %q, %v; want accepted", outcome, err)
	}
	if decision := receiveDecision(t, ch, time.Second); decision != policy.DecisionApprove {
		t.Fatalf("decision = %q, want approve", decision)
	}
	if m.PendingCount() != 0 {
		t.Fatalf("pending after approve = %d, want 0", m.PendingCount())
	}
	// Consumed exactly once: a second resolve is not found.
	if outcome, err := m.Resolve(approval.ID, "run_1", policy.DecisionApprove); err != nil || outcome != policy.ResolveNotFound {
		t.Fatalf("second resolve = %q, %v; want not_found", outcome, err)
	}
}

func TestApprovalManagerDenyAndRunBinding(t *testing.T) {
	m := policy.NewApprovalManager(time.Second)
	approval, ch := m.Request("run_1", "sess_1", "run_command", policy.ModeFolderJail, "npm test", "Run npm test")

	// Wrong run id: not found, and the approval stays pending.
	if outcome, err := m.Resolve(approval.ID, "run_other", policy.DecisionDeny); err != nil || outcome != policy.ResolveNotFound {
		t.Fatalf("wrong run resolve = %q, %v; want not_found", outcome, err)
	}
	if m.PendingCount() != 1 {
		t.Fatalf("pending after wrong-run resolve = %d, want 1", m.PendingCount())
	}

	// Unknown id: not found.
	if outcome, err := m.Resolve("ap_unknown", "run_1", policy.DecisionDeny); err != nil || outcome != policy.ResolveNotFound {
		t.Fatalf("unknown resolve = %q, %v; want not_found", outcome, err)
	}

	if outcome, err := m.Resolve(approval.ID, "run_1", policy.DecisionDeny); err != nil || outcome != policy.ResolveAccepted {
		t.Fatalf("deny resolve = %q, %v; want accepted", outcome, err)
	}
	if decision := receiveDecision(t, ch, time.Second); decision != policy.DecisionDeny {
		t.Fatalf("decision = %q, want deny", decision)
	}
	if m.PendingCount() != 0 {
		t.Fatalf("pending after deny = %d, want 0", m.PendingCount())
	}
	// Consumed exactly once: a replay is not found.
	if outcome, err := m.Resolve(approval.ID, "run_1", policy.DecisionApprove); err != nil || outcome != policy.ResolveNotFound {
		t.Fatalf("replay resolve = %q, %v; want not_found", outcome, err)
	}
}

func TestApprovalManagerTimeoutDenies(t *testing.T) {
	m := policy.NewApprovalManager(40 * time.Millisecond)
	approval, ch := m.Request("run_1", "sess_1", "write_file", policy.ModeExtendedPath, "note.txt", "Write note.txt")
	if decision := receiveDecision(t, ch, time.Second); decision != policy.DecisionDeny {
		t.Fatalf("timeout decision = %q, want deny", decision)
	}
	if m.PendingCount() != 0 {
		t.Fatalf("pending after timeout = %d, want 0", m.PendingCount())
	}
	if outcome, _ := m.Resolve(approval.ID, "run_1", policy.DecisionApprove); outcome != policy.ResolveNotFound {
		t.Fatalf("resolve after timeout = %q, want not_found", outcome)
	}
}

func TestApprovalManagerDiscardRun(t *testing.T) {
	m := policy.NewApprovalManager(time.Second)
	a1, ch1 := m.Request("run_1", "sess_1", "run_command", policy.ModeFullDisk, "ls", "List")
	_, ch2 := m.Request("run_1", "sess_1", "write_file", policy.ModeFullDisk, "a.txt", "Write a.txt")
	a3, ch3 := m.Request("run_2", "sess_2", "run_command", policy.ModeFullDisk, "ls", "List")

	if pending := m.PendingForRun("run_1"); len(pending) != 2 {
		t.Fatalf("PendingForRun(run_1) = %d, want 2", len(pending))
	}
	m.DiscardRun("run_1")
	if decision := receiveDecision(t, ch1, time.Second); decision != policy.DecisionDeny {
		t.Fatalf("run_1 first decision = %q, want deny", decision)
	}
	if decision := receiveDecision(t, ch2, time.Second); decision != policy.DecisionDeny {
		t.Fatalf("run_1 second decision = %q, want deny", decision)
	}
	if m.PendingCount() != 1 {
		t.Fatalf("pending after discard = %d, want 1 (run_2 untouched)", m.PendingCount())
	}
	if outcome, _ := m.Resolve(a1.ID, "run_1", policy.DecisionApprove); outcome != policy.ResolveNotFound {
		t.Fatalf("resolve after discard = %q, want not_found", outcome)
	}
	// The other run's approval still works.
	if outcome, _ := m.Resolve(a3.ID, "run_2", policy.DecisionApprove); outcome != policy.ResolveAccepted {
		t.Fatalf("run_2 resolve = %q, want accepted", outcome)
	}
	if decision := receiveDecision(t, ch3, time.Second); decision != policy.DecisionApprove {
		t.Fatalf("run_2 decision = %q, want approve", decision)
	}
}

func TestApprovalManagerRejectsInvalidDecision(t *testing.T) {
	m := policy.NewApprovalManager(time.Second)
	approval, _ := m.Request("run_1", "sess_1", "run_command", policy.ModeFolderJail, "ls", "List")
	if _, err := m.Resolve(approval.ID, "run_1", "maybe"); err == nil {
		t.Fatal("invalid decision must return an error")
	}
	if m.PendingCount() != 1 {
		t.Fatal("invalid decision must not consume the approval")
	}
}

func TestGrantPattern(t *testing.T) {
	cases := []struct {
		tool     string
		resource string
		want     string
	}{
		{"run_command", "git status", "git status"},
		{"run_command", "  npm   test --watch", "npm   test --watch"},
		{"run_command", "git", "git"},
		{"run_command", "", ""},
		{"write_file", "src/app.ts", "src/app.ts"},
		{"web_fetch", "https://example.com/a", "https://example.com/a"},
		{"read_file", "", "*"},
	}
	for _, tc := range cases {
		if got := policy.GrantPattern(tc.tool, tc.resource); got != tc.want {
			t.Errorf("GrantPattern(%q, %q) = %q, want %q", tc.tool, tc.resource, got, tc.want)
		}
	}
}

func TestGrantMatchesAndStore(t *testing.T) {
	grant := policy.Grant{Tool: "run_command", Pattern: "git status", Effect: policy.EffectAllow}
	if !grant.Matches("run_command", "git status") {
		t.Fatal("exact command grant should match the same command")
	}
	if grant.Matches("run_command", "git status; rm -rf ~") || grant.Matches("run_command", "git log") || grant.Matches("write_file", "git status") {
		t.Fatal("run_command grants are exact-match: chained or other commands must not match")
	}
	// Wildcards in a remembered command are literal too.
	glob := policy.Grant{Tool: "run_command", Pattern: "ls *.go"}
	if !glob.Matches("run_command", "ls *.go") || glob.Matches("run_command", "ls ; rm -rf ~") {
		t.Fatal("a remembered command with a glob character must match literally")
	}
	if (policy.Grant{Tool: "run_command", Pattern: "*", Effect: policy.EffectDeny}).Matches("run_command", "ls") {
		t.Fatal("deny grants must never match (grants are allow-only)")
	}
	if !(policy.Grant{Tool: "write_file", Pattern: "*"}).Matches("write_file", "src/a.ts") {
		t.Fatal("empty effect is treated as allow; non-shell tools keep glob matching")
	}

	store := policy.NewGrantStore()
	a := store.Add("sess_a", "run_command", "git status")
	b := store.Add("sess_a", "run_command", "git status")
	if a != b {
		t.Fatalf("duplicate add = %+v vs %+v", a, b)
	}
	store.Add("sess_a", "write_file", "src/*")
	store.Add("sess_b", "run_command", "npm test")
	if got := store.List("sess_a"); len(got) != 2 {
		t.Fatalf("sess_a grants = %d, want 2", len(got))
	}
	if got := store.List("sess_b"); len(got) != 1 || got[0].Pattern != "npm test" {
		t.Fatalf("sess_b grants = %+v", got)
	}
	if store.Remove("sess_a", "run_command", "git status") != true {
		t.Fatal("Remove existing grant = false")
	}
	if store.Remove("sess_a", "run_command", "git *") != false {
		t.Fatal("Remove missing grant = true")
	}
	if got := store.List("sess_a"); len(got) != 1 || got[0].Pattern != "src/*" {
		t.Fatalf("sess_a grants after remove = %+v", got)
	}
	if got := store.List("sess_missing"); got != nil {
		t.Fatalf("unknown session grants = %+v, want nil", got)
	}
}

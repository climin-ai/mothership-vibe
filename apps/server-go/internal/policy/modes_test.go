package policy_test

import (
	"path/filepath"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func TestPathInside(t *testing.T) {
	root := "/tmp/mv-ws"
	cases := []struct {
		path string
		root string
		want bool
	}{
		{"/tmp/mv-ws/src/app.ts", root, true},
		{"/tmp/mv-ws", root, true},
		{"/tmp/mv-ws2/x", root, false}, // prefix trap
		{"/tmp/other/x", root, false},
		{"/tmp/mv-ws/../outside/x", root, false},
		{"src/app.ts", root, true}, // relative resolves against the root
		{"../outside/x", root, false},
		{"", root, false},
		{"/tmp/mv-ws", "", false},
	}
	for _, tc := range cases {
		if got := policy.PathInside(tc.path, tc.root); got != tc.want {
			t.Errorf("PathInside(%q, %q) = %v, want %v", tc.path, tc.root, got, tc.want)
		}
	}
}

func TestParsePermissionMode(t *testing.T) {
	for _, mode := range []string{"folder_jail", "read_only", "extended_path", "full_disk"} {
		if !policy.ValidPermissionMode(mode) {
			t.Errorf("ValidPermissionMode(%q) = false", mode)
		}
	}
	for _, bad := range []string{"", "workspace_jail", "full_ssd", "FOLDER_JAIL"} {
		if policy.ValidPermissionMode(bad) {
			t.Errorf("ValidPermissionMode(%q) = true, want false", bad)
		}
	}
}

func TestEvaluateReadOnly(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	cfg := policy.Config{ShellEnabled: true}

	cases := []struct {
		name    string
		tool    string
		path    string
		effect  policy.Effect
		blocked string
		rule    string
	}{
		{"write_file blocked", "write_file", filepath.Join(ws, "a.txt"), policy.EffectDeny, "read_only", "mode:read_only"},
		{"run_command blocked", "run_command", ws, policy.EffectDeny, "read_only", "mode:read_only"},
		{"write outside still read_only", "write_file", filepath.Join(outside, "a.txt"), policy.EffectDeny, "read_only", "mode:read_only"},
		{"read_file allowed", "read_file", filepath.Join(ws, "a.txt"), policy.EffectAllow, "", "mode:read_only"},
		{"list_files allowed", "list_files", ws, policy.EffectAllow, "", "mode:read_only"},
		{"git_diff allowed", "git_diff", "", policy.EffectAllow, "", "mode:read_only"},
		{"web_fetch allowed", "web_fetch", "", policy.EffectAllow, "", "mode:read_only"},
		{"read outside denied", "read_file", filepath.Join(outside, "secret.txt"), policy.EffectDeny, "sandbox_violation", "external_directory"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := policy.Evaluate(cfg, policy.Request{
				Mode: policy.ModeReadOnly, Tool: tc.tool, Path: tc.path, Workspace: ws,
			})
			if got.Effect != tc.effect || got.Blocked != tc.blocked || got.Rule != tc.rule {
				t.Fatalf("Evaluate = %+v, want effect=%q blocked=%q rule=%q", got, tc.effect, tc.blocked, tc.rule)
			}
			if tc.effect == policy.EffectAllow && got.Approval {
				t.Fatalf("allowed call must not require approval: %+v", got)
			}
		})
	}
}

func TestEvaluateFolderJail(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	cfg := policy.Config{ShellEnabled: true}

	// Writes and reads inside the workspace are allowed without approval.
	for _, tool := range []string{"list_files", "read_file", "write_file", "search_code"} {
		got := policy.Evaluate(cfg, policy.Request{Mode: policy.ModeFolderJail, Tool: tool, Path: filepath.Join(ws, "src", "a.txt"), Workspace: ws})
		if got.Effect != policy.EffectAllow || got.Approval {
			t.Fatalf("%s inside workspace = %+v, want allow", tool, got)
		}
	}
	got := policy.Evaluate(cfg, policy.Request{Mode: policy.ModeFolderJail, Tool: "run_command", Resource: "go test ./...", Path: ws, Workspace: ws})
	if got.Effect != policy.EffectAllow {
		t.Fatalf("run_command in workspace = %+v, want allow", got)
	}

	// Paths outside the workspace are denied with the external_directory rule.
	for _, tool := range []string{"read_file", "write_file", "list_files"} {
		got := policy.Evaluate(cfg, policy.Request{Mode: policy.ModeFolderJail, Tool: tool, Path: filepath.Join(outside, "x.txt"), Workspace: ws})
		if got.Effect != policy.EffectDeny || got.Blocked != "sandbox_violation" || got.Rule != "external_directory" {
			t.Fatalf("%s outside workspace = %+v, want external_directory deny", tool, got)
		}
	}
	// A sibling directory whose name shares the workspace prefix is outside.
	sibling := ws + "-sibling"
	got = policy.Evaluate(cfg, policy.Request{Mode: policy.ModeFolderJail, Tool: "write_file", Path: filepath.Join(sibling, "x.txt"), Workspace: ws})
	if got.Effect != policy.EffectDeny || got.Rule != "external_directory" {
		t.Fatalf("sibling prefix path = %+v, want external_directory deny", got)
	}
	// run_command cwd outside the workspace is denied too.
	got = policy.Evaluate(cfg, policy.Request{Mode: policy.ModeFolderJail, Tool: "run_command", Resource: "ls", Path: outside, Workspace: ws})
	if got.Effect != policy.EffectDeny || got.Rule != "external_directory" {
		t.Fatalf("run_command cwd outside = %+v, want external_directory deny", got)
	}
}

func TestEvaluateEnvGuardAsks(t *testing.T) {
	ws := t.TempDir()
	cfg := policy.Config{ShellEnabled: true}

	got := policy.Evaluate(cfg, policy.Request{Mode: policy.ModeFolderJail, Tool: "write_file", Resource: ".env.local", Path: filepath.Join(ws, ".env.local"), Workspace: ws})
	if got.Effect != policy.EffectAsk || !got.Approval || got.Source != "guard" || got.Rule != "guard:*.env" {
		t.Fatalf(".env.local write = %+v, want guard ask", got)
	}
	if got.ApprovalPattern != ".env.local" {
		t.Fatalf("approval pattern = %q, want .env.local", got.ApprovalPattern)
	}
	if got.Reason == "" {
		t.Fatal("ask must carry a reason for the approval card")
	}

	// Template writes stay allowed without a prompt.
	got = policy.Evaluate(cfg, policy.Request{Mode: policy.ModeFolderJail, Tool: "write_file", Resource: ".env.example", Path: filepath.Join(ws, ".env.example"), Workspace: ws})
	if got.Effect != policy.EffectAllow || got.Approval {
		t.Fatalf(".env.example write = %+v, want allow", got)
	}

	// Shell commands touching .env files ask too.
	got = policy.Evaluate(cfg, policy.Request{Mode: policy.ModeFolderJail, Tool: "run_command", Resource: "echo SECRET=1 > prod.env", Path: ws, Workspace: ws})
	if got.Effect != policy.EffectAsk || !got.Approval || got.Source != "guard" {
		t.Fatalf("shell .env write = %+v, want guard ask", got)
	}
}

func TestEvaluateExtendedPath(t *testing.T) {
	ws := t.TempDir()
	ext := t.TempDir()
	outside := t.TempDir()

	// Unprovisioned extended_path fails closed.
	got := policy.Evaluate(policy.Config{ShellEnabled: true}, policy.Request{Mode: policy.ModeExtendedPath, Tool: "write_file", Path: filepath.Join(ws, "a.txt"), Workspace: ws})
	if got.Effect != policy.EffectDeny || got.Rule != "mode:extended_path" || got.Blocked != "sandbox_violation" {
		t.Fatalf("unprovisioned extended_path = %+v, want deny", got)
	}

	cfg := policy.Config{ShellEnabled: true, ExtendedRoot: ext}

	// Writes inside the configured extended root ask for approval.
	got = policy.Evaluate(cfg, policy.Request{Mode: policy.ModeExtendedPath, Tool: "write_file", Resource: "note.txt", Path: filepath.Join(ext, "note.txt"), Workspace: ws})
	if got.Effect != policy.EffectAsk || !got.Approval || got.Rule != "external_directory" || got.Source != "mode" {
		t.Fatalf("write in extended root = %+v, want ask", got)
	}
	// run_command with a cwd in the extended root asks too.
	got = policy.Evaluate(cfg, policy.Request{Mode: policy.ModeExtendedPath, Tool: "run_command", Resource: "ls", Path: ext, Workspace: ws})
	if got.Effect != policy.EffectAsk || !got.Approval {
		t.Fatalf("run_command in extended root = %+v, want ask", got)
	}
	// Reads inside the extended root are allowed without approval.
	got = policy.Evaluate(cfg, policy.Request{Mode: policy.ModeExtendedPath, Tool: "read_file", Path: filepath.Join(ext, "note.txt"), Workspace: ws})
	if got.Effect != policy.EffectAllow || got.Approval {
		t.Fatalf("read in extended root = %+v, want allow", got)
	}
	// The workspace itself stays approval-free.
	got = policy.Evaluate(cfg, policy.Request{Mode: policy.ModeExtendedPath, Tool: "write_file", Path: filepath.Join(ws, "a.txt"), Workspace: ws})
	if got.Effect != policy.EffectAllow || got.Approval {
		t.Fatalf("write in workspace under extended_path = %+v, want allow", got)
	}
	// Outside both roots is denied.
	got = policy.Evaluate(cfg, policy.Request{Mode: policy.ModeExtendedPath, Tool: "read_file", Path: filepath.Join(outside, "x.txt"), Workspace: ws})
	if got.Effect != policy.EffectDeny || got.Rule != "external_directory" {
		t.Fatalf("path outside both roots = %+v, want external_directory deny", got)
	}
}

func TestEvaluateFullDisk(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()

	// Unprovisioned full_disk fails closed.
	got := policy.Evaluate(policy.Config{ShellEnabled: true}, policy.Request{Mode: policy.ModeFullDisk, Tool: "read_file", Path: filepath.Join(ws, "a.txt"), Workspace: ws})
	if got.Effect != policy.EffectDeny || got.Rule != "mode:full_disk" {
		t.Fatalf("unprovisioned full_disk = %+v, want deny", got)
	}

	cfg := policy.Config{ShellEnabled: true, FullDiskEnabled: true}

	// Every call asks, inside or outside the workspace.
	for _, req := range []policy.Request{
		{Mode: policy.ModeFullDisk, Tool: "read_file", Path: filepath.Join(ws, "a.txt"), Workspace: ws},
		{Mode: policy.ModeFullDisk, Tool: "write_file", Path: filepath.Join(outside, "x.txt"), Workspace: ws},
		{Mode: policy.ModeFullDisk, Tool: "run_command", Resource: "git status", Path: ws, Workspace: ws},
		{Mode: policy.ModeFullDisk, Tool: "web_fetch", Resource: "https://example.com/", Workspace: ws},
	} {
		got := policy.Evaluate(cfg, req)
		if got.Effect != policy.EffectAsk || !got.Approval || got.Rule != "mode:full_disk" || got.Source != "mode" {
			t.Fatalf("full_disk %s = %+v, want ask", req.Tool, got)
		}
	}
}

func TestEvaluateShellToggleOutranksAll(t *testing.T) {
	ws := t.TempDir()
	rules, _ := policy.RulesFromSpecs([]string{"allow run_command:*"})
	grants := []policy.Grant{{Tool: "run_command", Pattern: "*", Effect: policy.EffectAllow}}

	// Shell off: even full_disk + allow-all rule + matching grant are denied.
	got := policy.Evaluate(policy.Config{ShellEnabled: false, FullDiskEnabled: true}, policy.Request{
		Mode: policy.ModeFullDisk, Tool: "run_command", Resource: "git status", Path: ws, Workspace: ws, Rules: rules, Grants: grants,
	})
	if got.Effect != policy.EffectDeny || got.Blocked != "sandbox_violation" || got.Source != "deployment" || got.Rule != "deployment:shell_disabled" {
		t.Fatalf("shell disabled run_command = %+v, want deployment deny", got)
	}
	if got.Reason != tools.ShellDisabledMessage {
		t.Fatalf("deployment reason = %q, want the disabled-shell message", got.Reason)
	}
	// The toggle only affects run_command: other tools still follow the mode.
	got = policy.Evaluate(policy.Config{ShellEnabled: false, FullDiskEnabled: true}, policy.Request{
		Mode: policy.ModeFullDisk, Tool: "read_file", Path: filepath.Join(ws, "a.txt"), Workspace: ws,
	})
	if got.Effect != policy.EffectAsk {
		t.Fatalf("read_file with shell off = %+v, want full_disk ask", got)
	}
	got = policy.Evaluate(policy.Config{ShellEnabled: false}, policy.Request{
		Mode: policy.ModeFolderJail, Tool: "write_file", Path: filepath.Join(ws, "a.txt"), Workspace: ws,
	})
	if got.Effect != policy.EffectAllow {
		t.Fatalf("write_file with shell off = %+v, want allow", got)
	}
}

func TestEvaluateRulesetIntegration(t *testing.T) {
	ws := t.TempDir()
	cfg := policy.Config{ShellEnabled: true}

	// Prefix allow: git * runs without a prompt.
	rules, _ := policy.RulesFromSpecs([]string{"allow run_command:git *", "deny run_command:rm *", "allow run_command:*"})
	got := policy.Evaluate(cfg, policy.Request{Mode: policy.ModeFolderJail, Tool: "run_command", Resource: "git status", Path: ws, Workspace: ws, Rules: rules})
	if got.Effect != policy.EffectAllow || got.Rule != "allow run_command:git *" || got.Source != "ruleset" {
		t.Fatalf("git status = %+v, want prefix allow", got)
	}
	// Deny beats allow: rm is blocked even though run_command:* is allowed.
	got = policy.Evaluate(cfg, policy.Request{Mode: policy.ModeFolderJail, Tool: "run_command", Resource: "rm -rf build", Path: ws, Workspace: ws, Rules: rules})
	if got.Effect != policy.EffectDeny || got.Blocked != "sandbox_violation" || got.Rule != "deny run_command:rm *" {
		t.Fatalf("rm = %+v, want deny", got)
	}
	// Ask rule: write under src/ requires approval, with a reason and pattern.
	askRules, _ := policy.RulesFromSpecs([]string{"ask write_file:src/*"})
	got = policy.Evaluate(cfg, policy.Request{Mode: policy.ModeFolderJail, Tool: "write_file", Resource: "src/app.ts", Path: filepath.Join(ws, "src", "app.ts"), Workspace: ws, Rules: askRules})
	if got.Effect != policy.EffectAsk || !got.Approval || got.Rule != "ask write_file:src/*" || got.Source != "ruleset" {
		t.Fatalf("ask rule = %+v, want ask", got)
	}
	if got.ApprovalPattern != "src/app.ts" {
		t.Fatalf("approval pattern = %q", got.ApprovalPattern)
	}
}

func TestEvaluateGrantsAndDoomLoop(t *testing.T) {
	ws := t.TempDir()
	cfg := policy.Config{ShellEnabled: true}
	rules, _ := policy.RulesFromSpecs([]string{"ask run_command:*"})

	// Remembered grant satisfies an ask in the same session.
	store := policy.NewGrantStore()
	grant := store.Add("sess_a", "run_command", "git status")
	got := policy.Evaluate(cfg, policy.Request{
		Mode: policy.ModeFolderJail, Tool: "run_command", Resource: "git status", Path: ws, Workspace: ws, Rules: rules,
		Grants: store.List("sess_a"),
	})
	if got.Effect != policy.EffectAllow || got.Source != "approval" || got.Rule != "grant:run_command:git status" {
		t.Fatalf("granted git status = %+v, want allow via grant", got)
	}
	if grant.Effect != policy.EffectAllow {
		t.Fatalf("stored grant effect = %q", grant.Effect)
	}
	// A non-matching command still asks, and another session asks too.
	got = policy.Evaluate(cfg, policy.Request{
		Mode: policy.ModeFolderJail, Tool: "run_command", Resource: "npm test", Path: ws, Workspace: ws, Rules: rules,
		Grants: store.List("sess_a"),
	})
	if got.Effect != policy.EffectAsk || !got.Approval {
		t.Fatalf("ungranted npm test = %+v, want ask", got)
	}
	got = policy.Evaluate(cfg, policy.Request{
		Mode: policy.ModeFolderJail, Tool: "run_command", Resource: "git status", Path: ws, Workspace: ws, Rules: rules,
		Grants: store.List("sess_b"),
	})
	if got.Effect != policy.EffectAsk {
		t.Fatalf("other session git status = %+v, want ask", got)
	}
	if got.ApprovalPattern != "git status" {
		t.Fatalf("shell approval pattern = %q, want git status", got.ApprovalPattern)
	}

	// Doom loop: the third repeated failing call prompts, even with a grant.
	granted := policy.Evaluate(cfg, policy.Request{
		Mode: policy.ModeFolderJail, Tool: "run_command", Resource: "git status", Path: ws, Workspace: ws, Rules: rules,
		Grants: store.List("sess_a"), RepeatCount: policy.DefaultDoomLoopThreshold,
	})
	if granted.Effect != policy.EffectAsk || granted.Rule != "doom_loop" || granted.Source != "doom_loop" || !granted.Approval {
		t.Fatalf("doom loop = %+v, want doom_loop ask", granted)
	}
	// Below the threshold the call is allowed normally.
	for _, repeat := range []int{0, 1, 2} {
		got = policy.Evaluate(cfg, policy.Request{
			Mode: policy.ModeFolderJail, Tool: "run_command", Resource: "git status", Path: ws, Workspace: ws, Rules: rules,
			Grants: store.List("sess_a"), RepeatCount: repeat,
		})
		if got.Effect != policy.EffectAllow || got.Rule != "grant:run_command:git status" {
			t.Fatalf("repeat %d = %+v, want allow via grant", repeat, got)
		}
	}
	// A ruleset deny still wins over the doom-loop prompt.
	denyRules, _ := policy.RulesFromSpecs([]string{"deny run_command:rm *"})
	got = policy.Evaluate(cfg, policy.Request{
		Mode: policy.ModeFolderJail, Tool: "run_command", Resource: "rm -rf x", Path: ws, Workspace: ws, Rules: denyRules,
		RepeatCount: 5,
	})
	if got.Effect != policy.EffectDeny {
		t.Fatalf("doom loop + deny = %+v, want deny", got)
	}
	// Custom threshold.
	custom := policy.Config{ShellEnabled: true, DoomLoopThreshold: 2}
	got = policy.Evaluate(custom, policy.Request{
		Mode: policy.ModeFolderJail, Tool: "run_command", Resource: "git status", Path: ws, Workspace: ws, Rules: rules,
		RepeatCount: 2,
	})
	if got.Effect != policy.EffectAsk || got.Rule != "doom_loop" {
		t.Fatalf("custom threshold = %+v, want doom_loop ask", got)
	}
}

func TestEvaluateInvalidMode(t *testing.T) {
	got := policy.Evaluate(policy.Config{ShellEnabled: true}, policy.Request{Mode: "bogus", Tool: "read_file", Path: "x", Workspace: "/tmp"})
	if got.Effect != policy.EffectDeny || got.Rule != "mode:invalid" {
		t.Fatalf("invalid mode = %+v, want deny", got)
	}
}

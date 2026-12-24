package agent

import "testing"

func TestForKind(t *testing.T) {
	for _, kind := range []string{"chat", "code", "vibe"} {
		if _, err := ForKind(kind); err != nil {
			t.Fatalf("ForKind(%q): %v", kind, err)
		}
	}
	if _, err := ForKind("force"); err == nil {
		t.Fatal("force has no profile — the Force runtime drives those sessions")
	}
	if _, err := ForKind("nope"); err == nil {
		t.Fatal("unknown kind must be refused")
	}
}

func TestChatProfile(t *testing.T) {
	profile, err := ForKind("chat")
	if err != nil {
		t.Fatalf("ForKind: %v", err)
	}
	if len(profile.ToolNames) != 1 || profile.ToolNames[0] != "web_fetch" {
		t.Fatalf("chat tools = %v, want only web_fetch", profile.ToolNames)
	}
	if profile.MaxSteps != ChatMaxSteps {
		t.Fatalf("chat max steps = %d, want %d", profile.MaxSteps, ChatMaxSteps)
	}
	if !profile.AllowsMode("chat") || profile.AllowsMode("build") {
		t.Fatal("chat must allow only mode chat")
	}
	// Stored default is folder_jail (historic); the turn route forces
	// read_only, and no widening is ever accepted for a chat session.
	if profile.DefaultPermission != "folder_jail" || !profile.AllowsPermission("read_only") || profile.AllowsPermission("full_disk") {
		t.Fatalf("chat permissions wrong: %v / %v", profile.DefaultPermission, profile.AllowedPermissions)
	}
	if profile.StrictPermissions {
		t.Fatal("chat create/PATCH keeps historic permission leniency; the turn is forced read_only")
	}
	if len(profile.AllowedRoles) != 0 || profile.AllowsRole("fallback") {
		t.Fatalf("chat must not allow model roles: %v", profile.AllowedRoles)
	}
}

func TestCodeProfile(t *testing.T) {
	profile, err := ForKind("code")
	if err != nil {
		t.Fatalf("ForKind: %v", err)
	}
	if len(profile.ToolNames) != 0 {
		t.Fatalf("code must advertise every registry tool, got %v", profile.ToolNames)
	}
	if profile.MaxSteps != 0 {
		t.Fatalf("code is unbounded, max steps = %d", profile.MaxSteps)
	}
	for _, mode := range []string{"build", "plan", "next", "ask"} {
		if !profile.AllowsMode(mode) {
			t.Fatalf("code must allow mode %s", mode)
		}
	}
	if profile.AllowsMode("chat") || profile.AllowsMode("force") {
		t.Fatal("code must not allow chat/force modes through the profile")
	}
	for _, perm := range []string{"folder_jail", "read_only", "extended_path", "full_disk"} {
		if !profile.AllowsPermission(perm) {
			t.Fatalf("code must allow permission %s", perm)
		}
	}
	if len(profile.AllowedRoles) != len(ModelRoleSlots) {
		t.Fatalf("code allowed roles = %v, want all %v", profile.AllowedRoles, ModelRoleSlots)
	}
	for _, role := range ModelRoleSlots {
		if !profile.AllowsRole(role) {
			t.Fatalf("code must allow role %s", role)
		}
	}
	if profile.AllowsRole("planner") {
		t.Fatal("only canonical role slots are allowed")
	}
}

func TestVibeProfile(t *testing.T) {
	profile, err := ForKind("vibe")
	if err != nil {
		t.Fatalf("ForKind: %v", err)
	}
	// Rule 1: folder jail only — the profile refuses every widening.
	if profile.DefaultPermission != "folder_jail" {
		t.Fatalf("vibe default permission = %s, want folder_jail", profile.DefaultPermission)
	}
	if len(profile.AllowedPermissions) != 1 || profile.AllowedPermissions[0] != "folder_jail" {
		t.Fatalf("vibe allowed permissions = %v, want only folder_jail", profile.AllowedPermissions)
	}
	if !profile.StrictPermissions {
		t.Fatal("vibe create/PATCH must refuse any permission outside folder_jail")
	}
	// The guided flow picks plan/build/ask itself; next/chat/force are out.
	for _, mode := range []string{"plan", "build", "ask"} {
		if !profile.AllowsMode(mode) {
			t.Fatalf("vibe must allow mode %s", mode)
		}
	}
	for _, mode := range []string{"next", "chat", "force"} {
		if profile.AllowsMode(mode) {
			t.Fatalf("vibe must not allow mode %s", mode)
		}
	}
	if profile.DefaultMode != "plan" {
		t.Fatalf("vibe default mode = %s, want plan", profile.DefaultMode)
	}
	if profile.AskLevel != "ask_a_lot" || profile.SummaryStyle != "plain" {
		t.Fatalf("vibe ask/summary = %s / %s, want ask_a_lot / plain", profile.AskLevel, profile.SummaryStyle)
	}
	if len(profile.AllowedRoles) != 0 || profile.AllowsRole("fallback") {
		t.Fatalf("vibe must not allow model roles: %v", profile.AllowedRoles)
	}
}

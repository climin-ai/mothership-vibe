package agent

import (
	"fmt"
	"strings"
)

// Profiles (vibe.md VB-0): one agent engine, three configurations. A Profile
// bundles every per-kind decision — prompt flavor, tool set, default
// permission mode and which modes/permissions the kind may use, the default
// ask level, the summary style, and the step limit — so no other code
// branches on kind or mode names. The orchestrator and the chat route take a
// profile; hiding a capability in the UI is never the enforcement.
type Profile struct {
	// chat | code | vibe.
	Kind string
	// Tool names advertised to the model. Empty means every tool in the
	// registry (Code and Vibe); Chat advertises exactly web_fetch.
	ToolNames []string
	// Permission mode the session starts with.
	DefaultPermission string
	// Permission modes the kind may ever run under. The turn route forces the
	// mode into this set — a hand-crafted request cannot widen it (Chat:
	// read_only, Vibe: folder_jail, Code: every mode).
	AllowedPermissions []string
	// Whether create/PATCH rejects a requested permission mode outside
	// AllowedPermissions. Vibe is strict (folder_jail from creation); Chat
	// and Code keep their historic leniency (Chat turns are still forced to
	// read_only regardless of the stored value; Code allows every mode).
	StrictPermissions bool
	// Composer modes the kind accepts.
	AllowedModes []string
	// Mode a new session starts in.
	DefaultMode string
	// Upper bound on model calls per turn; 0 means no bound (Code, Vibe).
	MaxSteps int
	// How much the agent asks before acting (VB-11 wires the UI; Vibe is
	// "ask a lot").
	AskLevel string
	// Response style for summaries (VB-1 wires the prompts; Vibe is "plain").
	SummaryStyle string
	// Whether a session of this kind must be bound to a workspace.
	RequiresWorkspace bool
	// Whether build turns refuse to run until the plan is approved
	// (VB-0's minimal gate; VB-2 extends it with plan storage).
	RequiresPlanApproval bool
	// Whether shell execution is disabled unless a sandbox layer is engaged
	// (Vibe rule 6; enforced per turn in the chat route).
	RequiresSandboxForShell bool
	// Model role slots this profile may configure (Phase 9 MR-1). Empty means
	// roles are unsupported (Chat, Vibe); Code opts into all slots. A role
	// assignment grants no capabilities beyond the profile's normal policy.
	AllowedRoles []string
}

// AllModelRoles is the full Phase 9 role set, in canonical slot order.
var AllModelRoles = append([]string(nil), ModelRoleSlots...)

// CodeModes are the composer modes a Code session may use.
var CodeModes = []string{"build", "plan", "next", "ask"}

// Profiles for the three kinds. Force stays a runtime construct, not a
// profile: Force sessions are created and driven by the Force runtime only.
var profiles = map[string]Profile{
	"chat": {
		Kind:      "chat",
		ToolNames: []string{"web_fetch"},
		// The stored default stays folder_jail (historic behavior); the turn
		// route forces every chat turn to read_only regardless.
		DefaultPermission:  "folder_jail",
		AllowedPermissions: []string{"read_only"},
		StrictPermissions:  false,
		AllowedModes:       []string{"chat"},
		DefaultMode:        "chat",
		MaxSteps:           ChatMaxSteps,
		AskLevel:           "never",
		SummaryStyle:       "chat",
		RequiresWorkspace:  false,
	},
	"code": {
		Kind:               "code",
		ToolNames:          nil,
		DefaultPermission:  "folder_jail",
		AllowedPermissions: []string{"folder_jail", "read_only", "extended_path", "full_disk"},
		StrictPermissions:  true,
		AllowedModes:       CodeModes,
		DefaultMode:        "build",
		MaxSteps:           0,
		AskLevel:           "normal",
		SummaryStyle:       "developer",
		RequiresWorkspace:  true,
		AllowedRoles:       AllModelRoles,
	},
	"vibe": {
		Kind:                    "vibe",
		ToolNames:               nil,
		DefaultPermission:       "folder_jail",
		AllowedPermissions:      []string{"folder_jail"},
		StrictPermissions:       true,
		AllowedModes:            []string{"plan", "build", "ask"},
		DefaultMode:             "plan",
		MaxSteps:                0,
		AskLevel:                "ask_a_lot",
		SummaryStyle:            "plain",
		RequiresWorkspace:       true,
		RequiresPlanApproval:    true,
		RequiresSandboxForShell: true,
	},
}

// ForKind returns the profile for a session kind. Force has no profile: the
// Force runtime drives those sessions.
func ForKind(kind string) (Profile, error) {
	profile, ok := profiles[strings.ToLower(strings.TrimSpace(kind))]
	if !ok {
		return Profile{}, fmt.Errorf("no agent profile for kind %q", kind)
	}
	return profile, nil
}

// AllowsMode reports whether the profile accepts a composer mode.
func (p Profile) AllowsMode(mode string) bool {
	mode = strings.ToLower(strings.TrimSpace(mode))
	for _, allowed := range p.AllowedModes {
		if allowed == mode {
			return true
		}
	}
	return false
}

// AllowsPermission reports whether the profile accepts a permission mode.
func (p Profile) AllowsPermission(mode string) bool {
	mode = strings.ToLower(strings.TrimSpace(mode))
	for _, allowed := range p.AllowedPermissions {
		if allowed == mode {
			return true
		}
	}
	return false
}

// AllowsRole reports whether the profile accepts a model role slot. Chat and
// Vibe have no role slots; Code accepts the six Phase 9 slots.
func (p Profile) AllowsRole(role string) bool {
	role = strings.ToLower(strings.TrimSpace(role))
	for _, allowed := range p.AllowedRoles {
		if allowed == role {
			return true
		}
	}
	return false
}

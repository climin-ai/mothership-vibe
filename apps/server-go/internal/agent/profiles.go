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
	// mode into this set — a hand-crafted request cannot widen it.
	AllowedPermissions []string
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
}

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
		AllowedModes:       []string{"chat"},
		DefaultMode:        "chat",
		MaxSteps:           ChatMaxSteps,
		AskLevel:           "never",
		SummaryStyle:       "chat",
	},
	"code": {
		Kind:               "code",
		ToolNames:          nil,
		DefaultPermission:  "folder_jail",
		AllowedPermissions: []string{"folder_jail", "read_only", "extended_path", "full_disk"},
		AllowedModes:       CodeModes,
		DefaultMode:        "build",
		MaxSteps:           0,
		AskLevel:           "normal",
		SummaryStyle:       "developer",
	},
	"vibe": {
		Kind:               "vibe",
		ToolNames:          nil,
		DefaultPermission:  "folder_jail",
		AllowedPermissions: []string{"folder_jail"},
		AllowedModes:       []string{"plan", "build", "ask"},
		DefaultMode:        "plan",
		MaxSteps:           0,
		AskLevel:           "ask_a_lot",
		SummaryStyle:       "plain",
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

package policy

import (
	"strings"
)

// Risk labels (vibe.md VB-1): plain-language severity for Vibe mode surfaces.
// Code mode never shows them — its approval cards keep the technical reason.
type Risk string

const (
	// RiskLow: edits inside the folder — snapshots and checkpoints protect it.
	RiskLow Risk = "low"
	// RiskMedium: runs a command, fetches a web page — the outside world.
	RiskMedium Risk = "medium"
	// RiskHigh: touches outside the folder, deletes, or trips a .env-style
	// guard the ruleset marks as ask.
	RiskHigh Risk = "high"
)

// RiskFor maps a tool call (with its policy Decision) to a risk label:
//   - Low: edit a file inside the folder (snapshots protect it).
//   - Medium: run a command, install a package, fetch a web page.
//   - High: a path outside the folder, file deletions, or anything the
//     ruleset/guards mark as ask (.env guards, external directories).
func RiskFor(toolName string, rule string) Risk {
	rule = strings.ToLower(strings.TrimSpace(rule))
	// High: the deciding rule points outside the folder or at guarded files.
	switch {
	case strings.Contains(rule, "external_directory"),
		strings.Contains(rule, "guard:"),
		strings.Contains(rule, "deny"):
		return RiskHigh
	}
	if strings.EqualFold(toolName, "run_command") || strings.EqualFold(toolName, "web_fetch") {
		return RiskMedium
	}
	return RiskLow
}

// PlainReason maps a Decision's Rule and Source to one plain sentence
// (vibe.md VB-1). Code mode keeps the technical reason; Vibe mode shows this.
func PlainReason(rule, source string) string {
	rule = strings.ToLower(strings.TrimSpace(rule))
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "deployment":
		return "This kind of action is switched off in the app settings."
	case "mode":
		return "This turn is read-only, so nothing can be changed right now."
	case "guard":
		return "Protected files (like .env) are never read or changed."
	case "doom_loop":
		return "The same step kept failing, so it stopped to avoid a loop."
	case "approval":
		if strings.Contains(rule, "grant:") {
			return "Allowed because you approved this earlier."
		}
		return "Waiting for your approval before anything happens."
	}
	switch {
	case strings.Contains(rule, "external_directory"):
		return "The path is outside the project folder."
	case strings.Contains(rule, "guard:"):
		return "Protected files (like .env) are never read or changed."
	case strings.Contains(rule, "deny"):
		return "One of your approval rules says no to this."
	case strings.Contains(rule, "grant:"):
		return "Allowed because you approved this earlier."
	case strings.Contains(rule, "shell_disabled"):
		return "Command running is switched off in the app settings."
	case strings.Contains(rule, "read_only"):
		return "This turn is read-only, so nothing can be changed right now."
	case strings.Contains(rule, "doom_loop"):
		return "The same step kept failing, so it stopped to avoid a loop."
	}
	return "Checked against the project's safety rules."
}

package policy

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// PermissionMode is one of the four composer permission modes (PRD.md §5.1 E1).
type PermissionMode string

const (
	// ModeFolderJail (default): every tool is restricted to the workspace folder.
	ModeFolderJail PermissionMode = "folder_jail"
	// ModeReadOnly: read tools only; write_file and run_command are refused.
	ModeReadOnly PermissionMode = "read_only"
	// ModeExtendedPath: the workspace plus an operator-provisioned extra root;
	// writes inside the extra root require approval.
	ModeExtendedPath PermissionMode = "extended_path"
	// ModeFullDisk: every tool call requires approval (must be provisioned).
	ModeFullDisk PermissionMode = "full_disk"
)

// ParsePermissionMode validates a permission mode string.
func ParsePermissionMode(value string) (PermissionMode, bool) {
	switch PermissionMode(strings.TrimSpace(value)) {
	case ModeFolderJail:
		return ModeFolderJail, true
	case ModeReadOnly:
		return ModeReadOnly, true
	case ModeExtendedPath:
		return ModeExtendedPath, true
	case ModeFullDisk:
		return ModeFullDisk, true
	default:
		return "", false
	}
}

// ValidPermissionMode reports whether value is one of the four modes.
func ValidPermissionMode(value string) bool {
	_, ok := ParsePermissionMode(value)
	return ok
}

// DefaultDoomLoopThreshold is how many identical failing calls raise the
// doom_loop prompt (the call that reaches the threshold asks).
const DefaultDoomLoopThreshold = 3

// Config is the deployment-level policy configuration. The provisioning flags
// come from the operator (settings/env), never from the client.
type Config struct {
	// ShellEnabled is the deployment toggle (VIBE_SHELL_ENABLED). It outranks
	// every mode, rule and approval.
	ShellEnabled bool
	// ExtendedRoot is the operator-provisioned extra folder for extended_path.
	ExtendedRoot string
	// FullDiskEnabled must be true for full_disk to be usable at all.
	FullDiskEnabled bool
	// DoomLoopThreshold is the number of repeated identical failing calls that
	// triggers the doom_loop prompt (default 3).
	DoomLoopThreshold int
}

// Request is one tool call to evaluate. The caller (orchestrator/chat layer)
// fills it from the session, the tool arguments and the session's grants.
type Request struct {
	Mode PermissionMode
	// Tool is the locked tool name (list_files, read_file, write_file,
	// search_code, run_command, git_diff, web_fetch).
	Tool string
	// Resource is what rules match against: a workspace-relative path for the
	// file tools, the command string for run_command, the URL for web_fetch.
	Resource string
	// Path is the absolute path the call would touch, when the tool has one
	// (file tools: the target path; run_command: the working directory).
	// Empty for non-path tools (web_fetch). Relative paths are resolved
	// against Workspace.
	Path string
	// Workspace is the canonical workspace root.
	Workspace string
	// Rules is the session/workspace ruleset.
	Rules RuleSet
	// Grants are the session-scoped "remember for session" approvals.
	Grants []Grant
	// RepeatCount is how many times this exact call already failed in the
	// current run before this attempt (doom-loop detection).
	RepeatCount int
}

// Decision is the policy verdict for one tool call.
type Decision struct {
	// Effect is allow, ask or deny.
	Effect Effect
	// Blocked is the ToolResult.blocked reason when Effect is deny:
	// read_only | sandbox_violation | doom_loop | approval_required.
	Blocked string
	// Rule identifies what decided the call: e.g. "deployment:shell_disabled",
	// "mode:read_only", "external_directory", "guard:*.env",
	// "deny run_command:rm *", "grant:run_command:git *", "doom_loop".
	Rule string
	// Source is the deciding stage: deployment | mode | ruleset | guard |
	// approval | doom_loop.
	Source string
	// Reason is a human-readable explanation for the approval card or the
	// model-facing blocked message.
	Reason string
	// Approval is true when Effect is ask and the user must be prompted.
	Approval bool
	// ApprovalPattern is the resource pattern offered for "remember for
	// session" when the call is approved.
	ApprovalPattern string
}

// IsMutatingTool reports whether a tool can change files or run processes.
func IsMutatingTool(tool string) bool {
	switch tool {
	case "write_file", "run_command":
		return true
	default:
		return false
	}
}

// Evaluate applies the policy order — deployment toggle → permission mode →
// ruleset → doom loop → approval grants — and returns the verdict.
func Evaluate(cfg Config, req Request) Decision {
	// 1. Deployment toggle: outranks every mode, rule and approval.
	if req.Tool == "run_command" && !cfg.ShellEnabled {
		return Decision{
			Effect:  EffectDeny,
			Blocked: "sandbox_violation",
			Rule:    "deployment:shell_disabled",
			Source:  "deployment",
			Reason:  tools.ShellDisabledMessage,
		}
	}

	// 2. Permission mode.
	modeDecision, denied := evaluateMode(cfg, req)
	if denied {
		return modeDecision
	}

	// 3. Ruleset + built-in guards.
	rsResult := req.Rules.Decide(req.Tool, req.Resource)
	if rsResult.Effect == EffectDeny {
		return Decision{
			Effect:  EffectDeny,
			Blocked: "sandbox_violation",
			Rule:    rsResult.Rule,
			Source:  "ruleset",
			Reason:  fmt.Sprintf("Blocked by rule: %s", rsResult.Rule),
		}
	}

	// 4. Doom loop: repeated identical failing calls ask for a decision.
	threshold := cfg.DoomLoopThreshold
	if threshold <= 0 {
		threshold = DefaultDoomLoopThreshold
	}
	if req.RepeatCount >= threshold {
		return Decision{
			Effect:   EffectAsk,
			Rule:     "doom_loop",
			Source:   "doom_loop",
			Reason:   fmt.Sprintf("This exact call has already failed %d times — continue?", req.RepeatCount),
			Approval: true,
		}
	}

	// 5. Combine asks (mode ask wins over ruleset ask; either needs approval).
	ask := modeDecision
	if ask.Effect != EffectAsk && rsResult.Effect == EffectAsk {
		ask = Decision{
			Effect: EffectAsk,
			Rule:   rsResult.Rule,
			Source: rsResult.Source,
			Reason: askReason(req.Tool, rsResult),
		}
	}
	if ask.Effect == EffectAsk {
		// Remembered session grants satisfy an ask.
		if grant, ok := matchGrant(req.Grants, req.Tool, req.Resource); ok {
			return Decision{
				Effect: EffectAllow,
				Rule:   "grant:" + grant.Tool + ":" + grant.Pattern,
				Source: "approval",
				Reason: fmt.Sprintf("Approved by session grant %s:%s", grant.Tool, grant.Pattern),
			}
		}
		ask.Approval = true
		ask.ApprovalPattern = GrantPattern(req.Tool, req.Resource)
		return ask
	}

	// Allowed: report the deciding rule when one matched, else the mode.
	if rsResult.Effect == EffectAllow {
		return Decision{
			Effect: EffectAllow,
			Rule:   rsResult.Rule,
			Source: rsResult.Source,
			Reason: fmt.Sprintf("Allowed by %s", rsResult.Rule),
		}
	}
	return Decision{
		Effect: EffectAllow,
		Rule:   "mode:" + string(req.Mode),
		Source: "mode",
		Reason: fmt.Sprintf("Allowed by permission mode %s", req.Mode),
	}
}

// evaluateMode applies the mode rules. The bool result is true when the mode
// denies the call outright; otherwise the decision is EffectAllow or EffectAsk
// (ask for writes in the extended root, or every call in full_disk).
func evaluateMode(cfg Config, req Request) (Decision, bool) {
	switch req.Mode {
	case ModeReadOnly:
		if IsMutatingTool(req.Tool) {
			return Decision{
				Effect:  EffectDeny,
				Blocked: "read_only",
				Rule:    "mode:read_only",
				Source:  "mode",
				Reason:  fmt.Sprintf("%s is not available in read-only mode", req.Tool),
			}, true
		}
		if req.Path != "" && !PathInside(req.Path, req.Workspace) {
			return externalDirectoryDeny(req.Path), true
		}
		return Decision{Effect: EffectAllow, Rule: "mode:read_only", Source: "mode"}, false

	case ModeFolderJail:
		if req.Path != "" && !PathInside(req.Path, req.Workspace) {
			return externalDirectoryDeny(req.Path), true
		}
		return Decision{Effect: EffectAllow, Rule: "mode:folder_jail", Source: "mode"}, false

	case ModeExtendedPath:
		if strings.TrimSpace(cfg.ExtendedRoot) == "" {
			return Decision{
				Effect:  EffectDeny,
				Blocked: "sandbox_violation",
				Rule:    "mode:extended_path",
				Source:  "mode",
				Reason:  "Extra path access is not enabled",
			}, true
		}
		if req.Path != "" && !PathInside(req.Path, req.Workspace) {
			if !PathInside(req.Path, cfg.ExtendedRoot) {
				return externalDirectoryDeny(req.Path), true
			}
			if IsMutatingTool(req.Tool) {
				return Decision{
					Effect: EffectAsk,
					Rule:   "external_directory",
					Source: "mode",
					Reason: fmt.Sprintf("Writing outside the workspace folder (%s) requires approval", req.Path),
				}, false
			}
		}
		return Decision{Effect: EffectAllow, Rule: "mode:extended_path", Source: "mode"}, false

	case ModeFullDisk:
		if !cfg.FullDiskEnabled {
			return Decision{
				Effect:  EffectDeny,
				Blocked: "sandbox_violation",
				Rule:    "mode:full_disk",
				Source:  "mode",
				Reason:  "Full disk access is not enabled",
			}, true
		}
		return Decision{
			Effect: EffectAsk,
			Rule:   "mode:full_disk",
			Source: "mode",
			Reason: "Full disk access requires approval for every call",
		}, false

	default:
		return Decision{
			Effect:  EffectDeny,
			Blocked: "sandbox_violation",
			Rule:    "mode:invalid",
			Source:  "mode",
			Reason:  fmt.Sprintf("unknown permission mode %q", req.Mode),
		}, true
	}
}

// externalDirectoryDeny is the external_directory guard: a path outside the
// roots the mode allows is refused.
func externalDirectoryDeny(path string) Decision {
	return Decision{
		Effect:  EffectDeny,
		Blocked: "sandbox_violation",
		Rule:    "external_directory",
		Source:  "mode",
		Reason:  fmt.Sprintf("external_directory: %s is outside the allowed folders", path),
	}
}

// askReason builds the approval-card reason for a ruleset/guard ask.
func askReason(tool string, result MatchResult) string {
	if result.Source == "guard" {
		return fmt.Sprintf("%s would modify an .env file — approval required", tool)
	}
	return fmt.Sprintf("Approval required by rule: %s", result.Rule)
}

// PathInside reports whether path is root or a descendant of root. Relative
// paths are resolved against root. An empty root never contains anything
// (except the empty path, which is not a path at all).
func PathInside(path, root string) bool {
	if strings.TrimSpace(path) == "" || strings.TrimSpace(root) == "" {
		return false
	}
	cleanRoot, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return false
	}
	p := path
	if !filepath.IsAbs(p) {
		p = filepath.Join(cleanRoot, p)
	}
	cleanPath, err := filepath.Abs(filepath.Clean(p))
	if err != nil {
		return false
	}
	if cleanPath == cleanRoot {
		return true
	}
	prefix := cleanRoot
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(cleanPath, prefix)
}

// matchGrant finds a session grant matching the tool and resource.
func matchGrant(grants []Grant, tool, resource string) (Grant, bool) {
	for _, grant := range grants {
		if grant.Matches(tool, resource) {
			return grant, true
		}
	}
	return Grant{}, false
}

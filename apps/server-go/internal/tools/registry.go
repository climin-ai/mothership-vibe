package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ToolResult is the structured result returned to the model instead of an
// error: a blocked or failing tool never crashes the stream.
type ToolResult struct {
	OK        bool   `json:"ok"`
	Output    string `json:"output"`
	Truncated bool   `json:"truncated,omitempty"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	// SandboxLayer is the kernel containment engaged for run_command:
	// none | bwrap | bwrap+landlock | bwrap+seccomp | bwrap+landlock+seccomp.
	// Empty for tools that do not spawn processes.
	SandboxLayer string `json:"sandbox_layer,omitempty"`
	// Blocked is the machine-readable refusal reason:
	// sandbox_violation | protected_path | read_only | approval_required | doom_loop.
	Blocked string `json:"blocked,omitempty"`
}

// Tool is one agent tool.
type Tool interface {
	Name() string
	Execute(ctx context.Context, root string, rawArgs json.RawMessage) ToolResult
}

// Registry maps tool names to implementations.
type Registry struct {
	tools       map[string]Tool
	order       []string
	sandboxCaps SandboxCapabilities
}

// Options configures optional tool behaviour at registry construction.
type Options struct {
	// ShellEnabled is the deployment toggle for run_command (VIBE_SHELL_ENABLED).
	// The zero value keeps shell execution off.
	ShellEnabled bool
	// ShellTimeout is the per-call run_command timeout (default 60 s, max 600 s).
	ShellTimeout time.Duration
	// SandboxMode is VIBE_SANDBOX_MODE: "" (auto), auto, off or bwrap.
	SandboxMode string
	// SandboxCaps overrides host capability detection (tests). Nil detects
	// bwrap/Landlock/seccomp at construction time.
	SandboxCaps *SandboxCapabilities
}

// NewRegistry builds the registry with the complete locked tool set
// (list_files, read_file, write_file, search_code, run_command, git_diff,
// web_fetch, ask_user — 7 + ask_user, VB-11) in PRD order, with shell execution disabled.
func NewRegistry() *Registry {
	return NewRegistryWithOptions(Options{})
}

// NewRegistryWithOptions is NewRegistry with explicit run_command settings.
func NewRegistryWithOptions(opts Options) *Registry {
	caps := DetectSandboxCapabilities()
	if opts.SandboxCaps != nil {
		caps = *opts.SandboxCaps
	}
	plan := ResolveSandboxPlan(opts.SandboxMode, caps)
	r := &Registry{tools: make(map[string]Tool), sandboxCaps: caps}
	r.Register(&listFilesTool{})
	r.Register(&readFileTool{})
	r.Register(&writeFileTool{})
	r.Register(newSearchCodeTool(SearchCodeTimeoutSec * time.Second))
	r.Register(newRunCommandTool(opts.ShellEnabled, opts.ShellTimeout, plan))
	r.Register(newGitDiffTool(GitDiffTimeoutSec * time.Second))
	r.Register(newWebFetchTool(WebFetchTimeout))
	r.Register(&askUserTool{})
	return r
}

// UpdateShellPolicy applies a live shell-policy change (Settings → Shell &
// Sandbox: shell_enabled, shell_timeout_seconds, sandbox_mode). It takes
// effect on the next run_command call.
func (r *Registry) UpdateShellPolicy(enabled bool, timeout time.Duration, sandboxMode string) SandboxPlan {
	plan := ResolveSandboxPlan(sandboxMode, r.sandboxCaps)
	if tool, ok := r.tools["run_command"]; ok {
		if rc, ok := tool.(*runCommandTool); ok {
			rc.setRuntime(enabled, timeout, plan)
		}
	}
	return plan
}

// ShellStatus returns the live sandbox plan for run_command and the detected
// host capabilities (used by GET /system).
func (r *Registry) ShellStatus() (SandboxPlan, SandboxCapabilities) {
	if tool, ok := r.tools["run_command"]; ok {
		if rc, ok := tool.(*runCommandTool); ok {
			return rc.currentRuntime().sandbox, r.sandboxCaps
		}
	}
	return ResolveSandboxPlan(SandboxModeOff, r.sandboxCaps), r.sandboxCaps
}

func (r *Registry) Register(t Tool) {
	if _, exists := r.tools[t.Name()]; !exists {
		r.order = append(r.order, t.Name())
	}
	r.tools[t.Name()] = t
}

// Clone returns a registry with the same tools and sandbox capabilities, so a
// caller (the Force runtime) can register extra tools for one agent without
// affecting the shared registry. The tool instances are shared; they are safe
// for concurrent use.
func (r *Registry) Clone() *Registry {
	c := &Registry{
		tools:       make(map[string]Tool, len(r.tools)),
		order:       append([]string(nil), r.order...),
		sandboxCaps: r.sandboxCaps,
	}
	for name, t := range r.tools {
		c.tools[name] = t
	}
	return c
}

func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Names lists the registered tools in registration order.
func (r *Registry) Names() []string {
	out := make([]string, len(r.order))
	copy(out, r.order)
	return out
}

// Execute runs a tool by name. Unknown tools and bad arguments return an
// error ToolResult (never a panic).
func (r *Registry) Execute(ctx context.Context, name, root string, rawArgs json.RawMessage) ToolResult {
	t, ok := r.tools[name]
	if !ok {
		return errorResult(fmt.Sprintf("unknown tool: %s", name))
	}
	if len(bytes.TrimSpace(rawArgs)) == 0 {
		rawArgs = json.RawMessage("{}")
	}
	return t.Execute(ctx, root, rawArgs)
}

func errorResult(msg string) ToolResult {
	return ToolResult{OK: false, Output: msg}
}

// sandboxErrorResult maps sandbox/protected-path errors to blocked results and
// everything else to a plain error result.
func sandboxErrorResult(err error) ToolResult {
	switch {
	case errors.Is(err, ErrSandboxViolation):
		return ToolResult{OK: false, Output: err.Error(), Blocked: "sandbox_violation"}
	case errors.Is(err, ErrProtectedPath):
		return ToolResult{OK: false, Output: err.Error(), Blocked: "protected_path"}
	default:
		return errorResult(err.Error())
	}
}

// decodeArgs strictly decodes tool arguments (unknown fields rejected).
func decodeArgs(raw json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid arguments: %v", err)
	}
	if dec.More() {
		return errors.New("invalid arguments: unexpected trailing data")
	}
	return nil
}

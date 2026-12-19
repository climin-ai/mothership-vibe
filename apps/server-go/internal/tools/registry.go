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
	tools map[string]Tool
	order []string
}

// NewRegistry builds the registry with the tools implemented so far
// (list_files, read_file, write_file, search_code, git_diff), in the locked
// PRD tool order. run_command and web_fetch arrive later in Phase 2/3.
func NewRegistry() *Registry {
	r := &Registry{tools: make(map[string]Tool)}
	r.Register(&listFilesTool{})
	r.Register(&readFileTool{})
	r.Register(&writeFileTool{})
	r.Register(newSearchCodeTool(SearchCodeTimeoutSec * time.Second))
	r.Register(newGitDiffTool(GitDiffTimeoutSec * time.Second))
	return r
}

func (r *Registry) Register(t Tool) {
	if _, exists := r.tools[t.Name()]; !exists {
		r.order = append(r.order, t.Name())
	}
	r.tools[t.Name()] = t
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

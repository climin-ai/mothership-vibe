package policy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// HookFile is the workspace-relative lifecycle hooks configuration file
// (PRD.md §5.1 E4, docs/API.md §11). It is read from the workspace root before
// every run; there is no HTTP endpoint and no database table in v1.
const HookFile = "hooks.json"

const (
	// DefaultHookTimeout is the default per-hook time limit (PRD.md §5.1 E4).
	DefaultHookTimeout = 30 * time.Second
	// MaxHookTimeout caps any hook's timeout_seconds, even if the file asks for
	// more.
	MaxHookTimeout = 30 * time.Second
	// HookMaxOutputBytes caps the stdout kept from one hook process.
	HookMaxOutputBytes = 64 << 10
	// HookFileMaxBytes caps the size of hooks.json read from disk.
	HookFileMaxBytes = 1 << 20
	// HookBlockedReason is the ToolResult.blocked reason recorded when a
	// PreToolUse hook blocks a call.
	HookBlockedReason = "hook_blocked"
	// DefaultHookBlockReason is the model-facing reason when a blocking hook
	// gives none.
	DefaultHookBlockReason = "Blocked by PreToolUse hook"
	// HookApprovalTool is the tool name used on the approval card when the
	// user must approve a workspace's hooks.json before it runs.
	HookApprovalTool = "hooks"
)

// HookEvent is one lifecycle event a hook can subscribe to.
type HookEvent string

const (
	// HookEventSessionStart fires once at the start of the first run in a
	// session.
	HookEventSessionStart HookEvent = "SessionStart"
	// HookEventPreInvocation fires before every model call (each step).
	HookEventPreInvocation HookEvent = "PreInvocation"
	// HookEventPostInvocation fires after every model call returns.
	HookEventPostInvocation HookEvent = "PostInvocation"
	// HookEventPreToolUse fires before every tool call; it may block the call
	// or rewrite its arguments.
	HookEventPreToolUse HookEvent = "PreToolUse"
	// HookEventPostToolUse fires after a tool has executed.
	HookEventPostToolUse HookEvent = "PostToolUse"
	// HookEventStop fires when a run finishes (completed, failed, aborted or
	// max_steps).
	HookEventStop HookEvent = "Stop"
)

// hookEventOrder is the canonical event order (also the valid set).
var hookEventOrder = []HookEvent{
	HookEventSessionStart,
	HookEventPreInvocation,
	HookEventPostInvocation,
	HookEventPreToolUse,
	HookEventPostToolUse,
	HookEventStop,
}

// ParseHookEvent validates an event name.
func ParseHookEvent(value string) (HookEvent, bool) {
	for _, ev := range hookEventOrder {
		if string(ev) == value {
			return ev, true
		}
	}
	return "", false
}

// Hook is one shell-command hook.
type Hook struct {
	Event HookEvent
	// Matcher is a tool-name wildcard (MatchPattern, e.g. "run_command" or
	// "write_*") applied to PreToolUse and PostToolUse. Empty or "*" matches
	// every tool. Ignored for the other events.
	Matcher string
	// Command runs through `sh -c` in the workspace root with a scrubbed
	// environment (PROJECT_ROOT points at the workspace) and a JSON document on
	// stdin.
	Command string
	// Timeout bounds the hook process; zero means DefaultHookTimeout.
	Timeout time.Duration
}

// HookInput is the JSON document written to a hook's stdin.
type HookInput struct {
	Event         string          `json:"event"`
	SessionID     string          `json:"session_id,omitempty"`
	RunID         string          `json:"run_id,omitempty"`
	WorkspaceRoot string          `json:"workspace_root,omitempty"`
	Step          int             `json:"step,omitempty"`
	Steps         int             `json:"steps,omitempty"`
	Prompt        string          `json:"prompt,omitempty"`
	ToolName      string          `json:"tool_name,omitempty"`
	ToolCallID    string          `json:"tool_call_id,omitempty"`
	ToolInput     json.RawMessage `json:"tool_input,omitempty"`
	Text          string          `json:"text,omitempty"`
	FinishReason  string          `json:"finish_reason,omitempty"`
	Status        string          `json:"status,omitempty"`
	ToolCalls     []HookToolCall  `json:"tool_calls,omitempty"`
	ToolOutput    *HookToolOutput `json:"tool_output,omitempty"`
	Usage         *HookUsage      `json:"usage,omitempty"`
}

// HookToolCall is one tool call requested by the model (PostInvocation).
type HookToolCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// HookToolOutput is the result of a tool execution (PostToolUse).
type HookToolOutput struct {
	OK           bool   `json:"ok"`
	Blocked      string `json:"blocked,omitempty"`
	Output       string `json:"output"`
	Truncated    bool   `json:"truncated,omitempty"`
	ExitCode     *int   `json:"exit_code,omitempty"`
	SandboxLayer string `json:"sandbox_layer,omitempty"`
}

// HookUsage is the model usage of one invocation (PostInvocation / Stop).
type HookUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// HookResult is the merged verdict of the hooks that ran for one event. Only
// PreToolUse output is interpreted:
//
//	{"block": true, "reason": "..."}        stops the tool before it runs
//	{"rewrite": {"path": "...", ...}}        replaces the tool arguments object
//
// Every other event is observational: stdout is ignored.
type HookResult struct {
	Block   bool            `json:"block,omitempty"`
	Reason  string          `json:"reason,omitempty"`
	Rewrite json.RawMessage `json:"rewrite,omitempty"`
}

// HookSet is the hooks loaded from one workspace's hooks.json. It is
// immutable after loading and safe for concurrent use.
type HookSet struct {
	hooks map[HookEvent][]Hook
	// Hash is the hex SHA-256 of the hooks.json bytes that produced this set.
	// The chat handler binds the user's approval (and "remember for session"
	// grants) to this hash, so editing the file re-prompts.
	Hash string
	// Sandbox, when non-nil, runs every hook command through the same kernel
	// sandbox as run_command (bwrap + Landlock + seccomp). The chat handler
	// sets it; nil is for direct unit tests and policy-level use only.
	Sandbox *tools.SandboxPlan
	// Logger receives fail-open warnings; nil means slog.Default().
	Logger *slog.Logger
}

// NewHookSet builds a set from explicit hooks (each hook's Event selects its
// event).
func NewHookSet(hooks ...Hook) *HookSet {
	s := &HookSet{hooks: make(map[HookEvent][]Hook)}
	for _, h := range hooks {
		if _, ok := ParseHookEvent(string(h.Event)); !ok || strings.TrimSpace(h.Command) == "" {
			continue
		}
		s.hooks[h.Event] = append(s.hooks[h.Event], normalizeHook(h))
	}
	return s
}

func normalizeHook(h Hook) Hook {
	h.Command = strings.TrimSpace(h.Command)
	h.Matcher = strings.TrimSpace(h.Matcher)
	if h.Timeout <= 0 {
		h.Timeout = DefaultHookTimeout
	}
	if h.Timeout > MaxHookTimeout {
		h.Timeout = MaxHookTimeout
	}
	return h
}

func (s *HookSet) logger() *slog.Logger {
	if s != nil && s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// Len is the number of hooks in the set.
func (s *HookSet) Len() int {
	if s == nil {
		return 0
	}
	n := 0
	for _, ev := range hookEventOrder {
		n += len(s.hooks[ev])
	}
	return n
}

// Events lists the events that have at least one hook, in canonical order.
func (s *HookSet) Events() []HookEvent {
	if s == nil {
		return nil
	}
	var out []HookEvent
	for _, ev := range hookEventOrder {
		if len(s.hooks[ev]) > 0 {
			out = append(out, ev)
		}
	}
	return out
}

// hooksFile is the on-disk hooks.json schema:
//
//	{"hooks": {"PreToolUse": [{"matcher": "run_command", "command": "...", "timeout_seconds": 30}]}}
type hooksFile struct {
	Hooks map[string][]hookFileEntry `json:"hooks"`
}

type hookFileEntry struct {
	Matcher        string `json:"matcher,omitempty"`
	Command        string `json:"command"`
	TimeoutSeconds *int   `json:"timeout_seconds,omitempty"`
}

// LoadHooks reads <workspace>/hooks.json. A missing file is not an error
// (empty set). The file is opened with O_NOFOLLOW and must be a regular file
// of at most HookFileMaxBytes, so a repository cannot point hooks.json at a
// host file or special file. Malformed files return an error; callers fail
// open by logging a warning and running with no hooks.
func LoadHooks(path string) (*HookSet, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return NewHookSet(), nil
		}
		return nil, fmt.Errorf("open %s: %w", HookFile, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", HookFile, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file (symlinks and special files are refused)", HookFile)
	}
	data, err := io.ReadAll(io.LimitReader(f, HookFileMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", HookFile, err)
	}
	if len(data) > HookFileMaxBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", HookFile, HookFileMaxBytes)
	}
	set, err := ParseHooks(data)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	set.Hash = hex.EncodeToString(sum[:])
	return set, nil
}

// ParseHooks validates a hooks.json document.
func ParseHooks(data []byte) (*HookSet, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("%s: file is empty", HookFile)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var doc hooksFile
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%s: %w", HookFile, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: unexpected trailing data", HookFile)
	}
	set := &HookSet{hooks: make(map[HookEvent][]Hook)}
	for name, entries := range doc.Hooks {
		event, ok := ParseHookEvent(name)
		if !ok {
			return nil, fmt.Errorf("%s: unknown hook event %q", HookFile, name)
		}
		for i, entry := range entries {
			command := strings.TrimSpace(entry.Command)
			if command == "" {
				return nil, fmt.Errorf("%s: %s[%d]: command is required", HookFile, name, i)
			}
			timeout := DefaultHookTimeout
			if entry.TimeoutSeconds != nil {
				secs := *entry.TimeoutSeconds
				if secs < 1 || secs > int(MaxHookTimeout/time.Second) {
					return nil, fmt.Errorf("%s: %s[%d]: timeout_seconds must be between 1 and %d", HookFile, name, i, int(MaxHookTimeout/time.Second))
				}
				timeout = time.Duration(secs) * time.Second
			}
			set.hooks[event] = append(set.hooks[event], Hook{
				Event:   event,
				Matcher: strings.TrimSpace(entry.Matcher),
				Command: command,
				Timeout: timeout,
			})
		}
	}
	return set, nil
}

// Run executes every matching hook for event in order and returns the merged
// PreToolUse verdict.
//
// Hooks fail open: a hook that cannot start, times out, exits non-zero or
// writes invalid JSON is logged as a warning and ignored — it never blocks the
// agent loop by accident. Only an explicit `{"block": true}` on stdout blocks.
// For PreToolUse, a rewrite is applied to ToolInput for later hooks and
// returned as HookResult.Rewrite; the first block stops the chain.
func (s *HookSet) Run(ctx context.Context, event HookEvent, input HookInput) HookResult {
	var result HookResult
	if s == nil {
		return result
	}
	hooks := s.hooks[event]
	if len(hooks) == 0 {
		return result
	}
	input.Event = string(event)
	for _, hook := range hooks {
		if (event == HookEventPreToolUse || event == HookEventPostToolUse) &&
			hook.Matcher != "" && hook.Matcher != "*" && !MatchPattern(hook.Matcher, input.ToolName) {
			continue
		}
		in := input
		if event == HookEventPreToolUse && len(result.Rewrite) > 0 {
			in.ToolInput = result.Rewrite
		}
		stdout, ok := s.runOne(ctx, hook, in)
		if !ok || event != HookEventPreToolUse {
			continue
		}
		trimmed := bytes.TrimSpace(stdout)
		if len(trimmed) == 0 {
			continue
		}
		var out HookResult
		if err := json.Unmarshal(trimmed, &out); err != nil {
			s.logger().Warn("hook output is not valid JSON — failing open",
				"event", event, "command", hook.Command, "error", err)
			continue
		}
		if out.Block {
			reason := strings.TrimSpace(out.Reason)
			if reason == "" {
				reason = DefaultHookBlockReason
			}
			return HookResult{Block: true, Reason: reason}
		}
		if len(bytes.TrimSpace(out.Rewrite)) > 0 && string(bytes.TrimSpace(out.Rewrite)) != "null" {
			rewrite := bytes.TrimSpace(out.Rewrite)
			var obj map[string]json.RawMessage
			if err := json.Unmarshal(rewrite, &obj); err != nil || obj == nil {
				s.logger().Warn("hook rewrite is not a JSON object — failing open",
					"event", event, "command", hook.Command)
				continue
			}
			result.Rewrite = append(json.RawMessage(nil), rewrite...)
		}
	}
	return result
}

// runOne executes one hook process. ok is false when the hook failed and
// should be ignored (the reason has already been logged).
func (s *HookSet) runOne(ctx context.Context, hook Hook, input HookInput) (stdout []byte, ok bool) {
	payload, err := json.Marshal(input)
	if err != nil {
		s.logger().Warn("hook input could not be encoded — failing open", "event", hook.Event, "error", err)
		return nil, false
	}
	payload = append(payload, '\n')

	timeout := hook.Timeout
	if timeout <= 0 {
		timeout = DefaultHookTimeout
	}
	if timeout > MaxHookTimeout {
		timeout = MaxHookTimeout
	}

	env := tools.ScrubbedEnv("VIBE_HOOK_EVENT=" + string(hook.Event))
	if input.WorkspaceRoot != "" {
		env = append(env, "PROJECT_ROOT="+input.WorkspaceRoot)
	}
	var cmd *exec.Cmd
	var extraFiles []*os.File
	cleanup := func() {}
	if s.Sandbox != nil {
		if s.Sandbox.Err != "" || input.WorkspaceRoot == "" {
			s.logger().Warn("hook sandbox unavailable — failing open",
				"event", hook.Event, "command", hook.Command, "error", s.Sandbox.Err)
			return nil, false
		}
		c, files, cl, buildErr := tools.BuildSandboxedShell(*s.Sandbox, hook.Command, input.WorkspaceRoot, input.WorkspaceRoot, env)
		if buildErr != nil {
			s.logger().Warn("hook sandbox could not be prepared — failing open",
				"event", hook.Event, "command", hook.Command, "error", buildErr)
			return nil, false
		}
		cmd, extraFiles, cleanup = c, files, cl
	} else {
		cmd = exec.Command("sh", "-c", hook.Command)
		if input.WorkspaceRoot != "" {
			cmd.Dir = input.WorkspaceRoot
		}
		cmd.Env = env
	}
	defer cleanup()
	cmd.Stdin = bytes.NewReader(payload)
	outBuf := &hookBuffer{limit: HookMaxOutputBytes}
	errBuf := &hookBuffer{limit: 4 << 10}
	cmd.Stdout = outBuf
	cmd.Stderr = errBuf
	// Own process group: a timeout kills the hook's whole tree, not just sh.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := tools.BeforeCommand(ctx, hook.Command); err != nil {
		for _, f := range extraFiles {
			_ = f.Close()
		}
		s.logger().Warn("Hook skipped because its checkpoint could not be saved")
		return nil, false
	}
	if err := cmd.Start(); err != nil {
		for _, f := range extraFiles {
			_ = f.Close()
		}
		s.logger().Warn("hook failed to start — failing open",
			"event", hook.Event, "command", hook.Command, "error", err)
		return nil, false
	}
	for _, f := range extraFiles {
		_ = f.Close()
	}
	pgid := cmd.Process.Pid
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case waitErr := <-waitCh:
		if waitErr != nil {
			s.logger().Warn("hook exited with an error — failing open",
				"event", hook.Event, "command", hook.Command, "error", waitErr, "stderr", strings.TrimSpace(errBuf.String()))
			return nil, false
		}
		return []byte(outBuf.String()), true
	case <-timer.C:
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		<-waitCh
		waitHookGroupGone(pgid)
		s.logger().Warn("hook timed out — failing open",
			"event", hook.Event, "command", hook.Command, "timeout", timeout.String())
		return nil, false
	case <-ctx.Done():
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		<-waitCh
		waitHookGroupGone(pgid)
		s.logger().Warn("hook aborted — failing open",
			"event", hook.Event, "command", hook.Command, "error", ctx.Err())
		return nil, false
	}
}

// waitHookGroupGone waits briefly after SIGKILL so no child of the hook
// outlives the timeout.
func waitHookGroupGone(pgid int) {
	if pgid <= 0 {
		return
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(-pgid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// hookBuffer is a concurrency-safe writer that keeps at most limit bytes and
// always reports a full write so the child never blocks on a full pipe.
type hookBuffer struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

func (b *hookBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if remaining := b.limit - len(b.buf); remaining > 0 {
		if len(p) > remaining {
			b.buf = append(b.buf, p[:remaining]...)
		} else {
			b.buf = append(b.buf, p...)
		}
	}
	return len(p), nil
}

func (b *hookBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

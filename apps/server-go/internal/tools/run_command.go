package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// runCommandRuntime is the live shell configuration (Settings → Shell &
// Sandbox): swapping it takes effect on the next call without rebuilding the
// registry.
type runCommandRuntime struct {
	enabled bool
	timeout time.Duration
	sandbox SandboxPlan
}

type runCommandTool struct {
	runtime atomic.Pointer[runCommandRuntime]
}

type runCommandArgs struct {
	Command string `json:"command"`
	Cwd     string `json:"cwd"`
}

func newRunCommandTool(enabled bool, timeout time.Duration, plan SandboxPlan) *runCommandTool {
	t := &runCommandTool{}
	t.setRuntime(enabled, timeout, plan)
	return t
}

// setRuntime swaps the live shell configuration (used at construction and by
// Registry.UpdateShellPolicy when Settings change).
func (t *runCommandTool) setRuntime(enabled bool, timeout time.Duration, plan SandboxPlan) {
	if timeout <= 0 {
		timeout = RunCommandDefaultTimeout
	}
	if timeout > RunCommandMaxTimeout {
		timeout = RunCommandMaxTimeout
	}
	t.runtime.Store(&runCommandRuntime{enabled: enabled, timeout: timeout, sandbox: plan})
}

func (t *runCommandTool) currentRuntime() *runCommandRuntime {
	rt := t.runtime.Load()
	if rt == nil {
		return &runCommandRuntime{timeout: RunCommandDefaultTimeout, sandbox: ResolveSandboxPlan(SandboxModeOff, SandboxCapabilities{})}
	}
	return rt
}

func (t *runCommandTool) Name() string { return "run_command" }

// ShellDisabledMessage is the blocked result returned when the deployment
// toggle VIBE_SHELL_ENABLED is off (the default).
const ShellDisabledMessage = "Command execution is disabled on this deployment by the server's security policy."

// Execute runs a shell command in the workspace (PRD.md §5.1 C2).
//
// Contract:
//   - shell execution is off by default; when disabled the call is refused
//     before any argument is parsed and no process is ever spawned;
//   - a denylist rejects destructive commands (root deletes, privilege
//     escalation, fork bombs, world-writable chmod, raw device writes, host
//     power control, kill-all, …) and shell writes to `.git`/`.env*`;
//   - the command runs through `sh -c` in the workspace (or a jailed `cwd`)
//     in its own process group, so a timeout or operator abort kills the whole
//     tree and leaves no orphan processes;
//   - stdout and stderr share a 20 KB cap (`truncated` is flagged and the
//     output ends with a note);
//   - the child gets a scrubbed allowlist environment (no VIBE_* variables, API
//     keys, PATs or SSH agent sockets);
//   - when VIBE_SANDBOX_MODE is auto|bwrap and bubblewrap is available, the
//     command runs inside bwrap (read-only system view, private tmpfs /tmp, no
//     network namespace, only the workspace writable, protected paths masked)
//     with optional Landlock and seccomp layers; the engaged layers are
//     reported in SandboxLayer and recorded on tool_calls.
func (t *runCommandTool) Execute(ctx context.Context, root string, rawArgs json.RawMessage) ToolResult {
	rt := t.currentRuntime()
	// Deployment policy outranks every argument, permission mode and approval.
	if !rt.enabled {
		return ToolResult{OK: false, Output: ShellDisabledMessage, Blocked: "sandbox_violation", SandboxLayer: SandboxLayerNone}
	}
	// Fail closed when the requested sandbox mode cannot be satisfied.
	if rt.sandbox.Err != "" {
		return ToolResult{OK: false, Output: rt.sandbox.Err, SandboxLayer: SandboxLayerNone}
	}
	// Early refusals never spawn a process, so no layer engaged.
	noRun := func(res ToolResult) ToolResult {
		res.SandboxLayer = SandboxLayerNone
		return res
	}

	var args runCommandArgs
	if err := decodeArgs(rawArgs, &args); err != nil {
		return noRun(errorResult(err.Error()))
	}
	command := strings.TrimSpace(args.Command)
	if command == "" {
		return noRun(errorResult("invalid arguments: command is required"))
	}
	if reason := checkCommand(command); reason != "" {
		return noRun(ToolResult{OK: false, Output: reason, Blocked: "sandbox_violation"})
	}

	canonRoot, err := CanonicalRoot(root)
	if err != nil {
		return noRun(sandboxErrorResult(err))
	}
	cwd := canonRoot
	if strings.TrimSpace(args.Cwd) != "" {
		resolved, err := ResolvePath(canonRoot, args.Cwd)
		if err != nil {
			return noRun(sandboxErrorResult(err))
		}
		info, statErr := os.Stat(resolved)
		if statErr != nil {
			return noRun(errorResult("cwd does not exist inside the workspace"))
		}
		if !info.IsDir() {
			return noRun(errorResult("cwd is not a directory"))
		}
		cwd = resolved
	}

	if ctx.Err() != nil {
		return noRun(ToolResult{OK: false, Output: "Aborted by operator"})
	}

	if err := BeforeCommand(ctx, command); err != nil {
		return noRun(errorResult("Command stopped because a checkpoint could not be saved"))
	}
	env := scrubbedShellEnv()
	cmd, extraFiles, cleanup, buildErr := BuildSandboxedShell(rt.sandbox, command, cwd, canonRoot, env)
	if buildErr != nil {
		return noRun(errorResult("Failed to prepare sandbox: " + buildErr.Error()))
	}
	defer cleanup()
	buf := &cappedBuffer{limit: RunCommandMaxOutputBytes}
	cmd.Stdout = buf
	cmd.Stderr = buf
	// Own process group: the timeout and the abort kill the whole tree, not
	// just `sh` (which would leave `sleep` children behind).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		for _, f := range extraFiles {
			_ = f.Close()
		}
		return noRun(errorResult("Failed to start command"))
	}
	for _, f := range extraFiles {
		_ = f.Close()
	}
	pgid := cmd.Process.Pid
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	timer := time.NewTimer(rt.timeout)
	defer timer.Stop()

	var res ToolResult
	select {
	case waitErr := <-waitCh:
		res = finishRunCommand(waitErr, buf)
	case <-timer.C:
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		<-waitCh
		waitProcessGroupGone(pgid)
		res = timeoutResult(rt.timeout, buf)
	case <-ctx.Done():
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		<-waitCh
		waitProcessGroupGone(pgid)
		res = ToolResult{OK: false, Output: "Aborted by operator"}
	}
	res.SandboxLayer = rt.sandbox.Layer
	return res
}

// finishRunCommand maps a completed process to a ToolResult. A non-zero exit
// code is a normal (not blocked) result carrying the exit code and output.
func finishRunCommand(waitErr error, buf *cappedBuffer) ToolResult {
	exitCode := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			return errorResult("Failed to run command")
		}
	}
	return ToolResult{
		OK:        exitCode == 0,
		Output:    formatCommandOutput(buf),
		ExitCode:  &exitCode,
		Truncated: buf.Truncated(),
	}
}

func formatCommandOutput(buf *cappedBuffer) string {
	body := strings.TrimRight(buf.String(), " \t\r\n")
	if strings.TrimSpace(body) == "" {
		body = "(no output)"
	}
	if buf.Truncated() {
		body += fmt.Sprintf("\n[output truncated at %d KB]", RunCommandMaxOutputBytes/1024)
	}
	return body
}

func timeoutResult(timeout time.Duration, buf *cappedBuffer) ToolResult {
	out := fmt.Sprintf("Command timed out after %s", formatCommandDuration(timeout))
	if body := strings.TrimSpace(buf.String()); body != "" {
		out += "\n" + body
	}
	return ToolResult{OK: false, Output: out, Truncated: buf.Truncated()}
}

func formatCommandDuration(d time.Duration) string {
	if d >= time.Second {
		if d%time.Second == 0 {
			return fmt.Sprintf("%ds", int(d/time.Second))
		}
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dms", d.Milliseconds())
}

// KillProcessGroup SIGKILLs a whole process group and waits briefly for it to
// disappear. Shared by run_command and the preview supervisor.
func KillProcessGroup(pgid int) {
	if pgid <= 0 {
		return
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	waitProcessGroupGone(pgid)
}

// WaitProcessGroupGone waits briefly for a killed process group to disappear.
func WaitProcessGroupGone(pgid int) { waitProcessGroupGone(pgid) }

// waitProcessGroupGone waits briefly after SIGKILL so no orphaned child from
// the group outlives the tool call.
func waitProcessGroupGone(pgid int) {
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

// cappedBuffer is a concurrency-safe writer shared by stdout and stderr that
// keeps at most limit bytes and records whether more data was discarded. It
// always reports a full write so the child never blocks on a full pipe.
type cappedBuffer struct {
	mu        sync.Mutex
	buf       []byte
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(p) == 0 {
		return 0, nil
	}
	remaining := b.limit - len(b.buf)
	if remaining > 0 {
		if len(p) > remaining {
			b.buf = append(b.buf, p[:remaining]...)
			b.truncated = true
		} else {
			b.buf = append(b.buf, p...)
		}
	} else {
		b.truncated = true
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

func (b *cappedBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.truncated
}

// shellEnvAllowlist is everything a child shell may inherit. It is an
// allowlist on purpose: VIBE_* variables (API token, data dir, provider keys),
// OPENAI_API_KEY / GITHUB_TOKEN / other secrets, and SSH_AUTH_SOCK /
// SSH_AGENT_PID never reach the child.
var shellEnvAllowlist = []string{
	"PATH", "HOME", "USER", "LOGNAME", "SHELL",
	"LANG", "LC_ALL", "LC_CTYPE", "TERM", "TZ", "CI",
	"COREPACK_HOME", "npm_config_cache", "PIP_CACHE_DIR", "XDG_CACHE_HOME",
}

// ScrubbedEnv returns the allowlisted child environment used for shell
// subprocesses (run_command and lifecycle hooks) plus the given KEY=VALUE
// pairs. VIBE_* variables, API keys, PATs and SSH agent sockets never pass.
func ScrubbedEnv(extra ...string) []string {
	return append(scrubbedShellEnv(), extra...)
}

func scrubbedShellEnv() []string {
	env := make([]string, 0, len(shellEnvAllowlist)+1)
	for _, key := range shellEnvAllowlist {
		if value, ok := os.LookupEnv(key); ok && value != "" {
			env = append(env, key+"="+value)
		}
	}
	return append(env, "GIT_TERMINAL_PROMPT=0")
}

type commandRule struct {
	pattern *regexp.Regexp
	reason  string
}

// destructiveCommandRules is the PRD §4 denylist backstop. The primary
// controls are the disabled-by-default toggle, the timeout, the output cap and
// (P2.3) the kernel sandbox layers.
var destructiveCommandRules = []commandRule{
	{regexp.MustCompile(`(?i)\brm\s+(-[a-zA-Z]*\s+)*(-[a-zA-Z]*r[a-zA-Z]*f|-[a-zA-Z]*f[a-zA-Z]*r)\s+(/|/\*|~|\$HOME)\s*$`), "recursive delete of a root path"},
	{regexp.MustCompile(`(?i)\brm\s+-[a-zA-Z]*r[a-zA-Z]*f?\s+/(\s|$)`), "recursive delete of /"},
	{regexp.MustCompile(`(?i)(^|[\s;&|])sudo(\s|$)`), "privilege escalation"},
	{regexp.MustCompile(`(?i)(^|[\s;&|])su(\s+-)?(\s|$)`), "user switching"},
	{regexp.MustCompile(`(?i)\bchmod\s+(-[a-zA-Z]+\s+)*[0-7]?777(\s|$)`), "world-writable permissions"},
	{regexp.MustCompile(`(?i)\bmkfs(\.[a-z0-9]+)?(\s|$)`), "filesystem formatting"},
	{regexp.MustCompile(`(?i)\bdd\b[^|;]*\bof=/dev/`), "raw device write"},
	{regexp.MustCompile(`(?i)(^|[\s;&|])shutdown(\s|$)`), "host shutdown"},
	{regexp.MustCompile(`(?i)(^|[\s;&|])reboot(\s|$)`), "host reboot"},
	{regexp.MustCompile(`(?i)(^|[\s;&|])halt(\s|$)`), "host halt"},
	{regexp.MustCompile(`:\(\)\s*\{.*\}\s*;\s*:`), "fork bomb"},
	{regexp.MustCompile(`(?i)>>?\s*/dev/(sd|nvme|hd)`), "raw device write"},
	{regexp.MustCompile(`(?i)\bkill(all)?\s+-9\s+(-1|1)(\s|$)`), "kill every process"},
	{regexp.MustCompile(`(?i)\bcrontab\b\s+-r`), "removing scheduled jobs"},
	{regexp.MustCompile(`(?i)--no-preserve-root`), "root filesystem delete"},
}

// protectedShellCandidate matches a protected path segment named anywhere in a
// shell command. Reads and writes are both refused (using the same allowlist as
// the file tools, so .env.example stays usable); the bwrap mount masks enforce
// the same rule at the kernel boundary.
var protectedShellCandidate = regexp.MustCompile(`(?i)(^|[\s/'"=])(\.git|\.env|\.envrc|\.gitconfig|hooks\.json)([a-z0-9._-]*)`)

// protectedShellSegment returns the protected path segment the command names,
// and "" otherwise.
func protectedShellSegment(command string) string {
	for _, match := range protectedShellCandidate.FindAllStringSubmatch(command, -1) {
		segment := match[2] + match[3]
		if IsProtectedSegment(segment) {
			return segment
		}
	}
	return ""
}

// CheckShellCommand applies the run_command denylist and protected-path rules
// to a candidate command and returns a refusal reason, or "" when allowed.
// The preview supervisor reuses the same check for detected and custom run
// commands so both paths enforce one policy.
func CheckShellCommand(command string) string {
	return checkCommand(command)
}

// checkCommand returns a refusal message when the command is on the denylist
// or names a protected path, and "" when the command is allowed.
func checkCommand(command string) string {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return "Empty command"
	}
	for _, rule := range destructiveCommandRules {
		if rule.pattern.MatchString(trimmed) {
			return "Blocked destructive command: " + rule.reason
		}
	}
	if segment := protectedShellSegment(trimmed); segment != "" {
		return "Blocked shell access to protected path: " + segment
	}
	return ""
}

// The callback belongs to one run, never the shared registry.
type beforeCommandKey struct{}

func WithBeforeCommand(ctx context.Context, fn func(context.Context, string) error) context.Context {
	return context.WithValue(ctx, beforeCommandKey{}, fn)
}
func BeforeCommand(ctx context.Context, command string) error {
	if fn, ok := ctx.Value(beforeCommandKey{}).(func(context.Context, string) error); ok {
		return fn(ctx, command)
	}
	return nil
}

package policy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func captureHookLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})), &buf
}

func TestParseHooks(t *testing.T) {
	set, err := ParseHooks([]byte(`{
		"hooks": {
			"SessionStart": [{"command": "echo start"}],
			"PreToolUse": [
				{"matcher": "run_command", "command": "check.sh", "timeout_seconds": 5},
				{"command": "all.sh"}
			]
		}
	}`))
	if err != nil {
		t.Fatalf("ParseHooks: %v", err)
	}
	if set.Len() != 3 {
		t.Fatalf("Len = %d, want 3", set.Len())
	}
	events := set.Events()
	if len(events) != 2 || events[0] != HookEventSessionStart || events[1] != HookEventPreToolUse {
		t.Fatalf("Events = %v", events)
	}
	pre := set.hooks[HookEventPreToolUse]
	if len(pre) != 2 {
		t.Fatalf("PreToolUse hooks = %d", len(pre))
	}
	if pre[0].Matcher != "run_command" || pre[0].Command != "check.sh" || pre[0].Timeout != 5*time.Second {
		t.Fatalf("pre[0] = %+v", pre[0])
	}
	if pre[1].Matcher != "" || pre[1].Timeout != DefaultHookTimeout {
		t.Fatalf("pre[1] = %+v", pre[1])
	}
	if start := set.hooks[HookEventSessionStart]; len(start) != 1 || start[0].Timeout != DefaultHookTimeout {
		t.Fatalf("SessionStart = %+v", start)
	}

	bad := []struct {
		name string
		doc  string
		want string
	}{
		{"empty", "", "empty"},
		{"not json", "{", "unexpected EOF"},
		{"unknown event", `{"hooks":{"PreToolCall":[{"command":"x"}]}}`, "unknown hook event"},
		{"missing command", `{"hooks":{"Stop":[{"matcher":"*"}]}}`, "command is required"},
		{"blank command", `{"hooks":{"Stop":[{"command":"   "}]}}`, "command is required"},
		{"timeout zero", `{"hooks":{"Stop":[{"command":"x","timeout_seconds":0}]}}`, "between 1 and 30"},
		{"timeout too large", `{"hooks":{"Stop":[{"command":"x","timeout_seconds":31}]}}`, "between 1 and 30"},
		{"unknown field", `{"hooks":{"Stop":[{"command":"x","shell":true}]}}`, "unknown field"},
		{"unknown top-level", `{"hookz":{}}`, "unknown field"},
		{"trailing data", `{"hooks":{}} {"hooks":{}}`, "trailing data"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseHooks([]byte(tc.doc))
			if err == nil {
				t.Fatalf("expected an error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestLoadHooks(t *testing.T) {
	dir := t.TempDir()
	set, err := LoadHooks(filepath.Join(dir, HookFile))
	if err != nil {
		t.Fatalf("missing file: %v", err)
	}
	if set == nil || set.Len() != 0 {
		t.Fatalf("missing file should yield an empty set, got %+v", set)
	}

	path := filepath.Join(dir, HookFile)
	if err := os.WriteFile(path, []byte(`{"hooks":{"Stop":[{"command":"echo done"}]}}`), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	set, err = LoadHooks(path)
	if err != nil {
		t.Fatalf("LoadHooks: %v", err)
	}
	if set.Len() != 1 {
		t.Fatalf("Len = %d, want 1", set.Len())
	}

	if err := os.WriteFile(path, []byte(`{"hooks":{"Nope":[{"command":"x"}]}}`), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := LoadHooks(path); err == nil {
		t.Fatal("malformed hooks.json should return an error")
	}
}

// TestLoadHooksHashAndSymlink covers MV-001: the content hash is recorded (the
// approval is bound to it) and a symlinked or non-regular hooks.json is refused.
func TestLoadHooksHashAndSymlink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, HookFile)
	doc := `{"hooks":{"Stop":[{"command":"echo done"}]}}`
	if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	set, err := LoadHooks(path)
	if err != nil {
		t.Fatalf("LoadHooks: %v", err)
	}
	if len(set.Hash) != 64 {
		t.Fatalf("hash = %q, want 64 hex chars", set.Hash)
	}
	if err := os.WriteFile(path, []byte(`{"hooks":{"Stop":[{"command":"echo changed"}]}}`), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	changed, err := LoadHooks(path)
	if err != nil {
		t.Fatalf("LoadHooks changed: %v", err)
	}
	if changed.Hash == set.Hash {
		t.Fatal("editing hooks.json must change its hash")
	}

	secret := filepath.Join(dir, "secret.json")
	_ = os.WriteFile(secret, []byte(doc), 0o600)
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(secret, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := LoadHooks(link); err == nil {
		t.Fatal("symlinked hooks.json must be refused")
	}

	fifo := filepath.Join(dir, "fifo.json")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	if _, err := LoadHooks(fifo); err == nil {
		t.Fatal("FIFO hooks.json must be refused")
	}
}

// TestHookSetRunsInsideSandbox covers MV-001: when a sandbox plan is attached,
// hook commands run inside bwrap (no host /tmp, no network) like run_command.
func TestHookSetRunsInsideSandbox(t *testing.T) {
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bwrap not installed")
	}
	root := t.TempDir()
	plan := tools.ResolveSandboxPlan(tools.SandboxModeBwrap, tools.SandboxCapabilities{Bwrap: true})
	set := NewHookSet(Hook{Event: HookEventPreToolUse, Command: `echo x > /tmp/hook-probe; echo '{"block":true,"reason":"sandboxed"}'`})
	set.Sandbox = &plan
	res := set.Run(context.Background(), HookEventPreToolUse, HookInput{WorkspaceRoot: root, ToolName: "read_file"})
	if !res.Block || res.Reason != "sandboxed" {
		t.Fatalf("sandboxed hook result = %+v", res)
	}
	if _, err := os.Stat("/tmp/hook-probe"); !os.IsNotExist(err) {
		t.Fatal("hook wrote to the host /tmp despite the sandbox")
	}
}

func TestHookSetMatcherAndPayload(t *testing.T) {
	root := t.TempDir()
	logger, _ := captureHookLogger()
	set := NewHookSet(
		Hook{Event: HookEventPreToolUse, Matcher: "run_command", Command: `cat > payload.json; echo '{"block": true}'`},
		Hook{Event: HookEventPreToolUse, Matcher: "write_*", Command: `touch write-ran.txt`},
		Hook{Event: HookEventPreToolUse, Matcher: "read_*", Command: `touch read-ran.txt`},
	)
	set.Logger = logger

	// read_file: only the read_* hook runs (no block).
	res := set.Run(context.Background(), HookEventPreToolUse, HookInput{
		SessionID: "ses_1", RunID: "run_1", WorkspaceRoot: root, Step: 2,
		ToolName: "read_file", ToolCallID: "call_1", ToolInput: json.RawMessage(`{"path":"a.txt"}`),
	})
	if res.Block {
		t.Fatalf("read_file should not be blocked: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "read-ran.txt")); err != nil {
		t.Fatalf("read_* hook did not run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "write-ran.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("write_* hook ran for read_file (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(root, "payload.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("run_command hook ran for read_file (err=%v)", err)
	}

	// write_file: only write_* matches.
	res = set.Run(context.Background(), HookEventPreToolUse, HookInput{
		WorkspaceRoot: root, ToolName: "write_file", ToolInput: json.RawMessage(`{"path":"x"}`),
	})
	if res.Block {
		t.Fatalf("write_file should not be blocked: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "write-ran.txt")); err != nil {
		t.Fatalf("write_* hook did not run: %v", err)
	}

	// run_command: the matcher matches, the hook captures stdin and blocks.
	res = set.Run(context.Background(), HookEventPreToolUse, HookInput{
		SessionID: "ses_1", RunID: "run_1", WorkspaceRoot: root, Step: 2, Prompt: "do it",
		ToolName: "run_command", ToolCallID: "call_1", ToolInput: json.RawMessage(`{"command":"ls"}`),
	})
	if !res.Block {
		t.Fatalf("run_command should be blocked: %+v", res)
	}
	if res.Reason != DefaultHookBlockReason {
		t.Fatalf("Reason = %q", res.Reason)
	}
	raw, err := os.ReadFile(filepath.Join(root, "payload.json"))
	if err != nil {
		t.Fatalf("payload not captured: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("payload JSON: %v\n%s", err, raw)
	}
	if got["event"] != "PreToolUse" || got["session_id"] != "ses_1" || got["run_id"] != "run_1" ||
		got["workspace_root"] != root || got["tool_name"] != "run_command" || got["tool_call_id"] != "call_1" ||
		got["prompt"] != "do it" || got["step"] != float64(2) {
		t.Fatalf("payload = %v", got)
	}
	toolInput, ok := got["tool_input"].(map[string]any)
	if !ok || toolInput["command"] != "ls" {
		t.Fatalf("tool_input = %v", got["tool_input"])
	}
}

func TestHookPreToolUseRewriteAndChaining(t *testing.T) {
	root := t.TempDir()
	logger, _ := captureHookLogger()
	set := NewHookSet(
		Hook{Event: HookEventPreToolUse, Command: `echo '{"rewrite":{"path":"b.txt","content":"rewritten"}}'`},
		Hook{Event: HookEventPreToolUse, Command: `cat > second.json; echo '{"rewrite":{"path":"c.txt"}}'`},
	)
	set.Logger = logger

	res := set.Run(context.Background(), HookEventPreToolUse, HookInput{
		WorkspaceRoot: root, ToolName: "write_file", ToolInput: json.RawMessage(`{"path":"a.txt"}`),
	})
	if res.Block {
		t.Fatalf("unexpected block: %+v", res)
	}
	if string(res.Rewrite) != `{"path":"c.txt"}` {
		t.Fatalf("Rewrite = %s", res.Rewrite)
	}
	// The second hook saw the first hook's rewrite on stdin.
	raw, err := os.ReadFile(filepath.Join(root, "second.json"))
	if err != nil {
		t.Fatalf("second hook stdin not captured: %v", err)
	}
	var got struct {
		ToolInput map[string]string `json:"tool_input"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("second stdin: %v", err)
	}
	if got.ToolInput["path"] != "b.txt" || got.ToolInput["content"] != "rewritten" {
		t.Fatalf("second hook tool_input = %v", got.ToolInput)
	}
}

func TestHookBlockStopsChain(t *testing.T) {
	root := t.TempDir()
	set := NewHookSet(
		Hook{Event: HookEventPreToolUse, Command: `echo '{"block":true,"reason":"no writes in prod"}'`},
		Hook{Event: HookEventPreToolUse, Command: `touch should-not-run.txt`},
	)
	res := set.Run(context.Background(), HookEventPreToolUse, HookInput{
		WorkspaceRoot: root, ToolName: "write_file", ToolInput: json.RawMessage(`{}`),
	})
	if !res.Block || res.Reason != "no writes in prod" {
		t.Fatalf("result = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "should-not-run.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("hook after a blocking hook ran (err=%v)", err)
	}
}

func TestHookFailsOpen(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name string
		cmd  string
		want string
	}{
		{"invalid json", `echo 'not json'`, "not valid JSON"},
		{"non-zero exit", `echo '{"block":true}'; exit 3`, "exited with an error"},
		{"non-object rewrite", `echo '{"rewrite":[1,2]}'`, "not a JSON object"},
		{"null rewrite", `echo '{"block":false,"rewrite":null}'`, ""},
		{"empty output", `true`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logger, buf := captureHookLogger()
			set := NewHookSet(Hook{Event: HookEventPreToolUse, Command: tc.cmd})
			set.Logger = logger
			res := set.Run(context.Background(), HookEventPreToolUse, HookInput{
				WorkspaceRoot: root, ToolName: "read_file", ToolInput: json.RawMessage(`{"path":"a.txt"}`),
			})
			if res.Block {
				t.Fatalf("hook should fail open, got block: %+v", res)
			}
			if len(res.Rewrite) != 0 {
				t.Fatalf("hook should fail open, got rewrite: %s", res.Rewrite)
			}
			if tc.want == "" {
				if strings.Contains(buf.String(), "failing open") {
					t.Fatalf("unexpected warning: %s", buf.String())
				}
			} else if !strings.Contains(buf.String(), tc.want) {
				t.Fatalf("log = %q, want it to contain %q", buf.String(), tc.want)
			}
		})
	}
}

func TestHookStartFailureFailsOpen(t *testing.T) {
	logger, buf := captureHookLogger()
	set := NewHookSet(Hook{Event: HookEventStop, Command: `echo x`})
	set.Logger = logger
	// A missing workspace directory makes cmd.Start fail.
	res := set.Run(context.Background(), HookEventStop, HookInput{WorkspaceRoot: filepath.Join(t.TempDir(), "does-not-exist")})
	if res.Block {
		t.Fatalf("start failure must not block: %+v", res)
	}
	if !strings.Contains(buf.String(), "failed to start") {
		t.Fatalf("log = %q", buf.String())
	}
}

func TestHookTimeoutFailsOpenAndKillsProcessGroup(t *testing.T) {
	root := t.TempDir()
	logger, buf := captureHookLogger()
	set := NewHookSet(Hook{
		Event:   HookEventPreToolUse,
		Command: `sleep 30 & echo $! > child.pid; wait`,
		Timeout: time.Second,
	})
	set.Logger = logger

	started := time.Now()
	res := set.Run(context.Background(), HookEventPreToolUse, HookInput{
		WorkspaceRoot: root, ToolName: "run_command", ToolInput: json.RawMessage(`{"command":"ls"}`),
	})
	elapsed := time.Since(started)
	if res.Block || len(res.Rewrite) != 0 {
		t.Fatalf("timed-out hook must fail open: %+v", res)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("timeout took %s, want ~1s", elapsed)
	}
	logs := buf.String()
	if !strings.Contains(logs, "hook timed out — failing open") || !strings.Contains(logs, "PreToolUse") {
		t.Fatalf("log = %q, want a timeout warning", logs)
	}
	raw, err := os.ReadFile(filepath.Join(root, "child.pid"))
	if err != nil {
		t.Fatalf("child pid not captured: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("child pid %q: %v", raw, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("hook child %d still alive after timeout (err=%v)", pid, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHookObservationalEventsIgnoreStdout(t *testing.T) {
	root := t.TempDir()
	set := NewHookSet(
		Hook{Event: HookEventPreInvocation, Command: `echo '{"block":true}'`},
		Hook{Event: HookEventPostInvocation, Command: `echo '{"block":true}'`},
		Hook{Event: HookEventSessionStart, Command: `touch session-start.txt; echo '{"block":true}'`},
		Hook{Event: HookEventStop, Command: `touch stop.txt; echo '{"block":true}'`},
		Hook{Event: HookEventPostToolUse, Matcher: "read_*", Command: `touch post-tool.txt; echo '{"block":true}'`},
	)
	for _, ev := range []HookEvent{HookEventPreInvocation, HookEventPostInvocation, HookEventSessionStart, HookEventStop} {
		res := set.Run(context.Background(), ev, HookInput{WorkspaceRoot: root})
		if res.Block || res.Reason != "" || len(res.Rewrite) != 0 {
			t.Fatalf("%s: output must be ignored, got %+v", ev, res)
		}
	}
	if res := set.Run(context.Background(), HookEventPostToolUse, HookInput{WorkspaceRoot: root, ToolName: "read_file"}); res.Block {
		t.Fatalf("PostToolUse output must be ignored, got %+v", res)
	}
	for _, name := range []string{"session-start.txt", "stop.txt", "post-tool.txt"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("hook for %s did not run: %v", name, err)
		}
	}
}

func TestHookEnvScrubbed(t *testing.T) {
	root := t.TempDir()
	t.Setenv("VIBE_API_TOKEN", "super-secret-token")
	t.Setenv("OPENAI_API_KEY", "sk-not-real")
	set := NewHookSet(Hook{
		Event:   HookEventPreToolUse,
		Command: `printf '%s|%s|%s|%s' "$PROJECT_ROOT" "$VIBE_HOOK_EVENT" "${VIBE_API_TOKEN:-unset}" "${OPENAI_API_KEY:-unset}" > env.txt`,
	})
	set.Run(context.Background(), HookEventPreToolUse, HookInput{WorkspaceRoot: root, ToolName: "read_file"})
	raw, err := os.ReadFile(filepath.Join(root, "env.txt"))
	if err != nil {
		t.Fatalf("env capture: %v", err)
	}
	want := root + "|PreToolUse|unset|unset"
	if string(raw) != want {
		t.Fatalf("env = %q, want %q", raw, want)
	}
}

func TestHookAbortFailsOpen(t *testing.T) {
	root := t.TempDir()
	logger, buf := captureHookLogger()
	set := NewHookSet(Hook{Event: HookEventPreToolUse, Command: `sleep 30`, Timeout: 10 * time.Second})
	set.Logger = logger
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	res := set.Run(ctx, HookEventPreToolUse, HookInput{WorkspaceRoot: root, ToolName: "read_file"})
	if res.Block || len(res.Rewrite) != 0 {
		t.Fatalf("aborted hook must fail open: %+v", res)
	}
	if time.Since(started) > 3*time.Second {
		t.Fatalf("aborted hook was not killed promptly")
	}
	if !strings.Contains(buf.String(), "aborted — failing open") {
		t.Fatalf("log = %q", buf.String())
	}
}

func TestHookSetNilAndEmpty(t *testing.T) {
	var nilSet *HookSet
	if nilSet.Len() != 0 || len(nilSet.Events()) != 0 {
		t.Fatal("nil set should be empty")
	}
	if res := nilSet.Run(context.Background(), HookEventPreToolUse, HookInput{}); res.Block || len(res.Rewrite) != 0 {
		t.Fatalf("nil set Run = %+v", res)
	}
	empty := NewHookSet()
	if res := empty.Run(context.Background(), HookEventStop, HookInput{}); res.Block {
		t.Fatal("empty set should not block")
	}
	// Hooks with an unknown event or blank command are dropped.
	dropped := NewHookSet(Hook{Event: "Nope", Command: "x"}, Hook{Event: HookEventStop, Command: "  "})
	if dropped.Len() != 0 {
		t.Fatalf("dropped Len = %d, want 0", dropped.Len())
	}
}

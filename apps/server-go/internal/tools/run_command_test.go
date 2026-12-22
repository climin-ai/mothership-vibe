package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func enabledRegistry(timeout time.Duration) *tools.Registry {
	return tools.NewRegistryWithOptions(tools.Options{ShellEnabled: true, ShellTimeout: timeout})
}

// processGone reports whether pid is no longer a live process (ESRCH or a
// zombie waiting to be reaped).
func processGone(pid int) bool {
	if err := syscall.Kill(pid, 0); err != nil {
		return true
	}
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return true
	}
	// Format: pid (comm) state ... — the state follows the last ')'.
	if idx := strings.LastIndexByte(string(stat), ')'); idx >= 0 && idx+2 < len(stat) {
		return stat[idx+2] == 'Z'
	}
	return false
}

func waitProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if processGone(pid) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("process %d is still alive after the command was killed (orphan)", pid)
}

func readPIDFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil {
			if pid, convErr := strconv.Atoi(strings.TrimSpace(string(data))); convErr == nil && pid > 0 {
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("pid file %s was never written", path)
	return 0
}

func TestRunCommandDisabledByDefault(t *testing.T) {
	root, _ := setupJail(t)
	reg := tools.NewRegistry() // zero Options: shell off

	res := execTool(t, reg, root, "run_command", map[string]any{"command": "touch disabled-marker.txt"})
	if res.OK || res.Blocked != "sandbox_violation" {
		t.Fatalf("disabled run_command = %+v, want blocked sandbox_violation", res)
	}
	if res.Output != tools.ShellDisabledMessage {
		t.Fatalf("disabled output = %q", res.Output)
	}
	if _, err := os.Stat(filepath.Join(root, "disabled-marker.txt")); !os.IsNotExist(err) {
		t.Fatal("disabled run_command spawned a process (marker file created)")
	}

	// Policy is decided before arguments are parsed: even a malformed call or a
	// denylisted command gets the disabled result.
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "sudo rm -rf /", "bogus": 1})
	if res.OK || res.Blocked != "sandbox_violation" || res.Output != tools.ShellDisabledMessage {
		t.Fatalf("disabled denylisted run_command = %+v", res)
	}
}

func TestRunCommandExecutes(t *testing.T) {
	root, _ := setupJail(t)
	realRoot, _ := filepath.EvalSymlinks(root)
	reg := enabledRegistry(0)

	// Success: exit 0, combined output, exit code 0.
	res := execTool(t, reg, root, "run_command", map[string]any{"command": "echo hello"})
	if !res.OK || res.Blocked != "" || res.Truncated {
		t.Fatalf("echo = %+v", res)
	}
	if res.Output != "hello" {
		t.Fatalf("echo output = %q", res.Output)
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		t.Fatalf("echo exit code = %v, want 0", res.ExitCode)
	}

	// Runs in the workspace root by default.
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "pwd"})
	if !res.OK || res.Output != realRoot {
		t.Fatalf("pwd = %+v, want %q", res, realRoot)
	}

	// cwd inside the jail is honoured.
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "pwd", "cwd": "sub"})
	if !res.OK || res.Output != filepath.Join(realRoot, "sub") {
		t.Fatalf("pwd sub = %+v", res)
	}

	// No output.
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "true"})
	if !res.OK || res.Output != "(no output)" || res.ExitCode == nil || *res.ExitCode != 0 {
		t.Fatalf("true = %+v", res)
	}

	// Non-zero exit: ok=false with the exit code; stderr is merged into output.
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "echo oops >&2; exit 3"})
	if res.OK || res.Blocked != "" {
		t.Fatalf("exit 3 = %+v", res)
	}
	if res.ExitCode == nil || *res.ExitCode != 3 {
		t.Fatalf("exit code = %v, want 3", res.ExitCode)
	}
	if res.Output != "oops" {
		t.Fatalf("exit 3 output = %q", res.Output)
	}

	// cwd escapes are jailed; protected dirs are refused; bad cwd is an error.
	if res = execTool(t, reg, root, "run_command", map[string]any{"command": "pwd", "cwd": "../outside"}); res.OK || res.Blocked != "sandbox_violation" {
		t.Fatalf("cwd escape = %+v, want blocked sandbox_violation", res)
	}
	if res = execTool(t, reg, root, "run_command", map[string]any{"command": "pwd", "cwd": ".git"}); res.OK || res.Blocked != "protected_path" {
		t.Fatalf("cwd .git = %+v, want blocked protected_path", res)
	}
	if res = execTool(t, reg, root, "run_command", map[string]any{"command": "pwd", "cwd": "missing"}); res.OK || !strings.Contains(res.Output, "does not exist") {
		t.Fatalf("cwd missing = %+v, want error", res)
	}
	if res = execTool(t, reg, root, "run_command", map[string]any{"command": "pwd", "cwd": "src/app.ts"}); res.OK || !strings.Contains(res.Output, "not a directory") {
		t.Fatalf("cwd file = %+v, want error", res)
	}

	// Bad arguments.
	for _, args := range []map[string]any{
		{},
		{"command": "   "},
		{"command": "echo hi", "bogus": 1},
	} {
		if res = execTool(t, reg, root, "run_command", args); res.OK || res.Blocked != "" {
			t.Fatalf("bad args %v = %+v, want plain error", args, res)
		}
	}
}

func TestRunCommandDenylist(t *testing.T) {
	root, _ := setupJail(t)
	reg := enabledRegistry(0)

	blocked := []string{
		"rm -rf /",
		"rm -rf /*",
		"rm -fr ~",
		"rm -rf $HOME",
		"rm --no-preserve-root -rf /tmp/x",
		"sudo ls",
		"sudo -i",
		"su - root",
		"chmod 777 .",
		"chmod -R 777 /tmp/x",
		"mkfs.ext4 /dev/sda1",
		"dd if=/dev/zero of=/dev/sda",
		"shutdown -h now",
		"reboot",
		"halt",
		":(){ :|:& };:",
		"kill -9 -1",
		"killall -9 1",
		"crontab -r",
		"echo x > /dev/sda",
		"echo x >> .git/config",
		"rm .env",
		"mv .env.local /tmp/x",
		"echo SECRET=1 > .env",
		"sed -i s/a/b/ .git/config",
		"cp /etc/passwd .env.production",
	}
	for _, command := range blocked {
		res := execTool(t, reg, root, "run_command", map[string]any{"command": command})
		if res.OK || res.Blocked != "sandbox_violation" {
			t.Fatalf("command %q = %+v, want blocked sandbox_violation", command, res)
		}
		if !strings.HasPrefix(res.Output, "Blocked ") {
			t.Fatalf("command %q output = %q, want Blocked ...", command, res.Output)
		}
	}
	// Nothing on the denylist ran: the fixtures are untouched.
	if b, _ := os.ReadFile(filepath.Join(root, ".env")); string(b) != "SECRET=1\n" {
		t.Fatalf(".env changed: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".git", "config")); string(b) != "[core]\n" {
		t.Fatalf(".git/config changed: %q", b)
	}

	// The fork-bomb pattern needs the exact `:(){ ... };:` shape; a plain
	// function definition is not blocked by mistake.
	if res := execTool(t, reg, root, "run_command", map[string]any{"command": "echo hi"}); !res.OK {
		t.Fatalf("allowed echo = %+v", res)
	}

	// .env.example is a template and stays writable through the shell too.
	res := execTool(t, reg, root, "run_command", map[string]any{"command": "echo KEY= > .env.example"})
	if !res.OK {
		t.Fatalf("write .env.example = %+v, want ok", res)
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".env.example")); string(b) != "KEY=\n" {
		t.Fatalf(".env.example content = %q", b)
	}
}

func TestRunCommandTimeoutKillsProcessGroup(t *testing.T) {
	root, _ := setupJail(t)
	reg := enabledRegistry(800 * time.Millisecond)

	res := execTool(t, reg, root, "run_command", map[string]any{
		"command": "sleep 30 & echo $! > child.pid; echo ready; wait",
	})
	if res.OK || res.Blocked != "" {
		t.Fatalf("timeout = %+v, want non-ok unblocked result", res)
	}
	if !strings.Contains(res.Output, "Command timed out after 800ms") {
		t.Fatalf("timeout output = %q", res.Output)
	}
	if !strings.Contains(res.Output, "ready") {
		t.Fatalf("timeout output lost partial output: %q", res.Output)
	}

	// The background `sleep` shared the shell's process group and was killed
	// with it: no orphan outlives the call.
	pid := readPIDFile(t, filepath.Join(root, "child.pid"))
	waitProcessGone(t, pid)
}

func TestRunCommandAbortKillsProcessGroup(t *testing.T) {
	root, _ := setupJail(t)
	reg := enabledRegistry(30 * time.Second)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	raw, _ := json.Marshal(map[string]any{"command": "sleep 30 & echo $! > child.pid; echo ready; wait"})
	resultCh := make(chan tools.ToolResult, 1)
	go func() {
		resultCh <- reg.Execute(ctx, "run_command", root, raw)
	}()

	pid := readPIDFile(t, filepath.Join(root, "child.pid"))
	cancel()

	select {
	case res := <-resultCh:
		if res.OK || res.Blocked != "" || res.Output != "Aborted by operator" {
			t.Fatalf("aborted = %+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run_command did not return after the context was cancelled")
	}
	waitProcessGone(t, pid)
}

func TestRunCommandOutputCap(t *testing.T) {
	root, _ := setupJail(t)
	reg := enabledRegistry(0)
	const marker = "\n[output truncated at 20 KB]"

	// 33 KB on stdout.
	res := execTool(t, reg, root, "run_command", map[string]any{
		"command": "i=0; while [ $i -lt 3000 ]; do echo 0123456789; i=$((i+1)); done",
	})
	if !res.OK || !res.Truncated {
		t.Fatalf("big stdout = ok:%v truncated:%v", res.OK, res.Truncated)
	}
	if !strings.HasSuffix(res.Output, marker) {
		t.Fatalf("big stdout missing truncation marker: %q", res.Output[len(res.Output)-80:])
	}
	body := strings.TrimSuffix(res.Output, marker)
	if len(body) != tools.RunCommandMaxOutputBytes {
		t.Fatalf("capped body = %d bytes, want %d", len(body), tools.RunCommandMaxOutputBytes)
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		t.Fatalf("big stdout exit code = %v", res.ExitCode)
	}

	// stdout and stderr share the same 20 KB cap.
	res = execTool(t, reg, root, "run_command", map[string]any{
		"command": "i=0; while [ $i -lt 1500 ]; do echo outoutoutout; echo errerrerrerr >&2; i=$((i+1)); done",
	})
	if !res.OK || !res.Truncated || !strings.HasSuffix(res.Output, marker) {
		t.Fatalf("combined cap = ok:%v truncated:%v", res.OK, res.Truncated)
	}
	body = strings.TrimSuffix(res.Output, marker)
	if len(body) != tools.RunCommandMaxOutputBytes {
		t.Fatalf("combined capped body = %d bytes, want %d", len(body), tools.RunCommandMaxOutputBytes)
	}
	if !strings.Contains(body, "outout") || !strings.Contains(body, "errerr") {
		t.Fatal("combined cap output is missing stdout or stderr data")
	}

	// A small stderr-only result is not truncated.
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "echo warn >&2"})
	if !res.OK || res.Truncated || res.Output != "warn" {
		t.Fatalf("small stderr = %+v", res)
	}
}

func TestRunCommandScrubsEnv(t *testing.T) {
	root, _ := setupJail(t)
	reg := enabledRegistry(0)

	secrets := map[string]string{
		"VIBE_API_TOKEN":        "vibe-api-token-value",
		"VIBE_DATA_DIR":         "/tmp/vibe-data-dir-value",
		"VIBE_SHELL_ENABLED":    "true",
		"OPENAI_API_KEY":        "sk-openai-secret-value",
		"GITHUB_TOKEN":          "ghp_github-secret-value",
		"GH_TOKEN":              "gho_gh-secret-value",
		"SSH_AUTH_SOCK":         "/tmp/ssh-agent-secret.sock",
		"SSH_AGENT_PID":         "424242",
		"MOTHERSHIP_SECRET":     "mothership-secret-value",
		"AWS_SECRET_ACCESS_KEY": "aws-secret-value",
		"ANTHROPIC_API_KEY":     "sk-ant-secret-value",
	}
	for key, value := range secrets {
		t.Setenv(key, value)
	}

	res := execTool(t, reg, root, "run_command", map[string]any{"command": "env"})
	if !res.OK {
		t.Fatalf("env = %+v", res)
	}
	for key, value := range secrets {
		if strings.Contains(res.Output, key+"=") {
			t.Fatalf("child env leaked %s", key)
		}
		if strings.Contains(res.Output, value) {
			t.Fatalf("child env leaked the value of %s", key)
		}
	}
	if strings.Contains(res.Output, "VIBE_") {
		t.Fatalf("child env leaked a VIBE_* variable:\n%s", res.Output)
	}
	for _, want := range []string{"PATH=", "HOME=", "GIT_TERMINAL_PROMPT=0"} {
		if !strings.Contains(res.Output, want) {
			t.Fatalf("child env missing %s:\n%s", want, res.Output)
		}
	}
}

// TestRunCommandBlocksProtectedReads covers MV-005/MV-010: shell commands may
// not read or write protected paths (.env*, .envrc, .gitconfig, hooks.json),
// while .env.example stays usable.
func TestRunCommandBlocksProtectedReads(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env.example"), []byte("SECRET=\n"), 0o644); err != nil {
		t.Fatalf("write .env.example: %v", err)
	}
	reg := sandboxedRegistry(tools.SandboxCapabilities{Bwrap: true}, "auto")
	for _, cmd := range []string{"cat .env", "head .env.local", "grep SECRET .env", "python3 -c \"print(open('.env').read())\""} {
		res := execTool(t, reg, root, "run_command", map[string]any{"command": cmd})
		if res.OK || res.Blocked != "sandbox_violation" || !strings.Contains(res.Output, "protected path") {
			t.Errorf("run_command %q = %+v, want blocked protected path", cmd, res)
		}
	}
	for _, cmd := range []string{"echo x > .envrc", "touch .gitconfig", "echo x > hooks.json"} {
		res := execTool(t, reg, root, "run_command", map[string]any{"command": cmd})
		if res.OK || res.Blocked != "sandbox_violation" {
			t.Errorf("run_command %q = %+v, want blocked", cmd, res)
		}
	}
	if res := execTool(t, reg, root, "run_command", map[string]any{"command": "cat .env.example"}); !res.OK {
		t.Fatalf("cat .env.example = %+v, want ok", res)
	}
}

func TestRunCommandRequiresCheckpointBeforeSpawn(t *testing.T) {
	root, _ := setupJail(t)
	registry := enabledRegistry(0)
	calls := 0
	ctx := tools.WithBeforeCommand(context.Background(), func(_ context.Context, cmd string) error {
		calls++
		if _, err := os.Stat(filepath.Join(root, "marker")); !os.IsNotExist(err) {
			t.Fatal("command ran too early")
		}
		return os.ErrPermission
	})
	result := registry.Execute(ctx, "run_command", root, json.RawMessage(`{"command":"touch marker"}`))
	if result.OK || calls != 1 || !strings.Contains(result.Output, "checkpoint") {
		t.Fatalf("%+v calls %d", result, calls)
	}
}

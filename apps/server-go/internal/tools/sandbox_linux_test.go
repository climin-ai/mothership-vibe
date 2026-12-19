package tools_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func TestResolveSandboxPlan(t *testing.T) {
	all := tools.SandboxCapabilities{Bwrap: true, Landlock: true, Seccomp: true}
	none := tools.SandboxCapabilities{}

	cases := []struct {
		name    string
		mode    string
		caps    tools.SandboxCapabilities
		layer   string
		layers  []string
		wantErr bool
	}{
		{"default mode is auto", "", all, "bwrap+landlock+seccomp", []string{"bwrap", "landlock", "seccomp"}, false},
		{"auto with everything", "auto", all, "bwrap+landlock+seccomp", []string{"bwrap", "landlock", "seccomp"}, false},
		{"auto bwrap only", "auto", tools.SandboxCapabilities{Bwrap: true}, "bwrap", []string{"bwrap"}, false},
		{"auto bwrap+landlock", "auto", tools.SandboxCapabilities{Bwrap: true, Landlock: true}, "bwrap+landlock", []string{"bwrap", "landlock"}, false},
		{"auto bwrap+seccomp", "auto", tools.SandboxCapabilities{Bwrap: true, Seccomp: true}, "bwrap+seccomp", []string{"bwrap", "seccomp"}, false},
		{"auto without bwrap degrades to none", "auto", tools.SandboxCapabilities{Landlock: true, Seccomp: true}, "none", []string{}, false},
		{"off with everything", "off", all, "none", []string{}, false},
		{"bwrap mode with bwrap", "bwrap", all, "bwrap+landlock+seccomp", []string{"bwrap", "landlock", "seccomp"}, false},
		{"bwrap mode without bwrap fails closed", "bwrap", none, "none", []string{}, true},
		{"invalid mode fails closed", "bogus", all, "none", []string{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := tools.ResolveSandboxPlan(tc.mode, tc.caps)
			if tc.wantErr {
				if plan.Err == "" {
					t.Fatalf("plan = %+v, want Err", plan)
				}
				return
			}
			if plan.Err != "" {
				t.Fatalf("plan.Err = %q", plan.Err)
			}
			if plan.Layer != tc.layer {
				t.Fatalf("layer = %q, want %q", plan.Layer, tc.layer)
			}
			if tc.layers != nil && strings.Join(plan.Layers, ",") != strings.Join(tc.layers, ",") {
				t.Fatalf("layers = %v, want %v", plan.Layers, tc.layers)
			}
		})
	}
}

func TestDetectSandboxCapabilities(t *testing.T) {
	caps := tools.DetectSandboxCapabilities()
	// bwrap presence must agree with PATH.
	_, lookErr := exec.LookPath("bwrap")
	if caps.Bwrap != (lookErr == nil) {
		t.Fatalf("caps.Bwrap = %v, bwrap on PATH = %v", caps.Bwrap, lookErr == nil)
	}
	names := caps.Names()
	for _, name := range names {
		if name != "bwrap" && name != "landlock" && name != "seccomp" {
			t.Fatalf("unexpected capability name %q", name)
		}
	}
	if caps.Bwrap && len(names) == 0 {
		t.Fatal("Names() missing bwrap")
	}
}

// sandboxedRegistry builds a shell-enabled registry with synthetic sandbox
// capabilities so each layer combination is deterministic on any host.
func sandboxedRegistry(caps tools.SandboxCapabilities, mode string) *tools.Registry {
	return tools.NewRegistryWithOptions(tools.Options{
		ShellEnabled: true,
		SandboxMode:  mode,
		SandboxCaps:  &caps,
	})
}

func requireBwrap(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bwrap not installed")
	}
}

func TestRunCommandBwrapJail(t *testing.T) {
	requireBwrap(t)
	root, outside := setupJail(t)
	reg := sandboxedRegistry(tools.SandboxCapabilities{Bwrap: true}, "auto")

	// Basic command runs inside the sandbox.
	res := execTool(t, reg, root, "run_command", map[string]any{"command": "echo inside"})
	if !res.OK || res.Output != "inside" {
		t.Fatalf("echo inside = %+v", res)
	}
	if res.SandboxLayer != "bwrap" {
		t.Fatalf("sandbox layer = %q, want bwrap", res.SandboxLayer)
	}

	// Writes inside the workspace work and land on disk.
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "echo data > inside.txt"})
	if !res.OK || res.SandboxLayer != "bwrap" {
		t.Fatalf("write inside = %+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "inside.txt")); string(b) != "data\n" {
		t.Fatalf("inside.txt = %q", b)
	}

	// Writing to /tmp fails (read-only view), and nothing appears on the host.
	probe := filepath.Join("/tmp", fmt.Sprintf("mv-sandbox-probe-%d", time.Now().UnixNano()))
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "touch " + probe})
	if res.OK || res.Blocked != "" {
		t.Fatalf("touch /tmp = %+v, want failure", res)
	}
	if res.ExitCode == nil || *res.ExitCode == 0 {
		t.Fatalf("touch /tmp exit code = %v", res.ExitCode)
	}
	if !strings.Contains(res.Output, "Read-only file system") {
		t.Fatalf("touch /tmp output = %q", res.Output)
	}
	if _, err := os.Stat(probe); !os.IsNotExist(err) {
		t.Fatalf("host /tmp file was created")
	}
	if res.SandboxLayer != "bwrap" {
		t.Fatalf("failed sandboxed call layer = %q", res.SandboxLayer)
	}

	// Writing outside the workspace (sibling dir) fails too.
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "touch " + filepath.Join(outside, "escape.txt")})
	if res.OK {
		t.Fatalf("touch outside = %+v, want failure", res)
	}
	if _, err := os.Stat(filepath.Join(outside, "escape.txt")); !os.IsNotExist(err) {
		t.Fatal("outside file was created under bwrap")
	}

	// The user's home is not mounted inside the sandbox.
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "ls /home 2>&1"})
	if res.OK {
		t.Fatalf("ls /home = %+v, want failure", res)
	}
	if !strings.Contains(res.Output, "No such file") {
		t.Fatalf("ls /home output = %q", res.Output)
	}
}

func TestRunCommandBwrapLandlock(t *testing.T) {
	requireBwrap(t)
	root, _ := setupJail(t)
	reg := sandboxedRegistry(tools.SandboxCapabilities{Bwrap: true, Landlock: true}, "auto")

	// The helper applies the Landlock ruleset and execs the command.
	res := execTool(t, reg, root, "run_command", map[string]any{"command": "echo landlocked; echo x > in.txt; cat in.txt"})
	if !res.OK {
		t.Fatalf("landlock command = %+v", res)
	}
	if res.SandboxLayer != "bwrap+landlock" {
		t.Fatalf("sandbox layer = %q, want bwrap+landlock", res.SandboxLayer)
	}
	if res.Output != "landlocked\nx" {
		t.Fatalf("landlock output = %q", res.Output)
	}

	// The helper variables are stripped before the real command runs.
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "env"})
	if !res.OK {
		t.Fatalf("env = %+v", res)
	}
	if strings.Contains(res.Output, "VIBE_SANDBOX_") || strings.Contains(res.Output, "VIBE_") {
		t.Fatalf("sandbox helper env leaked:\n%s", res.Output)
	}

	// Writes outside the workspace are still denied.
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "touch /tmp/mv-landlock-probe"})
	if res.OK {
		t.Fatalf("touch /tmp under landlock = %+v, want failure", res)
	}

	// Landlock (not bwrap) denies writes to /proc, which bwrap mounts rw: the
	// same write succeeds when only bwrap is engaged, proving the ruleset is
	// active rather than silently skipped.
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "echo x > /proc/self/comm"})
	if res.OK {
		t.Fatalf("write /proc/self/comm under landlock = %+v, want failure", res)
	}
	bwrapOnly := sandboxedRegistry(tools.SandboxCapabilities{Bwrap: true}, "auto")
	res = execTool(t, bwrapOnly, root, "run_command", map[string]any{"command": "echo x > /proc/self/comm"})
	if !res.OK {
		t.Fatalf("write /proc/self/comm without landlock = %+v, want success", res)
	}
}

func TestRunCommandBwrapSeccomp(t *testing.T) {
	requireBwrap(t)
	root, _ := setupJail(t)
	reg := sandboxedRegistry(tools.SandboxCapabilities{Bwrap: true, Seccomp: true}, "auto")

	res := execTool(t, reg, root, "run_command", map[string]any{"command": "echo seccomp-ok"})
	if !res.OK || res.Output != "seccomp-ok" {
		t.Fatalf("seccomp echo = %+v", res)
	}
	if res.SandboxLayer != "bwrap+seccomp" {
		t.Fatalf("sandbox layer = %q, want bwrap+seccomp", res.SandboxLayer)
	}

	// A denylisted syscall (ptrace) fails with EPERM inside the sandbox.
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available for the syscall probe")
	}
	probe := `import ctypes; libc=ctypes.CDLL(None, use_errno=True); r=libc.ptrace(0,0,0,0); print(r, ctypes.get_errno())`
	res = execTool(t, reg, root, "run_command", map[string]any{"command": fmt.Sprintf("%s -c %q", python, probe)})
	if !res.OK {
		t.Fatalf("ptrace probe = %+v", res)
	}
	if strings.TrimSpace(res.Output) != "-1 1" {
		t.Fatalf("ptrace under seccomp = %q, want \"-1 1\" (EPERM)", res.Output)
	}

	// Without the seccomp layer the same probe succeeds (returns 0).
	plain := sandboxedRegistry(tools.SandboxCapabilities{Bwrap: true}, "auto")
	res = execTool(t, plain, root, "run_command", map[string]any{"command": fmt.Sprintf("%s -c %q", python, probe)})
	if !res.OK || strings.TrimSpace(res.Output) != "0 0" {
		t.Fatalf("ptrace without seccomp = %+v, want \"0 0\"", res)
	}
}

func TestRunCommandAllLayers(t *testing.T) {
	requireBwrap(t)
	root, _ := setupJail(t)
	reg := sandboxedRegistry(tools.SandboxCapabilities{Bwrap: true, Landlock: true, Seccomp: true}, "auto")

	res := execTool(t, reg, root, "run_command", map[string]any{"command": "echo all; touch ok.txt; touch /tmp/mv-all-probe 2>/dev/null || echo denied"})
	if !res.OK {
		t.Fatalf("all-layers command = %+v", res)
	}
	if res.SandboxLayer != "bwrap+landlock+seccomp" {
		t.Fatalf("sandbox layer = %q, want bwrap+landlock+seccomp", res.SandboxLayer)
	}
	if res.Output != "all\ndenied" {
		t.Fatalf("all-layers output = %q", res.Output)
	}
}

func TestRunCommandSandboxOffAndDegraded(t *testing.T) {
	root, outside := setupJail(t)

	// Mode off: no wrapper, the command runs directly in the workspace.
	reg := sandboxedRegistry(tools.SandboxCapabilities{Bwrap: true, Landlock: true, Seccomp: true}, "off")
	res := execTool(t, reg, root, "run_command", map[string]any{"command": "echo plain; pwd"})
	if !res.OK || res.SandboxLayer != "none" {
		t.Fatalf("off = %+v", res)
	}
	if !strings.HasPrefix(res.Output, "plain\n") {
		t.Fatalf("off output = %q", res.Output)
	}
	// Unwrapped, the command can reach the sibling directory.
	probe := filepath.Join(outside, "off-probe.txt")
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "touch " + probe})
	if !res.OK {
		t.Fatalf("off touch outside = %+v", res)
	}
	_ = os.Remove(probe)

	// Mode auto without bwrap degrades to "none" (runs unwrapped).
	degraded := sandboxedRegistry(tools.SandboxCapabilities{Landlock: true, Seccomp: true}, "auto")
	res = execTool(t, degraded, root, "run_command", map[string]any{"command": "echo degraded"})
	if !res.OK || res.Output != "degraded" || res.SandboxLayer != "none" {
		t.Fatalf("degraded = %+v", res)
	}

	// Mode bwrap without bwrap fails closed: no process spawned, layer none.
	failClosed := sandboxedRegistry(tools.SandboxCapabilities{}, "bwrap")
	res = execTool(t, failClosed, root, "run_command", map[string]any{"command": "touch must-not-exist.txt"})
	if res.OK || res.Blocked != "" || res.SandboxLayer != "none" {
		t.Fatalf("fail closed = %+v", res)
	}
	if !strings.Contains(res.Output, "bubblewrap") {
		t.Fatalf("fail closed output = %q", res.Output)
	}
	if _, err := os.Stat(filepath.Join(root, "must-not-exist.txt")); !os.IsNotExist(err) {
		t.Fatal("fail-closed run_command spawned a process")
	}
}

func TestRunCommandBlockedRecordsNoneLayer(t *testing.T) {
	root, _ := setupJail(t)
	reg := sandboxedRegistry(tools.SandboxCapabilities{Bwrap: true, Seccomp: true}, "auto")

	// Disabled shell and denylisted commands never spawn a process, so they
	// report layer "none" even when a sandbox is configured.
	disabled := tools.NewRegistry()
	res := execTool(t, disabled, root, "run_command", map[string]any{"command": "echo hi"})
	if res.SandboxLayer != "none" {
		t.Fatalf("disabled layer = %q, want none", res.SandboxLayer)
	}
	res = execTool(t, reg, root, "run_command", map[string]any{"command": "sudo ls"})
	if res.OK || res.Blocked != "sandbox_violation" || res.SandboxLayer != "none" {
		t.Fatalf("denylisted layer = %+v", res)
	}
}

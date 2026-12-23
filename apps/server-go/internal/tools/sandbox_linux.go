package tools

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// VIBE_SANDBOX_MODE values (ARCHITECTURE.md §6 env table, docs/API.md §6.14).
const (
	SandboxModeAuto  = "auto"
	SandboxModeOff   = "off"
	SandboxModeBwrap = "bwrap"
)

// SandboxLayerNone is the sandbox_layer value recorded when no kernel layer
// engaged for a run_command call.
const SandboxLayerNone = "none"

// SandboxCapabilities is what the host kernel/userspace offers for containing
// run_command (probed once at startup by DetectSandboxCapabilities).
type SandboxCapabilities struct {
	// Bwrap is true when a working bubblewrap binary is on PATH.
	Bwrap bool
	// Landlock is true when the kernel supports Landlock (ABI >= 1).
	Landlock bool
	// Seccomp is true when the kernel supports seccomp filters.
	Seccomp bool
}

// Names lists the detected capabilities in layer order.
func (c SandboxCapabilities) Names() []string {
	names := make([]string, 0, 3)
	if c.Bwrap {
		names = append(names, "bwrap")
	}
	if c.Landlock {
		names = append(names, "landlock")
	}
	if c.Seccomp {
		names = append(names, "seccomp")
	}
	return names
}

// SandboxPlan is the resolved containment for run_command: which layers are
// engaged and the value recorded in tool_calls.sandbox_layer.
type SandboxPlan struct {
	Mode     string
	Bwrap    bool
	Landlock bool
	Seccomp  bool
	// Layer is the DB/API value: none | bwrap | bwrap+landlock | bwrap+seccomp
	// | bwrap+landlock+seccomp.
	Layer string
	// Layers lists the engaged layer names in order.
	Layers []string
	// Err is non-empty when the requested mode cannot be satisfied and
	// run_command must fail closed (VIBE_SANDBOX_MODE=bwrap without bwrap).
	Err string
}

// DetectSandboxCapabilities probes the host for bubblewrap, Landlock and
// seccomp support. It never fails: unavailable layers are simply false.
func DetectSandboxCapabilities() SandboxCapabilities {
	return SandboxCapabilities{
		Bwrap:    detectBwrap(),
		Landlock: detectLandlock(),
		Seccomp:  detectSeccomp(),
	}
}

// detectBwrap checks that a working bubblewrap binary is on PATH.
func detectBwrap() bool {
	path, err := exec.LookPath("bwrap")
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, path, "--version").Run() == nil
}

// detectLandlock asks the kernel for the Landlock ABI version
// (landlock_create_ruleset(NULL, 0, LANDLOCK_CREATE_RULESET_VERSION)).
func detectLandlock() bool {
	_, _, errno := unix.Syscall(
		unix.SYS_LANDLOCK_CREATE_RULESET,
		0, 0,
		unix.LANDLOCK_CREATE_RULESET_VERSION,
	)
	return errno == 0
}

// detectSeccomp checks whether prctl(PR_GET_SECCOMP) is supported: the kernel
// returns the current seccomp mode (0 = supported but not active).
func detectSeccomp() bool {
	_, err := unix.PrctlRetInt(unix.PR_GET_SECCOMP, 0, 0, 0, 0)
	return err == nil
}

// ResolveSandboxPlan turns the configured mode plus detected capabilities into
// the layers engaged for run_command.
//
//   - off: nothing.
//   - auto: bwrap + Landlock + seccomp where available; fails closed when
//     bubblewrap is missing (a missing kernel layer is never silently skipped).
//   - bwrap: requires bubblewrap; fails closed (Plan.Err) when it is missing.
func ResolveSandboxPlan(mode string, caps SandboxCapabilities) SandboxPlan {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = SandboxModeAuto
	}
	plan := SandboxPlan{Mode: mode, Layer: SandboxLayerNone, Layers: []string{}}
	switch mode {
	case SandboxModeOff:
		return plan
	case SandboxModeBwrap:
		if !caps.Bwrap {
			plan.Err = "sandbox mode bwrap was requested but bubblewrap (bwrap) is not available"
			return plan
		}
	case SandboxModeAuto:
		if !caps.Bwrap {
			// Fail closed: running unwrapped while the user expects sandboxing
			// is worse than refusing the call. Turning shell off or explicitly
			// selecting sandbox_mode "off" are the only ways past this.
			plan.Err = "sandbox mode auto requires bubblewrap (bwrap), which is not available; install bubblewrap or explicitly set sandbox_mode to off"
			return plan
		}
	default:
		plan.Err = fmt.Sprintf("invalid sandbox mode %q", mode)
		return plan
	}

	plan.Bwrap = true
	parts := []string{"bwrap"}
	plan.Layers = append(plan.Layers, "bwrap")
	if caps.Landlock {
		plan.Landlock = true
		parts = append(parts, "landlock")
		plan.Layers = append(plan.Layers, "landlock")
	}
	if caps.Seccomp && seccompArchSupported() {
		plan.Seccomp = true
		parts = append(parts, "seccomp")
		plan.Layers = append(plan.Layers, "seccomp")
	}
	plan.Layer = strings.Join(parts, "+")
	return plan
}

// sandboxHelperEnv marks a re-exec of this binary as the in-sandbox Landlock
// launcher (see init below). It is stripped before the real command runs.
const (
	sandboxHelperEnv   = "VIBE_SANDBOX_HELPER"
	sandboxHelperRWEnv = "VIBE_SANDBOX_RW"
	// sandboxHelperPath is where the current executable is bound read-only
	// inside the bubblewrap sandbox.
	sandboxHelperPath = "/.vibe-sandbox-helper"
)

// init runs in every binary that imports this package (vibe-server and the
// test binaries). When re-executed inside the sandbox as the Landlock helper
// it applies the Landlock ruleset and execs the real command; otherwise it is
// a no-op.
func init() {
	if os.Getenv(sandboxHelperEnv) != "1" {
		return
	}
	os.Exit(runSandboxHelper(os.Args[1:], os.Getenv(sandboxHelperRWEnv)))
}

// runSandboxHelper applies Landlock (read+execute on the sandboxed root,
// read+write only on the workspace, read+write on /dev) and then execs the
// requested command with the helper variables removed from its environment.
func runSandboxHelper(args []string, rwPath string) int {
	if rwPath == "" || len(args) == 0 {
		fmt.Fprintln(os.Stderr, "sandbox helper: missing arguments")
		return 126
	}
	if err := applyLandlock(rwPath); err != nil {
		fmt.Fprintf(os.Stderr, "sandbox helper: %v\n", err)
		return 126
	}
	bin, err := exec.LookPath(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "sandbox helper: %v\n", err)
		return 127
	}
	env := make([]string, 0, len(os.Environ()))
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "VIBE_SANDBOX_") {
			continue
		}
		env = append(env, entry)
	}
	if err := syscall.Exec(bin, args, env); err != nil {
		fmt.Fprintf(os.Stderr, "sandbox helper: %v\n", err)
		return 126
	}
	return 0
}

// landlockFSRights returns the filesystem access rights this Landlock ABI
// supports, split into read-only (execute/read) and full read-write sets.
func landlockAccess(abi uintptr) (readExec uint64, rw uint64) {
	readExec = uint64(
		unix.LANDLOCK_ACCESS_FS_EXECUTE |
			unix.LANDLOCK_ACCESS_FS_READ_FILE |
			unix.LANDLOCK_ACCESS_FS_READ_DIR,
	)
	rw = readExec | uint64(
		unix.LANDLOCK_ACCESS_FS_WRITE_FILE|
			unix.LANDLOCK_ACCESS_FS_REMOVE_DIR|
			unix.LANDLOCK_ACCESS_FS_REMOVE_FILE|
			unix.LANDLOCK_ACCESS_FS_MAKE_CHAR|
			unix.LANDLOCK_ACCESS_FS_MAKE_DIR|
			unix.LANDLOCK_ACCESS_FS_MAKE_REG|
			unix.LANDLOCK_ACCESS_FS_MAKE_SOCK|
			unix.LANDLOCK_ACCESS_FS_MAKE_FIFO|
			unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK|
			unix.LANDLOCK_ACCESS_FS_MAKE_SYM,
	)
	// ABI 2 added cross-directory rename/link (REFER); ABI 3 added truncate.
	if abi >= 2 {
		rw |= uint64(unix.LANDLOCK_ACCESS_FS_REFER)
	}
	if abi >= 3 {
		rw |= uint64(unix.LANDLOCK_ACCESS_FS_TRUNCATE)
	}
	return readExec, rw
}

// applyLandlock installs a Landlock ruleset on the current process and
// restricts it (requires no_new_privs). Must run inside the bubblewrap
// sandbox, where the filesystem view already contains only system dirs, the
// workspace and /dev.
func applyLandlock(rwPath string) error {
	abi, _, errno := unix.Syscall(
		unix.SYS_LANDLOCK_CREATE_RULESET,
		0, 0,
		unix.LANDLOCK_CREATE_RULESET_VERSION,
	)
	if errno != 0 {
		return fmt.Errorf("landlock unavailable: %v", errno)
	}
	readExec, rw := landlockAccess(abi)

	// Ruleset attr: only Handled_access_fs (the ABI 1 struct is 8 bytes; larger
	// structs are only needed for network/scoped fields we do not use).
	attr := struct{ handledAccessFS uint64 }{handledAccessFS: rw}
	rulesetFD, _, errno := unix.Syscall(
		unix.SYS_LANDLOCK_CREATE_RULESET,
		uintptr(unsafe.Pointer(&attr)),
		unsafe.Sizeof(attr),
		0,
	)
	if errno != 0 {
		return fmt.Errorf("landlock_create_ruleset: %v", errno)
	}
	defer unix.Close(int(rulesetFD))

	// Read + execute everywhere inside the sandbox view, including the
	// sub-mounts (/proc, /tmp, /dev, the workspace bind mount) whose inodes
	// live on different filesystems than the sandbox root.
	for _, dir := range []string{"/", "/usr", "/etc", "/bin", "/sbin", "/lib", "/lib64", "/proc", "/tmp"} {
		if err := landlockAllowPath(int(rulesetFD), dir, readExec); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
	}
	// Writes are allowed only inside the workspace and on device nodes.
	if err := landlockAllowPath(int(rulesetFD), rwPath, rw); err != nil {
		return err
	}
	devRights := uint64(
		unix.LANDLOCK_ACCESS_FS_READ_FILE |
			unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
			unix.LANDLOCK_ACCESS_FS_READ_DIR,
	)
	if err := landlockAllowPath(int(rulesetFD), "/dev", devRights); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no_new_privs: %w", err)
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, rulesetFD, 0, 0); errno != 0 {
		return fmt.Errorf("landlock_restrict_self: %v", errno)
	}
	return nil
}

// landlockAllowPath adds a PATH_BENEATH rule for path. A missing path is
// reported as os.ErrNotExist so callers can skip optional directories.
func landlockAllowPath(rulesetFD int, path string, access uint64) error {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		if err == unix.ENOENT {
			return fmt.Errorf("%s: %w", path, os.ErrNotExist)
		}
		return fmt.Errorf("landlock open %s: %w", path, err)
	}
	defer unix.Close(fd)
	rule := unix.LandlockPathBeneathAttr{
		Allowed_access: access,
		Parent_fd:      int32(fd),
	}
	_, _, errno := unix.Syscall6(
		unix.SYS_LANDLOCK_ADD_RULE,
		uintptr(rulesetFD),
		unix.LANDLOCK_RULE_PATH_BENEATH,
		uintptr(unsafe.Pointer(&rule)),
		0, 0, 0,
	)
	if errno != 0 {
		return fmt.Errorf("landlock_add_rule %s: %v", path, errno)
	}
	return nil
}

// --- seccomp -----------------------------------------------------------------

func seccompArchSupported() bool {
	_, ok := seccompAuditArch()
	return ok
}

// seccompAuditArch returns the AUDIT_ARCH_* value of the running kernel
// architecture for the seccomp arch check.
func seccompAuditArch() (uint32, bool) {
	switch runtime.GOARCH {
	case "amd64":
		return 0xC000003E, true // AUDIT_ARCH_X86_64
	case "arm64":
		return 0xC00000B7, true // AUDIT_ARCH_AARCH64
	default:
		return 0, false
	}
}

// seccompBlockedSyscalls is the seccomp denylist installed around run_command:
// mount/namespace manipulation, kernel module and kexec loading, bpf, ptrace,
// keyring syscalls, process_vm_*, raw block-device helpers and similar
// capabilities a workspace command never needs. Blocked calls fail with EPERM.
func seccompBlockedSyscalls() []uint32 {
	return []uint32{
		unix.SYS_MOUNT,
		unix.SYS_UMOUNT2,
		unix.SYS_PIVOT_ROOT,
		unix.SYS_CHROOT,
		unix.SYS_UNSHARE,
		unix.SYS_SETNS,
		unix.SYS_BPF,
		unix.SYS_PERF_EVENT_OPEN,
		unix.SYS_KEXEC_LOAD,
		unix.SYS_KEXEC_FILE_LOAD,
		unix.SYS_REBOOT,
		unix.SYS_SWAPON,
		unix.SYS_SWAPOFF,
		unix.SYS_INIT_MODULE,
		unix.SYS_FINIT_MODULE,
		unix.SYS_DELETE_MODULE,
		unix.SYS_ACCT,
		unix.SYS_SETTIMEOFDAY,
		unix.SYS_CLOCK_SETTIME,
		unix.SYS_CLOCK_ADJTIME,
		unix.SYS_ADJTIMEX,
		unix.SYS_SYSLOG,
		unix.SYS_ADD_KEY,
		unix.SYS_KEYCTL,
		unix.SYS_REQUEST_KEY,
		unix.SYS_PTRACE,
		unix.SYS_PROCESS_VM_READV,
		unix.SYS_PROCESS_VM_WRITEV,
		unix.SYS_USERFAULTFD,
		unix.SYS_OPEN_BY_HANDLE_AT,
		unix.SYS_QUOTACTL,
		unix.SYS_FANOTIFY_INIT,
		unix.SYS_LOOKUP_DCOOKIE,
		unix.SYS_NFSSERVCTL,
	}
}

// seccompFilterBytes builds the classic-BPF seccomp program for the running
// architecture: it verifies the syscall ABI, kills x32/compat syscalls, and
// returns EPERM for the denylisted syscall numbers, allowing everything else.
func seccompFilterBytes() ([]byte, error) {
	arch, ok := seccompAuditArch()
	if !ok {
		return nil, fmt.Errorf("seccomp filter unsupported on %s", runtime.GOARCH)
	}
	const (
		retAllow uint32 = 0x7fff0000                      // SECCOMP_RET_ALLOW
		retKill  uint32 = 0x80000000                      // SECCOMP_RET_KILL_PROCESS
		retErrno uint32 = 0x00050000 | uint32(unix.EPERM) // SECCOMP_RET_ERRNO | EPERM
	)
	blocked := seccompBlockedSyscalls()

	prog := make([]unix.SockFilter, 0, len(blocked)+8)
	prog = append(prog,
		// load seccomp_data.arch
		unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 4},
		// if arch == expected skip the kill below, else fall into it
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: 1, Jf: 0, K: arch},
		unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: retKill},
		// load seccomp_data.nr
		unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
	)
	jgeIdx := len(prog)
	// x32 / compat syscalls set bit 30: kill them.
	prog = append(prog, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K, K: 0x40000000})
	jeqIdxs := make([]int, 0, len(blocked))
	for _, nr := range blocked {
		jeqIdxs = append(jeqIdxs, len(prog))
		prog = append(prog, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: nr})
	}
	prog = append(prog, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: retAllow})
	killIdx := len(prog)
	prog = append(prog, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: retErrno})

	if jump := killIdx - jgeIdx - 1; jump > 255 {
		return nil, fmt.Errorf("seccomp program too long for 8-bit jump (%d)", jump)
	}
	prog[jgeIdx].Jt = uint8(killIdx - jgeIdx - 1)
	for _, i := range jeqIdxs {
		prog[i].Jt = uint8(killIdx - i - 1)
	}

	buf := make([]byte, 0, len(prog)*8)
	for _, f := range prog {
		buf = binary.LittleEndian.AppendUint16(buf, f.Code)
		buf = append(buf, f.Jt, f.Jf)
		buf = binary.LittleEndian.AppendUint32(buf, f.K)
	}
	return buf, nil
}

// seccompFilterFile returns a memfd holding the seccomp BPF program, ready to
// be passed to `bwrap --seccomp <fd>`.
func seccompFilterFile() (*os.File, error) {
	prog, err := seccompFilterBytes()
	if err != nil {
		return nil, err
	}
	fd, err := unix.MemfdCreate("vibe-seccomp", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("memfd_create: %w", err)
	}
	file := os.NewFile(uintptr(fd), "vibe-seccomp")
	if _, err := file.Write(prog); err != nil {
		_ = file.Close()
		return nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

// bwrapArgs builds the bubblewrap argument vector for one run_command call.
//
// The sandbox sees a read-only view of the system (/usr, /bin, /sbin, /lib,
// /lib64, /etc), a private tmpfs /tmp (the host's /tmp is never mounted), no
// network namespace (--unshare-net), private /dev and /proc, and only the
// workspace bound read-write; /home is not mounted at all. Protected paths in
// the workspace (.git hooks/config, .env*, .envrc, .gitconfig, hooks.json) are
// masked read-only at the mount boundary so shell commands cannot read
// credentials or plant persistent hooks. When Landlock is planned, the current
// executable is bound read-only at sandboxHelperPath and runs the command after
// applying the ruleset; when seccomp is planned, the BPF filter is attached
// with --seccomp. The returned cleanup func removes the temporary mask sources
// and must be called after the command finishes.
func bwrapArgs(shPath, command, cwd, workspace string, plan SandboxPlan, exePath string) ([]string, []*os.File, func(), error) {
	return bwrapArgsWithNetwork(shPath, command, cwd, workspace, plan, exePath, false)
}

// bwrapArgsWithNetwork is bwrapArgs with an explicit network-namespace switch.
// run_command keeps its private network namespace (shareNet=false); the
// preview supervisor shares the host network namespace (shareNet=true) so a
// dev server bound to loopback is reachable from the host webview. Every other
// layer (filesystem binds, protected masks, Landlock, seccomp, PID namespace)
// stays engaged. This is the exception recorded in docs/SECURITY.md and
// vibe.md §8.
func bwrapArgsWithNetwork(shPath, command, cwd, workspace string, plan SandboxPlan, exePath string, shareNet bool) ([]string, []*os.File, func(), error) {
	noop := func() {}
	args := []string{
		"--die-with-parent",
		"--new-session",
		"--unshare-pid",
		"--unshare-ipc",
		"--unshare-uts",
	}
	if !shareNet {
		args = append(args, "--unshare-net")
	}
	args = append(args,
		"--unshare-cgroup-try",
		"--ro-bind", "/usr", "/usr",
		"--ro-bind-try", "/bin", "/bin",
		"--ro-bind-try", "/sbin", "/sbin",
		"--ro-bind-try", "/lib", "/lib",
		"--ro-bind-try", "/lib64", "/lib64",
		"--ro-bind", "/etc", "/etc",
		"--tmpfs", "/tmp",
		"--dev", "/dev",
		"--proc", "/proc",
		"--bind", workspace, workspace,
	)
	maskArgs, maskCleanup, err := protectedMountArgs(workspace)
	if err != nil {
		return nil, nil, noop, err
	}
	args = append(args, maskArgs...)
	args = append(args, "--chdir", cwd)
	var files []*os.File
	if plan.Seccomp {
		file, err := seccompFilterFile()
		if err != nil {
			maskCleanup()
			return nil, nil, noop, err
		}
		files = append(files, file)
		// ExtraFiles[0] is fd 3 in the child.
		args = append(args, "--seccomp", fmt.Sprintf("%d", 3+len(files)-1))
	}
	if plan.Landlock {
		if exePath == "" {
			for _, f := range files {
				_ = f.Close()
			}
			maskCleanup()
			return nil, nil, noop, errors.New("sandbox helper path unavailable")
		}
		args = append(args, "--ro-bind", exePath, sandboxHelperPath)
		args = append(args, "--", sandboxHelperPath, "sh", "-c", command)
	} else {
		args = append(args, "--", shPath, "-c", command)
	}
	return args, files, maskCleanup, nil
}

// sandboxMaskWalkLimit bounds the protected-path walk so a huge workspace never
// delays a command noticeably.
const sandboxMaskWalkLimit = 20000

// protectedMountArgs returns bwrap arguments that mask protected paths inside
// the workspace: .git/hooks and .git/config are bound read-only (or a .git
// worktree file is bound read-only), and every .env*, .envrc, .gitconfig and
// hooks.json entry is bound to an empty read-only file (or empty directory).
// It also returns a cleanup func that removes the temporary mask sources.
func protectedMountArgs(workspace string) ([]string, func(), error) {
	tempDir, err := os.MkdirTemp("", "vibe-sandbox-mask-")
	if err != nil {
		return nil, nil, fmt.Errorf("sandbox mask: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(tempDir) }
	emptyDir := filepath.Join(tempDir, "empty-dir")
	emptyFile := filepath.Join(tempDir, "empty-file")
	if err := os.Mkdir(emptyDir, 0o700); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("sandbox mask: %w", err)
	}
	if err := os.WriteFile(emptyFile, nil, 0o600); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("sandbox mask: %w", err)
	}

	var args []string
	masked := make(map[string]bool)
	maskFile := func(path string) {
		if masked[path] {
			return
		}
		masked[path] = true
		args = append(args, "--ro-bind", emptyFile, path)
	}
	maskDir := func(path string) {
		if masked[path] {
			return
		}
		masked[path] = true
		args = append(args, "--ro-bind", emptyDir, path)
	}

	// .git: hooks and config are the persistence vectors. A .git *file* is a
	// worktree pointer and is made read-only itself.
	gitPath := filepath.Join(workspace, ".git")
	if info, lerr := os.Lstat(gitPath); lerr == nil {
		if info.IsDir() {
			maskDir(filepath.Join(gitPath, "hooks"))
			maskFile(filepath.Join(gitPath, "config"))
		} else if info.Mode().IsRegular() {
			masked[gitPath] = true
			args = append(args, "--ro-bind", gitPath, gitPath)
		}
	}

	// Walk the workspace for protected files. Symlinks with a protected name
	// are resolved and their in-workspace target is masked instead (a mount
	// cannot safely replace a symlink without following it).
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 12 || len(masked) >= sandboxMaskWalkLimit {
			return
		}
		entries, rerr := os.ReadDir(dir)
		if rerr != nil {
			return
		}
		for _, entry := range entries {
			name := entry.Name()
			if name == ".git" || name == "node_modules" {
				continue
			}
			full := filepath.Join(dir, name)
			if IsProtectedSegment(name) {
				mode := entry.Type()
				switch {
				case mode&os.ModeSymlink != 0:
					resolved, eerr := filepath.EvalSymlinks(full)
					if eerr != nil || !isInside(workspace, resolved) {
						continue
					}
					if info, serr := os.Lstat(resolved); serr == nil {
						if info.IsDir() {
							maskDir(resolved)
						} else if info.Mode().IsRegular() {
							maskFile(resolved)
						}
					}
				case entry.IsDir():
					maskDir(full)
				case mode.IsRegular():
					maskFile(full)
				}
				continue
			}
			if entry.IsDir() {
				walk(full, depth+1)
			}
		}
	}
	walk(workspace, 0)
	return args, cleanup, nil
}

// BuildSandboxedShell builds an *exec.Cmd that runs `sh -c command` inside the
// kernel sandbox described by plan, reusing the same bwrap + Landlock +
// seccomp stack as run_command. The caller must close the returned files after
// Start and call cleanup after the command finishes. When plan.Bwrap is false
// the command runs directly in cwd (only for the explicit "off" mode; callers
// decide whether that is acceptable).
func BuildSandboxedShell(plan SandboxPlan, command, cwd, workspace string, env []string) (*exec.Cmd, []*os.File, func(), error) {
	return buildSandboxedShell(plan, command, cwd, workspace, env, false)
}

// BuildPreviewShell is BuildSandboxedShell for app previews: it shares the
// host network namespace so the preview server's loopback listener is
// reachable from the webview, while keeping bubblewrap's filesystem
// containment, protected-path masks, Landlock and seccomp layers. The preview
// service still runs only loopback-bound commands with scrubbed env and kills
// the whole process group on stop.
func BuildPreviewShell(plan SandboxPlan, command, cwd, workspace string, env []string) (*exec.Cmd, []*os.File, func(), error) {
	return buildSandboxedShell(plan, command, cwd, workspace, env, true)
}

func buildSandboxedShell(plan SandboxPlan, command, cwd, workspace string, env []string, shareNet bool) (*exec.Cmd, []*os.File, func(), error) {
	shPath, err := exec.LookPath("sh")
	if err != nil {
		return nil, nil, nil, errors.New("sh is not available")
	}
	if !plan.Bwrap {
		cmd := exec.Command(shPath, "-c", command)
		cmd.Dir = cwd
		cmd.Env = env
		return cmd, nil, func() {}, nil
	}
	bwrapPath, err := exec.LookPath("bwrap")
	if err != nil {
		return nil, nil, nil, errors.New("bubblewrap (bwrap) is not available")
	}
	exePath := ""
	if plan.Landlock {
		exePath, err = os.Executable()
		if err != nil {
			return nil, nil, nil, errors.New("failed to prepare sandbox helper")
		}
		env = append(append([]string(nil), env...), sandboxHelperEnv+"=1", sandboxHelperRWEnv+"="+workspace)
	}
	argv, files, cleanup, err := bwrapArgsWithNetwork(shPath, command, cwd, workspace, plan, exePath, shareNet)
	if err != nil {
		return nil, nil, nil, err
	}
	cmd := exec.Command(bwrapPath, argv...)
	cmd.ExtraFiles = files
	cmd.Dir = workspace
	cmd.Env = env
	return cmd, files, cleanup, nil
}

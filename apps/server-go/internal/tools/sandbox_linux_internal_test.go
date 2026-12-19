package tools

import (
	"encoding/binary"
	"runtime"
	"testing"
)

func TestSeccompFilterProgram(t *testing.T) {
	if !seccompArchSupported() {
		t.Skipf("seccomp filter not built for %s", runtime.GOARCH)
	}
	blocked := seccompBlockedSyscalls()
	if len(blocked) < 20 {
		t.Fatalf("blocked syscall list = %d entries, want a real denylist", len(blocked))
	}
	seen := map[uint32]bool{}
	for _, nr := range blocked {
		if seen[nr] {
			t.Fatalf("duplicate blocked syscall %d", nr)
		}
		seen[nr] = true
	}

	raw, err := seccompFilterBytes()
	if err != nil {
		t.Fatalf("seccompFilterBytes: %v", err)
	}
	if len(raw) == 0 || len(raw)%8 != 0 {
		t.Fatalf("filter length = %d, want a non-empty multiple of 8", len(raw))
	}
	n := len(raw) / 8
	code := func(i int) uint16 { return binary.LittleEndian.Uint16(raw[i*8:]) }
	jt := func(i int) uint8 { return raw[i*8+2] }
	jf := func(i int) uint8 { return raw[i*8+3] }
	k := func(i int) uint32 { return binary.LittleEndian.Uint32(raw[i*8+4:]) }

	// [0] loads seccomp_data.arch (offset 4); [1] compares against AUDIT_ARCH.
	if code(0) != BPF_LD_W_ABS() || k(0) != 4 {
		t.Fatalf("instr 0 = code %#x k %d, want load arch", code(0), k(0))
	}
	arch, _ := seccompAuditArch()
	if code(1) != BPF_JEQ_K() || k(1) != arch || jt(1) != 1 || jf(1) != 0 {
		t.Fatalf("instr 1 = code %#x k %#x jt %d jf %d, want arch compare", code(1), k(1), jt(1), jf(1))
	}
	// [2] kills a wrong-architecture call.
	if code(2) != BPF_RET_K() || k(2) != 0x80000000 {
		t.Fatalf("instr 2 = code %#x k %#x, want KILL_PROCESS", code(2), k(2))
	}
	// [3] loads the syscall number; [4] kills x32/compat numbers.
	if code(3) != BPF_LD_W_ABS() || k(3) != 0 {
		t.Fatalf("instr 3 = code %#x k %d, want load nr", code(3), k(3))
	}
	if code(4) != BPF_JGE_K() || k(4) != 0x40000000 {
		t.Fatalf("instr 4 = code %#x k %#x, want x32 guard", code(4), k(4))
	}
	// The two final instructions: ALLOW, then ERRNO(EPERM) as the kill target.
	if code(n-2) != BPF_RET_K() || k(n-2) != 0x7fff0000 {
		t.Fatalf("instr n-2 = code %#x k %#x, want ALLOW", code(n-2), k(n-2))
	}
	if code(n-1) != BPF_RET_K() || k(n-1) != 0x00050001 {
		t.Fatalf("instr n-1 = code %#x k %#x, want ERRNO|EPERM", code(n-1), k(n-1))
	}
	// Every denylisted syscall has a JEQ whose jump lands on the ERRNO return.
	if n != 5+len(blocked)+2 {
		t.Fatalf("program length = %d, want %d", n, 5+len(blocked)+2)
	}
	for i := 5; i < 5+len(blocked); i++ {
		if code(i) != BPF_JEQ_K() || !seen[k(i)] {
			t.Fatalf("instr %d = code %#x k %d, want JEQ for a blocked syscall", i, code(i), k(i))
		}
		if int(i)+1+int(jt(i)) != n-1 {
			t.Fatalf("instr %d jump target = %d, want %d (ERRNO)", i, i+1+int(jt(i)), n-1)
		}
	}
}

// BPF opcode helpers so the test reads like the program.
func BPF_LD_W_ABS() uint16 { return 0x20 }
func BPF_JEQ_K() uint16    { return 0x15 }
func BPF_JGE_K() uint16    { return 0x35 }
func BPF_RET_K() uint16    { return 0x06 }

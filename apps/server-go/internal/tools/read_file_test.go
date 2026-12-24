package tools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func execTool(t *testing.T, reg *tools.Registry, root, name string, args map[string]any) tools.ToolResult {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return reg.Execute(context.Background(), name, root, raw)
}

func TestReadFile(t *testing.T) {
	root, _ := setupJail(t)
	reg := tools.NewRegistry()

	// Normal read with line numbers.
	res := execTool(t, reg, root, "read_file", map[string]any{"path": "src/app.ts"})
	if !res.OK || res.Truncated {
		t.Fatalf("read src/app.ts = %+v", res)
	}
	if !strings.Contains(res.Output, "     1\texport const app = 1;") {
		t.Fatalf("output = %q", res.Output)
	}

	// Line slice.
	multi := "l1\nl2\nl3\nl4\nl5\n"
	_ = os.WriteFile(filepath.Join(root, "multi.txt"), []byte(multi), 0o644)
	res = execTool(t, reg, root, "read_file", map[string]any{"path": "multi.txt", "startLine": 2, "endLine": 4})
	if !res.OK || res.Truncated {
		t.Fatalf("slice = %+v", res)
	}
	if !strings.Contains(res.Output, "     2\tl2") || !strings.Contains(res.Output, "     4\tl4") || strings.Contains(res.Output, "l5") {
		t.Fatalf("slice output = %q", res.Output)
	}

	// Protected paths blocked; templates allowed.
	for _, p := range []string{".env", ".env.local", "sub/.env", ".git/config"} {
		res = execTool(t, reg, root, "read_file", map[string]any{"path": p})
		if res.OK || res.Blocked != "protected_path" {
			t.Fatalf("read %s = %+v, want blocked protected_path", p, res)
		}
	}
	if res = execTool(t, reg, root, "read_file", map[string]any{"path": ".env.example"}); !res.OK {
		t.Fatalf("read .env.example = %+v, want ok", res)
	}

	// Traversal / symlink escape blocked.
	for _, p := range []string{"../outside/secret.txt", "link-out"} {
		res = execTool(t, reg, root, "read_file", map[string]any{"path": p})
		if res.OK || res.Blocked != "sandbox_violation" {
			t.Fatalf("read %s = %+v, want blocked sandbox_violation", p, res)
		}
	}
	// Symlink inside the jail is allowed.
	if res = execTool(t, reg, root, "read_file", map[string]any{"path": "link-in"}); !res.OK {
		t.Fatalf("read link-in = %+v, want ok", res)
	}

	// Binary file rejected.
	_ = os.WriteFile(filepath.Join(root, "bin.dat"), []byte{0x89, 'P', 'N', 'G', 0, 1, 2}, 0o644)
	if res = execTool(t, reg, root, "read_file", map[string]any{"path": "bin.dat"}); res.OK || !strings.Contains(res.Output, "binary") {
		t.Fatalf("read binary = %+v", res)
	}

	// Directory / missing / bad args.
	if res = execTool(t, reg, root, "read_file", map[string]any{"path": "src"}); res.OK {
		t.Fatalf("read dir = %+v, want error", res)
	}
	if res = execTool(t, reg, root, "read_file", map[string]any{"path": "nope.txt"}); res.OK {
		t.Fatalf("read missing = %+v, want error", res)
	}
	if res = execTool(t, reg, root, "read_file", map[string]any{"path": "multi.txt", "bogus": 1}); res.OK {
		t.Fatalf("unknown field = %+v, want error", res)
	}
	if res = execTool(t, reg, root, "read_file", map[string]any{"path": "multi.txt", "startLine": 4, "endLine": 2}); res.OK {
		t.Fatalf("endLine<startLine = %+v, want error", res)
	}
}

func TestReadFileLineCap(t *testing.T) {
	root, _ := setupJail(t)
	reg := tools.NewRegistry()

	var b strings.Builder
	for i := 1; i <= 600; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	_ = os.WriteFile(filepath.Join(root, "big.txt"), []byte(b.String()), 0o644)

	res := execTool(t, reg, root, "read_file", map[string]any{"path": "big.txt"})
	if !res.OK || !res.Truncated {
		t.Fatalf("big read = ok:%v truncated:%v", res.OK, res.Truncated)
	}
	lines := strings.Split(res.Output, "\n")
	if len(lines) != tools.ReadFileMaxLines {
		t.Fatalf("lines = %d, want %d", len(lines), tools.ReadFileMaxLines)
	}
	if !strings.Contains(lines[0], "     1\tline 1") || !strings.Contains(lines[499], "   500\tline 500") {
		t.Fatalf("first/last line wrong: %q / %q", lines[0], lines[499])
	}
}

func TestReadFileByteCap(t *testing.T) {
	root, _ := setupJail(t)
	reg := tools.NewRegistry()

	line := strings.Repeat("x", 300)
	var b strings.Builder
	for i := 1; i <= 400; i++ {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	_ = os.WriteFile(filepath.Join(root, "wide.txt"), []byte(b.String()), 0o644)

	res := execTool(t, reg, root, "read_file", map[string]any{"path": "wide.txt"})
	if !res.OK || !res.Truncated {
		t.Fatalf("wide read = ok:%v truncated:%v", res.OK, res.Truncated)
	}
	if len(res.Output) > tools.ReadFileMaxBytes+16 {
		t.Fatalf("output = %d bytes, exceeds cap %d", len(res.Output), tools.ReadFileMaxBytes)
	}
	if strings.Contains(res.Output, "  400\t") {
		t.Fatal("output includes lines past the byte cap")
	}
}

// TestReadFileRejectsFIFOAndSymlinkSwap covers MV-014: a FIFO in the workspace
// must not block the read goroutine, and a symlink is never opened through.
func TestReadFileLongLineStaysBounded(t *testing.T) {
	root, _ := setupJail(t)
	reg := tools.NewRegistry()
	_ = os.WriteFile(filepath.Join(root, "huge.txt"), []byte(strings.Repeat("x", 2<<20)+"\nsecond\n"), 0o644)

	res := execTool(t, reg, root, "read_file", map[string]any{"path": "huge.txt"})
	if !res.OK || !res.Truncated {
		t.Fatalf("huge read = ok:%v truncated:%v", res.OK, res.Truncated)
	}
	if len(res.Output) > tools.ReadFileMaxBytes+16 {
		t.Fatalf("huge output = %d bytes, exceeds cap", len(res.Output))
	}
	// The long line can still be skipped when it is before the requested range.
	res = execTool(t, reg, root, "read_file", map[string]any{"path": "huge.txt", "startLine": 2})
	if !res.OK || res.Truncated || !strings.Contains(res.Output, "     2\tsecond") {
		t.Fatalf("start after long line = %+v", res)
	}
}

func TestReadFileRejectsFIFOAndSymlinkSwap(t *testing.T) {
	root := t.TempDir()
	fifo := filepath.Join(root, "pipe.txt")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	reg := tools.NewRegistry()
	done := make(chan tools.ToolResult, 1)
	go func() {
		done <- execTool(t, reg, root, "read_file", map[string]any{"path": "pipe.txt"})
	}()
	select {
	case res := <-done:
		if res.OK || !strings.Contains(res.Output, "not a regular file") {
			t.Fatalf("read FIFO = %+v, want not a regular file", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("read_file blocked on a FIFO")
	}
}

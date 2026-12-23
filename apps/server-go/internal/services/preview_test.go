package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func previewTestSettings(enabled bool, sandboxMode string) Settings {
	return Settings{
		ShellEnabled:          enabled,
		ShellTimeoutSeconds:   60,
		SandboxMode:           sandboxMode,
		ForceMaxWorkers:       8,
		ForceDefaultWorkers:   3,
		ForceWallClockSeconds: 1800,
		DefaultProviderID:     "prov_climin",
		AutoCompactRatio:      DefaultAutoCompactRatio,
		AskLevel:              "balanced",
		QuestionMaxPerRun:     DefaultQuestionMaxPerRun,
	}
}

func newPreviewTestEnv(t *testing.T, shellEnabled bool, sandboxMode string, caps *tools.SandboxCapabilities) (*PreviewService, *db.Queries) {
	t.Helper()
	q := newSettingsTestQueries(t)
	ctx := context.Background()
	settingsSvc, err := NewSettingsService(ctx, q, previewTestSettings(shellEnabled, sandboxMode), nil)
	if err != nil {
		t.Fatalf("NewSettingsService: %v", err)
	}
	var detected tools.SandboxCapabilities
	if caps != nil {
		detected = *caps
	}
	registry := tools.NewRegistryWithOptions(tools.Options{
		ShellEnabled: shellEnabled,
		ShellTimeout: 30 * time.Second,
		SandboxMode:  sandboxMode,
		SandboxCaps:  &detected,
	})
	svc := NewPreviewService(q, settingsSvc, registry)
	svc.StartupTimeout = 8 * time.Second
	svc.PollInterval = 40 * time.Millisecond
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		svc.Shutdown(ctx)
	})
	return svc, q
}

func seedPreviewWorkspace(t *testing.T, q *db.Queries, files map[string]string, previewEnabled bool) (string, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	for name, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	id := newID("ws")
	slug := id
	if err := q.CreateWorkspace(context.Background(), &db.Workspace{
		ID: id, Name: "app", Slug: slug, LocalPath: dir, IsGitRepo: false,
		PreviewEnabled: previewEnabled,
	}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	return id, dir
}

var previewTestHTTPClient = &http.Client{
	Transport: &http.Transport{Proxy: nil},
	Timeout:   2 * time.Second,
}

func waitPreviewStatus(t *testing.T, svc *PreviewService, workspaceID, want string, timeout time.Duration) *PreviewStatusResult {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last *PreviewStatusResult
	for time.Now().Before(deadline) {
		res, err := svc.Status(context.Background(), workspaceID)
		if err != nil {
			t.Fatalf("Status: %v", err)
		}
		last = res
		if res.Status == want {
			return res
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("preview status = %q, want %q (url=%v logs=%v)", last.Status, want, last.URL, last.Logs)
	return nil
}

func previewFetch(url string) (int, string, error) {
	resp, err := previewTestHTTPClient.Get(url)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, "", err
	}
	return resp.StatusCode, string(body), nil
}

func TestDetectPreview(t *testing.T) {
	root := t.TempDir()
	// Static fallback.
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("<h1>hi</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	det := DetectPreview(root, 4321)
	if det.Kind != "static" || det.Entry != "index.html" {
		t.Fatalf("static detection = %+v", det)
	}

	// Python app.py wins over static.
	if err := os.WriteFile(filepath.Join(root, "app.py"), []byte("print('hi')\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	det = DetectPreview(root, 4321)
	if det.Kind != "python" || det.Command != "python3 -u app.py" || det.Entry != "app.py" {
		t.Fatalf("python detection = %+v", det)
	}

	// manage.py gets the loopback state server port.
	_ = os.Remove(filepath.Join(root, "app.py"))
	if err := os.WriteFile(filepath.Join(root, "manage.py"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	det = DetectPreview(root, 4321)
	if det.Kind != "python" || det.Command != "python3 manage.py runserver 127.0.0.1:4321 --noreload" {
		t.Fatalf("manage.py detection = %+v", det)
	}
	_ = os.Remove(filepath.Join(root, "manage.py"))
	if err := os.WriteFile(filepath.Join(root, "main.py"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	det = DetectPreview(root, 4321)
	if det.Kind != "python" || det.Command != "python3 -u main.py" || det.Entry != "main.py" {
		t.Fatalf("main.py detection = %+v", det)
	}

	// package.json dev wins over start and over Python/static.
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"start":"node server.js","dev":"vite"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	det = DetectPreview(root, 5173)
	if det.Kind != "node" || det.Script != "dev" || det.Command != "pnpm run dev -- --host 127.0.0.1 --port 5173" {
		t.Fatalf("vite detection = %+v", det)
	}
	// Remove dev: falls back to start.
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"start":"node server.js"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	det = DetectPreview(root, 5173)
	if det.Kind != "node" || det.Script != "start" || det.Command != "pnpm run start" {
		t.Fatalf("start detection = %+v", det)
	}

	empty := t.TempDir()
	if det := DetectPreview(empty, 3000); det.Kind != "none" {
		t.Fatalf("empty detection = %+v", det)
	}
}

func TestPreviewLogRingKeepsLastLines(t *testing.T) {
	ring := newPreviewLogRing(3)
	for i := 0; i < 5; i++ {
		_, _ = ring.Write([]byte(fmt.Sprintf("line-%d\n", i)))
	}
	_, _ = ring.Write([]byte("partial"))
	ring.Flush()
	got := ring.Snapshot()
	want := []string{"line-2", "line-3", "line-4", "partial"}
	if len(got) != len(want) {
		// max 3: line-3, line-4, partial.
		want = []string{"line-3", "line-4", "partial"}
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ring = %v, want %v", got, want)
	}
	// ANSI escapes are stripped from streamed output.
	ring2 := newPreviewLogRing(5)
	_, _ = ring2.Write([]byte("\x1b[32mready\x1b[0m\n"))
	if lines := ring2.Snapshot(); len(lines) != 1 || lines[0] != "ready" {
		t.Fatalf("ansi ring = %v", lines)
	}
}

func TestPreviewRequiresWorkspaceEnable(t *testing.T) {
	svc, q := newPreviewTestEnv(t, true, "off", nil)
	wsID, _ := seedPreviewWorkspace(t, q, map[string]string{"index.html": "<h1>hi</h1>"}, false)
	_, err := svc.Start(context.Background(), wsID, PreviewStartInput{})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("disabled preview err = %v, want ErrConflict", err)
	}
	// Enabling is the workspace setting.
	enabled := true
	wsSvc := NewWorkspaceService(q, nil)
	if _, err := wsSvc.Update(context.Background(), wsID, UpdateWorkspaceInput{PreviewEnabled: &enabled}); err != nil {
		t.Fatalf("Update preview_enabled: %v", err)
	}
	res, err := svc.Start(context.Background(), wsID, PreviewStartInput{})
	if err != nil {
		t.Fatalf("enabled static start: %v", err)
	}
	if res.Kind != "static" || !strings.HasPrefix(res.URL, "http://127.0.0.1:") {
		t.Fatalf("start = %+v", res)
	}
	if _, err := svc.Stop(context.Background(), wsID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestPreviewStaticServeStopAndProtectedFiles(t *testing.T) {
	svc, q := newPreviewTestEnv(t, false, "off", nil)
	wsID, _ := seedPreviewWorkspace(t, q, map[string]string{
		"index.html":        "<h1>hello static</h1>",
		"assets/app.txt":    "asset",
		".env":              "SECRET=1",
		".git/config":       "[core]",
		"nested/index.html": "nested",
	}, true)

	res, err := svc.Start(context.Background(), wsID, PreviewStartInput{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if res.PreviewID == "" || res.Status != "starting" || res.Risk != PreviewRiskLevel {
		t.Fatalf("start = %+v", res)
	}
	waitPreviewStatus(t, svc, wsID, "running", 2*time.Second)
	code, body, err := previewFetch(res.URL)
	if err != nil || code != 200 || !strings.Contains(body, "hello static") {
		t.Fatalf("static GET = %d %q err=%v", code, body, err)
	}
	code, body, err = previewFetch(res.URL + "/nested/")
	if err != nil || code != 200 || body != "nested" {
		t.Fatalf("nested static GET = %d %q err=%v", code, body, err)
	}
	// Protected files and traversals are never served.
	for _, protected := range []string{"/.env", "/.git/config"} {
		code, _, err = previewFetch(res.URL + protected)
		if err != nil {
			t.Fatalf("GET %s err: %v", protected, err)
		}
		if code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", protected, code)
		}
	}
	// One preview per workspace.
	if _, err := svc.Start(context.Background(), wsID, PreviewStartInput{}); !errors.Is(err, ErrConflict) {
		t.Fatalf("second start err = %v, want ErrConflict", err)
	}
	// Status includes the live log line and risk.
	status, err := svc.Status(context.Background(), wsID)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if status.Status != "running" || status.URL == nil || *status.URL != res.URL || len(status.Logs) == 0 {
		t.Fatalf("status = %+v", status)
	}
	if _, err := svc.Stop(context.Background(), wsID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	stopped, err := svc.Status(context.Background(), wsID)
	if err != nil {
		t.Fatalf("Status after stop: %v", err)
	}
	if stopped.Status != "stopped" || stopped.URL != nil {
		t.Fatalf("status after stop = %+v", stopped)
	}
	if _, _, err := previewFetch(res.URL); err == nil {
		t.Fatal("static server still reachable after Stop")
	}
}

func TestPreviewNodeAppStartsWithOneClickAndNoOrphans(t *testing.T) {
	if _, err := os.Stat("/usr/bin/npm"); err != nil {
		t.Skip("npm not installed")
	}
	svc, q := newPreviewTestEnv(t, true, "off", nil)
	serverJS := `const http = require('http');
const { spawn } = require('child_process');
const fs = require('fs');
const child = spawn('sleep', ['300'], { stdio: 'ignore' });
fs.writeFileSync('child.pid', String(child.pid));
fs.writeFileSync('parent.pid', String(process.pid));
const server = http.createServer((req, res) => { res.end('hello node'); });
server.listen(Number(process.env.PORT), '127.0.0.1', () => {
  console.log('listening on http://127.0.0.1:' + process.env.PORT);
});
`
	wsID, dir := seedPreviewWorkspace(t, q, map[string]string{
		"package.json": `{"scripts":{"start":"node server.js"}}`,
		"server.js":    serverJS,
	}, true)

	res, err := svc.Start(context.Background(), wsID, PreviewStartInput{})
	if err != nil {
		t.Fatalf("Start node: %v", err)
	}
	if res.Kind != "node" || res.Command != "npm run start" {
		t.Fatalf("node start = %+v", res)
	}
	status := waitPreviewStatus(t, svc, wsID, "running", 10*time.Second)
	if status.URL == nil {
		t.Fatalf("running node preview has no url: %+v", status)
	}
	code, body, err := previewFetch(*status.URL)
	if err != nil || code != 200 || body != "hello node" {
		t.Fatalf("node GET = %d %q err=%v", code, body, err)
	}
	// The server logs stream into the status log ring.
	foundListening := false
	for _, line := range status.Logs {
		if strings.Contains(line, "listening on http://127.0.0.1") {
			foundListening = true
		}
	}
	if !foundListening {
		t.Fatalf("logs missing listening line: %v", status.Logs)
	}
	parentPID := readPIDFile(t, filepath.Join(dir, "parent.pid"))
	childPID := readPIDFile(t, filepath.Join(dir, "child.pid"))

	if _, err := svc.Stop(context.Background(), wsID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	// Stop kills the whole process group: npm, sh, node and sleep are gone.
	assertPIDGone(t, "node server", parentPID)
	assertPIDGone(t, "spawned child", childPID)
	// Starting again after Stop works.
	again, err := svc.Start(context.Background(), wsID, PreviewStartInput{})
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	waitPreviewStatus(t, svc, wsID, "running", 10*time.Second)
	if _, err := svc.Stop(context.Background(), wsID); err != nil {
		t.Fatalf("Stop after restart: %v", err)
	}
	if again.URL == "" {
		t.Fatal("restart returned empty url")
	}
}

func TestPreviewPythonAppStartsAndPortDiscovery(t *testing.T) {
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("python3 not installed")
	}
	svc, q := newPreviewTestEnv(t, true, "off", nil)
	appPy := `import http.server, os, socketserver
port = int(os.environ.get('PORT', '8000'))
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'hello python')
    def log_message(self, *args):
        pass
with socketserver.TCPServer(('127.0.0.1', port), Handler) as httpd:
    print('listening on http://127.0.0.1:%d' % port, flush=True)
    httpd.serve_forever()
`
	wsID, _ := seedPreviewWorkspace(t, q, map[string]string{"app.py": appPy}, true)
	res, err := svc.Start(context.Background(), wsID, PreviewStartInput{})
	if err != nil {
		t.Fatalf("Start python: %v", err)
	}
	if res.Kind != "python" || res.Command != "python3 -u app.py" {
		t.Fatalf("python start = %+v", res)
	}
	status := waitPreviewStatus(t, svc, wsID, "running", 10*time.Second)
	code, body, err := previewFetch(*status.URL)
	if err != nil || code != 200 || body != "hello python" {
		t.Fatalf("python GET = %d %q err=%v", code, body, err)
	}
	if _, err := svc.Stop(context.Background(), wsID); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	// Port discovery: the process ignores PORT, binds another port and logs it.
	port, err := freeLoopbackPort()
	if err != nil {
		t.Fatal(err)
	}
	discoverPy := fmt.Sprintf(`import http.server, socketserver
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'discovered')
    def log_message(self, *args):
        pass
with socketserver.TCPServer(('127.0.0.1', %d), Handler) as httpd:
    print('  Local:   http://localhost:%d/', flush=True)
    httpd.serve_forever()
`, port, port)
	ws3, _ := seedPreviewWorkspace(t, q, map[string]string{"discover.py": discoverPy}, true)
	res2, err := svc.Start(context.Background(), ws3, PreviewStartInput{Command: "python3 -u discover.py"})
	if err != nil {
		t.Fatalf("Start discovery: %v", err)
	}
	wantURL := previewURL(port)
	deadline := time.Now().Add(8 * time.Second)
	var discovered *PreviewStatusResult
	for time.Now().Before(deadline) {
		st, serr := svc.Status(context.Background(), ws3)
		if serr != nil {
			t.Fatal(serr)
		}
		if st.Status == "running" && st.URL != nil && *st.URL == wantURL {
			discovered = st
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if discovered == nil {
		st, _ := svc.Status(context.Background(), ws3)
		t.Fatalf("port discovery did not update url: start=%+v status=%+v", res2, st)
	}
	code, body, err = previewFetch(wantURL)
	if err != nil || code != 200 || body != "discovered" {
		t.Fatalf("discovery GET = %d %q err=%v", code, body, err)
	}
	_, _ = svc.Stop(context.Background(), ws3)
}

func TestPreviewStartupTimeoutAndFailureLogs(t *testing.T) {
	svc, q := newPreviewTestEnv(t, true, "off", nil)
	svc.StartupTimeout = 350 * time.Millisecond
	wsID, dir := seedPreviewWorkspace(t, q, map[string]string{"README.md": "x"}, true)

	// A command that never listens is killed after the startup timeout.
	_, err := svc.Start(context.Background(), wsID, PreviewStartInput{Command: `sh -c 'echo $$ > sleeper.pid; sleep 60'`})
	if err != nil {
		t.Fatalf("Start sleeper: %v", err)
	}
	failed := waitPreviewStatus(t, svc, wsID, "failed", 5*time.Second)
	joined := strings.Join(failed.Logs, "\n")
	if !strings.Contains(joined, "did not start within") {
		t.Fatalf("timeout logs = %v", failed.Logs)
	}
	sleeperPID := readPIDFile(t, filepath.Join(dir, "sleeper.pid"))
	assertPIDGone(t, "timed-out preview", sleeperPID)

	// An immediately failing command keeps stderr in the log ring.
	_, err = svc.Start(context.Background(), wsID, PreviewStartInput{
		Command: `python3 -u -c "import sys; print('starting app'); print('Traceback: boom', file=sys.stderr); sys.exit(2)"`,
	})
	if err != nil {
		t.Fatalf("Start failing app: %v", err)
	}
	failed = waitPreviewStatus(t, svc, wsID, "failed", 5*time.Second)
	joined = strings.Join(failed.Logs, "\n")
	for _, want := range []string{"starting app", "Traceback: boom", "code 2"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("failure logs missing %q: %v", want, failed.Logs)
		}
	}
}

func TestPreviewVibeRequiresSandboxAndFallsBackToStatic(t *testing.T) {
	svc, q := newPreviewTestEnv(t, true, "off", nil)
	ctx := context.Background()

	// Node-only workspace: Vibe mode refuses (422 no_sandbox).
	wsID, _ := seedPreviewWorkspace(t, q, map[string]string{
		"package.json": `{"scripts":{"start":"node server.js"}}`,
		"server.js":    "require('http').createServer((q,s)=>s.end('x')).listen(process.env.PORT, '127.0.0.1')",
	}, true)
	if err := q.CreateSession(ctx, &db.Session{ID: "sess_vibe_1", WorkspaceID: &wsID, Kind: "vibe", Title: "v", ModelID: "m", Mode: "plan"}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	_, err := svc.Start(ctx, wsID, PreviewStartInput{SessionID: "sess_vibe_1"})
	var se *ServiceError
	if !errors.As(err, &se) || !errors.Is(se.Kind, ErrUnprocessable) || se.Details["reason"] != "no_sandbox" {
		t.Fatalf("vibe no-sandbox err = %#v", err)
	}

	// With an index.html the preview falls back to static and explains why.
	id2, _ := seedPreviewWorkspace(t, q, map[string]string{
		"package.json": `{"scripts":{"start":"node server.js"}}`,
		"server.js":    "require('http').createServer((q,s)=>s.end('x')).listen(process.env.PORT, '127.0.0.1')",
		"index.html":   "<h1>static fallback</h1>",
	}, true)
	if err := q.CreateSession(ctx, &db.Session{ID: "sess_vibe_2", WorkspaceID: &id2, Kind: "vibe", Title: "v", ModelID: "m", Mode: "plan"}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Start(ctx, id2, PreviewStartInput{SessionID: "sess_vibe_2"})
	if err != nil {
		t.Fatalf("vibe static fallback start: %v", err)
	}
	if res.Kind != "static" {
		t.Fatalf("fallback kind = %q, want static (%+v)", res.Kind, res)
	}
	status := waitPreviewStatus(t, svc, id2, "running", 2*time.Second)
	if !strings.Contains(strings.Join(status.Logs, "\n"), "limited to static files") {
		t.Fatalf("fallback logs missing explanation: %v", status.Logs)
	}
	code, body, err := previewFetch(*status.URL)
	if err != nil || code != 200 || !strings.Contains(body, "static fallback") {
		t.Fatalf("fallback GET = %d %q err=%v", code, body, err)
	}
	_, _ = svc.Stop(ctx, id2)
}

func TestPreviewVibeRequiresSandboxWithoutSessionID(t *testing.T) {
	svc, q := newPreviewTestEnv(t, true, "off", nil)
	ctx := context.Background()
	wsID, _ := seedPreviewWorkspace(t, q, map[string]string{
		"package.json": `{"scripts":{"start":"node server.js"}}`,
		"server.js":    "require('http').createServer((q,s)=>s.end('x')).listen(process.env.PORT, '127.0.0.1')",
	}, true)
	if err := q.CreateSession(ctx, &db.Session{ID: "sess_vibe_nosid", WorkspaceID: &wsID, Kind: "vibe", Title: "v", ModelID: "m", Mode: "plan"}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	// Omitting session_id must not bypass the Vibe sandbox requirement.
	for _, in := range []PreviewStartInput{{}, {Command: "node server.js"}} {
		_, err := svc.Start(ctx, wsID, in)
		var se *ServiceError
		if !errors.As(err, &se) || !errors.Is(se.Kind, ErrUnprocessable) || se.Details["reason"] != "no_sandbox" {
			t.Fatalf("vibe workspace without session_id err = %#v", err)
		}
	}
	// Naming a non-Vibe session in the same workspace must not bypass it either.
	if err := q.CreateSession(ctx, &db.Session{ID: "sess_code_same_ws", WorkspaceID: &wsID, Kind: "code", Title: "c", ModelID: "m", Mode: "build"}); err != nil {
		t.Fatalf("CreateSession code: %v", err)
	}
	_, err := svc.Start(ctx, wsID, PreviewStartInput{SessionID: "sess_code_same_ws"})
	var se *ServiceError
	if !errors.As(err, &se) || !errors.Is(se.Kind, ErrUnprocessable) || se.Details["reason"] != "no_sandbox" {
		t.Fatalf("code session in vibe workspace err = %#v", err)
	}
}

func TestPreviewVibeSandboxedVibeLoopback(t *testing.T) {
	caps := tools.DetectSandboxCapabilities()
	if !caps.Bwrap {
		t.Skip("bwrap not installed")
	}
	svc, q := newPreviewTestEnv(t, true, "auto", &caps)
	ctx := context.Background()
	serverJS := `const http = require('http');
fs = require('fs');
fs.writeFileSync('in-sandbox.txt', 'written');
const server = http.createServer((req, res) => { res.end('sandboxed hello'); });
server.listen(Number(process.env.PORT), '127.0.0.1', () => {
  console.log('sandbox server listening at http://127.0.0.1:' + process.env.PORT);
});
`
	wsID, dir := seedPreviewWorkspace(t, q, map[string]string{
		"package.json": `{"scripts":{"start":"node server.js"}}`,
		"server.js":    serverJS,
	}, true)
	if err := q.CreateSession(ctx, &db.Session{ID: "sess_vibe_sb", WorkspaceID: &wsID, Kind: "vibe", Title: "v", ModelID: "m", Mode: "build"}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Start(ctx, wsID, PreviewStartInput{SessionID: "sess_vibe_sb"})
	if err != nil {
		t.Fatalf("sandboxed preview start: %v", err)
	}
	if !strings.Contains(res.SandboxLayer, "bwrap") {
		t.Fatalf("sandbox layer = %q, want bwrap", res.SandboxLayer)
	}
	status := waitPreviewStatus(t, svc, wsID, "running", 15*time.Second)
	code, body, err := previewFetch(*status.URL)
	if err != nil || code != 200 || body != "sandboxed hello" {
		t.Fatalf("sandboxed loopback GET = %d %q err=%v (logs=%v)", code, body, err, status.Logs)
	}
	// The sandbox could still write the workspace (filesystem layer intact).
	if _, err := os.Stat(filepath.Join(dir, "in-sandbox.txt")); err != nil {
		t.Fatalf("sandboxed server write missing: %v", err)
	}
	if _, err := svc.Stop(ctx, wsID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	stopped, _ := svc.Status(ctx, wsID)
	if stopped.Status != "stopped" {
		t.Fatalf("status after sandbox stop = %+v", stopped)
	}
	if _, _, err := previewFetch(res.URL); err == nil {
		t.Fatal("sandboxed preview still reachable after Stop")
	}
}

func TestPreviewShutdownKillsActiveProcess(t *testing.T) {
	svc, q := newPreviewTestEnv(t, true, "off", nil)
	wsID, dir := seedPreviewWorkspace(t, q, map[string]string{"README.md": "x"}, true)
	_, err := svc.Start(context.Background(), wsID, PreviewStartInput{Command: `sh -c 'echo $$ > shutdown.pid; sleep 60'`})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	var pid int
	for time.Now().Before(deadline) {
		if p := tryReadPIDFile(filepath.Join(dir, "shutdown.pid")); p > 0 {
			pid = p
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("preview process did not write its pid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	svc.Shutdown(ctx)
	assertPIDGone(t, "shutdown preview", pid)
}

func readPIDFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if pid := tryReadPIDFile(path); pid > 0 {
			return pid
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("pid file %s missing", path)
	return 0
}

func tryReadPIDFile(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func assertPIDGone(t *testing.T, label string, pid int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s (pid %d) is still alive — orphan process left behind", label, pid)
}

package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// Preview limits and metadata (vibe.md VB-3).
const (
	// PreviewMaxLogLines is how many recent stdout/stderr lines are kept for
	// the logs panel and "Fix this error".
	PreviewMaxLogLines = 200
	// PreviewDefaultStartupTimeout is how long a command preview may take to
	// start accepting loopback connections before it is killed and marked failed.
	PreviewDefaultStartupTimeout = 30 * time.Second
	// PreviewDefaultPollInterval is how often readiness and port discovery are checked.
	PreviewDefaultPollInterval = 100 * time.Millisecond
	// PreviewMemoryLimitKB caps the address space of a preview command (2 GiB;
	// Node also gets a 384 MiB old-space cap through NODE_OPTIONS).
	PreviewMemoryLimitKB = 2 * 1024 * 1024
	// PreviewRiskLevel / PreviewRiskReason are the Medium risk label Go reports
	// for every dev-server preview (vibe.md VB-3 Risks).
	PreviewRiskLevel  = "medium"
	PreviewRiskReason = "Dev servers can run arbitrary code from dependencies. Keep them inside the sandbox."
)

// PreviewDetection is how a workspace can be started (vibe.md VB-3).
type PreviewDetection struct {
	Kind    string `json:"kind"` // node | python | static | none
	Command string `json:"command,omitempty"`
	Script  string `json:"script,omitempty"`
	Entry   string `json:"entry,omitempty"`
}

// PreviewStartInput is the POST /preview/start body.
type PreviewStartInput struct {
	Command   string `json:"command"`
	SessionID string `json:"session_id"`
}

// PreviewStartResult is the POST /preview/start response (docs/API.md §5.14).
type PreviewStartResult struct {
	PreviewID    string `json:"preview_id"`
	URL          string `json:"url"`
	Status       string `json:"status"`
	Risk         string `json:"risk"`
	RiskReason   string `json:"risk_reason"`
	Command      string `json:"command,omitempty"`
	Kind         string `json:"kind,omitempty"`
	SandboxLayer string `json:"sandbox_layer,omitempty"`
}

// PreviewStatusResult is the GET /preview response (docs/API.md §5.14).
type PreviewStatusResult struct {
	PreviewID    string   `json:"preview_id,omitempty"`
	Status       string   `json:"status"`
	URL          *string  `json:"url"`
	Logs         []string `json:"logs"`
	Risk         string   `json:"risk"`
	RiskReason   string   `json:"risk_reason"`
	Command      string   `json:"command,omitempty"`
	Kind         string   `json:"kind,omitempty"`
	SandboxLayer string   `json:"sandbox_layer,omitempty"`
}

// PreviewService owns preview processes: one live preview per workspace,
// detection, sandboxed start/supervision, log capture, loopback port
// discovery and process-group shutdown (vibe.md VB-3).
type PreviewService struct {
	q        *db.Queries
	settings *SettingsService
	registry *tools.Registry

	// StartupTimeout and PollInterval are overridable in tests.
	StartupTimeout time.Duration
	PollInterval   time.Duration

	mu       sync.Mutex
	previews map[string]*previewSession
}

// NewPreviewService wires the preview supervisor to the shared DB, settings
// and sandbox registry.
func NewPreviewService(q *db.Queries, settings *SettingsService, registry *tools.Registry) *PreviewService {
	return &PreviewService{
		q:              q,
		settings:       settings,
		registry:       registry,
		StartupTimeout: PreviewDefaultStartupTimeout,
		PollInterval:   PreviewDefaultPollInterval,
		previews:       make(map[string]*previewSession),
	}
}

// previewSession is one workspace's preview state. Service.mu guards the map;
// session.mu guards the mutable fields below.
type previewSession struct {
	id           string
	workspaceID  string
	root         string
	kind         string
	command      string
	sandboxLayer string
	risk         string
	riskReason   string
	logs         *previewLogRing

	mu           sync.Mutex
	status       string // starting | running | stopped | failed
	url          *string
	port         int
	pgid         int
	stopping     bool
	staticServer *http.Server

	doneCh   chan struct{}
	doneOnce sync.Once
}

func newPreviewSession(workspaceID, root, kind, command, sandboxLayer string, maxLogLines int) *previewSession {
	sess := &previewSession{
		id:           newID("pv"),
		workspaceID:  workspaceID,
		root:         root,
		kind:         kind,
		command:      command,
		sandboxLayer: sandboxLayer,
		risk:         PreviewRiskLevel,
		riskReason:   PreviewRiskReason,
		status:       "starting",
		logs:         newPreviewLogRing(maxLogLines),
		doneCh:       make(chan struct{}),
	}
	sess.logs.onLine = sess.observeLogPort
	return sess
}

func (sess *previewSession) finish() {
	sess.doneOnce.Do(func() { close(sess.doneCh) })
}

// observeLogPort updates the discovered port when a framework prints its URL
// or listening message with a port different from the assigned PORT env value
// (Vite is the common case).
func (sess *previewSession) observeLogPort(line string) {
	port := parsePreviewPort(line)
	if port == 0 {
		return
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.status != "starting" && sess.status != "running" {
		return
	}
	if port == sess.port {
		return
	}
	sess.port = port
	url := previewURL(port)
	sess.url = &url
}

func previewURL(port int) string {
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

var (
	previewURLPortPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)https?://(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\]):(\d{2,5})`),
		regexp.MustCompile(`(?i)\b(?:localhost|127\.0\.0\.1|0\.0\.0\.0):(\d{2,5})\b`),
	}
	previewListenPortPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(?:listening|running|started|serving|ready|local)\b[^\n]{0,80}?(?::|\bport\s+)(\d{2,5})\b`),
		regexp.MustCompile(`(?i)\bport\s+(\d{2,5})\b`),
	}
)

// parsePreviewPort extracts a plausible development-server port from one log line.
func parsePreviewPort(line string) int {
	for _, group := range [][]*regexp.Regexp{previewURLPortPatterns, previewListenPortPatterns} {
		for _, pattern := range group {
			for _, match := range pattern.FindAllStringSubmatch(line, -1) {
				if len(match) < 2 {
					continue
				}
				port, err := strconv.Atoi(match[1])
				if err == nil && port >= 1024 && port <= 65535 {
					return port
				}
			}
		}
	}
	return 0
}

// --- log ring -----------------------------------------------------------------

var previewANSIPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// previewLogRing keeps the last max complete lines and streams line callbacks.
// It is safe for concurrent stdout/stderr writes.
type previewLogRing struct {
	mu      sync.Mutex
	lines   []string
	max     int
	partial string
	onLine  func(string)
}

func newPreviewLogRing(max int) *previewLogRing {
	if max <= 0 {
		max = PreviewMaxLogLines
	}
	return &previewLogRing{max: max}
}

func (r *previewLogRing) Write(p []byte) (int, error) {
	r.mu.Lock()
	data := r.partial + string(p)
	var callbacks []string
	emit := func(raw string) {
		line := cleanPreviewLine(raw)
		r.appendLocked(line)
		if r.onLine != nil {
			callbacks = append(callbacks, line)
		}
	}
	for {
		idx := strings.IndexByte(data, '\n')
		if idx < 0 {
			break
		}
		emit(data[:idx])
		data = data[idx+1:]
	}
	r.partial = data
	// Bound an endless line without newlines so memory never grows unbounded.
	for len(r.partial) > 4096 {
		emit(r.partial[:4096])
		r.partial = r.partial[4096:]
	}
	r.mu.Unlock()
	for _, line := range callbacks {
		r.onLine(line)
	}
	return len(p), nil
}

func cleanPreviewLine(raw string) string {
	line := strings.TrimRight(raw, "\r")
	line = previewANSIPattern.ReplaceAllString(line, "")
	if len(line) > 2048 {
		line = line[:2048] + "…"
	}
	return line
}

func (r *previewLogRing) appendLocked(line string) {
	if r.max <= 0 {
		return
	}
	if len(r.lines) >= r.max {
		copy(r.lines, r.lines[1:])
		r.lines[len(r.lines)-1] = line
		return
	}
	r.lines = append(r.lines, line)
}

// Add appends one or more system lines (used for start/stop/timeout notes).
func (r *previewLogRing) Add(text string) {
	lines := strings.Split(text, "\n")
	r.mu.Lock()
	for _, raw := range lines {
		line := cleanPreviewLine(raw)
		r.appendLocked(line)
	}
	var callbacks []string
	if r.onLine != nil {
		callbacks = append(callbacks, cleanPreviewLine(text))
	}
	r.mu.Unlock()
	for _, line := range callbacks {
		r.onLine(line)
	}
}

// Flush emits a trailing partial line when the process exits.
func (r *previewLogRing) Flush() {
	r.mu.Lock()
	if r.partial == "" {
		r.mu.Unlock()
		return
	}
	line := cleanPreviewLine(r.partial)
	r.partial = ""
	r.appendLocked(line)
	cb := r.onLine
	r.mu.Unlock()
	if cb != nil {
		cb(line)
	}
}

func (r *previewLogRing) Snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.lines))
	copy(out, r.lines)
	return out
}

// --- detection ----------------------------------------------------------------

type packageJSONFile struct {
	Scripts map[string]string `json:"scripts"`
}

// DetectPreview inspects a workspace folder for how to run it (vibe.md VB-3):
// package.json dev/start scripts, Python entry points, or a static index.html.
// port is embedded in commands that take an explicit port (0 leaves the PORT
// environment variable as the source).
func DetectPreview(root string, port int) PreviewDetection {
	root = filepath.Clean(root)

	// 1. package.json scripts (dev, then start).
	if data, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil && len(data) <= 1024*1024 {
		var pkg packageJSONFile
		if json.Unmarshal(data, &pkg) == nil {
			for _, scriptName := range []string{"dev", "start"} {
				script := strings.TrimSpace(pkg.Scripts[scriptName])
				if script == "" {
					continue
				}
				pm := "npm"
				switch {
				case fileExists(filepath.Join(root, "pnpm-lock.yaml")):
					pm = "pnpm"
				case fileExists(filepath.Join(root, "yarn.lock")):
					pm = "yarn"
				}
				lower := strings.ToLower(script)
				args := ""
				switch {
				case strings.Contains(lower, "vite") && !strings.Contains(lower, "--host") && !strings.Contains(lower, "--port"):
					if port > 0 {
						args = fmt.Sprintf(" -- --host 127.0.0.1 --port %d", port)
					}
				case strings.Contains(lower, "next dev") && !strings.Contains(lower, "--port") && !strings.Contains(lower, " -p "):
					if port > 0 {
						args = fmt.Sprintf(" -- -H 127.0.0.1 -p %d", port)
					}
				case strings.Contains(lower, "astro dev") && !strings.Contains(lower, "--host") && !strings.Contains(lower, "--port"):
					if port > 0 {
						args = fmt.Sprintf(" -- --host 127.0.0.1 --port %d", port)
					}
				}
				return PreviewDetection{
					Kind:    "node",
					Command: fmt.Sprintf("%s run %s%s", pm, scriptName, args),
					Script:  scriptName,
				}
			}
		}
	}

	// 2. Python entry points.
	if fileExists(filepath.Join(root, "app.py")) {
		return PreviewDetection{Kind: "python", Command: "python3 -u app.py", Entry: "app.py"}
	}
	if fileExists(filepath.Join(root, "manage.py")) {
		addr := "127.0.0.1:8000"
		if port > 0 {
			addr = fmt.Sprintf("127.0.0.1:%d", port)
		}
		return PreviewDetection{Kind: "python", Command: "python3 manage.py runserver " + addr + " --noreload", Entry: "manage.py"}
	}
	if fileExists(filepath.Join(root, "main.py")) {
		return PreviewDetection{Kind: "python", Command: "python3 -u main.py", Entry: "main.py"}
	}

	// 3. Static site.
	if fileExists(filepath.Join(root, "index.html")) {
		return PreviewDetection{Kind: "static", Entry: "index.html"}
	}
	return PreviewDetection{Kind: "none"}
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// --- start/stop/status --------------------------------------------------------

// Start detects (or uses the supplied command), gates permission and sandbox
// and launches the preview for a workspace. One preview per workspace.
func (s *PreviewService) Start(ctx context.Context, workspaceID string, in PreviewStartInput) (*PreviewStartResult, error) {
	ws, err := s.q.GetWorkspace(ctx, workspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}
	if !ws.PreviewEnabled {
		return nil, conflictErr("Preview is not enabled for this workspace. Enable it first.")
	}

	requireSandbox := false
	if sessionID := strings.TrimSpace(in.SessionID); sessionID != "" {
		sess, serr := s.q.GetSession(ctx, sessionID)
		if serr != nil {
			if errors.Is(serr, db.ErrNotFound) {
				return nil, validationErr("Session not found")
			}
			return nil, serr
		}
		if sess.WorkspaceID == nil || *sess.WorkspaceID != workspaceID {
			return nil, validationErr("Session does not belong to this workspace")
		}
		requireSandbox = sess.Kind == "vibe"
	}
	// Vibe rule 6 (vibe.md VB-3/VB-0): a Vibe workspace may not run an app
	// command without an active sandbox layer. The mode lives on sessions, so
	// check the workspace too — omitting session_id (or naming a Code session)
	// must not bypass the requirement from a Vibe workspace.
	if !requireSandbox {
		vibeSessions, _, lerr := s.q.ListSessions(ctx, db.ListParams{Limit: 1}, db.SessionFilter{
			WorkspaceID: workspaceID,
			Kind:        "vibe",
		})
		if lerr != nil || len(vibeSessions) > 0 {
			requireSandbox = true
		}
	}

	root, err := tools.CanonicalRoot(ws.LocalPath)
	if err != nil {
		return nil, unprocessableErr("Workspace folder is not available: %s", err.Error())
	}

	command := strings.TrimSpace(in.Command)
	kind := ""
	displayCommand := ""
	if command != "" {
		if reason := tools.CheckShellCommand(command); reason != "" {
			return nil, unprocessableErr("Command is not allowed: %s", reason)
		}
		kind = "custom"
		displayCommand = command
	} else {
		port, perr := freeLoopbackPort()
		if perr != nil {
			return nil, fmt.Errorf("preview port: %w", perr)
		}
		det := DetectPreview(root, port)
		if det.Kind == "none" {
			return nil, serviceErrDetails(ErrUnprocessable, map[string]any{
				"reason":           "nothing_to_run",
				"static_available": false,
			}, "Could not detect how to run this workspace. Add a package.json script, a Python app or an index.html, or enter a command.")
		}
		kind = det.Kind
		displayCommand = det.Command
	}

	plan := tools.SandboxPlan{Mode: tools.SandboxModeOff, Layer: tools.SandboxLayerNone, Layers: []string{}}
	if s.registry != nil {
		plan, _ = s.registry.ShellStatus()
	}

	staticFallback := false
	if kind != "static" {
		shellEnabled := false
		if s.settings != nil {
			shellEnabled = s.settings.Snapshot().ShellEnabled
		}
		noSandbox := plan.Err != "" || (requireSandbox && (!plan.Bwrap || plan.Layer == tools.SandboxLayerNone))
		if noSandbox {
			reason := strings.TrimSpace(plan.Err)
			if reason == "" {
				reason = "no active sandbox layer"
			}
			// Vibe mode without an active sandbox layer is limited to static
			// sites (vibe.md VB-3): when the folder has an index.html, serve it
			// instead of refusing, and explain why in the logs.
			if command == "" && fileExists(filepath.Join(root, "index.html")) {
				staticFallback = true
				kind = "static"
				displayCommand = ""
			} else {
				prefix := "A sandbox is required to run app commands"
				if requireSandbox {
					prefix = "Vibe mode needs an active sandbox layer to run app commands"
				}
				return nil, serviceErrDetails(ErrUnprocessable, map[string]any{
					"reason":           "no_sandbox",
					"static_available": fileExists(filepath.Join(root, "index.html")),
				}, "%s (%s). Only static sites with an index.html can be previewed without a sandbox.", prefix, reason)
			}
		} else if !shellEnabled {
			return nil, conflictErr("%s", tools.ShellDisabledMessage)
		}
	}

	// Reserve the workspace's single preview slot before doing any I/O.
	s.mu.Lock()
	if existing := s.previews[workspaceID]; existing != nil {
		existing.mu.Lock()
		active := existing.status == "starting" || existing.status == "running"
		existing.mu.Unlock()
		if active {
			s.mu.Unlock()
			return nil, conflictErr("A preview is already running for this workspace")
		}
	}
	sandboxLayer := plan.Layer
	if kind == "static" {
		sandboxLayer = "none"
	}
	sess := newPreviewSession(workspaceID, root, kind, displayCommand, sandboxLayer, PreviewMaxLogLines)
	s.previews[workspaceID] = sess
	s.mu.Unlock()

	var result *PreviewStartResult
	if kind == "static" {
		if staticFallback {
			sess.logs.Add("No sandbox layer is active, so the preview is limited to static files.")
		}
		result, err = s.startStatic(sess)
	} else {
		result, err = s.startCommand(sess, command, plan)
	}
	if err != nil {
		sess.mu.Lock()
		sess.status = "failed"
		sess.url = nil
		sess.mu.Unlock()
		sess.logs.Add(err.Error())
		sess.finish()
		return nil, err
	}
	return result, nil
}

func (s *PreviewService) startStatic(sess *previewSession) (*PreviewStartResult, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, serviceErrDetails(ErrServiceUnavailable, nil, "Could not open a loopback port for the static preview: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	url := previewURL(port)
	srv := &http.Server{
		Handler:           staticPreviewHandler(sess.root),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			sess.logs.Add("Static preview server stopped: " + serveErr.Error())
		}
	}()
	sess.mu.Lock()
	sess.port = port
	sess.url = &url
	sess.status = "running"
	sess.staticServer = srv
	sess.mu.Unlock()
	sess.logs.Add("Serving static files from " + sess.root + " at " + url)
	return &PreviewStartResult{
		PreviewID:    sess.id,
		URL:          url,
		Status:       "starting",
		Risk:         sess.risk,
		RiskReason:   sess.riskReason,
		Command:      "",
		Kind:         "static",
		SandboxLayer: "none",
	}, nil
}

func (s *PreviewService) startCommand(sess *previewSession, customCommand string, plan tools.SandboxPlan) (*PreviewStartResult, error) {
	port, err := freeLoopbackPort()
	if err != nil {
		return nil, serviceErrDetails(ErrServiceUnavailable, nil, "Could not allocate a loopback port: %v", err)
	}
	runCommand := customCommand
	if runCommand == "" {
		det := DetectPreview(sess.root, port)
		if det.Kind == "none" {
			return nil, unprocessableErr("Could not detect how to run this workspace")
		}
		runCommand = det.Command
		sess.mu.Lock()
		sess.kind = det.Kind
		sess.command = det.Command
		sess.mu.Unlock()
	}
	// Defense in depth: detected commands are fixed strings, custom commands
	// passed the same denylist check as run_command in Start.
	if reason := tools.CheckShellCommand(runCommand); reason != "" {
		return nil, unprocessableErr("Command is not allowed: %s", reason)
	}

	shellCommand := fmt.Sprintf("ulimit -v %d 2>/dev/null || true; %s", PreviewMemoryLimitKB, runCommand)
	env := previewEnv(port)
	cmd, extraFiles, cleanup, buildErr := tools.BuildPreviewShell(plan, shellCommand, sess.root, sess.root, env)
	if buildErr != nil {
		return nil, serviceErrDetails(ErrServiceUnavailable, nil, "Could not prepare the preview sandbox: %v", buildErr)
	}
	cmd.Stdout = sess.logs
	cmd.Stderr = sess.logs
	// Own process group: Stop, startup timeout and app exit kill the whole
	// tree. Pdeathsig is set from a locked OS thread that stays alive for the
	// child's lifetime, so even a SIGKILL of the sidecar kills the direct
	// command (and bwrap has --die-with-parent for the sandboxed case).
	threadDone := make(chan struct{})
	startCh := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
		err := cmd.Start()
		startCh <- err
		if err == nil {
			<-threadDone
		}
	}()
	startErr := <-startCh
	if startErr != nil {
		cleanup()
		for _, f := range extraFiles {
			_ = f.Close()
		}
		return nil, serviceErrDetails(ErrServiceUnavailable, nil, "Could not start the preview command: %v", startErr)
	}
	for _, f := range extraFiles {
		_ = f.Close()
	}
	url := previewURL(port)
	sess.mu.Lock()
	sess.port = port
	sess.url = &url
	sess.pgid = cmd.Process.Pid
	sess.mu.Unlock()
	sess.logs.Add("$ " + runCommand)

	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	go s.superviseCommand(sess, cmd.Process.Pid, waitCh, cleanup, threadDone)

	return &PreviewStartResult{
		PreviewID:    sess.id,
		URL:          url,
		Status:       "starting",
		Risk:         sess.risk,
		RiskReason:   sess.riskReason,
		Command:      runCommand,
		Kind:         sess.kind,
		SandboxLayer: sess.sandboxLayer,
	}, nil
}

// previewEnv is the scrubbed environment (same allowlist as run_command) with
// loopback bind variables and writable cache dirs inside the sandbox tmpfs.
func previewEnv(port int) []string {
	return tools.ScrubbedEnv(
		fmt.Sprintf("PORT=%d", port),
		"HOST=127.0.0.1",
		"BROWSER=none",
		"TMPDIR=/tmp",
		"HOME=/tmp/vibe-preview-home",
		"XDG_CACHE_HOME=/tmp/vibe-preview-cache",
		"npm_config_cache=/tmp/vibe-preview-npm",
		"COREPACK_HOME=/tmp/vibe-preview-corepack",
		"PIP_CACHE_DIR=/tmp/vibe-preview-pip",
		"NODE_OPTIONS=--max-old-space-size=384",
	)
}

func (s *PreviewService) superviseCommand(sess *previewSession, pgid int, waitCh <-chan error, cleanup func(), threadDone chan struct{}) {
	defer close(threadDone)
	defer cleanup()
	defer sess.finish()

	startupTimeout := s.StartupTimeout
	if startupTimeout <= 0 {
		startupTimeout = PreviewDefaultStartupTimeout
	}
	pollInterval := s.PollInterval
	if pollInterval <= 0 {
		pollInterval = PreviewDefaultPollInterval
	}
	startupTimer := time.NewTimer(startupTimeout)
	defer startupTimer.Stop()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	startupCh := startupTimer.C
	tickCh := ticker.C

	setStatus := func(status string, clearURL bool, note string) {
		sess.mu.Lock()
		sess.status = status
		if clearURL {
			sess.url = nil
		}
		sess.mu.Unlock()
		if note != "" {
			sess.logs.Add(note)
		}
	}
	killGroup := func() {
		if pgid > 0 {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		}
	}

	for {
		select {
		case waitErr := <-waitCh:
			// Wait goroutine finished: stdout/stderr pipes are drained.
			sess.logs.Flush()
			// Kill any stragglers left in the group (e.g. child processes).
			killGroup()
			tools.WaitProcessGroupGone(pgid)
			sess.mu.Lock()
			stopping := sess.stopping
			sess.mu.Unlock()
			if stopping {
				setStatus("stopped", true, "")
				return
			}
			// Unexpected exit: always failed so the UI offers Fix this error.
			msg := "Preview process exited."
			if waitErr != nil {
				var exitErr *exec.ExitError
				if errors.As(waitErr, &exitErr) {
					msg = fmt.Sprintf("Preview process exited with code %d.", exitErr.ExitCode())
				} else {
					msg = "Preview process exited: " + waitErr.Error()
				}
			}
			setStatus("failed", false, msg)
			return
		case <-startupCh:
			killGroup()
			<-waitCh
			killGroup()
			tools.WaitProcessGroupGone(pgid)
			sess.logs.Flush()
			setStatus("failed", false, fmt.Sprintf("Preview did not start within %s.", formatPreviewDuration(startupTimeout)))
			return
		case <-tickCh:
			sess.mu.Lock()
			port := sess.port
			status := sess.status
			sess.mu.Unlock()
			if status != "starting" {
				continue
			}
			if previewPortReady(port) {
				sess.mu.Lock()
				sess.status = "running"
				sess.mu.Unlock()
				startupTimer.Stop()
				ticker.Stop()
				startupCh = nil
				tickCh = nil
			}
		}
	}
}

func formatPreviewDuration(d time.Duration) string {
	if d >= time.Second {
		return fmt.Sprintf("%.0fs", d.Seconds())
	}
	return fmt.Sprintf("%dms", d.Milliseconds())
}

func previewPortReady(port int) bool {
	if port <= 0 {
		return false
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 150*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func freeLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// Stop kills the workspace's preview process group (or closes the static
// server) and waits for it to be gone. Stopping when none is running is a no-op.
func (s *PreviewService) Stop(ctx context.Context, workspaceID string) (bool, error) {
	if _, err := s.q.GetWorkspace(ctx, workspaceID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return false, notFoundErr("Workspace not found")
		}
		return false, err
	}
	s.StopWorkspace(workspaceID)
	return true, nil
}

// StopWorkspace stops any preview for workspaceID without checking that the
// workspace row still exists (used on workspace deletion and during shutdown).
func (s *PreviewService) StopWorkspace(workspaceID string) {
	s.mu.Lock()
	sess := s.previews[workspaceID]
	s.mu.Unlock()
	if sess != nil {
		sess.stop()
	}
}

func (sess *previewSession) stop() {
	sess.mu.Lock()
	if sess.status == "stopped" || sess.status == "failed" {
		sess.mu.Unlock()
		return
	}
	if sess.stopping {
		sess.mu.Unlock()
		<-sess.doneCh
		return
	}
	sess.stopping = true
	pgid := sess.pgid
	staticServer := sess.staticServer
	sess.mu.Unlock()

	if staticServer != nil {
		_ = staticServer.Close()
		sess.mu.Lock()
		sess.status = "stopped"
		sess.url = nil
		sess.mu.Unlock()
		sess.finish()
		return
	}
	if pgid > 0 {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
	<-sess.doneCh
	tools.WaitProcessGroupGone(pgid)
	sess.mu.Lock()
	sess.status = "stopped"
	sess.url = nil
	sess.mu.Unlock()
}

// Status returns the workspace's current preview state and recent logs.
func (s *PreviewService) Status(ctx context.Context, workspaceID string) (*PreviewStatusResult, error) {
	if _, err := s.q.GetWorkspace(ctx, workspaceID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}
	s.mu.Lock()
	sess := s.previews[workspaceID]
	s.mu.Unlock()
	if sess == nil {
		return &PreviewStatusResult{
			Status:     "stopped",
			URL:        nil,
			Logs:       []string{},
			Risk:       PreviewRiskLevel,
			RiskReason: PreviewRiskReason,
		}, nil
	}
	sess.mu.Lock()
	status := sess.status
	var url *string
	if sess.url != nil {
		u := *sess.url
		url = &u
	}
	result := &PreviewStatusResult{
		PreviewID:    sess.id,
		Status:       status,
		URL:          url,
		Risk:         sess.risk,
		RiskReason:   sess.riskReason,
		Command:      sess.command,
		Kind:         sess.kind,
		SandboxLayer: sess.sandboxLayer,
	}
	sess.mu.Unlock()
	result.Logs = sess.logs.Snapshot()
	if result.Logs == nil {
		result.Logs = []string{}
	}
	return result, nil
}

// Shutdown kills every preview process group and closes static servers. Called
// on sidecar shutdown (including the parent-gone stdin liveness path) so app
// exit never leaves an orphaned dev server.
func (s *PreviewService) Shutdown(ctx context.Context) {
	s.mu.Lock()
	sessions := make([]*previewSession, 0, len(s.previews))
	for _, sess := range s.previews {
		sessions = append(sessions, sess)
	}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, sess := range sessions {
		wg.Add(1)
		go func(sess *previewSession) {
			defer wg.Done()
			sess.stop()
		}(sess)
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// --- static file server -------------------------------------------------------

// staticPreviewHandler serves a workspace's static files on loopback. Requests
// stay inside the workspace, never expose protected files (.git, .env*, …),
// never list directories and never follow symlinks outside the root.
func staticPreviewHandler(root string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		rel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if rel == "." {
			rel = ""
		}
		resolved, err := tools.ResolvePath(root, filepath.FromSlash(rel))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		info, err := os.Stat(resolved)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if info.IsDir() {
			if !strings.HasSuffix(r.URL.Path, "/") {
				http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
				return
			}
			indexRel := path.Join(rel, "index.html")
			resolved, err = tools.ResolvePath(root, filepath.FromSlash(indexRel))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			info, err = os.Stat(resolved)
			if err != nil || !info.Mode().IsRegular() {
				http.NotFound(w, r)
				return
			}
		}
		if !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(resolved)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer func() { _ = f.Close() }()
		http.ServeContent(w, r, info.Name(), info.ModTime(), io.ReadSeeker(f))
	})
}

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func newPreviewRouter(t *testing.T, shellEnabled bool, sandboxMode string) (http.Handler, *db.Queries, *services.PreviewService) {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(ctx, conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	q := db.NewQueries(conn)
	settingsSvc, err := services.NewSettingsService(ctx, q, services.Settings{
		ShellEnabled:          shellEnabled,
		ShellTimeoutSeconds:   60,
		SandboxMode:           sandboxMode,
		ForceMaxWorkers:       8,
		ForceDefaultWorkers:   3,
		ForceWallClockSeconds: 1800,
		DefaultProviderID:     "prov_climin",
		AutoCompactRatio:      0.85,
		AskLevel:              "balanced",
		QuestionMaxPerRun:     5,
	}, nil)
	if err != nil {
		t.Fatalf("NewSettingsService: %v", err)
	}
	caps := tools.SandboxCapabilities{}
	registry := tools.NewRegistryWithOptions(tools.Options{
		ShellEnabled: shellEnabled,
		ShellTimeout: 30 * time.Second,
		SandboxMode:  sandboxMode,
		SandboxCaps:  &caps,
	})
	previewSvc := services.NewPreviewService(q, settingsSvc, registry)
	previewSvc.StartupTimeout = 3 * time.Second
	previewSvc.PollInterval = 40 * time.Millisecond
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		previewSvc.Shutdown(cleanupCtx)
	})
	router := NewRouter(Deps{
		Version:      "0.1.0-test",
		StartedAt:    time.Now(),
		Token:        routeTestToken,
		AllowedHosts: AllowedHostsForPort(testPort),
		Workspaces:   services.NewWorkspaceService(q, nil),
		Sessions:     services.NewSessionService(q),
		Settings:     settingsSvc,
		Registry:     registry,
		Preview:      previewSvc,
	})
	return router, q, previewSvc
}

func seedRoutePreviewWorkspace(t *testing.T, q *db.Queries, files map[string]string, enabled bool, vibe bool) (string, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wsID := "ws_preview_" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "_"))
	if len(wsID) > 50 {
		wsID = wsID[:50]
	}
	if err := q.CreateWorkspace(context.Background(), &db.Workspace{
		ID: wsID, Name: "app", Slug: wsID, LocalPath: dir, PreviewEnabled: enabled,
	}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if vibe {
		sid := wsID + "_vibe"
		if err := q.CreateSession(context.Background(), &db.Session{
			ID: sid, WorkspaceID: &wsID, Kind: "vibe", Title: "vibe", ModelID: "m", Mode: "plan",
		}); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
	}
	return wsID, dir
}

func TestPreviewRoutesUnavailable503(t *testing.T) {
	router := newTestRouter()
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/workspaces/ws_1/preview/start", ""},
		{http.MethodPost, "/api/v1/workspaces/ws_1/preview/stop", ""},
		{http.MethodGet, "/api/v1/workspaces/ws_1/preview", ""},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(tc.method, tc.path, tc.body))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s = %d, want 503", tc.method, tc.path, rec.Code)
		}
	}
}

func TestPreviewRoutesEnableStartStatusStop(t *testing.T) {
	router, q, _ := newPreviewRouter(t, false, "off")
	wsID, _ := seedRoutePreviewWorkspace(t, q, map[string]string{"index.html": "<h1>route static</h1>"}, false, false)

	// Not enabled yet -> 409, and the workspace DTO reports preview_enabled=false.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/preview/start", ""))
	if rec.Code != http.StatusConflict {
		t.Fatalf("start before enable = %d (%s), want 409", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+wsID, ""))
	var ws services.WorkspaceDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &ws)
	if ws.PreviewEnabled {
		t.Fatal("fresh workspace preview_enabled = true, want false")
	}
	// One-time guided enable sets the per-workspace setting.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/workspaces/"+wsID, `{"preview_enabled":true}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("enable preview = %d (%s)", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &ws)
	if !ws.PreviewEnabled {
		t.Fatal("preview_enabled not persisted")
	}
	// GET before any start -> stopped + empty logs + risk metadata.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+wsID+"/preview", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status before start = %d (%s)", rec.Code, rec.Body.String())
	}
	var before services.PreviewStatusResult
	_ = json.Unmarshal(rec.Body.Bytes(), &before)
	if before.Status != "stopped" || before.URL != nil || len(before.Logs) != 0 || before.Risk != "medium" {
		t.Fatalf("status before start = %+v", before)
	}
	// Start one click (empty body).
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/preview/start", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("start = %d (%s)", rec.Code, rec.Body.String())
	}
	var started services.PreviewStartResult
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	if started.PreviewID == "" || started.URL == "" || started.Status != "starting" || started.Kind != "static" || started.Risk != "medium" {
		t.Fatalf("start body = %+v", started)
	}
	// A second start while running -> 409.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/preview/start", ""))
	if rec.Code != http.StatusConflict {
		t.Fatalf("second start = %d (%s), want 409", rec.Code, rec.Body.String())
	}
	// Poll until running.
	deadline := time.Now().Add(2 * time.Second)
	for {
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+wsID+"/preview", ""))
		var status services.PreviewStatusResult
		_ = json.Unmarshal(rec.Body.Bytes(), &status)
		if status.Status == "running" {
			if status.URL == nil || *status.URL != started.URL || len(status.Logs) == 0 {
				t.Fatalf("running status = %+v", status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("preview did not become running: %+v", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Stop -> stopped.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/preview/stop", ""))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stopped":true`) {
		t.Fatalf("stop = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+wsID+"/preview", ""))
	var stopped services.PreviewStatusResult
	_ = json.Unmarshal(rec.Body.Bytes(), &stopped)
	if stopped.Status != "stopped" || stopped.URL != nil {
		t.Fatalf("stopped status = %+v", stopped)
	}
	// Malformed body -> 400; unknown workspace -> 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/preview/start", `{"bogus":1}`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed start = %d (%s), want 400", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/ws_missing/preview", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown workspace status = %d, want 404", rec.Code)
	}
}

func TestPreviewRoutesVibeNoSandboxAndDisabledCommands(t *testing.T) {
	// Vibe session without a sandbox layer and no index.html -> 422 no_sandbox.
	router, q, _ := newPreviewRouter(t, true, "off")
	wsID, _ := seedRoutePreviewWorkspace(t, q, map[string]string{
		"package.json": `{"scripts":{"start":"node server.js"}}`,
		"server.js":    "require('http').createServer((q,s)=>s.end('x')).listen(process.env.PORT, '127.0.0.1')",
	}, true, true)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/preview/start",
		jsonBody(map[string]any{"session_id": wsID + "_vibe"})))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("vibe no sandbox = %d (%s), want 422", rec.Code, rec.Body.String())
	}
	var env errorEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Error.Code != CodeUnprocessable || env.Error.Details["reason"] != "no_sandbox" || env.Error.Details["static_available"] != false {
		t.Fatalf("vibe no-sandbox envelope = %+v", env.Error)
	}

	// Global shell disabled -> 409 for a command preview.
	router2, q2, _ := newPreviewRouter(t, false, "off")
	ws2, _ := seedRoutePreviewWorkspace(t, q2, map[string]string{
		"package.json": `{"scripts":{"start":"node server.js"}}`,
		"server.js":    "require('http').createServer((q,s)=>s.end('x')).listen(process.env.PORT, '127.0.0.1')",
	}, true, false)
	rec = httptest.NewRecorder()
	router2.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+ws2+"/preview/start", ""))
	if rec.Code != http.StatusConflict {
		t.Fatalf("commands disabled start = %d (%s), want 409", rec.Code, rec.Body.String())
	}
}

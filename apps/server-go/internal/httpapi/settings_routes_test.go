package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func newSettingsTestRouter(t *testing.T, defaults services.Settings) (http.Handler, *services.SettingsService, *tools.Registry) {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, t.TempDir()+"/test.db")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(ctx, conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	q := db.NewQueries(conn)
	caps := tools.SandboxCapabilities{Bwrap: true, Seccomp: true}
	registry := tools.NewRegistryWithOptions(tools.Options{
		ShellEnabled: defaults.ShellEnabled,
		ShellTimeout: time.Duration(defaults.ShellTimeoutSeconds) * time.Second,
		SandboxMode:  defaults.SandboxMode,
		SandboxCaps:  &caps,
	})
	svc, err := services.NewSettingsService(ctx, q, defaults, func(current services.Settings) {
		registry.UpdateShellPolicy(current.ShellEnabled, time.Duration(current.ShellTimeoutSeconds)*time.Second, current.SandboxMode)
	})
	if err != nil {
		t.Fatalf("NewSettingsService: %v", err)
	}
	router := NewRouter(Deps{
		Version: "test", StartedAt: time.Now(), Token: routeTestToken,
		AllowedHosts: AllowedHostsForPort(testPort),
		Settings:     svc,
		Registry:     registry,
	})
	return router, svc, registry
}

func defaultTestSettings() services.Settings {
	return services.Settings{
		ShellEnabled: false, ShellTimeoutSeconds: 60, SandboxMode: "auto",
		ForceMaxWorkers: 8, ForceDefaultWorkers: 3, ForceWallClockSeconds: 1800,
		ForceTokenCeiling: 2000000, DefaultProviderID: "prov_climin",
	}
}

func TestSettingsRoutesAndLiveSystem(t *testing.T) {
	router, _, _ := newSettingsTestRouter(t, defaultTestSettings())

	// GET /settings returns the seeded defaults.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/settings", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /settings = %d (%s)", rec.Code, rec.Body.String())
	}
	got := decodeBody[services.Settings](t, rec)
	if got != defaultTestSettings() {
		t.Fatalf("GET /settings = %+v", got)
	}

	// PATCH persists shell settings and updates the live /system report.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/settings", jsonBody(map[string]any{
		"shell_enabled": true, "shell_timeout_seconds": 120, "sandbox_mode": "off",
	})))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /settings = %d (%s)", rec.Code, rec.Body.String())
	}
	patched := decodeBody[services.Settings](t, rec)
	if !patched.ShellEnabled || patched.ShellTimeoutSeconds != 120 || patched.SandboxMode != "off" {
		t.Fatalf("PATCH result = %+v", patched)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/system", ""))
	sys := decodeBody[systemResponse](t, rec)
	if !sys.RunCommandEnabled || !sys.Shell.Enabled || sys.Shell.TimeoutSeconds != 120 || sys.Shell.SandboxMode != "off" {
		t.Fatalf("/system after PATCH = %+v", sys.Shell)
	}
	if len(sys.Shell.Layers) != 0 {
		t.Fatalf("sandbox_mode off should engage no layers: %v", sys.Shell.Layers)
	}
	if strings.Join(sys.Shell.Available, "+") != "bwrap+seccomp" {
		t.Fatalf("available = %v", sys.Shell.Available)
	}

	// Switching sandbox_mode back to auto engages the available layers live.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/settings", jsonBody(map[string]any{"sandbox_mode": "auto"})))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH sandbox_mode = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/system", ""))
	sys = decodeBody[systemResponse](t, rec)
	if strings.Join(sys.Shell.Layers, "+") != "bwrap+seccomp" {
		t.Fatalf("/system layers after auto = %v", sys.Shell.Layers)
	}

	// Validation, malformed JSON, auth.
	for _, body := range []string{
		`{"shell_enabled":"yes"}`,
		`{"shell_timeout_seconds":0}`,
		`{"shell_timeout_seconds":601}`,
		`{"sandbox_mode":"invalid"}`,
		`{"shell_enabled":true,"unknown":1}`,
		`{`,
	} {
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/settings", body))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("PATCH %s = %d, want 400 (%s)", body, rec.Code, rec.Body.String())
		}
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, loopbackRequest(http.MethodGet, "/api/v1/settings"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /settings = %d, want 401", rec.Code)
	}

	// 503 when the settings service is absent.
	bare := NewRouter(Deps{Version: "t", StartedAt: time.Now(), Token: routeTestToken, AllowedHosts: AllowedHostsForPort(testPort)})
	rec = httptest.NewRecorder()
	bare.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/settings", ""))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /settings without service = %d, want 503", rec.Code)
	}
}

func TestSettingsShellToggleDrivesChatPolicyLive(t *testing.T) {
	llm := newFakeLLM(t, append(runCommandTurn("call_on", "echo live-toggle", "First."), runCommandTurn("call_off", "echo live-toggle-2", "Second.")...)...)
	caps := tools.SandboxCapabilities{}
	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: true, SandboxMode: "off", SandboxCaps: &caps})

	env := newChatTestEnvWithDeps(t, registry, func(deps *ChatDeps) {
		// Policy starts with shell disabled (deployment default); the live
		// setting is wired below once the service exists.
		deps.Policy = policy.Config{ShellEnabled: false}
	})
	ctx := context.Background()
	settingsSvc, err := services.NewSettingsService(ctx, env.q, services.Settings{
		ShellEnabled: false, ShellTimeoutSeconds: 60, SandboxMode: "off",
		ForceMaxWorkers: 8, ForceDefaultWorkers: 3, ForceWallClockSeconds: 1800,
		ForceTokenCeiling: 2000000, DefaultProviderID: "prov_climin",
	}, func(current services.Settings) {
		registry.UpdateShellPolicy(current.ShellEnabled, time.Duration(current.ShellTimeoutSeconds)*time.Second, current.SandboxMode)
	})
	if err != nil {
		t.Fatalf("NewSettingsService: %v", err)
	}
	env.chat.deps.Settings = settingsSvc

	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")

	// Turn 1: shell disabled by the live setting → blocked before execution.
	stream := startChat(t, env, sessionID, workspaceID, "Run echo")
	chunks, _ := stream.drainUntilFinish(t)
	if !strings.Contains(strings.Join(chunks, "\n"), "Command execution is disabled") {
		t.Fatalf("turn 1 should be blocked by the live toggle:\n%s", strings.Join(chunks, "\n"))
	}

	// Flip shell_enabled on (the PATCH /settings route is covered by
	// TestSettingsRoutesAndLiveSystem; here the service is patched directly).
	enabled := true
	updated, err := settingsSvc.Patch(ctx, services.SettingsPatch{ShellEnabled: &enabled})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if !updated.ShellEnabled {
		t.Fatalf("patched settings = %+v", updated)
	}

	// Turn 2: the same run_command now executes.
	stream2 := startChat(t, env, sessionID, workspaceID, "Run echo again")
	chunks2, _ := stream2.drainUntilFinish(t)
	joined := strings.Join(chunks2, "\n")
	if !strings.Contains(joined, "live-toggle-2") || strings.Contains(joined, "disabled") {
		t.Fatalf("turn 2 should run after enabling shell:\n%s", joined)
	}
}

func TestRegistryUpdateShellPolicy(t *testing.T) {
	caps := tools.SandboxCapabilities{Bwrap: true}
	reg := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: false, SandboxMode: "off", SandboxCaps: &caps})
	root := t.TempDir()

	// Disabled → blocked.
	res := reg.Execute(context.Background(), "run_command", root, json.RawMessage(`{"command":"echo hi"}`))
	if res.OK || res.Blocked != "sandbox_violation" {
		t.Fatalf("disabled = %+v", res)
	}
	if plan, _ := reg.ShellStatus(); plan.Layer != "none" {
		t.Fatalf("plan = %+v", plan)
	}

	// Enabled live → runs; plan reflects the mode.
	reg.UpdateShellPolicy(true, 0, "auto")
	res = reg.Execute(context.Background(), "run_command", root, json.RawMessage(`{"command":"echo live"}`))
	if !res.OK || res.Output != "live" {
		t.Fatalf("enabled live = %+v", res)
	}
	if plan, _ := reg.ShellStatus(); plan.Layer != "bwrap" {
		t.Fatalf("auto plan = %+v", plan)
	}

	// Disabled again → blocked.
	reg.UpdateShellPolicy(false, 0, "off")
	res = reg.Execute(context.Background(), "run_command", root, json.RawMessage(`{"command":"echo hi"}`))
	if res.OK || res.Blocked != "sandbox_violation" {
		t.Fatalf("disabled again = %+v", res)
	}
}

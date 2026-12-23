package services

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

func newSettingsTestQueries(t *testing.T) *db.Queries {
	t.Helper()
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(context.Background(), conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	return db.NewQueries(conn)
}

func defaultSettings() Settings {
	return Settings{
		ShellEnabled:          false,
		ShellTimeoutSeconds:   60,
		SandboxMode:           "auto",
		ForceMaxWorkers:       8,
		ForceDefaultWorkers:   3,
		ForceWallClockSeconds: 1800,
		DefaultProviderID:     "prov_climin",
		AutoCompactRatio:      DefaultAutoCompactRatio,
		AskLevel:              "balanced",
		QuestionMaxPerRun:     DefaultQuestionMaxPerRun,
	}
}

func TestSettingsSeededFromDefaultsAndPersisted(t *testing.T) {
	ctx := context.Background()
	q := newSettingsTestQueries(t)

	var applied []Settings
	svc, err := NewSettingsService(ctx, q, defaultSettings(), func(s Settings) { applied = append(applied, s) })
	if err != nil {
		t.Fatalf("NewSettingsService: %v", err)
	}
	if len(applied) != 1 || applied[0] != defaultSettings() {
		t.Fatalf("onChange at boot = %+v", applied)
	}
	if got := svc.Get(ctx); got != defaultSettings() {
		t.Fatalf("defaults = %+v", got)
	}
	// Every key is seeded into app_settings.
	rows, err := q.ListSettings(ctx)
	if err != nil {
		t.Fatalf("ListSettings: %v", err)
	}
	for _, key := range []string{"shell_enabled", "shell_timeout_seconds", "sandbox_mode", "force_max_workers", "default_provider_id", "auto_compact_enabled", "ask_level", "question_max_per_run", "session_token_budget"} {
		if _, ok := rows[key]; !ok {
			t.Fatalf("app_settings missing %q: %v", key, rows)
		}
	}

	// Patch persists and notifies.
	enabled := true
	autoCompact := true
	timeout := 120
	mode := "off"
	next, err := svc.Patch(ctx, SettingsPatch{ShellEnabled: &enabled, ShellTimeoutSeconds: &timeout, SandboxMode: &mode, AutoCompactEnabled: &autoCompact})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if !next.ShellEnabled || !next.AutoCompactEnabled || next.ShellTimeoutSeconds != 120 || next.SandboxMode != "off" || next.ForceMaxWorkers != 8 {
		t.Fatalf("patched = %+v", next)
	}
	if len(applied) != 2 || applied[1] != next {
		t.Fatalf("onChange after patch = %+v", applied)
	}

	// A restart with different env defaults keeps the persisted values.
	svc2, err := NewSettingsService(ctx, q, Settings{ShellEnabled: false, ShellTimeoutSeconds: 30, SandboxMode: "auto", ForceMaxWorkers: 4, ForceDefaultWorkers: 2, ForceWallClockSeconds: 600, DefaultProviderID: "prov_fireworks"}, nil)
	if err != nil {
		t.Fatalf("restart NewSettingsService: %v", err)
	}
	restarted := svc2.Get(ctx)
	if !restarted.ShellEnabled || restarted.ShellTimeoutSeconds != 120 || restarted.SandboxMode != "off" {
		t.Fatalf("restart lost shell settings: %+v", restarted)
	}
	if restarted.ForceMaxWorkers != 8 || restarted.DefaultProviderID != "prov_climin" {
		t.Fatalf("restart defaults wrong: %+v", restarted)
	}
}

func TestSettingsPatchPartialAndValidation(t *testing.T) {
	ctx := context.Background()
	q := newSettingsTestQueries(t)
	svc, err := NewSettingsService(ctx, q, defaultSettings(), nil)
	if err != nil {
		t.Fatalf("NewSettingsService: %v", err)
	}

	// A partial patch leaves the other fields unchanged.
	timeout := 90
	next, err := svc.Patch(ctx, SettingsPatch{ShellTimeoutSeconds: &timeout})
	if err != nil {
		t.Fatalf("partial patch: %v", err)
	}
	if next.ShellEnabled || next.ShellTimeoutSeconds != 90 || next.SandboxMode != "auto" {
		t.Fatalf("partial patch result = %+v", next)
	}

	bad := []SettingsPatch{
		{ShellTimeoutSeconds: intPtr(0)},
		{ShellTimeoutSeconds: intPtr(601)},
		{ShellTimeoutSeconds: intPtr(-5)},
		{SandboxMode: strPtr("invalid")},
		{SandboxMode: strPtr("")},
		{ForceMaxWorkers: intPtr(0)},
		{ForceMaxWorkers: intPtr(9)},
		{ForceDefaultWorkers: intPtr(0)},
		{ForceDefaultWorkers: intPtr(9)},
		{ForceMaxWorkers: intPtr(2), ForceDefaultWorkers: intPtr(3)},
		{ForceWallClockSeconds: intPtr(59)},
		{ForceWallClockSeconds: intPtr(86401)},
		{DefaultProviderID: strPtr("  ")},
		{AskLevel: strPtr("sometimes")},
		{AskLevel: strPtr("")},
		{QuestionMaxPerRun: intPtr(0)},
		{QuestionMaxPerRun: intPtr(21)},
		{SessionTokenBudget: intPtr(-1)},
		{SessionTokenBudget: intPtr(MaxSessionTokenBudget + 1)},
	}
	for _, patch := range bad {
		_, err := svc.Patch(ctx, patch)
		var se *ServiceError
		if !errors.As(err, &se) || !errors.Is(se.Kind, ErrValidation) {
			t.Errorf("patch %+v: err = %v, want validation error", patch, err)
		}
	}
	// Nothing changed after the rejected patches.
	if got := svc.Get(ctx); got.ShellTimeoutSeconds != 90 || got.SandboxMode != "auto" {
		t.Fatalf("settings mutated by invalid patches: %+v", got)
	}
}

func TestSettingsDefaultProviderHookAndMirror(t *testing.T) {
	ctx := context.Background()
	q := newSettingsTestQueries(t)
	svc, err := NewSettingsService(ctx, q, defaultSettings(), nil)
	if err != nil {
		t.Fatalf("NewSettingsService: %v", err)
	}

	var calls []string
	var hookErr error
	svc.SetDefaultProviderHook(func(_ context.Context, providerID string) error {
		calls = append(calls, providerID)
		return hookErr
	})

	// A new default provider runs the hook and persists the setting.
	next, err := svc.Patch(ctx, SettingsPatch{DefaultProviderID: strPtr("prov_other")})
	if err != nil {
		t.Fatalf("patch default provider: %v", err)
	}
	if next.DefaultProviderID != "prov_other" || len(calls) != 1 || calls[0] != "prov_other" {
		t.Fatalf("patch result = %+v, hook calls = %v", next, calls)
	}
	stored, err := q.ListSettings(ctx)
	if err != nil || stored["default_provider_id"] != `"prov_other"` {
		t.Fatalf("persisted default_provider_id = %q, %v", stored["default_provider_id"], err)
	}
	// Re-patching the same value does not call the hook again.
	if _, err := svc.Patch(ctx, SettingsPatch{DefaultProviderID: strPtr("prov_other")}); err != nil {
		t.Fatalf("same default patch: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("hook calls after same value = %v", calls)
	}

	// A hook error rejects the patch and leaves the settings untouched.
	hookErr = notFoundErr("Provider not found")
	if _, err := svc.Patch(ctx, SettingsPatch{DefaultProviderID: strPtr("prov_missing")}); err == nil {
		t.Fatal("patch with failing hook must error")
	} else {
		var se *ServiceError
		if !errors.As(err, &se) || !errors.Is(se.Kind, ErrNotFound) {
			t.Fatalf("hook error = %v, want ErrNotFound", err)
		}
	}
	if got := svc.Get(ctx); got.DefaultProviderID != "prov_other" {
		t.Fatalf("settings mutated by failed hook: %+v", got)
	}
	if stored, _ := q.ListSettings(ctx); stored["default_provider_id"] != `"prov_other"` {
		t.Fatalf("app_settings mutated by failed hook: %q", stored["default_provider_id"])
	}

	// SetDefaultProvider mirrors a provider-side change (no-op when unchanged).
	if err := svc.SetDefaultProvider(ctx, "prov_mirrored"); err != nil {
		t.Fatalf("SetDefaultProvider: %v", err)
	}
	if got := svc.Get(ctx); got.DefaultProviderID != "prov_mirrored" {
		t.Fatalf("snapshot after mirror = %+v", got)
	}
	if stored, _ := q.ListSettings(ctx); stored["default_provider_id"] != `"prov_mirrored"` {
		t.Fatalf("persisted after mirror = %q", stored["default_provider_id"])
	}
	if err := svc.SetDefaultProvider(ctx, "prov_mirrored"); err != nil {
		t.Fatalf("SetDefaultProvider same: %v", err)
	}
	// Clearing is allowed internally when no provider remains.
	if err := svc.SetDefaultProvider(ctx, ""); err != nil || svc.Get(ctx).DefaultProviderID != "" {
		t.Fatalf("SetDefaultProvider clear = %v, %+v", err, svc.Get(ctx))
	}
}

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

package services

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// Settings is the app-level settings object (docs/API.md §10, app_settings).
type Settings struct {
	ShellEnabled          bool   `json:"shell_enabled"`
	ShellTimeoutSeconds   int    `json:"shell_timeout_seconds"`
	SandboxMode           string `json:"sandbox_mode"`
	ForceMaxWorkers       int    `json:"force_max_workers"`
	ForceDefaultWorkers   int    `json:"force_default_workers"`
	ForceWallClockSeconds int    `json:"force_wall_clock_seconds"`
	ForceTokenCeiling     int    `json:"force_token_ceiling"`
	DefaultProviderID     string `json:"default_provider_id"`
}

// SettingsPatch is a partial settings update; nil fields are left unchanged.
type SettingsPatch struct {
	ShellEnabled          *bool   `json:"shell_enabled"`
	ShellTimeoutSeconds   *int    `json:"shell_timeout_seconds"`
	SandboxMode           *string `json:"sandbox_mode"`
	ForceMaxWorkers       *int    `json:"force_max_workers"`
	ForceDefaultWorkers   *int    `json:"force_default_workers"`
	ForceWallClockSeconds *int    `json:"force_wall_clock_seconds"`
	ForceTokenCeiling     *int    `json:"force_token_ceiling"`
	DefaultProviderID     *string `json:"default_provider_id"`
}

// Settings bounds (docs/API.md §10.2).
const (
	MinShellTimeoutSeconds   = 1
	MaxShellTimeoutSeconds   = 600
	MinForceWorkers          = 1
	MaxForceWorkers          = 8
	MinForceWallClockSeconds = 60
	MaxForceWallClockSeconds = 86_400
	MinForceTokenCeiling     = 1_000
	MaxForceTokenCeiling     = 100_000_000
)

// SettingsService owns the app_settings table: defaults come from the
// deployment environment on first boot, every PATCH persists to SQLite and
// updates the in-memory snapshot, and onChange lets the runtime apply the
// shell policy live.
type SettingsService struct {
	q        *db.Queries
	onChange func(Settings)

	mu      sync.RWMutex
	current Settings
}

// NewSettingsService loads app_settings (seeding any missing key with the
// deployment defaults) and calls onChange with the effective settings.
func NewSettingsService(ctx context.Context, q *db.Queries, defaults Settings, onChange func(Settings)) (*SettingsService, error) {
	// Normalise defaults.
	if defaults.ShellTimeoutSeconds < MinShellTimeoutSeconds || defaults.ShellTimeoutSeconds > MaxShellTimeoutSeconds {
		defaults.ShellTimeoutSeconds = 60
	}
	switch defaults.SandboxMode {
	case "auto", "off", "bwrap":
	default:
		defaults.SandboxMode = "auto"
	}
	if defaults.ForceMaxWorkers <= 0 {
		defaults.ForceMaxWorkers = 8
	}
	if defaults.ForceDefaultWorkers <= 0 {
		defaults.ForceDefaultWorkers = 3
	}
	if defaults.ForceWallClockSeconds <= 0 {
		defaults.ForceWallClockSeconds = 1800
	}
	if defaults.ForceTokenCeiling <= 0 {
		defaults.ForceTokenCeiling = 2_000_000
	}
	if strings.TrimSpace(defaults.DefaultProviderID) == "" {
		defaults.DefaultProviderID = "prov_climin"
	}

	stored, err := q.ListSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("read app_settings: %w", err)
	}
	current := defaults
	// Load each stored value over the default; seed missing keys so the table
	// reflects the effective settings after first boot.
	apply := func(key string, target any, def any) error {
		raw, ok := stored[key]
		if !ok {
			b, mErr := json.Marshal(def)
			if mErr != nil {
				return mErr
			}
			return q.SetSetting(ctx, key, string(b))
		}
		if uErr := json.Unmarshal([]byte(raw), target); uErr != nil {
			// Corrupt value: fall back to the default and repair the row.
			b, mErr := json.Marshal(def)
			if mErr != nil {
				return mErr
			}
			return q.SetSetting(ctx, key, string(b))
		}
		return nil
	}
	if err := apply("shell_enabled", &current.ShellEnabled, defaults.ShellEnabled); err != nil {
		return nil, err
	}
	if err := apply("shell_timeout_seconds", &current.ShellTimeoutSeconds, defaults.ShellTimeoutSeconds); err != nil {
		return nil, err
	}
	if err := apply("sandbox_mode", &current.SandboxMode, defaults.SandboxMode); err != nil {
		return nil, err
	}
	if err := apply("force_max_workers", &current.ForceMaxWorkers, defaults.ForceMaxWorkers); err != nil {
		return nil, err
	}
	if err := apply("force_default_workers", &current.ForceDefaultWorkers, defaults.ForceDefaultWorkers); err != nil {
		return nil, err
	}
	if err := apply("force_wall_clock_seconds", &current.ForceWallClockSeconds, defaults.ForceWallClockSeconds); err != nil {
		return nil, err
	}
	if err := apply("force_token_ceiling", &current.ForceTokenCeiling, defaults.ForceTokenCeiling); err != nil {
		return nil, err
	}
	if err := apply("default_provider_id", &current.DefaultProviderID, defaults.DefaultProviderID); err != nil {
		return nil, err
	}
	// Repair out-of-range persisted values to their defaults (fail safe).
	if current.ShellTimeoutSeconds < MinShellTimeoutSeconds || current.ShellTimeoutSeconds > MaxShellTimeoutSeconds {
		current.ShellTimeoutSeconds = defaults.ShellTimeoutSeconds
	}
	switch current.SandboxMode {
	case "auto", "off", "bwrap":
	default:
		current.SandboxMode = defaults.SandboxMode
	}
	if current.ForceDefaultWorkers > current.ForceMaxWorkers {
		current.ForceDefaultWorkers = current.ForceMaxWorkers
	}

	svc := &SettingsService{q: q, onChange: onChange, current: current}
	if onChange != nil {
		onChange(current)
	}
	return svc, nil
}

// Snapshot returns the current settings (cheap, lock-protected).
func (s *SettingsService) Snapshot() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

// Get returns the current settings (docs/API.md §10.1).
func (s *SettingsService) Get(_ context.Context) Settings {
	return s.Snapshot()
}

// Patch validates and applies a partial update, persists it to app_settings,
// updates the snapshot and notifies onChange (docs/API.md §10.2).
func (s *SettingsService) Patch(ctx context.Context, patch SettingsPatch) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.current
	changed := map[string]any{}

	if patch.ShellEnabled != nil {
		next.ShellEnabled = *patch.ShellEnabled
		changed["shell_enabled"] = next.ShellEnabled
	}
	if patch.ShellTimeoutSeconds != nil {
		v := *patch.ShellTimeoutSeconds
		if v < MinShellTimeoutSeconds || v > MaxShellTimeoutSeconds {
			return Settings{}, validationErr("shell_timeout_seconds must be between %d and %d", MinShellTimeoutSeconds, MaxShellTimeoutSeconds)
		}
		next.ShellTimeoutSeconds = v
		changed["shell_timeout_seconds"] = v
	}
	if patch.SandboxMode != nil {
		v := strings.TrimSpace(*patch.SandboxMode)
		switch v {
		case "auto", "off", "bwrap":
			next.SandboxMode = v
			changed["sandbox_mode"] = v
		default:
			return Settings{}, validationErr("sandbox_mode must be auto, off or bwrap")
		}
	}
	if patch.ForceMaxWorkers != nil {
		v := *patch.ForceMaxWorkers
		if v < MinForceWorkers || v > MaxForceWorkers {
			return Settings{}, validationErr("force_max_workers must be between %d and %d", MinForceWorkers, MaxForceWorkers)
		}
		next.ForceMaxWorkers = v
		changed["force_max_workers"] = v
	}
	if patch.ForceDefaultWorkers != nil {
		v := *patch.ForceDefaultWorkers
		if v < MinForceWorkers || v > MaxForceWorkers {
			return Settings{}, validationErr("force_default_workers must be between %d and %d", MinForceWorkers, MaxForceWorkers)
		}
		next.ForceDefaultWorkers = v
		changed["force_default_workers"] = v
	}
	if next.ForceDefaultWorkers > next.ForceMaxWorkers {
		return Settings{}, validationErr("force_default_workers must not exceed force_max_workers")
	}
	if patch.ForceWallClockSeconds != nil {
		v := *patch.ForceWallClockSeconds
		if v < MinForceWallClockSeconds || v > MaxForceWallClockSeconds {
			return Settings{}, validationErr("force_wall_clock_seconds must be between %d and %d", MinForceWallClockSeconds, MaxForceWallClockSeconds)
		}
		next.ForceWallClockSeconds = v
		changed["force_wall_clock_seconds"] = v
	}
	if patch.ForceTokenCeiling != nil {
		v := *patch.ForceTokenCeiling
		if v < MinForceTokenCeiling || v > MaxForceTokenCeiling {
			return Settings{}, validationErr("force_token_ceiling must be between %d and %d", MinForceTokenCeiling, MaxForceTokenCeiling)
		}
		next.ForceTokenCeiling = v
		changed["force_token_ceiling"] = v
	}
	if patch.DefaultProviderID != nil {
		v := strings.TrimSpace(*patch.DefaultProviderID)
		if v == "" {
			return Settings{}, validationErr("default_provider_id must not be empty")
		}
		next.DefaultProviderID = v
		changed["default_provider_id"] = v
	}

	for key, value := range changed {
		b, err := json.Marshal(value)
		if err != nil {
			return Settings{}, err
		}
		if err := s.q.SetSetting(ctx, key, string(b)); err != nil {
			return Settings{}, err
		}
	}
	s.current = next
	if s.onChange != nil {
		s.onChange(next)
	}
	return next, nil
}

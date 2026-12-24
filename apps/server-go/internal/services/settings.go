package services

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// Settings is the app-level settings object (docs/API.md §10, app_settings).
type Settings struct {
	ShellEnabled          bool    `json:"shell_enabled"`
	ShellTimeoutSeconds   int     `json:"shell_timeout_seconds"`
	SandboxMode           string  `json:"sandbox_mode"`
	ForceMaxWorkers       int     `json:"force_max_workers"`
	ForceDefaultWorkers   int     `json:"force_default_workers"`
	ForceWallClockSeconds int     `json:"force_wall_clock_seconds"`
	DefaultProviderID     string  `json:"default_provider_id"`
	AutoCompactEnabled    bool    `json:"auto_compact_enabled"`
	AutoCompactRatio      float64 `json:"auto_compact_ratio"`
	AskLevel              string  `json:"ask_level"`
	QuestionMaxPerRun     int     `json:"question_max_per_run"`
	SessionTokenBudget    int     `json:"session_token_budget"`
	// Phase 9 MR-1: default model role map for new Code sessions (null = roles
	// off). Only IDs are stored; the pointer keeps Settings comparable in tests.
	ModelRolesDefault *agent.ModelRoles `json:"model_roles_default"`
}

// SettingsPatch is a partial settings update; nil fields are left unchanged.
type SettingsPatch struct {
	ShellEnabled          *bool                  `json:"shell_enabled"`
	ShellTimeoutSeconds   *int                   `json:"shell_timeout_seconds"`
	SandboxMode           *string                `json:"sandbox_mode"`
	ForceMaxWorkers       *int                   `json:"force_max_workers"`
	ForceDefaultWorkers   *int                   `json:"force_default_workers"`
	ForceWallClockSeconds *int                   `json:"force_wall_clock_seconds"`
	DefaultProviderID     *string                `json:"default_provider_id"`
	AutoCompactEnabled    *bool                  `json:"auto_compact_enabled"`
	AutoCompactRatio      *float64               `json:"auto_compact_ratio"`
	AskLevel              *string                `json:"ask_level"`
	QuestionMaxPerRun     *int                   `json:"question_max_per_run"`
	SessionTokenBudget    *int                   `json:"session_token_budget"`
	ModelRolesDefault     agent.ModelRolesOption `json:"model_roles_default"`
}

// Settings bounds (docs/API.md §10.2).
const (
	MinShellTimeoutSeconds   = 1
	MaxShellTimeoutSeconds   = 600
	MinForceWorkers          = 1
	MaxForceWorkers          = 8
	MinForceWallClockSeconds = 60
	MaxForceWallClockSeconds = 86_400
	MinAutoCompactRatio      = 0.5
	MaxAutoCompactRatio      = 0.95
	DefaultAutoCompactRatio  = 0.85
	MinQuestionMaxPerRun     = 1
	MaxQuestionMaxPerRun     = 20
	DefaultQuestionMaxPerRun = 5
	// VB-8: per-session token budget (0 disables app-side budgeting).
	MinSessionTokenBudget     = 0
	MaxSessionTokenBudget     = 100_000_000
	DefaultSessionTokenBudget = 0
)

// SettingsService owns the app_settings table: defaults come from the
// deployment environment on first boot, every PATCH persists to SQLite and
// updates the in-memory snapshot, and onChange lets the runtime apply the
// shell policy live.
type SettingsService struct {
	q        *db.Queries
	onChange func(Settings)

	// onDefaultProvider validates and applies a new default_provider_id before
	// the patch is persisted (main.go wires it to ProviderService.SetDefault).
	onDefaultProvider func(ctx context.Context, providerID string) error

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
	if strings.TrimSpace(defaults.DefaultProviderID) == "" {
		defaults.DefaultProviderID = "prov_climin"
	}
	if defaults.AutoCompactRatio < MinAutoCompactRatio || defaults.AutoCompactRatio > MaxAutoCompactRatio {
		defaults.AutoCompactRatio = DefaultAutoCompactRatio
	}
	switch defaults.AskLevel {
	case "ask_a_lot", "balanced", "autonomous":
	default:
		defaults.AskLevel = "balanced"
	}
	if defaults.QuestionMaxPerRun < MinQuestionMaxPerRun || defaults.QuestionMaxPerRun > MaxQuestionMaxPerRun {
		defaults.QuestionMaxPerRun = DefaultQuestionMaxPerRun
	}
	if defaults.SessionTokenBudget < MinSessionTokenBudget || defaults.SessionTokenBudget > MaxSessionTokenBudget {
		defaults.SessionTokenBudget = DefaultSessionTokenBudget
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
	if err := apply("default_provider_id", &current.DefaultProviderID, defaults.DefaultProviderID); err != nil {
		return nil, err
	}
	if err := apply("auto_compact_enabled", &current.AutoCompactEnabled, defaults.AutoCompactEnabled); err != nil {
		return nil, err
	}
	if err := apply("auto_compact_ratio", &current.AutoCompactRatio, defaults.AutoCompactRatio); err != nil {
		return nil, err
	}
	if err := apply("ask_level", &current.AskLevel, defaults.AskLevel); err != nil {
		return nil, err
	}
	if err := apply("question_max_per_run", &current.QuestionMaxPerRun, defaults.QuestionMaxPerRun); err != nil {
		return nil, err
	}
	if err := apply("session_token_budget", &current.SessionTokenBudget, defaults.SessionTokenBudget); err != nil {
		return nil, err
	}
	// Phase 9 MR-1: model_roles_default is stored as JSON (or null). Corrupt,
	// stale or disallowed defaults are ignored/repaired to null rather than
	// breaking boot; new Code sessions then start with roles off.
	if raw, ok := stored["model_roles_default"]; !ok {
		if err := q.SetSetting(ctx, "model_roles_default", "null"); err != nil {
			return nil, err
		}
	} else {
		storedRoles := agent.ParseStoredModelRoles(raw)
		current.ModelRolesDefault = sanitizeStoredModelRoles(ctx, q, "code", storedRoles)
		want := encodeModelRolesSetting(current.ModelRolesDefault)
		if strings.TrimSpace(raw) != want {
			if err := q.SetSetting(ctx, "model_roles_default", want); err != nil {
				return nil, err
			}
		}
	}
	// Repair out-of-range persisted values to their defaults (fail safe).
	if current.AutoCompactRatio < MinAutoCompactRatio || current.AutoCompactRatio > MaxAutoCompactRatio {
		current.AutoCompactRatio = defaults.AutoCompactRatio
	}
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
	switch current.AskLevel {
	case "ask_a_lot", "balanced", "autonomous":
	default:
		current.AskLevel = defaults.AskLevel
	}
	if current.QuestionMaxPerRun < MinQuestionMaxPerRun || current.QuestionMaxPerRun > MaxQuestionMaxPerRun {
		current.QuestionMaxPerRun = defaults.QuestionMaxPerRun
	}
	if current.SessionTokenBudget < MinSessionTokenBudget || current.SessionTokenBudget > MaxSessionTokenBudget {
		current.SessionTokenBudget = defaults.SessionTokenBudget
	}

	svc := &SettingsService{q: q, onChange: onChange, current: current}
	if onChange != nil {
		onChange(current)
	}
	return svc, nil
}

// SetDefaultProviderHook registers the validator/applier called when a patch
// changes default_provider_id. It runs before the patch is persisted; an error
// (e.g. an unknown provider) rejects the patch.
func (s *SettingsService) SetDefaultProviderHook(fn func(ctx context.Context, providerID string) error) {
	s.mu.Lock()
	s.onDefaultProvider = fn
	s.mu.Unlock()
}

// SetDefaultProvider mirrors a default-provider change made through the
// providers API into app_settings (no-op when unchanged). providerID may be ""
// when no provider is configured any more.
func (s *SettingsService) SetDefaultProvider(ctx context.Context, providerID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	providerID = strings.TrimSpace(providerID)
	if s.current.DefaultProviderID == providerID {
		return nil
	}
	if err := s.q.SetSetting(ctx, "default_provider_id", mustJSON(providerID)); err != nil {
		return err
	}
	s.current.DefaultProviderID = providerID
	return nil
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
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
// updates the snapshot and notifies onChange (docs/API.md §10.2). A
// default_provider_id change is validated/applied through the provider hook
// before anything is persisted; the lock is not held while the hook runs.
func (s *SettingsService) Patch(ctx context.Context, patch SettingsPatch) (Settings, error) {
	s.mu.RLock()
	current := s.current
	hook := s.onDefaultProvider
	s.mu.RUnlock()

	// Phase 9 MR-1: validate model_roles_default before touching settings.
	var rolesSet bool
	var rolesValue *agent.ModelRoles
	if patch.ModelRolesDefault.Set {
		decoded, _, rerr := decodeModelRolesOption(patch.ModelRolesDefault)
		if rerr != nil {
			return Settings{}, rerr
		}
		if decoded != nil && !decoded.IsEmpty() {
			// Defaults apply to new Code sessions; executor may be supplied
			// later by the session's provider/model, so no executor hint here.
			if err := validateIncomingModelRoles(ctx, s.q, "code", decoded, nil); err != nil {
				return Settings{}, err
			}
		}
		rolesSet = true
		rolesValue = decoded
	}

	next, changed, defaultChanged, err := applySettingsPatch(current, patch)
	if err != nil {
		return Settings{}, err
	}
	if rolesSet {
		next.ModelRolesDefault = rolesValue
		changed["model_roles_default"] = rolesValue
	}
	if defaultChanged && hook != nil {
		if err := hook(ctx, next.DefaultProviderID); err != nil {
			return Settings{}, err
		}
	}

	s.mu.Lock()
	for key, value := range changed {
		if err := s.q.SetSetting(ctx, key, mustJSON(value)); err != nil {
			s.mu.Unlock()
			return Settings{}, err
		}
	}
	s.current = next
	onChange := s.onChange
	s.mu.Unlock()
	if onChange != nil {
		onChange(next)
	}
	return next, nil
}

// applySettingsPatch validates a patch against the current settings and
// returns the next settings plus the changed keys (pure; no lock, no I/O).
func applySettingsPatch(current Settings, patch SettingsPatch) (next Settings, changed map[string]any, defaultChanged bool, err error) {
	next = current
	changed = map[string]any{}

	if patch.ShellEnabled != nil {
		next.ShellEnabled = *patch.ShellEnabled
		changed["shell_enabled"] = next.ShellEnabled
	}
	if patch.ShellTimeoutSeconds != nil {
		v := *patch.ShellTimeoutSeconds
		if v < MinShellTimeoutSeconds || v > MaxShellTimeoutSeconds {
			return Settings{}, nil, false, validationErr("shell_timeout_seconds must be between %d and %d", MinShellTimeoutSeconds, MaxShellTimeoutSeconds)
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
			return Settings{}, nil, false, validationErr("sandbox_mode must be auto, off or bwrap")
		}
	}
	if patch.ForceMaxWorkers != nil {
		v := *patch.ForceMaxWorkers
		if v < MinForceWorkers || v > MaxForceWorkers {
			return Settings{}, nil, false, validationErr("force_max_workers must be between %d and %d", MinForceWorkers, MaxForceWorkers)
		}
		next.ForceMaxWorkers = v
		changed["force_max_workers"] = v
	}
	if patch.ForceDefaultWorkers != nil {
		v := *patch.ForceDefaultWorkers
		if v < MinForceWorkers || v > MaxForceWorkers {
			return Settings{}, nil, false, validationErr("force_default_workers must be between %d and %d", MinForceWorkers, MaxForceWorkers)
		}
		next.ForceDefaultWorkers = v
		changed["force_default_workers"] = v
	}
	if next.ForceDefaultWorkers > next.ForceMaxWorkers {
		return Settings{}, nil, false, validationErr("force_default_workers must not exceed force_max_workers")
	}
	if patch.ForceWallClockSeconds != nil {
		v := *patch.ForceWallClockSeconds
		if v < MinForceWallClockSeconds || v > MaxForceWallClockSeconds {
			return Settings{}, nil, false, validationErr("force_wall_clock_seconds must be between %d and %d", MinForceWallClockSeconds, MaxForceWallClockSeconds)
		}
		next.ForceWallClockSeconds = v
		changed["force_wall_clock_seconds"] = v
	}
	if patch.DefaultProviderID != nil {
		v := strings.TrimSpace(*patch.DefaultProviderID)
		if v == "" {
			return Settings{}, nil, false, validationErr("default_provider_id must not be empty")
		}
		if v != current.DefaultProviderID {
			defaultChanged = true
		}
		next.DefaultProviderID = v
		changed["default_provider_id"] = v
	}
	if patch.AutoCompactEnabled != nil {
		next.AutoCompactEnabled = *patch.AutoCompactEnabled
		changed["auto_compact_enabled"] = next.AutoCompactEnabled
	}
	if patch.AutoCompactRatio != nil {
		v := *patch.AutoCompactRatio
		if v < MinAutoCompactRatio || v > MaxAutoCompactRatio {
			return Settings{}, nil, false, validationErr("auto_compact_ratio must be between %.2f and %.2f", MinAutoCompactRatio, MaxAutoCompactRatio)
		}
		next.AutoCompactRatio = v
		changed["auto_compact_ratio"] = v
	}
	if patch.AskLevel != nil {
		v := strings.TrimSpace(*patch.AskLevel)
		switch v {
		case "ask_a_lot", "balanced", "autonomous":
			next.AskLevel = v
			changed["ask_level"] = v
		default:
			return Settings{}, nil, false, validationErr("ask_level must be ask_a_lot, balanced or autonomous")
		}
	}
	if patch.QuestionMaxPerRun != nil {
		v := *patch.QuestionMaxPerRun
		if v < MinQuestionMaxPerRun || v > MaxQuestionMaxPerRun {
			return Settings{}, nil, false, validationErr("question_max_per_run must be between %d and %d", MinQuestionMaxPerRun, MaxQuestionMaxPerRun)
		}
		next.QuestionMaxPerRun = v
		changed["question_max_per_run"] = v
	}
	if patch.SessionTokenBudget != nil {
		v := *patch.SessionTokenBudget
		if v < MinSessionTokenBudget || v > MaxSessionTokenBudget {
			return Settings{}, nil, false, validationErr("session_token_budget must be between %d and %d", MinSessionTokenBudget, MaxSessionTokenBudget)
		}
		next.SessionTokenBudget = v
		changed["session_token_budget"] = v
	}
	return next, changed, defaultChanged, nil
}

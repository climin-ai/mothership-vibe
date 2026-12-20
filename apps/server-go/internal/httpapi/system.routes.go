package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// healthResponse is the public liveness payload (docs/API.md §3.1).
type healthResponse struct {
	Status        string `json:"status"`
	Version       string `json:"version"`
	UptimeSeconds int64  `json:"uptime_seconds"`
}

// healthHandler serves GET /api/v1/health. It is public (no bearer token) and
// used by the Rust supervisor's readiness probe and the sidebar status dot.
func healthHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, healthResponse{
			Status:        "ok",
			Version:       deps.Version,
			UptimeSeconds: int64(time.Since(deps.StartedAt).Seconds()),
		})
	}
}

// keyringStatus is the keyring block of GET /api/v1/system (docs/API.md §3.2).
type keyringStatus struct {
	Available            bool   `json:"available"`
	MasterKeyCreatedAt   string `json:"master_key_created_at,omitempty"`
	EncryptedSecretCount int    `json:"encrypted_secret_count"`
}

// shellStatus is the shell-policy and sandbox block of GET /api/v1/system
// (docs/API.md §3.2).
type shellStatus struct {
	Enabled        bool   `json:"enabled"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	SandboxMode    string `json:"sandbox_mode"`
	// Layers are the kernel sandbox layers engaged for run_command on this
	// host (e.g. ["bwrap","landlock","seccomp"]); empty when none.
	Layers []string `json:"layers"`
	// Available lists the sandbox capabilities detected on this host.
	Available []string `json:"available"`
}

// automationStatus is the automation-sidecar block of GET /api/v1/system
// (docs/API.md §3.2): whether the Python sidecar answers its health probe.
type automationStatus struct {
	Reachable bool `json:"reachable"`
}

// systemResponse is the authenticated capability report.
type systemResponse struct {
	Version           string           `json:"version"`
	DataDir           string           `json:"data_dir"`
	ConfigDir         string           `json:"config_dir"`
	RunCommandEnabled bool             `json:"run_command_enabled"`
	Shell             shellStatus      `json:"shell"`
	Keyring           keyringStatus    `json:"keyring"`
	Automation        automationStatus `json:"automation"`
	// DefaultProviderID / DefaultProviderName mirror the Settings → Providers
	// default provider selection (providers.is_default, synced into
	// app_settings.default_provider_id).
	DefaultProviderID   string `json:"default_provider_id"`
	DefaultProviderName string `json:"default_provider_name,omitempty"`
}

// systemHandler serves GET /api/v1/system (authenticated).
func systemHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ks := keyringStatus{}
		if deps.Secrets != nil {
			ks.Available = deps.Secrets.Available()
			ks.MasterKeyCreatedAt = deps.Secrets.MasterKeyCreatedAt()
			ks.EncryptedSecretCount = deps.Secrets.SecretCount()
		}
		enabled := deps.RunCommandEnabled
		layers := deps.SandboxLayers
		available := deps.SandboxAvailable
		mode := deps.SandboxMode
		timeout := deps.ShellTimeoutSeconds
		// Live settings (Settings → Shell & Sandbox) override the boot-time
		// env defaults.
		if deps.Settings != nil {
			current := deps.Settings.Snapshot()
			enabled = current.ShellEnabled
			timeout = current.ShellTimeoutSeconds
			mode = current.SandboxMode
			if deps.Registry != nil {
				plan, caps := deps.Registry.ShellStatus()
				layers = plan.Layers
				available = caps.Names()
			}
		}
		if layers == nil {
			layers = []string{}
		}
		if available == nil {
			available = []string{}
		}
		if mode == "" {
			mode = "auto"
		}
		if timeout <= 0 {
			timeout = 60
		}
		reachable := false
		if deps.Automation != nil {
			probeCtx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
			reachable = deps.Automation.Health(probeCtx) == nil
			cancel()
		}
		defaultProviderID := ""
		if deps.Settings != nil {
			defaultProviderID = strings.TrimSpace(deps.Settings.Snapshot().DefaultProviderID)
		}
		defaultProviderName := ""
		if deps.Providers != nil {
			if items, _, lerr := deps.Providers.List(r.Context(), db.ListParams{Limit: 200}); lerr == nil {
				for i := range items {
					if items[i].IsDefault {
						defaultProviderID = items[i].ID
						defaultProviderName = items[i].Name
						break
					}
				}
				if defaultProviderName == "" && defaultProviderID != "" {
					for i := range items {
						if items[i].ID == defaultProviderID {
							defaultProviderName = items[i].Name
							break
						}
					}
				}
			}
		}
		writeJSON(w, http.StatusOK, systemResponse{
			Version:           deps.Version,
			DataDir:           deps.DataDir,
			ConfigDir:         deps.ConfigDir,
			RunCommandEnabled: enabled,
			Shell: shellStatus{
				Enabled:        enabled,
				TimeoutSeconds: timeout,
				SandboxMode:    mode,
				Layers:         layers,
				Available:      available,
			},
			Keyring:             ks,
			Automation:          automationStatus{Reachable: reachable},
			DefaultProviderID:   defaultProviderID,
			DefaultProviderName: defaultProviderName,
		})
	}
}

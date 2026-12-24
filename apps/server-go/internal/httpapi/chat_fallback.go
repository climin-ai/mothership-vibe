package httpapi

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
)

// resolveFallbackConfig builds the Phase 9 MR-2 fallback configuration for one
// Code turn from the explicitly selected Fallback role slot. It resolves the
// provider credentials in Go only and looks up catalog metadata so
// compatibility (vision input, larger context window) can be enforced; any
// missing/stale provider setup simply leaves the turn on the primary model.
func (h *ChatHandler) resolveFallbackConfig(ctx context.Context, assignment *agent.ModelRoleAssignment, sourceProviderID string, sourceContextLimit int) *agent.FallbackConfig {
	return h.resolveFallbackConfigFor(ctx, assignment, agent.ModelRoleExecutor, sourceProviderID, sourceContextLimit)
}

// resolveFallbackConfigFor is resolveFallbackConfig for any selected model
// role (a compatible fallback may serve any role while preserving its
// restrictions — HARDENING.md §B.6).
func (h *ChatHandler) resolveFallbackConfigFor(ctx context.Context, assignment *agent.ModelRoleAssignment, role, sourceProviderID string, sourceContextLimit int) *agent.FallbackConfig {
	if assignment == nil || !assignment.IsComplete() {
		return nil
	}
	if h.deps.Queries == nil || h.deps.Secrets == nil || !h.deps.Secrets.Available() {
		return nil
	}
	provider, err := h.deps.Queries.GetProvider(ctx, assignment.ProviderID)
	if err != nil || provider == nil {
		return nil
	}
	if provider.APIKeyEncrypted == nil || strings.TrimSpace(*provider.APIKeyEncrypted) == "" {
		slog.Warn("fallback provider has no API key; fallback disabled", "provider", provider.ID)
		return nil
	}
	apiKey, derr := h.deps.Secrets.Decrypt(*provider.APIKeyEncrypted)
	if derr != nil {
		slog.Warn("fallback provider key could not be decrypted; fallback disabled", "provider", provider.ID)
		return nil
	}
	vision := provider.SupportsVision
	contextLength := 0
	if h.deps.Providers != nil {
		mctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if res, merr := h.deps.Providers.Models(mctx, provider.ID, false); merr == nil && res != nil {
			for _, m := range res.Models {
				if m.ID == assignment.ModelID {
					vision = m.SupportsVision
					contextLength = m.ContextLength
					break
				}
			}
		}
	}
	if role == "" {
		role = agent.ModelRoleExecutor
	}
	return &agent.FallbackConfig{
		Role:                role,
		SourceProviderID:    sourceProviderID,
		SourceContextLength: sourceContextLimit,
		Destination: agent.FallbackDestination{
			ProviderID:     provider.ID,
			ModelID:        assignment.ModelID,
			BaseURL:        provider.BaseURL,
			Protocol:       provider.Protocol,
			APIKey:         apiKey,
			SupportsVision: vision,
			ContextLength:  contextLength,
		},
		Breaker: h.fallbackBreaker,
	}
}

// fallbackEventPayload builds the data-fallback chunk data (source,
// destination, reason and optional skip message) for one fallback event.
func fallbackEventPayload(runID string, step int, fe *agent.FallbackEvent) map[string]any {
	payload := map[string]any{
		"run_id": runID,
		"step":   step,
		"role":   fe.Role,
		"source": map[string]any{
			"provider_id": fe.Source.ProviderID,
			"model_id":    fe.Source.ModelID,
		},
		"destination": map[string]any{
			"provider_id": fe.Destination.ProviderID,
			"model_id":    fe.Destination.ModelID,
		},
		"reason":  fe.Reason,
		"skipped": fe.Skipped,
	}
	if fe.Message != "" {
		payload["message"] = fe.Message
	}
	return payload
}

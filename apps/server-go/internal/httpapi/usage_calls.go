package httpapi

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// recordModelCall persists one underlying provider call's usage-only row
// (Phase 9 MR-6). It never stores prompt, response or tool text. Recording is
// best-effort: a failed insert logs the error and never fails the turn.
func (h *ChatHandler) recordModelCall(call agent.ModelCallRecord) {
	if h.deps.Queries == nil {
		return
	}
	sessionID := strings.TrimSpace(call.SessionID)
	parentRunID := strings.TrimSpace(call.ParentRunID)
	if sessionID == "" || parentRunID == "" || strings.TrimSpace(call.ModelID) == "" || call.ID == "" {
		return
	}
	rec := &db.ModelCallRecord{
		ID:                  call.ID,
		SessionID:           sessionID,
		ParentRunID:         parentRunID,
		Role:                call.Role,
		Attempt:             call.Attempt,
		ModelID:             strings.TrimSpace(call.ModelID),
		Status:              call.Status,
		InputTokens:         call.InputTokens,
		OutputTokens:        call.OutputTokens,
		CacheReadTokens:     call.CacheReadTokens,
		CacheCreationTokens: call.CacheCreationTokens,
		CostUSD:             call.CostUSD,
	}
	if prov := strings.TrimSpace(call.ProviderID); prov != "" {
		rec.ProviderID = &prov
	}
	if fallback := strings.TrimSpace(call.FallbackOfCallID); fallback != "" {
		rec.FallbackOfCallID = &fallback
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := h.deps.Queries.CreateModelCall(ctx, rec); err != nil {
		slog.Warn("model call usage could not be recorded", "call_id", call.ID, "error", err)
	}
}

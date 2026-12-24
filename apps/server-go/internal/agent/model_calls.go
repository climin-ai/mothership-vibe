package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// Phase 9 MR-6 — per-model-call usage observation.
//
// The orchestrator/FallbackClient report one record per underlying provider
// call at the LLM boundary. Records carry only identifiers, role/attempt,
// status and token counters; never prompt, response or tool text.
const (
	ModelCallStatusCompleted = "completed"
	ModelCallStatusFailed    = "failed"
	ModelCallStatusAborted   = "aborted"
)

// ModelCallRecord is one underlying provider call's usage accounting row.
type ModelCallRecord struct {
	ID                  string
	SessionID           string
	ParentRunID         string
	Role                string
	Attempt             int
	ProviderID          string
	ModelID             string
	Status              string
	InputTokens         int
	OutputTokens        int
	CacheReadTokens     int
	CacheCreationTokens int
	CostUSD             *float64
	FallbackOfCallID    string
}

// ModelCallObserver receives one record for every underlying model call
// attempt (completed, failed or aborted; primary and fallback separately).
type ModelCallObserver func(ModelCallRecord)

// NewModelCallID returns a unique call id for a model call or its fallback.
func NewModelCallID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err == nil {
		return "mc_" + hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("mc_%d", time.Now().UnixNano())
}

func modelCallStatus(ctx context.Context, err error) string {
	if err == nil {
		return ModelCallStatusCompleted
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return ModelCallStatusAborted
	}
	return ModelCallStatusFailed
}

func usageFields(u Usage) (in, out, cacheRead, cacheCreation int) {
	return u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheCreationTokens
}

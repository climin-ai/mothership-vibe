package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// compactMaxMessages bounds how many stored messages /compact loads for the
// summary (far above any real session, but finite).
const compactMaxMessages = 10000

// continuationSuffix is appended to the parent title for the continuation
// session created by /compact.
const continuationSuffix = " (continued)"

type compactRequestBody struct {
	ProviderID string `json:"provider_id"`
	ModelID    string `json:"model_id"`
}

// continuationTitle derives the continuation session title from the parent
// session title, keeping it within the 120-character session title limit.
func continuationTitle(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Session"
	}
	max := 120 - len([]rune(continuationSuffix))
	if r := []rune(title); len(r) > max {
		title = string(r[:max])
	}
	return title + continuationSuffix
}

// loadAllMessages returns every stored message of a session in chronological
// order (bounded by compactMaxMessages).
func (h *ChatHandler) loadAllMessages(ctx context.Context, sessionID string) ([]db.Message, error) {
	var all []db.Message
	cursor := ""
	for len(all) < compactMaxMessages {
		items, next, err := h.deps.Queries.ListMessages(ctx, sessionID, db.ListParams{Limit: 200, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if next == nil || *next == "" || len(items) == 0 {
			break
		}
		cursor = *next
	}
	if len(all) > compactMaxMessages {
		all = all[:compactMaxMessages]
	}
	return all, nil
}

// Compact serves POST /api/v1/sessions/{id}/compact (docs/API.md §6.8): it
// summarizes the session through the model into a new continuation session
// linked by parent_session_id, seeded with the summary as its first message.
// The summarization call is recorded as a completed run on the source session
// so the Context panel telemetry keeps matching the runs table.
func (h *ChatHandler) Compact(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sessionID := chi.URLParam(r, "id")

	var body compactRequestBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
		return
	}

	session, err := h.deps.Queries.GetSession(ctx, sessionID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Session not found", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
		return
	}
	if session.Kind == "force" {
		writeError(w, http.StatusBadRequest, CodeValidationError, "Force sessions cannot be compacted", nil)
		return
	}

	// --- Resolve provider + key + model --------------------------------------
	providerID := ""
	if session.ProviderID != nil {
		providerID = *session.ProviderID
	}
	if strings.TrimSpace(body.ProviderID) != "" {
		providerID = strings.TrimSpace(body.ProviderID)
	}
	var provider *db.Provider
	if providerID != "" {
		p, perr := h.deps.Queries.GetProvider(ctx, providerID)
		if perr != nil {
			if errors.Is(perr, db.ErrNotFound) {
				writeError(w, http.StatusNotFound, CodeNotFound, "Provider not found", nil)
				return
			}
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
			return
		}
		provider = p
	} else {
		items, _, lerr := h.deps.Queries.ListProviders(ctx, db.ListParams{Limit: 200})
		if lerr != nil {
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
			return
		}
		if len(items) == 0 {
			writeError(w, http.StatusUnprocessableEntity, CodeUnprocessable, "No provider is configured; add a provider first", nil)
			return
		}
		provider = &items[0]
		for i := range items {
			if items[i].IsDefault {
				provider = &items[i]
				break
			}
		}
	}
	if provider.APIKeyEncrypted == nil || *provider.APIKeyEncrypted == "" {
		writeError(w, http.StatusUnprocessableEntity, CodeUnprocessable, "Provider has no API key configured", nil)
		return
	}
	if h.deps.Secrets == nil || !h.deps.Secrets.Available() {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Keyring unavailable — API key cannot be read", nil)
		return
	}
	apiKey, derr := h.deps.Secrets.Decrypt(*provider.APIKeyEncrypted)
	if derr != nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Stored API key could not be decrypted", nil)
		return
	}
	modelID := session.ModelID
	if session.ProviderID == nil || *session.ProviderID != provider.ID {
		modelID = provider.DefaultModel
	}
	if strings.TrimSpace(body.ModelID) != "" {
		modelID = strings.TrimSpace(body.ModelID)
	}
	if modelID == "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, "model_id must not be empty", nil)
		return
	}
	if h.deps.Orchestrator == nil || h.deps.Orchestrator.Client() == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Model client unavailable", nil)
		return
	}

	// --- Load the transcript ---------------------------------------------------
	stored, lerr := h.loadAllMessages(ctx, session.ID)
	if lerr != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
		return
	}
	if len(stored) == 0 {
		writeError(w, http.StatusBadRequest, CodeValidationError, "Session has no messages to compact", nil)
		return
	}

	// --- One active turn per session (chat or compact) -------------------------
	h.mu.Lock()
	if h.active[session.ID] {
		h.mu.Unlock()
		writeError(w, http.StatusConflict, CodeConflict, "A run is already active for this session", nil)
		return
	}
	h.active[session.ID] = true
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.active, session.ID)
		h.mu.Unlock()
	}()

	// Text attachments referenced by stored user messages are re-enriched
	// (best effort, like chat history); images are never sent to the summarizer.
	resolve := func(callCtx context.Context, ids []string) ([]agent.TextAttachment, []agent.ImagePart) {
		if h.deps.Attachments == nil {
			return nil, nil
		}
		items, rerr := h.deps.Attachments.ResolveForChat(callCtx, session.ID, ids)
		if rerr != nil {
			return nil, nil
		}
		return buildModelAttachments(items, false)
	}
	history := historyFromStored(ctx, stored, resolve)

	// --- Summarize ---------------------------------------------------------------
	run := &db.RunRecord{
		ID:         newMessageID("run"),
		SessionID:  session.ID,
		ProviderID: ptr(provider.ID),
		ModelID:    modelID,
		Status:     "running",
	}
	if rerr := h.deps.Queries.CreateRun(ctx, run); rerr != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
		return
	}
	started := time.Now()
	res, compactErr := agent.Compact(ctx, h.deps.Orchestrator.Client(), agent.CompactRequest{
		BaseURL:         provider.BaseURL,
		APIKey:          apiKey,
		Model:           modelID,
		ReasoningEffort: session.ReasoningEffort,
		Messages:        history,
	})
	durationMS := int(time.Since(started).Milliseconds())
	tokensUsed := res.Usage.InputTokens + res.Usage.OutputTokens
	tokensPerSec := 0.0
	if durationMS > 0 && res.Usage.OutputTokens > 0 {
		tokensPerSec = float64(res.Usage.OutputTokens) / (float64(durationMS) / 1000.0)
	}
	run.InputTokens = res.Usage.InputTokens
	run.OutputTokens = res.Usage.OutputTokens
	run.CacheReadTokens = res.Usage.CacheReadTokens
	run.CacheCreationTokens = res.Usage.CacheCreationTokens
	if tokensUsed > 0 {
		ct := tokensUsed
		run.ContextTokens = &ct
	}
	run.TokensPerSec = tokensPerSec
	run.DurationMS = durationMS
	run.ContextLimit = h.resolveContextLimit(provider.ID, modelID)
	if compactErr != nil {
		code := CodeServiceUnavailable
		if ctx.Err() != nil {
			code = "aborted"
		}
		run.Status = "failed"
		run.ErrorCode = &code
		_ = h.deps.Queries.FinishRun(context.Background(), run)
		if ctx.Err() != nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Compaction was aborted", nil)
			return
		}
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable,
			"Could not summarize the conversation: "+compactErr.Error(), nil)
		return
	}
	run.Status = "completed"
	if ferr := h.deps.Queries.FinishRun(context.Background(), run); ferr != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
		return
	}

	// --- Create the continuation session + summary message ---------------------
	now := time.Now().UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
	parentID := session.ID
	cont := &db.Session{
		ID:              newMessageID("sess"),
		WorkspaceID:     session.WorkspaceID,
		Kind:            session.Kind,
		ProviderID:      ptr(provider.ID),
		Title:           continuationTitle(session.Title),
		ModelID:         modelID,
		Mode:            session.Mode,
		ReasoningEffort: session.ReasoningEffort,
		PermissionMode:  session.PermissionMode,
		ParentSessionID: &parentID,
		ModelRolesJSON:  services.ModelRolesForCopy(session.Kind, session.ModelRolesJSON, provider.ID, modelID),
		CreatedAt:       now,
		UpdatedAt:       now,
		LastActivityAt:  now,
	}
	if cerr := h.deps.Queries.CreateSession(ctx, cont); cerr != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
		return
	}
	summaryContent := agent.CompactSummaryMessage(res.Summary)
	summaryParts, _ := json.Marshal([]storedPart{{Type: "text", Text: summaryContent}})
	summaryMsg := &db.Message{
		ID:        newMessageID("msg"),
		SessionID: cont.ID,
		Role:      "user",
		Content:   summaryContent,
		PartsJSON: ptr(string(summaryParts)),
		CreatedAt: now,
	}
	if merr := h.deps.Queries.InsertMessage(ctx, summaryMsg); merr != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
		return
	}

	// Mark the source session compacted and account the summarization tokens
	// on it, so its total_tokens stays equal to the sum of its runs.
	compactedAt := now
	session.CompactedAt = &compactedAt
	session.TotalTokens += tokensUsed
	session.LastActivityAt = now
	_ = h.deps.Queries.UpdateSession(context.Background(), session)

	resp := map[string]any{
		"session_id":              session.ID,
		"continuation_session_id": cont.ID,
		"summary_message_id":      summaryMsg.ID,
		"tokens_used":             tokensUsed,
	}
	if h.deps.Sessions != nil {
		if dto, gerr := h.deps.Sessions.Get(ctx, cont.ID); gerr == nil {
			resp["session"] = dto
		}
	}
	if _, ok := resp["session"]; !ok {
		// Fallback shape if the session service is not wired (tests): mirror
		// the public SessionDTO fields the web client needs.
		resp["session"] = map[string]any{
			"id":                cont.ID,
			"workspace_id":      cont.WorkspaceID,
			"kind":              cont.Kind,
			"provider_id":       cont.ProviderID,
			"title":             cont.Title,
			"model_id":          cont.ModelID,
			"mode":              cont.Mode,
			"reasoning_effort":  cont.ReasoningEffort,
			"permission_mode":   cont.PermissionMode,
			"total_tokens":      0,
			"total_cost_usd":    0.0,
			"last_activity_at":  cont.LastActivityAt,
			"created_at":        cont.CreatedAt,
			"updated_at":        cont.UpdatedAt,
			"parent_session_id": cont.ParentSessionID,
			"compacted_at":      cont.CompactedAt,
			"allowed_roles":     agent.AllowedRolesForKind(cont.Kind),
			"model_roles":       services.SessionModelRolesDTO(cont.Kind, cont.ModelRolesJSON, cont.ProviderID, cont.ModelID),
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

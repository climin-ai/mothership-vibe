package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// ChatDeps are the dependencies of the POST /api/v1/chat handler.
type ChatDeps struct {
	Queries      *db.Queries
	Secrets      *secrets.Store
	Providers    *services.ProviderService
	Orchestrator *agent.Orchestrator
	Registry     *tools.Registry
	// Approvals is the approval gate (nil → a default manager).
	Approvals *policy.ApprovalManager
	// Policy is the deployment policy configuration (shell toggle, …).
	Policy policy.Config
	// Rules is the ruleset applied to every tool call (optional).
	Rules policy.RuleSet
	// Plans owns the Vibe plan proposals (nil disables plan storage — the
	// turn's plan block then just falls back to the message text).
	Plans *services.PlansService
	// Questions owns ask_user question persistence and pause/resume (VB-11).
	Questions *services.QuestionsService
	// Settings, when set, supplies the live shell toggle (Settings → Shell &
	// Sandbox) instead of the static Policy.ShellEnabled.
	Settings *services.SettingsService
	// Snapshots, when set, captures a per-turn git snapshot before each code
	// turn so the turn can be reverted (POST /workspaces/{id}/revert).
	Snapshots *services.SnapshotService
	// Attachments resolves data-attachment references in chat messages (text
	// inlined into the prompt, images for vision models).
	Attachments *services.AttachmentsService
	// Sessions, when set, supplies the continuation SessionDTO returned by
	// POST /sessions/{id}/compact.
	Sessions *services.SessionService
	// Safety runs the VB-5 ship-review scan/audit (nil → audit route errors).
	Safety *services.SafetyService
	// Reports persists final MR-16 reports for human review (nil → roles turns
	// do not emit a report and the report routes return 503).
	Reports *services.ReportsService
	// FallbackBreaker optionally shares the Phase 9 MR-2 per-provider circuit
	// breaker across handlers (nil → NewChatHandler creates a 5-minute one).
	FallbackBreaker *agent.ProviderBreaker
}

// ChatHandler serves POST /api/v1/chat: one streaming agent turn, and
// POST /api/v1/runs/{id}/approvals: answers to the approval gate.
type ChatHandler struct {
	deps ChatDeps
	mu   sync.Mutex
	// active guards one running turn per session (409 CONFLICT otherwise).
	active map[string]bool
	// approvalMu serializes approval decisions (find → remember grant →
	// resolve) so a grant is persisted before the waiting run continues.
	approvalMu sync.Mutex
	// guidanceMu guards doom-loop guidance (try another approach / hint / stop)
	// attached to a pending approval decision (vibe.md VB-8).
	guidanceMu sync.Mutex
	guidance   map[string]approvalGuidance
	// fallbackBreaker is the shared per-provider five-minute circuit breaker
	// used by the explicitly selected Fallback role (Phase 9 MR-2).
	fallbackBreaker *agent.ProviderBreaker
}

type approvalGuidance struct {
	Action string
	Hint   string
}

func guidanceKey(runID, toolCallID string) string {
	return runID + "\x00" + toolCallID
}

func (h *ChatHandler) setApprovalGuidance(runID, toolCallID string, g approvalGuidance) {
	h.guidanceMu.Lock()
	defer h.guidanceMu.Unlock()
	if h.guidance == nil {
		h.guidance = make(map[string]approvalGuidance)
	}
	h.guidance[guidanceKey(runID, toolCallID)] = g
}

func (h *ChatHandler) takeApprovalGuidance(runID, toolCallID string) approvalGuidance {
	h.guidanceMu.Lock()
	defer h.guidanceMu.Unlock()
	key := guidanceKey(runID, toolCallID)
	g := h.guidance[key]
	delete(h.guidance, key)
	return g
}

func (h *ChatHandler) clearApprovalGuidance(runID string) {
	h.guidanceMu.Lock()
	defer h.guidanceMu.Unlock()
	for key := range h.guidance {
		if strings.HasPrefix(key, runID+"\x00") {
			delete(h.guidance, key)
		}
	}
}

func NewChatHandler(deps ChatDeps) *ChatHandler {
	if deps.Approvals == nil {
		deps.Approvals = policy.NewApprovalManager(policy.DefaultApprovalTimeout)
	}
	breaker := deps.FallbackBreaker
	if breaker == nil {
		breaker = agent.NewProviderBreaker(agent.DefaultFallbackBreakerTTL)
	}
	return &ChatHandler{deps: deps, active: make(map[string]bool), fallbackBreaker: breaker}
}

type uiPart struct {
	Type string          `json:"type"`
	Text string          `json:"text"`
	Data json.RawMessage `json:"data,omitempty"`
}

type uiMessage struct {
	ID    string   `json:"id"`
	Role  string   `json:"role"`
	Parts []uiPart `json:"parts"`
}

type chatRequestBody struct {
	SessionID       string  `json:"session_id"`
	WorkspaceID     *string `json:"workspace_id"`
	ProviderID      *string `json:"provider_id"`
	ModelID         *string `json:"model_id"`
	Mode            *string `json:"mode"`
	ReasoningEffort *string `json:"reasoning_effort"`
	PermissionMode  *string `json:"permission_mode"`
	// Phase 9 MR-1: validated per-turn role override and direct-executor flag.
	ModelRoles  agent.ModelRolesOption `json:"model_roles"`
	SkipPlanner bool                   `json:"skip_planner"`
	// Phase 9 MR-3: pause after a validated planning Brief for optional review.
	BriefReview bool `json:"brief_review"`

	// VB-9 Explain mode: forces this turn to read_only (Go decides) and adds
	// the beginner explanation contract to the dynamic system prompt.
	Explain  bool        `json:"explain"`
	Messages []uiMessage `json:"messages"`
}

// storedPart is one UIMessage part stored in messages.parts_json for
// assistant messages (AI SDK v5 shapes) so the UI can replay tool cards,
// notices and validated planning Briefs, and history can be rebuilt.
type storedPart struct {
	Type       string          `json:"type"` // "text", "tool-<name>", "data-citation", or "data-compact"
	Text       string          `json:"text,omitempty"`
	ToolCallID string          `json:"toolCallId,omitempty"`
	State      string          `json:"state,omitempty"` // output-available | output-error
	Input      json.RawMessage `json:"input,omitempty"`
	Output     json.RawMessage `json:"output,omitempty"`
	ErrorText  string          `json:"errorText,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
}

// modelContent renders a stored tool part back into the model-facing tool
// message content (mirrors agent.toolMessageContent).
func storedPartContent(p storedPart) string {
	if p.State == "output-error" {
		return p.ErrorText
	}
	var tr tools.ToolResult
	if len(p.Output) > 0 && json.Unmarshal(p.Output, &tr) == nil {
		switch {
		case tr.Blocked != "":
			return fmt.Sprintf("blocked (%s): %s", tr.Blocked, tr.Output)
		case !tr.OK:
			return "error: " + tr.Output
		case tr.Truncated:
			return tr.Output + "\n[truncated]"
		default:
			return tr.Output
		}
	}
	return ""
}

var (
	validEfforts = map[string]bool{"default": true, "minimal": true, "low": true, "medium": true, "high": true, "max": true}
	validModes   = map[string]bool{"build": true, "plan": true, "next": true, "ask": true}
	validPerms   = map[string]bool{"folder_jail": true, "read_only": true, "extended_path": true, "full_disk": true}
)

func newMessageID(prefix string) string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

// lastUserText extracts the text of the last user message in the request.
func lastUserText(messages []uiMessage) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "user" {
			continue
		}
		var b strings.Builder
		for _, p := range messages[i].Parts {
			if p.Type == "text" && p.Text != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(p.Text)
			}
		}
		return strings.TrimSpace(b.String())
	}
	return ""
}

// attachmentResolver resolves attachment ids into model-facing text and image
// parts (text attachments are inlined, images only for vision models).
type attachmentResolver func(ctx context.Context, ids []string) ([]agent.TextAttachment, []agent.ImagePart)

// attachmentRefsFromParts extracts the attachment ids referenced by a user
// message's data-attachment parts, in order.
func attachmentRefsFromParts(parts []uiPart) ([]string, error) {
	var ids []string
	for _, p := range parts {
		if p.Type != "data-attachment" {
			continue
		}
		var data struct {
			ID string `json:"id"`
		}
		if len(p.Data) == 0 || json.Unmarshal(p.Data, &data) != nil || strings.TrimSpace(data.ID) == "" {
			return nil, fmt.Errorf("malformed data-attachment part: an attachment id is required")
		}
		ids = append(ids, strings.TrimSpace(data.ID))
	}
	return ids, nil
}

// lastUserAttachmentRefs returns the attachment ids referenced by the last
// user message.
func lastUserAttachmentRefs(messages []uiMessage) ([]string, error) {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "user" {
			continue
		}
		return attachmentRefsFromParts(messages[i].Parts)
	}
	return nil, nil
}

// buildModelAttachments splits resolved attachments into prompt text blocks
// and (for vision models only) inline image parts.
func buildModelAttachments(items []services.ChatAttachment, vision bool) ([]agent.TextAttachment, []agent.ImagePart) {
	var texts []agent.TextAttachment
	var images []agent.ImagePart
	for _, item := range items {
		if item.Record.Kind == "image" {
			if vision {
				images = append(images, agent.ImagePart{MediaType: item.Record.MediaType, Data: item.Data})
			}
			continue
		}
		text, truncated := item.ModelText()
		texts = append(texts, agent.TextAttachment{
			Name:      item.Record.OriginalName,
			MediaType: item.Record.MediaType,
			Text:      text,
			Truncated: truncated,
		})
	}
	return texts, images
}

// Resolve both controls from the same catalog. An old session's effort
// must not carry over to a model that no longer advertises that level.
func (h *ChatHandler) modelControls(ctx context.Context, provider *db.Provider, modelID, effort string) (bool, string) {
	if h.deps.Providers != nil && provider.ID != "" {
		mctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if res, err := h.deps.Providers.Models(mctx, provider.ID, false); err == nil {
			for _, m := range res.Models {
				if m.ID == modelID {
					for _, level := range m.ReasoningLevels {
						if effort == level {
							return m.SupportsVision, effort
						}
					}
					return m.SupportsVision, "default"
				}
			}
		}
	}
	return provider.SupportsVision, "default"
}

// historyFromDB rebuilds the conversation history from stored messages. User
// messages that reference attachments are re-enriched (resolve may be nil).
func (h *ChatHandler) historyFromDB(ctx context.Context, sessionID string, resolve attachmentResolver) ([]agent.Message, error) {
	stored, _, err := h.deps.Queries.ListMessages(ctx, sessionID, db.ListParams{Limit: 200})
	if err != nil {
		return nil, err
	}
	return historyFromStored(ctx, stored, resolve), nil
}

// historyFromStored converts stored messages into the model-facing history:
// user text (with attachments re-enriched when resolve is set), assistant
// text, and assistant tool calls paired with their tool results.
func historyFromStored(ctx context.Context, stored []db.Message, resolve attachmentResolver) []agent.Message {
	history := make([]agent.Message, 0, len(stored)*2)
	for _, m := range stored {
		switch m.Role {
		case "user":
			content := m.Content
			var images []agent.ImagePart
			if resolve != nil && m.PartsJSON != nil && strings.TrimSpace(*m.PartsJSON) != "" {
				var parts []uiPart
				if json.Unmarshal([]byte(*m.PartsJSON), &parts) == nil {
					if ids, aerr := attachmentRefsFromParts(parts); aerr == nil && len(ids) > 0 {
						texts, imgs := resolve(ctx, ids)
						content = agent.UserContentWithAttachments(content, texts)
						images = imgs
					}
				}
			}
			history = append(history, agent.Message{Role: "user", Content: content, Images: images})
		case "assistant":
			var parts []storedPart
			if m.PartsJSON != nil && strings.TrimSpace(*m.PartsJSON) != "" {
				_ = json.Unmarshal([]byte(*m.PartsJSON), &parts)
			}
			var toolCalls []agent.ToolCall
			var toolMsgs []agent.Message
			for _, p := range parts {
				if !strings.HasPrefix(p.Type, "tool-") {
					continue
				}
				name := strings.TrimPrefix(p.Type, "tool-")
				args := string(p.Input)
				if !json.Valid(p.Input) || args == "" {
					args = "{}"
				}
				toolCalls = append(toolCalls, agent.ToolCall{
					ID:       p.ToolCallID,
					Type:     "function",
					Function: agent.FunctionCall{Name: name, Arguments: args},
				})
				toolMsgs = append(toolMsgs, agent.Message{Role: "tool", ToolCallID: p.ToolCallID, Content: storedPartContent(p)})
			}
			if len(toolCalls) > 0 {
				history = append(history, agent.Message{Role: "assistant", Content: m.Content, ToolCalls: toolCalls})
				history = append(history, toolMsgs...)
			} else if strings.TrimSpace(m.Content) != "" {
				history = append(history, agent.Message{Role: "assistant", Content: m.Content})
			}
		}
	}
	return history
}

// ServeHTTP handles POST /api/v1/chat.
func (h *ChatHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "Method not allowed", nil)
		return
	}
	ctx := r.Context()

	var body chatRequestBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
		return
	}
	if strings.TrimSpace(body.SessionID) == "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, "session_id is required", nil)
		return
	}
	promptText := lastUserText(body.Messages)
	attachmentIDs, attachErr := lastUserAttachmentRefs(body.Messages)
	if attachErr != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, attachErr.Error(), nil)
		return
	}
	if promptText == "" && len(attachmentIDs) == 0 {
		writeError(w, http.StatusBadRequest, CodeValidationError, "A user message with text or an attachment is required", nil)
		return
	}

	session, err := h.deps.Queries.GetSession(ctx, body.SessionID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Session not found", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
		return
	}

	// --- Resolve attachments (session-scoped, ready, caps) --------------------
	var resolvedAttachments []services.ChatAttachment
	if len(attachmentIDs) > 0 {
		if h.deps.Attachments == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Attachment service unavailable", nil)
			return
		}
		resolvedAttachments, attachErr = h.deps.Attachments.ResolveForChat(ctx, session.ID, attachmentIDs)
		if attachErr != nil {
			writeServiceError(w, attachErr)
			return
		}
	}

	// --- Resolve workspace / mode / permission / effort -----------------------
	var workspace *db.Workspace
	mode := session.Mode
	if body.Mode != nil && strings.TrimSpace(*body.Mode) != "" {
		mode = strings.TrimSpace(*body.Mode)
	}
	switch session.Kind {
	case "chat":
		if body.WorkspaceID != nil && strings.TrimSpace(*body.WorkspaceID) != "" {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Chat sessions cannot target a workspace", nil)
			return
		}
		if mode != "chat" {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Chat sessions only support mode chat", nil)
			return
		}
	case "code":
		if session.WorkspaceID == nil {
			writeError(w, http.StatusUnprocessableEntity, CodeUnprocessable, "Session has no workspace", nil)
			return
		}
		if body.WorkspaceID != nil && strings.TrimSpace(*body.WorkspaceID) != "" && strings.TrimSpace(*body.WorkspaceID) != *session.WorkspaceID {
			writeError(w, http.StatusBadRequest, CodeValidationError, "workspace_id does not match the session", nil)
			return
		}
		if mode == "chat" || mode == "force" {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Code sessions use mode build, plan, next or ask", nil)
			return
		}
		if !validModes[mode] {
			writeError(w, http.StatusBadRequest, CodeValidationError, "mode must be build, plan, next or ask", nil)
			return
		}
		ws, werr := h.deps.Queries.GetWorkspace(ctx, *session.WorkspaceID)
		if werr != nil {
			if errors.Is(werr, db.ErrNotFound) {
				writeError(w, http.StatusNotFound, CodeNotFound, "Workspace not found", nil)
				return
			}
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
			return
		}
		workspace = ws
	case "vibe":
		// VB-0: the Vibe profile — workspace required (like Code), the guided
		// flow picks plan/build/ask itself, and Go refuses everything the UI
		// merely hides (Force, permission widening, build before approval).
		if session.WorkspaceID == nil {
			writeError(w, http.StatusUnprocessableEntity, CodeUnprocessable, "Session has no workspace", nil)
			return
		}
		if body.WorkspaceID != nil && strings.TrimSpace(*body.WorkspaceID) != "" && strings.TrimSpace(*body.WorkspaceID) != *session.WorkspaceID {
			writeError(w, http.StatusBadRequest, CodeValidationError, "workspace_id does not match the session", nil)
			return
		}
		vibeProfile, vibeErr := agent.ForKind("vibe")
		if vibeErr != nil || !vibeProfile.AllowsMode(mode) {
			writeError(w, http.StatusBadRequest, CodeValidationError,
				"Vibe sessions use mode plan, build or ask", nil)
			return
		}
		if mode == "build" && session.PlanApprovedAt == nil {
			writeError(w, http.StatusConflict, CodeConflict,
				"Approve a plan before building (Vibe mode)", nil)
			return
		}
		ws, werr := h.deps.Queries.GetWorkspace(ctx, *session.WorkspaceID)
		if werr != nil {
			if errors.Is(werr, db.ErrNotFound) {
				writeError(w, http.StatusNotFound, CodeNotFound, "Workspace not found", nil)
				return
			}
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
			return
		}
		workspace = ws
	case "force":
		writeError(w, http.StatusConflict, CodeConflict, "Force sessions run through the Force runtime", nil)
		return
	default:
		writeError(w, http.StatusBadRequest, CodeValidationError, "Unsupported session kind", nil)
		return
	}

	permission := session.PermissionMode
	if body.PermissionMode != nil && strings.TrimSpace(*body.PermissionMode) != "" {
		permission = strings.TrimSpace(*body.PermissionMode)
	}
	if !validPerms[permission] {
		writeError(w, http.StatusBadRequest, CodeValidationError, "permission_mode must be folder_jail, read_only, extended_path or full_disk", nil)
		return
	}
	if session.Kind == "chat" {
		// Chat Mode has no workspace and hides the permission selector; the only
		// tool (web_fetch) is read-only, so no permission mode ever widens or
		// prompts a chat turn.
		permission = string(policy.ModeReadOnly)
	}
	if session.Kind == "vibe" {
		// Vibe rule 1: folder jail only, whatever the request says.
		permission = "folder_jail"
	}
	if body.Explain {
		// VB-9: Explain mode always runs read-only in Go — the model cannot
		// write files or run commands for an explain turn, whatever the
		// session, mode or requested permission.
		permission = string(policy.ModeReadOnly)
	}
	effort := session.ReasoningEffort
	if body.ReasoningEffort != nil && strings.TrimSpace(*body.ReasoningEffort) != "" {
		effort = strings.TrimSpace(*body.ReasoningEffort)
	}
	if !validEfforts[effort] {
		writeError(w, http.StatusBadRequest, CodeValidationError, "reasoning_effort must be default, minimal, low, medium, high or max", nil)
		return
	}

	// --- Resolve provider + key + model --------------------------------------
	providerID := ""
	if session.ProviderID != nil {
		providerID = *session.ProviderID
	}
	if body.ProviderID != nil && strings.TrimSpace(*body.ProviderID) != "" {
		providerID = strings.TrimSpace(*body.ProviderID)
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
		if lerr != nil || len(items) == 0 {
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
	if body.ModelID != nil && strings.TrimSpace(*body.ModelID) != "" {
		modelID = strings.TrimSpace(*body.ModelID)
	}

	// Phase 9 MR-1: validate optional per-turn model role overrides and
	// skip_planner before any run row or provider call (422 on invalid/unsupported).
	if rerr := services.ValidateChatRoleOverrides(ctx, h.deps.Queries, session.Kind, body.ModelRoles, body.SkipPlanner, body.BriefReview, provider.ID, modelID); rerr != nil {
		writeServiceError(w, rerr)
		return
	}
	// Phase 9 MR-2: the effective role map for this turn (explicit override or
	// stored Code roles) decides whether an explicitly selected Fallback runs.
	effectiveRoles, roleErr := services.EffectiveChatModelRoles(ctx, h.deps.Queries, session.Kind, session.ModelRolesJSON, body.ModelRoles)
	if roleErr != nil {
		writeServiceError(w, roleErr)
		return
	}

	// --- Vision gate: images need a vision-capable model ----------------------
	vision, effort := h.modelControls(ctx, provider, modelID, effort)
	for _, item := range resolvedAttachments {
		if item.Record.Kind == "image" && !vision {
			writeError(w, http.StatusUnprocessableEntity, CodeUnprocessable,
				fmt.Sprintf("%s does not support image attachments — remove the images or switch to a vision model", modelID), nil)
			return
		}
	}

	// --- One active run per session ------------------------------------------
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

	// --- Build history + prompt ----------------------------------------------
	// History attachments are best-effort (deleted/unavailable ones are
	// skipped); the current turn's attachments were validated strictly above.
	resolveForHistory := func(callCtx context.Context, ids []string) ([]agent.TextAttachment, []agent.ImagePart) {
		if h.deps.Attachments == nil {
			return nil, nil
		}
		items, rerr := h.deps.Attachments.ResolveForChat(callCtx, session.ID, ids)
		if rerr != nil {
			return nil, nil
		}
		return buildModelAttachments(items, vision)
	}
	history, herr := h.historyFromDB(ctx, session.ID, resolveForHistory)
	if herr != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
		return
	}
	// The model-facing user message carries the text attachments inline and,
	// for vision models, the normalized images as content parts. The stored
	// message keeps the plain prompt text; its parts_json keeps the references
	// so later turns re-resolve the same attachments.
	// If the user sent a normal message while a previous ask_user question was
	// still pending (e.g. after a restart or collapsing the card), mark it
	// skipped and inform the model.
	skippedPendingNote := ""
	if h.deps.Questions != nil {
		if n, serr := h.deps.Questions.SkipPendingForSession(ctx, session.ID); serr == nil && n > 0 {
			skippedPendingNote = "\n\n[Note: The user skipped your previous pending question(s) and sent a new message. Proceed with your recommended options where needed.]"
		}
	}
	modelPromptText := promptText + skippedPendingNote
	currentTexts, currentImages := buildModelAttachments(resolvedAttachments, vision)
	history = append(history, agent.Message{
		Role:    "user",
		Content: agent.UserContentWithAttachments(modelPromptText, currentTexts),
		Images:  currentImages,
	})
	// SessionStart fires only on the first invocation of a session (no stored
	// messages yet).
	sessionStart := len(history) == 1

	workspaceRoot := ""
	workspaceName := ""
	branch := ""
	isGit := false
	toolNames := h.deps.Registry.Names()
	agentsMD := ""
	if workspace != nil {
		workspaceRoot = workspace.LocalPath
		workspaceName = workspace.Name
		branch = workspace.DefaultBranch
		isGit = workspace.IsGitRepo
		agentsMD = agent.LoadAgentsMD(workspaceRoot, 0)
	}
	// The kind's profile picks the prompt's tool list and the loop bound
	// (vibe.md VB-0: one engine, three profiles — no mode-name branching).
	if profile, profileErr := agent.ForKind(session.Kind); profileErr == nil && len(profile.ToolNames) > 0 {
		toolNames = profile.ToolNames
	}
	askLevel := ""
	questionCap := tools.DefaultQuestionCap
	if session.Kind != "chat" {
		if h.deps.Settings != nil {
			snap := h.deps.Settings.Snapshot()
			askLevel = snap.AskLevel
			if snap.QuestionMaxPerRun > 0 {
				questionCap = snap.QuestionMaxPerRun
			}
		}
		if session.Kind == "vibe" {
			// Vibe mode is fixed at "Ask a lot" (vibe.md VB-0 / VB-11).
			askLevel = "ask_a_lot"
		} else if askLevel == "" {
			askLevel = "balanced"
		}
	}
	sessionTokenBudget := 0
	if h.deps.Settings != nil {
		sessionTokenBudget = h.deps.Settings.Snapshot().SessionTokenBudget
	}
	decisionsLog := ""
	if h.deps.Questions != nil && session.Kind != "chat" {
		if decisions, derr := h.deps.Questions.DecisionsForSession(ctx, session.ID); derr == nil {
			decisionsLog = services.FormatDecisionsPrompt(decisions)
		}
	}
	staticPrompt, dynamicPrompt := agent.BuildSystemPrompt(agent.PromptOptions{
		WorkspacePath:  workspaceRoot,
		WorkspaceName:  workspaceName,
		IsGitRepo:      isGit,
		Branch:         branch,
		Mode:           mode,
		PermissionMode: permission,
		ToolNames:      toolNames,
		AgentsMD:       agentsMD,
		SessionKind:    session.Kind,
		AskLevel:       askLevel,
		QuestionCap:    questionCap,
		DecisionsLog:   decisionsLog,
		Explain:        body.Explain,
		Now:            time.Now(),
	})
	systemPrompt := agent.CombinedSystemPrompt(staticPrompt, dynamicPrompt)
	// VB-2: an approved plan rides the dynamic prompt with step progress, so
	// build turns follow it step by step.
	if h.deps.Plans != nil && !body.Explain {
		if approvedPlan, planErr := h.deps.Plans.ApprovedPlan(ctx, session.ID); planErr == nil && approvedPlan != nil {
			systemPrompt += h.deps.Plans.InjectApprovedPrompt(approvedPlan)
		}
	}

	var toolSpecs []agent.ToolSpec
	maxSteps := 0
	// One engine, three profiles (vibe.md VB-0): the tool set and step limit
	// come from the kind's profile, not a mode-name switch.
	if profile, profileErr := agent.ForKind(session.Kind); profileErr == nil {
		names := profile.ToolNames
		if len(names) == 0 {
			names = h.deps.Registry.Names()
		}
		toolSpecs = agent.DefaultToolSpecs(names)
		maxSteps = profile.MaxSteps
	}

	// --- Persist the user message + create the run ----------------------------
	// Timestamps are assigned 1 ms apart so chronological replay (created_at
	// ASC, id ASC) is deterministic even when several rows are written in the
	// same millisecond.
	msgBase := time.Now().UTC().Truncate(time.Millisecond)
	msgSeq := 0
	nextStamp := func() string {
		t := msgBase.Add(time.Duration(msgSeq) * time.Millisecond)
		msgSeq++
		return t.Format("2006-01-02T15:04:05.000Z")
	}
	userPartsJSON, _ := json.Marshal(body.Messages[len(body.Messages)-1].Parts)
	userMsg := &db.Message{
		ID:        newMessageID("msg"),
		SessionID: session.ID,
		Role:      "user",
		Content:   promptText,
		PartsJSON: ptr(string(userPartsJSON)),
		CreatedAt: nextStamp(),
	}
	if err := h.deps.Queries.InsertMessage(ctx, userMsg); err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
		return
	}

	run := &db.RunRecord{
		ID:         newMessageID("run"),
		SessionID:  session.ID,
		ProviderID: ptr(provider.ID),
		ModelID:    modelID,
		Status:     "running",
	}
	if err := h.deps.Queries.CreateRun(ctx, run); err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
		return
	}
	// Assistant messages are linked to the run.
	runID := run.ID

	// --- Stream the turn -------------------------------------------------------
	emitter := agent.NewEmitter(w)
	emitter.Start()
	emitter.DataRun(map[string]any{"run_id": run.ID, "status": "running"})

	started := time.Now()
	// stepResults collects each tool call result so the assistant message's
	// parts_json can rebuild the tool round-trip for history.
	type pendingTool struct {
		id, name, args string
		result         string
		toolResult     tools.ToolResult
	}
	pending := map[string]*pendingTool{}
	order := []string{}
	// pendingRows maps a tool_call id to the tool_calls row created while its
	// approval was pending; the tool_result event finishes that row.
	pendingRows := map[string]string{}
	// repeatCounts tracks consecutive identical failures per tool+args for the
	// doom-loop prompt.
	repeatCounts := map[string]int{}
	approvalMode := policy.PermissionMode(permission)
	if mode == "plan" {
		// VB-2: Plan mode is truly read-only — every tool call evaluates as if
		// the permission mode were read_only, so writes and shell come back
		// with the normal POLICY_BLOCKED result. Reuses the policy engine's
		// existing read-only mode; no new check.
		approvalMode = policy.ModeReadOnly
	}
	policyConfig := h.deps.Policy
	if h.deps.Settings != nil {
		policyConfig.ShellEnabled = h.deps.Settings.Snapshot().ShellEnabled
	}
	if session.Kind == "vibe" {
		// Vibe rule 6 (vibe.md): commands run only when a sandbox layer is
		// active — without one, Vibe mode refuses shell execution entirely.
		sandboxed := false
		if h.deps.Registry != nil {
			plan, _ := h.deps.Registry.ShellStatus()
			sandboxed = len(plan.Layers) > 0
		}
		if !sandboxed {
			policyConfig.ShellEnabled = false
		}
	}

	// Lifecycle hooks come from the workspace's hooks.json and are re-read on
	// every run so edits take effect without a restart. They execute shell
	// commands, so they are gated like run_command:
	//   - hooks only load when shell execution is enabled and the session is
	//     not read-only;
	//   - the file is opened with O_NOFOLLOW (a symlink or special file is
	//     refused) and a malformed file fails open with no hooks;
	//   - the user must approve the exact SHA-256 of the file contents through
	//     the normal approval card; "remember for session" binds the grant to
	//     that hash, so editing hooks.json re-prompts;
	//   - approved hooks run inside the same kernel sandbox as run_command.
	var hooks *policy.HookSet
	if workspaceRoot != "" && session.Kind != "chat" {
		hs, hookErr := policy.LoadHooks(filepath.Join(workspaceRoot, policy.HookFile))
		switch {
		case hookErr != nil:
			slog.Warn("hooks.json could not be loaded — hooks disabled for this run", "workspace", workspaceRoot, "error", hookErr)
		case hs.Len() == 0:
			// No hooks configured.
		case !policyConfig.ShellEnabled:
			slog.Info("hooks.json ignored — shell execution is disabled", "workspace", workspaceRoot)
		case approvalMode == policy.ModeReadOnly:
			slog.Info("hooks.json ignored — read-only session", "workspace", workspaceRoot)
		default:
			if h.deps.Registry == nil {
				break
			}
			plan, _ := h.deps.Registry.ShellStatus()
			if plan.Err != "" {
				slog.Warn("hooks.json skipped — sandbox unavailable", "workspace", workspaceRoot, "error", plan.Err)
				break
			}
			resource := policy.HookFile + " sha256:" + hs.Hash
			reason := fmt.Sprintf(
				"This workspace's hooks.json runs %d shell command(s) on this machine. Approve only if you trust this repository.",
				hs.Len(),
			)
			approved := false
			for _, grant := range h.sessionGrants(ctx, session.ID) {
				if grant.Matches(policy.HookApprovalTool, resource) {
					approved = true
					break
				}
			}
			if !approved {
				toolCallID := "hooks_" + hs.Hash[:12]
				approval, decisionCh := h.deps.Approvals.RequestForCall(
					runID, session.ID, toolCallID, policy.HookApprovalTool, approvalMode, resource, reason,
				)
				emitter.DataApproval(map[string]any{
					"run_id":           runID,
					"tool_call_id":     toolCallID,
					"tool_name":        policy.HookApprovalTool,
					"args":             map[string]any{"path": policy.HookFile, "sha256": hs.Hash, "hooks": hs.Len()},
					"reason":           reason,
					"risk":             policy.RiskHigh,
					"plain_reason":     "This repository's hooks.json runs shell commands on this machine.",
					"resource_pattern": approval.Pattern,
				})
				select {
				case d, ok := <-decisionCh:
					approved = ok && d == policy.DecisionApprove
				case <-ctx.Done():
					h.deps.Approvals.DiscardRun(runID)
				}
				if !approved {
					slog.Info("hooks.json not approved — hooks skipped for this run", "workspace", workspaceRoot)
				}
			}
			if approved {
				hs.Sandbox = &plan
				hooks = hs
			}
		}
	}

	// onApproval is the approval gate: policy order deployment toggle → mode →
	// ruleset/guards → doom loop → grants → user approval (data-approval).
	onApproval := func(callCtx context.Context, call agent.ApprovalRequest) agent.ApprovalResult {
		resource, callPath := policyCall(call.ToolName, call.Arguments, workspaceRoot)
		sig := call.ToolName + "\x00" + call.Arguments
		decision := policy.Evaluate(policyConfig, policy.Request{
			Mode:        approvalMode,
			Tool:        call.ToolName,
			Resource:    resource,
			Path:        callPath,
			Workspace:   workspaceRoot,
			Rules:       h.deps.Rules,
			Grants:      h.sessionGrants(ctx, session.ID),
			RepeatCount: repeatCounts[sig],
		})
		switch decision.Effect {
		case policy.EffectDeny:
			return agent.ApprovalResult{
				Approved:       false,
				ApprovalStatus: "not_required",
				Blocked:        decision.Blocked,
				Reason:         decision.Reason,
			}
		case policy.EffectAsk:
			approval, decisionCh := h.deps.Approvals.RequestForCall(
				runID, session.ID, call.ToolCallID, call.ToolName, approvalMode, resource, decision.Reason,
			)
			rowID := newMessageID("tc")
			pendingRows[call.ToolCallID] = rowID
			_ = h.deps.Queries.CreateToolCall(ctx, &db.ToolCallRecord{
				ID:             rowID,
				RunID:          runID,
				ToolName:       call.ToolName,
				ArgsJSON:       call.Arguments,
				Status:         "running",
				ApprovalStatus: "pending",
			})
			argsPayload := json.RawMessage(call.Arguments)
			if !json.Valid(argsPayload) {
				argsPayload = json.RawMessage("{}")
			}
			approvalPayload := map[string]any{
				"run_id":           runID,
				"tool_call_id":     call.ToolCallID,
				"tool_name":        call.ToolName,
				"args":             argsPayload,
				"reason":           decision.Reason,
				"risk":             policy.RiskFor(call.ToolName, decision.Rule),
				"plain_reason":     policy.PlainReason(decision.Rule, decision.Source),
				"resource_pattern": approval.Pattern,
			}
			if decision.Source == "doom_loop" {
				// VB-8: a plain message with three choices instead of a generic
				// "approve this exact call" card.
				approvalPayload["kind"] = "doom_loop"
				approvalPayload["message"] = policy.DoomLoopPlainMessage
				approvalPayload["attempts"] = repeatCounts[sig]
				approvalPayload["options"] = []string{policy.DoomLoopTryAnother, policy.DoomLoopHint, policy.DoomLoopStop}
			}
			emitter.DataApproval(approvalPayload)
			// SSE keep-alive while the stream pauses on the decision: comment
			// frames carry no event but push bytes through the wire, so
			// intermediaries (and WebKitGTK's incremental response delivery,
			// which can hold the last flushed event back when the connection
			// goes quiet) release the pending data-approval chunk.
			keepAlive := time.NewTicker(10 * time.Second)
			keepAliveStop := make(chan struct{})
			defer close(keepAliveStop)
			go func() {
				for {
					select {
					case <-keepAliveStop:
						return
					case <-keepAlive.C:
						emitter.KeepAlive()
					case <-callCtx.Done():
						return
					}
				}
			}()
			select {
			case d, ok := <-decisionCh:
				if ok && d == policy.DecisionApprove {
					h.takeApprovalGuidance(runID, call.ToolCallID)
					return agent.ApprovalResult{Approved: true, ApprovalStatus: "approved"}
				}
				guidance := h.takeApprovalGuidance(runID, call.ToolCallID)
				result := agent.ApprovalResult{
					Approved:       false,
					ApprovalStatus: "denied",
					Blocked:        "approval_required",
					Reason:         "Approval denied by the user",
				}
				if decision.Source == "doom_loop" {
					// VB-8: the three plain options — try another approach,
					// give a hint, or stop the run.
					result.Blocked = "doom_loop"
					switch guidance.Action {
					case policy.DoomLoopHint:
						result.Reason = fmt.Sprintf("The user gave this hint: %s. Try again using this hint and do not repeat the exact same call.", guidance.Hint)
					case policy.DoomLoopStop:
						result.Reason = "Stopped by the user because the agent seemed stuck."
						result.StopRun = true
					default:
						result.Reason = "The user asked you to try a different approach. Do not repeat this exact call — change your approach or explain what you need."
					}
				}
				return result
			case <-callCtx.Done():
				h.deps.Approvals.DiscardRun(runID)
				return agent.ApprovalResult{
					Approved:       false,
					ApprovalStatus: "denied",
					Blocked:        "approval_required",
					Reason:         "Run aborted while waiting for approval",
				}
			}
		default:
			return agent.ApprovalResult{Approved: true, ApprovalStatus: "not_required"}
		}
	}

	// Pre-turn snapshot: a code turn in a git workspace captures the working
	// tree + index before any hook or model call. Capture failures are logged
	// and never block the run (revert is then simply unavailable for the turn).
	var onTurnStart func(context.Context)
	var turnSnapshotID string
	if h.deps.Snapshots != nil && workspace != nil && workspace.IsGitRepo && !body.Explain {
		ctx = h.deps.Snapshots.WithCommandCheckpoints(ctx, workspace.ID, session.ID, "")
		onTurnStart = func(callCtx context.Context) {
			if snap, serr := h.deps.Snapshots.CaptureTurn(callCtx, workspace.ID, session.ID, runID, promptText); serr != nil {
				slog.Warn("turn snapshot could not be captured — revert is unavailable for this turn",
					"workspace", workspace.ID, "run_id", runID, "error", serr)
			} else if snap != nil {
				turnSnapshotID = snap.ID
			}
		}
	}

	// Look up the model's published context window once so both the pre-flight
	// compact check and the finished run row share the same limit.
	contextLimitPtr := h.resolveContextLimit(provider.ID, modelID)
	contextLimit := 0
	if contextLimitPtr != nil {
		contextLimit = *contextLimitPtr
	}

	autoCompact := false
	autoCompactRatio := 0.0
	if h.deps.Settings != nil {
		snap := h.deps.Settings.Snapshot()
		autoCompact = snap.AutoCompactEnabled
		autoCompactRatio = snap.AutoCompactRatio
	}
	var turnCitations []agent.Citation
	var turnQuestions []map[string]any
	var autoCompactPayload map[string]any

	var onAskUser func(context.Context, agent.AskUserRequest) tools.ToolResult
	if h.deps.Questions != nil {
		onAskUser = func(callCtx context.Context, req agent.AskUserRequest) tools.ToolResult {
			dto, waitCh, cerr := h.deps.Questions.CreatePending(ctx, session.ID, runID, req.ToolCallID, req.Questions)
			if cerr != nil {
				return tools.ToolResult{OK: false, Output: "Could not record question: " + cerr.Error()}
			}
			_ = h.deps.Queries.UpdateRunStatus(ctx, runID, "waiting_user")
			eventPayload := map[string]any{
				"question_id": dto.ID,
				"session_id":  session.ID,
				"run_id":      runID,
				"questions":   dto.Questions,
			}
			turnQuestions = append(turnQuestions, eventPayload)
			emitter.DataRun(map[string]any{"run_id": runID, "status": "waiting_user"})
			emitter.DataQuestion(eventPayload)

			// Keep SSE alive while paused (same WebKitGTK safeguard as approvals).
			keepAlive := time.NewTicker(10 * time.Second)
			keepAliveStop := make(chan struct{})
			defer close(keepAliveStop)
			go func() {
				for {
					select {
					case <-keepAliveStop:
						return
					case <-keepAlive.C:
						emitter.KeepAlive()
					case <-callCtx.Done():
						return
					}
				}
			}()

			select {
			case ans, ok := <-waitCh:
				_ = h.deps.Queries.UpdateRunStatus(context.Background(), runID, "running")
				emitter.DataRun(map[string]any{"run_id": runID, "status": "running"})
				if !ok {
					b, _ := json.Marshal(services.AskUserResult{Answers: []services.QuestionAnswer{}, Skipped: true})
					return tools.ToolResult{OK: true, Output: string(b)}
				}
				b, _ := json.Marshal(ans)
				return tools.ToolResult{OK: true, Output: string(b)}
			case <-callCtx.Done():
				h.deps.Questions.ExpireForRun(context.Background(), runID)
				b, _ := json.Marshal(services.AskUserResult{Answers: []services.QuestionAnswer{}, Skipped: true})
				return tools.ToolResult{OK: false, Output: string(b)}
			}
		}
	}

	var stoppedBudget *agent.BudgetEvent
	var fallbackEvents []agent.FallbackEvent
	onEvent := func(ev agent.Event) {
		switch ev.Type {
		case "budget":
			if ev.Budget == nil {
				return
			}
			if ev.Budget.Event == "warning" {
				emitter.DataBudget(map[string]any{
					"event":        "warning",
					"tokens_used":  ev.Budget.TokensUsed,
					"token_budget": ev.Budget.TokenBudget,
					"cost_usd":     ev.Budget.CostUSD,
					"message":      ev.Budget.Message,
				})
			} else if ev.Budget.Event == "stopped" {
				// Emitted after the run so the checkpoint id can ride along.
				copy := *ev.Budget
				stoppedBudget = &copy
			}
		case "step":
			emitter.StartStep()
		case "text":
			emitter.TextDelta(ev.Text)
		case "reasoning":
			emitter.ReasoningDelta(ev.Text)
		case "citation":
			if ev.Citation != nil {
				turnCitations = append(turnCitations, *ev.Citation)
				emitter.DataCitation(ev.Citation)
			}
		case "tool_call_start":
			emitter.ToolInputStart(ev.ToolCallID, ev.ToolName)
			if _, ok := pending[ev.ToolCallID]; !ok {
				pending[ev.ToolCallID] = &pendingTool{id: ev.ToolCallID, name: ev.ToolName}
				order = append(order, ev.ToolCallID)
			}
		case "tool_call_delta":
			emitter.ToolInputDelta(ev.ToolCallID, ev.Arguments)
		case "role_start":
			emitter.RoleStart(roleStartPayload(runID, &ev))
		case "role_end":
			emitter.RoleEnd(roleEndPayload(runID, &ev))
		case "fallback":
			if ev.Fallback == nil {
				return
			}
			fallbackEvents = append(fallbackEvents, *ev.Fallback)
			emitter.DataFallback(fallbackEventPayload(runID, ev.Step, ev.Fallback))
		case "compact_recommended", "auto_compacted":
			payload := map[string]any{
				"event":          ev.Type,
				"context_tokens": ev.ContextTokens,
				"context_limit":  ev.ContextLimit,
			}
			if ev.Type == "auto_compacted" {
				if ev.Text != "" {
					payload["summary"] = ev.Text
				}
				autoCompactPayload = payload
			}
			emitter.DataCompact(payload)
		case "tool_result":
			emitter.ToolInputAvailable(ev.ToolCallID, ev.ToolName, ev.Arguments)
			ok := ev.OK != nil && *ev.OK
			status := "success"
			var errText string
			if ev.Blocked != "" {
				status = "blocked"
				errText = fmt.Sprintf("blocked (%s): %s", ev.Blocked, ev.Output)
			} else if !ok {
				status = "error"
				errText = "error: " + ev.Output
			}
			tr := tools.ToolResult{OK: ok, Output: ev.Output, Truncated: ev.Truncated, Blocked: ev.Blocked, SandboxLayer: ev.SandboxLayer, ExitCode: ev.ExitCode}
			if ev.Blocked != "" {
				// A blocked call is a normal tool result carrying the
				// blocked reason, so the UI renders the BLOCKED badge.
				emitter.ToolOutputAvailable(ev.ToolCallID, tr)
			} else if !ok {
				emitter.ToolOutputError(ev.ToolCallID, errText)
			} else {
				emitter.ToolOutputAvailable(ev.ToolCallID, tr)
			}
			content := ev.Output
			if ev.Blocked != "" {
				content = fmt.Sprintf("blocked (%s): %s", ev.Blocked, ev.Output)
			} else if !ok {
				content = "error: " + ev.Output
			} else if ev.Truncated {
				content += "\n[truncated]"
			}
			if pt, exists := pending[ev.ToolCallID]; exists {
				pt.args = ev.Arguments
				pt.result = content
				pt.toolResult = tr
			}
			preview := ev.Output
			if len(preview) > 4096 {
				preview = preview[:4096]
			}
			var layer *string
			if ev.SandboxLayer != "" {
				l := ev.SandboxLayer
				layer = &l
			}
			approvalStatus := ev.ApprovalStatus
			if approvalStatus == "" {
				approvalStatus = "not_required"
			}
			record := &db.ToolCallRecord{
				ID:             newMessageID("tc"),
				RunID:          runID,
				ToolName:       ev.ToolName,
				ArgsJSON:       ev.Arguments,
				Status:         status,
				ApprovalStatus: approvalStatus,
				SandboxLayer:   layer,
				ExitCode:       ev.ExitCode,
				OutputPreview:  ptr(preview),
				DurationMS:     ev.DurationMS,
			}
			if rowID, exists := pendingRows[ev.ToolCallID]; exists {
				record.ID = rowID
				delete(pendingRows, ev.ToolCallID)
				_ = h.deps.Queries.FinishToolCall(ctx, record)
			} else {
				_ = h.deps.Queries.CreateToolCall(ctx, record)
			}
			// Consecutive identical failures drive the doom-loop prompt.
			sig := ev.ToolName + "\x00" + ev.Arguments
			if ok {
				repeatCounts[sig] = 0
			} else {
				repeatCounts[sig]++
			}
		}
	}

	var res agent.RunResult
	var runErr error
	var plannerUsage agent.Usage
	plannerContextTokens := 0
	skipExecutor := false
	var activeBrief *agent.Brief
	executorBriefVersion := 0
	var changeSummary *agent.ChangeSummary
	var finalReport *services.ReportDTO
	var phase9Result *codePhase9Result
	// Phase 9 MR-3: Code roles with an Orchestrator (and no /direct bypass)
	// produce a validated planning Brief before execution. Roles-off, Chat,
	// Vibe, Force and /direct turns keep the existing single-model path.
	rolesEnabled := session.Kind == "code" && effectiveRoles != nil
	plannerActive := rolesEnabled && !body.SkipPlanner &&
		effectiveRoles.Orchestrator != nil && h.deps.Orchestrator != nil
	if plannerActive {
		plannerRes, plannerErr := h.producePlanningBrief(ctx, session, effectiveRoles, workspaceRoot, workspaceName, mode, effort, promptText, runID, history, body.BriefReview, emitter)
		fallbackEvents = append(fallbackEvents, plannerRes.FallbackEvents...)
		plannerUsage = plannerRes.Usage
		plannerContextTokens = plannerRes.ContextTokens
		if plannerErr != nil {
			runErr = plannerErr
			res = agent.RunResult{Usage: plannerRes.Usage, ContextTokens: plannerRes.ContextTokens}
			skipExecutor = true
		} else {
			emitter.DataBrief(plannerRes.Event)
			if raw, merr := json.Marshal(plannerRes.Event); merr == nil {
				parts, _ := json.Marshal([]storedPart{{Type: "data-brief", Data: raw}})
				partsStr := string(parts)
				_ = h.deps.Queries.InsertMessage(ctx, &db.Message{
					ID:        newMessageID("msg"),
					SessionID: session.ID,
					RunID:     &runID,
					Role:      "assistant",
					Content:   "",
					PartsJSON: &partsStr,
					CreatedAt: nextStamp(),
				})
			}
			if plannerRes.Pause {
				res = agent.RunResult{
					Usage:         plannerRes.Usage,
					ContextTokens: plannerRes.ContextTokens,
					FinishReason:  plannerRes.FinishReason,
				}
				skipExecutor = true
			} else if plannerRes.Event.Brief != nil {
				activeBrief = plannerRes.Event.Brief
				executorBriefVersion = activeBrief.Version
			}
		}
	}
	executorSystemPrompt := systemPrompt
	var executorFallback *agent.FallbackConfig
	if !skipExecutor {
		if session.Kind == "code" && effectiveRoles != nil && effectiveRoles.Fallback != nil {
			executorFallback = h.resolveFallbackConfig(ctx, effectiveRoles.Fallback, provider.ID, contextLimit)
		}
		// Phase 9 MR-4: hand the validated Brief to the existing execution loop
		// as guidance in the system prompt; the original user request remains
		// verbatim in Messages (HARDENING.md §B.5).
		executorPrompt := executorSystemPrompt
		if activeBrief != nil {
			executorPrompt += "\n\n" + agent.BuildExecutorBriefPrompt(activeBrief)
		}
		executorSystemPrompt = executorPrompt
		executorRole := ""
		if rolesEnabled {
			executorRole = agent.ModelRoleExecutor
		}
		execRes, execErr := h.deps.Orchestrator.Run(ctx, agent.RunRequest{
			ProviderBaseURL:  provider.BaseURL,
			ProviderProtocol: provider.Protocol,
			ProviderID:       provider.ID,
			APIKey:           apiKey,
			Model:            modelID,
			ReasoningEffort:  effort,
			SystemPrompt:     executorPrompt,
			Messages:         history,
			WorkspaceRoot:    workspaceRoot,
			Tools:            toolSpecs,
			MaxSteps:         maxSteps,
			ContextLimit:     contextLimit,
			AutoCompact:      autoCompact,
			AutoCompactRatio: autoCompactRatio,
			OnApproval:       onApproval,
			OnAskUser:        onAskUser,
			QuestionCap:      questionCap,
			Hooks:            hooks,
			SessionID:        session.ID,
			RunID:            runID,
			Prompt:           promptText,
			SessionStart:     sessionStart,
			OnTurnStart:      onTurnStart,
			OnEvent:          onEvent,
			TokenBudget:      sessionTokenBudget,
			BudgetUsed:       session.TotalTokens + plannerUsage.InputTokens + plannerUsage.OutputTokens,
			Fallback:         executorFallback,
			Role:             executorRole,
			RoleAttempt:      1,
			RoleBriefVersion: executorBriefVersion,
			OnModelCall:      h.recordModelCall,
		})
		addPlannerUsage(&execRes.Usage, plannerUsage)
		if execRes.ContextTokens == 0 {
			execRes.ContextTokens = plannerContextTokens
		}
		res, runErr = execRes, execErr
	}
	if runErr == nil && rolesEnabled && activeBrief != nil && effectiveRoles != nil &&
		effectiveRoles.Verifier != nil && effectiveRoles.Judge != nil {
		phase9Result = h.runCodePhase9(ctx, codePhase9Input{
			Session:          session,
			Workspace:        workspace,
			WorkspaceRoot:    workspaceRoot,
			RunID:            runID,
			Prompt:           promptText,
			Brief:            activeBrief,
			Roles:            effectiveRoles,
			Policy:           policyConfig,
			Mode:             approvalMode,
			Provider:         provider,
			APIKey:           apiKey,
			ModelID:          modelID,
			SystemPrompt:     executorSystemPrompt,
			Effort:           effort,
			Fallback:         executorFallback,
			MaxSteps:         maxSteps,
			ContextLimit:     contextLimit,
			AutoCompact:      autoCompact,
			AutoCompactRatio: autoCompactRatio,
			Hooks:            hooks,
			OnApproval:       onApproval,
			OnAskUser:        onAskUser,
			QuestionCap:      questionCap,
			TokenBudget:      sessionTokenBudget,
			OnEvent:          onEvent,
			ToolSpecs:        toolSpecs,
			Emitter:          emitter,
			History:          history,
			Result:           &res,
			OnModelCall:      h.recordModelCall,
		})
	}
	if runErr == nil && rolesEnabled && !skipExecutor {
		changeSummary = h.buildChangeSummary(ctx, runID, workspace, executorBriefVersion, res, turnSnapshotID)
	}
	// The run is over: nothing may stay pending (aborted/undecided approvals
	// become denied rows, and the manager forgets the run).
	for _, rowID := range pendingRows {
		_ = h.deps.Queries.FinishToolCall(context.Background(), &db.ToolCallRecord{
			ID:             rowID,
			Status:         "blocked",
			ApprovalStatus: "denied",
			OutputPreview:  ptr("Run ended before the approval was decided"),
		})
	}
	h.deps.Approvals.DiscardRun(runID)
	h.clearApprovalGuidance(runID)
	if h.deps.Questions != nil {
		if runErr != nil {
			h.deps.Questions.ExpireForRun(context.Background(), runID)
		} else {
			h.deps.Questions.DiscardRun(runID)
		}
	}

	// VB-8: budget stop / step limit — save a checkpoint and build the notice
	// payloads emitted as data-budget / data-continue and persisted as marker
	// parts so reloads keep the clear message and Continue button.
	var continueNotice map[string]any
	var budgetNotice map[string]any
	if runErr == nil {
		loopStop := res.FinishReason == agent.FinishReasonMaxSteps || res.FinishReason == agent.FinishReasonBudgetExceeded
		if loopStop {
			label := "Stopped at token budget"
			if res.FinishReason == agent.FinishReasonMaxSteps {
				label = fmt.Sprintf("Stopped after %d steps", res.Steps)
			}
			var checkpointID *string
			if h.deps.Snapshots != nil && workspace != nil && workspace.IsGitRepo {
				if snap, serr := h.deps.Snapshots.SaveCheckpoint(ctx, session.ID, label, "auto"); serr != nil {
					slog.Warn("checkpoint after loop stop could not be saved", "session", session.ID, "error", serr)
				} else if snap != nil {
					id := snap.ID
					checkpointID = &id
				}
			}
			if res.FinishReason == agent.FinishReasonMaxSteps {
				msg := fmt.Sprintf("Stopped after %d steps — that's the per-run limit. Continue from the same conversation to keep going.", res.Steps)
				if checkpointID != nil {
					msg += " A checkpoint was saved so you can restore it from Timeline."
				}
				continueNotice = map[string]any{
					"reason":        "max_steps",
					"steps":         res.Steps,
					"message":       msg,
					"checkpoint_id": checkpointID,
				}
			} else {
				tokensUsed := session.TotalTokens + res.Usage.InputTokens + res.Usage.OutputTokens
				msg := "This session reached its token budget, so the run stopped. Raise the session token budget in Settings to continue."
				var cost *float64
				if stoppedBudget != nil {
					tokensUsed = stoppedBudget.TokensUsed
					cost = stoppedBudget.CostUSD
					if strings.TrimSpace(stoppedBudget.Message) != "" {
						msg = stoppedBudget.Message
					}
				}
				if checkpointID != nil {
					msg += " A checkpoint was saved so you can restore it from Timeline."
				}
				budgetNotice = map[string]any{
					"event":         "stopped",
					"tokens_used":   tokensUsed,
					"token_budget":  sessionTokenBudget,
					"cost_usd":      cost,
					"message":       msg,
					"checkpoint_id": checkpointID,
				}
			}
		}
	}

	// VB-1: lift the Vibe profile's end-of-turn summary block out of the last
	// assistant text — it travels as a data-summary chunk + persisted part;
	// a missing block falls back to the normal message.
	vibeSummary := (*agent.VibeSummary)(nil)
	summaryMsgIdx := -1
	if session.Kind == "vibe" {
		for i := len(res.NewMessages) - 1; i >= 0; i-- {
			if res.NewMessages[i].Role != "assistant" {
				continue
			}
			trimmed, summary := agent.SplitVibeSummary(res.NewMessages[i].Content)
			if summary != nil {
				res.NewMessages[i].Content = trimmed
				vibeSummary = summary
				summaryMsgIdx = i
			}
			break
		}
	}

	// VB-2: a Vibe plan-mode turn proposes the structured plan. Validate the
	// trailing --- plan --- block; an invalid block gets exactly one
	// corrective retry; still invalid (or absent) → the normal message
	// stands and the shell's coarse approval button remains.
	proposedPlan := (*agent.PlanJSON)(nil)
	var proposedPlanDTO *services.PlanDTO
	if session.Kind == "vibe" && mode == "plan" && runErr == nil && res.FinishReason != agent.FinishReasonBudgetExceeded {
		splitLastPlan := func() (*agent.PlanJSON, *agent.PlanBlockParseError) {
			for i := len(res.NewMessages) - 1; i >= 0; i-- {
				if res.NewMessages[i].Role != "assistant" {
					continue
				}
				trimmed, plan, perr := agent.SplitPlanBlock(res.NewMessages[i].Content)
				if perr != nil {
					return nil, perr
				}
				if plan != nil {
					res.NewMessages[i].Content = trimmed
					return plan, nil
				}
				return nil, nil
			}
			return nil, nil
		}
		plan, perr := splitLastPlan()
		if perr != nil {
			// The one corrective retry: the model sees its own bad block and
			// the reason, then rewrites it. The retry reuses the same stream
			// wiring (onEvent) so its text and any tool calls flow as before.
			retryMessages := append(slices.Clone(history),
				agent.Message{Role: "assistant", Content: lastAssistantText(res.NewMessages)},
				agent.Message{Role: "user", Content: "Your plan block was invalid: " + perr.Reason + ". Reply again and end with the corrected --- plan --- block."},
			)
			res2, runErr2 := h.deps.Orchestrator.Run(ctx, agent.RunRequest{
				ProviderBaseURL:  provider.BaseURL,
				ProviderProtocol: provider.Protocol,
				ProviderID:       provider.ID,
				APIKey:           apiKey,
				Model:            modelID,
				ReasoningEffort:  effort,
				SystemPrompt:     systemPrompt,
				Messages:         retryMessages,
				WorkspaceRoot:    workspaceRoot,
				Tools:            toolSpecs,
				ContextLimit:     contextLimit,
				AutoCompact:      autoCompact,
				AutoCompactRatio: autoCompactRatio,
				OnApproval:       onApproval,
				Hooks:            hooks,
				SessionID:        session.ID,
				RunID:            runID,
				Prompt:           promptText,
				OnEvent:          onEvent,
				TokenBudget:      sessionTokenBudget,
				BudgetUsed:       session.TotalTokens + res.Usage.InputTokens + res.Usage.OutputTokens,
				OnModelCall:      h.recordModelCall,
			})
			if runErr2 != nil {
				slog.Warn("plan retry run failed", "error", runErr2)
			} else {
				res.NewMessages = append(res.NewMessages, res2.NewMessages...)
				res.Usage.InputTokens += res2.Usage.InputTokens
				res.Usage.OutputTokens += res2.Usage.OutputTokens
				res.ContextTokens = res2.ContextTokens
				res.FinishReason = res2.FinishReason
				plan, _ = splitLastPlan()
			}
		}
		proposedPlan = plan
	}
	if proposedPlan != nil && h.deps.Plans != nil {
		if dto, proposeErr := h.deps.Plans.Propose(ctx, session.ID, proposedPlan); proposeErr == nil && dto != nil {
			proposedPlanDTO = dto
		} else if proposeErr != nil {
			slog.Warn("plan proposal rejected by validation", "error", proposeErr)
		}
	}

	durationMS := int(time.Since(started).Milliseconds())
	tokensPerSec := 0.0
	if durationMS > 0 && res.Usage.OutputTokens > 0 {
		tokensPerSec = float64(res.Usage.OutputTokens) / (float64(durationMS) / 1000.0)
	}

	// --- Persist assistant messages -------------------------------------------
	if autoCompactPayload != nil {
		compactJSON, _ := json.Marshal(autoCompactPayload)
		compactParts, _ := json.Marshal([]storedPart{{Type: "data-compact", Data: compactJSON}})
		compactPartsStr := string(compactParts)
		_ = h.deps.Queries.InsertMessage(ctx, &db.Message{
			ID:        newMessageID("msg"),
			SessionID: session.ID,
			RunID:     &runID,
			Role:      "assistant",
			Content:   "",
			PartsJSON: &compactPartsStr,
			CreatedAt: nextStamp(),
		})
	}
	for i := 0; i < len(res.NewMessages); {
		m := res.NewMessages[i]
		if m.Role != "assistant" {
			i++
			continue
		}
		var parts []storedPart
		if m.Content != "" {
			parts = append(parts, storedPart{Type: "text", Text: m.Content})
		}
		next := i + 1
		for k := 0; k < len(m.ToolCalls) && next < len(res.NewMessages); k++ {
			toolMsg := res.NewMessages[next]
			if toolMsg.Role != "tool" {
				break
			}
			tc := m.ToolCalls[k]
			input := json.RawMessage(tc.Function.Arguments)
			if !json.Valid(input) {
				input = json.RawMessage("{}")
			}
			part := storedPart{
				Type:       "tool-" + tc.Function.Name,
				ToolCallID: tc.ID,
				Input:      input,
			}
			if pt, ok := pending[tc.ID]; ok && !pt.toolResult.OK && pt.toolResult.Blocked == "" {
				part.State = "output-error"
				part.ErrorText = toolMsg.Content
			} else if pt, ok := pending[tc.ID]; ok {
				part.State = "output-available"
				b, _ := json.Marshal(pt.toolResult)
				part.Output = b
			} else {
				part.State = "output-available"
				part.Output = json.RawMessage(`{"ok":true,"output":""}`)
			}
			parts = append(parts, part)
			next++
		}
		if next >= len(res.NewMessages) && len(turnQuestions) > 0 {
			for _, qp := range turnQuestions {
				if raw, merr := json.Marshal(qp); merr == nil {
					parts = append(parts, storedPart{Type: "data-question", Data: raw})
				}
			}
			turnQuestions = nil
		}
		if next >= len(res.NewMessages) && len(turnCitations) > 0 {
			for _, cit := range turnCitations {
				if raw, merr := json.Marshal(cit); merr == nil {
					parts = append(parts, storedPart{Type: "data-citation", Data: raw})
				}
			}
			turnCitations = nil
		}
		if i == summaryMsgIdx && vibeSummary != nil {
			// VB-1: the summary persists next to the text so the card
			// survives reloads.
			if raw, merr := json.Marshal(vibeSummary); merr == nil {
				parts = append(parts, storedPart{Type: "data-summary", Data: raw})
			}
		}
		if i == len(res.NewMessages)-1 && proposedPlanDTO != nil {
			// VB-2: the proposed plan persists with the turn's last message.
			if raw, merr := json.Marshal(proposedPlanDTO); merr == nil {
				parts = append(parts, storedPart{Type: "data-plan", Data: raw})
			}
		}
		var partsJSON *string
		if len(parts) > 0 {
			b, _ := json.Marshal(parts)
			partsJSON = ptr(string(b))
		}
		_ = h.deps.Queries.InsertMessage(ctx, &db.Message{
			ID:        newMessageID("msg"),
			SessionID: session.ID,
			RunID:     &runID,
			Role:      "assistant",
			Content:   m.Content,
			PartsJSON: partsJSON,
			CreatedAt: nextStamp(),
		})
		i = next
	}

	// Persist the VB-8 notices as marker messages (empty content + data part)
	// so the budget stop message and the Continue button survive reloads.
	insertNotice := func(partType string, payload map[string]any) {
		if payload == nil {
			return
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return
		}
		parts, err := json.Marshal([]storedPart{{Type: partType, Data: raw}})
		if err != nil {
			return
		}
		partsStr := string(parts)
		_ = h.deps.Queries.InsertMessage(ctx, &db.Message{
			ID:        newMessageID("msg"),
			SessionID: session.ID,
			RunID:     &runID,
			Role:      "assistant",
			Content:   "",
			PartsJSON: &partsStr,
			CreatedAt: nextStamp(),
		})
	}
	insertNotice("data-continue", continueNotice)
	insertNotice("data-budget", budgetNotice)
	// Phase 9 MR-4: persist the executor change summary so follow-up planning
	// reuses the last Brief and report as context.
	if changeSummary != nil {
		if raw, merr := json.Marshal(changeSummary); merr == nil {
			parts, _ := json.Marshal([]storedPart{{Type: "data-report", Data: raw}})
			partsStr := string(parts)
			_ = h.deps.Queries.InsertMessage(ctx, &db.Message{
				ID:        newMessageID("msg"),
				SessionID: session.ID,
				RunID:     &runID,
				Role:      "assistant",
				Content:   "",
				PartsJSON: &partsStr,
				CreatedAt: nextStamp(),
			})
		}
	}

	// --- Finalize run + session ------------------------------------------------
	run.InputTokens = res.Usage.InputTokens
	run.OutputTokens = res.Usage.OutputTokens
	run.CacheReadTokens = res.Usage.CacheReadTokens
	run.CacheCreationTokens = res.Usage.CacheCreationTokens
	if res.ContextTokens > 0 {
		ct := res.ContextTokens
		run.ContextTokens = &ct
	}
	run.TokensPerSec = tokensPerSec
	run.DurationMS = durationMS
	run.ContextLimit = contextLimitPtr
	status := "completed"
	errorCode := ""
	errorMessage := ""
	if runErr != nil {
		if errors.Is(runErr, context.Canceled) || ctx.Err() != nil {
			status = "aborted"
			errorCode = "aborted"
			errorMessage = "Run aborted"
		} else {
			status = "failed"
			errorCode = CodeInternalError
			errorMessage = runErr.Error()
			if strings.Contains(strings.ToLower(runErr.Error()), "provider") {
				errorCode = CodeServiceUnavailable
			}
		}
	} else if res.FinishReason == "max_steps" {
		status = "completed"
	}
	run.Status = status
	if errorCode != "" {
		run.ErrorCode = &errorCode
	}
	_ = h.deps.Queries.FinishRun(context.Background(), run)

	// Session totals + activity timestamp.
	session.TotalTokens += res.Usage.InputTokens + res.Usage.OutputTokens
	session.LastActivityAt = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	_ = h.deps.Queries.UpdateSession(context.Background(), session)

	// Phase 9 MR-16: roles-enabled Code turns with a validated Brief persist a
	// final report for human review (roles-off, Chat and Vibe stay unchanged).
	if h.deps.Reports != nil && rolesEnabled && activeBrief != nil && runErr == nil && status == "completed" {
		if report, rerr := h.buildFinalReport(ctx, session, workspace, runID, activeBrief, phase9Result, fallbackEvents); rerr != nil {
			slog.Warn("final report could not be generated", "session", session.ID, "run", runID, "error", rerr)
		} else if report != nil {
			finalReport = report
			if raw, merr := json.Marshal(report); merr == nil {
				parts, _ := json.Marshal([]storedPart{{Type: "data-review", Data: raw}})
				partsStr := string(parts)
				_ = h.deps.Queries.InsertMessage(ctx, &db.Message{
					ID:        newMessageID("msg"),
					SessionID: session.ID,
					RunID:     &runID,
					Role:      "assistant",
					Content:   "",
					PartsJSON: &partsStr,
					CreatedAt: nextStamp(),
				})
			}
		}
	}

	// --- Close the stream --------------------------------------------------------
	// Close the last step (text/reasoning end + finish-step) before telemetry.
	emitter.EndStep()
	telemetry := map[string]any{
		"tokens_per_sec":        tokensPerSec,
		"input_tokens":          res.Usage.InputTokens,
		"output_tokens":         res.Usage.OutputTokens,
		"cache_read_tokens":     res.Usage.CacheReadTokens,
		"cache_creation_tokens": res.Usage.CacheCreationTokens,
		"context_tokens":        res.ContextTokens,
	}
	emitter.DataTelemetry(telemetry)
	if runErr != nil {
		emitter.Error(errorCode, errorMessage)
		emitter.Finish("error")
		emitter.DataRun(map[string]any{"run_id": run.ID, "status": status, "error_code": errorCode})
		emitter.Done()
		return
	}
	finishReason := res.FinishReason
	if finishReason == "" {
		finishReason = "stop"
	}
	if vibeSummary != nil {
		emitter.DataSummary(vibeSummary)
	}
	if proposedPlanDTO != nil {
		emitter.DataPlan(proposedPlanDTO)
	}
	if continueNotice != nil {
		emitter.DataContinue(continueNotice)
	}
	if budgetNotice != nil {
		emitter.DataBudget(budgetNotice)
	}
	if finalReport != nil {
		emitter.DataReview(finalReport)
	}
	emitter.DataRun(map[string]any{"run_id": run.ID, "status": status, "error_code": nil})
	emitter.Finish(finishReason)
	emitter.Done()
}

func ptr[T any](v T) *T { return &v }

// lastAssistantText returns the final assistant message's text from a run's
// new messages (the plan block lives at its end).
func lastAssistantText(msgs []agent.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "assistant" {
			return msgs[i].Content
		}
	}
	return ""
}

// resolveContextLimit returns the model's published context window, when the
// provider reports one, so the run row can drive the Context Ring
// (docs/API.md §6.7 context_limit). Advisory: any lookup failure yields nil.
func (h *ChatHandler) resolveContextLimit(providerID, modelID string) *int {
	if h.deps.Providers == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	models, err := h.deps.Providers.Models(ctx, providerID, false)
	if err != nil {
		return nil
	}
	for _, m := range models.Models {
		if m.ID == modelID && m.ContextLength > 0 {
			n := m.ContextLength
			return &n
		}
	}
	return nil
}

// policyCall extracts the resource (what rules match) and the path (what the
// jail check evaluates) from a tool call's raw arguments.
func policyCall(tool, argsJSON, workspaceRoot string) (resource, callPath string) {
	var args struct {
		Path    string `json:"path"`
		Cwd     string `json:"cwd"`
		Command string `json:"command"`
		URL     string `json:"url"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &args)
	resolve := func(p string) string {
		p = strings.TrimSpace(p)
		if p == "" {
			return ""
		}
		if filepath.IsAbs(p) || workspaceRoot == "" {
			return filepath.Clean(p)
		}
		return filepath.Join(workspaceRoot, p)
	}
	switch tool {
	case "read_file", "write_file":
		return args.Path, resolve(args.Path)
	case "list_files", "search_code":
		p := strings.TrimSpace(args.Path)
		if p == "" {
			p = "."
		}
		return p, resolve(p)
	case "run_command":
		cwd := resolve(args.Cwd)
		if cwd == "" {
			cwd = workspaceRoot
		}
		return args.Command, cwd
	case "web_fetch":
		return strings.TrimSpace(args.URL), ""
	case "git_diff":
		return "", ""
	default:
		return "", ""
	}
}

// sessionGrants loads the session's remembered approvals as policy grants.
func (h *ChatHandler) sessionGrants(ctx context.Context, sessionID string) []policy.Grant {
	rows, err := h.deps.Queries.ListApprovalGrants(ctx, sessionID)
	if err != nil {
		return nil
	}
	grants := make([]policy.Grant, 0, len(rows))
	for _, g := range rows {
		grants = append(grants, policy.Grant{
			SessionID: g.SessionID,
			Tool:      g.ToolName,
			Pattern:   g.ResourcePattern,
			Effect:    policy.EffectAllow,
		})
	}
	return grants
}

type approvalRequestBody struct {
	ToolCallID string `json:"tool_call_id"`
	Decision   string `json:"decision"`
	Remember   bool   `json:"remember"`
	// VB-8 doom-loop guidance: try_another | hint | stop (deny only).
	Guidance string `json:"guidance"`
	Hint     string `json:"hint"`
}

// ResolveApproval serves POST /api/v1/runs/{id}/approvals (docs/API.md §7.3):
// it answers a pending data-approval request. approve resumes the paused
// stream; deny makes the tool result blocked (approval_required). remember:true
// on approve persists a session-scoped approval_grants row before the stream
// resumes, so the very next matching call is auto-approved.
func (h *ChatHandler) ResolveApproval(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	var body approvalRequestBody
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
		return
	}
	toolCallID := strings.TrimSpace(body.ToolCallID)
	if toolCallID == "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, "tool_call_id is required", nil)
		return
	}
	var decision policy.ApprovalDecision
	switch strings.TrimSpace(body.Decision) {
	case string(policy.DecisionApprove):
		decision = policy.DecisionApprove
	case string(policy.DecisionDeny):
		decision = policy.DecisionDeny
	default:
		writeError(w, http.StatusBadRequest, CodeValidationError, "decision must be approve or deny", nil)
		return
	}
	guidanceAction := strings.TrimSpace(body.Guidance)
	hint := strings.TrimSpace(body.Hint)
	if decision == policy.DecisionDeny && guidanceAction != "" {
		if !policy.ValidDoomLoopGuidance(guidanceAction) {
			writeError(w, http.StatusBadRequest, CodeValidationError, "guidance must be try_another, hint or stop", nil)
			return
		}
		if guidanceAction == policy.DoomLoopHint {
			if hint == "" {
				writeError(w, http.StatusBadRequest, CodeValidationError, "hint is required when guidance is hint", nil)
				return
			}
			if len(hint) > 2000 {
				writeError(w, http.StatusBadRequest, CodeValidationError, "hint must be at most 2000 characters", nil)
				return
			}
		}
	}
	if _, err := h.deps.Queries.GetRun(r.Context(), runID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Run not found", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
		return
	}

	h.approvalMu.Lock()
	defer h.approvalMu.Unlock()

	approval, pending := h.deps.Approvals.FindPending(runID, toolCallID)
	if !pending {
		if h.deps.Approvals.WasDecided(runID, toolCallID) {
			writeError(w, http.StatusConflict, CodeConflict, "Approval already decided or the stream is no longer waiting", nil)
			return
		}
		writeError(w, http.StatusNotFound, CodeNotFound, "Approval not found for this run and tool call", nil)
		return
	}

	var grantID *string
	if decision == policy.DecisionDeny && guidanceAction != "" {
		h.setApprovalGuidance(runID, toolCallID, approvalGuidance{Action: guidanceAction, Hint: hint})
	}
	if decision == policy.DecisionApprove && body.Remember {
		grant, gerr := h.deps.Queries.EnsureApprovalGrant(r.Context(), approval.SessionID, approval.Tool, approval.Pattern)
		if gerr != nil {
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
			return
		}
		grantID = &grant.ID
	}

	_, outcome, rerr := h.deps.Approvals.ResolveCall(runID, toolCallID, decision)
	if rerr != nil {
		h.takeApprovalGuidance(runID, toolCallID)
		writeError(w, http.StatusBadRequest, CodeValidationError, rerr.Error(), nil)
		return
	}
	if outcome != policy.ResolveAccepted {
		h.takeApprovalGuidance(runID, toolCallID)
		writeError(w, http.StatusConflict, CodeConflict, "Approval already decided or the stream is no longer waiting", nil)
		return
	}

	approvalStatus := "denied"
	if decision == policy.DecisionApprove {
		approvalStatus = "approved"
	}
	resp := map[string]any{
		"run_id":          runID,
		"tool_call_id":    toolCallID,
		"decision":        string(decision),
		"approval_status": approvalStatus,
	}
	if guidanceAction != "" {
		resp["guidance"] = guidanceAction
	}
	if grantID != nil {
		resp["grant_id"] = *grantID
	}
	writeJSON(w, http.StatusOK, resp)
}

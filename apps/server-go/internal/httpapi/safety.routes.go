package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func safetyServiceOr503(w http.ResponseWriter, deps Deps) (*services.SafetyService, bool) {
	if deps.Safety == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Safety review service unavailable", nil)
		return nil, false
	}
	return deps.Safety, true
}

// GET /api/v1/workspaces/{id}/ship-review (docs/API.md §5.15, vibe.md VB-5)
//
// Deterministic secret scan (patterns + entropy) of the working-tree diff and
// new-dependency listing. Go sets blocked=true when a high-severity secret is
// found; findings never contain the secret value, only file/line/type.
func shipReviewHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := safetyServiceOr503(w, deps)
		if !ok {
			return
		}
		review, err := svc.Review(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, review)
	}
}

// POST /api/v1/workspaces/{id}/ship-review/audit (docs/API.md §5.16, vibe.md VB-5)
//
// Runs the read-only security-audit review turn (Plan-style read-only policy)
// and returns fixed-shape findings. Body is optional:
// { "provider_id"?: "prov_...", "model_id"?: "..." }.
func shipReviewAuditHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := safetyServiceOr503(w, deps); !ok {
			return
		}
		if deps.Chat == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Chat handler unavailable", nil)
			return
		}
		var in struct {
			ProviderID string `json:"provider_id"`
			ModelID    string `json:"model_id"`
		}
		if r.Body != nil {
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
			if err := dec.Decode(&in); err != nil && !errors.Is(err, io.EOF) {
				writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
				return
			}
		}
		workspaceID := chi.URLParam(r, "id")
		findings, err := deps.Chat.RunSecurityAudit(r.Context(), workspaceID, in.ProviderID, in.ModelID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"workspace_id": workspaceID,
			"findings":     findings,
		})
	}
}

// RunSecurityAudit performs the VB-5 read-only security-audit review turn for
// one workspace diff. Only read tools are advertised and the approval gate
// refuses mutating calls even if the model asks for them.
func (h *ChatHandler) RunSecurityAudit(ctx context.Context, workspaceID, providerID, modelID string) ([]services.SafetyFinding, error) {
	if h.deps.Safety == nil {
		return nil, &services.ServiceError{Kind: services.ErrServiceUnavailable, Message: "Safety review service unavailable"}
	}
	if h.deps.Orchestrator == nil {
		return nil, &services.ServiceError{Kind: services.ErrServiceUnavailable, Message: "Agent orchestrator unavailable"}
	}
	workspaceID = strings.TrimSpace(workspaceID)
	ws, err := h.deps.Queries.GetWorkspace(ctx, workspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, &services.ServiceError{Kind: services.ErrNotFound, Message: "Workspace not found"}
		}
		return nil, err
	}

	providerID = strings.TrimSpace(providerID)
	var provider *db.Provider
	if providerID != "" {
		p, perr := h.deps.Queries.GetProvider(ctx, providerID)
		if perr != nil {
			if errors.Is(perr, db.ErrNotFound) {
				return nil, &services.ServiceError{Kind: services.ErrNotFound, Message: "Provider not found"}
			}
			return nil, perr
		}
		provider = p
	} else {
		items, _, lerr := h.deps.Queries.ListProviders(ctx, db.ListParams{Limit: 200})
		if lerr != nil {
			return nil, lerr
		}
		if len(items) == 0 {
			return nil, &services.ServiceError{Kind: services.ErrUnprocessable, Message: "No provider is configured; add a provider first"}
		}
		provider = &items[0]
		for i := range items {
			if items[i].IsDefault {
				provider = &items[i]
				break
			}
		}
		// The default provider may be an unconfigured built-in (no API key):
		// prefer any configured provider over failing the audit.
		hasKey := func(p *db.Provider) bool {
			return p.APIKeyEncrypted != nil && strings.TrimSpace(*p.APIKeyEncrypted) != ""
		}
		if !hasKey(provider) {
			for i := range items {
				if hasKey(&items[i]) {
					provider = &items[i]
					break
				}
			}
		}
	}
	if provider.APIKeyEncrypted == nil || strings.TrimSpace(*provider.APIKeyEncrypted) == "" {
		return nil, &services.ServiceError{Kind: services.ErrUnprocessable, Message: "Provider has no API key configured"}
	}
	if h.deps.Secrets == nil || !h.deps.Secrets.Available() {
		return nil, &services.ServiceError{Kind: services.ErrServiceUnavailable, Message: "Keyring unavailable — API key cannot be read"}
	}
	apiKey, derr := h.deps.Secrets.Decrypt(*provider.APIKeyEncrypted)
	if derr != nil {
		return nil, &services.ServiceError{Kind: services.ErrServiceUnavailable, Message: "Stored API key could not be decrypted"}
	}
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		modelID = strings.TrimSpace(provider.DefaultModel)
	}
	if modelID == "" {
		return nil, &services.ServiceError{Kind: services.ErrValidation, Message: "No model selected for the security audit"}
	}

	workspaceRoot := ws.LocalPath
	readOnlyTools := []string{"list_files", "read_file", "search_code", "git_diff"}
	toolSpecs := agent.DefaultToolSpecs(readOnlyTools)
	systemPrompt := "You are Mothership Vibe's read-only security reviewer. You inspect changes for security problems and report fixed-shape JSON findings. You never modify files or run commands."

	findings, err := h.deps.Safety.RunAudit(ctx, workspaceID, func(callCtx context.Context, prompt string) (string, error) {
		res, runErr := h.deps.Orchestrator.Run(callCtx, agent.RunRequest{
			ProviderBaseURL:  provider.BaseURL,
			ProviderProtocol: provider.Protocol,
			APIKey:           apiKey,
			Model:            modelID,
			SystemPrompt:     systemPrompt,
			Messages:         []agent.Message{{Role: "user", Content: prompt}},
			WorkspaceRoot:    workspaceRoot,
			Tools:            toolSpecs,
			MaxSteps:         6,
			Registry:         h.deps.Registry,
			OnApproval: func(_ context.Context, call agent.ApprovalRequest) agent.ApprovalResult {
				resource, callPath := policyCall(call.ToolName, call.Arguments, workspaceRoot)
				decision := policy.Evaluate(policy.Config{}, policy.Request{
					Mode:      policy.ModeReadOnly,
					Tool:      call.ToolName,
					Resource:  resource,
					Path:      callPath,
					Workspace: workspaceRoot,
				})
				if decision.Effect == policy.EffectAllow && !policy.IsMutatingTool(call.ToolName) {
					return agent.ApprovalResult{Approved: true, ApprovalStatus: "not_required"}
				}
				return agent.ApprovalResult{
					Approved:       false,
					ApprovalStatus: "not_required",
					Blocked:        "sandbox_violation",
					Reason:         "The security review is read-only; only read/list/search/diff tools are allowed.",
				}
			},
		})
		if runErr != nil {
			return "", runErr
		}
		for i := len(res.NewMessages) - 1; i >= 0; i-- {
			msg := res.NewMessages[i]
			if msg.Role == "assistant" && strings.TrimSpace(msg.Content) != "" {
				return msg.Content, nil
			}
		}
		return "", nil
	})
	if err != nil {
		var se *services.ServiceError
		if errors.As(err, &se) {
			return nil, err
		}
		return nil, &services.ServiceError{Kind: services.ErrServiceUnavailable, Message: "Security audit turn failed: " + err.Error()}
	}
	return findings, nil
}

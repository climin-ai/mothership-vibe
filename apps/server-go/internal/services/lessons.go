package services

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
)

// Phase 9 MR-15 — optional Memory lesson proposal for a human-reviewed report.
//
// The proposal is returned to the caller and never persisted or written to
// MEMORY.md. MA-2/MA-3 own durable storage; until then the only receiver is the
// in-memory test handoff in the agent package.

// LessonRuntime supplies the model/runtime collaborators for lesson proposals.
type LessonRuntime struct {
	Orchestrator    *agent.Orchestrator
	Secrets         *secrets.Store
	Providers       *ProviderService
	FallbackBreaker *agent.ProviderBreaker
	Receiver        agent.LessonReceiver
}

func (s *ReportsService) ConfigureLessons(rt LessonRuntime) {
	if s == nil {
		return
	}
	s.lessonMu.Lock()
	defer s.lessonMu.Unlock()
	if rt.FallbackBreaker == nil {
		rt.FallbackBreaker = agent.NewProviderBreaker(agent.DefaultFallbackBreakerTTL)
	}
	s.lessons = rt
}

func (s *ReportsService) lessonRuntime() LessonRuntime {
	s.lessonMu.Lock()
	defer s.lessonMu.Unlock()
	return s.lessons
}

type lessonStoredPart struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

func (s *ReportsService) reportModelRoles(ctx context.Context, doc *ReportDTO) *agent.ModelRoles {
	if s == nil || s.q == nil || doc == nil || strings.TrimSpace(doc.SessionID) == "" {
		return nil
	}
	sess, err := s.q.GetSession(ctx, doc.SessionID)
	if err != nil {
		return nil
	}
	if sess.ModelRolesJSON != nil {
		if roles := agent.ParseStoredModelRoles(*sess.ModelRolesJSON); roles != nil {
			return roles
		}
	}
	// Force coordinator sessions persist the launch role snapshot as a marker
	// part rather than sessions.model_roles_json.
	var all []db.Message
	cursor := ""
	for page := 0; page < 20; page++ {
		items, next, lerr := s.q.ListMessages(ctx, doc.SessionID, db.ListParams{Limit: 200, Cursor: cursor})
		if lerr != nil {
			break
		}
		all = append(all, items...)
		if next == nil || strings.TrimSpace(*next) == "" {
			break
		}
		cursor = *next
	}
	for i := len(all) - 1; i >= 0; i-- {
		m := all[i]
		if m.PartsJSON == nil || strings.TrimSpace(*m.PartsJSON) == "" {
			continue
		}
		var parts []lessonStoredPart
		if json.Unmarshal([]byte(*m.PartsJSON), &parts) != nil {
			continue
		}
		for _, part := range parts {
			if part.Type != "data-model-roles" || len(part.Data) == 0 {
				continue
			}
			var roles agent.ModelRoles
			if json.Unmarshal(part.Data, &roles) == nil {
				roles.Normalize()
				if !roles.IsEmpty() {
					return &roles
				}
			}
		}
	}
	return nil
}

type lessonModelEndpoint struct {
	providerID     string
	baseURL        string
	protocol       string
	apiKey         string
	modelID        string
	contextLength  int
	supportsVision bool
}

func (s *ReportsService) lessonModelMetadata(ctx context.Context, providers *ProviderService, providerID, modelID string) (int, bool) {
	if providers == nil || strings.TrimSpace(providerID) == "" || strings.TrimSpace(modelID) == "" {
		return 0, false
	}
	mctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	res, err := providers.Models(mctx, providerID, false)
	if err != nil || res == nil {
		return 0, false
	}
	for _, option := range res.Models {
		if option.ID == modelID {
			return option.ContextLength, option.SupportsVision
		}
	}
	return 0, false
}

func (s *ReportsService) lessonEndpoint(ctx context.Context, rt LessonRuntime, assignment *agent.ModelRoleAssignment, role string) (*lessonModelEndpoint, error) {
	if assignment == nil || !assignment.IsComplete() {
		return nil, unprocessableErr("model_roles.%s is not configured for this report", role)
	}
	if rt.Secrets == nil || !rt.Secrets.Available() {
		return nil, &ServiceError{Kind: ErrSecretsUnavailable, Message: "The secret store is unavailable for the Memory model."}
	}
	provider, err := s.q.GetProvider(ctx, assignment.ProviderID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, unprocessableErr("Memory provider %q was not found", assignment.ProviderID)
		}
		return nil, err
	}
	if provider.APIKeyEncrypted == nil || strings.TrimSpace(*provider.APIKeyEncrypted) == "" {
		return nil, unprocessableErr("Memory provider %q has no API key", provider.ID)
	}
	apiKey, err := rt.Secrets.Decrypt(*provider.APIKeyEncrypted)
	if err != nil {
		return nil, &ServiceError{Kind: ErrSecretsUnavailable, Message: "The Memory provider key could not be decrypted."}
	}
	contextLength, modelVision := s.lessonModelMetadata(ctx, rt.Providers, provider.ID, assignment.ModelID)
	vision := modelVision || provider.SupportsVision
	return &lessonModelEndpoint{
		providerID: provider.ID, baseURL: provider.BaseURL, protocol: provider.Protocol,
		apiKey: apiKey, modelID: strings.TrimSpace(assignment.ModelID),
		contextLength: contextLength, supportsVision: vision,
	}, nil
}

func (s *ReportsService) lessonFallbackConfig(ctx context.Context, rt LessonRuntime, assignment *agent.ModelRoleAssignment, sourceProviderID string, sourceContext int) *agent.FallbackConfig {
	if assignment == nil || !assignment.IsComplete() {
		return nil
	}
	dest, err := s.lessonEndpoint(ctx, rt, assignment, agent.ModelRoleFallback)
	if err != nil {
		slog.Warn("lesson fallback unavailable", "provider", assignment.ProviderID, "error", err)
		return nil
	}
	return &agent.FallbackConfig{
		Role:                agent.ModelRoleMemory,
		SourceProviderID:    sourceProviderID,
		SourceContextLength: sourceContext,
		Destination: agent.FallbackDestination{
			ProviderID: dest.providerID, ModelID: dest.modelID,
			BaseURL: dest.baseURL, Protocol: dest.protocol, APIKey: dest.apiKey,
			SupportsVision: dest.supportsVision, ContextLength: dest.contextLength,
		},
		Breaker: rt.FallbackBreaker,
	}
}

func lessonAttemptForReport(doc *ReportDTO) int {
	if doc.Evaluation != nil && doc.Evaluation.Attempt > 0 {
		return doc.Evaluation.Attempt
	}
	if doc.Corrections.Used > 0 {
		return doc.Corrections.Used + 1
	}
	return 1
}

func lessonRequestForReport(doc *ReportDTO) agent.LessonRequest {
	findings := make([]agent.EvaluationFinding, 0, len(doc.Criteria))
	for _, c := range doc.Criteria {
		findings = append(findings, agent.EvaluationFinding{
			CriterionID: c.ID, StepID: c.StepID, Category: c.Category,
			Required: c.Required, Expected: c.Expected, Status: c.Status,
			Finding: c.Finding, EvidenceRefs: append([]string(nil), c.EvidenceRefs...),
		})
	}
	return agent.LessonRequest{
		ReportID: doc.ID, SessionID: doc.SessionID, RunID: doc.RunID, ForceRunID: doc.ForceRunID,
		Attempt: lessonAttemptForReport(doc), BriefVersion: doc.BriefVersion,
		CandidateDigest: doc.Candidate.CandidateDigest, Goal: doc.Goal,
		ReportStatus: doc.Status, ReviewStatus: doc.Review.Status, ReviewerNote: doc.Review.Note,
		OutcomeSummary: doc.Summary, OutcomeReason: doc.Reason,
		Findings: findings, Corrections: append([]agent.CorrectionEvent(nil), doc.Corrections.Events...),
		Evidence: doc.Evidence, CandidateDiff: doc.CandidateDiff,
	}
}

func (s *ReportsService) recordLessonModelCall(doc *ReportDTO, call agent.ModelCallRecord) {
	if s == nil || s.q == nil || doc == nil {
		return
	}
	// Force reports have no persisted parent run id reachable here; Code reports
	// carry the real parent turn, so usage is recorded against it.
	if strings.TrimSpace(doc.RunID) == "" || strings.TrimSpace(doc.SessionID) == "" ||
		strings.TrimSpace(call.ModelID) == "" || strings.TrimSpace(call.ID) == "" {
		return
	}
	rec := &db.ModelCallRecord{
		ID: call.ID, SessionID: doc.SessionID, ParentRunID: doc.RunID,
		Role: agent.ModelRoleMemory, Attempt: call.Attempt, ModelID: call.ModelID,
		Status: call.Status, InputTokens: call.InputTokens, OutputTokens: call.OutputTokens,
		CacheReadTokens: call.CacheReadTokens, CacheCreationTokens: call.CacheCreationTokens,
		CostUSD: call.CostUSD,
	}
	if prov := strings.TrimSpace(call.ProviderID); prov != "" {
		rec.ProviderID = &prov
	}
	if fallback := strings.TrimSpace(call.FallbackOfCallID); fallback != "" {
		rec.FallbackOfCallID = &fallback
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.q.CreateModelCall(ctx, rec); err != nil {
		slog.Warn("lesson model call usage could not be recorded", "call_id", call.ID, "error", err)
	}
}

func reportStaleError(doc *ReportDTO) error {
	return &ServiceError{
		Kind:    ErrConflict,
		Message: "Report is stale; the candidate or selection changed after the verdict",
		Details: map[string]any{"stale": true, "stale_reason": doc.StaleReason},
	}
}

// ProposeLesson runs the optional Memory model over an accepted, passing,
// non-stale report. It returns a proposal only; no report, memory file or
// workspace file is modified.
func (s *ReportsService) ProposeLesson(ctx context.Context, id string) (*agent.LessonProposal, error) {
	_, doc, err := s.loadAndRevalidate(ctx, id)
	if err != nil {
		return nil, err
	}
	if doc.Stale || !doc.VerdictValid {
		return nil, reportStaleError(doc)
	}
	if doc.Review.Status != ReviewStatusAccepted {
		return nil, &ServiceError{
			Kind:    ErrConflict,
			Message: "Report must be accepted before a reusable lesson can be proposed",
			Details: map[string]any{"review_status": doc.Review.Status},
		}
	}
	if doc.Status != ReportStatusPassed {
		return nil, &ServiceError{
			Kind:    ErrConflict,
			Message: "Only a passed report can propose a reusable lesson",
			Details: map[string]any{"status": doc.Status},
		}
	}
	rt := s.lessonRuntime()
	if rt.Orchestrator == nil {
		return nil, &ServiceError{Kind: ErrServiceUnavailable, Message: "The optional Memory model is not available."}
	}
	roles := s.reportModelRoles(ctx, doc)
	if roles == nil || roles.Memory == nil || !roles.Memory.IsComplete() {
		return nil, unprocessableErr("Optional Memory model is not configured for this report")
	}
	memory, err := s.lessonEndpoint(ctx, rt, roles.Memory, agent.ModelRoleMemory)
	if err != nil {
		return nil, err
	}
	fallback := s.lessonFallbackConfig(ctx, rt, roles.Fallback, memory.providerID, memory.contextLength)
	proposal, err := agent.RunLesson(ctx, agent.LessonRunRequest{
		LessonRequest:    lessonRequestForReport(doc),
		Orchestrator:     rt.Orchestrator,
		ProviderBaseURL:  memory.baseURL,
		ProviderProtocol: memory.protocol,
		ProviderID:       memory.providerID,
		APIKey:           memory.apiKey,
		Model:            memory.modelID,
		ReasoningEffort:  "default",
		Fallback:         fallback,
		Receiver:         rt.Receiver,
		OnModelCall:      func(call agent.ModelCallRecord) { s.recordLessonModelCall(doc, call) },
	})
	if err != nil {
		if errors.Is(err, agent.ErrLessonNotReviewed) || errors.Is(err, agent.ErrLessonNotPassed) {
			return nil, &ServiceError{Kind: ErrConflict, Message: err.Error()}
		}
		return nil, err
	}
	return proposal, nil
}

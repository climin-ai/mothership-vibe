package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Phase 9 MR-2 — recover a failed provider call (HARDENING.md §B.6/B.7).
//
// Fallback is an LLMClient wrapper. It retries only the failed model call at
// the client boundary, within the original role and permissions: the
// orchestrator's tools, approval gate and policy are never re-entered, and a
// fallback is used only when the user explicitly selected one (the Fallback
// role slot). Primary stream events are buffered until the call completes so
// partial output from a failed attempt is discarded rather than shown.

// Fallback event reasons (docs/API.md §7.1, packages/shared).
const (
	FallbackReasonConnection          = "connection_error"
	FallbackReasonTimeout             = "timeout"
	FallbackReasonRateLimited         = "rate_limited"
	FallbackReasonUpstream            = "upstream_error"
	FallbackReasonProviderLimit       = "provider_limit"
	FallbackReasonContextLength       = "context_length"
	FallbackReasonBreakerOpen         = "breaker_open"
	FallbackReasonIncompatibleInput   = "incompatible_input"
	FallbackReasonIncompatibleContext = "incompatible_context"
)

// DefaultFallbackBreakerTTL is the per-provider circuit-breaker window
// (HARDENING.md §B.6: default 5 minutes).
const DefaultFallbackBreakerTTL = 5 * time.Minute

// fallbackRetryAfterLimit is the Retry-After threshold above which a throttled
// 429 fails fast so fallback can take over (HARDENING.md §B.6).
const fallbackRetryAfterLimit = 10 * time.Second

// FallbackEndpoint identifies one provider/model side of a fallback switch.
type FallbackEndpoint struct {
	ProviderID string `json:"provider_id"`
	ModelID    string `json:"model_id"`
}

// FallbackEvent is one fallback decision/attempt for the stream layer.
type FallbackEvent struct {
	Role        string           `json:"role"`
	Source      FallbackEndpoint `json:"source"`
	Destination FallbackEndpoint `json:"destination"`
	Reason      string           `json:"reason"`
	Skipped     bool             `json:"skipped,omitempty"`
	Message     string           `json:"message,omitempty"`
}

// FallbackDestination is the explicitly configured fallback provider/model
// resolved by the host (credentials and compatibility metadata stay in Go).
type FallbackDestination struct {
	ProviderID     string
	ModelID        string
	BaseURL        string
	Protocol       string
	APIKey         string
	SupportsVision bool
	ContextLength  int
}

// FallbackConfig configures one role's fallback for a run. Provider/model IDs
// are used in the visible data-fallback event; credentials are never emitted.
type FallbackConfig struct {
	Role                string
	SourceProviderID    string
	SourceContextLength int
	Destination         FallbackDestination
	Breaker             *ProviderBreaker
}

// ProviderBreaker is the per-provider five-minute circuit breaker. It avoids
// hammering a provider that just failed: calls within the window go straight
// to the configured fallback, and the next call after expiry tries the
// primary provider again.
type ProviderBreaker struct {
	mu        sync.Mutex
	ttl       time.Duration
	now       func() time.Time
	openUntil map[string]time.Time
}

// NewProviderBreaker returns a breaker with the given window (<=0 means the
// five-minute default).
func NewProviderBreaker(ttl time.Duration) *ProviderBreaker {
	return NewProviderBreakerWithClock(ttl, time.Now)
}

// NewProviderBreakerWithClock is NewProviderBreaker with an injectable clock
// (tests and deterministic expiry checks).
func NewProviderBreakerWithClock(ttl time.Duration, now func() time.Time) *ProviderBreaker {
	if ttl <= 0 {
		ttl = DefaultFallbackBreakerTTL
	}
	if now == nil {
		now = time.Now
	}
	return &ProviderBreaker{ttl: ttl, now: now, openUntil: make(map[string]time.Time)}
}

// IsOpen reports whether providerID is still inside an open breaker window.
// An expired entry is cleared so the next call tries the primary again.
func (b *ProviderBreaker) IsOpen(providerID string) bool {
	if b == nil || strings.TrimSpace(providerID) == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	until, ok := b.openUntil[providerID]
	if !ok {
		return false
	}
	if !b.now().Before(until) {
		delete(b.openUntil, providerID)
		return false
	}
	return true
}

// Open marks providerID unavailable for the breaker window.
func (b *ProviderBreaker) Open(providerID string) {
	if b == nil || strings.TrimSpace(providerID) == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.openUntil[providerID] = b.now().Add(b.ttl)
}

// Close clears the breaker after a successful primary call.
func (b *ProviderBreaker) Close(providerID string) {
	if b == nil || strings.TrimSpace(providerID) == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.openUntil, providerID)
}

// FallbackClient wraps the primary LLMClient and performs at most one fallback
// hop per model call. OnFallback is invoked for every switch or visible skip.
type FallbackClient struct {
	primary    LLMClient
	cfg        FallbackConfig
	breaker    *ProviderBreaker
	OnFallback func(FallbackEvent)
	// OnCall, when set, receives one usage record per underlying provider call
	// attempt (primary and fallback separately). MR-6 accounting only.
	OnCall func(ModelCallRecord)
}

// NewFallbackClient wraps primary with an explicitly selected destination.
func NewFallbackClient(primary LLMClient, cfg FallbackConfig) *FallbackClient {
	if cfg.Role == "" {
		cfg.Role = ModelRoleExecutor
	}
	breaker := cfg.Breaker
	if breaker == nil {
		breaker = NewProviderBreaker(DefaultFallbackBreakerTTL)
	}
	return &FallbackClient{primary: primary, cfg: cfg, breaker: breaker}
}

func (f *FallbackClient) emit(ev FallbackEvent) {
	if f.OnFallback != nil {
		f.OnFallback(ev)
	}
}

func (f *FallbackClient) observeCall(ctx context.Context, req ChatRequest, id string, res ChatResult, err error, fallbackOf string) {
	if f.OnCall == nil || id == "" {
		return
	}
	in, out, cacheRead, cacheCreation := usageFields(res.Usage)
	f.OnCall(ModelCallRecord{
		ID:                  id,
		ProviderID:          req.ProviderID,
		ModelID:             req.Model,
		Status:              modelCallStatus(ctx, err),
		InputTokens:         in,
		OutputTokens:        out,
		CacheReadTokens:     cacheRead,
		CacheCreationTokens: cacheCreation,
		FallbackOfCallID:    fallbackOf,
	})
}

func (f *FallbackClient) breakerKey(req ChatRequest) string {
	if strings.TrimSpace(f.cfg.SourceProviderID) != "" {
		return strings.TrimSpace(f.cfg.SourceProviderID)
	}
	return strings.TrimSpace(req.BaseURL)
}

func requestHasImages(messages []Message) bool {
	for _, m := range messages {
		if len(m.Images) > 0 {
			return true
		}
	}
	return false
}

// StreamChat tries the primary; on an eligible failure it discards the
// partial result and retries the same call once against the selected fallback.
func (f *FallbackClient) StreamChat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResult, error) {
	if f.primary == nil {
		return ChatResult{}, errors.New("no LLM client configured for provider")
	}
	if err := ctx.Err(); err != nil {
		return ChatResult{}, err
	}

	source := FallbackEndpoint{ProviderID: f.cfg.SourceProviderID, ModelID: req.Model}
	dest := FallbackEndpoint{ProviderID: f.cfg.Destination.ProviderID, ModelID: f.cfg.Destination.ModelID}
	inputCompatible := !requestHasImages(req.Messages) || f.cfg.Destination.SupportsVision
	breakerKey := f.breakerKey(req)
	breakerOpen := f.breaker.IsOpen(breakerKey)

	// Breaker open: skip the failed provider when the fallback can serve this
	// input. If the input makes the fallback incompatible, still try the primary
	// (the only compatible target) and let the normal compatibility path apply.
	if breakerOpen && inputCompatible {
		f.emit(FallbackEvent{
			Role: f.cfg.Role, Source: source, Destination: dest,
			Reason: FallbackReasonBreakerOpen,
		})
		return f.callFallback(ctx, req, onEvent, "")
	}

	primaryReq := req
	if inputCompatible && primaryReq.RetryAfterLimit <= 0 {
		primaryReq.RetryAfterLimit = fallbackRetryAfterLimit
	}
	primaryCallID := ""
	if f.OnCall != nil {
		primaryCallID = NewModelCallID()
	}
	events, res, err := f.callBuffered(ctx, f.primary, primaryReq)
	if err == nil {
		f.observeCall(ctx, primaryReq, primaryCallID, res, nil, "")
		f.breaker.Close(breakerKey)
		flushStreamEvents(onEvent, events)
		return res, nil
	}
	f.observeCall(ctx, primaryReq, primaryCallID, res, err, "")
	// Partial output belongs to the failed attempt and is discarded. A user
	// cancellation never triggers fallback.
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return ChatResult{}, err
	}
	reason, trigger := classifyFallbackError(err)
	if !trigger {
		return ChatResult{}, err
	}
	// Network/outage/throttle failures open the provider breaker; a context
	// window overflow says nothing about the provider's health.
	if reason != FallbackReasonContextLength && !breakerOpen {
		f.breaker.Open(breakerKey)
	}
	if !inputCompatible {
		f.emit(FallbackEvent{
			Role: f.cfg.Role, Source: source, Destination: dest,
			Reason: FallbackReasonIncompatibleInput, Skipped: true,
			Message: "Fallback skipped: this turn has image attachments and the fallback model does not support vision.",
		})
		return ChatResult{}, err
	}
	if reason == FallbackReasonContextLength {
		if f.cfg.SourceContextLength <= 0 || f.cfg.Destination.ContextLength <= f.cfg.SourceContextLength {
			f.emit(FallbackEvent{
				Role: f.cfg.Role, Source: source, Destination: dest,
				Reason: FallbackReasonIncompatibleContext, Skipped: true,
				Message: "Fallback skipped: the fallback model's context window is not larger than the current model's.",
			})
			return ChatResult{}, err
		}
	}
	f.emit(FallbackEvent{Role: f.cfg.Role, Source: source, Destination: dest, Reason: reason})
	return f.callFallback(ctx, req, onEvent, primaryCallID)
}

func (f *FallbackClient) callFallback(ctx context.Context, req ChatRequest, onEvent func(StreamEvent), fallbackOfCallID string) (ChatResult, error) {
	freq := req
	freq.BaseURL = f.cfg.Destination.BaseURL
	freq.Protocol = f.cfg.Destination.Protocol
	freq.APIKey = f.cfg.Destination.APIKey
	freq.Model = f.cfg.Destination.ModelID
	freq.ProviderID = f.cfg.Destination.ProviderID
	// At most one hop: the fallback keeps its normal retry behavior but there
	// is no further provider behind it.
	freq.RetryAfterLimit = 0
	fallbackCallID := ""
	if f.OnCall != nil {
		fallbackCallID = NewModelCallID()
	}
	events, res, err := f.callBuffered(ctx, f.primary, freq)
	if err != nil {
		f.observeCall(ctx, freq, fallbackCallID, res, err, fallbackOfCallID)
		if ctx.Err() != nil {
			return ChatResult{}, ctx.Err()
		}
		return ChatResult{}, err
	}
	f.observeCall(ctx, freq, fallbackCallID, res, nil, fallbackOfCallID)
	flushStreamEvents(onEvent, events)
	return res, nil
}

// callBuffered buffers stream deltas so a failed attempt never leaks partial
// output to the caller/UI. The caller flushes only a successful call's events.
func (f *FallbackClient) callBuffered(ctx context.Context, client LLMClient, req ChatRequest) ([]StreamEvent, ChatResult, error) {
	var events []StreamEvent
	res, err := client.StreamChat(ctx, req, func(ev StreamEvent) {
		events = append(events, ev)
	})
	if err != nil {
		// Discard partial stream events but keep the reported usage so failed
		// calls can be accounted without leaking partial output.
		return nil, res, err
	}
	return events, res, nil
}

func flushStreamEvents(onEvent func(StreamEvent), events []StreamEvent) {
	if onEvent == nil {
		return
	}
	for _, ev := range events {
		onEvent(ev)
	}
}

// classifyFallbackError maps one failed model call to a fallback trigger.
// Only the HARDENING.md §B.6 triggers return true; auth failures, refusals,
// policy/denied actions, cancellation and other client errors never do.
func classifyFallbackError(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	if errors.Is(err, context.Canceled) {
		return "", false
	}
	if errors.Is(err, ErrProviderRedirect) {
		return "", false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return FallbackReasonTimeout, true
	}

	var ctxLen *ContextLengthError
	if errors.As(err, &ctxLen) {
		return FallbackReasonContextLength, true
	}
	var limit *ProviderLimitError
	if errors.As(err, &limit) {
		if limit.StatusCode == http.StatusTooManyRequests {
			return FallbackReasonRateLimited, true
		}
		return FallbackReasonProviderLimit, true
	}
	var streamErr *ProviderStreamError
	if errors.As(err, &streamErr) {
		lowerMsg := strings.ToLower(streamErr.Message)
		lowerType := strings.ToLower(streamErr.Type)
		if isRefusalOrPolicyText(lowerMsg) || containsAny(lowerType, "auth", "permission", "invalid_api_key") ||
			containsAny(lowerMsg, "invalid api key", "unauthorized", "forbidden") {
			return "", false
		}
		if isContextLengthText(lowerMsg) {
			return FallbackReasonContextLength, true
		}
		if containsAny(lowerType, "rate_limit", "rate") {
			return FallbackReasonRateLimited, true
		}
		return FallbackReasonUpstream, true
	}
	var httpErr *ProviderHTTPError
	if errors.As(err, &httpErr) {
		switch {
		case httpErr.StatusCode == http.StatusUnauthorized || httpErr.StatusCode == http.StatusForbidden:
			return "", false
		case httpErr.StatusCode == http.StatusTooManyRequests:
			return FallbackReasonRateLimited, true
		case httpErr.StatusCode >= 500:
			return FallbackReasonUpstream, true
		default:
			return "", false
		}
	}
	if errors.Is(err, ErrStreamInterrupted) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return FallbackReasonConnection, true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return FallbackReasonTimeout, true
		}
		return FallbackReasonConnection, true
	}
	if errors.Is(err, syscall.ETIMEDOUT) {
		return FallbackReasonTimeout, true
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNABORTED) ||
		errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) {
		return FallbackReasonConnection, true
	}
	return "", false
}

func isRefusalOrPolicyText(lower string) bool {
	return containsAny(lower,
		"content_filter", "content filter", "content policy", "content_policy",
		"policy violation", "policy_violation", "policy_blocked", "blocked by policy",
		"refusal", "refused", "moderation", "safety", "prohibited",
	)
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

// Phase 9 MR-4 — role lifecycle events and the executor change summary.

// MaxChangeSummaryChars bounds the persisted/streamed change summary text.
const MaxChangeSummaryChars = 8000

// ChangeSummary is the executor report persisted as a data-report marker part
// and reused as previous-report context on follow-up turns. It carries the
// final assistant change summary and changed file paths only (no transcripts
// or secrets beyond what the model itself summarized).
type ChangeSummary struct {
	RunID        string   `json:"run_id"`
	BriefVersion *int     `json:"brief_version"`
	Status       string   `json:"status"`
	Summary      string   `json:"summary"`
	ChangedFiles []string `json:"changed_files"`
}

// RoleEndStatusFor maps a run outcome to a role-end status.
func RoleEndStatusFor(res RunResult, runErr error, ctx context.Context) string {
	if runErr != nil {
		if errors.Is(runErr, context.Canceled) || ctx.Err() != nil {
			return "aborted"
		}
		return "failed"
	}
	switch res.FinishReason {
	case FinishReasonMaxSteps:
		return "max_steps"
	case FinishReasonBudgetExceeded:
		return "budget_exceeded"
	case FinishReasonStopped:
		return "stopped"
	default:
		return "completed"
	}
}

// SummarizeRunMessages returns the final assistant text of a run (bounded)
// as its change summary.
func SummarizeRunMessages(msgs []Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "assistant" && strings.TrimSpace(msgs[i].Content) != "" {
			summary := strings.TrimSpace(msgs[i].Content)
			if len(summary) > MaxChangeSummaryChars {
				summary = strings.TrimRight(summary[:MaxChangeSummaryChars], " \n\t") + "\n[summary truncated]"
			}
			return summary
		}
	}
	return ""
}

// ChangedFilesFromMessages extracts successful write_file paths from a run's
// new messages. It complements snapshot-diff discovery for non-git folders.
func ChangedFilesFromMessages(msgs []Message) []string {
	seen := map[string]bool{}
	for i := 0; i < len(msgs); i++ {
		if msgs[i].Role != "assistant" || len(msgs[i].ToolCalls) == 0 {
			continue
		}
		next := i + 1
		for _, tc := range msgs[i].ToolCalls {
			if next >= len(msgs) || msgs[next].Role != "tool" {
				continue
			}
			content := msgs[next].Content
			next++
			if tc.Function.Name != "write_file" || strings.HasPrefix(content, "blocked (") || strings.HasPrefix(content, "error:") {
				continue
			}
			var args struct {
				Path string `json:"path"`
			}
			if json.Unmarshal([]byte(tc.Function.Arguments), &args) == nil {
				if path := strings.TrimSpace(args.Path); path != "" {
					seen[path] = true
				}
			}
		}
	}
	return sortedKeys(seen)
}

// MergeChangedFiles adds extra paths (for example from a snapshot diff) and
// returns a sorted unique list.
func MergeChangedFiles(base []string, extra ...string) []string {
	seen := map[string]bool{}
	for _, path := range base {
		if p := strings.TrimSpace(path); p != "" {
			seen[p] = true
		}
	}
	for _, path := range extra {
		if p := strings.TrimSpace(path); p != "" {
			seen[p] = true
		}
	}
	return sortedKeys(seen)
}

func sortedKeys(set map[string]bool) []string {
	if len(set) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

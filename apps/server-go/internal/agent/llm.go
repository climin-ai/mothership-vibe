// Package agent holds the model-facing agent loop: the OpenAI-compatible
// streaming client, the system-prompt builder and the orchestrator that runs
// tool calls until the model stops or the step limit is reached.
package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Message is one chat-completions message (OpenAI wire format).
// Images holds inline image attachments for vision models; it is serialized
// as content parts by MarshalJSON (see multimodal.go) and never persisted.
type Message struct {
	Role              string      `json:"role"`
	Content           string      `json:"content"`
	ToolCalls         []ToolCall  `json:"tool_calls,omitempty"`
	ToolCallID        string      `json:"tool_call_id,omitempty"`
	Images            []ImagePart `json:"-"`
	Thinking          string      `json:"-"`
	ThinkingSignature string      `json:"-"`
}

// ToolCall is an assistant tool invocation.
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

// FunctionCall carries the tool name and JSON-encoded arguments.
type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ToolSpec is the function-calling schema advertised to the model.
type ToolSpec struct {
	Type     string       `json:"type"`
	Function FunctionSpec `json:"function"`
}

// FunctionSpec describes one tool for the model.
type FunctionSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// Usage is the token accounting reported by the provider.
type Usage struct {
	InputTokens         int `json:"input_tokens"`
	OutputTokens        int `json:"output_tokens"`
	CacheReadTokens     int `json:"cache_read_tokens"`
	CacheCreationTokens int `json:"cache_creation_tokens,omitempty"`
}

// Citation carries one source citation emitted during streaming (e.g., native
// /v1/messages citations_delta events).
type Citation struct {
	Type           string `json:"type,omitempty"`
	CitedText      string `json:"cited_text,omitempty"`
	URL            string `json:"url,omitempty"`
	Title          string `json:"title,omitempty"`
	DocumentIndex  *int   `json:"document_index,omitempty"`
	DocumentTitle  string `json:"document_title,omitempty"`
	StartCharIndex *int   `json:"start_char_index,omitempty"`
	EndCharIndex   *int   `json:"end_char_index,omitempty"`
}

// ChatRequest is one streaming chat-completions call.
type ChatRequest struct {
	BaseURL  string
	Protocol string
	// ProviderID identifies the selected provider for usage accounting; the
	// wire clients ignore it.
	ProviderID      string
	APIKey          string
	Model           string
	ReasoningEffort string
	Messages        []Message
	Tools           []ToolSpec
	// RetryAfterLimit is set by FallbackClient when a fallback is available:
	// a retryable 429 whose Retry-After exceeds this threshold fails fast
	// instead of sleeping, so fallback can take over (HARDENING.md §B.6).
	// Zero preserves the client's historic retry behavior (roles off).
	RetryAfterLimit time.Duration
}

// ChatResult is the completed assistant turn.
type ChatResult struct {
	Content           string
	Reasoning         string
	ThinkingSignature string
	Citations         []Citation
	ToolCalls         []ToolCall
	FinishReason      string
	Usage             Usage
}

// StreamEvent is one incremental delta passed to the caller.
type StreamEvent struct {
	Type           string // text_delta | reasoning_delta | tool_call_delta | citation_delta
	Text           string
	Citation       *Citation
	Index          int
	ID             string
	Name           string
	ArgumentsDelta string
}

const (
	EventTextDelta      = "text_delta"
	EventReasoningDelta = "reasoning_delta"
	EventToolCallDelta  = "tool_call_delta"
	EventCitationDelta  = "citation_delta"
)

// LLMClient is the swappable model client interface.
type LLMClient interface {
	StreamChat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResult, error)
}

// TokenCounter is optionally implemented by LLMClient adapters that provide a
// native server-side token-counting endpoint (e.g., /v1/messages/count_tokens).
type TokenCounter interface {
	CountTokens(ctx context.Context, req ChatRequest) (int, error)
}

// OpenAIClient talks to any OpenAI-compatible /chat/completions endpoint.
type OpenAIClient struct {
	HTTP       *http.Client
	MaxRetries int
	RetryBase  time.Duration
	sleep      func(time.Duration)
}

// NewOpenAIClient returns a client with a streaming-friendly HTTP client.
func NewOpenAIClient() *OpenAIClient {
	return &OpenAIClient{
		HTTP: &http.Client{
			CheckRedirect: NoRedirect,
			Transport: &http.Transport{
				ResponseHeaderTimeout: 60 * time.Second,
				IdleConnTimeout:       90 * time.Second,
			},
		},
		MaxRetries: 3,
		RetryBase:  250 * time.Millisecond,
		sleep:      time.Sleep,
	}
}

// mapReasoningEffort translates the UI effort level to the wire value.
// Preserve advertised values. The model chooses its own default when omitted.
func mapReasoningEffort(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "minimal", "low", "medium", "high", "max":
		return strings.ToLower(strings.TrimSpace(effort))
	default:
		return ""
	}
}

type chatCompletionRequest struct {
	Model           string      `json:"model"`
	Messages        []Message   `json:"messages"`
	Tools           []ToolSpec  `json:"tools,omitempty"`
	Stream          bool        `json:"stream"`
	StreamOptions   *streamOpts `json:"stream_options,omitempty"`
	ReasoningEffort string      `json:"reasoning_effort,omitempty"`
}

type streamOpts struct {
	IncludeUsage bool `json:"include_usage"`
}

type chatCompletionChunk struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		PromptTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// ProviderLimitError reports that the provider itself refused the request
// because an account-level limit is exhausted — HTTP 429 after the retry
// budget, 402, or a quota/credits/usage-limit body (provider rate limits,
// subscription windows such as 5-hour/weekly caps, exhausted credits). It is
// distinct from a transient failure: backing off further cannot clear it, so
// callers stop and let the user resume later.
type ProviderLimitError struct {
	Message string
	// StatusCode is the final HTTP status (429, 402 or the status whose body
	// carried a quota/credit message); 0 when unknown.
	StatusCode int
	// RetryAfter is the provider hint when the call failed fast on a long
	// Retry-After (HARDENING.md §B.6).
	RetryAfter time.Duration
}

func (e *ProviderLimitError) Error() string { return e.Message }

// ProviderHTTPError carries the HTTP status of a terminal provider failure so
// callers (fallback, tests) can classify it without parsing the message. The
// Error string is unchanged from the historic plain-error format.
type ProviderHTTPError struct {
	StatusCode int
	Body       string
	RetryAfter time.Duration
	Message    string
}

func (e *ProviderHTTPError) Error() string { return e.Message }

// ContextLengthError reports that the provider rejected the request because
// the transcript exceeds the model's context window. Fallback only triggers
// when the fallback model has a larger known window.
type ContextLengthError struct {
	StatusCode int
	Message    string
}

func (e *ContextLengthError) Error() string { return e.Message }

// ProviderStreamError reports an in-band SSE error frame from a provider
// (for example Anthropic's overloaded_error). The error text matches the
// historic "provider error: …" message.
type ProviderStreamError struct {
	Type    string
	Message string
}

func (e *ProviderStreamError) Error() string { return e.Message }

// ErrStreamInterrupted is returned when a provider closes an SSE stream
// before a finish reason or terminal marker arrived.
var ErrStreamInterrupted = errors.New("stream ended unexpectedly")

// ProviderHTTPFailure builds the typed error for one non-200 provider
// response while preserving the historic error message format.
func ProviderHTTPFailure(status int, body string) error {
	message := fmt.Sprintf("provider returned HTTP %d%s", status, formatProviderMessage(body))
	if IsContextLengthFailure(status, body) {
		return &ContextLengthError{StatusCode: status, Message: message}
	}
	if isProviderLimitStatus(status) || isProviderLimitBody(body) {
		return &ProviderLimitError{Message: message, StatusCode: status}
	}
	return &ProviderHTTPError{StatusCode: status, Body: body, Message: message}
}

// IsContextLengthFailure reports whether an HTTP error response means the
// prompt exceeded the model's context window.
func IsContextLengthFailure(status int, body string) bool {
	if status != http.StatusBadRequest && status != http.StatusRequestEntityTooLarge && status != http.StatusUnprocessableEntity {
		return false
	}
	return isContextLengthText(strings.ToLower(body))
}

func isContextLengthText(lower string) bool {
	for _, pattern := range []string{
		"context_length_exceeded",
		"context length exceeded",
		"maximum context length",
		"context window",
		"context length",
		"prompt is too long",
		"input is too long",
		"too many tokens",
		"token count exceeds",
		"exceeds the maximum number of tokens",
		"maximum number of tokens",
		"token limit exceeded",
	} {
		if strings.Contains(lower, pattern) {
			return true
		}
	}
	return false
}

// providerLimitStatuses are the HTTP statuses that always mean an account
// limit: 429 Too Many Requests (after retries) and 402 Payment Required.
func isProviderLimitStatus(code int) bool {
	return code == http.StatusTooManyRequests || code == http.StatusPaymentRequired
}

// providerLimitPatterns are body substrings (matched case-insensitively) that
// mark an account-level limit even on statuses outside the list above.
var providerLimitPatterns = []string{
	"quota", "insufficient_credit", "insufficient credit", "credit balance",
	"usage limit", "billing", "exceeded your",
}

func isProviderLimitBody(body string) bool {
	lower := strings.ToLower(body)
	for _, p := range providerLimitPatterns {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// StreamChat performs one streaming chat-completions call. 429/5xx and
// pre-response network errors are retried with backoff (max MaxRetries) —
// only before any byte has streamed, so a tool is never executed twice.
// When the retries are exhausted on an account-level limit the returned error
// is a *ProviderLimitError.
func (c *OpenAIClient) StreamChat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResult, error) {
	if strings.TrimSpace(req.BaseURL) == "" {
		return ChatResult{}, errors.New("provider base URL is empty")
	}
	if strings.TrimSpace(req.Model) == "" {
		return ChatResult{}, errors.New("model is empty")
	}

	payload := chatCompletionRequest{
		Model:           req.Model,
		Messages:        req.Messages,
		Tools:           req.Tools,
		Stream:          true,
		StreamOptions:   &streamOpts{IncludeUsage: true},
		ReasoningEffort: mapReasoningEffort(req.ReasoningEffort),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ChatResult{}, err
	}
	endpoint := strings.TrimRight(req.BaseURL, "/") + "/chat/completions"

	retries := c.MaxRetries
	if retries < 0 {
		retries = 0
	}
	sleepFn := c.sleep
	if sleepFn == nil {
		sleepFn = time.Sleep
	}

	var lastErr error
	lastStatus := 0
	lastBody := ""
	for attempt := 0; attempt <= retries; attempt++ {
		httpReq, rerr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if rerr != nil {
			return ChatResult{}, rerr
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream")
		if req.APIKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+req.APIKey)
		}

		resp, derr := c.HTTP.Do(httpReq)
		if derr != nil {
			if errors.Is(derr, ErrProviderRedirect) {
				return ChatResult{}, ErrProviderRedirect
			}
			lastErr = derr
			if ctx.Err() != nil || attempt == retries {
				return ChatResult{}, fmt.Errorf("provider request failed: %w", lastErr)
			}
			derrResp := retryDelay(c.RetryBase, attempt, nil)
			sleepFn(derrResp)
			continue
		}

		if resp.StatusCode == http.StatusOK {
			return parseSSEStream(resp.Body, onEvent)
		}

		// Error response: read a bounded snippet and decide whether to retry.
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		msg := strings.TrimSpace(string(snippet))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		lastStatus, lastBody = resp.StatusCode, msg
		lastErr = ProviderHTTPFailure(resp.StatusCode, msg)
		// HARDENING.md §B.6: a throttling 429 with a long Retry-After fails
		// fast when a fallback is available so fallback can take over.
		if resp.StatusCode == http.StatusTooManyRequests && req.RetryAfterLimit > 0 {
			if delay, ok := retryAfterHeaderDelay(resp.Header); ok && delay > req.RetryAfterLimit {
				return ChatResult{}, withRetryAfter(lastErr, delay)
			}
		}
		retryable := shouldRetryStatus(resp.StatusCode, resp.Header)
		if !retryable || attempt == retries || ctx.Err() != nil {
			return ChatResult{}, providerLimitOrLast(lastStatus, lastBody, lastErr)
		}
		sleepFn(retryDelay(c.RetryBase, attempt, resp.Header))
	}
	return ChatResult{}, providerLimitOrLast(lastStatus, lastBody, lastErr)
}

// providerLimitOrLast wraps the terminal error in a *ProviderLimitError when
// the final response showed an account-level limit.
func providerLimitOrLast(status int, body string, lastErr error) error {
	var ctxErr *ContextLengthError
	if errors.As(lastErr, &ctxErr) {
		return lastErr
	}
	if isProviderLimitStatus(status) || isProviderLimitBody(body) {
		var limit *ProviderLimitError
		if errors.As(lastErr, &limit) {
			if limit.StatusCode == 0 {
				limit.StatusCode = status
			}
			return lastErr
		}
		return &ProviderLimitError{Message: lastErr.Error(), StatusCode: status}
	}
	return lastErr
}

// withRetryAfter attaches the Retry-After hint to a limit error (creating a
// ProviderLimitError if the underlying error was plain).
func withRetryAfter(err error, delay time.Duration) error {
	var limit *ProviderLimitError
	if errors.As(err, &limit) {
		limit.RetryAfter = delay
		return limit
	}
	return &ProviderLimitError{Message: err.Error(), StatusCode: http.StatusTooManyRequests, RetryAfter: delay}
}

func formatProviderMessage(msg string) string {
	if msg == "" {
		return ""
	}
	return ": " + msg
}

// shouldRetryStatus decides whether an HTTP failure should be retried:
// honors `x-should-retry: false` (explicit server opt-out) and retries 409,
// 429 and 5xx (including 529 overloaded).
func shouldRetryStatus(status int, headers http.Header) bool {
	if headers != nil && strings.EqualFold(strings.TrimSpace(headers.Get("x-should-retry")), "false") {
		return false
	}
	return status == http.StatusConflict ||
		status == http.StatusTooManyRequests ||
		status >= 500
}

const maxRetryDelay = 30 * time.Second
const maxBackoffDelay = 8 * time.Second

// retryDelay computes the retry wait duration: honors `retry-after-ms`, then
// `Retry-After` (numeric seconds or HTTP-date), falling back to exponential
// backoff capped at 8s with 0–25% downward jitter to prevent thundering herds.
func retryDelay(base time.Duration, attempt int, headers http.Header) time.Duration {
	if d, ok := retryAfterHeaderDelay(headers); ok {
		return clampDuration(d, maxRetryDelay)
	}
	return jitteredBackoff(base, attempt, rand.Float64())
}

// retryAfterHeaderDelay parses retry-after-ms / Retry-After (seconds or an
// HTTP date) without clamping, so callers can compare it to a threshold.
func retryAfterHeaderDelay(headers http.Header) (time.Duration, bool) {
	if headers == nil {
		return 0, false
	}
	if rawMS := strings.TrimSpace(headers.Get("retry-after-ms")); rawMS != "" {
		if ms, err := strconv.ParseFloat(rawMS, 64); err == nil && ms >= 0 {
			return time.Duration(ms * float64(time.Millisecond)), true
		}
	}
	if rawAfter := strings.TrimSpace(headers.Get("Retry-After")); rawAfter != "" {
		if secs, err := strconv.ParseFloat(rawAfter, 64); err == nil && secs >= 0 {
			return time.Duration(secs * float64(time.Second)), true
		}
		if when, err := http.ParseTime(rawAfter); err == nil {
			d := time.Until(when)
			if d < 0 {
				d = 0
			}
			return d, true
		}
	}
	return 0, false
}

// jitteredBackoff computes exponential backoff capped at maxBackoffDelay with
// downward jitter of up to 25% (factor in [0, 1)).
func jitteredBackoff(base time.Duration, attempt int, factor float64) time.Duration {
	if base <= 0 {
		base = 500 * time.Millisecond
	}
	if attempt < 0 {
		attempt = 0
	}
	d := base << attempt
	if d <= 0 || d > maxBackoffDelay {
		d = maxBackoffDelay
	}
	if factor < 0 {
		factor = 0
	}
	if factor > 1 {
		factor = 1
	}
	jitter := 1.0 - factor*0.25
	return time.Duration(float64(d) * jitter)
}

func clampDuration(d, max time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	if d > max {
		return max
	}
	return d
}

// backoff keeps compatibility for callers passing a raw Retry-After string.
func backoff(base time.Duration, attempt int, retryAfter string) time.Duration {
	var h http.Header
	if retryAfter != "" {
		h = make(http.Header)
		h.Set("Retry-After", retryAfter)
	}
	return retryDelay(base, attempt, h)
}

// parseSSEStream consumes an OpenAI-compatible SSE stream.
func parseSSEStream(body io.ReadCloser, onEvent func(StreamEvent)) (ChatResult, error) {
	defer body.Close()

	var result ChatResult
	toolCalls := make(map[int]*ToolCall)
	order := []int{}

	emit := func(ev StreamEvent) {
		if onEvent != nil {
			onEvent(ev)
		}
	}

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	sawDone := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			sawDone = true
			break
		}
		var chunk chatCompletionChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue // ignore malformed keep-alive frames
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return result, &ProviderStreamError{Type: chunk.Error.Type, Message: "provider error: " + chunk.Error.Message}
		}
		if chunk.Usage != nil {
			result.Usage = Usage{
				InputTokens:  chunk.Usage.PromptTokens,
				OutputTokens: chunk.Usage.CompletionTokens,
			}
			if chunk.Usage.PromptTokensDetails != nil {
				result.Usage.CacheReadTokens = chunk.Usage.PromptTokensDetails.CachedTokens
			}
		}
		for _, choice := range chunk.Choices {
			delta := choice.Delta
			if delta.Content != "" {
				result.Content += delta.Content
				emit(StreamEvent{Type: EventTextDelta, Text: delta.Content})
			}
			if r := delta.ReasoningContent; r != "" {
				result.Reasoning += r
				emit(StreamEvent{Type: EventReasoningDelta, Text: r})
			} else if r := delta.Reasoning; r != "" {
				result.Reasoning += r
				emit(StreamEvent{Type: EventReasoningDelta, Text: r})
			}
			for _, tc := range delta.ToolCalls {
				idx := tc.Index
				existing, ok := toolCalls[idx]
				if !ok {
					existing = &ToolCall{Type: "function"}
					toolCalls[idx] = existing
					order = append(order, idx)
				}
				if tc.ID != "" {
					existing.ID = tc.ID
				}
				if tc.Function.Name != "" {
					existing.Function.Name = tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					existing.Function.Arguments += tc.Function.Arguments
				}
				emit(StreamEvent{
					Type:           EventToolCallDelta,
					Index:          idx,
					ID:             existing.ID,
					Name:           existing.Function.Name,
					ArgumentsDelta: tc.Function.Arguments,
				})
			}
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				result.FinishReason = *choice.FinishReason
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return result, fmt.Errorf("stream interrupted: %w", err)
	}
	if !sawDone && result.FinishReason == "" {
		return result, ErrStreamInterrupted
	}

	// Collect tool calls in index order.
	if len(order) > 0 {
		// sort indices ascending without importing sort for tiny slices
		for i := 1; i < len(order); i++ {
			for j := i; j > 0 && order[j-1] > order[j]; j-- {
				order[j-1], order[j] = order[j], order[j-1]
			}
		}
		for _, idx := range order {
			tc := toolCalls[idx]
			if tc.ID == "" {
				tc.ID = fmt.Sprintf("call_%d", idx)
			}
			if tc.Function.Arguments == "" {
				tc.Function.Arguments = "{}"
			}
			result.ToolCalls = append(result.ToolCalls, *tc)
		}
	}
	return result, nil
}

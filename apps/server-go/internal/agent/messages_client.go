package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultMessagesVersion is the API version header for /v1/messages.
	DefaultMessagesVersion = "2023-06-01"
	// DefaultMessagesMaxTokens is used when ChatRequest does not specify a cap.
	DefaultMessagesMaxTokens = 4096
)

// MessagesClient is a native /v1/messages adapter implementing LLMClient and
// TokenCounter. It preserves prompt-cache creation/read accounting, signed
// thinking blocks, citations, and server-side token counting without changing
// OpenAIClient behavior.
type MessagesClient struct {
	HTTP       *http.Client
	APIVersion string
	MaxTokens  int
	MaxRetries int
	RetryBase  time.Duration
	UseBearer  bool
	sleep      func(time.Duration)
}

// NewMessagesClient returns a streaming-friendly /v1/messages client.
func NewMessagesClient() *MessagesClient {
	return &MessagesClient{
		HTTP: &http.Client{
			CheckRedirect: NoRedirect,
			Transport: &http.Transport{
				ResponseHeaderTimeout: 60 * time.Second,
				IdleConnTimeout:       90 * time.Second,
			},
		},
		APIVersion: DefaultMessagesVersion,
		MaxTokens:  DefaultMessagesMaxTokens,
		MaxRetries: 3,
		RetryBase:  500 * time.Millisecond,
		sleep:      time.Sleep,
	}
}

type nativeMessagesRequest struct {
	OutputConfig map[string]string   `json:"output_config,omitempty"`
	Model        string              `json:"model"`
	MaxTokens    int                 `json:"max_tokens,omitempty"`
	System       string              `json:"system,omitempty"`
	Messages     []nativeMessage     `json:"messages"`
	Tools        []nativeToolSpec    `json:"tools,omitempty"`
	Stream       bool                `json:"stream,omitempty"`
	Thinking     *nativeThinkingConf `json:"thinking,omitempty"`
}

type nativeThinkingConf struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens,omitempty"`
}

type nativeMessage struct {
	Role    string               `json:"role"`
	Content []nativeContentBlock `json:"content"`
}

type nativeContentBlock struct {
	Type      string            `json:"type"`
	Text      string            `json:"text,omitempty"`
	Thinking  string            `json:"thinking,omitempty"`
	Signature string            `json:"signature,omitempty"`
	ID        string            `json:"id,omitempty"`
	Name      string            `json:"name,omitempty"`
	Input     json.RawMessage   `json:"input,omitempty"`
	ToolUseID string            `json:"tool_use_id,omitempty"`
	Content   string            `json:"content,omitempty"`
	Source    *nativeImgSource  `json:"source,omitempty"`
	CacheCtrl map[string]string `json:"cache_control,omitempty"`
}

type nativeImgSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type nativeToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

func (c *MessagesClient) endpoint(baseURL, suffix string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(strings.ToLower(base), "/messages") {
		base = base[:len(base)-len("/messages")]
	}
	if strings.HasSuffix(strings.ToLower(base), "/v1") {
		return base + suffix
	}
	return base + "/v1" + suffix
}

func (c *MessagesClient) setHeaders(req *http.Request, apiKey string, acceptSSE bool) {
	req.Header.Set("Content-Type", "application/json")
	if acceptSSE {
		req.Header.Set("Accept", "text/event-stream")
	}
	version := c.APIVersion
	if version == "" {
		version = DefaultMessagesVersion
	}
	req.Header.Set("anthropic-version", version)
	if apiKey != "" {
		if c.UseBearer {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		} else {
			req.Header.Set("x-api-key", apiKey)
		}
	}
}

func buildNativeMessagesRequest(req ChatRequest, maxTokens int, stream bool) nativeMessagesRequest {
	var systemParts []string
	var outMsgs []nativeMessage
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			if s := strings.TrimSpace(m.Content); s != "" {
				systemParts = append(systemParts, s)
			}
		case "user":
			var blocks []nativeContentBlock
			for _, img := range m.Images {
				if len(img.Data) > 0 && img.MediaType != "" {
					blocks = append(blocks, nativeContentBlock{
						Type: "image",
						Source: &nativeImgSource{
							Type:      "base64",
							MediaType: img.MediaType,
							Data:      base64.StdEncoding.EncodeToString(img.Data),
						},
					})
				}
			}
			if m.Content != "" || len(blocks) == 0 {
				blocks = append(blocks, nativeContentBlock{Type: "text", Text: m.Content})
			}
			outMsgs = append(outMsgs, nativeMessage{Role: "user", Content: blocks})
		case "assistant":
			var blocks []nativeContentBlock
			// Native /v1/messages requires echoing back signed thinking blocks
			// before text/tool_use on multi-turn tool follow-ups.
			if m.ThinkingSignature != "" {
				blocks = append(blocks, nativeContentBlock{
					Type:      "thinking",
					Thinking:  m.Thinking,
					Signature: m.ThinkingSignature,
				})
			}
			if m.Content != "" {
				blocks = append(blocks, nativeContentBlock{Type: "text", Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				raw := json.RawMessage(strings.TrimSpace(tc.Function.Arguments))
				if len(raw) == 0 || !json.Valid(raw) {
					raw = json.RawMessage("{}")
				}
				blocks = append(blocks, nativeContentBlock{
					Type:  "tool_use",
					ID:    tc.ID,
					Name:  tc.Function.Name,
					Input: raw,
				})
			}
			if len(blocks) > 0 {
				outMsgs = append(outMsgs, nativeMessage{Role: "assistant", Content: blocks})
			}
		case "tool":
			block := nativeContentBlock{
				Type:      "tool_result",
				ToolUseID: m.ToolCallID,
				Content:   m.Content,
			}
			if len(outMsgs) > 0 && outMsgs[len(outMsgs)-1].Role == "user" && len(outMsgs[len(outMsgs)-1].Content) > 0 && outMsgs[len(outMsgs)-1].Content[0].Type == "tool_result" {
				outMsgs[len(outMsgs)-1].Content = append(outMsgs[len(outMsgs)-1].Content, block)
			} else {
				outMsgs = append(outMsgs, nativeMessage{Role: "user", Content: []nativeContentBlock{block}})
			}
		}
	}

	var tools []nativeToolSpec
	for _, t := range req.Tools {
		schema := t.Function.Parameters
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		tools = append(tools, nativeToolSpec{
			Name:        t.Function.Name,
			Description: t.Function.Description,
			InputSchema: schema,
		})
	}

	out := nativeMessagesRequest{
		Model:    req.Model,
		System:   strings.Join(systemParts, "\n\n"),
		Messages: outMsgs,
		Tools:    tools,
		Stream:   stream,
	}
	switch req.ReasoningEffort {
	case "low", "medium", "high", "max":
		out.OutputConfig = map[string]string{"effort": req.ReasoningEffort}
	}
	if maxTokens > 0 {
		out.MaxTokens = maxTokens
	}
	return out
}

// StreamChat performs one streaming /v1/messages call.
func (c *MessagesClient) StreamChat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResult, error) {
	if strings.TrimSpace(req.BaseURL) == "" {
		return ChatResult{}, errors.New("provider base URL is empty")
	}
	if strings.TrimSpace(req.Model) == "" {
		return ChatResult{}, errors.New("model is empty")
	}
	maxTokens := c.MaxTokens
	if maxTokens <= 0 {
		maxTokens = DefaultMessagesMaxTokens
	}
	body, err := json.Marshal(buildNativeMessagesRequest(req, maxTokens, true))
	if err != nil {
		return ChatResult{}, err
	}
	url := c.endpoint(req.BaseURL, "/messages")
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
		httpReq, rerr := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if rerr != nil {
			return ChatResult{}, rerr
		}
		c.setHeaders(httpReq, req.APIKey, true)

		resp, derr := c.HTTP.Do(httpReq)
		if derr != nil {
			if errors.Is(derr, ErrProviderRedirect) {
				return ChatResult{}, ErrProviderRedirect
			}
			lastErr = derr
			if ctx.Err() != nil || attempt == retries {
				return ChatResult{}, fmt.Errorf("provider request failed: %w", lastErr)
			}
			sleepFn(retryDelay(c.RetryBase, attempt, nil))
			continue
		}
		if resp.StatusCode == http.StatusOK {
			return parseMessagesSSE(resp.Body, onEvent)
		}
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		msg := strings.TrimSpace(string(snippet))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		lastStatus, lastBody = resp.StatusCode, msg
		lastErr = ProviderHTTPFailure(resp.StatusCode, msg)
		if resp.StatusCode == http.StatusTooManyRequests && req.RetryAfterLimit > 0 {
			if delay, ok := retryAfterHeaderDelay(resp.Header); ok && delay > req.RetryAfterLimit {
				return ChatResult{}, withRetryAfter(lastErr, delay)
			}
		}
		if !shouldRetryStatus(resp.StatusCode, resp.Header) || attempt == retries || ctx.Err() != nil {
			return ChatResult{}, providerLimitOrLast(lastStatus, lastBody, lastErr)
		}
		sleepFn(retryDelay(c.RetryBase, attempt, resp.Header))
	}
	return ChatResult{}, providerLimitOrLast(lastStatus, lastBody, lastErr)
}

// CountTokens calls /v1/messages/count_tokens for exact pre-flight sizing.
func (c *MessagesClient) CountTokens(ctx context.Context, req ChatRequest) (int, error) {
	if strings.TrimSpace(req.BaseURL) == "" {
		return 0, errors.New("provider base URL is empty")
	}
	if strings.TrimSpace(req.Model) == "" {
		return 0, errors.New("model is empty")
	}
	body, err := json.Marshal(buildNativeMessagesRequest(req, 0, false))
	if err != nil {
		return 0, err
	}
	url := c.endpoint(req.BaseURL, "/messages/count_tokens")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	c.setHeaders(httpReq, req.APIKey, false)
	resp, err := c.HTTP.Do(httpReq)
	if err != nil {
		return 0, NormalizeProviderError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return 0, fmt.Errorf("count_tokens returned HTTP %d%s", resp.StatusCode, formatProviderMessage(strings.TrimSpace(string(snippet))))
	}
	var out struct {
		InputTokens int `json:"input_tokens"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, fmt.Errorf("decode count_tokens response: %w", err)
	}
	return out.InputTokens, nil
}

type nativeSSEEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		Usage *nativeUsage `json:"usage"`
	} `json:"message"`
	ContentBlock *struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
	Delta *struct {
		Type        string    `json:"type"`
		Text        string    `json:"text"`
		Thinking    string    `json:"thinking"`
		Signature   string    `json:"signature"`
		PartialJSON string    `json:"partial_json"`
		Citation    *Citation `json:"citation"`
		StopReason  string    `json:"stop_reason"`
	} `json:"delta"`
	Usage *nativeUsage `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type nativeUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

func applyNativeUsage(dst *Usage, src *nativeUsage) {
	if src == nil {
		return
	}
	if src.InputTokens > 0 {
		dst.InputTokens = src.InputTokens
	}
	if src.OutputTokens > 0 {
		dst.OutputTokens = src.OutputTokens
	}
	if src.CacheReadInputTokens > 0 {
		dst.CacheReadTokens = src.CacheReadInputTokens
	}
	if src.CacheCreationInputTokens > 0 {
		dst.CacheCreationTokens = src.CacheCreationInputTokens
	}
}

func parseMessagesSSE(body io.ReadCloser, onEvent func(StreamEvent)) (ChatResult, error) {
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
	sawStop := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") || !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var ev nativeSSEEvent
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "error":
			msg := "stream error"
			errType := ""
			if ev.Error != nil {
				if ev.Error.Message != "" {
					msg = ev.Error.Message
				}
				errType = ev.Error.Type
			}
			return result, &ProviderStreamError{Type: errType, Message: "provider error: " + msg}
		case "message_start":
			if ev.Message != nil {
				applyNativeUsage(&result.Usage, ev.Message.Usage)
			}
		case "content_block_start":
			if ev.ContentBlock != nil && ev.ContentBlock.Type == "tool_use" {
				tc := &ToolCall{
					ID:   ev.ContentBlock.ID,
					Type: "function",
					Function: FunctionCall{
						Name: ev.ContentBlock.Name,
					},
				}
				toolCalls[ev.Index] = tc
				order = append(order, ev.Index)
				emit(StreamEvent{
					Type:  EventToolCallDelta,
					Index: ev.Index,
					ID:    tc.ID,
					Name:  tc.Function.Name,
				})
			}
		case "content_block_delta":
			if ev.Delta == nil {
				continue
			}
			switch ev.Delta.Type {
			case "text_delta":
				result.Content += ev.Delta.Text
				emit(StreamEvent{Type: EventTextDelta, Text: ev.Delta.Text})
			case "thinking_delta":
				result.Reasoning += ev.Delta.Thinking
				emit(StreamEvent{Type: EventReasoningDelta, Text: ev.Delta.Thinking})
			case "signature_delta":
				result.ThinkingSignature += ev.Delta.Signature
			case "citations_delta":
				if ev.Delta.Citation != nil {
					cit := sanitizeCitation(*ev.Delta.Citation)
					result.Citations = append(result.Citations, cit)
					emit(StreamEvent{Type: EventCitationDelta, Citation: &cit})
				}
			case "input_json_delta":
				tc, ok := toolCalls[ev.Index]
				if !ok {
					tc = &ToolCall{Type: "function"}
					toolCalls[ev.Index] = tc
					order = append(order, ev.Index)
				}
				tc.Function.Arguments += ev.Delta.PartialJSON
				emit(StreamEvent{
					Type:           EventToolCallDelta,
					Index:          ev.Index,
					ID:             tc.ID,
					Name:           tc.Function.Name,
					ArgumentsDelta: ev.Delta.PartialJSON,
				})
			}
		case "message_delta":
			applyNativeUsage(&result.Usage, ev.Usage)
			if ev.Delta != nil && ev.Delta.StopReason != "" {
				result.FinishReason = ev.Delta.StopReason
			}
		case "message_stop":
			sawStop = true
		}
	}
	if err := scanner.Err(); err != nil {
		return result, fmt.Errorf("stream interrupted: %w", err)
	}
	if !sawStop && result.FinishReason == "" {
		return result, ErrStreamInterrupted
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
	return result, nil
}

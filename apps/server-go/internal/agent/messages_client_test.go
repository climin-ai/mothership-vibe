package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testMessagesClient() *MessagesClient {
	c := NewMessagesClient()
	c.RetryBase = time.Millisecond
	c.sleep = func(time.Duration) {}
	return c
}

func TestRetryDelayAndShouldRetry(t *testing.T) {
	// x-should-retry: false opts out even for 500/429.
	h := make(http.Header)
	h.Set("x-should-retry", "false")
	if shouldRetryStatus(http.StatusTooManyRequests, h) {
		t.Fatal("expected x-should-retry: false to disable retry on 429")
	}
	if !shouldRetryStatus(http.StatusConflict, nil) {
		t.Fatal("expected 409 Conflict to be retryable")
	}
	if !shouldRetryStatus(529, nil) {
		t.Fatal("expected 529 overloaded to be retryable")
	}
	if shouldRetryStatus(http.StatusBadRequest, nil) {
		t.Fatal("expected 400 Bad Request not to be retryable")
	}

	// retry-after-ms takes precedence over Retry-After.
	h = make(http.Header)
	h.Set("retry-after-ms", "250.5")
	h.Set("Retry-After", "99")
	if got := retryDelay(time.Second, 0, h); got < 250*time.Millisecond || got > 251*time.Millisecond {
		t.Fatalf("retry-after-ms delay = %v, want ~250.5ms", got)
	}

	// HTTP-date Retry-After is parsed.
	h = make(http.Header)
	h.Set("Retry-After", time.Now().Add(2*time.Second).UTC().Format(http.TimeFormat))
	if got := retryDelay(time.Second, 0, h); got <= 0 || got > 3*time.Second {
		t.Fatalf("HTTP-date Retry-After delay = %v, want (0, 3s]", got)
	}

	// Downward jitter stays in [75%, 100%] and caps at 8s.
	if got := jitteredBackoff(500*time.Millisecond, 0, 1.0); got != 375*time.Millisecond {
		t.Fatalf("jitteredBackoff(500ms, 0, 1) = %v, want 375ms", got)
	}
	if got := jitteredBackoff(500*time.Millisecond, 10, 0.0); got != 8*time.Second {
		t.Fatalf("jitteredBackoff cap = %v, want 8s", got)
	}
}

func TestOpenAIClientHonorsXShouldRetryAnd409(t *testing.T) {
	// x-should-retry: false stops retry immediately on 503.
	var noRetryAttempts atomic.Int32
	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		noRetryAttempts.Add(1)
		w.Header().Set("x-should-retry", "false")
		http.Error(w, "fatal", http.StatusServiceUnavailable)
	}))
	defer srv1.Close()

	if _, err := testClient().StreamChat(context.Background(), ChatRequest{
		BaseURL: srv1.URL + "/v1", Model: "m", Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil); err == nil {
		t.Fatal("expected error")
	}
	if noRetryAttempts.Load() != 1 {
		t.Fatalf("attempts = %d, want 1 when x-should-retry: false", noRetryAttempts.Load())
	}

	// 409 retries once and succeeds.
	var conflictAttempts atomic.Int32
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conflictAttempts.Add(1) == 1 {
			http.Error(w, "conflict", http.StatusConflict)
			return
		}
		writeSSE(w, `{"choices":[{"delta":{"content":"recovered"},"finish_reason":"stop"}]}`)
	}))
	defer srv2.Close()

	res, err := testClient().StreamChat(context.Background(), ChatRequest{
		BaseURL: srv2.URL + "/v1", Model: "m", Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil || res.Content != "recovered" || conflictAttempts.Load() != 2 {
		t.Fatalf("409 retry = %+v, err=%v, attempts=%d", res, err, conflictAttempts.Load())
	}
}

func TestMessagesClientStreamingThinkingCitationsCacheAndTools(t *testing.T) {
	var gotReq map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("x-api-key") != "secret-k" || r.Header.Get("anthropic-version") == "" {
			http.Error(w, "bad headers", http.StatusUnauthorized)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&gotReq)
		w.Header().Set("Content-Type", "text/event-stream")
		frames := []string{
			`{"type":"message_start","message":{"usage":{"input_tokens":100,"cache_read_input_tokens":40,"cache_creation_input_tokens":20}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"step 1"}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_abc"}}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"text"}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Answer"}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"citations_delta","citation":{"type":"web_search_result_location","url":"https://example.com","title":"Example"}}}`,
			`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"tu_1","name":"read_file"}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"a.txt\"}"}}`,
			`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":55}}`,
			`{"type":"message_stop"}`,
		}
		for _, f := range frames {
			fmt.Fprintf(w, "data: %s\n\n", f)
		}
	}))
	defer srv.Close()

	var citEvents int
	res, err := testMessagesClient().StreamChat(context.Background(), ChatRequest{
		BaseURL: srv.URL,
		APIKey:  "secret-k",
		Model:   "model-x",
		Messages: []Message{
			{Role: "system", Content: "be concise"},
			{Role: "user", Content: "read a.txt"},
		},
		Tools: DefaultToolSpecs([]string{"read_file"}),
	}, func(ev StreamEvent) {
		if ev.Type == EventCitationDelta {
			citEvents++
		}
	})
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	if res.Content != "Answer" || res.Reasoning != "step 1" || res.ThinkingSignature != "sig_abc" {
		t.Fatalf("unexpected content/thinking: %+v", res)
	}
	if res.Usage.InputTokens != 100 || res.Usage.OutputTokens != 55 || res.Usage.CacheReadTokens != 40 || res.Usage.CacheCreationTokens != 20 {
		t.Fatalf("unexpected usage: %+v", res.Usage)
	}
	if len(res.Citations) != 1 || citEvents != 1 || res.Citations[0].URL != "https://example.com" {
		t.Fatalf("unexpected citations: %+v (events=%d)", res.Citations, citEvents)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "tu_1" || res.ToolCalls[0].Function.Name != "read_file" || res.ToolCalls[0].Function.Arguments != `{"path":"a.txt"}` {
		t.Fatalf("unexpected tool calls: %+v", res.ToolCalls)
	}
	if gotReq["system"] != "be concise" {
		t.Fatalf("system not extracted: %v", gotReq["system"])
	}
	if _, ok := gotReq["tools"]; !ok {
		t.Fatal("tools missing from native request")
	}
}

func TestMessagesClientCountTokens(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages/count_tokens" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"input_tokens":321}`))
	}))
	defer srv.Close()

	n, err := testMessagesClient().CountTokens(context.Background(), ChatRequest{
		BaseURL:  srv.URL,
		APIKey:   "k",
		Model:    "m",
		Messages: []Message{{Role: "user", Content: strings.Repeat("hi ", 20)}},
	})
	if err != nil || n != 321 {
		t.Fatalf("CountTokens = %d, err=%v; want 321, nil", n, err)
	}
}

func TestMessagesReasoningEffort(t *testing.T) {
	for _, level := range []string{"default", "low", "medium", "high", "max"} {
		req := buildNativeMessagesRequest(ChatRequest{ReasoningEffort: level}, 1024, true)
		if level == "default" && req.OutputConfig != nil || level != "default" && req.OutputConfig["effort"] != level {
			t.Errorf("effort %s: %v", level, req.OutputConfig)
		}
	}
}

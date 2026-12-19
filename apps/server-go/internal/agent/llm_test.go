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

func writeSSE(w http.ResponseWriter, frames ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	flusher, _ := w.(http.Flusher)
	for _, f := range frames {
		fmt.Fprintf(w, "data: %s\n\n", f)
		if flusher != nil {
			flusher.Flush()
		}
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

func testClient() *OpenAIClient {
	c := NewOpenAIClient()
	c.RetryBase = time.Millisecond
	c.sleep = func(time.Duration) {}
	return c
}

func TestStreamChatTextAndUsage(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		writeSSE(w,
			`{"choices":[{"delta":{"content":"Hel"}}]}`,
			`{"choices":[{"delta":{"content":"lo"}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":3}}}`,
		)
	}))
	defer srv.Close()

	var events []StreamEvent
	res, err := testClient().StreamChat(context.Background(), ChatRequest{
		BaseURL:  srv.URL + "/v1",
		APIKey:   "test-key",
		Model:    "climin/code-fast",
		Messages: []Message{{Role: "user", Content: "hi"}},
		Tools:    DefaultToolSpecs([]string{"read_file"}),
	}, func(ev StreamEvent) { events = append(events, ev) })
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	if res.Content != "Hello" || res.FinishReason != "stop" {
		t.Fatalf("result = %+v", res)
	}
	if res.Usage.InputTokens != 12 || res.Usage.OutputTokens != 5 || res.Usage.CacheReadTokens != 3 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	if len(events) != 2 || events[0].Text != "Hel" || events[1].Text != "lo" || events[0].Type != EventTextDelta {
		t.Fatalf("events = %+v", events)
	}
	// Request shape.
	if got["stream"] != true || got["model"] != "climin/code-fast" {
		t.Fatalf("request = %+v", got)
	}
	if so, ok := got["stream_options"].(map[string]any); !ok || so["include_usage"] != true {
		t.Fatalf("stream_options = %+v", got["stream_options"])
	}
	if _, ok := got["tools"]; !ok {
		t.Fatal("tools missing from request")
	}
}

func TestStreamChatReasoningAndToolCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"choices":[{"delta":{"reasoning_content":"thinking..."}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"read_file","arguments":"{\"pa"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"a.txt\"}"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"name":"list_files","arguments":"{}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		)
	}))
	defer srv.Close()

	var events []StreamEvent
	res, err := testClient().StreamChat(context.Background(), ChatRequest{
		BaseURL: srv.URL + "/v1", Model: "m", Messages: []Message{{Role: "user", Content: "x"}},
	}, func(ev StreamEvent) { events = append(events, ev) })
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	if res.Reasoning != "thinking..." || res.FinishReason != "tool_calls" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("tool calls = %+v", res.ToolCalls)
	}
	if res.ToolCalls[0].ID != "call_a" || res.ToolCalls[0].Function.Name != "read_file" || res.ToolCalls[0].Function.Arguments != `{"path":"a.txt"}` {
		t.Fatalf("tool call 0 = %+v", res.ToolCalls[0])
	}
	if res.ToolCalls[1].ID != "call_b" || res.ToolCalls[1].Function.Name != "list_files" {
		t.Fatalf("tool call 1 = %+v", res.ToolCalls[1])
	}
	reasoning, toolDeltas := 0, 0
	for _, ev := range events {
		switch ev.Type {
		case EventReasoningDelta:
			reasoning++
		case EventToolCallDelta:
			toolDeltas++
		}
	}
	if reasoning != 1 || toolDeltas != 3 {
		t.Fatalf("events reasoning=%d toolDeltas=%d: %+v", reasoning, toolDeltas, events)
	}
}

func TestRetryOn5xxThenSuccess(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n <= 2 {
			w.Header().Set("Retry-After", "0")
			http.Error(w, "upstream down", http.StatusServiceUnavailable)
			return
		}
		writeSSE(w, `{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()

	res, err := testClient().StreamChat(context.Background(), ChatRequest{BaseURL: srv.URL + "/v1", Model: "m", Messages: []Message{{Role: "user", Content: "x"}}}, nil)
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	if res.Content != "ok" {
		t.Fatalf("content = %q", res.Content)
	}
	if attempts.Load() != 3 {
		t.Fatalf("attempts = %d, want 3", attempts.Load())
	}
}

func TestNoRetryOn4xx(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		http.Error(w, "bad request", http.StatusBadRequest)
	}))
	defer srv.Close()

	_, err := testClient().StreamChat(context.Background(), ChatRequest{BaseURL: srv.URL + "/v1", Model: "m", Messages: []Message{{Role: "user", Content: "x"}}}, nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 400") {
		t.Fatalf("err = %v, want HTTP 400", err)
	}
	if attempts.Load() != 1 {
		t.Fatalf("attempts = %d, want 1 (4xx is not retried)", attempts.Load())
	}
}

func TestRetryExhausted(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := testClient()
	c.MaxRetries = 2
	_, err := c.StreamChat(context.Background(), ChatRequest{BaseURL: srv.URL + "/v1", Model: "m", Messages: []Message{{Role: "user", Content: "x"}}}, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if attempts.Load() != 3 {
		t.Fatalf("attempts = %d, want 3 (1 + 2 retries)", attempts.Load())
	}
}

func TestStreamWithoutDoneIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"par\"}}]}\n\n")
		// No [DONE] and no finish_reason: stream ended unexpectedly.
	}))
	defer srv.Close()

	_, err := testClient().StreamChat(context.Background(), ChatRequest{BaseURL: srv.URL + "/v1", Model: "m", Messages: []Message{{Role: "user", Content: "x"}}}, nil)
	if err == nil || !strings.Contains(err.Error(), "ended unexpectedly") {
		t.Fatalf("err = %v, want ended unexpectedly", err)
	}
}

func TestReasoningEffortMapping(t *testing.T) {
	cases := map[string]string{"max": "high", "high": "high", "low": "low", "minimal": "minimal", "default": "", "": "", "bogus": ""}
	for in, want := range cases {
		if got := mapReasoningEffort(in); got != want {
			t.Errorf("mapReasoningEffort(%q) = %q, want %q", in, got, want)
		}
	}
	// Wire check: "max" is sent as "high"; "default" is omitted.
	for in, wantWire := range map[string]string{"max": "high", "default": ""} {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&got)
			writeSSE(w, `{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`)
		}))
		if _, err := testClient().StreamChat(context.Background(), ChatRequest{BaseURL: srv.URL + "/v1", Model: "m", ReasoningEffort: in, Messages: []Message{{Role: "user", Content: "x"}}}, nil); err != nil {
			t.Fatalf("effort %s: %v", in, err)
		}
		srv.Close()
		v, present := got["reasoning_effort"]
		if wantWire == "" && present {
			t.Fatalf("effort %q: reasoning_effort should be omitted, got %v", in, v)
		}
		if wantWire != "" && v != wantWire {
			t.Fatalf("effort %q: wire = %v, want %q", in, v, wantWire)
		}
	}
}

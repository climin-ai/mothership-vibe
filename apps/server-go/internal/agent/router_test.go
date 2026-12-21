package agent

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestIsNativeMessagesURL(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"https://api.anthropic.com", true},
		{"https://api.anthropic.com/v1", true},
		{"https://api.anthropic.com/v1/messages", true},
		{"https://api-staging.anthropic.com/v1", true},
		{"https://proxy.example.com/anthropic", true},
		{"https://proxy.example.com/anthropic/", true},
		{"https://proxy.example.com/v1/messages", true},
		{"https://proxy.example.com/v1/MESSAGES/", true},
		{"https://api.climin.ai/v1", false},
		{"https://api.fireworks.ai/inference/v1", false},
		{"http://127.0.0.1:8080/v1", false},
		{"http://localhost:11434/v1", false},
		{"", false},
		{"://bad-url", false},
	}
	for _, tc := range cases {
		if got := IsNativeMessagesURL(tc.url); got != tc.want {
			t.Errorf("IsNativeMessagesURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

func TestMessagesClientEndpointAvoidsDoubleMessagesSuffix(t *testing.T) {
	c := NewMessagesClient()
	cases := []struct {
		base, suffix, want string
	}{
		{"https://api.anthropic.com", "/messages", "https://api.anthropic.com/v1/messages"},
		{"https://api.anthropic.com/v1", "/messages", "https://api.anthropic.com/v1/messages"},
		{"https://api.anthropic.com/v1/messages", "/messages", "https://api.anthropic.com/v1/messages"},
		{"https://proxy.example.com/v1/messages/", "/messages/count_tokens", "https://proxy.example.com/v1/messages/count_tokens"},
	}
	for _, tc := range cases {
		if got := c.endpoint(tc.base, tc.suffix); got != tc.want {
			t.Errorf("endpoint(%q, %q) = %q, want %q", tc.base, tc.suffix, got, tc.want)
		}
	}
}

type fakeRoutingClient struct {
	calls atomic.Int32
	text  string
}

func (f *fakeRoutingClient) StreamChat(_ context.Context, _ ChatRequest, _ func(StreamEvent)) (ChatResult, error) {
	f.calls.Add(1)
	return ChatResult{Content: f.text, FinishReason: "stop"}, nil
}

func TestRoutingClientDispatchesByBaseURLAndCountsTokens(t *testing.T) {
	openai := &fakeRoutingClient{text: "openai"}
	var counted atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/messages/count_tokens" {
			counted.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"input_tokens":42}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	messages := testMessagesClient()
	router := NewRoutingClient(openai, messages)

	// OpenAI URL routes to OpenAI client and returns ErrTokenCountUnsupported.
	res, err := router.StreamChat(context.Background(), ChatRequest{BaseURL: "https://api.climin.ai/v1"}, nil)
	if err != nil || res.Content != "openai" || openai.calls.Load() != 1 {
		t.Fatalf("openai route: res=%+v err=%v calls=%d", res, err, openai.calls.Load())
	}
	if _, err := router.CountTokens(context.Background(), ChatRequest{BaseURL: "https://api.climin.ai/v1"}); !errors.Is(err, ErrTokenCountUnsupported) {
		t.Fatalf("openai CountTokens err = %v, want ErrTokenCountUnsupported", err)
	}

	// Native /v1/messages URL routes CountTokens to MessagesClient.
	n, err := router.CountTokens(context.Background(), ChatRequest{
		BaseURL:  srv.URL + "/v1/messages",
		APIKey:   "test-key",
		Model:    "model-x",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil || n != 42 || counted.Load() != 1 {
		t.Fatalf("messages CountTokens: n=%d err=%v hits=%d", n, err, counted.Load())
	}

	// Explicit protocol override wins over URL auto-detection.
	if got := ResolveProtocol("messages", "https://llm.internal/v1"); got != "messages" {
		t.Fatalf("ResolveProtocol(messages) = %q, want messages", got)
	}
	if got := ResolveProtocol("openai", "https://api.anthropic.com/v1"); got != "openai" {
		t.Fatalf("ResolveProtocol(openai) = %q, want openai", got)
	}

	// Signed thinking block round-trips on assistant history for /v1/messages.
	built := buildNativeMessagesRequest(ChatRequest{
		Model: "m",
		Messages: []Message{{
			Role:              "assistant",
			Thinking:          "step by step",
			ThinkingSignature: "sig_abc",
			Content:           "answer",
		}},
	}, 256, true)
	if len(built.Messages) != 1 || len(built.Messages[0].Content) != 2 ||
		built.Messages[0].Content[0].Type != "thinking" ||
		built.Messages[0].Content[0].Signature != "sig_abc" {
		t.Fatalf("expected thinking block with signature first, got %+v", built.Messages)
	}
}

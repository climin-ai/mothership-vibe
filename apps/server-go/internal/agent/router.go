package agent

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

// ErrTokenCountUnsupported is returned by RoutingClient.CountTokens when the
// selected upstream adapter does not implement TokenCounter.
var ErrTokenCountUnsupported = errors.New("provider does not support native token counting")

// IsNativeMessagesURL reports whether baseURL targets a native /v1/messages
// endpoint rather than an OpenAI-compatible /chat/completions endpoint.
//
// Matching stays intentionally conservative so existing OpenAI-compatible
// providers (custom proxies, Fireworks, Climin, local mocks) keep using
// OpenAIClient unless explicitly configured for a native Messages host or path.
func IsNativeMessagesURL(baseURL string) bool {
	trimmed := strings.TrimSpace(baseURL)
	if trimmed == "" {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "api.anthropic.com" || host == "api-staging.anthropic.com" {
		return true
	}
	path := strings.ToLower(strings.TrimRight(u.Path, "/"))
	return strings.HasSuffix(path, "/messages") || strings.HasSuffix(path, "/anthropic")
}

// ResolveProtocol resolves a provider's effective wire protocol ("openai" or
// "messages") from an optional explicit override ("auto"|"openai"|"messages")
// and baseURL.
func ResolveProtocol(protocol, baseURL string) string {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "messages":
		return "messages"
	case "openai":
		return "openai"
	default:
		if IsNativeMessagesURL(baseURL) {
			return "messages"
		}
		return "openai"
	}
}

// RoutingClient dispatches each model call between an OpenAI-compatible client
// (/chat/completions) and a native Messages client (/v1/messages) based on
// req.BaseURL. It implements both LLMClient and TokenCounter so callers can
// use native token counting whenever the target adapter supports it and fall
// back to EstimatePromptTokens otherwise.
type RoutingClient struct {
	OpenAI   LLMClient
	Messages LLMClient
}

// NewRoutingClient constructs a RoutingClient from OpenAI-compatible and native
// Messages adapters. Either field may be nil only if never selected.
func NewRoutingClient(openai, messages LLMClient) *RoutingClient {
	return &RoutingClient{
		OpenAI:   openai,
		Messages: messages,
	}
}

func (r *RoutingClient) selectClient(protocol, baseURL string) LLMClient {
	if ResolveProtocol(protocol, baseURL) == "messages" && r.Messages != nil {
		return r.Messages
	}
	return r.OpenAI
}

// StreamChat routes the streaming request to the matching protocol adapter.
func (r *RoutingClient) StreamChat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResult, error) {
	client := r.selectClient(req.Protocol, req.BaseURL)
	if client == nil {
		return ChatResult{}, errors.New("no LLM client configured for provider")
	}
	return client.StreamChat(ctx, req, onEvent)
}

// CountTokens delegates to the selected adapter when it implements TokenCounter.
func (r *RoutingClient) CountTokens(ctx context.Context, req ChatRequest) (int, error) {
	client := r.selectClient(req.Protocol, req.BaseURL)
	if tc, ok := client.(TokenCounter); ok {
		return tc.CountTokens(ctx, req)
	}
	return 0, ErrTokenCountUnsupported
}

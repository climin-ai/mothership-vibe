package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

type fakeLLMFn func(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResult, error)

func (f fakeLLMFn) StreamChat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResult, error) {
	return f(ctx, req, onEvent)
}

func fallbackTestConfig(sourceID string, dest FallbackDestination) FallbackConfig {
	return FallbackConfig{
		Role:                ModelRoleExecutor,
		SourceProviderID:    sourceID,
		SourceContextLength: 128000,
		Destination:         dest,
		Breaker:             NewProviderBreaker(DefaultFallbackBreakerTTL),
	}
}

func fallbackDestination(providerID, modelID, baseURL, protocol, apiKey string) FallbackDestination {
	return FallbackDestination{
		ProviderID:     providerID,
		ModelID:        modelID,
		BaseURL:        baseURL,
		Protocol:       protocol,
		APIKey:         apiKey,
		SupportsVision: false,
		ContextLength:  128000,
	}
}

func modelsServer(t *testing.T, modelID string, contextLength int, supportsVision bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			entry := map[string]any{"id": modelID, "name": modelID, "context_length": contextLength}
			if supportsVision {
				entry["supports_vision"] = true
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{entry}})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFallbackRecoversAfterExhaustedRetries(t *testing.T) {
	var primaryHits, fallbackHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		http.Error(w, "upstream down", http.StatusServiceUnavailable)
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		writeSSE(w, `{"choices":[{"delta":{"content":"recovered"},"finish_reason":"stop"}]}`)
	}))
	defer fallback.Close()

	primaryClient := testClient()
	primaryClient.MaxRetries = 2
	cfg := fallbackTestConfig("prov_primary", fallbackDestination("prov_fallback", "fallback-model", fallback.URL+"/v1", "openai", "fb-key"))
	fc := NewFallbackClient(primaryClient, cfg)
	var fallbackEvents []FallbackEvent
	var streamEvents []StreamEvent
	fc.OnFallback = func(ev FallbackEvent) { fallbackEvents = append(fallbackEvents, ev) }

	res, err := fc.StreamChat(context.Background(), ChatRequest{
		BaseURL: primary.URL + "/v1", Protocol: "openai", APIKey: "pk", Model: "primary-model",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, func(ev StreamEvent) { streamEvents = append(streamEvents, ev) })
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	if res.Content != "recovered" {
		t.Fatalf("content = %q, want recovered", res.Content)
	}
	if primaryHits.Load() != 3 {
		t.Fatalf("primary attempts = %d, want 3 (initial + 2 retries)", primaryHits.Load())
	}
	if fallbackHits.Load() != 1 {
		t.Fatalf("fallback attempts = %d, want 1", fallbackHits.Load())
	}
	if len(streamEvents) != 1 || streamEvents[0].Text != "recovered" {
		t.Fatalf("stream events = %+v", streamEvents)
	}
	if len(fallbackEvents) != 1 {
		t.Fatalf("fallback events = %+v", fallbackEvents)
	}
	ev := fallbackEvents[0]
	if ev.Reason != FallbackReasonUpstream || ev.Skipped || ev.Role != ModelRoleExecutor ||
		ev.Source.ProviderID != "prov_primary" || ev.Source.ModelID != "primary-model" ||
		ev.Destination.ProviderID != "prov_fallback" || ev.Destination.ModelID != "fallback-model" {
		t.Fatalf("fallback event = %+v", ev)
	}
}

func TestFallbackOn429LongRetryAfterFailsFast(t *testing.T) {
	var primaryHits, fallbackHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		w.Header().Set("Retry-After", "11")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		writeSSE(w, `{"choices":[{"delta":{"content":"fb"},"finish_reason":"stop"}]}`)
	}))
	defer fallback.Close()

	var sleeps atomic.Int32
	client := NewOpenAIClient()
	client.RetryBase = time.Millisecond
	client.MaxRetries = 3
	client.sleep = func(time.Duration) { sleeps.Add(1) }

	cfg := fallbackTestConfig("prov_primary", fallbackDestination("prov_fallback", "fallback-model", fallback.URL+"/v1", "openai", "fb-key"))
	fc := NewFallbackClient(client, cfg)
	var fallbackEvents []FallbackEvent
	fc.OnFallback = func(ev FallbackEvent) { fallbackEvents = append(fallbackEvents, ev) }

	res, err := fc.StreamChat(context.Background(), ChatRequest{
		BaseURL: primary.URL + "/v1", Model: "primary-model", Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	if res.Content != "fb" {
		t.Fatalf("content = %q", res.Content)
	}
	if primaryHits.Load() != 1 {
		t.Fatalf("primary attempts = %d, want 1 (long Retry-After fails fast)", primaryHits.Load())
	}
	if sleeps.Load() != 0 {
		t.Fatalf("sleeps = %d, want 0", sleeps.Load())
	}
	if fallbackHits.Load() != 1 {
		t.Fatalf("fallback attempts = %d, want 1", fallbackHits.Load())
	}
	if len(fallbackEvents) != 1 || fallbackEvents[0].Reason != FallbackReasonRateLimited {
		t.Fatalf("fallback events = %+v", fallbackEvents)
	}
}

func TestFallbackOn429ExhaustedRetries(t *testing.T) {
	var primaryHits, fallbackHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		w.Header().Set("Retry-After", "0")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		writeSSE(w, `{"choices":[{"delta":{"content":"fb"},"finish_reason":"stop"}]}`)
	}))
	defer fallback.Close()

	client := testClient()
	client.MaxRetries = 2
	cfg := fallbackTestConfig("prov_primary", fallbackDestination("prov_fallback", "fallback-model", fallback.URL+"/v1", "openai", "fb-key"))
	fc := NewFallbackClient(client, cfg)
	var fallbackEvents []FallbackEvent
	fc.OnFallback = func(ev FallbackEvent) { fallbackEvents = append(fallbackEvents, ev) }

	res, err := fc.StreamChat(context.Background(), ChatRequest{
		BaseURL: primary.URL + "/v1", Model: "primary-model", Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil || res.Content != "fb" {
		t.Fatalf("StreamChat = %+v, err=%v", res, err)
	}
	if primaryHits.Load() != 3 {
		t.Fatalf("primary attempts = %d, want 3", primaryHits.Load())
	}
	if fallbackHits.Load() != 1 || len(fallbackEvents) != 1 || fallbackEvents[0].Reason != FallbackReasonRateLimited {
		t.Fatalf("fallback hits=%d events=%+v", fallbackHits.Load(), fallbackEvents)
	}
}

func TestRolesOffKeepsLongRetryAfterBehavior(t *testing.T) {
	var primaryHits, sleeps atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		w.Header().Set("Retry-After", "11")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer primary.Close()
	client := NewOpenAIClient()
	client.RetryBase = time.Millisecond
	client.MaxRetries = 1
	client.sleep = func(time.Duration) { sleeps.Add(1) }
	_, err := client.StreamChat(context.Background(), ChatRequest{
		BaseURL: primary.URL + "/v1", Model: "m", Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	var limit *ProviderLimitError
	if !errors.As(err, &limit) {
		t.Fatalf("err = %T %v, want *ProviderLimitError", err, err)
	}
	if primaryHits.Load() != 2 || sleeps.Load() != 1 {
		t.Fatalf("hits=%d sleeps=%d, want 2/1 (roles-off keeps retry behavior)", primaryHits.Load(), sleeps.Load())
	}
}

func TestFallbackDiscardsPartialOutputStream(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"PARTIAL\"}}]}\n\n")
		fl.Flush()
		// Stream ends without finish_reason or [DONE].
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, `{"choices":[{"delta":{"content":"clean"},"finish_reason":"stop"}]}`)
	}))
	defer fallback.Close()

	cfg := fallbackTestConfig("prov_primary", fallbackDestination("prov_fallback", "fallback-model", fallback.URL+"/v1", "openai", "fb-key"))
	fc := NewFallbackClient(testClient(), cfg)
	var events []StreamEvent
	var fallbackEvents []FallbackEvent
	fc.OnFallback = func(ev FallbackEvent) { fallbackEvents = append(fallbackEvents, ev) }
	res, err := fc.StreamChat(context.Background(), ChatRequest{
		BaseURL: primary.URL + "/v1", Model: "primary-model", Messages: []Message{{Role: "user", Content: "hi"}},
	}, func(ev StreamEvent) { events = append(events, ev) })
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	if res.Content != "clean" {
		t.Fatalf("content = %q, want clean", res.Content)
	}
	if len(events) != 1 || events[0].Text != "clean" {
		t.Fatalf("events = %+v, want only the fallback delta", events)
	}
	if len(fallbackEvents) != 1 || fallbackEvents[0].Reason != FallbackReasonConnection {
		t.Fatalf("fallback events = %+v", fallbackEvents)
	}

	// If the fallback also fails mid-stream, no partial output leaks either.
	fallbackPartial := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ALSO-PARTIAL\"}}]}\n\n")
	}))
	defer fallbackPartial.Close()
	cfg2 := fallbackTestConfig("prov_primary", fallbackDestination("prov_fallback", "fallback-model", fallbackPartial.URL+"/v1", "openai", "fb-key"))
	fc2 := NewFallbackClient(testClient(), cfg2)
	events = nil
	res2, err2 := fc2.StreamChat(context.Background(), ChatRequest{
		BaseURL: primary.URL + "/v1", Model: "primary-model", Messages: []Message{{Role: "user", Content: "hi"}},
	}, func(ev StreamEvent) { events = append(events, ev) })
	if err2 == nil {
		t.Fatal("expected error when both calls fail")
	}
	if res2.Content != "" || len(events) != 0 {
		t.Fatalf("partial output leaked: content=%q events=%+v", res2.Content, events)
	}
}

func TestFallbackSkipsAuthFailures(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(fmt.Sprintf("http_%d", status), func(t *testing.T) {
			var fallbackHits atomic.Int32
			primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "bad key", status)
			}))
			defer primary.Close()
			fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fallbackHits.Add(1)
				writeSSE(w, `{"choices":[{"delta":{"content":"should-not-run"},"finish_reason":"stop"}]}`)
			}))
			defer fallback.Close()
			cfg := fallbackTestConfig("prov_primary", fallbackDestination("prov_fallback", "fallback-model", fallback.URL+"/v1", "openai", "fb-key"))
			fc := NewFallbackClient(testClient(), cfg)
			var fallbackEvents []FallbackEvent
			fc.OnFallback = func(ev FallbackEvent) { fallbackEvents = append(fallbackEvents, ev) }
			_, err := fc.StreamChat(context.Background(), ChatRequest{
				BaseURL: primary.URL + "/v1", Model: "primary-model", Messages: []Message{{Role: "user", Content: "hi"}},
			}, nil)
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", status)) {
				t.Fatalf("err = %v, want HTTP %d", err, status)
			}
			if fallbackHits.Load() != 0 || len(fallbackEvents) != 0 {
				t.Fatalf("fallback must not run on auth failure: hits=%d events=%+v", fallbackHits.Load(), fallbackEvents)
			}
		})
	}
}

func TestFallbackSkipsRefusalsPolicyAndDeniedActions(t *testing.T) {
	var fallbackHits atomic.Int32
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		writeSSE(w, `{"choices":[{"delta":{"content":"fb"},"finish_reason":"stop"}]}`)
	}))
	defer fallback.Close()
	dest := fallbackDestination("prov_fallback", "fallback-model", fallback.URL+"/v1", "openai", "fb-key")

	// Model refusal returned as a successful response (content_filter): no error, no fallback.
	refusalPrimary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, `{"choices":[{"delta":{"content":"I can't help with that."},"finish_reason":"content_filter"}]}`)
	}))
	defer refusalPrimary.Close()
	cfg := fallbackTestConfig("prov_primary", dest)
	fc := NewFallbackClient(testClient(), cfg)
	var events []FallbackEvent
	fc.OnFallback = func(ev FallbackEvent) { events = append(events, ev) }
	res, err := fc.StreamChat(context.Background(), ChatRequest{
		BaseURL: refusalPrimary.URL + "/v1", Model: "primary-model", Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil || res.FinishReason != "content_filter" || fallbackHits.Load() != 0 || len(events) != 0 {
		t.Fatalf("refusal triggered fallback: res=%+v err=%v hits=%d events=%+v", res, err, fallbackHits.Load(), events)
	}

	// In-band refusal / policy stream error: skipped.
	policyPrimary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, `{"error":{"message":"content policy violation","type":"invalid_request_error"}}`)
	}))
	defer policyPrimary.Close()
	fc = NewFallbackClient(testClient(), cfg)
	events = nil
	fc.OnFallback = func(ev FallbackEvent) { events = append(events, ev) }
	_, err = fc.StreamChat(context.Background(), ChatRequest{
		BaseURL: policyPrimary.URL + "/v1", Model: "primary-model", Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err == nil || fallbackHits.Load() != 0 || len(events) != 0 {
		t.Fatalf("policy stream error triggered fallback: err=%v hits=%d events=%+v", err, fallbackHits.Load(), events)
	}

	// Denied/policy action errors and redirects never trigger fallback.
	for _, primaryErr := range []error{
		errors.New("blocked (policy_blocked): shell disabled"),
		errors.New("approval denied by the user"),
		errors.New("action denied"),
		errors.New("model refused the request"),
		ErrProviderRedirect,
		context.Canceled,
	} {
		var calls atomic.Int32
		primary := fakeLLMFn(func(context.Context, ChatRequest, func(StreamEvent)) (ChatResult, error) {
			calls.Add(1)
			return ChatResult{}, primaryErr
		})
		fc := NewFallbackClient(primary, cfg)
		events = nil
		fc.OnFallback = func(ev FallbackEvent) { events = append(events, ev) }
		_, err := fc.StreamChat(context.Background(), ChatRequest{Model: "m", Messages: []Message{{Role: "user", Content: "hi"}}}, nil)
		if !errors.Is(err, primaryErr) && err.Error() != primaryErr.Error() {
			t.Fatalf("err = %v, want %v", err, primaryErr)
		}
		if calls.Load() != 1 || len(events) != 0 {
			t.Fatalf("error %v triggered fallback: calls=%d events=%+v", primaryErr, calls.Load(), events)
		}
	}
}

func TestFallbackContextLimitRequiresLargerWindow(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"This model's maximum context length is 128000 tokens","code":"context_length_exceeded"}}`, http.StatusBadRequest)
	}))
	defer primary.Close()
	var fallbackHits atomic.Int32
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		writeSSE(w, `{"choices":[{"delta":{"content":"long-window"},"finish_reason":"stop"}]}`)
	}))
	defer fallback.Close()

	// Larger fallback window: context-length failure recovers.
	dest := fallbackDestination("prov_fallback", "fallback-model", fallback.URL+"/v1", "openai", "fb-key")
	dest.ContextLength = 200000
	breaker := NewProviderBreaker(DefaultFallbackBreakerTTL)
	cfg := fallbackTestConfig("prov_primary", dest)
	cfg.Breaker = breaker
	fc := NewFallbackClient(testClient(), cfg)
	var events []FallbackEvent
	fc.OnFallback = func(ev FallbackEvent) { events = append(events, ev) }
	res, err := fc.StreamChat(context.Background(), ChatRequest{
		BaseURL: primary.URL + "/v1", Model: "primary-model", Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil || res.Content != "long-window" {
		t.Fatalf("StreamChat = %+v, err=%v", res, err)
	}
	if fallbackHits.Load() != 1 || len(events) != 1 || events[0].Reason != FallbackReasonContextLength || events[0].Skipped {
		t.Fatalf("fallback hits=%d events=%+v", fallbackHits.Load(), events)
	}
	if breaker.IsOpen("prov_primary") {
		t.Fatal("context length failure must not open the provider breaker")
	}

	// Same or smaller/unknown fallback window: skipped with a visible message.
	for _, fallbackWindow := range []int{128000, 100000, 0} {
		hitsBefore := fallbackHits.Load()
		dest2 := fallbackDestination("prov_fallback", "fallback-model", fallback.URL+"/v1", "openai", "fb-key")
		dest2.ContextLength = fallbackWindow
		fc2 := NewFallbackClient(testClient(), fallbackTestConfig("prov_primary", dest2))
		var events2 []FallbackEvent
		fc2.OnFallback = func(ev FallbackEvent) { events2 = append(events2, ev) }
		_, err := fc2.StreamChat(context.Background(), ChatRequest{
			BaseURL: primary.URL + "/v1", Model: "primary-model", Messages: []Message{{Role: "user", Content: "hi"}},
		}, nil)
		if err == nil || !strings.Contains(err.Error(), "HTTP 400") {
			t.Fatalf("err = %v, want primary HTTP 400", err)
		}
		if fallbackHits.Load() != hitsBefore {
			t.Fatalf("fallback window %d called fallback", fallbackWindow)
		}
		if len(events2) != 1 || !events2[0].Skipped || events2[0].Reason != FallbackReasonIncompatibleContext || events2[0].Message == "" {
			t.Fatalf("fallback window %d events = %+v", fallbackWindow, events2)
		}
	}
}

func TestFallbackSkipsIncompatibleInputs(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer primary.Close()
	var fallbackHits atomic.Int32
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		writeSSE(w, `{"choices":[{"delta":{"content":"fb"},"finish_reason":"stop"}]}`)
	}))
	defer fallback.Close()
	client := testClient()
	client.MaxRetries = 0

	imageReq := ChatRequest{
		BaseURL: primary.URL + "/v1", Model: "primary-model",
		Messages: []Message{{Role: "user", Content: "look", Images: []ImagePart{{MediaType: "image/png", Data: []byte{1, 2, 3}}}}},
	}
	dest := fallbackDestination("prov_fallback", "fallback-model", fallback.URL+"/v1", "openai", "fb-key")
	dest.SupportsVision = false
	fc := NewFallbackClient(client, fallbackTestConfig("prov_primary", dest))
	var events []FallbackEvent
	fc.OnFallback = func(ev FallbackEvent) { events = append(events, ev) }
	_, err := fc.StreamChat(context.Background(), imageReq, nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("err = %v, want HTTP 503", err)
	}
	if fallbackHits.Load() != 0 || len(events) != 1 || !events[0].Skipped ||
		events[0].Reason != FallbackReasonIncompatibleInput || !strings.Contains(events[0].Message, "vision") {
		t.Fatalf("vision skip hits=%d events=%+v", fallbackHits.Load(), events)
	}

	// Vision-capable fallback recovers image requests.
	dest.SupportsVision = true
	fc = NewFallbackClient(client, fallbackTestConfig("prov_primary", dest))
	events = nil
	fc.OnFallback = func(ev FallbackEvent) { events = append(events, ev) }
	res, err := fc.StreamChat(context.Background(), imageReq, nil)
	if err != nil || res.Content != "fb" {
		t.Fatalf("vision fallback = %+v err=%v", res, err)
	}
	if fallbackHits.Load() != 1 || len(events) != 1 || events[0].Skipped {
		t.Fatalf("vision fallback hits=%d events=%+v", fallbackHits.Load(), events)
	}

}

func TestFallbackSkipsCancellationAndRecoversTimeout(t *testing.T) {
	dest := fallbackDestination("prov_fallback", "fallback-model", "http://fallback.invalid/v1", "openai", "fb-key")
	// Canceled before the call: neither primary nor fallback runs.
	var calls atomic.Int32
	primary := fakeLLMFn(func(context.Context, ChatRequest, func(StreamEvent)) (ChatResult, error) {
		calls.Add(1)
		return ChatResult{Content: "primary"}, nil
	})
	fc := NewFallbackClient(primary, fallbackTestConfig("prov_primary", dest))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fc.StreamChat(ctx, ChatRequest{Model: "m"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("calls = %d, want 0", calls.Load())
	}

	// Canceled during the primary call: no fallback.
	var fallbackCalls atomic.Int32
	ctx2, cancel2 := context.WithCancel(context.Background())
	primary2 := fakeLLMFn(func(context.Context, ChatRequest, func(StreamEvent)) (ChatResult, error) {
		cancel2()
		return ChatResult{}, context.Canceled
	})
	fc = NewFallbackClient(primary2, fallbackTestConfig("prov_primary", dest))
	fc.OnFallback = func(ev FallbackEvent) { t.Fatalf("unexpected fallback event on cancel: %+v", ev) }
	if _, err := fc.StreamChat(ctx2, ChatRequest{Model: "m"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if fallbackCalls.Load() != 0 {
		t.Fatalf("fallback calls = %d, want 0", fallbackCalls.Load())
	}

	// A provider timeout while the parent context stays alive triggers fallback.
	var fallbackHits atomic.Int32
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		writeSSE(w, `{"choices":[{"delta":{"content":"after-timeout"},"finish_reason":"stop"}]}`)
	}))
	defer fallback.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(300 * time.Millisecond):
		}
		http.Error(w, "too slow", http.StatusGatewayTimeout)
	}))
	defer slow.Close()
	timeoutClient := NewOpenAIClient()
	timeoutClient.HTTP.Timeout = 30 * time.Millisecond
	timeoutClient.RetryBase = time.Millisecond
	timeoutClient.MaxRetries = 0
	timeoutClient.sleep = func(time.Duration) {}
	destTimeout := fallbackDestination("prov_fallback", "fallback-model", fallback.URL+"/v1", "openai", "fb-key")
	cfg := fallbackTestConfig("prov_primary", destTimeout)
	fc = NewFallbackClient(timeoutClient, cfg)
	var events []FallbackEvent
	fc.OnFallback = func(ev FallbackEvent) { events = append(events, ev) }
	res, err := fc.StreamChat(context.Background(), ChatRequest{
		BaseURL: slow.URL + "/v1", Model: "primary-model", Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil || res.Content != "after-timeout" {
		t.Fatalf("timeout fallback = %+v err=%v", res, err)
	}
	if fallbackHits.Load() != 1 || len(events) != 1 || events[0].Reason != FallbackReasonTimeout {
		t.Fatalf("timeout fallback hits=%d events=%+v", fallbackHits.Load(), events)
	}
}

func TestFallbackOneHop(t *testing.T) {
	var primaryHits, fallbackHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		http.Error(w, "primary down", http.StatusServiceUnavailable)
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		http.Error(w, "fallback down", http.StatusBadGateway)
	}))
	defer fallback.Close()
	client := testClient()
	client.MaxRetries = 0
	cfg := fallbackTestConfig("prov_primary", fallbackDestination("prov_fallback", "fallback-model", fallback.URL+"/v1", "openai", "fb-key"))
	fc := NewFallbackClient(client, cfg)
	var events []FallbackEvent
	fc.OnFallback = func(ev FallbackEvent) { events = append(events, ev) }
	_, err := fc.StreamChat(context.Background(), ChatRequest{
		BaseURL: primary.URL + "/v1", Model: "primary-model", Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("err = %v, want fallback HTTP 502", err)
	}
	if primaryHits.Load() != 1 || fallbackHits.Load() != 1 {
		t.Fatalf("hits primary=%d fallback=%d, want 1/1 (one hop only)", primaryHits.Load(), fallbackHits.Load())
	}
	if len(events) != 1 || events[0].Reason != FallbackReasonUpstream || events[0].Skipped {
		t.Fatalf("fallback events = %+v", events)
	}
}

func TestFallbackBreakerFiveMinutesAndExpiry(t *testing.T) {
	if DefaultFallbackBreakerTTL != 5*time.Minute {
		t.Fatalf("DefaultFallbackBreakerTTL = %v, want 5m", DefaultFallbackBreakerTTL)
	}
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	breaker := NewProviderBreakerWithClock(DefaultFallbackBreakerTTL, func() time.Time { return now })

	var primaryHealthy atomic.Bool
	var primaryHits, fallbackHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		if primaryHealthy.Load() {
			writeSSE(w, `{"choices":[{"delta":{"content":"primary-ok"},"finish_reason":"stop"}]}`)
			return
		}
		http.Error(w, "outage", http.StatusServiceUnavailable)
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		writeSSE(w, `{"choices":[{"delta":{"content":"fallback-ok"},"finish_reason":"stop"}]}`)
	}))
	defer fallback.Close()

	client := testClient()
	client.MaxRetries = 0
	cfg := fallbackTestConfig("prov_primary", fallbackDestination("prov_fallback", "fallback-model", fallback.URL+"/v1", "openai", "fb-key"))
	cfg.Breaker = breaker
	fc := NewFallbackClient(client, cfg)
	var events []FallbackEvent
	fc.OnFallback = func(ev FallbackEvent) { events = append(events, ev) }
	req := ChatRequest{
		BaseURL: primary.URL + "/v1", Model: "primary-model", Messages: []Message{{Role: "user", Content: "hi"}},
	}

	// First call: primary fails, fallback recovers, breaker opens.
	res, err := fc.StreamChat(context.Background(), req, nil)
	if err != nil || res.Content != "fallback-ok" {
		t.Fatalf("first call = %+v err=%v", res, err)
	}
	if primaryHits.Load() != 1 || fallbackHits.Load() != 1 || !breaker.IsOpen("prov_primary") {
		t.Fatalf("after first call primary=%d fallback=%d open=%v", primaryHits.Load(), fallbackHits.Load(), breaker.IsOpen("prov_primary"))
	}
	if len(events) != 1 || events[0].Reason != FallbackReasonUpstream {
		t.Fatalf("first events = %+v", events)
	}

	// Within 5 minutes: primary is skipped, fallback serves directly.
	now = now.Add(4*time.Minute + 59*time.Second)
	res, err = fc.StreamChat(context.Background(), req, nil)
	if err != nil || res.Content != "fallback-ok" {
		t.Fatalf("second call = %+v err=%v", res, err)
	}
	if primaryHits.Load() != 1 || fallbackHits.Load() != 2 {
		t.Fatalf("within breaker primary=%d fallback=%d, want 1/2", primaryHits.Load(), fallbackHits.Load())
	}
	if len(events) != 2 || events[1].Reason != FallbackReasonBreakerOpen || events[1].Skipped {
		t.Fatalf("second events = %+v", events)
	}

	// Five-minute expiry: the next call tries the primary again and closes the breaker.
	now = now.Add(2 * time.Second)
	primaryHealthy.Store(true)
	res, err = fc.StreamChat(context.Background(), req, nil)
	if err != nil || res.Content != "primary-ok" {
		t.Fatalf("after expiry = %+v err=%v", res, err)
	}
	if primaryHits.Load() != 2 || fallbackHits.Load() != 2 {
		t.Fatalf("after expiry primary=%d fallback=%d, want 2/2", primaryHits.Load(), fallbackHits.Load())
	}
	if breaker.IsOpen("prov_primary") {
		t.Fatal("breaker should be closed after primary success")
	}
	if len(events) != 2 {
		t.Fatalf("no fallback event should fire after expiry: %+v", events)
	}
}

func TestFallbackNormalizesProtocolThroughRouter(t *testing.T) {
	var primaryHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		http.Error(w, "openai down", http.StatusServiceUnavailable)
	}))
	defer primary.Close()

	var gotPath, gotKey string
	var gotBody map[string]any
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("x-api-key")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		for _, frame := range []string{
			`{"type":"message_start","message":{"usage":{"input_tokens":10}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"from-messages"}}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":4}}`,
			`{"type":"message_stop"}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", frame)
			if fl != nil {
				fl.Flush()
			}
		}
	}))
	defer fallback.Close()

	openai := testClient()
	openai.MaxRetries = 0
	messages := NewMessagesClient()
	messages.RetryBase = time.Millisecond
	messages.MaxRetries = 0
	messages.sleep = func(time.Duration) {}
	router := NewRoutingClient(openai, messages)

	dest := fallbackDestination("prov_anthropic", "claude-test", fallback.URL+"/v1/messages", "messages", "anthropic-key")
	cfg := fallbackTestConfig("prov_primary", dest)
	fc := NewFallbackClient(router, cfg)
	var events []FallbackEvent
	fc.OnFallback = func(ev FallbackEvent) { events = append(events, ev) }
	res, err := fc.StreamChat(context.Background(), ChatRequest{
		BaseURL: primary.URL + "/v1", Protocol: "openai", APIKey: "pk", Model: "primary-model",
		Messages: []Message{{Role: "system", Content: "sys"}, {Role: "user", Content: "hi"}},
		Tools:    DefaultToolSpecs([]string{"read_file"}),
	}, nil)
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	if res.Content != "from-messages" {
		t.Fatalf("content = %q", res.Content)
	}
	if primaryHits.Load() != 1 || len(events) != 1 || events[0].Destination.ProviderID != "prov_anthropic" {
		t.Fatalf("primary=%d events=%+v", primaryHits.Load(), events)
	}
	if gotPath != "/v1/messages" || gotKey != "anthropic-key" || gotBody["model"] != "claude-test" || gotBody["system"] != "sys" {
		t.Fatalf("messages fallback request path=%q key=%q body=%+v", gotPath, gotKey, gotBody)
	}
	if _, ok := gotBody["tools"]; !ok {
		t.Fatalf("tools missing from fallback request: %+v", gotBody)
	}
}

type countingTool struct {
	calls atomic.Int32
}

func (c *countingTool) Name() string { return "count_tool" }
func (c *countingTool) Execute(context.Context, string, json.RawMessage) tools.ToolResult {
	c.calls.Add(1)
	return tools.ToolResult{OK: true, Output: "counted"}
}

func TestOrchestratorFallbackZeroToolReplays(t *testing.T) {
	root := t.TempDir()
	var primaryHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		// Stream a partial tool call, then drop the connection without a finish reason.
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial \",\"tool_calls\":[{\"index\":0,\"id\":\"call_primary\",\"type\":\"function\",\"function\":{\"name\":\"count_tool\",\"arguments\":\"{}\"}}]}}]}\n\n")
		if fl != nil {
			fl.Flush()
		}
	}))
	defer primary.Close()

	var fallbackHits atomic.Int32
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := fallbackHits.Add(1)
		if n == 1 {
			writeSSE(w,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_fallback","type":"function","function":{"name":"count_tool","arguments":"{}"}}]}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			)
			return
		}
		writeSSE(w, `{"choices":[{"delta":{"content":"tool done"},"finish_reason":"stop"}]}`)
	}))
	defer fallback.Close()

	ct := &countingTool{}
	registry := tools.NewRegistry()
	registry.Register(ct)

	openai := testClient()
	openai.MaxRetries = 0
	messages := NewMessagesClient()
	messages.MaxRetries = 0
	messages.sleep = func(time.Duration) {}
	orch := NewOrchestrator(NewRoutingClient(openai, messages), registry)

	toolSpec := ToolSpec{Type: "function", Function: FunctionSpec{
		Name: "count_tool", Description: "counts calls",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{}},
	}}
	cfg := fallbackTestConfig("prov_primary", fallbackDestination("prov_fallback", "fallback-model", fallback.URL+"/v1", "openai", "fb-key"))
	var events []Event
	res, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: primary.URL + "/v1", ProviderProtocol: "openai", APIKey: "pk", Model: "primary-model",
		WorkspaceRoot: root, Messages: []Message{{Role: "user", Content: "use the tool"}},
		Tools:    []ToolSpec{toolSpec},
		OnEvent:  func(ev Event) { events = append(events, ev) },
		Fallback: &cfg,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.FinishReason != "stop" || res.Steps != 2 {
		t.Fatalf("result = %+v, want 2 steps stop", res)
	}
	if ct.calls.Load() != 1 {
		t.Fatalf("tool calls = %d, want exactly 1 (no replay of the failed call)", ct.calls.Load())
	}
	if primaryHits.Load() != 1 || fallbackHits.Load() != 2 {
		t.Fatalf("provider hits primary=%d fallback=%d, want 1/2 (breaker serves step 2)", primaryHits.Load(), fallbackHits.Load())
	}
	var fallbackEvents []FallbackEvent
	var toolStarts, toolResults []string
	for _, ev := range events {
		switch ev.Type {
		case "fallback":
			if ev.Fallback != nil {
				fallbackEvents = append(fallbackEvents, *ev.Fallback)
			}
		case "tool_call_start":
			toolStarts = append(toolStarts, ev.ToolCallID)
		case "tool_result":
			toolResults = append(toolResults, ev.ToolCallID)
		}
	}
	if len(fallbackEvents) != 2 || fallbackEvents[0].Reason != FallbackReasonConnection || fallbackEvents[1].Reason != FallbackReasonBreakerOpen {
		t.Fatalf("fallback events = %+v", fallbackEvents)
	}
	if len(toolStarts) != 1 || toolStarts[0] != "call_fallback" {
		t.Fatalf("tool_call_start events = %v, want only the fallback call", toolStarts)
	}
	if len(toolResults) != 1 || toolResults[0] != "call_fallback" {
		t.Fatalf("tool_result events = %v, want one execution", toolResults)
	}
}

package agent

import (
	"context"
	"fmt"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func TestOrchestratorRecordsEveryModelCallOnce(t *testing.T) {
	root := workspaceWithFile(t)
	srv := newScriptedServer(t,
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":50,"completion_tokens":10}}`,
		},
		[]string{
			`{"choices":[{"delta":{"content":"All done."},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":80,"completion_tokens":5}}`,
		},
	)
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	var calls []ModelCallRecord
	res, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), ProviderID: "prov_test", Model: "m",
		WorkspaceRoot: root, Messages: []Message{{Role: "user", Content: "read a.txt"}},
		Tools:     DefaultToolSpecs([]string{"read_file"}),
		SessionID: "sess_1", RunID: "run_1",
		Role: ModelRoleExecutor, RoleAttempt: 1,
		OnModelCall: func(rec ModelCallRecord) { calls = append(calls, rec) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("model calls = %d, want 2 (tool step + final)", len(calls))
	}
	ids := map[string]bool{}
	totalIn, totalOut := 0, 0
	for i, call := range calls {
		if call.ID == "" || ids[call.ID] {
			t.Fatalf("call %d id = %q (duplicates not allowed)", i, call.ID)
		}
		ids[call.ID] = true
		if call.Role != ModelRoleExecutor || call.Attempt != 1 || call.SessionID != "sess_1" ||
			call.ParentRunID != "run_1" || call.ProviderID != "prov_test" || call.ModelID != "m" ||
			call.Status != ModelCallStatusCompleted {
			t.Fatalf("call %d = %+v", i, call)
		}
		totalIn += call.InputTokens
		totalOut += call.OutputTokens
	}
	if totalIn != res.Usage.InputTokens || totalOut != res.Usage.OutputTokens || totalIn != 130 || totalOut != 15 {
		t.Fatalf("recorded usage %d/%d vs run %d/%d", totalIn, totalOut, res.Usage.InputTokens, res.Usage.OutputTokens)
	}
}

func TestFallbackClientRecordsFailedPrimaryUsageAndFallbackRelationshipOnce(t *testing.T) {
	var seenRequests []ChatRequest
	client := fakeLLMFn(func(_ context.Context, req ChatRequest, _ func(StreamEvent)) (ChatResult, error) {
		seenRequests = append(seenRequests, req)
		if req.Model == "primary-model" {
			return ChatResult{
				Content: "partial output must be discarded",
				Usage:   Usage{InputTokens: 30, OutputTokens: 4, CacheReadTokens: 2},
			}, ErrStreamInterrupted
		}
		return ChatResult{
			Content: "fallback ok",
			Usage:   Usage{InputTokens: 40, OutputTokens: 8, CacheReadTokens: 3},
		}, nil
	})
	dest := fallbackDestination("prov_fallback", "fallback-model", "http://fallback/v1", "openai", "fb-key")
	cfg := fallbackTestConfig("prov_primary", dest)
	fc := NewFallbackClient(client, cfg)
	var records []ModelCallRecord
	fc.OnCall = func(rec ModelCallRecord) { records = append(records, rec) }
	var events []StreamEvent
	res, err := fc.StreamChat(context.Background(), ChatRequest{
		BaseURL: "http://primary/v1", ProviderID: "prov_primary", Model: "primary-model",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, func(ev StreamEvent) { events = append(events, ev) })
	if err != nil || res.Content != "fallback ok" {
		t.Fatalf("StreamChat = %+v, err=%v", res, err)
	}
	if len(seenRequests) != 2 || seenRequests[0].ProviderID != "prov_primary" || seenRequests[1].ProviderID != "prov_fallback" {
		t.Fatalf("requests = %+v", seenRequests)
	}
	if len(events) != 0 { // fallback fake emitted no stream deltas
		t.Fatalf("events = %+v", events)
	}
	if len(records) != 2 {
		t.Fatalf("records = %+v, want 2 (failed primary + fallback)", records)
	}
	primary, fallback := records[0], records[1]
	if primary.ID == "" || primary.ProviderID != "prov_primary" || primary.ModelID != "primary-model" ||
		primary.Status != ModelCallStatusFailed || primary.InputTokens != 30 || primary.OutputTokens != 4 ||
		primary.CacheReadTokens != 2 || primary.FallbackOfCallID != "" {
		t.Fatalf("primary record = %+v", primary)
	}
	if fallback.ID == "" || fallback.ID == primary.ID || fallback.ProviderID != "prov_fallback" ||
		fallback.ModelID != "fallback-model" || fallback.Status != ModelCallStatusCompleted ||
		fallback.InputTokens != 40 || fallback.OutputTokens != 8 || fallback.CacheReadTokens != 3 ||
		fallback.FallbackOfCallID != primary.ID {
		t.Fatalf("fallback record = %+v", fallback)
	}
}

func TestFallbackClientRecordsBothFailedAttemptsWithReportedUsage(t *testing.T) {
	client := fakeLLMFn(func(_ context.Context, req ChatRequest, _ func(StreamEvent)) (ChatResult, error) {
		usage := Usage{InputTokens: 10, OutputTokens: 2}
		if req.Model == "fallback-model" {
			usage = Usage{InputTokens: 20, OutputTokens: 3}
		}
		return ChatResult{Usage: usage}, fmt.Errorf("provider request failed: %w", ErrStreamInterrupted)
	})
	dest := fallbackDestination("prov_fallback", "fallback-model", "http://fallback/v1", "openai", "fb-key")
	fc := NewFallbackClient(client, fallbackTestConfig("prov_primary", dest))
	var records []ModelCallRecord
	fc.OnCall = func(rec ModelCallRecord) { records = append(records, rec) }
	_, err := fc.StreamChat(context.Background(), ChatRequest{
		BaseURL: "http://primary/v1", ProviderID: "prov_primary", Model: "primary-model",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err == nil {
		t.Fatal("expected error when both attempts fail")
	}
	if len(records) != 2 || records[0].Status != ModelCallStatusFailed || records[1].Status != ModelCallStatusFailed {
		t.Fatalf("records = %+v", records)
	}
	if records[0].InputTokens != 10 || records[0].OutputTokens != 2 ||
		records[1].InputTokens != 20 || records[1].OutputTokens != 3 ||
		records[1].FallbackOfCallID != records[0].ID {
		t.Fatalf("failed usage/relationship not recorded: %+v", records)
	}
}

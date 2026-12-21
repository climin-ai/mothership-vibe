package agent

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBuildCompactTranscriptPrunesBulkyToolOutputs(t *testing.T) {
	big := strings.Repeat("T", 6000)
	history := joinTurns(
		toolTurn("read the file", "c1", "read_file", big),
		[]Message{{Role: "user", Content: "what next?"}, {Role: "assistant", Content: "next step"}},
	)
	transcript, pruned := BuildCompactTranscript(history, 0)
	if pruned != 1 {
		t.Fatalf("pruned = %d, want 1 (compact prunes every bulky read-only output)", pruned)
	}
	if strings.Contains(transcript, big) {
		t.Fatal("transcript still contains the bulky tool output")
	}
	for _, want := range []string{
		"### User\nread the file",
		"### Assistant",
		`[tool call: read_file({"path":"a.txt"})]`,
		"### Tool result (read_file)",
		"[pruned: read_file output (6000 chars) removed from context to save tokens — re-run the tool if you need it again]",
		"### User\nwhat next?",
		"### Assistant\nnext step",
	} {
		if !strings.Contains(transcript, want) {
			t.Errorf("transcript missing %q:\n%s", want, transcript)
		}
	}
}

func TestBuildCompactTranscriptSkipsSystemAndAttributesToolNames(t *testing.T) {
	history := []Message{
		{Role: "system", Content: "SYSTEM PROMPT SHOULD NOT APPEAR"},
		{Role: "user", Content: "hi"},
		{Role: "assistant", ToolCalls: []ToolCall{{ID: "c1", Type: "function", Function: FunctionCall{Name: "search_code", Arguments: `{"query":"x"}`}}}},
		{Role: "tool", ToolCallID: "c1", Content: "match"},
		{Role: "tool", ToolCallID: "orphan", Content: "no call"},
	}
	transcript, _ := BuildCompactTranscript(history, 0)
	if strings.Contains(transcript, "SYSTEM PROMPT SHOULD NOT APPEAR") {
		t.Fatal("system message leaked into the compact transcript")
	}
	if !strings.Contains(transcript, "### Tool result (search_code)\nmatch") {
		t.Errorf("tool name not attributed:\n%s", transcript)
	}
	if !strings.Contains(transcript, "### Tool result (tool)\nno call") {
		t.Errorf("orphan tool result not rendered:\n%s", transcript)
	}
}

func TestBuildCompactTranscriptBoundsSize(t *testing.T) {
	var history []Message
	for i := 0; i < 40; i++ {
		history = append(history,
			Message{Role: "user", Content: strings.Repeat("u", 1000) + "-" + string(rune('a'+i%26))},
			Message{Role: "assistant", Content: strings.Repeat("a", 1000)},
		)
	}
	history = append(history, Message{Role: "user", Content: "NEWEST MESSAGE"})
	const maxChars = 5000
	transcript, _ := BuildCompactTranscript(history, maxChars)
	if utf8.RuneCountInString(transcript) > maxChars {
		t.Fatalf("transcript length = %d runes, want <= %d", utf8.RuneCountInString(transcript), maxChars)
	}
	if !strings.HasPrefix(transcript, "[earlier transcript omitted: ") {
		t.Fatalf("transcript lacks the omission note: %q", transcript[:80])
	}
	if !strings.Contains(transcript, "NEWEST MESSAGE") {
		t.Fatal("newest message dropped from the bounded transcript")
	}
}

func TestBuildCompactTranscriptTruncatesSingleOversizedMessage(t *testing.T) {
	history := []Message{{Role: "user", Content: strings.Repeat("x", 20000)}}
	transcript, _ := BuildCompactTranscript(history, 1000)
	if got := utf8.RuneCountInString(transcript); got > 1000 {
		t.Fatalf("transcript length = %d runes, want <= 1000", got)
	}
	if !strings.HasSuffix(transcript, "…") {
		t.Fatal("oversized transcript was not marked as truncated")
	}
}

func TestBuildCompactTranscriptEmpty(t *testing.T) {
	transcript, pruned := BuildCompactTranscript(nil, 0)
	if transcript != "" || pruned != 0 {
		t.Fatalf("empty history → %q, pruned=%d", transcript, pruned)
	}
	systemOnly, _ := BuildCompactTranscript([]Message{{Role: "system", Content: "s"}}, 0)
	if systemOnly != "" {
		t.Fatalf("system-only history → %q, want empty", systemOnly)
	}
}

func TestCompactCallsProviderWithSummaryPrompt(t *testing.T) {
	big := strings.Repeat("B", 3000)
	history := joinTurns(
		toolTurn("inspect a.txt", "c1", "read_file", big),
		[]Message{{Role: "user", Content: "summarize the work"}},
	)
	srv := newScriptedServer(t, []string{
		`{"choices":[{"delta":{"content":"## Summary\n"}}]}`,
		`{"choices":[{"delta":{"content":"- did the thing"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":900,"completion_tokens":120,"prompt_tokens_details":{"cached_tokens":50}}}`,
	})
	res, err := Compact(context.Background(), testClient(), CompactRequest{
		BaseURL: srv.baseURL(), APIKey: "k", Model: "fake-model",
		Messages: history,
	})
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if res.Summary != "## Summary\n- did the thing" {
		t.Fatalf("summary = %q", res.Summary)
	}
	if res.Usage.InputTokens != 900 || res.Usage.OutputTokens != 120 || res.Usage.CacheReadTokens != 50 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	if res.PrunedOutputs != 1 {
		t.Fatalf("PrunedOutputs = %d, want 1", res.PrunedOutputs)
	}
	if srv.count() != 1 {
		t.Fatalf("provider calls = %d, want 1", srv.count())
	}
	req := srv.request(0)
	if len(req.Tools) != 0 {
		t.Fatalf("compact call advertised tools: %+v", req.Tools)
	}
	if len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[0].Content != CompactSystemPrompt {
		t.Fatalf("compact request messages = %+v", req.Messages)
	}
	if req.Messages[1].Role != "user" {
		t.Fatalf("second message role = %q", req.Messages[1].Role)
	}
	content := req.Messages[1].Content
	if !strings.Contains(content, "Summarize this conversation transcript for a continuation session:") {
		t.Fatalf("user prompt missing instruction: %q", content)
	}
	if !strings.Contains(content, "### User\ninspect a.txt") || !strings.Contains(content, "summarize the work") {
		t.Fatalf("transcript missing user messages: %q", content)
	}
	if strings.Contains(content, big) {
		t.Fatal("bulky tool output reached the summarizer unpruned")
	}
	if !strings.Contains(content, "[pruned: read_file output (3000 chars) removed") {
		t.Fatalf("tombstone missing from transcript: %q", content)
	}
}

func TestCompactErrors(t *testing.T) {
	if _, err := Compact(context.Background(), nil, CompactRequest{}); err == nil {
		t.Fatal("nil client accepted")
	}
	// Nothing to summarize.
	srv := newScriptedServer(t, []string{`{"choices":[{"delta":{"content":"x"},"finish_reason":"stop"}]}`})
	if _, err := Compact(context.Background(), testClient(), CompactRequest{
		BaseURL: srv.baseURL(), Model: "fake-model", Messages: []Message{{Role: "system", Content: "s"}},
	}); err == nil || !strings.Contains(err.Error(), "nothing to summarize") {
		t.Fatalf("empty transcript error = %v", err)
	}
	// Provider returns an empty summary.
	empty := newScriptedServer(t, []string{
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
	})
	if _, err := Compact(context.Background(), testClient(), CompactRequest{
		BaseURL: empty.baseURL(), Model: "fake-model",
		Messages: []Message{{Role: "user", Content: "hello"}},
	}); err == nil || !strings.Contains(err.Error(), "empty summary") {
		t.Fatalf("empty summary error = %v", err)
	}
	// Provider unreachable.
	bad := newScriptedServer(t)
	bad.srv.Close()
	if _, err := Compact(context.Background(), testClient(), CompactRequest{
		BaseURL: bad.baseURL(), Model: "fake-model",
		Messages: []Message{{Role: "user", Content: "hello"}},
	}); err == nil {
		t.Fatal("unreachable provider did not fail")
	}
}

func TestEstimatePromptTokensAndAutoCompactTrigger(t *testing.T) {
	msgs := []Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: strings.Repeat("a", 400)},
		{Role: "assistant", Content: strings.Repeat("b", 400)},
		{Role: "user", Content: "continue"},
	}
	est := EstimatePromptTokens(msgs, nil)
	if est < 200 || est > 260 {
		t.Fatalf("EstimatePromptTokens = %d, want ~218", est)
	}

	// Recommend-only mode emits compact_recommended when >= 85% of ContextLimit.
	recSrv := newScriptedServer(t, []string{
		`{"choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}`,
	})
	var sawRecommend bool
	orch := NewOrchestrator(testClient(), nil)
	if _, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: recSrv.baseURL(),
		Model:           "m",
		Messages:        msgs[1:],
		SystemPrompt:    "sys",
		ContextLimit:    220,
		AutoCompact:     false,
		OnEvent: func(ev Event) {
			if ev.Type == "compact_recommended" {
				sawRecommend = true
			}
		},
	}); err != nil {
		t.Fatalf("Run recommend: %v", err)
	}
	if !sawRecommend {
		t.Fatal("expected compact_recommended event")
	}

	// AutoCompact mode calls Compact first and emits auto_compacted.
	autoSrv := newScriptedServer(t,
		[]string{`{"choices":[{"delta":{"content":"compacted summary"},"finish_reason":"stop"}]}`},
		[]string{`{"choices":[{"delta":{"content":"final answer"},"finish_reason":"stop"}]}`},
	)
	var sawAuto bool
	res, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: autoSrv.baseURL(),
		Model:           "m",
		Messages:        msgs[1:],
		SystemPrompt:    "sys",
		ContextLimit:    220,
		AutoCompact:     true,
		OnEvent: func(ev Event) {
			if ev.Type == "auto_compacted" {
				sawAuto = true
			}
		},
	})
	if err != nil {
		t.Fatalf("Run auto-compact: %v", err)
	}
	if !sawAuto || !res.AutoCompacted || autoSrv.count() != 2 {
		t.Fatalf("auto-compact failed: sawAuto=%v res.AutoCompacted=%v calls=%d", sawAuto, res.AutoCompacted, autoSrv.count())
	}
}

func TestCompactSummaryMessage(t *testing.T) {
	msg := CompactSummaryMessage("  ## Summary\n- goal  \n")
	if !strings.HasPrefix(msg, CompactSummaryPrefix+"\n\n## Summary\n- goal") {
		t.Fatalf("summary message = %q", msg)
	}
}

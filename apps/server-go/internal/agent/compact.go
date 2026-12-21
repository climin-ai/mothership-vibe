package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// CompactSystemPrompt instructs the model to write the handoff summary that
// seeds a continuation session (POST /sessions/{id}/compact, docs/API.md §6.8).
const CompactSystemPrompt = `You are compacting a long conversation so it can continue in a fresh context window.
Write a dense, faithful handoff summary of the transcript that follows. The summary replaces the full history, so include everything the next turn needs:
- the user's goals and any explicit instructions or preferences
- decisions made and the reasons for them
- files read, created or changed (with paths) and what changed
- commands run and their relevant outcomes
- the current state of the work and what remains open
- important facts, values, errors or constraints discovered

Write plain Markdown with short section headings. Do not invent anything that is not in the transcript. Do not call tools. Keep it under 1500 words.`

// DefaultCompactMaxChars bounds the transcript text sent for summarization so
// the compact call itself never overflows the context window.
const DefaultCompactMaxChars = 120000

// DefaultAutoCompactRatio is the fraction of context_limit at which the
// orchestrator recommends or triggers automatic compaction.
const DefaultAutoCompactRatio = 0.85

// EstimatePromptTokens estimates the upcoming prompt token count using a
// conservative chars/4 heuristic plus per-message framing overhead.
func EstimatePromptTokens(messages []Message, tools []ToolSpec) int {
	chars := 0
	for _, m := range messages {
		chars += len(m.Content) + 16 // role + framing overhead
		for _, tc := range m.ToolCalls {
			chars += len(tc.Function.Name) + len(tc.Function.Arguments) + 12
		}
		// Coarse estimate for attached images (~3400 chars ≈ 850 tokens each).
		chars += len(m.Images) * 3400
	}
	for _, t := range tools {
		chars += len(t.Function.Name) + len(t.Function.Description) + 24
		if t.Function.Parameters != nil {
			chars += len(fmt.Sprint(t.Function.Parameters))
		}
	}
	if chars == 0 {
		return 0
	}
	return (chars + 3) / 4
}

// EstimateOrCountTokens uses the provider's native TokenCounter when supported
// and succeeds, falling back to the local chars/4 heuristic otherwise.
func EstimateOrCountTokens(ctx context.Context, client LLMClient, req ChatRequest) (tokens int, exact bool) {
	if tc, ok := client.(TokenCounter); ok {
		if n, err := tc.CountTokens(ctx, req); err == nil && n > 0 {
			return n, true
		}
	}
	return EstimatePromptTokens(req.Messages, req.Tools), false
}

// CompactSummaryPrefix frames the summary as the first user message of a
// continuation session. A user message (rather than a system row) is used so
// every OpenAI-compatible provider accepts a user-first history and the
// existing history rebuild replays it to the model unchanged.
const CompactSummaryPrefix = "[Summary of the previous conversation — this session continues from a compacted conversation. Earlier messages were summarized to save context.]"

// CompactRequest is one summarization call for /compact.
type CompactRequest struct {
	BaseURL         string
	APIKey          string
	Model           string
	ReasoningEffort string
	// Messages is the conversation history to summarize (system messages are
	// ignored; bulky read-only tool outputs are pruned first — G7).
	Messages []Message
	// MaxChars bounds the rendered transcript (<= 0 → DefaultCompactMaxChars).
	MaxChars int
}

// CompactResult is the completed handoff summary.
type CompactResult struct {
	Summary string
	Usage   Usage
	// PrunedOutputs is the number of bulky read-only tool outputs replaced by
	// tombstones before the transcript was rendered.
	PrunedOutputs int
}

// CompactSummaryMessage wraps a summary as the first message of a
// continuation session.
func CompactSummaryMessage(summary string) string {
	return CompactSummaryPrefix + "\n\n" + strings.TrimSpace(summary)
}

// truncateRunes shortens s to at most max runes, appending an ellipsis when
// anything was cut (the ellipsis counts toward max).
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}

// BuildCompactTranscript renders the conversation as plain text for the
// summarizer. Bulky old read-only tool outputs are pruned first (G7), and the
// transcript is bounded to maxChars by dropping the oldest messages; a leading
// note records how many were omitted.
func BuildCompactTranscript(messages []Message, maxChars int) (transcript string, pruned int) {
	if maxChars <= 0 {
		maxChars = DefaultCompactMaxChars
	}
	prunedMsgs, stats := PruneHistory(messages, PruneForCompact())
	names := toolNamesByCallID(messages)
	lines := make([]string, 0, len(prunedMsgs))
	for _, m := range prunedMsgs {
		switch m.Role {
		case "user":
			lines = append(lines, "### User\n"+m.Content)
		case "assistant":
			var b strings.Builder
			b.WriteString("### Assistant\n")
			if strings.TrimSpace(m.Content) != "" {
				b.WriteString(m.Content)
			}
			for _, tc := range m.ToolCalls {
				args := strings.TrimSpace(tc.Function.Arguments)
				if args == "" {
					args = "{}"
				}
				if b.Len() > len("### Assistant\n") {
					b.WriteString("\n")
				}
				fmt.Fprintf(&b, "[tool call: %s(%s)]", tc.Function.Name, truncateRunes(args, 200))
			}
			lines = append(lines, b.String())
		case "tool":
			name := names[m.ToolCallID]
			if name == "" {
				name = "tool"
			}
			lines = append(lines, fmt.Sprintf("### Tool result (%s)\n%s", name, m.Content))
		}
	}
	if len(lines) == 0 {
		return "", stats.Pruned
	}

	// Drop the oldest lines until the transcript fits; a single oversized last
	// line is truncated instead.
	total := 0
	for _, l := range lines {
		total += len(l) + 2
	}
	omitted := 0
	for omitted < len(lines)-1 && total > maxChars {
		total -= len(lines[omitted]) + 2
		omitted++
	}
	kept := lines[omitted:]
	var b strings.Builder
	if omitted > 0 {
		fmt.Fprintf(&b, "[earlier transcript omitted: %d messages]\n\n", omitted)
	}
	for i, l := range kept {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(l)
	}
	out := b.String()
	if len(out) > maxChars {
		// Keep the head of the final message (the newest content) and mark the
		// cut; this only happens when one message alone exceeds the budget.
		out = truncateRunes(out, maxChars)
	}
	return out, stats.Pruned
}

// Compact summarizes the conversation through the model client so the caller
// can start a continuation session with the returned summary.
func Compact(ctx context.Context, client LLMClient, req CompactRequest) (CompactResult, error) {
	if client == nil {
		return CompactResult{}, errors.New("model client unavailable")
	}
	transcript, pruned := BuildCompactTranscript(req.Messages, req.MaxChars)
	if strings.TrimSpace(transcript) == "" {
		return CompactResult{}, errors.New("nothing to summarize")
	}
	res, err := client.StreamChat(ctx, ChatRequest{
		BaseURL:         req.BaseURL,
		APIKey:          req.APIKey,
		Model:           req.Model,
		ReasoningEffort: req.ReasoningEffort,
		Messages: []Message{
			{Role: "system", Content: CompactSystemPrompt},
			{Role: "user", Content: "Summarize this conversation transcript for a continuation session:\n\n" + transcript},
		},
	}, nil)
	if err != nil {
		return CompactResult{}, err
	}
	summary := strings.TrimSpace(res.Content)
	if summary == "" {
		return CompactResult{}, errors.New("provider returned an empty summary")
	}
	return CompactResult{Summary: summary, Usage: res.Usage, PrunedOutputs: pruned}, nil
}

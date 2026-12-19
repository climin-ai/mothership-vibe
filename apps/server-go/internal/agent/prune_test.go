package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// toolTurn builds one user turn with an assistant tool call and its result.
func toolTurn(user, callID, tool, result string) []Message {
	return []Message{
		{Role: "user", Content: user},
		{Role: "assistant", ToolCalls: []ToolCall{{
			ID: callID, Type: "function",
			Function: FunctionCall{Name: tool, Arguments: `{"path":"a.txt"}`},
		}}},
		{Role: "tool", ToolCallID: callID, Content: result},
		{Role: "assistant", Content: "ok " + user},
	}
}

func joinTurns(turns ...[]Message) []Message {
	var out []Message
	for _, t := range turns {
		out = append(out, t...)
	}
	return out
}

func TestPruneHistoryReplacesBulkyOldReadOnlyOutputs(t *testing.T) {
	big1 := strings.Repeat("A", 5000)
	big3 := strings.Repeat("C", 3000)
	big4 := strings.Repeat("D", 4000)
	small2 := strings.Repeat("B", 100)
	history := joinTurns(
		toolTurn("turn 1", "c1", "read_file", big1),
		toolTurn("turn 2", "c2", "read_file", small2),
		toolTurn("turn 3", "c3", "read_file", big3),
		toolTurn("turn 4", "c4", "read_file", big4),
	)

	pruned, stats := PruneHistory(history, DefaultPruneOptions())
	if stats.Pruned != 1 {
		t.Fatalf("pruned = %d, want 1 (only turn 1 is older than the 3 kept turns)", stats.Pruned)
	}
	// Turn 1's tool result (index 2) is the tombstone.
	if got := pruned[2].Content; got != PruneTombstone("read_file", 5000) {
		t.Fatalf("turn 1 tool content = %q, want tombstone", got)
	}
	if !IsPruneTombstone(pruned[2].Content) {
		t.Fatal("tombstone not detected by IsPruneTombstone")
	}
	if !strings.Contains(pruned[2].Content, "read_file") || !strings.Contains(pruned[2].Content, "5000 chars") {
		t.Fatalf("tombstone lacks tool name/size: %q", pruned[2].Content)
	}
	if stats.SavedChars <= 0 {
		t.Fatalf("SavedChars = %d, want > 0", stats.SavedChars)
	}
	// Recent turns stay intact — including bulky outputs (turn 3, turn 4) and
	// small old outputs (turn 2).
	if pruned[6].Content != small2 || pruned[10].Content != big3 || pruned[14].Content != big4 {
		t.Fatal("recent turns or small outputs were pruned")
	}
	// The input slice is not modified.
	if history[2].Content != big1 {
		t.Fatal("PruneHistory mutated its input")
	}
	// User/assistant text is never touched.
	for i, m := range pruned {
		if m.Role != "tool" && m.Content != history[i].Content {
			t.Fatalf("message %d (%s) content changed", i, m.Role)
		}
	}
}

func TestPruneHistoryOnlyPrunesReadOnlyTools(t *testing.T) {
	big := strings.Repeat("X", 3000)
	history := joinTurns(
		toolTurn("write", "c1", "write_file", big),
		toolTurn("cmd", "c2", "run_command", big),
		toolTurn("read", "c3", "read_file", big),
		toolTurn("search", "c4", "search_code", big),
		toolTurn("list", "c5", "list_files", big),
		toolTurn("fetch", "c6", "web_fetch", big),
		toolTurn("diff", "c7", "git_diff", big),
		toolTurn("unknown", "c8", "mystery_tool", big),
	)
	pruned, stats := PruneHistory(history, PruneOptions{KeepTurns: 0, MinChars: 1024})
	// write_file, run_command and the unknown tool stay; the five read-only
	// tools are pruned.
	if stats.Pruned != 5 {
		t.Fatalf("pruned = %d, want 5", stats.Pruned)
	}
	wantPruned := map[int]bool{10: true, 14: true, 18: true, 22: true, 26: true} // c3..c7 tool rows
	for i, m := range pruned {
		if m.Role != "tool" {
			continue
		}
		gotTombstone := IsPruneTombstone(m.Content)
		if gotTombstone != wantPruned[i] {
			t.Errorf("message %d (%s) tombstone=%v, want %v", i, m.ToolCallID, gotTombstone, wantPruned[i])
		}
	}
}

func TestPruneHistorySkipsUnattributableToolResults(t *testing.T) {
	big := strings.Repeat("Z", 3000)
	history := []Message{
		{Role: "user", Content: "old"},
		// No assistant tool call carrying c_orphan: the tool name is unknown.
		{Role: "tool", ToolCallID: "c_orphan", Content: big},
		{Role: "user", Content: "new"},
	}
	pruned, stats := PruneHistory(history, PruneOptions{KeepTurns: 0, MinChars: 1024})
	if stats.Pruned != 0 || pruned[1].Content != big {
		t.Fatalf("unattributable tool result was pruned (stats=%+v)", stats)
	}
}

func TestPruneHistoryIsIdempotent(t *testing.T) {
	big := strings.Repeat("Q", 4000)
	history := joinTurns(
		toolTurn("old", "c1", "read_file", big),
		toolTurn("new", "c2", "read_file", big),
	)
	opts := PruneOptions{KeepTurns: 1, MinChars: DefaultPruneMinChars}
	first, stats1 := PruneHistory(history, opts)
	if stats1.Pruned != 1 {
		t.Fatalf("first pass pruned = %d, want 1", stats1.Pruned)
	}
	second, stats2 := PruneHistory(first, opts)
	if stats2.Pruned != 0 {
		t.Fatalf("second pass pruned = %d, want 0 (already tombstones)", stats2.Pruned)
	}
	if second[2].Content != first[2].Content {
		t.Fatal("second pass changed a tombstone")
	}
}

func TestPruneHistoryKeepsEverythingWhenFewerTurnsThanKeep(t *testing.T) {
	big := strings.Repeat("K", 4000)
	history := joinTurns(
		toolTurn("one", "c1", "read_file", big),
		toolTurn("two", "c2", "read_file", big),
	)
	pruned, stats := PruneHistory(history, DefaultPruneOptions())
	if stats.Pruned != 0 {
		t.Fatalf("pruned = %d, want 0 when all turns are recent", stats.Pruned)
	}
	if pruned[2].Content != big || pruned[6].Content != big {
		t.Fatal("recent turns were modified")
	}
}

func TestPruneHistoryMinCharsAndTombstoneSizeGuard(t *testing.T) {
	// 1024 chars is bulky at the default threshold; 1023 is not.
	atThreshold := strings.Repeat("a", 1024)
	below := strings.Repeat("b", 1023)
	history := joinTurns(
		toolTurn("old1", "c1", "read_file", below),
		toolTurn("old2", "c2", "read_file", atThreshold),
		toolTurn("new1", "c3", "read_file", "fresh"),
		toolTurn("new2", "c4", "read_file", "fresh"),
	)
	pruned, stats := PruneHistory(history, PruneOptions{KeepTurns: 2, MinChars: DefaultPruneMinChars})
	if stats.Pruned != 1 || !IsPruneTombstone(pruned[6].Content) || pruned[2].Content != below {
		t.Fatalf("threshold handling wrong: pruned=%d", stats.Pruned)
	}

	// A short output is never replaced when the tombstone would be longer.
	short := strings.Repeat("s", 40)
	history = []Message{
		{Role: "user", Content: "u"},
		{Role: "assistant", ToolCalls: []ToolCall{{ID: "c1", Type: "function", Function: FunctionCall{Name: "read_file"}}}},
		{Role: "tool", ToolCallID: "c1", Content: short},
		{Role: "user", Content: "u2"},
	}
	pruned, stats = PruneHistory(history, PruneOptions{KeepTurns: 0, MinChars: 1})
	if stats.Pruned != 0 || pruned[2].Content != short {
		t.Fatalf("short output was replaced by a longer tombstone (pruned=%d)", stats.Pruned)
	}
}

func TestPruneHistoryCustomToolSet(t *testing.T) {
	big := strings.Repeat("M", 3000)
	history := joinTurns(
		toolTurn("old", "c1", "run_command", big),
		toolTurn("new", "c2", "read_file", big),
	)
	pruned, stats := PruneHistory(history, PruneOptions{
		KeepTurns: 0, MinChars: 1024,
		Tools: map[string]bool{"run_command": true},
	})
	if stats.Pruned != 1 || !IsPruneTombstone(pruned[2].Content) {
		t.Fatalf("custom tool set not honored (pruned=%d)", stats.Pruned)
	}
	// read_file is no longer in the set.
	if IsPruneTombstone(pruned[6].Content) {
		t.Fatal("read_file pruned despite being excluded from the custom tool set")
	}
}

func TestOrchestratorPrunesOldBulkyToolOutputsBeforeModelCall(t *testing.T) {
	root := workspaceWithFile(t)
	big := strings.Repeat("R", 5000)
	history := joinTurns(
		toolTurn("turn 1", "call_old", "read_file", big),
		[]Message{{Role: "user", Content: "turn 2"}, {Role: "assistant", Content: "done 2"}},
		[]Message{{Role: "user", Content: "turn 3"}, {Role: "assistant", Content: "done 3"}},
		[]Message{{Role: "user", Content: "turn 4"}},
	)
	srv := newScriptedServer(t, []string{
		`{"choices":[{"delta":{"content":"Final answer."}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":40,"completion_tokens":5}}`,
	})
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	res, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), APIKey: "k", Model: "fake-model",
		SystemPrompt: "SYSTEM", WorkspaceRoot: root,
		Messages: history,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.PrunedOutputs != 1 {
		t.Fatalf("PrunedOutputs = %d, want 1", res.PrunedOutputs)
	}
	req := srv.request(0)
	var toolMsg *Message
	for i := range req.Messages {
		if req.Messages[i].Role == "tool" {
			toolMsg = &req.Messages[i]
			break
		}
	}
	if toolMsg == nil {
		t.Fatal("tool message missing from the model request")
	}
	if !IsPruneTombstone(toolMsg.Content) || strings.Contains(toolMsg.Content, big) {
		t.Fatalf("old bulky tool output was not pruned in the model request: %q", toolMsg.Content)
	}
	// All four user turns are still present.
	users := 0
	for _, m := range req.Messages {
		if m.Role == "user" {
			users++
		}
	}
	if users != 4 {
		t.Fatalf("user turns in request = %d, want 4", users)
	}
}

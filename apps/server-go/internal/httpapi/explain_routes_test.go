package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExplainTurnIsReadOnlyAndUsesExplainPrompt(t *testing.T) {
	args, _ := json.Marshal(map[string]string{"path": "explain-evil.txt", "content": "should not exist\n"})
	toolArgs, _ := json.Marshal(string(args))
	llm := newFakeLLM(t,
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_explain_write","type":"function","function":{"name":"write_file","arguments":` + string(toolArgs) + `}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
		},
		[]string{
			`{"choices":[{"delta":{"content":"This file is like a recipe: it tells the app what to do step by step."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":20}}`,
		},
	)
	env := newChatTestEnv(t)
	dir := initGitWorkspace(t)
	sessionID, workspaceID := setupGitSession(t, env, llm.baseURL(), dir)
	before := readWorkspaceFileForTest(t, dir, "a.txt")

	body, _ := json.Marshal(map[string]any{
		"session_id":   sessionID,
		"workspace_id": workspaceID,
		"explain":      true,
		"messages": []map[string]any{
			{"id": "u1", "role": "user", "parts": []map[string]any{{"type": "text", "text": "Explain the file a.txt for a beginner."}}},
		},
	})
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", string(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("explain chat = %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "like a recipe") {
		t.Fatalf("explain stream missing answer:\n%s", rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "explain-evil.txt")); !os.IsNotExist(err) {
		t.Fatalf("explain turn wrote a file (err=%v)", err)
	}
	if got := readWorkspaceFileForTest(t, dir, "a.txt"); got != before {
		t.Fatalf("explain turn modified a.txt: %q -> %q", before, got)
	}

	llm.mu.Lock()
	defer llm.mu.Unlock()
	if len(llm.requests) == 0 {
		t.Fatal("explain turn did not call the model")
	}
	sawExplainPrompt := false
	for _, msg := range llm.requests[0].Messages {
		if msg.Role == "system" && strings.Contains(msg.Content, "Explanation mode (vibe.md VB-9)") &&
			strings.Contains(msg.Content, "everyday analogy") {
			sawExplainPrompt = true
		}
	}
	if !sawExplainPrompt {
		t.Fatalf("explain prompt missing from system message: %+v", llm.requests[0].Messages)
	}
	// The blocked write is reported back to the model as a read-only denial.
	foundBlocked := false
	if len(llm.requests) > 1 {
		for _, msg := range llm.requests[1].Messages {
			if msg.Role == "tool" && (strings.Contains(msg.Content, "read-only") || strings.Contains(msg.Content, "read_only") || strings.Contains(msg.Content, "blocked")) {
				foundBlocked = true
			}
		}
	}
	if !foundBlocked {
		t.Fatalf("write tool was not blocked in explain mode (requests=%d)", len(llm.requests))
	}
	// Explain turns skip the pre-turn snapshot: no new turn snapshot rows.
	if snaps, err := env.q.ListTurnSnapshots(t.Context(), sessionID); err == nil && len(snaps) != 0 {
		t.Fatalf("explain turn captured %d turn snapshots, want 0", len(snaps))
	}
}

func readWorkspaceFileForTest(t *testing.T, dir, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(raw)
}

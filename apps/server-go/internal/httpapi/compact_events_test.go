package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func TestChatEmitsDataCompactOnThreshold(t *testing.T) {
	env := newChatTestEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"fake-model","name":"Fake Model","context_length":100}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":90,\"completion_tokens\":2}}\n\n" +
				"data: [DONE]\n\n",
		))
	}))
	defer srv.Close()

	sessionID, _ := env.setupSession(t, srv.URL+"/v1", "chat")

	body := mustJSON(map[string]any{
		"session_id": sessionID,
		"mode":       "chat",
		"messages": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]any{{"type": "text", "text": strings.Repeat("context ", 80)}},
			},
		},
	})
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}

	raw := rec.Body.String()
	found := false
	for _, line := range strings.Split(raw, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		var chunk struct {
			Type string `json:"type"`
			Data struct {
				Event         string `json:"event"`
				ContextTokens int    `json:"context_tokens"`
				ContextLimit  int    `json:"context_limit"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if chunk.Type == "data-compact" && chunk.Data.Event == "compact_recommended" {
			if chunk.Data.ContextLimit != 100 || chunk.Data.ContextTokens <= 0 {
				t.Fatalf("unexpected data-compact payload: %+v", chunk.Data)
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected data-compact (compact_recommended) chunk in SSE output:\n%s", raw)
	}
}

func TestChatAutoCompactsWhenSettingEnabled(t *testing.T) {
	env := newChatTestEnvWithDeps(t, tools.NewRegistry(), func(deps *ChatDeps) {
		settingsSvc, err := services.NewSettingsService(context.Background(), deps.Queries, services.Settings{
			ShellEnabled:          false,
			ShellTimeoutSeconds:   60,
			SandboxMode:           "auto",
			ForceMaxWorkers:       8,
			ForceDefaultWorkers:   3,
			ForceWallClockSeconds: 1800,
			DefaultProviderID:     "prov_climin",
			AutoCompactEnabled:    true,
		}, nil)
		if err != nil {
			t.Fatalf("NewSettingsService: %v", err)
		}
		deps.Settings = settingsSvc
	})

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"fake-model","name":"Fake Model","context_length":100}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if calls.Add(1) == 1 {
			// First call is the mid-run compaction summary request.
			_, _ = w.Write([]byte(
				"data: {\"choices\":[{\"delta\":{\"content\":\"Compacted summary.\"},\"finish_reason\":\"stop\"}]}\n\n" +
					"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":80,\"completion_tokens\":5}}\n\n" +
					"data: [DONE]\n\n",
			))
			return
		}
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"content\":\"continued\"},\"finish_reason\":\"stop\"}]}\n\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":30,\"completion_tokens\":2}}\n\n" +
				"data: [DONE]\n\n",
		))
	}))
	defer srv.Close()

	sessionID, _ := env.setupSession(t, srv.URL+"/v1", "chat")
	// Seed prior history so len(msgs) > 2 triggers auto-compaction.
	ctx := context.Background()
	seed := []db.Message{
		{ID: "ac_m1", SessionID: sessionID, Role: "user", Content: strings.Repeat("old context ", 40), CreatedAt: "2026-12-19T10:00:00.000Z"},
		{ID: "ac_m2", SessionID: sessionID, Role: "assistant", Content: "Earlier answer.", CreatedAt: "2026-12-19T10:00:01.000Z"},
	}
	for i := range seed {
		if err := env.q.InsertMessage(ctx, &seed[i]); err != nil {
			t.Fatalf("insert %s: %v", seed[i].ID, err)
		}
	}

	body := mustJSON(map[string]any{
		"session_id": sessionID,
		"mode":       "chat",
		"messages": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]any{{"type": "text", "text": "continue"}},
			},
		},
	})
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}

	raw := rec.Body.String()
	found := false
	for _, line := range strings.Split(raw, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		var chunk struct {
			Type string `json:"type"`
			Data struct {
				Event         string `json:"event"`
				ContextTokens int    `json:"context_tokens"`
				ContextLimit  int    `json:"context_limit"`
				Summary       string `json:"summary"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if chunk.Type == "data-compact" && chunk.Data.Event == "auto_compacted" {
			if chunk.Data.Summary != "Compacted summary." || chunk.Data.ContextLimit != 100 || chunk.Data.ContextTokens <= 0 {
				t.Fatalf("unexpected auto_compacted payload: %+v", chunk.Data)
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected data-compact (auto_compacted) chunk in SSE output:\n%s", raw)
	}
	msgs, _, err := env.q.ListMessages(ctx, sessionID, db.ListParams{Limit: 50})
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	persisted := false
	for _, m := range msgs {
		if m.PartsJSON != nil && strings.Contains(*m.PartsJSON, `"type":"data-compact"`) &&
			strings.Contains(*m.PartsJSON, "Compacted summary.") {
			persisted = true
			break
		}
	}
	if !persisted {
		t.Fatalf("expected persisted data-compact marker message in DB, got %+v", msgs)
	}
}

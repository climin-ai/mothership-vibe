package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func TestQuestionsRoutesLifecycleExportAndFTS(t *testing.T) {
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "questions.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer conn.Close()
	if err := db.Run(context.Background(), conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	queries := db.NewQueries(conn)
	questionsSvc := services.NewQuestionsService(queries)
	sessionsSvc := services.NewSessionService(queries)

	ws := &db.Workspace{ID: "ws_q1", Name: "Demo", LocalPath: t.TempDir(), DefaultBranch: "main"}
	if err := queries.CreateWorkspace(context.Background(), ws); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	sess := &db.Session{
		ID:              "sess_q1",
		WorkspaceID:     ptr(ws.ID),
		Kind:            "vibe",
		Title:           "Question session",
		ModelID:         "test-model",
		Mode:            "plan",
		ReasoningEffort: "medium",
		PermissionMode:  "folder_jail",
	}
	if err := queries.CreateSession(context.Background(), sess); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	router := NewRouter(Deps{
		AllowedHosts: []string{"example.com"},
		Sessions:     sessionsSvc,
		Questions:    questionsSvc,
	})

	doReq := func(method, target string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, target, &buf)
		req.Host = "example.com"
		req.RemoteAddr = "127.0.0.1:43210"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Unknown id -> 404.
	if rec := doReq(http.MethodPost, "/api/v1/questions/q_missing/answer", map[string]any{"skipped": true}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown question status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Create pending question on one service instance, then construct a fresh
	// instance on the same SQLite DB to simulate a server restart (no in-memory waiter).
	writerSvc := services.NewQuestionsService(queries)
	dto, _, err := writerSvc.CreatePending(context.Background(), sess.ID, "", "tc_1", []tools.AskUserQuestionPayload{
		{
			ID:          "q1",
			Header:      "Database",
			Question:    "Which database should hold app data?",
			MultiSelect: false,
			Options: []tools.AskUserOptionPayload{
				{Label: "SQLite (Recommended)", Description: "Embedded, zero setup"},
				{Label: "Postgres", Description: "External server"},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreatePending: %v", err)
	}

	// Invalid option -> 400.
	if rec := doReq(http.MethodPost, "/api/v1/questions/"+dto.ID+"/answer", map[string]any{
		"answers": []map[string]any{{"id": "q1", "selected": []string{"MongoDB"}, "delegated": false}},
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid option status=%d body=%s", rec.Code, rec.Body.String())
	}

	// GET pending & decisions before answering.
	if rec := doReq(http.MethodGet, "/api/v1/sessions/"+sess.ID+"/questions", nil); rec.Code != http.StatusOK {
		t.Fatalf("list questions status=%d body=%s", rec.Code, rec.Body.String())
	} else if !strings.Contains(rec.Body.String(), dto.ID) {
		t.Fatalf("expected pending question in list response: %s", rec.Body.String())
	}

	// Delegated answer -> resolves to recommended option, resumed=false + continuation_prompt.
	rec := doReq(http.MethodPost, "/api/v1/questions/"+dto.ID+"/answer", map[string]any{
		"answers": []map[string]any{{"id": "q1", "selected": []string{}, "delegated": true}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("answer status=%d body=%s", rec.Code, rec.Body.String())
	}
	var ansResp struct {
		Resumed            bool                 `json:"resumed"`
		ContinuationPrompt string               `json:"continuation_prompt"`
		Question           services.QuestionDTO `json:"question"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ansResp); err != nil {
		t.Fatalf("unmarshal answer: %v", err)
	}
	if ansResp.Resumed {
		t.Fatal("expected resumed=false for post-restart question")
	}
	if !strings.Contains(ansResp.ContinuationPrompt, "SQLite (Recommended)") {
		t.Fatalf("expected recommended option in continuation prompt: %q", ansResp.ContinuationPrompt)
	}

	// Answering again -> 409 Conflict.
	if rec := doReq(http.MethodPost, "/api/v1/questions/"+dto.ID+"/answer", map[string]any{"skipped": true}); rec.Code != http.StatusConflict {
		t.Fatalf("re-answer status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Export Markdown includes Q&A quote block.
	exp, err := sessionsSvc.Export(context.Background(), sess.ID, "md")
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if !strings.Contains(string(exp.Body), "> **Database:** Which database should hold app data?") ||
		!strings.Contains(string(exp.Body), "SQLite (Recommended) (delegated)") {
		t.Fatalf("export missing Q&A:\n%s", string(exp.Body))
	}

	// FTS search finds the question/answer.
	hits, _, err := sessionsSvc.SearchSessionMessages(context.Background(), sess.ID, "SQLite", db.ListParams{Limit: 10})
	if err != nil {
		t.Fatalf("SearchSessionMessages: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected FTS hit for answered question")
	}
}

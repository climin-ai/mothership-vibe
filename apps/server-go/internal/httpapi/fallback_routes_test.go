package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

type fallbackRouteFixture struct {
	env          *chatTestEnv
	primaryID    string
	fallbackID   string
	workspaceID  string
	primaryHits  *atomic.Int32
	fallbackHits *atomic.Int32
}

func writeFallbackTestSSE(w http.ResponseWriter, content string) {
	w.Header().Set("Content-Type", "text/event-stream")
	fl, _ := w.(http.Flusher)
	fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\n", content)
	fmt.Fprint(w, "data: [DONE]\n\n")
	if fl != nil {
		fl.Flush()
	}
}

func newFallbackRouteFixture(t *testing.T) *fallbackRouteFixture {
	t.Helper()
	env := newChatTestEnv(t)
	var primaryHits, fallbackHits atomic.Int32

	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"primary-model","name":"Primary Model","context_length":128000}]}`))
			return
		}
		primaryHits.Add(1)
		w.Header().Set("Retry-After", "11")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	t.Cleanup(primary.Close)
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"fallback-model","name":"Fallback Model","context_length":256000,"supports_vision":true}]}`))
			return
		}
		fallbackHits.Add(1)
		writeFallbackTestSSE(w, "recovered from fallback")
	}))
	t.Cleanup(fallback.Close)

	createProvider := func(body map[string]any) string {
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/providers", jsonBody(body)))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create provider = %d (%s)", rec.Code, rec.Body.String())
		}
		var prov services.ProviderDTO
		_ = json.Unmarshal(rec.Body.Bytes(), &prov)
		return prov.ID
	}
	primaryID := createProvider(map[string]any{
		"name": "Primary", "slug": "primary", "base_url": primary.URL + "/v1",
		"api_key": "pk", "default_model": "primary-model",
	})
	fallbackID := createProvider(map[string]any{
		"name": "Fallback", "slug": "fallback", "base_url": fallback.URL + "/v1",
		"api_key": "fk", "default_model": "fallback-model",
	})

	dir := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": dir})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create workspace = %d (%s)", rec.Code, rec.Body.String())
	}
	var ws services.WorkspaceDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &ws)

	return &fallbackRouteFixture{
		env: env, primaryID: primaryID, fallbackID: fallbackID, workspaceID: ws.ID,
		primaryHits: &primaryHits, fallbackHits: &fallbackHits,
	}
}

func (f *fallbackRouteFixture) createCodeSession(t *testing.T, withStoredFallback bool) string {
	t.Helper()
	body := map[string]any{
		"workspace_id": f.workspaceID, "kind": "code",
		"provider_id": f.primaryID, "model_id": "primary-model",
	}
	if withStoredFallback {
		body["model_roles"] = map[string]any{
			"fallback": map[string]any{"provider_id": f.fallbackID, "model_id": "fallback-model"},
		}
	}
	rec := httptest.NewRecorder()
	f.env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create code session = %d (%s)", rec.Code, rec.Body.String())
	}
	var sess services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)
	return sess.ID
}

func (f *fallbackRouteFixture) postChat(t *testing.T, sessionID string, extra map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body := map[string]any{
		"session_id":   sessionID,
		"workspace_id": f.workspaceID,
		"messages": []map[string]any{{
			"id": "u1", "role": "user", "parts": []map[string]any{{"type": "text", "text": "hi"}},
		}},
	}
	for k, v := range extra {
		body[k] = v
	}
	rec := httptest.NewRecorder()
	f.env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", jsonBody(body)))
	return rec
}

func TestChatFallbackRecoversAndEmitsDataFallback(t *testing.T) {
	f := newFallbackRouteFixture(t)
	sessionID := f.createCodeSession(t, true)

	rec := f.postChat(t, sessionID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"type":"data-fallback"`) {
		t.Fatalf("stream missing data-fallback: %s", body)
	}
	if !strings.Contains(body, "recovered from fallback") {
		t.Fatalf("stream missing fallback answer: %s", body)
	}
	if !strings.Contains(body, `"reason":"rate_limited"`) || !strings.Contains(body, `"skipped":false`) {
		t.Fatalf("data-fallback payload incorrect: %s", body)
	}
	if !strings.Contains(body, `"provider_id":"`+f.primaryID+`"`) || !strings.Contains(body, `"provider_id":"`+f.fallbackID+`"`) {
		t.Fatalf("data-fallback missing source/destination providers: %s", body)
	}
	if f.primaryHits.Load() != 1 || f.fallbackHits.Load() != 1 {
		t.Fatalf("provider hits primary=%d fallback=%d, want 1/1", f.primaryHits.Load(), f.fallbackHits.Load())
	}

	// The breaker is shared across runs: the next turn skips the failing
	// primary provider and uses the fallback directly.
	rec = f.postChat(t, sessionID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second chat = %d (%s)", rec.Code, rec.Body.String())
	}
	body = rec.Body.String()
	if !strings.Contains(body, `"reason":"breaker_open"`) || !strings.Contains(body, "recovered from fallback") {
		t.Fatalf("second stream missing breaker fallback: %s", body)
	}
	if f.primaryHits.Load() != 1 || f.fallbackHits.Load() != 2 {
		t.Fatalf("after second turn primary=%d fallback=%d, want 1/2", f.primaryHits.Load(), f.fallbackHits.Load())
	}
}

func TestChatFallbackPerTurnOverride(t *testing.T) {
	f := newFallbackRouteFixture(t)
	sessionID := f.createCodeSession(t, false)

	rec := f.postChat(t, sessionID, map[string]any{
		"model_roles": map[string]any{
			"fallback": map[string]any{"provider_id": f.fallbackID, "model_id": "fallback-model"},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("chat with override = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"type":"data-fallback"`) || !strings.Contains(body, "recovered from fallback") {
		t.Fatalf("per-turn fallback override not applied: %s", body)
	}
	if f.primaryHits.Load() != 1 || f.fallbackHits.Load() != 1 {
		t.Fatalf("provider hits primary=%d fallback=%d, want 1/1", f.primaryHits.Load(), f.fallbackHits.Load())
	}
}

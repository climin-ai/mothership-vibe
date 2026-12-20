package automation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewClientTrimsTrailingSlash(t *testing.T) {
	c := NewClient("http://127.0.0.1:47614/", "tok")
	if c.BaseURL != "http://127.0.0.1:47614" {
		t.Fatalf("BaseURL = %q", c.BaseURL)
	}
	if c.Token != "tok" {
		t.Fatalf("Token = %q", c.Token)
	}
	if c.HTTP == nil || c.HTTP.Timeout != DefaultTimeout {
		t.Fatalf("HTTP client timeout = %v, want %v", c.HTTP, DefaultTimeout)
	}
}

func TestClientNextSendsContentAndDecodesResult(t *testing.T) {
	var got struct {
		method, path, auth, contentType string
		body                            NextRequest
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.method = r.Method
		got.path = r.URL.Path
		got.auth = r.Header.Get("Authorization")
		got.contentType = r.Header.Get("Content-Type")
		_ = json.NewDecoder(r.Body).Decode(&got.body)
		writeJSON(w, http.StatusOK, map[string]any{
			"has_plan_md": true,
			"slice": map[string]any{
				"line": 8, "title": "1.2 — API client", "phase": "Phase 1",
				"verify_command": "go test ./...",
			},
			"prompt_context":  "You are executing the next unchecked slice…",
			"slices":          []map[string]any{{"line": 8, "title": "1.2 — API client", "checked": false}},
			"completed_count": 1,
			"total_count":     4,
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "secret-token")
	content := "- [ ] **1.2 — API client**\n"
	res, err := client.Next(context.Background(), NextRequest{
		Content: &content, PlanPath: "PLAN.md", WorkspacePath: "/home/u/app",
	})
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if got.method != http.MethodPost || got.path != "/automations/next" {
		t.Fatalf("request = %s %s", got.method, got.path)
	}
	if got.auth != "Bearer secret-token" {
		t.Fatalf("Authorization = %q", got.auth)
	}
	if got.contentType != "application/json" {
		t.Fatalf("Content-Type = %q", got.contentType)
	}
	if got.body.Content == nil || *got.body.Content != content {
		t.Fatalf("content = %v", got.body.Content)
	}
	if got.body.PlanPath != "PLAN.md" || got.body.WorkspacePath != "/home/u/app" {
		t.Fatalf("paths = %q %q", got.body.PlanPath, got.body.WorkspacePath)
	}
	if !res.HasPlanMD || res.Slice == nil || res.Slice.Line != 8 || res.Slice.Title != "1.2 — API client" {
		t.Fatalf("result = %+v", res)
	}
	if res.Slice.Phase != "Phase 1" || res.Slice.VerifyCommand != "go test ./..." {
		t.Fatalf("slice = %+v", res.Slice)
	}
	if res.PromptContext == nil || !strings.HasPrefix(*res.PromptContext, "You are executing") {
		t.Fatalf("prompt_context = %v", res.PromptContext)
	}
	if len(res.Slices) != 1 || res.Slices[0].Checked || res.CompletedCount != 1 || res.TotalCount != 4 {
		t.Fatalf("slices/counts = %+v %d/%d", res.Slices, res.CompletedCount, res.TotalCount)
	}
}

func TestClientNextSendsNullContentWhenNoPlan(t *testing.T) {
	var rawBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		rawBody = string(buf[:n])
		writeJSON(w, http.StatusOK, map[string]any{"has_plan_md": false, "slice": nil, "prompt_context": nil})
	}))
	defer srv.Close()

	res, err := NewClient(srv.URL, "tok").Next(context.Background(), NextRequest{})
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if !strings.Contains(rawBody, `"content":null`) {
		t.Fatalf("request body = %s, want explicit null content", rawBody)
	}
	if res.HasPlanMD || res.Slice != nil || res.PromptContext != nil {
		t.Fatalf("result = %+v", res)
	}
}

func TestClientCompleteDecodesResult(t *testing.T) {
	var got CompleteRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/automations/next/complete" || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		writeJSON(w, http.StatusOK, map[string]any{
			"content": "- [x] **1.2**\n",
			"line":    8,
			"checked": true,
			"changed": true,
			"next":    map[string]any{"line": 12, "title": "1.3 — Routes"},
		})
	}))
	defer srv.Close()

	res, err := NewClient(srv.URL, "tok").Complete(context.Background(), CompleteRequest{Content: "- [ ] **1.2**\n", Line: 8})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if got.Content != "- [ ] **1.2**\n" || got.Line != 8 {
		t.Fatalf("request = %+v", got)
	}
	if res.Content != "- [x] **1.2**\n" || !res.Checked || !res.Changed || res.Line != 8 {
		t.Fatalf("result = %+v", res)
	}
	if res.Next == nil || res.Next.Line != 12 || res.Next.Title != "1.3 — Routes" {
		t.Fatalf("next = %+v", res.Next)
	}
}

func TestClientMapsErrorEnvelope(t *testing.T) {
	cases := []struct {
		status  int
		code    string
		message string
	}{
		{http.StatusConflict, "CONFLICT", "line 9 is not a PLAN.md task checkbox"},
		{http.StatusUnprocessableEntity, "VALIDATION_ERROR", "line 0 is out of range"},
		{http.StatusUnauthorized, "UNAUTHORIZED", "Missing or invalid bearer token"},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, tc.status, map[string]any{"error": map[string]any{"code": tc.code, "message": tc.message}})
		}))
		_, err := NewClient(srv.URL, "tok").Complete(context.Background(), CompleteRequest{Content: "x", Line: 1})
		srv.Close()
		var ae *Error
		if !errors.As(err, &ae) {
			t.Fatalf("status %d: error = %v, want *Error", tc.status, err)
		}
		if ae.StatusCode != tc.status || ae.Code != tc.code || ae.Message != tc.message {
			t.Fatalf("status %d: error = %+v", tc.status, ae)
		}
		if errors.Is(err, ErrUnavailable) {
			t.Fatalf("status %d: structured error must not be ErrUnavailable", tc.status)
		}
	}
}

func TestClientErrorWithoutEnvelopeFallsBackToBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	_, err := NewClient(srv.URL, "tok").Next(context.Background(), NextRequest{})
	var ae *Error
	if !errors.As(err, &ae) || ae.StatusCode != http.StatusInternalServerError {
		t.Fatalf("error = %v", err)
	}
	if ae.Code != "" || !strings.Contains(ae.Message, "boom") {
		t.Fatalf("error = %+v", ae)
	}
}

func TestClientUnavailableWhenSidecarDown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // nothing listens on this port any more

	client := NewClient(url, "tok")
	if _, err := client.Next(context.Background(), NextRequest{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Next error = %v, want ErrUnavailable", err)
	}
	if _, err := client.Complete(context.Background(), CompleteRequest{Content: "x", Line: 1}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Complete error = %v, want ErrUnavailable", err)
	}
	if err := client.Health(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Health error = %v, want ErrUnavailable", err)
	}
}

func TestClientUnavailableOnTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer func() {
		close(release)
		srv.Close()
	}()
	client := NewClient(srv.URL, "tok")
	client.HTTP = &http.Client{Timeout: 40 * time.Millisecond}
	_, err := client.Next(context.Background(), NextRequest{})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("timeout error = %v, want ErrUnavailable", err)
	}
}

func TestClientUnavailableOnBadJSONOrOversizedResponse(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("{not json"))
	}))
	defer bad.Close()
	if _, err := NewClient(bad.URL, "tok").Next(context.Background(), NextRequest{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("bad JSON error = %v, want ErrUnavailable", err)
	}

	huge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", maxResponseBytes+10)))
	}))
	defer huge.Close()
	if _, err := NewClient(huge.URL, "tok").Next(context.Background(), NextRequest{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("oversized response error = %v, want ErrUnavailable", err)
	}
}

func TestClientEmptyBaseURLIsUnavailable(t *testing.T) {
	if _, err := NewClient("", "tok").Next(context.Background(), NextRequest{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("error = %v, want ErrUnavailable", err)
	}
}

func TestClientReturnsContextErrorWhenCancelled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewClient(srv.URL, "tok").Next(ctx, NextRequest{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestClientHealthIsUnauthenticated(t *testing.T) {
	var authHeader string
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		authHeader = r.Header.Get("Authorization")
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	}))
	defer srv.Close()
	if err := NewClient(srv.URL, "tok").Health(context.Background()); err != nil {
		t.Fatalf("Health: %v", err)
	}
	if path != "/health" {
		t.Fatalf("path = %q", path)
	}
	if authHeader != "" {
		t.Fatalf("health sent Authorization %q, want none", authHeader)
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

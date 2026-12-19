package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func newTestRouter() http.Handler {
	return NewRouter(Deps{Version: "0.1.0-test", StartedAt: time.Now().Add(-5 * time.Second)})
}

func TestHealth(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	rec := httptest.NewRecorder()
	newTestRouter().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("content-type = %q", ct)
	}

	var body healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Status != "ok" {
		t.Fatalf("status = %q, want ok", body.Status)
	}
	if body.Version != "0.1.0-test" {
		t.Fatalf("version = %q", body.Version)
	}
	if body.UptimeSeconds < 5 {
		t.Fatalf("uptime_seconds = %d, want >= 5", body.UptimeSeconds)
	}
}

func TestUnknownRouteReturnsStandardEnvelope(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/nope", nil)
	rec := httptest.NewRecorder()
	newTestRouter().ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	var env errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if env.Error.Code != CodeNotFound {
		t.Fatalf("code = %q, want NOT_FOUND", env.Error.Code)
	}
	if env.Error.Message == "" {
		t.Fatal("empty error message")
	}
}

func TestWrongMethodReturnsStandardEnvelope(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/health", nil)
	rec := httptest.NewRecorder()
	newTestRouter().ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	var env errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if env.Error.Code != CodeMethodNotAllowed {
		t.Fatalf("code = %q, want METHOD_NOT_ALLOWED", env.Error.Code)
	}
}

func TestBearerAuth(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	router := NewRouter(Deps{Version: "t", StartedAt: time.Now(), Token: token})

	cases := []struct {
		name       string
		method     string
		path       string
		authHeader string
		wantStatus int
	}{
		{"health is public", http.MethodGet, "/api/v1/health", "", http.StatusOK},
		{"missing token", http.MethodGet, "/api/v1/system", "", http.StatusUnauthorized},
		{"wrong token", http.MethodGet, "/api/v1/system", "Bearer nope", http.StatusUnauthorized},
		{"short token", http.MethodGet, "/api/v1/system", "Bearer abc", http.StatusUnauthorized},
		{"no bearer prefix", http.MethodGet, "/api/v1/system", token, http.StatusUnauthorized},
		{"valid token reaches router (404 unknown route)", http.MethodGet, "/api/v1/unknown", "Bearer " + token, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantStatus == http.StatusUnauthorized {
				var env errorEnvelope
				if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
					t.Fatalf("decode: %v", err)
				}
				if env.Error.Code != CodeUnauthorized {
					t.Fatalf("code = %q, want UNAUTHORIZED", env.Error.Code)
				}
			}
		})
	}
}

func TestCORSAllowedOriginAndPreflight(t *testing.T) {
	router := NewRouter(Deps{Version: "t", Token: "0123456789abcdef0123456789abcdef"})

	req := httptest.NewRequest(http.MethodOptions, "/api/v1/health", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Fatalf("allow-origin = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got == "" {
		t.Fatal("missing Access-Control-Allow-Headers")
	}

	// Disallowed origin gets no CORS header.
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req2.Header.Set("Origin", "https://evil.example")
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	if got := rec2.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("unexpected allow-origin for evil origin: %q", got)
	}
}

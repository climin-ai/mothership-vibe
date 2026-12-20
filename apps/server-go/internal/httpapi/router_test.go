package httpapi

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
)

const testPort = 47613

func newTestRouter() http.Handler {
	return newTestRouterWithToken("")
}

func newTestRouterWithToken(token string) http.Handler {
	return NewRouter(Deps{
		Version:      "0.1.0-test",
		StartedAt:    time.Now().Add(-5 * time.Second),
		Token:        token,
		AllowedHosts: AllowedHostsForPort(testPort),
	})
}

// loopbackRequest builds a request that looks like a call from the local
// webview: loopback peer and an exact loopback Host header.
func loopbackRequest(method, path string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	req.Host = fmt.Sprintf("127.0.0.1:%d", testPort)
	req.RemoteAddr = "127.0.0.1:54321"
	return req
}

func TestHealth(t *testing.T) {
	req := loopbackRequest(http.MethodGet, "/api/v1/health")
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
	req := loopbackRequest(http.MethodGet, "/api/v1/nope")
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
	req := loopbackRequest(http.MethodPost, "/api/v1/health")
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

func TestLoopbackGuard(t *testing.T) {
	router := newTestRouter()

	cases := []struct {
		name       string
		remoteAddr string
		host       string
		wantStatus int
	}{
		{"loopback + 127.0.0.1 host", "127.0.0.1:54321", fmt.Sprintf("127.0.0.1:%d", testPort), http.StatusOK},
		{"loopback + localhost host", "127.0.0.1:54321", fmt.Sprintf("localhost:%d", testPort), http.StatusOK},
		{"loopback + [::1] host", "[::1]:54321", fmt.Sprintf("[::1]:%d", testPort), http.StatusOK},
		{"non-loopback peer (LAN)", "192.168.1.50:54321", fmt.Sprintf("127.0.0.1:%d", testPort), http.StatusUnauthorized},
		{"non-loopback peer (test-net)", "192.0.2.1:1234", fmt.Sprintf("127.0.0.1:%d", testPort), http.StatusUnauthorized},
		{"DNS rebinding Host", "127.0.0.1:54321", "evil.example", http.StatusUnauthorized},
		{"wrong port in Host", "127.0.0.1:54321", "127.0.0.1:1", http.StatusUnauthorized},
		{"bare Host without port", "127.0.0.1:54321", "127.0.0.1", http.StatusUnauthorized},
		{"empty Host", "127.0.0.1:54321", "", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
			req.RemoteAddr = tc.remoteAddr
			req.Host = tc.host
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

func TestEmptyAllowedHostsFailsClosed(t *testing.T) {
	router := NewRouter(Deps{Version: "t", StartedAt: time.Now()})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Host = fmt.Sprintf("127.0.0.1:%d", testPort)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (no allowed hosts configured)", rec.Code)
	}
}

func TestBearerAuth(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	router := newTestRouterWithToken(token)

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
			req := loopbackRequest(tc.method, tc.path)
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
	const token = "0123456789abcdef0123456789abcdef"
	devRouter := NewRouter(Deps{
		Version: "0.1.0-test", StartedAt: time.Now(), Token: token,
		AllowedHosts: AllowedHostsForPort(testPort), DevOrigins: true,
	})
	prodRouter := newTestRouterWithToken(token)

	// Dev builds accept the Vite dev-server origin and answer the preflight.
	req := loopbackRequest(http.MethodOptions, "/api/v1/health")
	req.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()
	devRouter.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Fatalf("allow-origin = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got == "" {
		t.Fatal("missing Access-Control-Allow-Headers")
	}

	// Packaged builds (DevOrigins=false) reject the dev-server origin, and the
	// Tauri custom protocol origin is always allowed.
	for _, origin := range []string{"http://localhost:5173", "https://evil.example"} {
		req := loopbackRequest(http.MethodGet, "/api/v1/health")
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		prodRouter.ServeHTTP(rec, req)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Fatalf("unexpected allow-origin for %q in a packaged build: %q", origin, got)
		}
	}
	reqTauri := loopbackRequest(http.MethodGet, "/api/v1/health")
	reqTauri.Header.Set("Origin", "tauri://localhost")
	recTauri := httptest.NewRecorder()
	prodRouter.ServeHTTP(recTauri, reqTauri)
	if got := recTauri.Header().Get("Access-Control-Allow-Origin"); got != "tauri://localhost" {
		t.Fatalf("tauri origin allow-origin = %q", got)
	}
}

func TestSystemReportsKeyring(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	key := make([]byte, secrets.KeySize)
	for i := range key {
		key[i] = byte(i)
	}
	store, err := secrets.NewStore(hex.EncodeToString(key), "2026-12-19T09:50:00.000Z")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	router := NewRouter(Deps{
		Version:      "0.1.0-test",
		StartedAt:    time.Now(),
		Token:        token,
		AllowedHosts: AllowedHostsForPort(testPort),
		Secrets:      store,
		DataDir:      "/home/u/.local/share/mothership-vibe",
		ConfigDir:    "/home/u/.config/mothership-vibe",
	})

	// Without a token -> 401.
	unauth := loopbackRequest(http.MethodGet, "/api/v1/system")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, unauth)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /system status = %d, want 401", rec.Code)
	}

	// With a token -> 200 with the keyring block.
	req := loopbackRequest(http.MethodGet, "/api/v1/system")
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var body systemResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Keyring.Available {
		t.Fatal("keyring.available = false, want true")
	}
	if body.Keyring.MasterKeyCreatedAt != "2026-12-19T09:50:00.000Z" {
		t.Fatalf("master_key_created_at = %q", body.Keyring.MasterKeyCreatedAt)
	}
	if body.Keyring.EncryptedSecretCount != 0 {
		t.Fatalf("encrypted_secret_count = %d, want 0", body.Keyring.EncryptedSecretCount)
	}
	if body.DataDir != "/home/u/.local/share/mothership-vibe" {
		t.Fatalf("data_dir = %q", body.DataDir)
	}
	if body.RunCommandEnabled {
		t.Fatal("run_command_enabled = true, want false by default")
	}
	if body.Shell.Enabled || body.Shell.TimeoutSeconds != 60 || body.Shell.SandboxMode != "auto" {
		t.Fatalf("shell block = %+v, want disabled / 60s / auto", body.Shell)
	}
	if body.Shell.Layers == nil || len(body.Shell.Layers) != 0 {
		t.Fatalf("shell.layers = %#v, want an empty array", body.Shell.Layers)
	}
	if body.Shell.Available == nil {
		t.Fatal("shell.available = nil, want an array")
	}

	// The deployment toggle is reported verbatim.
	routerShell := NewRouter(Deps{
		Version:             "t",
		StartedAt:           time.Now(),
		Token:               token,
		AllowedHosts:        AllowedHostsForPort(testPort),
		Secrets:             store,
		RunCommandEnabled:   true,
		ShellTimeoutSeconds: 120,
		SandboxMode:         "bwrap",
		SandboxLayers:       []string{"bwrap", "landlock", "seccomp"},
		SandboxAvailable:    []string{"bwrap", "landlock", "seccomp"},
	})
	reqShell := loopbackRequest(http.MethodGet, "/api/v1/system")
	reqShell.Header.Set("Authorization", "Bearer "+token)
	recShell := httptest.NewRecorder()
	routerShell.ServeHTTP(recShell, reqShell)
	var bodyShell systemResponse
	if err := json.Unmarshal(recShell.Body.Bytes(), &bodyShell); err != nil {
		t.Fatalf("decode shell system: %v", err)
	}
	if !bodyShell.RunCommandEnabled {
		t.Fatal("run_command_enabled = false, want true when configured")
	}
	if !bodyShell.Shell.Enabled || bodyShell.Shell.TimeoutSeconds != 120 || bodyShell.Shell.SandboxMode != "bwrap" {
		t.Fatalf("shell block = %+v", bodyShell.Shell)
	}
	if got := strings.Join(bodyShell.Shell.Layers, "+"); got != "bwrap+landlock+seccomp" {
		t.Fatalf("shell.layers = %q", got)
	}
	if got := strings.Join(bodyShell.Shell.Available, "+"); got != "bwrap+landlock+seccomp" {
		t.Fatalf("shell.available = %q", got)
	}
	if !strings.Contains(recShell.Body.String(), `"layers":["bwrap","landlock","seccomp"]`) {
		t.Fatalf("/system body missing layers array: %s", recShell.Body.String())
	}

	// Unavailable keyring fails closed (available: false, no key material).
	down, _ := secrets.NewStore("", "")
	routerDown := NewRouter(Deps{Version: "t", StartedAt: time.Now(), Token: token, AllowedHosts: AllowedHostsForPort(testPort), Secrets: down})
	req2 := loopbackRequest(http.MethodGet, "/api/v1/system")
	req2.Header.Set("Authorization", "Bearer "+token)
	rec2 := httptest.NewRecorder()
	routerDown.ServeHTTP(rec2, req2)
	var body2 systemResponse
	if err := json.Unmarshal(rec2.Body.Bytes(), &body2); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body2.Keyring.Available {
		t.Fatal("keyring.available = true for unavailable store")
	}
}

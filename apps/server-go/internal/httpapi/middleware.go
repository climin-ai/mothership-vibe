package httpapi

import (
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"strings"
)

// productionOrigins are the webview origins that may call the loopback API in
// a packaged build: only the Tauri custom protocol origins.
var productionOrigins = map[string]bool{
	"tauri://localhost":       true,
	"http://tauri.localhost":  true,
	"https://tauri.localhost": true,
}

// devOrigins are the Vite dev server origins. They are accepted only when the
// sidecar runs in a development build (VIBE_DEV_ORIGINS=1, set by the debug
// Tauri shell / dev runner), never in a packaged release.
var devOrigins = map[string]bool{
	"http://localhost:5173":  true,
	"https://localhost:5173": true,
	"http://127.0.0.1:5173":  true,
}

// AllowedHostsForPort returns the exact Host header values the sidecar accepts
// for a listener bound to 127.0.0.1:<port>. Requiring an exact match defeats
// DNS-rebinding: a page on evil.example that resolves to 127.0.0.1 still sends
// `Host: evil.example`, which is rejected.
func AllowedHostsForPort(port int) []string {
	return []string{
		fmt.Sprintf("127.0.0.1:%d", port),
		fmt.Sprintf("localhost:%d", port),
		fmt.Sprintf("[::1]:%d", port),
	}
}

// loopbackGuardMiddleware rejects any request that does not come from the
// loopback interface or whose Host header is not an allowed loopback host.
// It runs before CORS and auth so nothing else is reachable from outside the
// machine or through a rebinding trick.
func loopbackGuardMiddleware(allowedHosts []string) func(http.Handler) http.Handler {
	allowed := make(map[string]bool, len(allowedHosts))
	for _, h := range allowedHosts {
		allowed[strings.ToLower(h)] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				host = r.RemoteAddr
			}
			ip := net.ParseIP(host)
			if ip == nil || !ip.IsLoopback() {
				writeError(w, http.StatusUnauthorized, CodeUnauthorized, "Requests must come from loopback", nil)
				return
			}
			if !allowed[strings.ToLower(r.Host)] {
				writeError(w, http.StatusUnauthorized, CodeUnauthorized, "Invalid Host header", nil)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// corsMiddleware answers preflight requests and adds CORS headers for the
// allowed webview origins. The API is loopback + bearer-token protected; CORS
// only lets the webview read responses. dev enables the Vite dev-server origins
// (development builds only).
func corsMiddleware(dev bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			allowed := productionOrigins[origin] || (dev && devOrigins[origin])
			if origin != "" && allowed {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Max-Age", "600")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// bearerAuthMiddleware requires `Authorization: Bearer <token>` on every route
// except the public health probe when a token is configured. The comparison is
// timing-safe. An empty token means the sidecar was started without one (direct
// dev run) and the check is skipped.
func bearerAuthMiddleware(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if token == "" || (r.Method == http.MethodGet && r.URL.Path == "/api/v1/health") {
				next.ServeHTTP(w, r)
				return
			}
			header := r.Header.Get("Authorization")
			const prefix = "Bearer "
			if !strings.HasPrefix(header, prefix) {
				writeError(w, http.StatusUnauthorized, CodeUnauthorized, "Missing bearer token", nil)
				return
			}
			got := []byte(strings.TrimPrefix(header, prefix))
			want := []byte(token)
			if len(got) != len(want) || subtle.ConstantTimeCompare(got, want) != 1 {
				writeError(w, http.StatusUnauthorized, CodeUnauthorized, "Invalid bearer token", nil)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

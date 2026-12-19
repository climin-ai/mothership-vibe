package httpapi

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

// allowedOrigins are the webview origins that may call the loopback API:
// Vite dev server (http/https) and the Tauri custom protocol origins.
var allowedOrigins = map[string]bool{
	"http://localhost:5173":   true,
	"https://localhost:5173":  true,
	"http://127.0.0.1:5173":   true,
	"tauri://localhost":       true,
	"http://tauri.localhost":  true,
	"https://tauri.localhost": true,
}

// corsMiddleware answers preflight requests and adds CORS headers for the
// allowed webview origins. The API is loopback + bearer-token protected; CORS
// only lets the webview read responses.
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && allowedOrigins[origin] {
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

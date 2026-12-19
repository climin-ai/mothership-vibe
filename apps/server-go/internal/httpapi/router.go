package httpapi

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

// Deps carries the dependencies the router needs. It grows as routes are added
// (db, services, policy, ...).
type Deps struct {
	// Version is reported by GET /api/v1/health and /api/v1/system.
	Version string
	// StartedAt is when the process started; used for uptime_seconds.
	StartedAt time.Time
}

// NewRouter builds the HTTP handler with every route mounted under /api/v1.
// Authentication middleware (loopback peer + Host + bearer token) is added in
// P0.6; until then only the public health probe is exposed.
func NewRouter(deps Deps) http.Handler {
	if deps.StartedAt.IsZero() {
		deps.StartedAt = time.Now()
	}
	if deps.Version == "" {
		deps.Version = "0.1.0"
	}

	r := chi.NewRouter()
	r.Use(recoverer)
	r.Use(standardHeaders)

	r.Route("/api/v1", func(api chi.Router) {
		api.Get("/health", healthHandler(deps))
	})

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, CodeNotFound, "Route not found", nil)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "Method not allowed", nil)
	})
	return r
}

// recoverer converts a panic into the standard 500 envelope instead of a
// dropped connection.
func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func standardHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

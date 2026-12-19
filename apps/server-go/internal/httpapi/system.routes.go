package httpapi

import (
	"net/http"
	"time"
)

// healthResponse is the public liveness payload (docs/API.md §3.1).
type healthResponse struct {
	Status        string `json:"status"`
	Version       string `json:"version"`
	UptimeSeconds int64  `json:"uptime_seconds"`
}

// healthHandler serves GET /api/v1/health. It is public (no bearer token) and
// used by the Rust supervisor's readiness probe and the sidebar status dot.
func healthHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, healthResponse{
			Status:        "ok",
			Version:       deps.Version,
			UptimeSeconds: int64(time.Since(deps.StartedAt).Seconds()),
		})
	}
}

package httpapi

// Usage routes (docs/API.md §6.18): aggregate token usage over runs, and the
// "Clear usage history" reset. Both ride the router's global middleware, so
// the loopback-peer + exact-Host guard and the bearer-token check apply here
// like everywhere else under /api/v1.

import (
	"net/http"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func usageServiceOr503(w http.ResponseWriter, deps Deps) (*services.UsageService, bool) {
	if deps.Usage == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Usage service unavailable", nil)
		return nil, false
	}
	return deps.Usage, true
}

// usageSummaryHandler serves GET /api/v1/usage/summary?range=24h|7d|30d|all
// (default 7d, matching the cockpit card).
func usageSummaryHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		usage, ok := usageServiceOr503(w, deps)
		if !ok {
			return
		}
		rng := r.URL.Query().Get("range")
		if rng == "" {
			rng = services.UsageRange7d
		}
		if !services.ValidUsageRange(rng) {
			writeError(w, http.StatusBadRequest, CodeValidationError,
				"Unknown usage range; want 24h, 7d, 30d or all", map[string]any{"range": rng})
			return
		}
		summary, err := usage.Summary(r.Context(), rng)
		if err != nil {
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not aggregate usage", nil)
			return
		}
		writeJSON(w, http.StatusOK, summary)
	}
}

// clearUsageHandler serves DELETE /api/v1/usage: it stamps the cleared marker
// so every aggregate ignores older runs (run rows themselves are untouched).
func clearUsageHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		usage, ok := usageServiceOr503(w, deps)
		if !ok {
			return
		}
		stamp, err := usage.Clear(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not clear usage history", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"cleared": true, "cleared_at": stamp})
	}
}

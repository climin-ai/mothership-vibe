package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func snapshotServiceOr503(w http.ResponseWriter, deps Deps) (*services.SnapshotService, bool) {
	if deps.Snapshots == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Snapshot service unavailable", nil)
		return nil, false
	}
	return deps.Snapshots, true
}

// GET /api/v1/workspaces/{id}/diff (docs/API.md §5.8)
//
// Query: staged=true|false (default false), turn_snapshot_id (diff since that
// pre-turn snapshot). Returns the snapshot-bound review payload: files with
// parsed hunks, collapsed lockfiles, 250 KB cap (truncated), and a snapshot_id
// binding workspace + HEAD + both trees + the full file list with hashes.
func workspaceDiffHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := snapshotServiceOr503(w, deps)
		if !ok {
			return
		}
		opts := services.DiffOptions{TurnSnapshotID: strings.TrimSpace(r.URL.Query().Get("turn_snapshot_id"))}
		if raw := strings.TrimSpace(r.URL.Query().Get("staged")); raw != "" {
			staged, err := strconv.ParseBool(raw)
			if err != nil {
				writeError(w, http.StatusBadRequest, CodeValidationError, "staged must be true or false", nil)
				return
			}
			opts.Staged = staged
		}
		res, err := svc.Diff(r.Context(), chi.URLParam(r, "id"), opts)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

// POST /api/v1/workspaces/{id}/revert (docs/API.md §5.11)
//
// Body: { "turn_snapshot_id": "ts_...", "confirm": true }. Restores the
// workspace repository's working tree and index to the pre-turn snapshot and
// stamps reverted_at on the row.
func revertWorkspaceHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := snapshotServiceOr503(w, deps)
		if !ok {
			return
		}
		var in services.RevertInput
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		res, err := svc.Revert(r.Context(), chi.URLParam(r, "id"), in)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

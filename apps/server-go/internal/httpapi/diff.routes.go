package httpapi

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func prServiceOr503(w http.ResponseWriter, deps Deps) (*services.PRService, bool) {
	if deps.PRs == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Pull request service unavailable", nil)
		return nil, false
	}
	return deps.PRs, true
}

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
		// Review-bound discard form: { "snapshot_id": "snap_..." } restores the
		// working tree and index to HEAD for the reviewed changes.
		if strings.TrimSpace(in.TurnSnapshotID) == "" && strings.TrimSpace(in.SnapshotID) != "" {
			res, err := svc.Discard(r.Context(), chi.URLParam(r, "id"), in.SnapshotID)
			if err != nil {
				writeServiceError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, res)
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

// POST /api/v1/workspaces/{id}/pr (docs/API.md §5.9)
//
// Body: { snapshot_id, title | pr_title, body | pr_body, session_id?,
// branch_name?, commit_message? }. Optional Idempotency-Key header replays the
// result for 10 minutes. Revalidates the snapshot (409 when files changed),
// commits the reviewed tree on the branch, pushes it with the workspace PAT and
// opens the GitHub PR. 201 returns the pull_requests row; when the push
// succeeded but GitHub failed, the row stays pending (pr_number/pr_url null)
// and the error carries recovery details (stage, branch_name, commit_sha,
// retryable).
func createPRHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := prServiceOr503(w, deps)
		if !ok {
			return
		}
		var in services.PRCreateInput
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		dto, err := svc.Create(r.Context(), chi.URLParam(r, "id"), in, strings.TrimSpace(r.Header.Get("Idempotency-Key")))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, dto)
	}
}

// GET /api/v1/workspaces/{id}/prs (docs/API.md §5.10)
//
// Query: limit, cursor, sort, status (open|merged|closed). Newest first.
func listPRsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := prServiceOr503(w, deps)
		if !ok {
			return
		}
		params, err := parseListParams(r)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		items, next, err := svc.List(r.Context(), chi.URLParam(r, "id"), params, r.URL.Query().Get("status"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListResponse(items, next))
	}
}

// POST /api/v1/workspaces/{id}/github/device (docs/API.md §5.17, VB-7)
//
// Starts GitHub's OAuth device flow. The access token is never returned; the
// response carries only the user code, verification URL and timing, while the
// device_code polling secret stays server-side.
func githubDeviceStartHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.GitHubLogin == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "GitHub login service unavailable", nil)
			return
		}
		start, err := deps.GitHubLogin.StartDevice(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, start)
	}
}

// POST /api/v1/workspaces/{id}/github/device/poll (docs/API.md §5.18, VB-7)
//
// Polls GitHub once. On success the token is encrypted on the workspace and
// the response is only { "status": "authorized" }.
func githubDevicePollHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.GitHubLogin == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "GitHub login service unavailable", nil)
			return
		}
		poll, err := deps.GitHubLogin.PollDevice(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, poll)
	}
}

// POST /api/v1/workspaces/{id}/export/zip (docs/API.md §5.19, VB-7)
//
// Archives the tracked files (`git ls-files`) of the workspace, excluding
// .git, every .env* file, symlinks and files outside the repository.
func exportWorkspaceZipHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := snapshotServiceOr503(w, deps)
		if !ok {
			return
		}
		exp, err := svc.ExportZip(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		w.Header().Set("Content-Type", exp.ContentType)
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", exp.Filename))
		w.Header().Set("Content-Length", strconv.Itoa(len(exp.Body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(exp.Body)
	}
}

func checkpointsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := snapshotServiceOr503(w, deps)
		if !ok {
			return
		}
		id, cid := chi.URLParam(r, "id"), chi.URLParam(r, "checkpoint_id")
		ctx := r.Context()
		if r.Method == http.MethodGet {
			items, err := svc.Checkpoints(ctx, id)
			if err != nil {
				writeServiceError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"items": items})
			return
		}
		var in struct {
			Label   string `json:"label"`
			Confirm bool   `json:"confirm"`
		}
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		if cid == "" {
			snap, err := svc.SaveCheckpoint(ctx, id, in.Label, "manual")
			if err != nil {
				writeServiceError(w, err)
				return
			}
			writeJSON(w, http.StatusCreated, map[string]string{"id": snap.ID})
			return
		}
		undo, err := svc.RestoreCheckpoint(ctx, id, cid, in.Confirm)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"restored": true, "snapshot_id": cid, "undo_checkpoint_id": undo})
	}
}

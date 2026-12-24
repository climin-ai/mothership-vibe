package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/force"
)

const (
	// forceStreamBuffer is the per-subscriber SSE queue size.
	forceStreamBuffer = 128
	// forceStreamHeartbeat keeps idle SSE connections alive.
	forceStreamHeartbeat = 15 * time.Second
	// forceStopWait bounds how long POST /force/{id}/stop waits for the run to
	// settle after cancelling it.
	forceStopWait = 5 * time.Second
	// forceMemberStopWait bounds how long a single-member stop waits for the
	// member to become terminal.
	forceMemberStopWait = 2 * time.Second
	// forceMessageMaxChars caps a user message posted to the board.
	forceMessageMaxChars = 4000
)

var forceRunStatuses = map[string]bool{
	"planning": true, "running": true, "completed": true, "stopped": true, "failed": true,
}

func isActiveForceRun(status string) bool {
	return status == "planning" || status == "running"
}

func isTerminalForceRun(status string) bool {
	return status == "completed" || status == "stopped" || status == "failed"
}

func isTerminalForceMember(status string) bool {
	return status == "done" || status == "failed" || status == "stopped"
}

// ForceHandler serves the Force routes (docs/API.md §9): launch, list, detail,
// live SSE stream, message, stop and delete. It owns the SSE broker fed by the
// runtime's live events (run, member, board, task, budget).
type ForceHandler struct {
	runtime *force.Runtime
	board   *force.BoardService

	mu   sync.Mutex
	subs map[string]map[chan force.RunEvent]struct{}
}

// NewForceHandler wires the Force routes and installs the runtime's live-event
// sink so every subscriber receives run/member/board/task/budget events.
func NewForceHandler(runtime *force.Runtime, board *force.BoardService) *ForceHandler {
	h := &ForceHandler{
		runtime: runtime,
		board:   board,
		subs:    make(map[string]map[chan force.RunEvent]struct{}),
	}
	if runtime != nil {
		runtime.SetEventSink(h.publish)
	}
	return h
}

// subscribe registers a live-event channel for one run.
func (h *ForceHandler) subscribe(runID string) (chan force.RunEvent, func()) {
	ch := make(chan force.RunEvent, forceStreamBuffer)
	h.mu.Lock()
	set := h.subs[runID]
	if set == nil {
		set = make(map[chan force.RunEvent]struct{})
		h.subs[runID] = set
	}
	set[ch] = struct{}{}
	h.mu.Unlock()
	cancel := func() {
		h.mu.Lock()
		delete(h.subs[runID], ch)
		if len(h.subs[runID]) == 0 {
			delete(h.subs, runID)
		}
		h.mu.Unlock()
	}
	return ch, cancel
}

// publish fans one runtime event out to every subscriber of the run. A slow
// subscriber loses its oldest queued event (state events are self-contained)
// but never the terminal run event.
func (h *ForceHandler) publish(runID string, ev force.RunEvent) {
	terminal := false
	if ev.Type == "run" {
		if rs, ok := ev.Data.(force.RunStatusEvent); ok && isTerminalForceRun(rs.Status) {
			terminal = true
		}
	}
	h.mu.Lock()
	set := h.subs[runID]
	chans := make([]chan force.RunEvent, 0, len(set))
	for ch := range set {
		chans = append(chans, ch)
	}
	h.mu.Unlock()
	for _, ch := range chans {
		select {
		case ch <- ev:
		default:
			if terminal {
				select {
				case <-ch:
				default:
				}
				select {
				case ch <- ev:
				default:
				}
			}
		}
	}
}

// POST /api/v1/force — launch a Force run (docs/API.md §9.1).
func (h *ForceHandler) Launch(w http.ResponseWriter, r *http.Request) {
	var in force.LaunchInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
		return
	}
	dto, err := h.runtime.Start(r.Context(), in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, dto)
}

// GET /api/v1/force — Force run history (docs/API.md §9.2).
func (h *ForceHandler) List(w http.ResponseWriter, r *http.Request) {
	params, err := parseListParams(r)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	query := r.URL.Query()
	status := strings.TrimSpace(query.Get("status"))
	if status != "" && !forceRunStatuses[status] {
		writeError(w, http.StatusBadRequest, CodeValidationError, "status must be planning, running, completed, stopped or failed", nil)
		return
	}
	if sort := strings.TrimSpace(query.Get("sort")); sort != "" && sort != "-created_at" {
		writeError(w, http.StatusBadRequest, CodeValidationError, "sort must be -created_at", nil)
		return
	}
	items, next, err := h.runtime.List(r.Context(), params, query.Get("workspace_id"), status)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, newListResponse(items, next))
}

// GET /api/v1/force/{id} — run detail with roster and tasks (docs/API.md §9.3).
func (h *ForceHandler) Get(w http.ResponseWriter, r *http.Request) {
	dto, err := h.runtime.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// GET /api/v1/force/{id}/stream — live SSE feed (docs/API.md §9.4).
//
// On connect the stream sends a snapshot (run, members, tasks, board entries)
// so a late or reconnecting client renders immediately, then streams live
// events until the run reaches a terminal status (or the client disconnects).
// A finished run returns its snapshot and closes the stream.
func (h *ForceHandler) Stream(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	run, err := h.runtime.Get(r.Context(), runID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if flusher != nil {
		flusher.Flush()
	}

	// Subscribe before snapshotting so no live event is missed.
	live, unsubscribe := h.subscribe(runID)
	defer unsubscribe()

	writeEvent := func(ev force.RunEvent) error {
		payload, merr := json.Marshal(ev.Data)
		if merr != nil {
			return merr
		}
		if _, werr := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, payload); werr != nil {
			return werr
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	}

	// Snapshot first: run status, roster, tasks, board entries.
	if err := writeEvent(force.RunEvent{Type: "run", Data: force.RunStatusEvent{
		ID: run.ID, Status: run.Status, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt, ErrorCode: run.ErrorCode,
		Verdict: run.Verdict,
	}}); err != nil {
		return
	}
	for _, m := range run.Members {
		if err := writeEvent(force.RunEvent{Type: "member", Data: memberEventFromDTO(m)}); err != nil {
			return
		}
	}
	for _, t := range run.Tasks {
		if err := writeEvent(force.RunEvent{Type: "task", Data: taskEventFromDTO(t)}); err != nil {
			return
		}
	}
	lastSeq := 0
	if h.board != nil {
		entries, rerr := h.board.Read(r.Context(), runID, force.ReadFilter{Limit: force.MaxBoardReadLimit})
		if rerr == nil {
			for i := range entries {
				if entries[i].Seq > lastSeq {
					lastSeq = entries[i].Seq
				}
				if err := writeEvent(force.RunEvent{Type: "board", Data: boardEventFromEntry(&entries[i])}); err != nil {
					return
				}
			}
		}
	}
	if isTerminalForceRun(run.Status) {
		return
	}

	heartbeat := time.NewTicker(forceStreamHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if _, werr := fmt.Fprint(w, ": ping\n\n"); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		case ev, ok := <-live:
			if !ok {
				return
			}
			// Board entries already included in the snapshot are not repeated.
			if ev.Type == "board" {
				if be, isBoard := ev.Data.(force.BoardEvent); isBoard && be.Seq <= lastSeq {
					continue
				}
			}
			if err := writeEvent(ev); err != nil {
				return
			}
			if ev.Type == "run" {
				if rs, isRun := ev.Data.(force.RunStatusEvent); isRun && isTerminalForceRun(rs.Status) {
					return
				}
			}
		}
	}
}

type forceMessageRequest struct {
	To   string `json:"to"`
	Text string `json:"text"`
}

type forceMessageResponse struct {
	ID        string   `json:"id"`
	Seq       int      `json:"seq"`
	Agent     string   `json:"agent"`
	Channel   string   `json:"channel"`
	Mentions  []string `json:"mentions"`
	Text      string   `json:"text"`
	CreatedAt string   `json:"created_at"`
}

// POST /api/v1/force/{id}/message — send a user message to a member (or the
// major) on the board (docs/API.md §9.5).
func (h *ForceHandler) Message(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	var req forceMessageRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, "text is required", nil)
		return
	}
	if len([]rune(text)) > forceMessageMaxChars {
		writeError(w, http.StatusBadRequest, CodeValidationError, fmt.Sprintf("text must be at most %d characters", forceMessageMaxChars), nil)
		return
	}
	run, err := h.runtime.Get(r.Context(), runID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if !isActiveForceRun(run.Status) {
		writeError(w, http.StatusConflict, CodeConflict, "Force run is not active", nil)
		return
	}
	to := strings.TrimSpace(req.To)
	mentions := make([]string, 0, 1)
	if to != "" {
		if findForceMember(run.Members, func(m force.MemberDTO) bool { return m.Name == to }) == nil {
			writeError(w, http.StatusNotFound, CodeNotFound, "Member not found", nil)
			return
		}
		mentions = append(mentions, to)
	} else if findForceMember(run.Members, func(m force.MemberDTO) bool { return m.Name == force.MajorName }) != nil {
		// No recipient → the major (docs/API.md §9.5).
		mentions = append(mentions, force.MajorName)
	}
	entry, err := h.board.Post(r.Context(), force.PostInput{
		RunID: runID, Agent: force.UserAgent, Channel: "DEFAULT", Text: text, Mentions: mentions,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, forceMessageResponse{
		ID: entry.ID, Seq: entry.Seq, Agent: entry.Agent, Channel: entry.Channel,
		Mentions: mentionsFromJSON(entry.MentionsJSON), Text: entry.Text, CreatedAt: entry.CreatedAt,
	})
}

type forceStopRequest struct {
	MemberID string `json:"member_id"`
}

type forceStopResponse struct {
	ID             string   `json:"id"`
	Status         string   `json:"status"`
	StoppedMembers []string `json:"stopped_members"`
	FinishedAt     *string  `json:"finished_at"`
}

// POST /api/v1/force/{id}/stop — stop the whole run, or one member when
// member_id is given (docs/API.md §9.6).
func (h *ForceHandler) Stop(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	var req forceStopRequest
	if r.Body != nil {
		if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
	}
	run, err := h.runtime.Get(r.Context(), runID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if !isActiveForceRun(run.Status) {
		writeError(w, http.StatusConflict, CodeConflict, "Force run is not active", nil)
		return
	}
	memberID := strings.TrimSpace(req.MemberID)
	if memberID != "" {
		member := findForceMember(run.Members, func(m force.MemberDTO) bool { return m.ID == memberID })
		if member == nil {
			writeError(w, http.StatusNotFound, CodeNotFound, "Member not found", nil)
			return
		}
		if isTerminalForceMember(member.Status) {
			writeError(w, http.StatusConflict, CodeConflict, "Member is already finished", nil)
			return
		}
		if !h.runtime.StopMember(runID, memberID) {
			writeError(w, http.StatusConflict, CodeConflict, "Force run is not active", nil)
			return
		}
		// Give the member a moment to settle into its terminal status.
		deadline := time.Now().Add(forceMemberStopWait)
		for time.Now().Before(deadline) {
			if latest, gerr := h.runtime.Get(r.Context(), runID); gerr == nil {
				run = latest
				if m := findForceMember(run.Members, func(m force.MemberDTO) bool { return m.ID == memberID }); m != nil && isTerminalForceMember(m.Status) {
					break
				}
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
		writeJSON(w, http.StatusOK, forceStopResponse{
			ID: run.ID, Status: run.Status, StoppedMembers: []string{memberID}, FinishedAt: run.FinishedAt,
		})
		return
	}

	// Stop the whole run: remember which members were still active.
	stopped := make([]string, 0, len(run.Members))
	for _, m := range run.Members {
		if !isTerminalForceMember(m.Status) {
			stopped = append(stopped, m.ID)
		}
	}
	if !h.runtime.Stop(runID) {
		writeError(w, http.StatusConflict, CodeConflict, "Force run is not active", nil)
		return
	}
	waitCtx, cancel := context.WithTimeout(r.Context(), forceStopWait)
	_ = h.runtime.Wait(waitCtx, runID)
	cancel()
	if latest, gerr := h.runtime.Get(r.Context(), runID); gerr == nil {
		run = latest
	}
	writeJSON(w, http.StatusOK, forceStopResponse{
		ID: run.ID, Status: run.Status, StoppedMembers: stopped, FinishedAt: run.FinishedAt,
	})
}

// POST /api/v1/force/{id}/continue — resume a stopped or failed run (for
// example PROVIDER_LIMIT after the provider's account limit hit): members keep
// their sessions, branches and worktrees, tasks keep their status, and the
// fresh execution re-plans only the remaining work (docs/API.md §9.13).
func (h *ForceHandler) Continue(w http.ResponseWriter, r *http.Request) {
	dto, err := h.runtime.Continue(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, dto)
}

// GET /api/v1/force/{id}/diffs — per-private diffs + merged-candidate summary
// (docs/API.md §9.11).
func (h *ForceHandler) Diffs(w http.ResponseWriter, r *http.Request) {
	dto, err := h.runtime.Diffs(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

type forceApplyRequest struct {
	WorkerIDs []string `json:"worker_ids"`
}

// POST /api/v1/force/{id}/apply — apply selected private branches into the main
// working tree as one snapshot (docs/API.md §9.7). Conflicts answer 409 with
// details.conflicts and leave the tree untouched.
func (h *ForceHandler) Apply(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	var req forceApplyRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
		return
	}
	dto, err := h.runtime.Apply(r.Context(), runID, req.WorkerIDs)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

type forceBoardEntryResponse struct {
	ID           string `json:"id"`
	Seq          int    `json:"seq"`
	Agent        string `json:"agent"`
	Channel      string `json:"channel"`
	MentionsJSON string `json:"mentions_json"`
	Text         string `json:"text"`
	CreatedAt    string `json:"created_at"`
}

// GET /api/v1/force/{id}/board — board feed with filtering and cursor paging
// (docs/API.md §9.9).
func (h *ForceHandler) Board(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	if _, err := h.runtime.Get(r.Context(), runID); err != nil {
		writeServiceError(w, err)
		return
	}
	query := r.URL.Query()
	limit := 100
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > force.MaxBoardReadLimit {
			writeError(w, http.StatusBadRequest, CodeValidationError, fmt.Sprintf("limit must be an integer between 1 and %d", force.MaxBoardReadLimit), nil)
			return
		}
		limit = n
	}
	sinceSeq := 0
	if raw := strings.TrimSpace(query.Get("since_seq")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, CodeValidationError, "since_seq must be a non-negative integer", nil)
			return
		}
		sinceSeq = n
	}
	cursor := strings.TrimSpace(query.Get("cursor"))
	entries, next, err := h.board.ReadPage(r.Context(), runID, force.ReadFilter{
		Channel:  query.Get("channel"),
		Agent:    query.Get("agent"),
		SinceSeq: sinceSeq,
		Limit:    limit,
	}, cursor)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	items := make([]forceBoardEntryResponse, 0, len(entries))
	for _, e := range entries {
		items = append(items, forceBoardEntryResponse{
			ID: e.ID, Seq: e.Seq, Agent: e.Agent, Channel: e.Channel,
			MentionsJSON: e.MentionsJSON, Text: e.Text, CreatedAt: e.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, newListResponse(items, next))
}

// GET /api/v1/force/{id}/tasks — the run's task list (docs/API.md §9.10).
func (h *ForceHandler) Tasks(w http.ResponseWriter, r *http.Request) {
	run, err := h.runtime.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, newListResponse(run.Tasks, nil))
}

type forceDeleteResponse struct {
	ID               string `json:"id"`
	DeletedAt        string `json:"deleted_at"`
	WorktreesRemoved int    `json:"worktrees_removed"`
}

// GET /api/v1/force/{id}/report — newest persisted final report for a Force
// run (revalidated for stale selection/diff; docs/API.md §9.15).
func (h *ForceHandler) LatestReport(w http.ResponseWriter, r *http.Request) {
	report, err := h.runtime.LatestReport(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

type forceReportRequest struct {
	WorkerIDs []string `json:"worker_ids,omitempty"`
}

// POST /api/v1/force/{id}/report — build or reopen the final report for the
// selected private branches (empty worker_ids = every private branch). It never
// applies branches; Apply stays a separate endpoint (docs/API.md §9.15).
func (h *ForceHandler) Report(w http.ResponseWriter, r *http.Request) {
	var req forceReportRequest
	if r.Body != nil {
		if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
	}
	report, err := h.runtime.BuildReport(r.Context(), chi.URLParam(r, "id"), req.WorkerIDs)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// DELETE /api/v1/force/{id} — soft-delete a finished run and clean its
// worktrees (docs/API.md §9.8).
func (h *ForceHandler) Delete(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	deletedAt, removed, err := h.runtime.Delete(r.Context(), runID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, forceDeleteResponse{ID: runID, DeletedAt: deletedAt, WorktreesRemoved: removed})
}

// ------------------------------------------------------------------ helpers

func findForceMember(members []force.MemberDTO, match func(force.MemberDTO) bool) *force.MemberDTO {
	for i := range members {
		if match(members[i]) {
			return &members[i]
		}
	}
	return nil
}

func memberEventFromDTO(m force.MemberDTO) force.MemberEvent {
	ev := force.MemberEvent{
		ID: m.ID, Name: m.Name, Role: m.Role, Status: m.Status,
		TokensUsed: m.TokensUsed, CostUSD: m.CostUSD, TurnsUsed: m.TurnsUsed, ErrorCode: m.ErrorCode,
		ModelRole: m.ModelRole, ModelID: m.ModelID,
	}
	if m.ProviderID != nil {
		ev.ProviderID = *m.ProviderID
	}
	return ev
}

func taskEventFromDTO(t force.TaskDTO) force.TaskEvent {
	return force.TaskEvent{ID: t.ID, Title: t.Title, Status: t.Status, ClaimedByMemberID: t.ClaimedByMemberID}
}

func boardEventFromEntry(e *db.ForceBoardEntry) force.BoardEvent {
	return force.BoardEvent{
		ID: e.ID, Seq: e.Seq, Agent: e.Agent, Channel: e.Channel,
		Mentions: mentionsFromJSON(e.MentionsJSON), Text: e.Text, CreatedAt: e.CreatedAt,
	}
}

func mentionsFromJSON(raw string) []string {
	mentions := make([]string, 0)
	if strings.TrimSpace(raw) == "" {
		return mentions
	}
	if err := json.Unmarshal([]byte(raw), &mentions); err != nil || mentions == nil {
		return []string{}
	}
	return mentions
}

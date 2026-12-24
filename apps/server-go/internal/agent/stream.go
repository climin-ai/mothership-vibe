package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
)

// Emitter writes the Vercel AI SDK UI Message Stream (SSE) that
// @ai-sdk/react's useChat consumes (docs/API.md §7.1). Every chunk is one
// `data: <json>\n\n` frame, flushed immediately; the stream ends with
// `data: [DONE]`. All methods are safe for concurrent use.
type Emitter struct {
	mu            sync.Mutex
	w             http.ResponseWriter
	flusher       http.Flusher
	closed        bool
	stepOpen      bool
	textOpen      bool
	reasoningOpen bool
	textID        string
	reasoningID   string
	partSeq       int
}

// NewEmitter sets SSE headers and returns an emitter bound to w.
func NewEmitter(w http.ResponseWriter) *Emitter {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	flusher, _ := w.(http.Flusher)
	return &Emitter{w: w, flusher: flusher}
}

func (e *Emitter) write(payload any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	fmt.Fprintf(e.w, "data: %s\n\n", b)
	if e.flusher != nil {
		e.flusher.Flush()
	}
}

// Start opens the UI message stream.
func (e *Emitter) Start() {
	e.write(map[string]any{"type": "start"})
}

// StartStep opens a new step (one model call + its tool executions).
func (e *Emitter) StartStep() {
	e.mu.Lock()
	e.closePartsLocked()
	e.stepOpen = true
	e.mu.Unlock()
	e.write(map[string]any{"type": "start-step"})
}

// EndStep closes the open text/reasoning part and the step.
func (e *Emitter) EndStep() {
	e.mu.Lock()
	e.closePartsLocked()
	open := e.stepOpen
	e.stepOpen = false
	e.mu.Unlock()
	if open {
		e.write(map[string]any{"type": "finish-step"})
	}
}

func (e *Emitter) closePartsLocked() {
	if e.textOpen {
		e.textOpen = false
		id := e.textID
		e.writeLocked(map[string]any{"type": "text-end", "id": id})
	}
	if e.reasoningOpen {
		e.reasoningOpen = false
		id := e.reasoningID
		e.writeLocked(map[string]any{"type": "reasoning-end", "id": id})
	}
}

// writeLocked writes a chunk while the caller already holds e.mu.
func (e *Emitter) writeLocked(payload any) {
	if e.closed {
		return
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	fmt.Fprintf(e.w, "data: %s\n\n", b)
	if e.flusher != nil {
		e.flusher.Flush()
	}
}

// TextDelta appends assistant text; opens a text part on first use.
func (e *Emitter) TextDelta(delta string) {
	e.mu.Lock()
	if e.reasoningOpen {
		e.closePartsLocked()
	}
	if !e.textOpen {
		e.partSeq++
		e.textID = fmt.Sprintf("txt_%d", e.partSeq)
		e.textOpen = true
		e.writeLocked(map[string]any{"type": "text-start", "id": e.textID})
	}
	id := e.textID
	e.writeLocked(map[string]any{"type": "text-delta", "id": id, "delta": delta})
	e.mu.Unlock()
}

// ReasoningDelta appends model reasoning; opens a reasoning part on first use.
func (e *Emitter) ReasoningDelta(delta string) {
	e.mu.Lock()
	if e.textOpen {
		e.closePartsLocked()
	}
	if !e.reasoningOpen {
		e.partSeq++
		e.reasoningID = fmt.Sprintf("rsn_%d", e.partSeq)
		e.reasoningOpen = true
		e.writeLocked(map[string]any{"type": "reasoning-start", "id": e.reasoningID})
	}
	id := e.reasoningID
	e.writeLocked(map[string]any{"type": "reasoning-delta", "id": id, "delta": delta})
	e.mu.Unlock()
}

// ToolInputStart announces a tool call whose arguments are streaming in.
func (e *Emitter) ToolInputStart(toolCallID, toolName string) {
	e.mu.Lock()
	e.closePartsLocked()
	e.mu.Unlock()
	e.write(map[string]any{"type": "tool-input-start", "toolCallId": toolCallID, "toolName": toolName})
}

// ToolInputDelta streams a fragment of the tool arguments JSON.
func (e *Emitter) ToolInputDelta(toolCallID, delta string) {
	e.write(map[string]any{"type": "tool-input-delta", "toolCallId": toolCallID, "inputTextDelta": delta})
}

// ToolInputAvailable emits the completed tool input as a JSON object.
func (e *Emitter) ToolInputAvailable(toolCallID, toolName, argsJSON string) {
	input := json.RawMessage(argsJSON)
	if !json.Valid(input) {
		input = json.RawMessage("{}")
	}
	e.write(map[string]any{
		"type":       "tool-input-available",
		"toolCallId": toolCallID,
		"toolName":   toolName,
		"input":      input,
	})
}

// ToolOutputAvailable emits a successful tool result.
func (e *Emitter) ToolOutputAvailable(toolCallID string, output any) {
	e.write(map[string]any{"type": "tool-output-available", "toolCallId": toolCallID, "output": output})
}

// ToolOutputError emits a failed or blocked tool result.
func (e *Emitter) ToolOutputError(toolCallID, errorText string) {
	e.write(map[string]any{"type": "tool-output-error", "toolCallId": toolCallID, "errorText": errorText})
}

// DataRun emits a run status chunk.
func (e *Emitter) DataRun(data any) {
	e.write(map[string]any{"type": "data-run", "data": data})
}

// DataTelemetry emits token/throughput telemetry.
func (e *Emitter) DataTelemetry(data any) {
	e.write(map[string]any{"type": "data-telemetry", "data": data})
}

// DataApproval emits an approval request chunk (docs/API.md §7.1): the stream
// stays open and paused until POST /runs/{id}/approvals answers it.
func (e *Emitter) DataApproval(data any) {
	e.write(map[string]any{"type": "data-approval", "data": data})
}

// RoleStart emits a Phase 9 MR-4 role-start chunk (role, attempt, optional
// Brief revision) before a role's model calls begin.
func (e *Emitter) RoleStart(data any) {
	e.write(map[string]any{"type": "role-start", "data": data})
}

// RoleEnd emits a Phase 9 MR-4 role-end chunk with the role outcome and, for
// the Executor, the change summary and changed files.
func (e *Emitter) RoleEnd(data any) {
	e.write(map[string]any{"type": "role-end", "data": data})
}

// DataFallback emits one Phase 9 MR-2 fallback switch or visible skip:
// source, destination and reason (docs/API.md §7.1).
func (e *Emitter) DataFallback(data any) {
	e.write(map[string]any{"type": "data-fallback", "data": data})
}

// DataBrief emits one Phase 9 MR-3 validated planning Brief, open questions,
// review pause or raw-prompt fallback notice (docs/API.md §7.1).
func (e *Emitter) DataBrief(data any) {
	e.write(map[string]any{"type": "data-brief", "data": data})
}

// DataReview emits the Phase 9 MR-16 persisted final report for human review.
func (e *Emitter) DataReview(data any) {
	e.write(map[string]any{"type": "data-review", "data": data})
}

// DataLesson emits the Phase 9 MR-15 optional Memory lesson proposal.
func (e *Emitter) DataLesson(data any) {
	e.write(map[string]any{"type": "data-lesson", "data": data})
}

// DataCorrection emits a Phase 9 MR-14 bounded correction progress event
// (round dispatch, verified, or stopped with a reason and remaining budget).
func (e *Emitter) DataCorrection(data any) {
	e.write(map[string]any{"type": "data-correction", "data": data})
}

// DataEvaluation emits a Phase 9 MR-13 independent Judge evaluation report
// (Go-derived verdict, per-criterion findings, citations and advisory scores).
func (e *Emitter) DataEvaluation(data any) {
	e.write(map[string]any{"type": "data-evaluation", "data": data})
}

// DataVerification emits a Phase 9 MR-11 verification evidence report
// (candidate identity, check results, bounded redacted output).
func (e *Emitter) DataVerification(data any) {
	e.write(map[string]any{"type": "data-verification", "data": data})
}

// DataCompact emits a context-compaction advisory or auto-compaction notice
// (docs/API.md §7.1): event is "compact_recommended" or "auto_compacted".
func (e *Emitter) DataCompact(data any) {
	e.write(map[string]any{"type": "data-compact", "data": data})
}

// DataCitation emits a streamed source citation chunk (docs/API.md §7.1).
func (e *Emitter) DataCitation(data any) {
	e.write(map[string]any{"type": "data-citation", "data": data})
}

// DataSummary emits the plain end-of-turn summary chunk (docs/API.md §7.1,
// vibe.md VB-1) — Vibe mode only; Go lifts it from the model's fixed
// "--- summary ---" block and falls back to the normal message when missing.
func (e *Emitter) DataSummary(data any) {
	e.write(map[string]any{"type": "data-summary", "data": data})
}

// DataPlan emits the structured plan chunk (docs/API.md §7.1, vibe.md VB-2):
// a validated plan proposal for the session's plan approval.
func (e *Emitter) DataPlan(data any) {
	e.write(map[string]any{"type": "data-plan", "data": data})
}

// DataQuestion emits a pending ask_user pause chunk (docs/API.md §7.1,
// vibe.md VB-11): the stream stays open and paused until POST /questions/{id}/answer
// answers or skips it.
func (e *Emitter) DataQuestion(data any) {
	e.write(map[string]any{"type": "data-question", "data": data})
}

// DataBudget emits a session token-budget warning (80%) or hard stop (100%)
// chunk (docs/API.md §7.1, vibe.md VB-8).
func (e *Emitter) DataBudget(data any) {
	e.write(map[string]any{"type": "data-budget", "data": data})
}

// DataContinue emits the step-limit Continue offer (docs/API.md §7.1,
// vibe.md VB-8): the run paused after max steps and can continue with context.
func (e *Emitter) DataContinue(data any) {
	e.write(map[string]any{"type": "data-continue", "data": data})
}

// KeepAlive writes an SSE comment frame while the stream is paused on a
// pending approval. Comment frames carry no event for the SDK's parser — they
// exist to push bytes through the wire so intermediaries and browser network
// stacks (WebKitGTK can hold the last flushed event back when the connection
// goes quiet) release the pending data-approval chunk to the page.
func (e *Emitter) KeepAlive() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	fmt.Fprintf(e.w, ": keep-alive\n\n")
	if e.flusher != nil {
		e.flusher.Flush()
	}
}

// Error emits an error chunk (kept compatible with both the AI SDK errorText
// shape and the API's code/message fields).
func (e *Emitter) Error(code, message string) {
	e.write(map[string]any{
		"type":      "error",
		"errorText": code + ": " + message,
		"code":      code,
		"message":   message,
	})
}

// Finish closes the open step and emits the terminal finish chunk.
func (e *Emitter) Finish(finishReason string) {
	e.EndStep()
	e.write(map[string]any{"type": "finish", "finishReason": finishReason})
}

// Done terminates the SSE stream with [DONE].
func (e *Emitter) Done() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	fmt.Fprint(e.w, "data: [DONE]\n\n")
	if e.flusher != nil {
		e.flusher.Flush()
	}
}

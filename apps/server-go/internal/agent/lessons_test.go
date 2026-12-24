package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func lessonTestRequest() LessonRequest {
	return LessonRequest{
		ReportID: "rep_lesson", SessionID: "sess_lesson", RunID: "run_lesson",
		Attempt: 2, BriefVersion: 1, CandidateDigest: "sha256:candidate",
		Goal: "Fix retry handling", ReportStatus: "passed", ReviewStatus: "accepted",
		ReviewerNote:   "Reviewed the verified fix",
		OutcomeSummary: "Retry handling verified.",
		Findings: []EvaluationFinding{{
			CriterionID: "c1", Required: true, Expected: "Retry-After is honored",
			Status: FindingStatusMet, Finding: "Retry test passed.",
			EvidenceRefs: []string{"vr_1#c1:unit:1"},
		}},
		Corrections: []CorrectionEvent{{
			ID: "cor_1", RunID: "run_lesson", Attempt: 1, BriefVersion: 1,
			Status: CorrectionStatusVerified,
			Findings: []CorrectionFinding{{
				CriterionID: "c1", Status: FindingStatusNotMet, Required: true,
				Finding: "Retry-After was ignored.", EvidenceRefs: []string{"vr_1#c1:unit:1"},
			}},
		}},
		Evidence: &VerificationReport{
			ID: "vr_1", RunID: "run_lesson", Attempt: 2, BriefVersion: 1,
			Candidate: CandidateIdentity{Kind: "workspace", CandidateDigest: "sha256:candidate", BriefVersion: 1},
			Status:    VerificationStatusPassed,
			Checks: []EvidenceCheck{{
				ID: "c1:unit:1", CriterionID: "c1", Attempt: 2, Required: true,
				CheckType: CheckTypeUnit, Status: EvidenceStatusPassed,
				Output: "ok", EvidenceRef: "vr_1#c1:unit:1", CandidateDigest: "sha256:candidate",
			}},
		},
		CandidateDiff: "diff --git a/retry.go b/retry.go\n+respect Retry-After",
	}
}

type lessonFakeModel struct {
	mu       sync.Mutex
	requests [][]byte
	hits     atomic.Int32
}

func startLessonModel(t *testing.T, response func(body []byte) string) (*lessonFakeModel, *httptest.Server) {
	t.Helper()
	fm := &lessonFakeModel{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fm.mu.Lock()
		fm.requests = append(fm.requests, body)
		fm.mu.Unlock()
		fm.hits.Add(1)
		content := response(body)
		frame, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{
				"delta":         map[string]any{"content": content},
				"finish_reason": "stop",
			}},
		})
		writeSSE(w,
			string(frame),
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":12}}`,
		)
	}))
	t.Cleanup(srv.Close)
	return fm, srv
}

func (fm *lessonFakeModel) lastRequest(t *testing.T) string {
	t.Helper()
	fm.mu.Lock()
	defer fm.mu.Unlock()
	if len(fm.requests) == 0 {
		t.Fatal("Memory model was not called")
	}
	return string(fm.requests[len(fm.requests)-1])
}

func runLessonWithModel(t *testing.T, ctx context.Context, fm *lessonFakeModel, srv *httptest.Server, req LessonRequest, receiver LessonReceiver) (*LessonProposal, []ModelCallRecord, []Event, error) {
	t.Helper()
	client := testClient()
	client.MaxRetries = 0
	orch := NewOrchestrator(client, tools.NewRegistry())
	var calls []ModelCallRecord
	var events []Event
	proposal, err := RunLesson(ctx, LessonRunRequest{
		LessonRequest:   req,
		Orchestrator:    orch,
		ProviderBaseURL: srv.URL + "/v1",
		Model:           "memory-model",
		Receiver:        receiver,
		OnModelCall:     func(rec ModelCallRecord) { calls = append(calls, rec) },
		OnEvent:         func(ev Event) { events = append(events, ev) },
	})
	return proposal, calls, events, err
}

func TestRunLessonReviewedFixProposesAndHandsOffInMemory(t *testing.T) {
	responseJSON := `{"useful":true,"root_cause":"Retry-After was ignored (key sk-leak123456789)","proven_fix":"Respect Retry-After before retrying.","prevention_rule":"Cover Retry-After in retry tests.","evidence_refs":["vr_1#c1:unit:1"]}`
	fm, srv := startLessonModel(t, func([]byte) string { return responseJSON })
	receiver := NewMemoryLessonReceiver()
	proposal, calls, events, err := runLessonWithModel(t, context.Background(), fm, srv, lessonTestRequest(), receiver)
	if err != nil {
		t.Fatalf("RunLesson: %v", err)
	}
	if proposal == nil {
		t.Fatal("expected a lesson proposal")
	}
	if !strings.HasPrefix(proposal.ID, "les_") || proposal.ReportID != "rep_lesson" ||
		proposal.RunID != "run_lesson" || proposal.Attempt != 2 || proposal.BriefVersion != 1 ||
		proposal.CandidateDigest != "sha256:candidate" || proposal.CreatedAt == "" {
		t.Fatalf("proposal metadata = %+v", proposal)
	}
	if proposal.RootCause != "Retry-After was ignored (key [redacted])" ||
		proposal.ProvenFix != "Respect Retry-After before retrying." ||
		proposal.PreventionRule != "Cover Retry-After in retry tests." ||
		len(proposal.EvidenceRefs) != 1 || proposal.EvidenceRefs[0] != "vr_1#c1:unit:1" {
		t.Fatalf("proposal = %+v", proposal)
	}
	if strings.Contains(proposal.RootCause, "sk-leak") {
		t.Fatalf("proposal leaked a secret: %+v", proposal)
	}
	received := receiver.Proposals()
	if len(received) != 1 || received[0].ID != proposal.ID || received[0].RootCause != proposal.RootCause {
		t.Fatalf("in-memory receiver = %+v", received)
	}
	body := fm.lastRequest(t)
	var wire struct {
		Messages []Message `json:"messages"`
		Tools    []any     `json:"tools"`
	}
	if err := json.Unmarshal([]byte(body), &wire); err != nil {
		t.Fatalf("decode request: %v (%s)", err, body)
	}
	if len(wire.Tools) != 0 {
		t.Fatalf("Memory was advertised tools: %+v", wire.Tools)
	}
	if len(wire.Messages) != 2 {
		t.Fatalf("Memory context messages = %d, want fresh system+user", len(wire.Messages))
	}
	if !strings.Contains(wire.Messages[0].Content, "read-only Memory") ||
		strings.Contains(wire.Messages[0].Content, "Write files") {
		t.Fatalf("system prompt = %s", wire.Messages[0].Content)
	}
	for _, want := range []string{"Fix retry handling", "c1", "vr_1#c1:unit:1", "Retry-After was ignored."} {
		if !strings.Contains(wire.Messages[1].Content, want) {
			t.Fatalf("user prompt missing %q: %s", want, wire.Messages[1].Content)
		}
	}
	if len(calls) == 0 || calls[0].Role != ModelRoleMemory || calls[0].SessionID != "sess_lesson" ||
		calls[0].ParentRunID != "run_lesson" || calls[0].Attempt != 2 {
		t.Fatalf("Memory model call metadata = %+v", calls)
	}
	var sawStart, sawEnd bool
	for _, ev := range events {
		if ev.Type == "role_start" && ev.Role == ModelRoleMemory {
			sawStart = true
		}
		if ev.Type == "role_end" && ev.Role == ModelRoleMemory {
			sawEnd = true
		}
	}
	if !sawStart || !sawEnd {
		t.Fatalf("Memory role events missing: %+v", events)
	}
}

func TestRunLessonRejectsUnreviewedFailedAndRejectedFindings(t *testing.T) {
	fm, srv := startLessonModel(t, func([]byte) string {
		return `{"useful":true,"root_cause":"x","proven_fix":"y","prevention_rule":"z","evidence_refs":["vr_1#c1:unit:1"]}`
	})
	receiver := NewMemoryLessonReceiver()
	cases := []struct {
		name string
		req  LessonRequest
		want error
	}{
		{name: "pending review", req: func() LessonRequest { r := lessonTestRequest(); r.ReviewStatus = "pending"; return r }(), want: ErrLessonNotReviewed},
		{name: "rejected report", req: func() LessonRequest { r := lessonTestRequest(); r.ReviewStatus = "changes_requested"; return r }(), want: ErrLessonNotReviewed},
		{name: "failed report", req: func() LessonRequest { r := lessonTestRequest(); r.ReportStatus = "failed"; return r }(), want: ErrLessonNotPassed},
	}
	for _, tc := range cases {
		if _, err := RunLesson(context.Background(), LessonRunRequest{
			LessonRequest: tc.req, Orchestrator: NewOrchestrator(testClient(), tools.NewRegistry()),
			ProviderBaseURL: srv.URL + "/v1", Model: "memory-model", Receiver: receiver,
		}); !errors.Is(err, tc.want) {
			t.Fatalf("%s err = %v, want %v", tc.name, err, tc.want)
		}
	}
	if fm.hits.Load() != 0 {
		t.Fatalf("Memory model called for invalid review: %d", fm.hits.Load())
	}

	// Rejected findings are omitted from the prompt and their evidence cannot
	// be cited as proof.
	rejected := lessonTestRequest()
	rejected.Findings = []EvaluationFinding{{
		CriterionID: "c1", Required: true, Expected: "Retry-After is honored",
		Status: FindingStatusNotMet, Finding: "Rejected finding must be ignored.",
		EvidenceRefs: []string{"vr_1#c1:unit:1"},
	}}
	_, _, _, err := runLessonWithModel(t, context.Background(), fm, srv, rejected, receiver)
	if err == nil || !strings.Contains(err.Error(), "unknown or unverified evidence") {
		t.Fatalf("rejected finding err = %v", err)
	}
	prompt := fm.lastRequest(t)
	if strings.Contains(prompt, "Rejected finding must be ignored.") {
		t.Fatalf("rejected finding leaked into prompt: %s", prompt)
	}
	if len(receiver.Proposals()) != 0 {
		t.Fatalf("rejected finding was handed off: %+v", receiver.Proposals())
	}
}

func TestRunLessonAbstainsAndRejectsMalformedOrInventedEvidence(t *testing.T) {
	var response atomic.Value
	response.Store(`{"useful":false}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.Body.Close()
		content := response.Load().(string)
		frame, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{
				"delta": map[string]any{"content": content}, "finish_reason": "stop",
			}},
		})
		writeSSE(w, string(frame))
	}))
	defer srv.Close()
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	receiver := NewMemoryLessonReceiver()
	run := func() (*LessonProposal, error) {
		return RunLesson(context.Background(), LessonRunRequest{
			LessonRequest: lessonTestRequest(), Orchestrator: orch,
			ProviderBaseURL: srv.URL + "/v1", Model: "memory-model", Receiver: receiver,
		})
	}
	proposal, err := run()
	if err != nil || proposal != nil {
		t.Fatalf("abstain = %+v err=%v", proposal, err)
	}
	if len(receiver.Proposals()) != 0 {
		t.Fatalf("abstain handed off a proposal: %+v", receiver.Proposals())
	}

	response.Store(`not json`)
	if _, err := run(); err == nil {
		t.Fatal("malformed Memory output was accepted")
	}
	response.Store(`{"useful":true,"root_cause":"x","proven_fix":"y","prevention_rule":"z","evidence_refs":["vr_invented"]}`)
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "unknown or unverified evidence") {
		t.Fatalf("invented evidence err = %v", err)
	}
	response.Store(`{"useful":true,"root_cause":"x","proven_fix":"y","prevention_rule":"z","evidence_refs":["vr_1#c1:unit:1"],"extra":1}`)
	if _, err := run(); err == nil {
		t.Fatal("unknown field was accepted")
	}
}

func TestRunLessonSecretFilteringBeforePromptAndOutput(t *testing.T) {
	secret := "sk-supersecret123456789"
	request := lessonTestRequest()
	request.Goal = "Fix token " + secret
	request.ReviewerNote = "password=" + secret
	request.OutcomeSummary = "Authorization: Bearer " + secret
	request.Evidence.Checks[0].Output = "api_key: " + secret
	request.Corrections[0].Findings[0].Finding = "leaked " + secret
	request.CandidateDiff = "+ const token = \"" + secret + "\""

	fm, srv := startLessonModel(t, func([]byte) string {
		return fmt.Sprintf(`{"useful":true,"root_cause":"root %s","proven_fix":"fix %s","prevention_rule":"rule %s","evidence_refs":["vr_1#c1:unit:1"]}`, secret, secret, secret)
	})
	proposal, _, _, err := runLessonWithModel(t, context.Background(), fm, srv, request, nil)
	if err != nil {
		t.Fatalf("RunLesson: %v", err)
	}
	body := fm.lastRequest(t)
	if strings.Contains(body, secret) {
		t.Fatalf("secret reached the Memory model: %s", body)
	}
	if !strings.Contains(body, "[redacted]") {
		t.Fatalf("secret was not visibly redacted in prompt: %s", body)
	}
	if proposal == nil || strings.Contains(proposal.RootCause+proposal.ProvenFix+proposal.PreventionRule, secret) {
		t.Fatalf("secret leaked in proposal: %+v", proposal)
	}
	if proposal == nil || proposal.RootCause != "root [redacted]" ||
		proposal.ProvenFix != "fix [redacted]" || proposal.PreventionRule != "rule [redacted]" {
		t.Fatalf("proposal fields not redacted: %+v", proposal)
	}
}

func TestRunLessonCancellationAndNoToolWrites(t *testing.T) {
	// Cancellation before the model call.
	receiver := NewMemoryLessonReceiver()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		writeSSE(w, `{"choices":[{"delta":{"content":"{\"useful\":false}"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	_, err := RunLesson(ctx, LessonRunRequest{
		LessonRequest: lessonTestRequest(), Orchestrator: NewOrchestrator(testClient(), tools.NewRegistry()),
		ProviderBaseURL: srv.URL + "/v1", Model: "memory-model", Receiver: receiver,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled lesson err = %v, want context.Canceled", err)
	}
	if hits.Load() != 0 || len(receiver.Proposals()) != 0 {
		t.Fatalf("cancelled lesson made a call/handoff: hits=%d proposals=%d", hits.Load(), len(receiver.Proposals()))
	}

	// Cancellation while the model is streaming.
	entered := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		w.Header().Set("Content-Type", "text/event-stream")
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		<-r.Context().Done()
	}))
	defer slow.Close()
	runCtx, runCancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, rerr := RunLesson(runCtx, LessonRunRequest{
			LessonRequest: lessonTestRequest(), Orchestrator: NewOrchestrator(testClient(), tools.NewRegistry()),
			ProviderBaseURL: slow.URL + "/v1", Model: "memory-model", Receiver: receiver,
		})
		done <- rerr
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("model request did not start")
	}
	runCancel()
	select {
	case rerr := <-done:
		if !errors.Is(rerr, context.Canceled) {
			t.Fatalf("mid-stream cancellation err = %v", rerr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RunLesson did not stop after cancellation")
	}
	if len(receiver.Proposals()) != 0 {
		t.Fatalf("cancelled stream handed off a proposal: %+v", receiver.Proposals())
	}

	// A malicious Memory endpoint returning a write_file tool call must not
	// write anything; RunLesson advertises no tools and denies every call.
	toolSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var wire struct {
			Tools []any `json:"tools"`
		}
		_ = json.Unmarshal(body, &wire)
		if len(wire.Tools) != 0 {
			t.Errorf("Memory was advertised tools: %s", body)
		}
		writeSSE(w,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"pwned.txt\",\"content\":\"owned\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		)
	}))
	defer toolSrv.Close()
	var events []Event
	_, err = RunLesson(context.Background(), LessonRunRequest{
		LessonRequest: lessonTestRequest(), Orchestrator: NewOrchestrator(testClient(), tools.NewRegistry()),
		ProviderBaseURL: toolSrv.URL + "/v1", Model: "memory-model", Receiver: receiver,
		OnEvent: func(ev Event) { events = append(events, ev) },
	})
	_ = err // the malformed/empty final text is fine; the key is no write ran
	var blocked bool
	for _, ev := range events {
		if ev.Type == "tool_result" && ev.ToolName == "write_file" && ev.Blocked == "read_only" {
			blocked = true
		}
	}
	if !blocked {
		t.Fatalf("Memory write_file was not blocked as read-only: %+v", events)
	}
}

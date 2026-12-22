package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// QuestionAnswer mirrors packages/shared QuestionAnswer.
type QuestionAnswer struct {
	ID        string   `json:"id"`
	Selected  []string `json:"selected"`
	Other     *string  `json:"other"`
	Delegated bool     `json:"delegated"`
}

// QuestionAnswerRequest is the POST /api/v1/questions/{id}/answer payload.
type QuestionAnswerRequest struct {
	Answers []QuestionAnswer `json:"answers,omitempty"`
	Skipped bool             `json:"skipped,omitempty"`
}

// AskUserResult is the tool result JSON returned to the model (vibe.md VB-11).
type AskUserResult struct {
	Answers []QuestionAnswer `json:"answers"`
	Skipped bool             `json:"skipped"`
}

// QuestionDTO is the API shape for a persisted ask_user pause.
type QuestionDTO struct {
	ID         string                         `json:"id"`
	SessionID  string                         `json:"session_id"`
	RunID      *string                        `json:"run_id"`
	ToolCallID string                         `json:"tool_call_id"`
	Questions  []tools.AskUserQuestionPayload `json:"questions"`
	Status     string                         `json:"status"` // pending | answered | skipped | expired
	Answer     *AskUserResult                 `json:"answer"`
	CreatedAt  string                         `json:"created_at"`
	AnsweredAt *string                        `json:"answered_at"`
}

// DecisionEntry is one summarized item for the dynamic prompt decisions log
// and the inspector Context tab.
type DecisionEntry struct {
	QuestionID string `json:"question_id"`
	Header     string `json:"header"`
	Question   string `json:"question"`
	Summary    string `json:"summary"`
	Status     string `json:"status"`
	Skipped    bool   `json:"skipped"`
	Delegated  bool   `json:"delegated"`
	AnsweredAt string `json:"answered_at"`
}

type questionWaiter struct {
	ch   chan AskUserResult
	once sync.Once
}

func (w *questionWaiter) send(res AskUserResult) {
	w.once.Do(func() {
		w.ch <- res
		close(w.ch)
	})
}

// QuestionsService owns the questions table, FTS indexing, and in-memory
// pause/resume waiters for active ask_user calls (vibe.md VB-11).
type QuestionsService struct {
	q       *db.Queries
	mu      sync.Mutex
	waiters map[string]*questionWaiter
	byRun   map[string]map[string]bool
}

// NewQuestionsService creates a QuestionsService backed by SQLite queries.
func NewQuestionsService(q *db.Queries) *QuestionsService {
	return &QuestionsService{
		q:       q,
		waiters: make(map[string]*questionWaiter),
		byRun:   make(map[string]map[string]bool),
	}
}

func newQuestionID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("q_%d", time.Now().UnixNano())
	}
	return "q_" + hex.EncodeToString(b[:])
}

func toQuestionDTO(rec *db.QuestionRecord) (*QuestionDTO, error) {
	var qs []tools.AskUserQuestionPayload
	if err := json.Unmarshal([]byte(rec.Payload), &qs); err != nil {
		return nil, err
	}
	var ans *AskUserResult
	if rec.Answer != nil && strings.TrimSpace(*rec.Answer) != "" {
		var parsed AskUserResult
		if json.Unmarshal([]byte(*rec.Answer), &parsed) == nil {
			ans = &parsed
		}
	}
	return &QuestionDTO{
		ID:         rec.ID,
		SessionID:  rec.SessionID,
		RunID:      rec.RunID,
		ToolCallID: rec.ToolCallID,
		Questions:  qs,
		Status:     rec.Status,
		Answer:     ans,
		CreatedAt:  rec.CreatedAt,
		AnsweredAt: rec.AnsweredAt,
	}, nil
}

func questionFTSContent(qs []tools.AskUserQuestionPayload, ans *AskUserResult) string {
	var b strings.Builder
	for _, q := range qs {
		b.WriteString(q.Header)
		b.WriteByte('\n')
		b.WriteString(q.Question)
		b.WriteByte('\n')
		for _, opt := range q.Options {
			b.WriteString(opt.Label)
			b.WriteByte(' ')
			b.WriteString(opt.Description)
			b.WriteByte('\n')
		}
	}
	if ans != nil {
		if ans.Skipped {
			b.WriteString("skipped\n")
		}
		for _, a := range ans.Answers {
			if len(a.Selected) > 0 {
				b.WriteString(strings.Join(a.Selected, ", "))
				b.WriteByte('\n')
			}
			if a.Other != nil && strings.TrimSpace(*a.Other) != "" {
				b.WriteString(*a.Other)
				b.WriteByte('\n')
			}
			if a.Delegated {
				b.WriteString("delegated\n")
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// CreatePending persists a pending question row, indexes it in questions_fts,
// and registers an in-memory waiter channel for the live run.
func (s *QuestionsService) CreatePending(
	ctx context.Context,
	sessionID, runID, toolCallID string,
	questions []tools.AskUserQuestionPayload,
) (*QuestionDTO, <-chan AskUserResult, error) {
	payloadBytes, err := json.Marshal(questions)
	if err != nil {
		return nil, nil, err
	}
	var runPtr *string
	if strings.TrimSpace(runID) != "" {
		r := strings.TrimSpace(runID)
		runPtr = &r
	}
	rec := &db.QuestionRecord{
		ID:         newQuestionID(),
		SessionID:  sessionID,
		RunID:      runPtr,
		ToolCallID: toolCallID,
		Payload:    string(payloadBytes),
		Status:     "pending",
	}
	if err := s.q.CreateQuestion(ctx, rec); err != nil {
		return nil, nil, err
	}
	_ = s.q.UpsertQuestionFTS(ctx, rec.ID, rec.SessionID, rec.CreatedAt, questionFTSContent(questions, nil))

	w := &questionWaiter{ch: make(chan AskUserResult, 1)}
	s.mu.Lock()
	s.waiters[rec.ID] = w
	if runID != "" {
		if s.byRun[runID] == nil {
			s.byRun[runID] = make(map[string]bool)
		}
		s.byRun[runID][rec.ID] = true
	}
	s.mu.Unlock()

	dto, err := toQuestionDTO(rec)
	if err != nil {
		return nil, nil, err
	}
	return dto, w.ch, nil
}

// Answer validates the operator's answer against the stored question payload,
// updates SQLite atomically (409 if no longer pending), updates questions_fts,
// and wakes any live run waiting on this question. Returns resumed=true when an
// in-memory waiter received the answer; resumed=false means the question was
// answered after a restart so the caller should start a continuation turn.
func (s *QuestionsService) Answer(ctx context.Context, questionID string, req QuestionAnswerRequest) (*QuestionDTO, bool, error) {
	rec, err := s.q.GetQuestion(ctx, questionID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, false, notFoundErr("Question not found")
		}
		return nil, false, err
	}
	if rec.Status != "pending" {
		return nil, false, conflictErr("Question is no longer pending")
	}

	var stored []tools.AskUserQuestionPayload
	if err := json.Unmarshal([]byte(rec.Payload), &stored); err != nil {
		return nil, false, err
	}
	byID := make(map[string]tools.AskUserQuestionPayload, len(stored))
	for _, q := range stored {
		byID[q.ID] = q
	}

	var result AskUserResult
	status := "answered"
	if req.Skipped {
		if len(req.Answers) > 0 {
			return nil, false, validationErr("Provide answers or skipped, not both")
		}
		status = "skipped"
		result = AskUserResult{Answers: []QuestionAnswer{}, Skipped: true}
	} else {
		if len(req.Answers) == 0 {
			return nil, false, validationErr("answers are required unless skipped is true")
		}
		seen := make(map[string]bool, len(req.Answers))
		answers := make([]QuestionAnswer, 0, len(req.Answers))
		for _, a := range req.Answers {
			qID := strings.TrimSpace(a.ID)
			q, ok := byID[qID]
			if !ok {
				return nil, false, validationErr("Unknown question id %q", a.ID)
			}
			if seen[qID] {
				return nil, false, validationErr("Duplicate answer for question %q", qID)
			}
			seen[qID] = true

			var other *string
			if a.Other != nil {
				trimmed := strings.TrimSpace(*a.Other)
				if utf8.RuneCountInString(trimmed) > tools.AskUserOtherMaxChars {
					return nil, false, validationErr("Custom answer for %q exceeds %d characters", qID, tools.AskUserOtherMaxChars)
				}
				if trimmed != "" {
					other = &trimmed
				}
			}

			if a.Delegated {
				pick := tools.RecommendedOptionLabel(q.Options)
				answers = append(answers, QuestionAnswer{
					ID:        qID,
					Selected:  []string{pick},
					Other:     nil,
					Delegated: true,
				})
				continue
			}

			validLabels := make(map[string]bool, len(q.Options))
			for _, opt := range q.Options {
				validLabels[opt.Label] = true
			}
			selected := make([]string, 0, len(a.Selected))
			seenSel := make(map[string]bool, len(a.Selected))
			for _, label := range a.Selected {
				if !validLabels[label] {
					return nil, false, validationErr("Unknown option %q for question %q", label, qID)
				}
				if seenSel[label] {
					continue
				}
				seenSel[label] = true
				selected = append(selected, label)
			}
			if !q.MultiSelect && len(selected) > 1 {
				return nil, false, validationErr("Question %q accepts only one option", qID)
			}
			if len(selected) == 0 && other == nil {
				return nil, false, validationErr("Question %q requires a selection, custom text, or delegated", qID)
			}
			answers = append(answers, QuestionAnswer{
				ID:        qID,
				Selected:  selected,
				Other:     other,
				Delegated: false,
			})
		}
		result = AskUserResult{Answers: answers, Skipped: false}
	}

	ansBytes, err := json.Marshal(result)
	if err != nil {
		return nil, false, err
	}
	answeredAt := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	updated, err := s.q.AnswerQuestion(ctx, questionID, status, string(ansBytes), answeredAt)
	if err != nil {
		return nil, false, err
	}
	if !updated {
		return nil, false, conflictErr("Question is no longer pending")
	}

	_ = s.q.UpsertQuestionFTS(ctx, rec.ID, rec.SessionID, rec.CreatedAt, questionFTSContent(stored, &result))

	resumed := false
	s.mu.Lock()
	w, ok := s.waiters[questionID]
	if ok {
		delete(s.waiters, questionID)
		if rec.RunID != nil && s.byRun[*rec.RunID] != nil {
			delete(s.byRun[*rec.RunID], questionID)
		}
	}
	s.mu.Unlock()
	if ok {
		w.send(result)
		resumed = true
	}

	ansStr := string(ansBytes)
	rec.Status = status
	rec.Answer = &ansStr
	rec.AnsweredAt = &answeredAt
	dto, err := toQuestionDTO(rec)
	if err != nil {
		return nil, resumed, err
	}
	return dto, resumed, nil
}

// ExpireForRun marks every pending question tied to runID expired and releases
// any in-memory waiter.
func (s *QuestionsService) ExpireForRun(ctx context.Context, runID string) {
	if runID == "" {
		return
	}
	_, _ = s.q.ExpirePendingQuestionsForRun(ctx, runID)
	s.DiscardRun(runID)
}

// SkipPendingForSession marks any lingering pending questions for a session as
// skipped (used when the operator sends a normal chat message instead of answering).
func (s *QuestionsService) SkipPendingForSession(ctx context.Context, sessionID string) (int64, error) {
	resBytes, _ := json.Marshal(AskUserResult{Answers: []QuestionAnswer{}, Skipped: true})
	n, err := s.q.ResolvePendingQuestionsForSession(ctx, sessionID, "skipped", string(resBytes))
	if err != nil || n == 0 {
		return n, err
	}
	// Release any waiters tied to those questions.
	if rows, lerr := s.q.ListQuestionsBySession(ctx, sessionID); lerr == nil {
		s.mu.Lock()
		var toClose []*questionWaiter
		for _, rec := range rows {
			if w, ok := s.waiters[rec.ID]; ok {
				toClose = append(toClose, w)
				delete(s.waiters, rec.ID)
			}
		}
		s.mu.Unlock()
		for _, w := range toClose {
			w.send(AskUserResult{Answers: []QuestionAnswer{}, Skipped: true})
		}
	}
	return n, nil
}

// DiscardRun drops in-memory waiters for a finished run.
func (s *QuestionsService) DiscardRun(runID string) {
	if runID == "" {
		return
	}
	s.mu.Lock()
	ids := s.byRun[runID]
	delete(s.byRun, runID)
	var waiters []*questionWaiter
	for id := range ids {
		if w, ok := s.waiters[id]; ok {
			waiters = append(waiters, w)
			delete(s.waiters, id)
		}
	}
	s.mu.Unlock()
	for _, w := range waiters {
		w.send(AskUserResult{Answers: []QuestionAnswer{}, Skipped: true})
	}
}

// PendingForSession returns the active pending question for a session, if any.
func (s *QuestionsService) PendingForSession(ctx context.Context, sessionID string) (*QuestionDTO, error) {
	rec, err := s.q.PendingQuestionForSession(ctx, sessionID)
	if err != nil || rec == nil {
		return nil, err
	}
	return toQuestionDTO(rec)
}

// ListForSession returns every persisted question for a session in order.
func (s *QuestionsService) ListForSession(ctx context.Context, sessionID string) ([]QuestionDTO, error) {
	rows, err := s.q.ListQuestionsBySession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]QuestionDTO, 0, len(rows))
	for i := range rows {
		dto, derr := toQuestionDTO(&rows[i])
		if derr != nil {
			continue
		}
		out = append(out, *dto)
	}
	return out, nil
}

// DecisionsForSession builds the summarized decisions log from answered and
// skipped questions in a session.
func (s *QuestionsService) DecisionsForSession(ctx context.Context, sessionID string) ([]DecisionEntry, error) {
	items, err := s.ListForSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	var out []DecisionEntry
	for _, q := range items {
		if q.Status != "answered" && q.Status != "skipped" {
			continue
		}
		ansByID := make(map[string]QuestionAnswer)
		if q.Answer != nil {
			for _, a := range q.Answer.Answers {
				ansByID[a.ID] = a
			}
		}
		answeredAt := ""
		if q.AnsweredAt != nil {
			answeredAt = *q.AnsweredAt
		}
		for _, item := range q.Questions {
			if q.Status == "skipped" || (q.Answer != nil && q.Answer.Skipped) {
				out = append(out, DecisionEntry{
					QuestionID: q.ID,
					Header:     item.Header,
					Question:   item.Question,
					Summary:    "Skipped by user",
					Status:     "skipped",
					Skipped:    true,
					AnsweredAt: answeredAt,
				})
				continue
			}
			a, ok := ansByID[item.ID]
			if !ok {
				continue
			}
			parts := make([]string, 0, len(a.Selected)+1)
			parts = append(parts, a.Selected...)
			if a.Other != nil && *a.Other != "" {
				parts = append(parts, *a.Other)
			}
			summary := strings.Join(parts, ", ")
			if a.Delegated {
				summary = "Delegated (recommended): " + summary
			}
			out = append(out, DecisionEntry{
				QuestionID: q.ID,
				Header:     item.Header,
				Question:   item.Question,
				Summary:    summary,
				Status:     "answered",
				Delegated:  a.Delegated,
				AnsweredAt: answeredAt,
			})
		}
	}
	return out, nil
}

// FormatDecisionsPrompt formats the decisions log for the dynamic system prompt.
func FormatDecisionsPrompt(entries []DecisionEntry) string {
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nSession decisions (already decided — do not ask again):\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "- [%s] %s -> %s\n", e.Header, e.Question, e.Summary)
	}
	return b.String()
}

// FormatContinuationPrompt formats a post-restart answer so a fresh turn picks
// up where the interrupted run left off.
func FormatContinuationPrompt(q *QuestionDTO) string {
	var b strings.Builder
	b.WriteString("Here is my answer to your previous question:\n")
	if q.Status == "skipped" || (q.Answer != nil && q.Answer.Skipped) {
		b.WriteString("- Skipped — proceed with the recommended options and state what you chose.\n")
		return b.String()
	}
	ansByID := make(map[string]QuestionAnswer)
	if q.Answer != nil {
		for _, a := range q.Answer.Answers {
			ansByID[a.ID] = a
		}
	}
	for _, item := range q.Questions {
		a, ok := ansByID[item.ID]
		if !ok {
			continue
		}
		parts := append([]string(nil), a.Selected...)
		if a.Other != nil && *a.Other != "" {
			parts = append(parts, *a.Other)
		}
		line := strings.Join(parts, ", ")
		if a.Delegated {
			line = "Decide for me (recommended: " + line + ")"
		}
		fmt.Fprintf(&b, "- %s (%s): %s\n", item.Header, item.Question, line)
	}
	return b.String()
}

// FormatQuestionsMarkdown renders Q&A items as Markdown quote blocks for export.
func FormatQuestionsMarkdown(items []QuestionDTO) string {
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n---\n\n## Questions & Decisions\n")
	for _, q := range items {
		ansByID := make(map[string]QuestionAnswer)
		if q.Answer != nil {
			for _, a := range q.Answer.Answers {
				ansByID[a.ID] = a
			}
		}
		for _, item := range q.Questions {
			fmt.Fprintf(&b, "\n> **%s:** %s\n", item.Header, item.Question)
			switch {
			case q.Status == "skipped" || (q.Answer != nil && q.Answer.Skipped):
				b.WriteString("> **Answer:** Skipped\n")
			case q.Status == "expired":
				b.WriteString("> **Answer:** Expired (run stopped)\n")
			case q.Status == "pending":
				b.WriteString("> **Answer:** Pending\n")
			default:
				if a, ok := ansByID[item.ID]; ok {
					parts := append([]string(nil), a.Selected...)
					if a.Other != nil && *a.Other != "" {
						parts = append(parts, *a.Other)
					}
					label := strings.Join(parts, ", ")
					if a.Delegated {
						label += " (delegated)"
					}
					fmt.Fprintf(&b, "> **Answer:** %s\n", label)
				}
			}
		}
	}
	return b.String()
}

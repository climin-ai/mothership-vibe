package db

import (
	"context"
	"database/sql"
	"errors"
)

// QuestionRecord mirrors a row in the questions table (migration 023_create_questions).
type QuestionRecord struct {
	ID         string
	SessionID  string
	RunID      *string
	ToolCallID string
	Payload    string
	Status     string // pending | answered | skipped | expired
	Answer     *string
	CreatedAt  string
	AnsweredAt *string
}

const questionCols = `id, session_id, run_id, tool_call_id, payload, status, answer, created_at, answered_at`

func scanQuestion(row interface{ Scan(...any) error }) (*QuestionRecord, error) {
	var rec QuestionRecord
	var runID, answer, answeredAt sql.NullString
	if err := row.Scan(
		&rec.ID, &rec.SessionID, &runID, &rec.ToolCallID,
		&rec.Payload, &rec.Status, &answer, &rec.CreatedAt, &answeredAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	rec.RunID = fromNullString(runID)
	rec.Answer = fromNullString(answer)
	rec.AnsweredAt = fromNullString(answeredAt)
	return &rec, nil
}

// CreateQuestion inserts a new pending question row.
func (q *Queries) CreateQuestion(ctx context.Context, rec *QuestionRecord) error {
	now := nowUTC()
	if rec.CreatedAt == "" {
		rec.CreatedAt = now
	}
	if rec.Status == "" {
		rec.Status = "pending"
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO questions (id, session_id, run_id, tool_call_id, payload, status, answer, created_at, answered_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.SessionID, nullString(rec.RunID), rec.ToolCallID, rec.Payload, rec.Status,
		nullString(rec.Answer), rec.CreatedAt, nullString(rec.AnsweredAt),
	)
	return err
}

// GetQuestion fetches a question row by ID.
func (q *Queries) GetQuestion(ctx context.Context, id string) (*QuestionRecord, error) {
	row := q.db.QueryRowContext(ctx, `SELECT `+questionCols+` FROM questions WHERE id = ?`, id)
	return scanQuestion(row)
}

// ListQuestionsBySession returns all questions for a session in chronological order.
func (q *Queries) ListQuestionsBySession(ctx context.Context, sessionID string) ([]QuestionRecord, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT `+questionCols+` FROM questions WHERE session_id = ? ORDER BY created_at ASC, id ASC`,
		sessionID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QuestionRecord
	for rows.Next() {
		rec, serr := scanQuestion(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *rec)
	}
	return out, rows.Err()
}

// PendingQuestionForSession returns the newest pending question for a session, or nil.
func (q *Queries) PendingQuestionForSession(ctx context.Context, sessionID string) (*QuestionRecord, error) {
	row := q.db.QueryRowContext(ctx,
		`SELECT `+questionCols+` FROM questions WHERE session_id = ? AND status = 'pending' ORDER BY created_at DESC, id DESC LIMIT 1`,
		sessionID,
	)
	rec, err := scanQuestion(row)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return rec, err
}

// AnswerQuestion transitions a pending question to answered/skipped atomically.
// Returns (true, nil) if this call transitioned the row, (false, nil) if it was
// no longer pending (already answered, skipped, or expired).
func (q *Queries) AnswerQuestion(ctx context.Context, id, status, answerJSON, answeredAt string) (bool, error) {
	if answeredAt == "" {
		answeredAt = nowUTC()
	}
	res, err := q.db.ExecContext(ctx, `
		UPDATE questions SET status = ?, answer = ?, answered_at = ?
		WHERE id = ? AND status = 'pending'`,
		status, answerJSON, answeredAt, id,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// ExpirePendingQuestionsForRun marks any pending questions belonging to runID expired.
func (q *Queries) ExpirePendingQuestionsForRun(ctx context.Context, runID string) (int64, error) {
	res, err := q.db.ExecContext(ctx, `
		UPDATE questions SET status = 'expired', answered_at = ?
		WHERE run_id = ? AND status = 'pending'`,
		nowUTC(), runID,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ExpirePendingQuestionsForSession marks any pending questions for a session expired or skipped.
func (q *Queries) ResolvePendingQuestionsForSession(ctx context.Context, sessionID, status, answerJSON string) (int64, error) {
	res, err := q.db.ExecContext(ctx, `
		UPDATE questions SET status = ?, answer = ?, answered_at = ?
		WHERE session_id = ? AND status = 'pending'`,
		status, nullString(&answerJSON), nowUTC(), sessionID,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// UpdateRunStatus updates runs.status (e.g. running <-> waiting_user).
func (q *Queries) UpdateRunStatus(ctx context.Context, runID, status string) error {
	_, err := q.db.ExecContext(ctx, `
		UPDATE runs SET status = ?, updated_at = ? WHERE id = ?`,
		status, nowUTC(), runID,
	)
	return err
}

// UpsertQuestionFTS replaces the FTS5 entry for a question row so both the
// question text and the user's answer are searchable.
func (q *Queries) UpsertQuestionFTS(ctx context.Context, questionID, sessionID, createdAt, content string) error {
	if _, err := q.db.ExecContext(ctx, `DELETE FROM questions_fts WHERE question_id = ?`, questionID); err != nil {
		return err
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO questions_fts (content, question_id, session_id, created_at)
		VALUES (?, ?, ?, ?)`,
		content, questionID, sessionID, createdAt,
	)
	return err
}

// SearchQuestionsFTS returns FTS5 matches from questions_fts shaped like
// MessageSearchHit so session and global search include Q&A rows.
func (q *Queries) SearchQuestionsFTS(ctx context.Context, match string, filter SearchMessagesFilter, limit int) ([]MessageSearchHit, error) {
	if limit <= 0 {
		limit = 20
	}
	query := `SELECT qf.question_id, qf.session_id, qf.created_at, s.title,
		snippet(questions_fts, 0, '[', ']', '…', 12) AS snippet,
		bm25(questions_fts) AS score
	FROM questions_fts qf
	JOIN sessions s ON s.id = qf.session_id
	WHERE questions_fts MATCH ? AND s.deleted_at IS NULL`
	args := []any{match}
	if filter.SessionID != "" {
		query += ` AND qf.session_id = ?`
		args = append(args, filter.SessionID)
	}
	if filter.WorkspaceID != "" {
		query += ` AND s.workspace_id = ?`
		args = append(args, filter.WorkspaceID)
	}
	query += ` ORDER BY score ASC, qf.question_id ASC LIMIT ?`
	args = append(args, limit)
	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []MessageSearchHit
	for rows.Next() {
		var h MessageSearchHit
		if err := rows.Scan(&h.MessageID, &h.SessionID, &h.CreatedAt, &h.SessionTitle, &h.Snippet, &h.score); err != nil {
			return nil, err
		}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

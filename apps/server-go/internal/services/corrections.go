package services

import (
	"context"
	"errors"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// CorrectionStore adapts db.Queries run-correction persistence to the agent
// CorrectionStore interface (Phase 9 MR-14). The parent run row stores the
// single shared budget so remaining attempts survive restarts.
type CorrectionStore struct {
	q *db.Queries
}

// NewCorrectionStore wires the database-backed correction state store.
func NewCorrectionStore(q *db.Queries) *CorrectionStore {
	return &CorrectionStore{q: q}
}

func correctionStateFromDB(st *db.RunCorrectionState) *agent.CorrectionState {
	if st == nil {
		return nil
	}
	return &agent.CorrectionState{
		ParentRunID: st.ParentRunID, Limit: st.Limit, Used: st.Used, Remaining: st.Remaining,
		InFlight: st.InFlight, LastCandidateDigest: st.LastCandidateDigest,
		LastFindingSignature: st.LastFindingSignature, Verdict: st.Verdict,
		StopReason: st.StopReason, UpdatedAt: st.UpdatedAt,
	}
}

func correctionStateToDB(st *agent.CorrectionState) *db.RunCorrectionState {
	if st == nil {
		return nil
	}
	return &db.RunCorrectionState{
		ParentRunID: st.ParentRunID, Limit: st.Limit, Used: st.Used, Remaining: st.Remaining,
		InFlight: st.InFlight, LastCandidateDigest: st.LastCandidateDigest,
		LastFindingSignature: st.LastFindingSignature, Verdict: st.Verdict,
		StopReason: st.StopReason, UpdatedAt: st.UpdatedAt,
	}
}

func (s *CorrectionStore) EnsureCorrectionState(ctx context.Context, parentRunID string, limit int) (*agent.CorrectionState, error) {
	if s == nil || s.q == nil {
		return nil, errors.New("correction store is not configured")
	}
	st, err := s.q.EnsureRunCorrectionState(ctx, parentRunID, limit)
	if err != nil {
		return nil, err
	}
	return correctionStateFromDB(st), nil
}

func (s *CorrectionStore) GetCorrectionState(ctx context.Context, parentRunID string) (*agent.CorrectionState, error) {
	if s == nil || s.q == nil {
		return nil, errors.New("correction store is not configured")
	}
	st, err := s.q.GetRunCorrectionState(ctx, parentRunID)
	if err != nil {
		return nil, err
	}
	return correctionStateFromDB(st), nil
}

func (s *CorrectionStore) ReserveCorrectionRound(ctx context.Context, parentRunID, candidateDigest, findingSignature string) (*agent.CorrectionState, bool, error) {
	if s == nil || s.q == nil {
		return nil, false, errors.New("correction store is not configured")
	}
	st, ok, err := s.q.ReserveRunCorrection(ctx, parentRunID, candidateDigest, findingSignature)
	if err != nil {
		return nil, false, err
	}
	return correctionStateFromDB(st), ok, nil
}

func (s *CorrectionStore) UpdateCorrectionState(ctx context.Context, state *agent.CorrectionState) error {
	if s == nil || s.q == nil {
		return errors.New("correction store is not configured")
	}
	if err := s.q.UpdateRunCorrectionState(ctx, correctionStateToDB(state)); err != nil {
		return err
	}
	return nil
}

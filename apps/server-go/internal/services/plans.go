package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// PlanStep is one step of a structured plan (vibe.md VB-2) — the validated
// agent.PlanStepJSON.
type PlanStep = agent.PlanStepJSON

// PlanJSON is the validated plan block wire shape.
type PlanJSON = agent.PlanJSON

// PlanDTO is the public plan shape (docs/API.md §6.20).
type PlanDTO struct {
	ID          string     `json:"id"`
	SessionID   string     `json:"session_id"`
	Version     int        `json:"version"`
	Status      string     `json:"status"`
	Goal        string     `json:"goal"`
	Steps       []PlanStep `json:"steps"`
	Assumptions []string   `json:"assumptions,omitempty"`
	Questions   []string   `json:"questions,omitempty"`
	DoneSteps   []string   `json:"done_steps"`
	CreatedAt   string     `json:"created_at"`
	UpdatedAt   string     `json:"updated_at"`
}

// PlansService owns the plans table: proposals come from validated plan
// blocks the turn route parsed; approval stamps the session's
// plan_approved_at (the VB-0 build gate) and switches the mode to build.
type PlansService struct {
	snapshots  *SnapshotService
	progressMu sync.Mutex
	q          *db.Queries
	sessions   *SessionService
}

// NewPlansService builds the service over the shared queries; sessionService
// performs the approve-time session updates.
func NewPlansService(q *db.Queries, sessions *SessionService) *PlansService {
	return &PlansService{q: q, sessions: sessions}
}
func (s *PlansService) SetSnapshots(snapshots *SnapshotService) {
	s.snapshots = snapshots
}

// Propose stores a validated plan block (the turn route has already run it
// through agent.ValidatePlanJSON; re-validated here — Go decides) as the
// session's newest proposed plan.
func (s *PlansService) Propose(ctx context.Context, sessionID string, plan *agent.PlanJSON) (*PlanDTO, error) {
	if err := agent.ValidatePlanJSON(plan); err != nil {
		return nil, validationErr("plan block invalid: %s", err.Reason)
	}
	blob, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	record := &db.PlanRecord{ID: newID("plan"), SessionID: sessionID, PlanJSON: string(blob)}
	if err := s.q.CreatePlan(ctx, record); err != nil {
		return nil, err
	}
	return planDTO(record), nil
}

// Approve marks a plan approved, stamps the session's plan_approved_at (the
// VB-0 build gate) and switches the session to build mode.
func (s *PlansService) Approve(ctx context.Context, sessionID, planID string) (*PlanDTO, *SessionDTO, error) {
	record, err := s.q.GetPlan(ctx, planID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, nil, notFoundErr("Plan not found")
		}
		return nil, nil, err
	}
	if record.SessionID != sessionID {
		return nil, nil, validationErr("Plan belongs to a different session")
	}
	if record.Status == "approved" {
		return planDTO(record), nil, nil
	}
	if record.Status != "proposed" {
		return nil, nil, conflictErr("Plan was already %s", record.Status)
	}
	if err := s.q.UpdatePlanStatus(ctx, planID, "approved"); err != nil {
		return nil, nil, err
	}
	// The session-wide gate + mode switch (vibe.md VB-2 step 4). Go decides —
	// the UI only calls this route.
	sess, sessErr := s.sessions.ApprovePlan(ctx, sessionID)
	if sessErr != nil {
		return nil, nil, sessErr
	}
	if _, err := s.sessions.SetMode(ctx, sessionID, "build"); err != nil {
		return nil, nil, err
	}
	record.Status = "approved"
	sess, sessErr = s.sessions.Get(ctx, sessionID)
	if sessErr != nil {
		return nil, nil, sessErr
	}
	return planDTO(record), sess, nil
}

// Reject marks a plan rejected — nothing on disk ever changed (plan mode is
// read-only), this only closes the proposal.
func (s *PlansService) Reject(ctx context.Context, sessionID, planID string) (*PlanDTO, error) {
	record, err := s.q.GetPlan(ctx, planID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Plan not found")
		}
		return nil, err
	}
	if record.SessionID != sessionID {
		return nil, validationErr("Plan belongs to a different session")
	}
	if err := s.q.UpdatePlanStatus(ctx, planID, "rejected"); err != nil {
		return nil, err
	}
	record.Status = "rejected"
	return planDTO(record), nil
}

// Progress stores the done step ids of an approved plan (step checkboxes).
func (s *PlansService) Progress(ctx context.Context, sessionID, planID string, done []string) (*PlanDTO, error) {
	s.progressMu.Lock()
	defer s.progressMu.Unlock()
	record, err := s.q.GetPlan(ctx, planID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Plan not found")
		}
		return nil, err
	}
	if record.SessionID != sessionID {
		return nil, validationErr("Plan belongs to a different session")
	}
	if record.Status != "approved" {
		return nil, conflictErr("Only an approved plan tracks progress")
	}
	var block agent.PlanJSON
	if err := json.Unmarshal([]byte(record.PlanJSON), &block); err != nil {
		return nil, validationErr("Plan is corrupt")
	}
	known := map[string]bool{}
	for _, step := range block.Steps {
		known[step.ID] = true
	}
	newlyDone := make(map[string]bool)
	filtered := make([]string, 0, len(done))
	for _, id := range done {
		if known[id] && !newlyDone[id] {
			filtered = append(filtered, id)
			newlyDone[id] = true
		}
	}
	if s.snapshots != nil {
		var previous []string
		if err := json.Unmarshal([]byte(record.DoneSteps), &previous); err != nil {
			return nil, err
		}
		for _, id := range previous {
			delete(newlyDone, id)
		}
		for _, step := range block.Steps {
			if newlyDone[step.ID] {
				if _, err := s.snapshots.SaveCheckpoint(ctx, sessionID, "After "+step.Title, "plan_step"); err != nil {
					return nil, err
				}
			}
		}
	}
	blob, err := json.Marshal(filtered)
	if err != nil {
		return nil, err
	}
	if err := s.q.UpdatePlanProgress(ctx, planID, string(blob)); err != nil {
		return nil, err
	}
	record.DoneSteps = string(blob)
	return planDTO(record), nil
}

// Latest returns the session's newest plan, or nil when none exists (the
// response carries null — never a fake plan).
func (s *PlansService) Latest(ctx context.Context, sessionID string) (*PlanDTO, error) {
	record, err := s.q.LatestPlan(ctx, sessionID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return planDTO(record), nil
}

// ApprovedPlan returns the session's newest approved plan, or nil.
func (s *PlansService) ApprovedPlan(ctx context.Context, sessionID string) (*db.PlanRecord, error) {
	latest, err := s.q.LatestPlan(ctx, sessionID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if latest.Status != "approved" {
		return nil, nil
	}
	return latest, nil
}

// InjectApprovedPrompt renders the approved plan for the dynamic prompt with
// step progress (vibe.md VB-2 step 5): the build loop sees the goal, the
// steps and which are already done.
func (s *PlansService) InjectApprovedPrompt(record *db.PlanRecord) string {
	if record == nil {
		return ""
	}
	var block agent.PlanJSON
	if err := json.Unmarshal([]byte(record.PlanJSON), &block); err != nil {
		return ""
	}
	var done map[string]bool
	if err := json.Unmarshal([]byte(record.DoneSteps), &done); err != nil {
		done = map[string]bool{}
	}
	if len(done) == 0 && record.DoneSteps != "" {
		_ = json.Unmarshal([]byte(record.DoneSteps), &done)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nApproved plan (goal): %s\n", block.Goal)
	for _, step := range block.Steps {
		mark := "[ ]"
		if done[step.ID] {
			mark = "[x]"
		}
		fmt.Fprintf(&b, "%s %s: %s\n", mark, step.ID, step.Title)
	}
	b.WriteString("Follow the plan step by step; keep each change scoped to its step.\n")
	return b.String()
}

func planDTO(record *db.PlanRecord) *PlanDTO {
	var block agent.PlanJSON
	_ = json.Unmarshal([]byte(record.PlanJSON), &block)
	var done []string
	_ = json.Unmarshal([]byte(record.DoneSteps), &done)
	return &PlanDTO{
		ID:          record.ID,
		SessionID:   record.SessionID,
		Version:     record.Version,
		Status:      record.Status,
		Goal:        block.Goal,
		Steps:       block.Steps,
		Assumptions: block.Assumptions,
		Questions:   block.Questions,
		DoneSteps:   done,
		CreatedAt:   record.CreatedAt,
		UpdatedAt:   record.UpdatedAt,
	}
}

// EditSteps saves an edited step list as a NEW version of the plan (vibe.md
// VB-2 step 6: "Edits are saved with the plan version") — the original
// proposal's history stays intact. The new version is `proposed` again, so
// approval happens on the edited plan.
func (s *PlansService) EditSteps(ctx context.Context, sessionID, planID string, steps []agent.PlanStepJSON, assumptions, questions []string) (*PlanDTO, error) {
	record, err := s.q.GetPlan(ctx, planID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Plan not found")
		}
		return nil, err
	}
	if record.SessionID != sessionID {
		return nil, validationErr("Plan belongs to a different session")
	}
	var previous agent.PlanJSON
	if err := json.Unmarshal([]byte(record.PlanJSON), &previous); err != nil {
		return nil, validationErr("Plan is corrupt")
	}
	edited := agent.PlanJSON{
		Goal:        previous.Goal,
		Steps:       steps,
		Assumptions: assumptions,
		Questions:   questions,
	}
	if err := agent.ValidatePlanJSON(&edited); err != nil {
		return nil, validationErr("plan block invalid: %s", err.Reason)
	}
	blob, err := json.Marshal(edited)
	if err != nil {
		return nil, err
	}
	newRecord := &db.PlanRecord{ID: newID("plan"), SessionID: sessionID, PlanJSON: string(blob)}
	if err := s.q.CreatePlan(ctx, newRecord); err != nil {
		return nil, err
	}
	return planDTO(newRecord), nil
}

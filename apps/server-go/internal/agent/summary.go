package agent

import (
	"encoding/json"
	"fmt"
	"strings"
)

// VibeSummary is the plain end-of-turn summary lifted from the model's
// "--- summary ---" block (vibe.md VB-1). It travels to the UI as a
// data-summary chunk and a persisted data-summary part.
type VibeSummary struct {
	Changed string `json:"changed"`
	Why     string `json:"why"`
	Check   string `json:"check"`
}

// SummaryMarker is the fixed line the Vibe prompt asks the model to end with.
const SummaryMarker = "--- summary ---"

// SplitVibeSummary lifts the trailing summary block out of the final
// assistant text. It returns the text without the block and the parsed
// summary; a missing or incomplete block returns the text unchanged with a
// nil summary (the normal message stands — graceful fallback).
func SplitVibeSummary(text string) (string, *VibeSummary) {
	marker := strings.LastIndex(text, SummaryMarker)
	if marker < 0 {
		return text, nil
	}
	head := strings.TrimRight(text[:marker], "\n ")
	body := text[marker+len(SummaryMarker):]
	summary := VibeSummary{}
	found := 0
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "changed":
			summary.Changed, found = strings.TrimSpace(value), found+1
		case "why":
			summary.Why, found = strings.TrimSpace(value), found+1
		case "check":
			summary.Check, found = strings.TrimSpace(value), found+1
		}
	}
	if found == 0 {
		return text, nil
	}
	return head, &summary
}

// PlanMarker is the fixed line the Vibe Plan-mode prompt asks the model to
// end with, followed by the plan's JSON (VB-2).
const PlanMarker = "--- plan ---"

// PlanBlockParseError explains why a plan block did not validate (VB-2: the
// model gets exactly one retry with this reason).
type PlanBlockParseError struct {
	Reason string
}

func (e *PlanBlockParseError) Error() string { return e.Reason }

// SplitPlanBlock lifts the trailing "--- plan ---" JSON block out of the
// final assistant text and validates it (goal + ≥1 step with id and title,
// risk low|medium|high). Returns the text without the block and the parsed
// plan; a missing marker returns (text, nil, nil); an invalid block returns
// (text unchanged, nil, the reason).
func SplitPlanBlock(text string) (string, *PlanJSON, *PlanBlockParseError) {
	marker := strings.LastIndex(text, PlanMarker)
	if marker < 0 {
		return text, nil, nil
	}
	head := strings.TrimRight(text[:marker], "\n ")
	raw := strings.TrimSpace(text[marker+len(PlanMarker):])
	raw = strings.Trim(raw, "` \n\t")
	// The model may fence it as json — strip a fence line.
	raw = strings.TrimPrefix(raw, "json\n")
	var plan PlanJSON
	if err := json.Unmarshal([]byte(raw), &plan); err != nil {
		return text, nil, &PlanBlockParseError{Reason: "the plan block is not valid JSON: " + err.Error()}
	}
	if err := ValidatePlanJSON(&plan); err != nil {
		return text, nil, err
	}
	return head, &plan, nil
}

// PlanJSON is the decoded wire shape of the plan block.
type PlanJSON struct {
	Goal        string         `json:"goal"`
	Steps       []PlanStepJSON `json:"steps"`
	Assumptions []string       `json:"assumptions,omitempty"`
	Questions   []string       `json:"questions,omitempty"`
}

// PlanStepJSON is one step of the plan block.
type PlanStepJSON struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Detail string   `json:"detail,omitempty"`
	Files  []string `json:"files,omitempty"`
	Risk   string   `json:"risk,omitempty"`
}

// ValidatePlanJSON enforces the VB-2 shape: a goal and at least one step
// with an id and a title; step risks, when set, are low | medium | high.
func ValidatePlanJSON(plan *PlanJSON) *PlanBlockParseError {
	if strings.TrimSpace(plan.Goal) == "" {
		return &PlanBlockParseError{Reason: "goal is required"}
	}
	if len(plan.Steps) == 0 {
		return &PlanBlockParseError{Reason: "at least one step is required"}
	}
	seen := map[string]bool{}
	for i, step := range plan.Steps {
		if strings.TrimSpace(step.ID) == "" || strings.TrimSpace(step.Title) == "" {
			return &PlanBlockParseError{Reason: fmt.Sprintf("steps[%d] needs an id and a title", i)}
		}
		if seen[step.ID] {
			return &PlanBlockParseError{Reason: fmt.Sprintf("steps[%d] repeats id %s", i, step.ID)}
		}
		seen[step.ID] = true
		if step.Risk != "" && step.Risk != "low" && step.Risk != "medium" && step.Risk != "high" {
			return &PlanBlockParseError{Reason: fmt.Sprintf("steps[%d].risk must be low, medium or high", i)}
		}
	}
	return nil
}

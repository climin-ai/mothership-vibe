package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ask_user limits (mirrors packages/shared/src/tools.schema.ts, vibe.md VB-11).
const (
	AskUserMaxQuestions   = 4
	AskUserMinOptions     = 2
	AskUserMaxOptions     = 4
	AskUserHeaderMaxChars = 12
	AskUserLabelMaxChars  = 120
	AskUserDescMaxChars   = 400
	AskUserTextMaxChars   = 1000
	AskUserOtherMaxChars  = 2000
	DefaultQuestionCap    = 5
)

// AskUserOptionPayload is one choice in an ask_user question (API/DB snake_case).
type AskUserOptionPayload struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

// AskUserQuestionPayload is one validated question stored in SQLite and emitted
// over SSE in data-question (uses snake_case multi_select per docs/API.md).
type AskUserQuestionPayload struct {
	ID          string                 `json:"id"`
	Header      string                 `json:"header"`
	Question    string                 `json:"question"`
	Options     []AskUserOptionPayload `json:"options"`
	MultiSelect bool                   `json:"multi_select"`
}

type askUserRawArgs struct {
	Questions []askUserRawQuestion `json:"questions"`
}

type askUserRawQuestion struct {
	ID          string                 `json:"id"`
	Header      string                 `json:"header"`
	Question    string                 `json:"question"`
	Options     []AskUserOptionPayload `json:"options"`
	MultiSelect bool                   `json:"multiSelect"`
}

// ValidateAskUserArgs strictly validates the model's ask_user JSON arguments
// and converts them to the stored/SSE payload shape.
func ValidateAskUserArgs(raw json.RawMessage) ([]AskUserQuestionPayload, error) {
	var args askUserRawArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if len(args.Questions) < 1 || len(args.Questions) > AskUserMaxQuestions {
		return nil, fmt.Errorf("invalid arguments: questions must contain 1 to %d items", AskUserMaxQuestions)
	}
	seenIDs := make(map[string]bool, len(args.Questions))
	out := make([]AskUserQuestionPayload, 0, len(args.Questions))
	for i, q := range args.Questions {
		id := strings.TrimSpace(q.ID)
		if id == "" || utf8.RuneCountInString(id) > 64 {
			return nil, fmt.Errorf("invalid arguments: questions[%d].id must be 1–64 characters", i)
		}
		if seenIDs[id] {
			return nil, fmt.Errorf("invalid arguments: duplicate question id %q", id)
		}
		seenIDs[id] = true

		header := strings.TrimSpace(q.Header)
		if header == "" || utf8.RuneCountInString(header) > AskUserHeaderMaxChars {
			return nil, fmt.Errorf("invalid arguments: questions[%d].header must be 1–%d characters", i, AskUserHeaderMaxChars)
		}
		text := strings.TrimSpace(q.Question)
		if text == "" || utf8.RuneCountInString(text) > AskUserTextMaxChars {
			return nil, fmt.Errorf("invalid arguments: questions[%d].question must be 1–%d characters", i, AskUserTextMaxChars)
		}
		if len(q.Options) < AskUserMinOptions || len(q.Options) > AskUserMaxOptions {
			return nil, fmt.Errorf("invalid arguments: questions[%d].options must contain %d to %d items", i, AskUserMinOptions, AskUserMaxOptions)
		}

		seenLabels := make(map[string]bool, len(q.Options))
		opts := make([]AskUserOptionPayload, 0, len(q.Options))
		for j, opt := range q.Options {
			label := strings.TrimSpace(opt.Label)
			desc := strings.TrimSpace(opt.Description)
			if label == "" || utf8.RuneCountInString(label) > AskUserLabelMaxChars {
				return nil, fmt.Errorf("invalid arguments: questions[%d].options[%d].label must be 1–%d characters", i, j, AskUserLabelMaxChars)
			}
			if desc == "" || utf8.RuneCountInString(desc) > AskUserDescMaxChars {
				return nil, fmt.Errorf("invalid arguments: questions[%d].options[%d].description must be 1–%d characters", i, j, AskUserDescMaxChars)
			}
			if seenLabels[label] {
				return nil, fmt.Errorf("invalid arguments: questions[%d] has duplicate option label %q", i, label)
			}
			seenLabels[label] = true
			opts = append(opts, AskUserOptionPayload{Label: label, Description: desc})
		}

		out = append(out, AskUserQuestionPayload{
			ID:          id,
			Header:      header,
			Question:    text,
			Options:     opts,
			MultiSelect: q.MultiSelect,
		})
	}
	return out, nil
}

// RecommendedOptionLabel returns the label marked "(Recommended)" (case-insensitive)
// or falls back to the first option's label.
func RecommendedOptionLabel(options []AskUserOptionPayload) string {
	for _, opt := range options {
		if strings.Contains(strings.ToLower(opt.Label), "(recommended)") {
			return opt.Label
		}
	}
	if len(options) > 0 {
		return options[0].Label
	}
	return ""
}

type askUserTool struct{}

func (t *askUserTool) Name() string { return "ask_user" }

// Execute validates the arguments. Normal execution is intercepted by the
// orchestrator's OnAskUser hook so the run pauses for the user's answer.
func (t *askUserTool) Execute(_ context.Context, _ string, rawArgs json.RawMessage) ToolResult {
	if _, err := ValidateAskUserArgs(rawArgs); err != nil {
		return errorResult(err.Error())
	}
	return errorResult("ask_user is unavailable in this execution context")
}

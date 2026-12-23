package services

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// plainShipCopy derives the friendly Save-and-share copy from the latest
// plain-language Vibe summary (VB-1): title from "changed", body from
// changed/why/check. It falls back to the workspace name when no summary is
// available. Never returns a secret.
func (s *PRService) plainShipCopy(ctx context.Context, workspaceID string, sessionID *string, workspaceName string) (title, body, commit string) {
	var summary *agent.VibeSummary
	if sessionID != nil && strings.TrimSpace(*sessionID) != "" {
		summary = latestVibeSummary(ctx, s.q, *sessionID)
	}
	if summary == nil {
		if items, _, err := s.q.ListSessions(ctx, db.ListParams{Limit: 5}, db.SessionFilter{WorkspaceID: workspaceID}); err == nil {
			for i := range items {
				if found := latestVibeSummary(ctx, s.q, items[i].ID); found != nil {
					summary = found
					break
				}
			}
		}
	}
	return buildPlainShipCopy(summary, workspaceName)
}

func latestVibeSummary(ctx context.Context, q *db.Queries, sessionID string) *agent.VibeSummary {
	var messages []db.Message
	cursor := ""
	for pages := 0; pages < 50; pages++ {
		items, next, err := q.ListMessages(ctx, sessionID, db.ListParams{Limit: 200, Cursor: cursor})
		if err != nil {
			return nil
		}
		messages = append(messages, items...)
		if next == nil || *next == "" || len(messages) >= 5000 {
			break
		}
		cursor = *next
	}
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		if msg.Role != "assistant" {
			continue
		}
		if msg.PartsJSON != nil && strings.TrimSpace(*msg.PartsJSON) != "" {
			var parts []struct {
				Type string          `json:"type"`
				Data json.RawMessage `json:"data"`
			}
			if json.Unmarshal([]byte(*msg.PartsJSON), &parts) == nil {
				for j := len(parts) - 1; j >= 0; j-- {
					if parts[j].Type != "data-summary" || len(parts[j].Data) == 0 {
						continue
					}
					var summary agent.VibeSummary
					if json.Unmarshal(parts[j].Data, &summary) == nil && hasSummaryContent(&summary) {
						return &summary
					}
				}
			}
		}
		if strings.Contains(msg.Content, agent.SummaryMarker) {
			if _, summary := agent.SplitVibeSummary(msg.Content); summary != nil && hasSummaryContent(summary) {
				return summary
			}
		}
	}
	return nil
}

func hasSummaryContent(s *agent.VibeSummary) bool {
	if s == nil {
		return false
	}
	return strings.TrimSpace(s.Changed) != "" || strings.TrimSpace(s.Why) != "" || strings.TrimSpace(s.Check) != ""
}

func buildPlainShipCopy(summary *agent.VibeSummary, workspaceName string) (title, body, commit string) {
	clean := func(value string) string {
		return strings.Join(strings.Fields(value), " ")
	}
	var changed, why, check string
	if summary != nil {
		changed, why, check = clean(summary.Changed), clean(summary.Why), clean(summary.Check)
	}
	if changed == "" && why == "" && check == "" {
		// No VB-1 summary: keep the historic generic fallback in PRService.
		return "", "", ""
	}
	title = changed
	if title == "" {
		if name := clean(workspaceName); name != "" {
			title = "Save progress in " + name
		} else {
			title = "Save progress"
		}
	}
	title = truncateRunes(title, 72)

	var bodyParts []string
	if changed != "" {
		bodyParts = append(bodyParts, changed)
	}
	if why != "" {
		bodyParts = append(bodyParts, "Why: "+why)
	}
	if check != "" {
		bodyParts = append(bodyParts, "Check: "+check)
	}
	body = strings.Join(bodyParts, "\n")
	if body == "" {
		body = title
	}

	commit = title
	var extra []string
	if why != "" {
		extra = append(extra, why)
	}
	if check != "" {
		extra = append(extra, "Check: "+check)
	}
	if len(extra) > 0 {
		commit = title + "\n\n" + strings.Join(extra, "\n")
	}
	return title, body, commit
}

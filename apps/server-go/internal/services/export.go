package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// SessionExport is a rendered transcript ready to download
// (GET /sessions/{id}/export, docs/API.md §6.9).
type SessionExport struct {
	ContentType string
	Filename    string
	Body        []byte
}

var exportEffortLabels = map[string]string{
	"default": "Default",
	"minimal": "Minimal",
	"low":     "Low",
	"medium":  "Medium",
	"high":    "High",
	"max":     "Max",
}

type exportPart struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	State string          `json:"state"`
	Input json.RawMessage `json:"input"`
}

type exportMessageJSON struct {
	ID        string          `json:"id"`
	Role      string          `json:"role"`
	Content   string          `json:"content"`
	Parts     json.RawMessage `json:"parts"`
	RunID     *string         `json:"run_id"`
	CreatedAt string          `json:"created_at"`
}

type exportDocumentJSON struct {
	Format     string              `json:"format"`
	ExportedAt string              `json:"exported_at"`
	Session    SessionDTO          `json:"session"`
	Messages   []exportMessageJSON `json:"messages"`
	Questions  []QuestionDTO       `json:"questions,omitempty"`
}

// Export renders a session transcript as Markdown (format "md", the default)
// or JSON. The Markdown mirrors the web client's transcript export: title,
// mode, provider/model/reasoning, workspace (Code Mode), export timestamp,
// then each user/assistant message with reasoning in a collapsible block and
// a one-line tool-activity note.
func (s *SessionService) Export(ctx context.Context, sessionID, format string) (*SessionExport, error) {
	sess, err := s.q.GetSession(ctx, sessionID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Session not found")
		}
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "md", "markdown":
		format = "md"
	case "json":
	default:
		return nil, validationErr("format must be md or json")
	}

	// Collect the whole transcript in chronological order.
	var messages []db.Message
	cursor := ""
	for {
		items, next, lerr := s.q.ListMessages(ctx, sessionID, db.ListParams{Limit: 200, Cursor: cursor})
		if lerr != nil {
			if errors.Is(lerr, db.ErrInvalidCursor) {
				return nil, validationErr("Invalid cursor")
			}
			return nil, lerr
		}
		messages = append(messages, items...)
		if next == nil || *next == "" || len(messages) >= 10000 {
			break
		}
		cursor = *next
	}

	exportedAt := time.Now().UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
	providerName := ""
	if sess.ProviderID != nil {
		if p, perr := s.q.GetProvider(ctx, *sess.ProviderID); perr == nil {
			providerName = p.Name
		}
	}
	workspaceName := ""
	if sess.WorkspaceID != nil {
		if w, werr := s.q.GetWorkspace(ctx, *sess.WorkspaceID); werr == nil {
			workspaceName = w.Name
		}
	}

	questions, _ := NewQuestionsService(s.q).ListForSession(ctx, sessionID)

	if format == "json" {
		doc := exportDocumentJSON{
			Format:     "mothership-vibe.transcript.v1",
			ExportedAt: exportedAt,
			Session:    toSessionDTO(sess),
			Messages:   make([]exportMessageJSON, 0, len(messages)),
			Questions:  questions,
		}
		for _, m := range messages {
			parts := json.RawMessage(nil)
			if m.PartsJSON != nil && strings.TrimSpace(*m.PartsJSON) != "" && json.Valid([]byte(*m.PartsJSON)) {
				parts = json.RawMessage(strings.TrimSpace(*m.PartsJSON))
			}
			doc.Messages = append(doc.Messages, exportMessageJSON{
				ID: m.ID, Role: m.Role, Content: m.Content, Parts: parts, RunID: m.RunID, CreatedAt: m.CreatedAt,
			})
		}
		body, merr := json.MarshalIndent(doc, "", "  ")
		if merr != nil {
			return nil, merr
		}
		return &SessionExport{
			ContentType: "application/json; charset=utf-8",
			Filename:    "session-" + sess.ID + ".json",
			Body:        append(body, '\n'),
		}, nil
	}

	md := formatSessionMarkdown(sess, messages, providerName, workspaceName, exportedAt)
	if qmd := FormatQuestionsMarkdown(questions); qmd != "" {
		md = strings.TrimRight(md, "\n") + "\n" + qmd
	}
	return &SessionExport{
		ContentType: "text/markdown; charset=utf-8",
		Filename:    "session-" + sess.ID + ".md",
		Body:        []byte(md),
	}, nil
}

func formatSessionMarkdown(sess *db.Session, messages []db.Message, providerName, workspaceName, exportedAt string) string {
	mode := "Code Mode"
	if sess.Kind == "chat" {
		mode = "Chat Mode"
	}
	title := strings.Join(strings.Fields(sess.Title), " ")
	if title == "" {
		if sess.Kind == "chat" {
			title = "Chat transcript"
		} else {
			title = "Session transcript"
		}
	}
	provider := providerName
	if provider == "" {
		provider = "Unknown provider"
	}
	effort := exportEffortLabels[sess.ReasoningEffort]
	if effort == "" {
		effort = sess.ReasoningEffort
	}

	lines := []string{
		"# " + title,
		"",
		"Mode: " + mode,
		fmt.Sprintf("Provider / Model / Reasoning level: %s / %s / %s", provider, sess.ModelID, effort),
	}
	if sess.Kind == "code" && workspaceName != "" {
		lines = append(lines, "Workspace: "+workspaceName)
	}
	lines = append(lines, "Exported: "+exportedAt, "", "---")

	for _, m := range messages {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		parts := parseExportParts(m)
		text := exportMessageText(parts, m)
		reasoning := exportMessageReasoning(parts)
		tools := exportToolNotes(parts)
		if text == "" && reasoning == "" && len(tools) == 0 {
			continue
		}
		if m.Role == "user" {
			lines = append(lines, "", "## You", "")
		} else {
			lines = append(lines, "", "## Mothership", "")
		}
		if m.Role == "assistant" && reasoning != "" {
			lines = append(lines, "<details>", "<summary>Reasoning</summary>", "",
				strings.ReplaceAll(reasoning, "</details>", "&lt;/details&gt;"), "", "</details>", "")
		}
		if text != "" {
			lines = append(lines, text)
		}
		if len(tools) > 0 {
			lines = append(lines, "", "_Tool activity: "+strings.Join(tools, "; ")+"_")
		}
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}

// parseExportParts returns the message's stored parts, or a synthetic text
// part from the content when the message has no parts (older rows).
func parseExportParts(m db.Message) []exportPart {
	if m.PartsJSON != nil && strings.TrimSpace(*m.PartsJSON) != "" {
		var parts []exportPart
		if err := json.Unmarshal([]byte(*m.PartsJSON), &parts); err == nil && len(parts) > 0 {
			return parts
		}
	}
	if m.Content != "" {
		return []exportPart{{Type: "text", Text: m.Content}}
	}
	return nil
}

func exportMessageText(parts []exportPart, m db.Message) string {
	if len(parts) == 0 {
		return strings.TrimSpace(m.Content)
	}
	var texts []string
	for _, p := range parts {
		if p.Type == "text" && p.Text != "" {
			texts = append(texts, p.Text)
		}
	}
	if len(texts) == 0 {
		return ""
	}
	return strings.TrimSpace(strings.Join(texts, "\n"))
}

func exportMessageReasoning(parts []exportPart) string {
	var texts []string
	for _, p := range parts {
		if p.Type == "reasoning" && p.Text != "" {
			texts = append(texts, p.Text)
		}
	}
	return strings.TrimSpace(strings.Join(texts, "\n\n"))
}

func exportToolNotes(parts []exportPart) []string {
	var notes []string
	for _, p := range parts {
		if !strings.HasPrefix(p.Type, "tool-") {
			continue
		}
		name := strings.TrimPrefix(p.Type, "tool-")
		if name == "" {
			name = "tool"
		}
		target := ""
		var input map[string]any
		if len(p.Input) > 0 && json.Unmarshal(p.Input, &input) == nil && input != nil {
			for _, key := range []string{"path", "query", "command", "url"} {
				if v, ok := input[key].(string); ok && v != "" {
					target = v
					break
				}
			}
		}
		note := name
		if target != "" {
			if len(target) > 100 {
				target = target[:100]
			}
			note += " (" + target + ")"
		}
		if p.State != "" {
			note += " — " + p.State
		}
		notes = append(notes, note)
	}
	return notes
}

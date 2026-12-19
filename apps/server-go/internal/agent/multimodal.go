package agent

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// ImagePart is one inline image attached to a user message for a vision
// model: the normalized (EXIF-stripped) bytes from the attachments store.
type ImagePart struct {
	MediaType string
	Data      []byte
}

func (p ImagePart) dataURL() string {
	return "data:" + p.MediaType + ";base64," + base64.StdEncoding.EncodeToString(p.Data)
}

type messageImageURL struct {
	URL string `json:"url"`
}

type messageContentPart struct {
	Type     string           `json:"type"`
	Text     string           `json:"text,omitempty"`
	ImageURL *messageImageURL `json:"image_url,omitempty"`
}

// MarshalJSON writes the OpenAI chat-completions wire shape: a plain string
// `content` when the message has no images (unchanged from before), or a
// content-part array (text + image_url data URLs) for vision messages.
func (m Message) MarshalJSON() ([]byte, error) {
	if len(m.Images) == 0 {
		type plain Message
		return json.Marshal(plain(m))
	}
	parts := make([]messageContentPart, 0, len(m.Images)+1)
	if m.Content != "" {
		parts = append(parts, messageContentPart{Type: "text", Text: m.Content})
	}
	for _, img := range m.Images {
		parts = append(parts, messageContentPart{Type: "image_url", ImageURL: &messageImageURL{URL: img.dataURL()}})
	}
	return json.Marshal(struct {
		Role       string               `json:"role"`
		Content    []messageContentPart `json:"content"`
		ToolCalls  []ToolCall           `json:"tool_calls,omitempty"`
		ToolCallID string               `json:"tool_call_id,omitempty"`
	}{
		Role:       m.Role,
		Content:    parts,
		ToolCalls:  m.ToolCalls,
		ToolCallID: m.ToolCallID,
	})
}

// UnmarshalJSON accepts both the string content shape and the content-part
// array: text parts concatenate into Content and image_url data URLs decode
// into Images, so a vision request can be read back (tests, fake providers).
func (m *Message) UnmarshalJSON(data []byte) error {
	var raw struct {
		Role       string          `json:"role"`
		Content    json.RawMessage `json:"content"`
		ToolCalls  []ToolCall      `json:"tool_calls"`
		ToolCallID string          `json:"tool_call_id"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	m.Role = raw.Role
	m.ToolCalls = raw.ToolCalls
	m.ToolCallID = raw.ToolCallID
	m.Content = ""
	m.Images = nil

	trimmed := bytes.TrimSpace(raw.Content)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '"' {
		return json.Unmarshal(trimmed, &m.Content)
	}
	var parts []messageContentPart
	if err := json.Unmarshal(trimmed, &parts); err != nil {
		return err
	}
	var texts []string
	for _, part := range parts {
		switch part.Type {
		case "text":
			if part.Text != "" {
				texts = append(texts, part.Text)
			}
		case "image_url":
			if part.ImageURL != nil {
				if img, ok := decodeImageDataURL(part.ImageURL.URL); ok {
					m.Images = append(m.Images, img)
				}
			}
		}
	}
	m.Content = strings.Join(texts, "\n")
	return nil
}

func decodeImageDataURL(url string) (ImagePart, bool) {
	if !strings.HasPrefix(url, "data:") {
		return ImagePart{}, false
	}
	meta, payload, ok := strings.Cut(strings.TrimPrefix(url, "data:"), ",")
	if !ok {
		return ImagePart{}, false
	}
	mediaType, encoding, _ := strings.Cut(meta, ";")
	if encoding != "base64" || mediaType == "" {
		return ImagePart{}, false
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return ImagePart{}, false
	}
	return ImagePart{MediaType: mediaType, Data: decoded}, true
}

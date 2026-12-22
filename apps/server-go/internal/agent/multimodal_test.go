package agent

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMessageMarshalsTextOnlyAsString(t *testing.T) {
	raw, err := json.Marshal(Message{Role: "user", Content: "hello"})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(raw) != `{"role":"user","content":"hello"}` {
		t.Fatalf("text-only message = %s", raw)
	}
	// Round-trip.
	var back Message
	if err := json.Unmarshal(raw, &back); err != nil || back.Role != "user" || back.Content != "hello" || len(back.Images) != 0 {
		t.Fatalf("round-trip = %+v (err=%v)", back, err)
	}
}

func TestMessageAlwaysIncludesContentField(t *testing.T) {
	// Strict OpenAI-compatible servers (e.g. serde-based NVIDIA NIM endpoints)
	// reject assistant tool-call messages with HTTP 400 "missing field `content`"
	// when `content` is omitted instead of sent as "".
	cases := []struct {
		name string
		msg  Message
	}{
		{
			name: "assistant tool call without preamble text",
			msg: Message{
				Role: "assistant",
				ToolCalls: []ToolCall{{
					ID:       "call_1",
					Type:     "function",
					Function: FunctionCall{Name: "list_files", Arguments: "{}"},
				}},
			},
		},
		{
			name: "tool message with empty output",
			msg:  Message{Role: "tool", ToolCallID: "call_1", Content: ""},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.msg)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			var decoded map[string]any
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatalf("Unmarshal map: %v (%s)", err, raw)
			}
			content, ok := decoded["content"]
			if !ok {
				t.Fatalf("wire JSON missing content field: %s", raw)
			}
			if content != "" {
				t.Fatalf("content = %#v, want empty string", content)
			}
		})
	}
}

func TestMessageMarshalsImagesAsContentParts(t *testing.T) {
	img := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 1, 2, 3}
	msg := Message{
		Role:    "user",
		Content: "What is in this image?",
		Images:  []ImagePart{{MediaType: "image/png", Data: img}},
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var wire struct {
		Role    string `json:"role"`
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ImageURL *struct {
				URL string `json:"url"`
			} `json:"image_url"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("wire JSON: %v\n%s", err, raw)
	}
	if wire.Role != "user" || len(wire.Content) != 2 {
		t.Fatalf("wire = %s", raw)
	}
	if wire.Content[0].Type != "text" || wire.Content[0].Text != "What is in this image?" {
		t.Fatalf("text part = %+v", wire.Content[0])
	}
	if wire.Content[1].Type != "image_url" || wire.Content[1].ImageURL == nil ||
		!strings.HasPrefix(wire.Content[1].ImageURL.URL, "data:image/png;base64,") {
		t.Fatalf("image part = %+v", wire.Content[1])
	}
	// Decoding the wire shape restores Content and Images.
	var back Message
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if back.Content != "What is in this image?" || len(back.Images) != 1 || back.Images[0].MediaType != "image/png" {
		t.Fatalf("decoded = %+v", back)
	}
	if string(back.Images[0].Data) != string(img) {
		t.Fatalf("decoded image bytes differ: %v", back.Images[0].Data)
	}
}

func TestMessageUnmarshalIgnoresNonDataImageURLs(t *testing.T) {
	raw := []byte(`{"role":"user","content":[{"type":"text","text":"a"},{"type":"text","text":"b"},{"type":"image_url","image_url":{"url":"https://example.com/x.png"}}]}`)
	var msg Message
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if msg.Content != "a\nb" || len(msg.Images) != 0 {
		t.Fatalf("msg = %+v", msg)
	}
}

func TestUserContentWithAttachments(t *testing.T) {
	if got := UserContentWithAttachments("hello", nil); got != "hello" {
		t.Fatalf("no attachments = %q", got)
	}
	got := UserContentWithAttachments("Review these", []TextAttachment{
		{Name: "notes.md", MediaType: "text/markdown", Text: "# Notes\nHello"},
		{Name: "big.log", MediaType: "text/plain", Text: "aaa", Truncated: true},
	})
	for _, want := range []string{
		"Review these\n\n--- Attachment: notes.md (text/markdown) ---\n# Notes\nHello\n--- End attachment: notes.md ---",
		"--- Attachment: big.log (text/plain) ---\naaa\n[attachment truncated at 100000 characters]\n--- End attachment: big.log ---",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("content missing %q:\n%s", want, got)
		}
	}
	if got := UserContentWithAttachments("", []TextAttachment{{Name: "a.txt", MediaType: "text/plain", Text: "x"}}); strings.HasPrefix(got, "\n") {
		t.Errorf("attachment-only content should not start with a blank line: %q", got)
	}
}

package agent

import (
	"strings"
	"testing"
)

func TestSanitizeCitationSchemeAllowlistAndCaps(t *testing.T) {
	longTitle := strings.Repeat("T", 5120)
	cases := []struct {
		name       string
		url        string
		title      string
		citedText  string
		wantURL    string
		wantTitle  string
		wantText   string
		maxTitle   int
		maxCited   int
		titleRunes int
	}{
		{name: "https absolute", url: "https://example.com/doc?q=1#frag", wantURL: "https://example.com/doc?q=1#frag"},
		{name: "http absolute", url: "http://example.com/path", wantURL: "http://example.com/path"},
		{name: "uppercase scheme", url: "HTTPS://example.com/a", wantURL: "https://example.com/a"},
		{name: "javascript dropped", url: "javascript:alert(1)"},
		{name: "data dropped", url: "data:text/html,<script>alert(1)</script>"},
		{name: "file dropped", url: "file:///etc/passwd"},
		{name: "relative dropped", url: "/docs/page"},
		{name: "scheme relative dropped", url: "//example.com/page"},
		{name: "empty dropped", url: ""},
		{name: "malformed dropped", url: "http://[::1"},
		{name: "http without host dropped", url: "http:foo"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeCitation(Citation{URL: tc.url, Title: "Example", CitedText: "quote"})
			if got.URL != tc.wantURL {
				t.Fatalf("URL = %q, want %q", got.URL, tc.wantURL)
			}
			if got.Title != "Example" || got.CitedText != "quote" {
				t.Fatalf("unrelated fields changed: %+v", got)
			}
		})
	}

	t.Run("5 KB title capped", func(t *testing.T) {
		got := sanitizeCitation(Citation{URL: "https://example.com", Title: longTitle, CitedText: longTitle})
		if len([]rune(got.Title)) > maxCitationTitleRunes {
			t.Fatalf("title runes = %d, want <= %d", len([]rune(got.Title)), maxCitationTitleRunes)
		}
		if !strings.HasSuffix(got.Title, "…") {
			t.Fatalf("title = %q, want truncation marker", got.Title[len(got.Title)-10:])
		}
		if len([]rune(got.CitedText)) > maxCitationTextRunes {
			t.Fatalf("cited_text runes = %d, want <= %d", len([]rune(got.CitedText)), maxCitationTextRunes)
		}
	})
}

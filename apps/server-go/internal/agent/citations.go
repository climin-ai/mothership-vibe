package agent

import (
	"net/url"
	"strings"
)

const (
	// maxCitationTitleRunes bounds provider-supplied titles and document titles
	// that are copied into SSE events and persisted message parts.
	maxCitationTitleRunes = 512
	// maxCitationTextRunes bounds the quoted source text shipped to the UI.
	maxCitationTextRunes = 2048
)

// sanitizeCitation enforces the trust boundary for provider-supplied citations
// (HD-4): only absolute http(s) URLs survive, and unbounded provider text is
// capped before it reaches the stream or parts_json.
func sanitizeCitation(c Citation) Citation {
	c.URL = safeCitationURL(c.URL)
	c.Title = truncateRunes(strings.TrimSpace(c.Title), maxCitationTitleRunes)
	c.DocumentTitle = truncateRunes(strings.TrimSpace(c.DocumentTitle), maxCitationTitleRunes)
	c.CitedText = truncateRunes(c.CitedText, maxCitationTextRunes)
	if c.Type != "" {
		c.Type = truncateRunes(c.Type, maxCitationTitleRunes)
	}
	return c
}

// safeCitationURL returns raw only when it parses as an absolute http(s) URL
// with a host; every other scheme, relative path, or malformed value is
// dropped so the UI renders the row without a link.
func safeCitationURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") || parsed.Host == "" {
		return ""
	}
	return parsed.String()
}

// Package automation is the Go sidecar's client for the Python automation
// sidecar (apps/automation-py, docs/API.md §8.3): a loopback-only HTTP client
// with per-call timeouts and the per-launch bearer token, plus the jailed
// PLAN.md read/write helpers that keep file access in Go (languages.md §6.3:
// Python receives the PLAN.md text and returns the parsed result / updated
// text; Go reads and writes the workspace file).
package automation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultTimeout bounds every request to the automation sidecar.
const DefaultTimeout = 10 * time.Second

// maxResponseBytes caps a sidecar response body read into memory.
const maxResponseBytes = 2 << 20

// ErrUnavailable wraps transport failures, timeouts and unreadable responses:
// the automation sidecar is down or misbehaving. HTTP handlers map it to 503.
var ErrUnavailable = errors.New("automation sidecar unavailable")

// Error is a structured error returned by the automation sidecar
// ({"error":{"code","message"}}).
type Error struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *Error) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("automation sidecar returned HTTP %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("automation sidecar error %s: %s", e.Code, e.Message)
}

// Slice is the next unchecked PLAN.md slice (docs/API.md §8.1).
type Slice struct {
	Line          int    `json:"line"`
	Title         string `json:"title"`
	Phase         string `json:"phase,omitempty"`
	VerifyCommand string `json:"verify_command,omitempty"`
}

// Task is one PLAN.md checkbox task for the slice queue (docs/API.md §5.12).
type Task struct {
	Line          int    `json:"line"`
	Title         string `json:"title"`
	Phase         string `json:"phase,omitempty"`
	Checked       bool   `json:"checked"`
	VerifyCommand string `json:"verify_command,omitempty"`
}

// NextRequest is the body of POST /automations/next on the Python sidecar.
// Content is the PLAN.md text read by Go; nil means there is no PLAN.md.
type NextRequest struct {
	Content       *string `json:"content"`
	PlanPath      string  `json:"plan_path,omitempty"`
	WorkspacePath string  `json:"workspace_path,omitempty"`
}

// NextResult is the parsed PLAN.md state returned by the sidecar.
type NextResult struct {
	HasPlanMD      bool    `json:"has_plan_md"`
	Slice          *Slice  `json:"slice"`
	PromptContext  *string `json:"prompt_context"`
	Slices         []Task  `json:"slices"`
	CompletedCount int     `json:"completed_count"`
	TotalCount     int     `json:"total_count"`
}

// CompleteRequest is the body of POST /automations/next/complete.
type CompleteRequest struct {
	Content string `json:"content"`
	Line    int    `json:"line"`
}

// CompleteResult is the sidecar's answer to a completion request. Changed is
// false when the line was already checked (the sidecar's flip is idempotent).
type CompleteResult struct {
	Content string `json:"content"`
	Line    int    `json:"line"`
	Checked bool   `json:"checked"`
	Changed bool   `json:"changed"`
	Next    *Slice `json:"next"`
}

// Client talks to the Python automation sidecar over loopback HTTP.
type Client struct {
	// BaseURL is the sidecar origin, e.g. http://127.0.0.1:47614 (no trailing slash).
	BaseURL string
	// Token is the per-launch bearer token (VIBE_AUTOMATION_TOKEN).
	Token string
	// HTTP performs the requests; nil uses a client with DefaultTimeout.
	HTTP *http.Client
}

// NewClient returns a client for the sidecar at baseURL authenticated with
// token and bounded by DefaultTimeout.
func NewClient(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: DefaultTimeout},
	}
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: DefaultTimeout}
}

type errorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// do sends one JSON request (body may be nil) and decodes a JSON response
// into out. A non-2xx answer becomes *Error; transport failures become
// ErrUnavailable (or the context error when the caller cancelled).
func (c *Client) do(ctx context.Context, method, path string, body any, out any, authenticated bool) error {
	if strings.TrimSpace(c.BaseURL) == "" {
		return fmt.Errorf("%w: base URL is not configured", ErrUnavailable)
	}
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode automation request: %w", err)
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if authenticated && c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: read response: %v", ErrUnavailable, err)
	}
	if len(raw) > maxResponseBytes {
		return fmt.Errorf("%w: response larger than %d bytes", ErrUnavailable, maxResponseBytes)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var env errorEnvelope
		_ = json.Unmarshal(raw, &env)
		message := strings.TrimSpace(env.Error.Message)
		if message == "" {
			message = strings.TrimSpace(string(raw))
			if len(message) > 200 {
				message = message[:200]
			}
		}
		if message == "" {
			message = http.StatusText(resp.StatusCode)
		}
		return &Error{StatusCode: resp.StatusCode, Code: env.Error.Code, Message: message}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%w: decode response: %v", ErrUnavailable, err)
	}
	return nil
}

// Health checks the sidecar's unauthenticated liveness endpoint.
func (c *Client) Health(ctx context.Context) error {
	return c.do(ctx, http.MethodGet, "/health", nil, nil, false)
}

// Next asks the sidecar to parse PLAN.md text and return the first unchecked
// slice, its prompt context and the full slice queue.
func (c *Client) Next(ctx context.Context, in NextRequest) (*NextResult, error) {
	var out NextResult
	if err := c.do(ctx, http.MethodPost, "/automations/next", in, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// Complete asks the sidecar to flip the checkbox on one PLAN.md line and
// returns the updated text.
func (c *Client) Complete(ctx context.Context, in CompleteRequest) (*CompleteResult, error) {
	var out CompleteResult
	if err := c.do(ctx, http.MethodPost, "/automations/next/complete", in, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

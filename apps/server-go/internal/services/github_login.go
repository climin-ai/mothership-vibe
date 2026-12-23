package services

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// GitHub OAuth device flow endpoints (vibe.md VB-7, docs/API.md §5.17–5.18).
const (
	DefaultGitHubDeviceCodeURL  = "https://github.com/login/device/code"
	DefaultGitHubAccessTokenURL = "https://github.com/login/oauth/access_token"
	DefaultGitHubDeviceScope    = "repo"
	githubDeviceTimeout         = 15 * time.Second
	githubDeviceMaxBody         = 1 << 20
)

// GitHubDeviceStart is the 200 body of POST /workspaces/{id}/github/device.
// It carries only what the user needs to approve the login. The device_code
// polling credential stays server-side in the in-memory flow and is never
// returned by the API; the access token is never part of any API response.
type GitHubDeviceStart struct {
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	Interval        int    `json:"interval"`
	ExpiresIn       int    `json:"expires_in"`
}

// GitHubDevicePoll is the 200 body of POST /workspaces/{id}/github/device/poll.
// The token is stored encrypted on the workspace and never returned.
type GitHubDevicePoll struct {
	Status string `json:"status"` // pending | authorized | expired
}

type githubDeviceSession struct {
	deviceCode string
	interval   time.Duration
	expiresAt  time.Time
}

// GitHubLoginService drives GitHub's OAuth device flow: Go requests and polls
// the device code, stores the resulting token encrypted through
// WorkspaceService (same keyring/AES-GCM path as a PAT), and never returns or
// logs the token.
type GitHubLoginService struct {
	q          *db.Queries
	workspaces *WorkspaceService

	// ClientID is the GitHub OAuth app client id (VIBE_GITHUB_CLIENT_ID).
	ClientID string
	// DeviceCodeURL / AccessTokenURL override GitHub's endpoints (tests).
	DeviceCodeURL  string
	AccessTokenURL string
	// HTTPClient overrides the HTTP client (tests).
	HTTPClient *http.Client
	// Now overrides the clock (tests).
	Now func() time.Time

	mu    sync.Mutex
	flows map[string]*githubDeviceSession
}

// NewGitHubLoginService wires the device-flow service.
func NewGitHubLoginService(q *db.Queries, workspaces *WorkspaceService) *GitHubLoginService {
	return &GitHubLoginService{
		q:              q,
		workspaces:     workspaces,
		DeviceCodeURL:  DefaultGitHubDeviceCodeURL,
		AccessTokenURL: DefaultGitHubAccessTokenURL,
		HTTPClient:     &http.Client{Timeout: githubDeviceTimeout, CheckRedirect: agent.NoRedirect},
		Now:            time.Now,
		flows:          make(map[string]*githubDeviceSession),
	}
}

// StartDevice requests a GitHub device code for a workspace.
func (s *GitHubLoginService) StartDevice(ctx context.Context, workspaceID string) (*GitHubDeviceStart, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID == "" {
		return nil, validationErr("workspace id is required")
	}
	if _, err := s.q.GetWorkspace(ctx, workspaceID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}
	clientID := strings.TrimSpace(s.ClientID)
	if clientID == "" {
		return nil, unprocessableErr("GitHub login is not configured. Set VIBE_GITHUB_CLIENT_ID or use a personal access token.")
	}

	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("scope", DefaultGitHubDeviceScope)
	body, err := s.postForm(ctx, s.deviceCodeURL(), form)
	if err != nil {
		return nil, err
	}
	var raw struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		CompleteURI     string `json:"verification_uri_complete"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || strings.TrimSpace(raw.DeviceCode) == "" ||
		strings.TrimSpace(raw.UserCode) == "" || strings.TrimSpace(raw.VerificationURI) == "" {
		return nil, &ServiceError{Kind: ErrServiceUnavailable, Message: "GitHub device login is not available right now."}
	}
	interval := raw.Interval
	if interval <= 0 {
		interval = 5
	}
	expiresIn := raw.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 900
	}
	now := s.now()
	s.mu.Lock()
	s.flows[workspaceID] = &githubDeviceSession{
		deviceCode: raw.DeviceCode,
		interval:   time.Duration(interval) * time.Second,
		expiresAt:  now.Add(time.Duration(expiresIn) * time.Second),
	}
	s.mu.Unlock()

	verification := strings.TrimSpace(raw.VerificationURI)
	if verification == "" {
		verification = strings.TrimSpace(raw.CompleteURI)
	}
	return &GitHubDeviceStart{
		UserCode:        raw.UserCode,
		VerificationURI: verification,
		Interval:        interval,
		ExpiresIn:       expiresIn,
	}, nil
}

// PollDevice polls GitHub once for the workspace's in-progress device flow.
// On success the access token is encrypted and saved on the workspace; the
// response only reports authorized.
func (s *GitHubLoginService) PollDevice(ctx context.Context, workspaceID string) (*GitHubDevicePoll, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID == "" {
		return nil, validationErr("workspace id is required")
	}
	now := s.now()
	s.mu.Lock()
	flow, ok := s.flows[workspaceID]
	if ok && !flow.expiresAt.IsZero() && now.After(flow.expiresAt) {
		delete(s.flows, workspaceID)
		ok = false
	}
	var deviceCode string
	var interval time.Duration
	if ok {
		deviceCode = flow.deviceCode
		interval = flow.interval
	}
	s.mu.Unlock()
	if !ok || strings.TrimSpace(deviceCode) == "" {
		return nil, &ServiceError{Kind: ErrConflict, Message: "No GitHub device login is in progress for this workspace. Start again."}
	}
	clientID := strings.TrimSpace(s.ClientID)
	if clientID == "" {
		return nil, unprocessableErr("GitHub login is not configured. Set VIBE_GITHUB_CLIENT_ID or use a personal access token.")
	}

	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("device_code", deviceCode)
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:device_code")
	body, err := s.postForm(ctx, s.accessTokenURL(), form)
	if err != nil {
		return nil, err
	}
	var raw struct {
		AccessToken      string `json:"access_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
		Interval         int    `json:"interval"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, &ServiceError{Kind: ErrServiceUnavailable, Message: "GitHub device login is not available right now."}
	}
	switch strings.TrimSpace(raw.Error) {
	case "":
		token := strings.TrimSpace(raw.AccessToken)
		if token == "" {
			return nil, &ServiceError{Kind: ErrServiceUnavailable, Message: "GitHub device login did not return a token."}
		}
		if s.workspaces == nil {
			s.dropFlow(workspaceID)
			return nil, &ServiceError{Kind: ErrServiceUnavailable, Message: "Workspace service unavailable"}
		}
		if _, uerr := s.workspaces.Update(ctx, workspaceID, UpdateWorkspaceInput{GithubPAT: &token}); uerr != nil {
			s.dropFlow(workspaceID)
			return nil, uerr
		}
		s.dropFlow(workspaceID)
		return &GitHubDevicePoll{Status: "authorized"}, nil
	case "authorization_pending":
		return &GitHubDevicePoll{Status: "pending"}, nil
	case "slow_down":
		if raw.Interval > 0 {
			s.mu.Lock()
			if current, exists := s.flows[workspaceID]; exists {
				current.interval = time.Duration(raw.Interval) * time.Second
			}
			s.mu.Unlock()
		} else if interval > 0 {
			s.mu.Lock()
			if current, exists := s.flows[workspaceID]; exists {
				current.interval += 5 * time.Second
			}
			s.mu.Unlock()
		}
		return &GitHubDevicePoll{Status: "pending"}, nil
	case "expired_token", "access_denied":
		s.dropFlow(workspaceID)
		return &GitHubDevicePoll{Status: "expired"}, nil
	default:
		s.dropFlow(workspaceID)
		return nil, &ServiceError{Kind: ErrServiceUnavailable, Message: "GitHub login failed. Try again or use a personal access token."}
	}
}

func (s *GitHubLoginService) dropFlow(workspaceID string) {
	s.mu.Lock()
	delete(s.flows, workspaceID)
	s.mu.Unlock()
}

func (s *GitHubLoginService) deviceCodeURL() string {
	if v := strings.TrimSpace(s.DeviceCodeURL); v != "" {
		return v
	}
	return DefaultGitHubDeviceCodeURL
}

func (s *GitHubLoginService) accessTokenURL() string {
	if v := strings.TrimSpace(s.AccessTokenURL); v != "" {
		return v
	}
	return DefaultGitHubAccessTokenURL
}

func (s *GitHubLoginService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *GitHubLoginService) postForm(ctx context.Context, endpoint string, form url.Values) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, githubDeviceTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, &ServiceError{Kind: ErrServiceUnavailable, Message: "GitHub device login is not available right now."}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Mothership-Vibe")
	client := s.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: githubDeviceTimeout, CheckRedirect: agent.NoRedirect}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, &ServiceError{Kind: ErrServiceUnavailable, Message: "Could not reach GitHub. Check your connection and try again."}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, githubDeviceMaxBody))
	if err != nil {
		return nil, &ServiceError{Kind: ErrServiceUnavailable, Message: "GitHub device login is not available right now."}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &ServiceError{Kind: ErrServiceUnavailable, Message: "GitHub device login is not available right now."}
	}
	return body, nil
}

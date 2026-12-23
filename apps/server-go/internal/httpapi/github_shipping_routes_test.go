package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func TestGitHubDeviceConnectThenOpenPR(t *testing.T) {
	env := newChatTestEnv(t)
	gh := newFakeGitHubHTTP(t, nil)
	env.prs.GitHubAPIBase = gh.srv.URL
	env.prs.RetryBase = time.Millisecond

	deviceToken := "gho_" + strings.Repeat("Qa7", 8)
	var mu sync.Mutex
	polls := 0
	device := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/device/code":
			_ = r.ParseForm()
			if r.Form.Get("client_id") != "test-client" {
				t.Errorf("client_id = %q", r.Form.Get("client_id"))
			}
			_, _ = io.WriteString(w, `{"device_code":"dev_http_code","user_code":"WDJB-MJHT","verification_uri":"https://github.com/login/device","expires_in":900,"interval":5}`)
		case "/login/oauth/access_token":
			mu.Lock()
			polls++
			attempt := polls
			mu.Unlock()
			if attempt == 1 {
				_, _ = io.WriteString(w, `{"error":"authorization_pending"}`)
				return
			}
			_, _ = io.WriteString(w, `{"access_token":"`+deviceToken+`","token_type":"bearer","scope":"repo"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer device.Close()
	env.githubLogin.ClientID = "test-client"
	env.githubLogin.DeviceCodeURL = device.URL + "/login/device/code"
	env.githubLogin.AccessTokenURL = device.URL + "/login/oauth/access_token"
	env.githubLogin.HTTPClient = device.Client()

	// The workspace starts with no GitHub token.
	workspaceID, sessionID, dir, _ := setupPRWorkspace(t, env, false)

	startRec := httptest.NewRecorder()
	env.router.ServeHTTP(startRec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/github/device", "{}"))
	if startRec.Code != http.StatusOK {
		t.Fatalf("device start = %d (%s)", startRec.Code, startRec.Body.String())
	}
	if strings.Contains(startRec.Body.String(), deviceToken) {
		t.Fatalf("device start leaked token: %s", startRec.Body.String())
	}
	if strings.Contains(startRec.Body.String(), "device_code") || strings.Contains(startRec.Body.String(), "dev_http_code") {
		t.Fatalf("device start leaked the device polling code: %s", startRec.Body.String())
	}
	var start services.GitHubDeviceStart
	if err := json.Unmarshal(startRec.Body.Bytes(), &start); err != nil {
		t.Fatalf("decode start: %v", err)
	}
	if start.UserCode != "WDJB-MJHT" || start.VerificationURI != "https://github.com/login/device" ||
		start.Interval != 5 || start.ExpiresIn != 900 {
		t.Fatalf("start = %+v", start)
	}

	pollRec := httptest.NewRecorder()
	env.router.ServeHTTP(pollRec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/github/device/poll", "{}"))
	if pollRec.Code != http.StatusOK || !strings.Contains(pollRec.Body.String(), `"status":"pending"`) {
		t.Fatalf("first poll = %d (%s)", pollRec.Code, pollRec.Body.String())
	}
	pollRec = httptest.NewRecorder()
	env.router.ServeHTTP(pollRec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/github/device/poll", "{}"))
	if pollRec.Code != http.StatusOK || !strings.Contains(pollRec.Body.String(), `"status":"authorized"`) {
		t.Fatalf("second poll = %d (%s)", pollRec.Code, pollRec.Body.String())
	}
	if strings.Contains(pollRec.Body.String(), deviceToken) || strings.Contains(pollRec.Body.String(), "access_token") {
		t.Fatalf("poll leaked token: %s", pollRec.Body.String())
	}

	// The workspace now reports has_pat, and no response exposes the token.
	wsRec := httptest.NewRecorder()
	env.router.ServeHTTP(wsRec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+workspaceID, ""))
	if wsRec.Code != http.StatusOK {
		t.Fatalf("GET workspace = %d (%s)", wsRec.Code, wsRec.Body.String())
	}
	if strings.Contains(wsRec.Body.String(), deviceToken) {
		t.Fatalf("workspace response leaked token: %s", wsRec.Body.String())
	}
	var ws services.WorkspaceDTO
	if err := json.Unmarshal(wsRec.Body.Bytes(), &ws); err != nil || !ws.HasPAT {
		t.Fatalf("workspace = %+v (err=%v), want has_pat", ws, err)
	}

	// With the device token stored, Save and share opens a PR without any PAT.
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatalf("write change: %v", err)
	}
	snapshotID := getDiffSnapshotID(t, env, workspaceID)
	prRec := postPR(t, env, workspaceID, jsonBody(map[string]any{
		"snapshot_id": snapshotID,
		"session_id":  sessionID,
	}), "")
	if prRec.Code != http.StatusCreated {
		t.Fatalf("POST /pr after device login = %d (%s)", prRec.Code, prRec.Body.String())
	}
	if gh.callCount() != 1 || gh.calls[0].Auth != "Bearer "+deviceToken {
		t.Fatalf("GitHub API call = %+v, want bearer device token", gh.calls)
	}
	var dto services.PRDTO
	if err := json.Unmarshal(prRec.Body.Bytes(), &dto); err != nil || dto.PRURL == nil || *dto.PRURL == "" {
		t.Fatalf("PR dto = %+v (err=%v)", dto, err)
	}
}

func TestGitHubDeviceRouteNotConfigured(t *testing.T) {
	env := newChatTestEnv(t)
	dir := initGitWorkspace(t)
	_, workspaceID := setupGitSession(t, env, newFakeLLM(t).baseURL(), dir)
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/github/device", "{}"))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("device without client id = %d (%s), want 422", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/github/device/poll", "{}"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("poll without flow = %d (%s), want 409", rec.Code, rec.Body.String())
	}
}

func TestWorkspaceZipExportRoute(t *testing.T) {
	env := newChatTestEnv(t)
	dir := initGitWorkspace(t)
	llm := newFakeLLM(t, []string{`{"choices":[{"delta":{},"finish_reason":"stop"}]}`})
	_, workspaceID := setupGitSession(t, env, llm.baseURL(), dir)
	if err := os.WriteFile(filepath.Join(dir, "nested.txt"), []byte("nested\n"), 0o644); err != nil {
		t.Fatalf("write nested: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env.local"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatalf("write env: %v", err)
	}
	runGitHTTP(t, dir, "add", "nested.txt", "-f", ".env.local")
	runGitHTTP(t, dir, "commit", "-q", "-m", "add files")
	if err := os.WriteFile(filepath.Join(dir, "ignored.txt"), []byte("ignored\n"), 0o644); err != nil {
		t.Fatalf("write ignored: %v", err)
	}
	// Track .gitignore too so ignored.txt is ignored but not tracked.
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("ignored.txt\n"), 0o644); err != nil {
		t.Fatalf("write gitignore: %v", err)
	}
	runGitHTTP(t, dir, "add", ".gitignore")
	runGitHTTP(t, dir, "commit", "-q", "-m", "add gitignore")

	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/export/zip", "{}"))
	if rec.Code != http.StatusOK {
		t.Fatalf("zip export = %d (%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, ".zip") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	names := zipNamesHTTP(t, rec.Body.Bytes())
	for _, want := range []string{"a.txt", "nested.txt", ".gitignore"} {
		if !names[want] {
			t.Fatalf("zip missing %q (names=%v)", want, names)
		}
	}
	for _, banned := range []string{".env.local", "ignored.txt"} {
		if names[banned] {
			t.Fatalf("zip contains %q (names=%v)", banned, names)
		}
	}
}

func zipNamesHTTP(t *testing.T, body []byte) map[string]bool {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	out := map[string]bool{}
	for _, f := range zr.File {
		out[f.Name] = true
	}
	return out
}

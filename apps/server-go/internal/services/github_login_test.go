package services

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

func TestGitHubDeviceFlowStoresEncryptedTokenNeverReturnsIt(t *testing.T) {
	env := newProviderTestEnv(t, nil)
	ctx := context.Background()
	dir := t.TempDir()
	workspaces := NewWorkspaceService(env.q, env.secrets)
	ws, err := workspaces.Create(ctx, CreateWorkspaceInput{LocalPath: dir, Name: "demo"})
	if err != nil {
		t.Fatalf("workspace create: %v", err)
	}

	deviceToken := "gho_" + strings.Repeat("Zx9", 8)
	var mu sync.Mutex
	polls := 0
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/device/code":
			if err := r.ParseForm(); err != nil || r.Form.Get("client_id") != "test-client" || r.Form.Get("scope") != "repo" {
				t.Errorf("device code form = %v (%v)", r.Form, err)
			}
			_, _ = io.WriteString(w, `{"device_code":"dev_poll_code_123","user_code":"WDJB-MJHT","verification_uri":"https://github.com/login/device","expires_in":900,"interval":5}`)
		case "/login/oauth/access_token":
			if err := r.ParseForm(); err != nil || r.Form.Get("device_code") != "dev_poll_code_123" ||
				r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:device_code" {
				t.Errorf("token form = %v (%v)", r.Form, err)
			}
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
	defer gh.Close()

	login := NewGitHubLoginService(env.q, workspaces)
	login.ClientID = "test-client"
	login.DeviceCodeURL = gh.URL + "/login/device/code"
	login.AccessTokenURL = gh.URL + "/login/oauth/access_token"
	login.HTTPClient = gh.Client()
	login.Now = func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) }

	start, err := login.StartDevice(ctx, ws.ID)
	if err != nil {
		t.Fatalf("StartDevice: %v", err)
	}
	if start.UserCode != "WDJB-MJHT" || start.VerificationURI != "https://github.com/login/device" ||
		start.Interval != 5 || start.ExpiresIn != 900 {
		t.Fatalf("start = %+v", start)
	}
	rawStart, _ := json.Marshal(start)
	if strings.Contains(string(rawStart), deviceToken) {
		t.Fatalf("start response leaked token: %s", rawStart)
	}
	if strings.Contains(string(rawStart), "device_code") || strings.Contains(string(rawStart), "dev_poll_code_123") {
		t.Fatalf("start response leaked the device polling code: %s", rawStart)
	}

	pending, err := login.PollDevice(ctx, ws.ID)
	if err != nil || pending.Status != "pending" {
		t.Fatalf("first poll = %+v, %v", pending, err)
	}
	authorized, err := login.PollDevice(ctx, ws.ID)
	if err != nil || authorized.Status != "authorized" {
		t.Fatalf("second poll = %+v, %v", authorized, err)
	}
	rawPoll, _ := json.Marshal(authorized)
	if strings.Contains(string(rawPoll), deviceToken) || strings.Contains(string(rawPoll), "access_token") {
		t.Fatalf("poll response leaked token: %s", rawPoll)
	}
	if _, err := login.PollDevice(ctx, ws.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("poll after completion err = %v, want conflict", err)
	}

	stored, err := env.q.GetWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatalf("GetWorkspace: %v", err)
	}
	if stored.GithubPATEncrypted == nil || strings.TrimSpace(*stored.GithubPATEncrypted) == "" {
		t.Fatal("device token was not stored encrypted")
	}
	if strings.Contains(*stored.GithubPATEncrypted, deviceToken) {
		t.Fatal("stored workspace value contains the plaintext token")
	}
	decrypted, err := env.secrets.Decrypt(*stored.GithubPATEncrypted)
	if err != nil || decrypted != deviceToken {
		t.Fatalf("decrypted token = %q (err=%v), want stored device token", decrypted, err)
	}
	dto, err := workspaces.Get(ctx, ws.ID)
	if err != nil || !dto.HasPAT {
		t.Fatalf("workspace DTO = %+v (err=%v), want has_pat", dto, err)
	}
	rawDTO, _ := json.Marshal(dto)
	if strings.Contains(string(rawDTO), deviceToken) {
		t.Fatalf("workspace DTO leaked token: %s", rawDTO)
	}
}

func TestGitHubDeviceFlowValidationAndExpiry(t *testing.T) {
	env := newProviderTestEnv(t, nil)
	ctx := context.Background()
	workspaces := NewWorkspaceService(env.q, env.secrets)
	ws, err := workspaces.Create(ctx, CreateWorkspaceInput{LocalPath: t.TempDir(), Name: "demo"})
	if err != nil {
		t.Fatalf("workspace create: %v", err)
	}
	login := NewGitHubLoginService(env.q, workspaces)

	// No client id → actionable 422 (PAT path still available).
	if _, err := login.StartDevice(ctx, ws.ID); !errors.Is(err, ErrUnprocessable) {
		t.Fatalf("missing client id err = %v, want unprocessable", err)
	}
	if _, err := login.PollDevice(ctx, ws.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("poll without flow err = %v, want conflict", err)
	}
	if _, err := login.StartDevice(ctx, "ws_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown workspace err = %v, want not found", err)
	}

	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/code") {
			_, _ = io.WriteString(w, `{"device_code":"d","user_code":"ABCD-EFGH","verification_uri":"https://github.com/login/device","expires_in":60,"interval":1}`)
			return
		}
		_, _ = io.WriteString(w, `{"error":"expired_token"}`)
	}))
	defer gh.Close()
	login.ClientID = "test-client"
	login.DeviceCodeURL = gh.URL + "/code"
	login.AccessTokenURL = gh.URL + "/token"
	login.HTTPClient = gh.Client()
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	login.Now = func() time.Time { return now }

	if _, err := login.StartDevice(ctx, ws.ID); err != nil {
		t.Fatalf("StartDevice: %v", err)
	}
	expired, err := login.PollDevice(ctx, ws.ID)
	if err != nil || expired.Status != "expired" {
		t.Fatalf("expired poll = %+v, %v", expired, err)
	}

	// Locally expired flow is cleaned up without calling GitHub.
	if _, err := login.StartDevice(ctx, ws.ID); err != nil {
		t.Fatalf("StartDevice 2: %v", err)
	}
	now = now.Add(2 * time.Minute)
	if _, err := login.PollDevice(ctx, ws.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("locally expired poll err = %v, want conflict", err)
	}
}

func TestWorkspaceExportZipExcludesGitEnvAndIgnored(t *testing.T) {
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()

	writeFile(t, dir, ".gitignore", "ignored.txt\nnode_modules/\n")
	writeFile(t, dir, "nested/keep.txt", "keep me\n")
	writeFile(t, dir, ".env.local", "SECRET=1\n")
	writeFile(t, dir, ".env.example", "EXAMPLE=1\n")
	runGitCmd(t, dir, "add", ".gitignore", "nested/keep.txt", "-f", ".env.local", ".env.example")
	runGitCmd(t, dir, "commit", "-q", "-m", "extra tracked files")
	// Untracked/ignored files must never enter the archive.
	writeFile(t, dir, "ignored.txt", "ignored\n")
	writeFile(t, dir, "new.txt", "untracked\n")
	writeFile(t, dir, "node_modules/pkg/index.js", "module.exports = 1;\n")
	if err := os.Symlink("a.txt", filepath.Join(dir, "link.txt")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	runGitCmd(t, dir, "add", "link.txt")

	exp, err := te.svc.ExportZip(ctx, te.wsID)
	if err != nil {
		t.Fatalf("ExportZip: %v", err)
	}
	if exp.ContentType != "application/zip" || !strings.HasSuffix(exp.Filename, ".zip") {
		t.Fatalf("export metadata = %s / %s", exp.ContentType, exp.Filename)
	}
	names := readZipNames(t, exp.Body)
	for _, want := range []string{"a.txt", "keep.txt", "nested/keep.txt", ".gitignore"} {
		if !names[want] {
			t.Fatalf("zip missing tracked file %q (names=%v)", want, names)
		}
	}
	for _, banned := range []string{".env.local", ".env.example", "ignored.txt", "new.txt", "node_modules/pkg/index.js", "link.txt"} {
		if names[banned] {
			t.Fatalf("zip must exclude %q (names=%v)", banned, names)
		}
	}
	for name := range names {
		if strings.HasPrefix(name, ".git/") || strings.HasPrefix(name, ".env") {
			t.Fatalf("zip contains protected path %q", name)
		}
	}

	// A non-git workspace cannot zip tracked files.
	nonGit, err := NewWorkspaceService(te.q, nil).Create(ctx, CreateWorkspaceInput{LocalPath: t.TempDir()})
	if err != nil {
		t.Fatalf("non-git workspace: %v", err)
	}
	if _, err := te.svc.ExportZip(ctx, nonGit.ID); !errors.Is(err, ErrUnprocessable) {
		t.Fatalf("non-git zip err = %v, want unprocessable", err)
	}
	if _, err := te.svc.ExportZip(ctx, "ws_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown workspace zip err = %v, want not found", err)
	}
}

func readZipNames(t *testing.T, body []byte) map[string]bool {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	out := map[string]bool{}
	for _, f := range zr.File {
		out[f.Name] = true
		if strings.HasPrefix(f.Name, ".git/") || strings.HasPrefix(f.Name, ".env") {
			t.Errorf("unexpected protected entry %q", f.Name)
		}
	}
	return out
}

func TestPRSaveAndShareDerivesPlainMessageFromSummary(t *testing.T) {
	e := newPRTestEnv(t)
	ctx := context.Background()
	parts, _ := json.Marshal([]map[string]any{
		{"type": "text", "text": "I added a welcome note."},
		{"type": "data-summary", "data": map[string]string{
			"changed": "Added a short welcome note to the README",
			"why":     "New visitors need to know what this app does",
			"check":   "Open the README and read the first paragraph",
		}},
	})
	partsStr := string(parts)
	if err := e.q.InsertMessage(ctx, &db.Message{
		ID: "msg_summary", SessionID: e.sessionID, Role: "assistant",
		Content: "I added a welcome note.", PartsJSON: &partsStr,
		CreatedAt: "2026-12-23T10:00:00.000Z",
	}); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	writeFile(t, e.dir, "README.md", "Welcome!\n")
	review := e.reviewSnapshot(t)

	dto, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, SessionID: e.sessionID})
	if err != nil {
		t.Fatalf("Create save-and-share: %v", err)
	}
	if dto.Title != "Added a short welcome note to the README" {
		t.Fatalf("plain title = %q", dto.Title)
	}
	if e.github.callCount() != 1 {
		t.Fatalf("github calls = %d", e.github.callCount())
	}
	body := e.github.call(0).Body
	if body["title"] != "Added a short welcome note to the README" {
		t.Fatalf("PR title = %v", body["title"])
	}
	prBody, _ := body["body"].(string)
	for _, want := range []string{
		"Added a short welcome note to the README",
		"Why: New visitors need to know what this app does",
		"Check: Open the README and read the first paragraph",
	} {
		if !strings.Contains(prBody, want) {
			t.Fatalf("PR body missing %q: %q", want, prBody)
		}
	}
	commitMsg := gitOut(t, e.dir, "log", "-1", "--format=%B", dto.CommitSHA)
	for _, want := range []string{
		"Added a short welcome note to the README",
		"New visitors need to know what this app does",
		"Check: Open the README and read the first paragraph",
	} {
		if !strings.Contains(commitMsg, want) {
			t.Fatalf("commit message missing %q: %q", want, commitMsg)
		}
	}
}

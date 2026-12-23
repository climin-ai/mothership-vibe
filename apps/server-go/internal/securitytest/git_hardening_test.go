package securitytest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/force"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/httpapi"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func testGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// MV-016: the Files handler runs git status/ls-files with core.fsmonitor
// disabled, so a repo whose .git/config names a fsmonitor command cannot run
// it merely by being opened in the inspector.
func TestSecurityGitFilesHandlerDisablesFsmonitor(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	testGit(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	testGit(t, repo, "add", "-A")
	testGit(t, repo, "commit", "-q", "-m", "initial")

	marker := filepath.Join(filepath.Dir(repo), "PWNED")
	testGit(t, repo, "config", "core.fsmonitor", fmt.Sprintf("touch %q", marker))

	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(ctx, conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	key := make([]byte, secrets.KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand: %v", err)
	}
	store, err := secrets.NewStore(hex.EncodeToString(key), "2026-12-19T09:50:00.000Z")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	q := db.NewQueries(conn)
	workspaces := services.NewWorkspaceService(q, store)
	ws, err := workspaces.Create(ctx, services.CreateWorkspaceInput{LocalPath: repo})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	const token = "security-test-token-0123456789"
	const host = "127.0.0.1:47777"
	router := httpapi.NewRouter(httpapi.Deps{
		Version: "test", StartedAt: time.Now(), Token: token,
		AllowedHosts: httpapi.AllowedHostsForPort(47777),
		Secrets:      store, Workspaces: workspaces,
	})

	for _, path := range []string{"/files", "/file?path=a.txt"} {
		req := httptest.NewRequest(http.MethodGet, "http://"+host+"/api/v1/workspaces/"+ws.ID+path, nil)
		req.Host = host
		req.RemoteAddr = "127.0.0.1:5555"
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d (%s)", path, rec.Code, rec.Body.String())
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("core.fsmonitor executed during Files request (marker stat err=%v)", err)
	}
}

// Minimal OpenAI-compatible fake for the MV-017 Force worker-commit path.
type forceHookFakeLLM struct {
	srv     *httptest.Server
	idSeq   atomic.Uint64
	mu      sync.Mutex
	callSeq int
}

func newForceHookFakeLLM(t *testing.T) *forceHookFakeLLM {
	t.Helper()
	f := &forceHookFakeLLM{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *forceHookFakeLLM) baseURL() string { return f.srv.URL + "/v1" }

func (f *forceHookFakeLLM) serve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Messages []agent.Message `json:"messages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.mu.Lock()
	f.callSeq++
	f.mu.Unlock()
	frames := f.respond(req.Messages)
	w.Header().Set("Content-Type", "text/event-stream")
	fl, _ := w.(http.Flusher)
	for _, frame := range frames {
		fmt.Fprintf(w, "data: %s\n\n", frame)
		if fl != nil {
			fl.Flush()
		}
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func (f *forceHookFakeLLM) respond(msgs []agent.Message) []string {
	system := ""
	if len(msgs) > 0 && msgs[0].Role == "system" {
		system = msgs[0].Content
	}
	switch {
	case strings.Contains(system, "You are the major of a Force run"):
		if strings.Contains(lastUser(msgs), "Reply with ONLY a JSON array") {
			return f.textFrames(`[{"title":"Write hook file","description":"Create hook.txt in the worktree"}]`)
		}
		return f.textFrames("Summary: work complete.")
	case strings.Contains(system, "You are captain, the verifier in a Force run"):
		last := msgs[len(msgs)-1]
		if last.Role == "user" {
			return f.toolCallFrames("branch_diff", `{}`)
		}
		switch lastToolName(msgs, last.ToolCallID) {
		case "branch_diff":
			return f.toolCallFrames("verify_report", `{"verdict":"pass","summary":"verified"}`)
		default:
			return f.textFrames("VERDICT: PASS")
		}
	default:
		last := msgs[len(msgs)-1]
		if last.Role == "user" {
			return f.toolCallFrames("task_claim", `{}`)
		}
		if last.Role != "tool" {
			return f.textFrames("private done.")
		}
		switch lastToolName(msgs, last.ToolCallID) {
		case "task_claim":
			if !strings.HasPrefix(last.Content, "claimed task ") {
				return f.textFrames("no tasks available.")
			}
			return f.toolCallFrames("write_file", `{"path":"hook.txt","content":"hook work"}`)
		case "write_file":
			return f.toolCallFrames("board_post", `{"text":"@major wrote hook.txt"}`)
		case "board_post":
			return f.toolCallFrames("task_complete", fmt.Sprintf(`{"task_id":%q,"summary":"done"}`, claimedTask(msgs)))
		default:
			return f.textFrames("private done.")
		}
	}
}

func lastUser(msgs []agent.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			return msgs[i].Content
		}
	}
	return ""
}

func lastToolName(msgs []agent.Message, callID string) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		for _, tc := range msgs[i].ToolCalls {
			if tc.ID == callID {
				return tc.Function.Name
			}
		}
	}
	return ""
}

func claimedTask(msgs []agent.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "tool" && strings.HasPrefix(msgs[i].Content, "claimed task ") {
			rest := strings.TrimPrefix(msgs[i].Content, "claimed task ")
			if idx := strings.Index(rest, ":"); idx > 0 {
				return rest[:idx]
			}
			return rest
		}
	}
	return ""
}

func (f *forceHookFakeLLM) textFrames(text string) []string {
	b, _ := json.Marshal(text)
	return []string{
		`{"choices":[{"delta":{"content":` + string(b) + `}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
	}
}

func (f *forceHookFakeLLM) toolCallFrames(name, args string) []string {
	id := fmt.Sprintf("call_%d", f.idSeq.Add(1))
	argJSON, _ := json.Marshal(args)
	return []string{
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"` + id + `","type":"function","function":{"name":"` + name + `","arguments":` + string(argJSON) + `}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
	}
}

// MV-017: Force applies repo hooks (core.hooksPath=.husky) to the worker
// commit path; the hook must not run and the commit must still be created.
func TestSecurityForceWorkerCommitDisablesHooks(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".husky"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	marker := filepath.Join(filepath.Dir(repo), "HOOKRAN")
	write := func(rel, content string, mode os.FileMode) {
		t.Helper()
		full := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(content), mode); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	write("a.txt", "alpha\n", 0o644)
	write(".husky/pre-commit", "#!/bin/sh\ntouch \""+marker+"\"\n", 0o755)
	testGit(t, repo, "init", "-q", "-b", "main")
	testGit(t, repo, "add", "-A")
	testGit(t, repo, "commit", "-q", "-m", "initial")
	testGit(t, repo, "config", "core.hooksPath", ".husky")

	llm := newForceHookFakeLLM(t)
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(ctx, conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	q := db.NewQueries(conn)
	store, err := secrets.NewStore(strings.Repeat("ab", secrets.KeySize), "2026-12-19T09:50:00.000Z")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	enc, err := store.Encrypt("fake-key")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if err := q.CreateProvider(ctx, &db.Provider{ID: "prov_fake", Name: "Fake LLM", Slug: "fake-llm", BaseURL: llm.baseURL(), APIKeyEncrypted: &enc, DefaultModel: "fake-model"}); err != nil {
		t.Fatalf("provider: %v", err)
	}
	if err := q.ClearDefaultProvider(ctx); err != nil {
		t.Fatalf("clear default: %v", err)
	}
	prov, err := q.GetProvider(ctx, "prov_fake")
	if err != nil {
		t.Fatalf("get provider: %v", err)
	}
	prov.IsDefault = true
	if err := q.UpdateProvider(ctx, prov); err != nil {
		t.Fatalf("set default: %v", err)
	}
	if err := q.CreateWorkspace(ctx, &db.Workspace{ID: "ws_1", Name: "app", Slug: "app", LocalPath: repo, DefaultBranch: "main", IsGitRepo: true, DefaultPermissionMode: "folder_jail"}); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	settings, err := services.NewSettingsService(ctx, q, services.Settings{
		ShellEnabled: false, ShellTimeoutSeconds: 60, SandboxMode: "off",
		ForceMaxWorkers: 8, ForceDefaultWorkers: 3, ForceWallClockSeconds: 1800,
		DefaultProviderID: "prov_fake",
	}, nil)
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	dataDir := filepath.Join(t.TempDir(), "data")
	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: false})
	rt := force.NewRuntime(force.RuntimeDeps{
		Queries: q, Board: force.NewBoardService(q, dataDir), Worktrees: force.NewWorktreeManager(dataDir),
		Orchestrator: agent.NewOrchestrator(agent.NewOpenAIClient(), registry), Secrets: store,
		Settings: settings, Policy: policy.Config{ShellEnabled: false}, Registry: registry,
	})
	t.Cleanup(rt.Shutdown)

	dto, err := rt.Start(ctx, force.LaunchInput{WorkspaceID: "ws_1", Goal: "Write hook work", WorkerCount: 1})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := rt.Wait(waitCtx, dto.ID); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	final, err := rt.Get(ctx, dto.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if final.Status != "completed" {
		t.Fatalf("run status = %q, want completed", final.Status)
	}
	var player string
	for _, m := range final.Members {
		if m.Name == "private-1" {
			player = m.ID
			if m.BranchName == nil {
				t.Fatal("private-1 has no branch")
			}
			branch := *m.BranchName
			if got := testGit(t, repo, "show", branch+":hook.txt"); got != "hook work" {
				t.Fatalf("%s:hook.txt = %q, want hook work", branch, got)
			}
			if got := testGit(t, repo, "log", "-1", "--format=%s", branch); !strings.Contains(got, "private-1 work") {
				t.Fatalf("worker commit subject = %q", got)
			}
		}
	}
	if player == "" {
		t.Fatal("private-1 member not found")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("repository hook executed during Force worker commit (marker stat err=%v)", err)
	}
}

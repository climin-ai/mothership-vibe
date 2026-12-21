package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestParseConfigDefaultsAndValidation(t *testing.T) {
	cfg, err := ParseConfig([]byte(`{
		"mcpServers": {
			"local": { "command": "echo" },
			"remote": { "transport": "http", "url": "https://example.com/mcp", "timeout_ms": 999999 }
		}
	}`))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	local := cfg.MCPServers["local"]
	if local.Transport != "stdio" || !local.IsReadOnly() || !local.IsEnabled() {
		t.Fatalf("unexpected defaults: %+v", local)
	}
	if cfg.MCPServers["remote"].TimeoutMS != MaxTimeoutMS {
		t.Fatalf("timeout not capped: %d", cfg.MCPServers["remote"].TimeoutMS)
	}

	// Non-HTTPS non-loopback rejected.
	if _, err := ParseConfig([]byte(`{"mcpServers":{"bad":{"transport":"http","url":"http://example.com/mcp"}}}`)); err == nil {
		t.Fatal("expected plain http remote url to be rejected")
	}
	// Loopback http allowed.
	if _, err := ParseConfig([]byte(`{"mcpServers":{"ok":{"transport":"http","url":"http://127.0.0.1:8080/mcp"}}}`)); err != nil {
		t.Fatalf("expected loopback http to be allowed: %v", err)
	}
	// Double underscore in name rejected.
	if _, err := ParseConfig([]byte(`{"mcpServers":{"a__b":{"command":"echo"}}}`)); err == nil {
		t.Fatal("expected server name containing '__' to be rejected")
	}
}

func TestAllowToolReadOnlyAndWildcards(t *testing.T) {
	ro := true
	rw := false
	cfgRO := ServerConfig{ReadOnly: &ro, Tools: ToolRules{Allow: []string{"list_*", "get_*"}, Deny: []string{"get_secret"}}}
	if ok, _ := AllowTool(cfgRO, ToolDefinition{Name: "list_issues", Annotations: ToolAnnotations{ReadOnlyHint: true}}); !ok {
		t.Fatal("expected read-only allowed tool to pass")
	}
	if ok, _ := AllowTool(cfgRO, ToolDefinition{Name: "list_issues", Annotations: ToolAnnotations{ReadOnlyHint: false}}); ok {
		t.Fatal("expected non-readOnlyHint tool to be blocked under read_only: true")
	}
	if ok, _ := AllowTool(cfgRO, ToolDefinition{Name: "get_secret", Annotations: ToolAnnotations{ReadOnlyHint: true}}); ok {
		t.Fatal("expected deny pattern to override allow pattern")
	}
	cfgRW := ServerConfig{ReadOnly: &rw}
	if ok, _ := AllowTool(cfgRW, ToolDefinition{Name: "create_issue"}); !ok {
		t.Fatal("expected mutating tool allowed when read_only: false")
	}
	if got := NamespacedToolName("github", "list_prs"); got != "mcp__github__list_prs" {
		t.Fatalf("NamespacedToolName = %q", got)
	}
}

func TestExpandEnvPreservesKeyringRefs(t *testing.T) {
	out := ExpandEnv(map[string]string{
		"HOME_DIR": "${HOME}",
		"TOKEN":    "${keyring:github-pat}",
	}, func(k string) (string, bool) {
		if k == "HOME" {
			return "/home/dev", true
		}
		return "", false
	})
	if out["HOME_DIR"] != "/home/dev" {
		t.Fatalf("HOME_DIR = %q", out["HOME_DIR"])
	}
	if out["TOKEN"] != "${keyring:github-pat}" {
		t.Fatalf("TOKEN keyring ref was mangled: %q", out["TOKEN"])
	}
}

func TestCheckNotSelfExecBlocksCurrentBinary(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	if err := CheckNotSelfExec(self); !errors.Is(err, ErrSelfExecBlocked) {
		t.Fatalf("expected ErrSelfExecBlocked, got %v", err)
	}
	link := filepath.Join(t.TempDir(), "fake-node")
	if err := os.Symlink(self, link); err == nil {
		if err := CheckNotSelfExec(link); !errors.Is(err, ErrSelfExecBlocked) {
			t.Fatalf("expected symlinked self to be blocked, got %v", err)
		}
	}
}

func TestHTTPClientRoundTrip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok_123" || r.Header.Get("MCP-Protocol-Version") != ProtocolVersion {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req rpcRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "initialize":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"capabilities":{}}}`))
		case "tools/list":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"echo","annotations":{"readOnlyHint":true}}]}}`))
		case "tools/call":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"pong"}]}}`))
		default:
			http.Error(w, "unknown", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	client, err := NewHTTPClient(ServerConfig{Transport: "http", URL: srv.URL}, func(context.Context) (string, error) {
		return "tok_123", nil
	})
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}
	ctx := context.Background()
	if err := client.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	tools, err := client.ListTools(ctx)
	if err != nil || len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatalf("ListTools = %+v, err=%v", tools, err)
	}
	res, err := client.CallTool(ctx, "echo", json.RawMessage(`{"msg":"ping"}`))
	if err != nil || string(res) == "" {
		t.Fatalf("CallTool = %s, err=%v", res, err)
	}
}

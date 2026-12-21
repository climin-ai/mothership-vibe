package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
)

// ErrSelfExecBlocked mirrors the ERR_MCP_NODE_HOST_NOT_NODE safety guard: an
// MCP stdio server configuration must never re-execute the host application's
// own binary.
var ErrSelfExecBlocked = errors.New("ERR_MCP_NODE_HOST_NOT_NODE: refusing to execute host binary as MCP server")

// CheckNotSelfExec resolves command and refuses to spawn the running
// executable (after symlink canonicalization).
func CheckNotSelfExec(command string) error {
	self, err := os.Executable()
	if err != nil || self == "" {
		return nil
	}
	selfReal, err := filepath.EvalSymlinks(self)
	if err != nil {
		selfReal = filepath.Clean(self)
	}
	resolved, err := exec.LookPath(command)
	if err != nil {
		// Leave missing binaries to exec.Start error handling unless the literal
		// path already matches self.
		resolved = command
	}
	cmdReal, err := filepath.EvalSymlinks(resolved)
	if err != nil {
		cmdReal = filepath.Clean(resolved)
	}
	if cmdReal == selfReal {
		return fmt.Errorf("%w: %s", ErrSelfExecBlocked, command)
	}
	return nil
}

// Client talks to a single MCP server over stdio or Streamable HTTP.
type Client interface {
	Initialize(ctx context.Context) error
	ListTools(ctx context.Context) ([]ToolDefinition, error)
	CallTool(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error)
	Close() error
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// StdioClient communicates with a local MCP server process over newline-
// delimited JSON-RPC 2.0 on stdin/stdout (never spawned through a shell).
type StdioClient struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	mu     sync.Mutex
	nextID atomic.Int64
	closed atomic.Bool
}

// NewStdioClient validates against self-exec and starts the MCP server process
// in its own process group.
func NewStdioClient(ctx context.Context, cfg ServerConfig, extraEnv map[string]string) (*StdioClient, error) {
	if err := CheckNotSelfExec(cfg.Command); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, cfg.Command, cfg.Args...)
	if cfg.Cwd != "" {
		cmd.Dir = cfg.Cwd
	}
	env := append([]string(nil), os.Environ()...)
	for k, v := range extraEnv {
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &StdioClient{
		cmd:    cmd,
		stdin:  stdin,
		stdout: bufio.NewReaderSize(stdout, 64*1024),
	}, nil
}

func (c *StdioClient) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if c.closed.Load() {
		return nil, errors.New("mcp stdio client is closed")
	}
	id := c.nextID.Add(1)
	payload, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.stdin.Write(append(payload, '\n')); err != nil {
		return nil, err
	}
	type readResult struct {
		line []byte
		err  error
	}
	ch := make(chan readResult, 1)
	go func() {
		line, rerr := c.stdout.ReadBytes('\n')
		ch <- readResult{line: line, err: rerr}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case rr := <-ch:
		if rr.err != nil {
			return nil, rr.err
		}
		var resp rpcResponse
		if err := json.Unmarshal(bytes.TrimSpace(rr.line), &resp); err != nil {
			return nil, fmt.Errorf("mcp invalid json-rpc response: %w", err)
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("mcp error %d: %s", resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	}
}

func (c *StdioClient) Initialize(ctx context.Context) error {
	_, err := c.rpc(ctx, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "mothership-vibe", "version": "0.1.0"},
	})
	return err
}

func (c *StdioClient) ListTools(ctx context.Context) ([]ToolDefinition, error) {
	raw, err := c.rpc(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []ToolDefinition `json:"tools"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out.Tools, nil
}

func (c *StdioClient) CallTool(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage("{}")
	}
	return c.rpc(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
}

func (c *StdioClient) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	_ = c.stdin.Close()
	if c.cmd.Process != nil {
		_ = syscall.Kill(-c.cmd.Process.Pid, syscall.SIGTERM)
		_, _ = c.cmd.Process.Wait()
	}
	return nil
}

// HTTPClient communicates with a remote MCP server via Streamable HTTP
// (JSON-RPC over POST with MCP-Protocol-Version and optional bearer token).
type HTTPClient struct {
	URL          string
	HTTP         *http.Client
	TokenFactory func(ctx context.Context) (string, error)
	nextID       atomic.Int64
}

// NewHTTPClient validates the remote URL (HTTPS required except loopback) and
// returns a Streamable HTTP MCP client.
func NewHTTPClient(cfg ServerConfig, tokenFactory func(ctx context.Context) (string, error)) (*HTTPClient, error) {
	if err := validateHTTPURL(cfg.URL); err != nil {
		return nil, err
	}
	return &HTTPClient{
		URL: cfg.URL,
		HTTP: &http.Client{
			Timeout: cfg.Timeout(),
		},
		TokenFactory: tokenFactory,
	}, nil
}

func (c *HTTPClient) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	body, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", ProtocolVersion)
	if c.TokenFactory != nil {
		token, terr := c.TokenFactory(ctx)
		if terr != nil {
			return nil, fmt.Errorf("mcp auth token: %w", terr)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("mcp http %d: %s", resp.StatusCode, string(bytes.TrimSpace(snippet)))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxResponseBytes {
		return nil, fmt.Errorf("mcp response exceeded %d bytes", MaxResponseBytes)
	}
	var rpcResp rpcResponse
	if err := json.Unmarshal(raw, &rpcResp); err != nil {
		return nil, fmt.Errorf("mcp invalid json-rpc response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("mcp error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	return rpcResp.Result, nil
}

func (c *HTTPClient) Initialize(ctx context.Context) error {
	_, err := c.rpc(ctx, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "mothership-vibe", "version": "0.1.0"},
	})
	return err
}

func (c *HTTPClient) ListTools(ctx context.Context) ([]ToolDefinition, error) {
	raw, err := c.rpc(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []ToolDefinition `json:"tools"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out.Tools, nil
}

func (c *HTTPClient) CallTool(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage("{}")
	}
	return c.rpc(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
}

func (c *HTTPClient) Close() error { return nil }

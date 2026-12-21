// Package mcp implements the planned V2.2 Model Context Protocol client
// library (docs/MCP.md). It is intentionally standalone until the 7-tool lock
// in PRD.md / docs/API.md / docs/DATABASE.md / packages/shared is updated to
// wire MCP tools into the live agent registry.
package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

const (
	// ProtocolVersion is the MCP protocol version advertised on initialize and
	// Streamable HTTP requests.
	ProtocolVersion = "2025-03-26"
	// DefaultTimeoutMS is the per-call default timeout.
	DefaultTimeoutMS = 30_000
	// MaxTimeoutMS is the hard ceiling on per-call timeouts.
	MaxTimeoutMS = 120_000
	// MaxResponseBytes caps HTTP response payloads from remote MCP servers.
	MaxResponseBytes = 4 * 1024 * 1024
)

// Config is the top-level mcp.json document (docs/MCP.md §2).
type Config struct {
	MCPServers map[string]ServerConfig `json:"mcpServers"`
}

// ToolRules configures per-tool allow and deny glob lists.
type ToolRules struct {
	Allow []string `json:"allow,omitempty"`
	Deny  []string `json:"deny,omitempty"`
}

// AuthConfig configures authentication for Streamable HTTP servers.
type AuthConfig struct {
	Type   string   `json:"type"` // "oauth" | "bearer"
	Token  string   `json:"token,omitempty"`
	Scopes []string `json:"scopes,omitempty"`
}

// ServerConfig configures one MCP server entry.
type ServerConfig struct {
	Transport string            `json:"transport"` // "stdio" | "http"
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	Cwd       string            `json:"cwd,omitempty"`
	URL       string            `json:"url,omitempty"`
	Auth      *AuthConfig       `json:"auth,omitempty"`
	ReadOnly  *bool             `json:"read_only,omitempty"`
	Enabled   *bool             `json:"enabled,omitempty"`
	Tools     ToolRules         `json:"tools,omitempty"`
	TimeoutMS int               `json:"timeout_ms,omitempty"`
}

// IsEnabled defaults to true when omitted.
func (s ServerConfig) IsEnabled() bool {
	return s.Enabled == nil || *s.Enabled
}

// IsReadOnly defaults to true (fail-safe) when omitted.
func (s ServerConfig) IsReadOnly() bool {
	return s.ReadOnly == nil || *s.ReadOnly
}

// Timeout returns the effective per-call timeout capped at MaxTimeoutMS.
func (s ServerConfig) Timeout() time.Duration {
	ms := s.TimeoutMS
	if ms <= 0 {
		ms = DefaultTimeoutMS
	}
	if ms > MaxTimeoutMS {
		ms = MaxTimeoutMS
	}
	return time.Duration(ms) * time.Millisecond
}

// ParseConfig validates an mcp.json document and applies defaults.
func ParseConfig(data []byte) (*Config, error) {
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("mcp config: %w", err)
	}
	if cfg.MCPServers == nil {
		cfg.MCPServers = map[string]ServerConfig{}
	}
	for name, s := range cfg.MCPServers {
		if strings.TrimSpace(name) == "" || strings.Contains(name, "__") {
			return nil, fmt.Errorf("mcp server name %q is invalid (empty or contains '__')", name)
		}
		if s.Transport == "" {
			s.Transport = "stdio"
		}
		switch s.Transport {
		case "stdio":
			if strings.TrimSpace(s.Command) == "" {
				return nil, fmt.Errorf("mcp server %q: stdio transport requires command", name)
			}
		case "http":
			if err := validateHTTPURL(s.URL); err != nil {
				return nil, fmt.Errorf("mcp server %q: %w", name, err)
			}
		default:
			return nil, fmt.Errorf("mcp server %q: unsupported transport %q", name, s.Transport)
		}
		if s.TimeoutMS > MaxTimeoutMS {
			s.TimeoutMS = MaxTimeoutMS
		}
		cfg.MCPServers[name] = s
	}
	return &cfg, nil
}

func validateHTTPURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("http transport requires url")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" && isLoopbackHost(u.Hostname()) {
		return nil
	}
	return fmt.Errorf("url must use https (http allowed only for loopback): %q", raw)
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ExpandEnv expands ${VAR} references using lookup (defaults to os.LookupEnv).
// ${keyring:NAME} references are left untouched so callers resolve them via
// the OS keyring store instead of exposing secrets in plain config files.
func ExpandEnv(in map[string]string, lookup func(string) (string, bool)) map[string]string {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = os.Expand(v, func(name string) string {
			if strings.HasPrefix(name, "keyring:") {
				return "${" + name + "}"
			}
			if val, ok := lookup(name); ok {
				return val
			}
			return ""
		})
	}
	return out
}

// NamespacedToolName returns `mcp__<server>__<tool>` (docs/MCP.md §1).
func NamespacedToolName(server, tool string) string {
	return "mcp__" + server + "__" + tool
}

// ToolAnnotations holds MCP safety hints advertised by tools/list.
type ToolAnnotations struct {
	ReadOnlyHint bool `json:"readOnlyHint,omitempty"`
}

// ToolDefinition describes one tool returned by tools/list.
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema map[string]any  `json:"inputSchema,omitempty"`
	Annotations ToolAnnotations `json:"annotations,omitempty"`
}

// AllowTool enforces server read_only (default true) and wildcard allow/deny
// rules. Returns (allowed, reason).
func AllowTool(cfg ServerConfig, tool ToolDefinition) (bool, string) {
	if cfg.IsReadOnly() && !tool.Annotations.ReadOnlyHint {
		return false, "POLICY_BLOCKED: tool is not marked readOnlyHint while server read_only is enabled"
	}
	for _, pat := range cfg.Tools.Deny {
		if matchWildcard(pat, tool.Name) {
			return false, fmt.Sprintf("POLICY_BLOCKED: tool %q matches deny pattern %q", tool.Name, pat)
		}
	}
	if len(cfg.Tools.Allow) > 0 {
		for _, pat := range cfg.Tools.Allow {
			if matchWildcard(pat, tool.Name) {
				return true, ""
			}
		}
		return false, fmt.Sprintf("POLICY_BLOCKED: tool %q is not in allow list", tool.Name)
	}
	return true, ""
}

func matchWildcard(pattern, name string) bool {
	ok, err := path.Match(pattern, name)
	if err != nil {
		return pattern == name
	}
	return ok
}

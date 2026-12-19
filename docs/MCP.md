# MCP.md — Model Context Protocol in Mothership Vibe

* **Product:** Mothership Vibe — Linux desktop AI coding agent with a multi-agent Force
* **Status:** **Planned — V2.2** ([PRD.md](../PRD.md) §5.2 V2.2, [PLAN.md](../PLAN.md) post-v1 backlog, [docs/ADOPTION.md](ADOPTION.md) §2). The v1 agent has exactly the **7 locked tools** (`list_files`, `read_file`, `write_file`, `search_code`, `run_command`, `git_diff`, `web_fetch`) and **no MCP client yet**. This document is the contract to build against; it does not describe running v1 code.
* **Sources of truth:** `PRD.md`, `ARCHITECTURE.md`, `docs/DATABASE.md`, `docs/API.md`, `docs/SECURITY.md` (when written). Adding MCP requires updating `DATABASE.md` (migration) and `API.md` (endpoints) in the same change — see §8.

---

## 1. What MCP is used for here

Mothership Vibe is an **MCP client** (consumer), not an MCP server. When the MCP client lands (V2.2), the **Go sidecar** (`apps/server-go/internal/mcp/`) connects to user-configured MCP servers and exposes their tools to the agent loop as **namespaced tools**:

```
mcp__<server>__<tool>
```

Examples: `mcp__github__create_pull_request`, `mcp__filesystem__read_file`, `mcp__playwright__browser_navigate`, `mcp__sentry__list_issues`.

MCP tools sit **on top of** the locked 7 — they never replace them, never bypass the permission modes or ruleset engine, and never touch the workspace jail directly (a filesystem MCP server gets an explicit allowlist of roots, not the whole disk).

**Transports supported (planned):**
- **stdio** — local servers spawned as child processes (`command` + `args`), e.g. `npx`, `docker run -i`, or a local binary. Process is killed on app exit and on server disable.
- **Streamable HTTP** — remote servers (`url`), with OAuth 2.1 (PKCE) or bearer-token auth stored in the OS keyring.

**Config files:**
- Global: `~/.config/mothership-vibe/mcp.json` (mode `0600`).
- Project (opt-in): `<workspace>/.mothership/mcp.json` — loaded only when the user enables it for that workspace; never auto-run from a cloned repo without confirmation.
- Environment expansion: `${VAR}` is expanded from the user's login-shell environment (captured at startup); `${keyring:NAME}` is resolved from the OS keyring — **secrets are never stored in `mcp.json`**.

---

## 2. Configuration schema and snippets

Top-level shape (familiar `mcpServers` map, same style as other desktop MCP clients):

```json
{
  "mcpServers": {
    "<server-name>": {
      "transport": "stdio",
      "command": "npx",
      "args": ["-y", "<package>@<version>"],
      "env": { "TOKEN": "${keyring:github-token}" },
      "cwd": null,
      "read_only": true,
      "enabled": true,
      "tools": { "allow": [], "deny": [] },
      "timeout_ms": 30000
    },
    "<remote-name>": {
      "transport": "http",
      "url": "https://example.com/mcp",
      "auth": { "type": "oauth", "scopes": ["read"] },
      "read_only": true,
      "enabled": true
    }
  }
}
```

| Field | Required | Default | Meaning |
| :--- | :--- | :--- | :--- |
| `transport` | yes | `stdio` | `stdio` or `http` |
| `command` / `args` | stdio only | — | Executable and arguments; spawned without a shell (no `sh -c`) |
| `env` | no | `{}` | Extra env for the child; supports `${VAR}` and `${keyring:NAME}` |
| `cwd` | no | `null` | Working directory for stdio servers |
| `url` | http only | — | Streamable HTTP endpoint (HTTPS required except loopback) |
| `auth` | no | none | `oauth` (PKCE) or `bearer` with `token: "${keyring:NAME}"` |
| `read_only` | no | **`true`** | When true, only tools that are provably read-only are callable; destructive tools are hidden from the model and return `POLICY_BLOCKED` if called |
| `enabled` | no | `true` | Master switch per server |
| `tools.allow` / `tools.deny` | no | `[]` | Per-tool allow/deny lists (wildcards allowed, e.g. `list_*`) |
| `timeout_ms` | no | `30000` | Per-call timeout (max `120000`) |

### 2.1 Official test server — `everything` (smoke test)

Use this first: it exposes echo, add, long-running, sampling and resource tools, so you can prove the client works without any credentials.

```json
{
  "mcpServers": {
    "everything": {
      "transport": "stdio",
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-everything@latest"],
      "read_only": true
    }
  }
}
```

### 2.2 GitHub — `github` (remote Streamable HTTP, OAuth)

```json
{
  "mcpServers": {
    "github": {
      "transport": "http",
      "url": "https://api.githubcopilot.com/mcp/",
      "auth": { "type": "oauth", "scopes": ["read:org", "repo"] },
      "read_only": true,
      "tools": { "allow": ["list_*", "get_*", "search_*", "pull_request_read"] }
    }
  }
}
```

### 2.3 GitHub — `github` (local stdio via Docker)

```json
{
  "mcpServers": {
    "github": {
      "transport": "stdio",
      "command": "docker",
      "args": ["run", "-i", "--rm", "-e", "GITHUB_PERSONAL_ACCESS_TOKEN", "ghcr.io/github/github-mcp-server"],
      "env": { "GITHUB_PERSONAL_ACCESS_TOKEN": "${keyring:github-pat}" },
      "read_only": true,
      "tools": { "allow": ["list_*", "get_*", "search_*"] }
    }
  }
}
```

### 2.4 Filesystem — `filesystem` (scoped roots only)

```json
{
  "mcpServers": {
    "filesystem": {
      "transport": "stdio",
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem@latest", "/home/zvirox/Projects/notes"],
      "read_only": true,
      "tools": { "allow": ["read_*", "list_*", "search_*"] }
    }
  }
}
```

> The directory list in `args` is the server's jail. Keep it narrow; never pass `/` or `~`. Write tools stay denied while `read_only: true`.

### 2.5 Playwright — `playwright` (browser automation, read-only browsing)

```json
{
  "mcpServers": {
    "playwright": {
      "transport": "stdio",
      "command": "npx",
      "args": ["-y", "@playwright/mcp@latest", "--headless", "--isolated"],
      "read_only": true,
      "timeout_ms": 60000,
      "tools": { "allow": ["browser_navigate", "browser_snapshot", "browser_take_screenshot", "browser_console_messages", "browser_network_requests"] }
    }
  }
}
```

### 2.6 Context7 — `context7` (library documentation)

```json
{
  "mcpServers": {
    "context7": {
      "transport": "stdio",
      "command": "npx",
      "args": ["-y", "@upstash/context7-mcp@latest"],
      "env": { "CONTEXT7_API_KEY": "${keyring:context7-api-key}" },
      "read_only": true
    }
  }
}
```

### 2.7 Sentry — `sentry` (remote Streamable HTTP, OAuth)

```json
{
  "mcpServers": {
    "sentry": {
      "transport": "http",
      "url": "https://mcp.sentry.dev/mcp",
      "auth": { "type": "oauth", "scopes": ["org:read", "project:read"] },
      "read_only": true
    }
  }
}
```

### 2.8 Postgres — `postgres` (read-only database access)

```json
{
  "mcpServers": {
    "postgres": {
      "transport": "stdio",
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-postgres@latest", "${env:DATABASE_URL_READONLY}"],
      "read_only": true,
      "tools": { "allow": ["query"] },
      "timeout_ms": 15000
    }
  }
}
```

> Only ever point this at a **read-only role / replica** connection string. Never the app's production writer DSN.

### 2.9 Sequential thinking — `sequential-thinking` (planning helper)

```json
{
  "mcpServers": {
    "sequential-thinking": {
      "transport": "stdio",
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-sequential-thinking@latest"],
      "read_only": true
    }
  }
}
```

### 2.10 Custom local server (binary you built)

```json
{
  "mcpServers": {
    "my-tool": {
      "transport": "stdio",
      "command": "/home/zvirox/.local/bin/my-mcp-server",
      "args": ["--profile", "work"],
      "cwd": "/home/zvirox/work",
      "env": { "MY_TOKEN": "${keyring:my-tool-token}" },
      "read_only": true
    }
  }
}
```

> Package names and `@latest` tags are examples — pin an exact version once verified, and re-check the upstream README when a connection test fails (see §5).

---

## 3. Permission and safety rules

These rules are **non-negotiable** and layer on top of the existing policy pipeline (`deployment toggle → permission mode → ruleset → approval gate`).

### 3.1 Read-only by default
1. Every MCP server defaults to `read_only: true`. A server with `read_only: true` may only call tools that are **declared read-only in the server's own tool metadata AND pass our built-in classifier** (tool name matches `list_*`, `get_*`, `read_*`, `search_*`, `query`, `fetch_*`, `describe_*`, `snapshot`, `screenshot`, `*_read`, `*_list`; no write verbs like `create_*`, `update_*`, `delete_*`, `send_*`, `post_*`, `merge_*`, `execute_*`, `run_*`, `write_*`).
2. Server-provided annotations (`readOnlyHint`, `destructiveHint`) are treated as **untrusted hints** — a server cannot opt itself out of our classifier by setting `readOnlyHint: true` on a write tool.
3. Write-capable tools are **hidden from the model** while `read_only: true`; if a model still calls one, it receives a `blocked` tool result (`POLICY_BLOCKED`) — never an HTTP error that breaks the stream.
4. Turning a server to `read_only: false` requires an explicit Settings action ("Allow write tools") with a confirmation dialog naming the server and its write tools.

### 3.2 Confirm before destructive actions
1. With `read_only: false`, any MCP tool classified as **mutating or destructive** (`create_*`, `update_*`, `delete_*`, `remove_*`, `merge_*`, `send_*`, `post_*`, `push_*`, `execute_*`, `run_*`, `write_*`, `edit_*`, `install_*`, or a tool whose schema takes a `confirm`/`force` flag) is **always `ask`** — the stream pauses and the `ApprovalCard` shows the server name, tool name, full arguments and the reason. There is no "always allow" for destructive MCP tools; `approval_grants` may only remember **non-destructive** tools.
2. The existing ruleset applies unchanged: `allow | ask | deny` wildcards can further restrict, and a `deny` rule beats everything.
3. Permission modes still outrank MCP: `read_only` mode blocks all MCP mutating tools; `folder_jail` blocks MCP tools that would write outside the workspace; `full_disk` keeps its approval-every-call contract.
4. Shell execution toggle: an MCP tool that spawns commands (e.g. `run_*`, `execute_*`) is treated like `run_command` and is **blocked when `VIBE_SHELL_ENABLED=false`**.
5. Network egress: remote HTTP servers and stdio servers that make network calls are not covered by `web_fetch`'s SSRF guard — stdio servers run with the same env scrubbing as `run_command` and, when available, inside `bwrap` + Landlock + seccomp.

### 3.3 Secrets and isolation
- Secrets come only from the OS keyring via `${keyring:NAME}`; `mcp.json` must never contain plaintext tokens. File permissions `0600`; a world-readable `mcp.json` is rejected at load.
- Child env is scrubbed: no `VIBE_*`, no provider keys, no GitHub PAT, no SSH agent vars — only the `env` map from the server config plus `PATH`/`HOME` as needed.
- Project-level `<workspace>/.mothership/mcp.json` is **never auto-loaded**; the user confirms per workspace ("This repo defines MCP servers: enable?").
- Tool names are namespaced (`mcp__<server>__<tool>`) and server names are validated (`^[a-z0-9][a-z0-9_-]{0,31}$`); name collisions are rejected at load.
- Per-call timeout (`timeout_ms`, max 120 s) and output cap (50 KB, same as other tools); oversized results are truncated with a `TRUNCATED` marker.
- Every MCP call is written to `tool_calls` (`tool_name = 'mcp__server__tool'`, `args_json`, `status`, `approval_status`, `duration_ms`, `output_preview` 4 KB max) — audit parity with the 7 locked tools.
- Sampling and elicitation requests from servers are disabled in v1 of the MCP client; resources/prompts are read-only listing only.

### 3.4 Tool budget
- Max **12 enabled MCP servers** and **64 MCP tools** visible to the model at once; extra tools are hidden and flagged in Settings. This keeps the system prompt bounded and prompt-cache friendly.

---

## 4. How to test that each connection works

### 4.1 In the app (planned UX, V2.2)
Settings → **MCP Servers** lists each configured server with a status dot and a **Test** button:

1. **Test** starts the server (stdio) or connects (http), performs the MCP `initialize` handshake, calls `tools/list`, and reports:
   - `connected` + tool count + tool names (read-only ones highlighted),
   - or a red error row with the failure class from §5 and the last 20 lines of server stderr.
2. **API:** `POST /api/v1/mcp/servers/{name}/test` → `{ "ok": true, "tools": [{ "name": "list_issues", "read_only": true, "allowed": true }], "latency_ms": 142 }` or `{ "ok": false, "error": { "code": "MCP_HANDSHAKE_FAILED", "message": "…" } }` (to be added to `docs/API.md` with the feature).
3. A server that passes Test shows `connected` in the composer's tool indicator; its tools appear in the agent's tool list as `mcp__<server>__<tool>`.

### 4.2 Verify the server itself, outside the app
Before blaming the client, prove the server runs from your shell (same `command`/`args`/`env` as `mcp.json`):

```bash
# stdio smoke test — should print an initialize/tools/list response then exit
npx -y @modelcontextprotocol/server-everything@latest --help

# Interactive inspector (opens a local web UI on http://localhost:6274)
npx -y @modelcontextprotocol/inspector
```

Then in the inspector: pick **stdio**, paste the exact command/args/env from the snippet, click **Connect**, run **List Tools**, and call one read-only tool. If the inspector works and the app does not, the problem is in the app's config/sandbox (§5).

### 4.3 Per-server quick checks

| Server | Quick check |
| :--- | :--- |
| `everything` | Inspector → Connect → `List Tools` → call `echo` with `{"message":"hi"}` |
| `github` (http) | `curl -sS -o /dev/null -w "%{http_code}\n" https://api.githubcopilot.com/mcp/` (expect `401`/`405` without auth — reachable); then OAuth in app |
| `github` (stdio) | `docker run -i --rm -e GITHUB_PERSONAL_ACCESS_TOKEN ghcr.io/github/github-mcp-server --help` with a PAT in env |
| `filesystem` | Inspector → `List Tools` → `list_directory` on the configured root; `read_file` on a file inside it |
| `playwright` | Inspector → `browser_navigate` to `https://example.com` → `browser_snapshot` returns the page tree |
| `context7` | Inspector → `List Tools` → `resolve-library-id` for `react` |
| `sentry` | App OAuth flow completes and `list_issues` returns (empty list is fine) |
| `postgres` | Inspector → `query` with `SELECT 1` |
| `sequential-thinking` | Inspector → `sequentialthinking` with `{"thought":"test","nextThoughtNeeded":false,"thoughtNumber":1,"totalThoughts":1}` |

---

## 5. Troubleshooting common connection errors

| # | Symptom / error code | Likely cause | Fix |
| :-: | :--- | :--- | :--- |
| 1 | `MCP_SPAWN_FAILED` — `spawn npx ENOENT` | `command` not on `PATH` (GUI-launched apps often lack the login-shell PATH) | Use an absolute path (`/usr/bin/npx`) or confirm the app captured your login-shell PATH (`GET /api/v1/system`); install Node 22+ |
| 2 | Server starts then exits immediately (`MCP_SERVER_EXITED`) | Wrong args, missing env, package install failure, `docker` daemon not running | Run the exact command in a terminal; check the stderr panel in the Test result; for Docker run `docker info` first |
| 3 | `MCP_HANDSHAKE_TIMEOUT` after `timeout_ms` | First `npx -y` download is slow, or server waits on stdin | Increase `timeout_ms` (max 120000) for the first run; pre-install the package (`npm i -g …`) and point `command` at the binary |
| 4 | `MCP_AUTH_REQUIRED` / OAuth browser never returns | OAuth PKCE flow blocked, or loopback callback port closed | Ensure the default browser is reachable; for remote servers use HTTPS; retry OAuth in Settings; for GitHub HTTP use a PAT via the Docker stdio variant instead |
| 5 | `401 Unauthorized` from a stdio server | `${keyring:NAME}` missing or empty | Add the secret in Settings → Security (`NAME`), restart the server; verify no plaintext token in `mcp.json` |
| 6 | `MCP_TOOL_BLOCKED` (`POLICY_BLOCKED`) | `read_only: true` blocked a write tool, or `tools.deny`/ruleset matched | Expected for safety — enable "Allow write tools" in Settings for that server if truly needed, then approve each call |
| 7 | `MCP_SANDBOX_DENIED` | `bwrap`/Landlock blocked the server (e.g. it writes a cache in `~` or needs network) | Add the specific cache dir to the server config or run it from a preinstalled binary; check `sandbox_layer` in the Test result; only disable sandbox for that server with explicit confirmation |
| 8 | `MCP_JSON_INVALID` at load | Bad JSON, duplicate server name, invalid name regex, unknown `transport`, or `mcp.json` is world-readable | Validate JSON; server names match `^[a-z0-9][a-z0-9_-]{0,31}$`; `chmod 600 ~/.config/mothership-vibe/mcp.json` |
| 9 | Tool name collision (`MCP_TOOL_COLLISION`) | Two servers expose the same namespaced tool (e.g. same server name in global + project config) | Rename one server in `mcpServers`; the project config never overrides the global one silently |
| 10 | `MCP_RATE_LIMITED` / provider 429 from the remote server | Remote API throttling | Wait for `Retry-After`; narrow `tools.allow`; cache results in the session |
| 11 | `MCP_TLS_ERROR` (`x509: certificate signed by unknown authority`) | Corporate proxy or self-signed cert for an HTTP server | Use a trusted certificate; for loopback dev servers plain `http://127.0.0.1:<port>` is allowed by the client |
| 12 | Server works in the inspector but not in the app | Env differs (app scrubs env vars), or the app's `env` map is missing something the inspector inherited | Copy the required env explicitly into `env` using `${keyring:…}` or `${VAR}` |
| 13 | `MCP_TIMEOUT` on one tool only | Long-running tool (e.g. Playwright screenshot, DB query) | Raise that server's `timeout_ms`; narrow the query; check the server's own logs |
| 14 | Tools list is empty after connect | Server has no tools, or all filtered by `read_only`/`allow`/`deny` | Open the Test result to see the full list and which were filtered; adjust `tools.allow` |
| 15 | Node `ERR_REQUIRE_ESM` / engine errors from an `npx` server | Server requires a different Node version than the system Node | Pin the server package version, or run it via `docker` where a supported runtime is bundled |

---

## 6. What changes in the repo when MCP lands (V2.2)

Per [AGENTS.md](../AGENTS.md), a feature change updates its source-of-truth files in the same change:

| File | Change |
| :--- | :--- |
| `PRD.md` | Promote MCP client + skills (V2.2) to an MVP-referenced spec section; document the tool budget and read-only default. |
| `ARCHITECTURE.md` | Add `apps/server-go/internal/mcp/` (client, stdio + http transports, config loader, OAuth), `apps/web/src/components/settings/McpSettings.tsx`, `apps/web/src/components/modals/McpOAuthDialog.tsx`. |
| `docs/DATABASE.md` | Migration `016_add_mcp_tool_names` — rebuild `tool_calls` CHECK to allow `mcp__*` tool names; optional `mcp_servers` table only if server state is persisted (config stays file-based). |
| `docs/API.md` | `GET /api/v1/mcp/servers`, `POST /api/v1/mcp/servers/{name}/test`, `POST /api/v1/mcp/servers/{name}/oauth/start`, `POST /api/v1/mcp/servers/{name}/oauth/callback`, `PATCH /api/v1/mcp/servers/{name}` (enable / read_only). |
| `docs/SECURITY.md` | Sandbox + env scrubbing + approval contract for MCP tools (mirrors §3). |
| `PLAN.md` | Post-v1 backlog: MCP client + skills — expand into `P…` tasks (config loader → stdio transport → http/OAuth → tool bridge → Settings UI → approval integration → tests). |

---

## 7. Relationship to skills and WebMCP

- **Skills** (`SKILL.md` progressive disclosure) ship together with the MCP client in V2.2 but are not MCP servers — they are Markdown runbooks loaded on demand. No config lives here.
- **WebMCP** (browser-page-registered tools) is not in scope for Mothership Vibe; it belongs to the browser-automation work explicitly skipped in v1 (PRD §3 non-goals).

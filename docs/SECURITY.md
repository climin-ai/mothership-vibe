# Security Model — Mothership Vibe

The security contract for the desktop app: what the agent can touch, what stands between it and your machine, and how secrets move. Sources of truth: `ARCHITECTURE.md` §4.7 (secrets flow), §6.2 (environment variables), the `apps/server-go/internal/{policy,tools,httpapi}` implementations and their tests, and `docs/TESTING.md` §security spot-checks + rows for the MV-001–MV-015 audit fixes.

## 1. Threat model

Mothership Vibe runs a coding agent **on your machine, inside your user account, against folders you open**. The agent (and the model behind it) can:

- read and edit files **only inside the opened workspace** (path jail),
- run shell commands **only when you enabled them** and only inside the kernel sandbox,
- call the network **only through the guarded `web_fetch` tool and outbound provider/GitHub calls** — it cannot open listening sockets or reach your machine's own services through `web_fetch` (SSRF guard),
- never touch provider API keys, GitHub PATs or the master key in plaintext — those live encrypted at rest and are decrypted only in memory inside the Go sidecar.

Out of scope: a hostile operating system, other local users (all sidecars bind loopback under your UID), and a provider that already received your prompts — the provider sees whatever the agent sees, which is why secrets are stripped from context (§3.5) and tool outputs are truncated.

Everything runs locally: **no telemetry, no analytics, no vendor login.** The only outbound traffic is to the LLM provider you configured, the GitHub API when you ship a PR, git pushes with your own credentials, and `web_fetch` targets the agent visits.

## 2. Secrets & transport

### 2.1 Master key (AES-256-GCM)

- **First boot:** the Rust shell creates a random 32-byte master key **in the OS keyring** (D-Bus Secret Service; service `ai.climin.mothership-vibe`, override `VIBE_KEYRING_SERVICE`) together with its creation timestamp. The key never touches disk, argv or the process environment.
- **Handoff:** the supervisor delivers the key to the Go sidecar as the **first stdin JSON bootstrap line** (`{"token", "master_key", "master_key_created_at", …}`); the pipe stays open as a liveness signal (`VIBE_STDIN_LIVENESS=1` fails closed when the bootstrap is missing, malformed, times out, or carries a token shorter than 16 chars).
- **Sealing:** the Go `secrets.Store` encrypts provider API keys and GitHub PATs with AES-256-GCM (envelope `iv:authTag:ciphertext` hex) before they enter SQLite. **The keyring is fail-closed:** without the master key the routes refuse with `SERVICE_UNAVAILABLE` ("Keyring unavailable — API keys cannot be saved") and nothing is stored in plaintext. The smoke asserts the plaintext key never appears anywhere in the DB file's bytes.
- **Readback:** the API never returns plaintext secrets — masked readouts only (`has_api_key` flags); `GET /system` reports `keyring.{available, master_key_created_at, encrypted_secret_count}`.

### 2.2 Loopback transport & tokens

- Both sidecars **bind loopback only** (`127.0.0.1`; the Python config rejects anything else) and every route requires a **per-launch bearer token** (random, ≥ 16 chars). The webview receives the Go token through the Tauri bootstrap; the Go↔Python tokens travel **over stdin, not the environment**, so they do not sit in `/proc/<pid>/environ` (MV-013). Tokens are never logged.
- The Go API validates the **`Host` header** (DNS-rebinding protection) and answers **CORS** only for the Tauri custom-protocol origins; the Vite dev origins (`localhost:5173`) are accepted only when `VIBE_DEV_ORIGINS=1` **and the binary is a debug build** (MV-015).
- **CSP:** the packaged webview runs a restrictive content-security-policy (split `csp`/`devCsp`); no external font/CDN requests — the SPA talks only to the loopback sidecar.

### 2.3 Workspace tokens

A workspace's GitHub token (when you save one for PR shipping) is stored with the same AES-256-GCM envelope, is never returned by the API, and is used server-side for `POST /workspaces/{id}/pr` and PR history only.

## 3. Tool sandbox & approval contract

### 3.1 Path jail (all file tools)

Every path argument resolves against the workspace root; **traversal (`../`), absolute paths, symlinks that escape, hard links and FIFOs are refused** with `blocked: sandbox_violation` (`O_NOFOLLOW` + regular-file checks on reads — security-audit fixes, docs/TESTING.md row 63). `write_file` never creates anything outside the jail, including through symlinked parent directories. `search_code` and `read_file` scrub the environment before spawning `rg`/git.

### 3.2 Shell sandbox (run_command)

`run_command` exists only when **you enabled it** (Settings → Commands; `app_settings.shell_enabled`, default off — the deployment toggle `VIBE_SHELL_ENABLED` seeds the default). When enabled, every command runs inside the kernel sandbox (`internal/tools/sandbox_linux.go`):

- **bwrap**: mount namespaces (ro `/usr`, `/etc`, binaries; private `/dev`, `/proc`; only the workspace bound read-write), `--unshare-net` (no network), tmpfs `/tmp`, and mount masks for `.git/hooks`, `.git/config`, `.env*`, `.envrc`, `.gitconfig`, `hooks.json` (security-audit fixes — docs/TESTING.md row 63);
- **Landlock**: ruleset limited to read+exec on the sandbox root and read-write on the workspace only;
- **seccomp**: classic-BPF filter denying mount/unshare/setns/bpf/ptrace/kexec/module/keyctl and more.

`VIBE_SANDBOX_MODE=auto|off|bwrap` picks the plan; `auto`/`bwrap` **fail closed when bwrap is missing**; engaged layers are probed at startup and reported by `GET /system` (`shell.layers`). On top of the sandbox: a **destructive-command denylist** (`rm -rf /`, `sudo`, fork bombs, disk crushers, …), a **protected-path refusal** (any mention of `hooks.json`, `.envrc`, `.gitconfig`, case-insensitive, in the command), a **cwd jail** and the per-call timeout (1–600 s).

### 3.3 Approval contract (`data-approval`)

When the permission policy (per-session permission mode + ruleset + env guard) answers `ask`, the chat stream **pauses** on a `data-approval` chunk (`{run_id, tool_call_id, tool_name, args, reason, resource_pattern}`) before the tool runs. The UI renders the ApprovalCard; the decision is `POST /runs/{id}/approvals`:

- **Approve** resumes the stream; the tool call runs (sandbox still applies).
- **Deny** resumes with a BLOCKED tool result (`approval_required`); nothing ran.
- **"Remember for session"** persists an exact-match `approval_grants` row (per session + tool + resource pattern) that pre-approves the next identical call; grants are listable/deletable (`GET/DELETE /sessions/{id}/grants`). Grants are exact-match for `run_command`.
- While paused, the server emits SSE comment keep-alive frames (`: keep-alive`, every 10 s) so browsers/intermediaries flush the pending chunk (WebKitGTK otherwise holds the last flushed event back).
- Decisions are delivered exactly once (conflict/404 on replay); a run that ends with a pending approval marks it denied.

### 3.4 Workspace hooks (`hooks.json`)

`hooks.json` in the workspace can run project shell steps inside the same sandbox. Loading is hardened (MV-001): `O_NOFOLLOW`, regular file, 1 MB cap; the file's SHA-256 is the approval identity — the stream pauses on a `hooks` approval (the only tool allowed by migration 018's grant check) naming the hash; editing the file re-prompts. Hooks never load when the shell is disabled or the session is `read_only`; a malformed file fails open (no hooks, logged).

### 3.5 SSRF guard (`web_fetch`)

`web_fetch` resolves the hostname and refuses private, loopback, link-local, CGNAT, multicast, reserved and cloud-metadata addresses (IPv4 and IPv6) — re-checked after DNS resolution — so the agent cannot use the fetch tool to reach your machine's own services or the provider's keys. Fetched content is framed as untrusted data.

### 3.6 Env scrubbing

Processes spawned by tools (`rg`, git, sandboxed shell, hooks) get a scrubbed environment (`ScrubbedEnv`): tool tokens and sidecar secrets are dropped before exec, and stdin-liveness tokens fail closed below 16 chars (MV-013).

## 4. Test coverage map

| Surface | Where |
| :--- | :--- |
| Path jail (traversal/symlink/FIFO/absolute) | `apps/server-go/internal/tools/*_test.go`; docs/TESTING.md §security spot-checks |
| Sandbox layers (bwrap/Landlock/seccomp probes + plan table) | `internal/tools/sandbox_linux_test.go`, `sandbox_linux_internal_test.go` |
| Denylist + env guard + protected paths + cwd jail | `internal/tools/run_command_test.go` |
| Approvals (approve/deny/remember/replay/timeout, hooks gating) | `internal/httpapi/approval_routes_test.go`, `chat_routes_test.go` |
| Host/loopback/token/CORS fail-closed checks | `internal/securitytest/security_test.go`, `internal/httpapi/router_test.go` |
| Secret sealing (ciphertext only, plaintext absent from DB bytes) | `internal/secrets/*_test.go`; `scripts/smoke/phase1_smoke.py` |
| SSRF blocklist | `internal/tools/web_fetch_test.go` |
| PR push hardening (canonical URL, `insteadOf` refusal, repo hooks disabled) | `internal/services/pr_test.go` (security-audit fixes — docs/TESTING.md row 63) |
| Live E2E (packaged app: provider encryption, approvals, revert) | `scripts/smoke/packaged_smoke.py`, `phase5_force_smoke.py` |

Audit trail: the MV-001–MV-015 findings and fixes are documented in docs/TESTING.md row 63.

## Planned hardening and release gates

[Phase 8](../PLAN.md) tracks proposed controls from the local `HARDENING.md`. Verify their implementation before claiming coverage. HD-1 through HD-6 cover Git configuration, bounded preview reads, provider redirects, citation links, release origins and workflow permissions. HD-7 reconciles this document against the implementation. HD-9 records review and CI evidence.

HD-8 gates MCP wiring, including any MCP-backed browser implementation. Require app-owned configuration, scrubbed environments, sandbox enforcement, approval checks, bounded results and untrusted metadata handling. Document and test each condition before enabling it.

Phase 9 requires explicit fallback selection and disclosure that a second provider can receive transcript and file content. Phase 11 requires consent for external embedding requests. Phase 14 must isolate browser state and gate actions in Go.

### Planned skills and plugin boundaries

Phase 15 requires a pinned, reviewed snapshot, a scan bound to its digest and explicit permission to activate updates. Go retains policy decisions. Phase 16 evaluates whether a separate sandbox is justified. See [FR-2 and FR-3](../future-requirements.md).

### Phase 9 verification and review controls (planned)

Treat model-generated checks and all evidence as untrusted. Go resolves allowed checks and enforces sandbox, command approvals, resource limits and path restrictions. Use an isolated candidate, exclude protected paths and clean up on stop. Preserve the Captain’s read-only registry. A selected model grants no additional permissions.

A failed mandatory check, unresolved policy block, missing evidence or failed Captain verdict prevents verified status regardless of score. Bind review to the exact selected changes. Stop on stale evidence and never apply, commit, push or write memory as a consequence of a verdict. Retain the original recipient restrictions when falling back and redact sensitive output before display, storage or transfer.

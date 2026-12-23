# INTEGRATIONS.md — Third-party services in Mothership Vibe

* **Product:** Mothership Vibe — Linux desktop AI coding agent with a multi-agent Force
* **Sources of truth:** `PRD.md`, `ARCHITECTURE.md`, `docs/API.md`, `docs/DATABASE.md`. Where this file conflicts with them, they win and this file is updated.
* **Rule:** every third-party service sits behind a **small Go service layer** (an interface + one concrete implementation) so it can be swapped later. **The SPA never calls a third-party API directly** — it only talks to the loopback Go API (`/api/v1/*`). Secrets never appear in the frontend, in logs, or in `mcp.json`/env files — they are encrypted at rest with the keyring-backed master key.

---

## 1. What the PRD actually needs

Mothership Vibe is a **single-user, local-first desktop app**: no accounts, no server, no payments, no email. The requested categories map to "not applicable" except AI and the GitHub integration:

| Category | Needed? | Why |
| :--- | :--- | :--- |
| **Payments** (Stripe / Razorpay) | **No** | Free MIT desktop app; there is nothing to charge, no subscriptions, no checkout. Adding a payment SDK would violate the local-first, no-telemetry design (PRD §3 Non-Goals). |
| **File storage** (S3 / Supabase Storage) | **No** | All data is local: SQLite + attachments under `VIBE_DATA_DIR`, workspace files on disk. No cloud bucket exists (PRD §5.1 B/E5, ARCHITECTURE §3). |
| **Email** | **No** | No signup, no password reset, no notifications by mail. Desktop notifications are native (Tauri), not email. |
| **Auth provider** | **No** | No login — the OS user is the auth boundary; sidecars use per-launch loopback bearer tokens (ARCHITECTURE §2). |
| **AI / LLM** | **Yes** | OpenAI-compatible chat completions — §2.1 |
| **GitHub** | **Yes** | REST API for PR creation/history — §2.2 |
| **Git remote** | **Yes** | `git push` of the reviewed snapshot branch — §2.3 |
| **OS keyring** | **Yes** | Master key + secret storage (D-Bus Secret Service / KWallet) — §2.4 |
| **MCP servers** | Planned (V2.2) | See [docs/MCP.md](MCP.md) — §3.1 |
| **Auto-update** | Post-v1 | Tauri updater against GitHub Releases — §3.2 |
| **models.dev catalog** | Planned (V2.6) | Model capability/pricing metadata — §3.3 |
| **`web_fetch` targets** | Yes (not an integration) | The tool fetches arbitrary HTTPS URLs with SSRF guards; there is no third-party account or key. |

If the product later needs payments, storage or email, they get added here first with the same service-layer pattern (§4) — never called from the SPA.

---

## 2. Active integrations (v1)

### 2.1 AI — Climin AI Gateway (default) + OpenAI-compatible providers (Fireworks Nexus · custom)

**Why we use it.** Every agent turn, Force worker turn and `/compact` summary is a streaming chat-completions call. **Climin AI Gateway is Mothership Vibe's default AI provider**: one `clm_live_…` key routes across curated coding profiles behind an OpenAI-compatible API (`https://api.climin.ai/v1`, `/v1/chat/completions` + `/v1/models`; the gateway also speaks the Anthropic protocol, which v1 does not use), with zero-retention routing and a usage ledger instead of raw provider bills. The same adapter covers the Fireworks Nexus and Custom presets and any custom `base_url` + key (PRD §5.1 F1).

**Climin AI Gateway specifics**
- Base URL: `https://api.climin.ai/v1` · auth: `Authorization: Bearer clm_live_…` · `GET /v1/models` returns the profiles and models the key's plan allows.
- Routing profiles (model IDs): `climin/code-fast` (**default** — fast routine agent edits), `climin/code-balanced` (large-context coding; plan-tiered 256K/512K/1M), `climin/code-reasoning` (hard debugging / frontier models, strict privacy routing). `climin/code-long-context` is deferred post-MVP upstream.
- Seeded on first boot as `prov_climin` with `is_default = 1`; keys are stored encrypted like every other provider.

**Env variables**
| Name | Set by | Purpose |
| :--- | :--- | :--- |
| `VIBE_DEFAULT_PROVIDER_URL` | Rust shell | First-boot default base URL (`https://api.climin.ai/v1` — Climin AI Gateway) |
| `VIBE_DEFAULT_MODEL` | Rust shell | First-boot default model id (`climin/code-fast`) |

Per-provider API keys are **not** env vars: they are entered in Settings → Providers, encrypted with AES-256-GCM (master key from the keyring) and stored in `providers.api_key_encrypted`. The API never returns them.

**SDK / package.** None — Go standard library `net/http` + `encoding/json` + SSE parsing in `internal/agent/llm.go`. No vendor SDK, so swapping providers is just a `base_url` change.

**Setup (user steps)**
1. Open Settings → **Providers** (or the **Set up provider** modal on first run).
2. **Climin AI Gateway is preselected** (`https://api.climin.ai/v1`) — paste your `clm_live_…` key. Other presets (Fireworks Nexus `https://api.fireworks.ai/inference/v1`, Custom) work the same way.
3. Click **Test & Save**: the Go layer calls `GET {base_url}/models` with the key and caches the model list for 5 minutes (falls back to the static catalog on failure).
4. Pick a model/profile in the composer — `climin/code-fast` is the default; `climin/code-balanced` and `climin/code-reasoning` are the other Climin profiles — plus reasoning effort.

**Backend files that wrap it**
| File | Responsibility |
| :--- | :--- |
| `apps/server-go/internal/agent/llm.go` | `LLMClient` interface + OpenAI-compatible implementation: request build, SSE parse, tool-call deltas, usage |
| `apps/server-go/internal/services/providers.go` | Provider CRUD, live `/models` fetch + cache + catalog fallback, encrypted key handling |
| `apps/server-go/internal/agent/orchestrator.go` | Calls `LLMClient`; retries, step limits, tool loop |
| `apps/server-go/internal/agent/compact.go` | Summarization call through the same `LLMClient` |
| `apps/server-go/internal/httpapi/providers.routes.go` | `GET/POST/PATCH/DELETE /providers`, `GET /providers/{id}/models` |

**Webhooks / retries / idempotency / errors**
- No webhooks (client → server SSE only).
- Retries: `429` and `5xx` are retried with exponential backoff + jitter (max 3 attempts, honoring `Retry-After`); a retry only happens **before** any tool has executed in that step, so a tool is never double-run.
- Idempotency: each turn is a `run` row; tool calls are recorded by `run_id` + `tool_call_id`. Re-sending a prompt after a failed stream starts a new run (safe — no side effects outside tools).
- Errors: provider unreachable → `503 SERVICE_UNAVAILABLE` before the stream starts, or an SSE `error` chunk mid-stream; the UI shows an error toast and keeps the prompt for retry.

**Cost & rate limits.** Usage (`input_tokens`, `output_tokens`, `cache_read_tokens`, `context_tokens`) is recorded per run in `runs`; `cost_usd` stays `0.0` until a pricing table exists. Rate limits are provider-side; the local limiter caps `POST /api/v1/chat` at 30/min and one active run per session. Force runs carry their own `token_ceiling` (soft-warn 80% → hard-stop). Prompt-cache-friendly static/dynamic system prompt split lowers cost.

**Fallback if down.** Add or switch to another provider in Settings — Fireworks Nexus or any custom OpenAI-compatible endpoint share the same `LLMClient`; the static catalog keeps the model picker usable offline; the UI reports `API DOWN` in the status bar and the run is retryable.

**Sandbox / test mode.** `llm.go` is tested against a fake SSE server (`httptest`) that emits scripted text + tool-call deltas — no real API key needed. For a live Climin check, use a test key and `curl -H "Authorization: Bearer clm_live_…" https://api.climin.ai/v1/models`, or the app's **Test & Save** (`GET /api/v1/providers/{id}/models`).

---

### 2.2 GitHub — REST API (Pull Request creation & history)

**Why we use it.** One-click **Commit & Open PR** creates a branch, pushes the reviewed snapshot and opens a GitHub PR; `GET /workspaces/{id}/prs` shows history (PRD §5.1 H2, docs/API.md §5.9–5.10).

**Env variables.** `VIBE_GITHUB_CLIENT_ID` (inherited env; OAuth app client id for the device flow — empty disables device login and leaves the PAT path). The GitHub token is either obtained through the OAuth device flow (`POST /workspaces/{id}/github/device` + `/poll`, with `open_external` in the Rust shell opening the verification page) or pasted as a PAT; in both cases it is stored encrypted (`workspaces.github_pat_encrypted`) with the keyring master key and never returned or logged.

**SDK / package.** None — Go `net/http` + JSON. Endpoints used: `POST https://api.github.com/repos/{owner}/{repo}/pulls`; push uses the `git` CLI (§2.3).

**Setup (user steps)**
1. Create a **fine-grained PAT** on GitHub: repository access only to the target repo, permission **Contents: Read and write** (for push) and **Pull requests: Read and write** (for PRs). Classic PATs need the `repo` scope.
2. In Mothership Vibe: open the workspace → Workspace details → **PAT** → paste and save (stored encrypted).
3. Review a diff card → **Commit & Open PR** → enter title/body → done; the PR URL appears in PR history.

**Backend files that wrap it**
| File | Responsibility |
| :--- | :--- |
| `apps/server-go/internal/services/pr.go` | `PRProvider` interface + GitHub REST implementation: create PR, list PRs, error mapping, pending-PR recovery |
| `apps/server-go/internal/services/diff.go` | Snapshot-bound review (`snapshot_id`), lockfile collapse, 250 KB cap |
| `apps/server-go/internal/services/git.go` | Branch/commit/push via `git` CLI (token injected via env for the push process only) |
| `apps/server-go/internal/services/github_login.go` | GitHub OAuth device flow (start/poll, encrypted workspace token, never returned/logged) |
| `apps/server-go/internal/httpapi/diff.routes.go` | `GET /workspaces/{id}/diff`, `POST /workspaces/{id}/pr`, `GET /workspaces/{id}/prs`, `POST /workspaces/{id}/revert`, `POST /workspaces/{id}/github/device`, `POST .../github/device/poll`, `POST /workspaces/{id}/export/zip` |

**Webhooks / retries / idempotency / errors**
- **No inbound webhooks.** PR status (`open`/`merged`/`closed`) is stored at creation and refreshed on demand when PR history is fetched; no public listener exists (loopback-only app).
- **Idempotency:** `POST /workspaces/{id}/pr` requires the `snapshot_id` from the reviewed diff and accepts an optional `Idempotency-Key` header (10-minute window). A push that succeeded but whose PR call failed leaves a row with `pr_number = NULL, pr_url = NULL` (`pending_pr: true`); retrying with the same `snapshot_id` completes the PR without creating a second commit or branch. Stale or incomplete snapshots → `409 CONFLICT` and a fresh review is required.
- **Retries:** GitHub `5xx`/`429` (honoring `Retry-After`) and transient network errors are retried with backoff (max 3) for the REST call; the `git push` is retried once on a non-fast-forward-safe failure and otherwise surfaced with the recovery state (`pushed-branch` retry payload persisted).
- **Errors:** `401/403` → `POLICY_BLOCKED` (bad or missing PAT), `404` → repo/remote mismatch, `409` → snapshot stale/conflict, `422` → GitHub validation (e.g., no commits between base and head), `503` → GitHub unreachable (retryable).

**Cost & rate limits.** GitHub REST is free; authenticated limits are 5,000 requests/hour (fine-grained PATs have lower per-endpoint limits). Local limiter caps `POST /workspaces/{id}/pr` at 5/min. PR calls are one per ship plus one per history refresh.

**Fallback if down.** The branch and commit are already local after `git push` failure: the UI shows the pushed-branch recovery state with **Retry**, plus the manual command (`git push origin <branch>`) and a link to open the PR manually. Nothing is lost.

**Sandbox / test mode.** Point a test workspace at a **scratch GitHub repo** (e.g., `zvirox/vibe-scratch`) with a fine-grained PAT limited to it; open PRs there and close them. Unit tests use `httptest` to fake the GitHub REST responses (pending PR, 422, 429). Use `gh api repos/{owner}/{repo}/pulls` to inspect results without the app.

---

### 2.3 Git remote (`git push` via the git CLI)

**Why we use it.** The reviewed snapshot is committed to a branch `vibe/<slug>` and pushed to the workspace's remote. Git handles worktrees (Force), diffs, snapshots and push protocol.

**Env variables.** None. Credentials come from the user's git configuration or the keyring-stored PAT injected only into the push subprocess environment (never persisted, scrubbed from other children).

**SDK / package.** `git` CLI (already a prerequisite, SETUP.md §1), executed without a shell.

**Setup.** Ensure `git` is installed and the folder has a `remote` (`git remote -v`). Push auth: either the user's existing git credential helper/SSH agent, or the workspace PAT.

**Backend files that wrap it.** `apps/server-go/internal/services/git.go` (commit, branch, push, worktree ops), `internal/services/snapshots.go` (per-turn tree snapshots + revert), `internal/force/worktree.go` (per-worker worktrees).

**Webhooks / retries / idempotency / errors.** No webhooks. Push is idempotent per branch+commit (re-pushing the same commit is a no-op). Errors: auth failure → `POLICY_BLOCKED` with a hint; non-fast-forward → recovery state with retry; hook rejection → surfaced with the hook output.

**Cost & rate limits.** None (user's remote). Timeouts on push (60 s default) with process-group kill.

**Fallback if down.** Local branch + commit remain; user can push manually from a terminal. The PR flow reports the recovery state.

**Sandbox / test mode.** Unit tests create a temp repo + bare remote (`git init --bare`) and push to it; no network needed. For a real check use the scratch GitHub repo (§2.2).

---

### 2.4 OS keyring — master key & secret storage

**Why we use it.** The 32-byte AES-256-GCM master key must not live on disk. It is created on first boot and stored in the OS keyring (Linux: Secret Service — GNOME Keyring / KWallet; the app runs on KDE/KWallet and GNOME). The master key is handed to the Go sidecar over **stdin only**.

**Env variables**
| Name | Default | Purpose |
| :--- | :--- | :--- |
| `VIBE_KEYRING_SERVICE` | `ai.climin.mothership-vibe` | Keyring service name |
| `VIBE_MASTER_KEY` | keyring-created | Passed to Go over stdin; never env/argv/disk |

**SDK / package.** Rust `keyring` crate in `apps/desktop/src-tauri/src/keyring.rs`; Go `internal/secrets/crypto.go` (AES-256-GCM) + `internal/secrets/keyring.go`.

**Setup.** Nothing to configure on a normal desktop session with a running Secret Service (KWallet on KDE, GNOME Keyring on GNOME). The first launch creates the key; `GET /api/v1/system` reports `keyring.available` and `master_key_created_at`.

**Backend files that wrap it.** `apps/desktop/src-tauri/src/keyring.rs` (get/set/delete + first-boot create), `internal/secrets/crypto.go`, `internal/secrets/keyring.go`, `internal/httpapi/system.routes.go` (`keyring` block).

**Webhooks / retries / idempotency / errors.** None. If the keyring is unavailable, the app **fails closed**: provider keys and PATs cannot be saved, Settings shows the reason, and `/system` reports `available: false`. It never falls back to writing the key to a file.

**Cost & rate limits.** Free, local.

**Fallback if down.** User starts/unlocks KWallet or GNOME Keyring and restarts the app; existing encrypted secrets remain readable once the key is back. There is no plaintext fallback.

**Sandbox / test mode.** `GET /api/v1/system` keyring block; unit tests use an in-memory `SecretStore` implementation behind the same interface.

---

## 3. Planned integrations (post-v1)

### 3.1 MCP servers (V2.2) — see [docs/MCP.md](MCP.md)
Go sidecar acts as MCP client (stdio + Streamable HTTP, OAuth PKCE); config in `~/.config/mothership-vibe/mcp.json`; secrets via `${keyring:NAME}`. Service layer: `apps/server-go/internal/mcp/` (config loader, transports, tool bridge). Same rules: read-only by default, approval for destructive tools, backend-only, sandboxed stdio.

### 3.2 Auto-updater — GitHub Releases (post-v1, Tauri updater plugin)
- **Why:** ship signed updates without a store.
- **Env (build-time):** `TAURI_SIGNING_PRIVATE_KEY`, `TAURI_SIGNING_PRIVATE_KEY_PASSWORD` (CI secret); **runtime:** `VIBE_UPDATE_ENDPOINT` (default `https://github.com/climin-ai/mothership-vibe/releases/latest/download/latest.json`).
- **Package:** `tauri-plugin-updater` (Rust) + `@tauri-apps/plugin-updater` (JS), signature verification required.
- **Backend files:** `apps/desktop/src-tauri/src/updater.rs` + `capabilities/default.json`; the SPA only calls a Tauri command — no direct HTTP.
- **Webhooks:** none. **Retries:** check on launch + manual "Check for updates" (exponential backoff on failure). **Errors:** 404/no-release → "up to date"; signature mismatch → refuse install.
- **Cost/limits:** GitHub Releases is free; download only on user action (no auto-download in background by default).
- **Fallback:** manual download from Releases; the app keeps working offline.
- **Test:** publish a pre-release with a higher version and `latest.json`; run with the updater endpoint pointed at a local file server.

### 3.3 `models.dev` catalog (V2.6)
- **Why:** live capabilities, context windows and pricing per model (PRD §5.2 V2.6).
- **Env:** `VIBE_MODELS_CATALOG_URL` (default `https://models.dev/api.json`).
- **Package:** none — Go `net/http`, cached on disk (`VIBE_DATA_DIR/cache/models.json`, 24 h TTL).
- **Backend files:** `internal/services/provider-models.go` (`ModelCatalog` interface; live provider `/models` first, `models.dev` second, static catalog fallback).
- **Retries/errors:** one retry, then serve the cached copy; never blocks the UI.
- **Cost/limits:** free public JSON; one request per day.
- **Test:** point `VIBE_MODELS_CATALOG_URL` at a fixture file; unit test with `httptest`.

---

## 4. Service-layer pattern (how to keep everything swappable)

1. **One interface + one implementation per service**, defined next to the consumer in Go:
   - `LLMClient` — `StreamChat(ctx, req) (stream, error)` in `internal/agent/llm.go`
   - `PRProvider` — `CreatePR`, `ListPRs` in `internal/services/pr.go`
   - `VCS` — `Diff`, `Commit`, `Push`, `Snapshot`, `Revert`, `Worktree*` in `internal/services/git.go`
   - `SecretStore` — `Get/Set/Delete` in `internal/secrets/keyring.go`
   - `ModelCatalog` — `Models(ctx, provider)` in `internal/services/provider-models.go`
   - `AutomationClient` — loopback Python sidecar in `internal/automation/client.go`
2. **HTTP handlers never touch third-party clients directly** — routes validate input, call a service, map errors to the standard envelope (`docs/API.md` §1.3).
3. **Secrets are resolved at the service boundary** (decrypt with master key, or read from keyring) and never leave it: no logs, no responses, no child-process env except the specific subprocess that needs it.
4. **Timeouts on every outbound call** (`context.WithTimeout`), retries only for idempotent or pre-side-effect operations, honoring `Retry-After`.
5. **Swapping a service** = new implementation of the interface + a setting; no SPA changes and no API contract changes.

### Backend file map (never call from the frontend)

| Third-party service | Backend wrapper files | Frontend contact |
| :--- | :--- | :--- |
| LLM API | `internal/agent/llm.go`, `internal/services/providers.go`, `internal/agent/orchestrator.go` | SPA → `POST /api/v1/chat` only |
| GitHub REST | `internal/services/pr.go`, `internal/httpapi/diff.routes.go` | SPA → `POST /api/v1/workspaces/{id}/pr` |
| git remote | `internal/services/git.go`, `internal/services/snapshots.go`, `internal/force/worktree.go` | SPA → `/api/v1/workspaces/{id}/*`, `/api/v1/force/*` |
| OS keyring | `apps/desktop/src-tauri/src/keyring.rs`, `internal/secrets/*` | SPA → `keyring_status` command (status only) |
| MCP servers (V2) | `internal/mcp/*` | SPA → `/api/v1/mcp/*` |
| Auto-updater (post-v1) | `apps/desktop/src-tauri/src/updater.rs` | SPA → Tauri command only |

The SPA's only network targets are `http://127.0.0.1:<api-port>` (bearer token) and Tauri commands. `web_fetch` content is fetched by Go and returned as untrusted data — the webview never fetches external URLs.

---

## 5. Error handling, retries, idempotency at a glance

| Service | Retry policy | Idempotency mechanism | Error mapping |
| :--- | :--- | :--- | :--- |
| LLM API | 429/5xx, 3 attempts, backoff + `Retry-After` (pre-tool only) | `run_id` per turn; tool calls keyed by `tool_call_id` | 503 before stream / SSE `error` chunk mid-stream |
| GitHub REST | 5xx/429/network, 3 attempts | `snapshot_id` binding + optional `Idempotency-Key`; pending-PR row retry | 403 PAT → `POLICY_BLOCKED`, 409 stale, 422 validation, 503 unreachable |
| git push | 1 retry on transient failure | same commit/branch re-push is a no-op | recovery state with Retry + manual command |
| Keyring | none | first-boot create is check-then-create | fail closed, `keyring.available: false` |
| MCP (V2) | handshake 1 retry | server name + tool name namespaced | `MCP_*` codes (docs/MCP.md §5) |
| Updater (post-v1) | check retry with backoff | signature-verified artifact + version compare | refuse on signature mismatch |

## 6. Testing summary

| Integration | How to test without production credentials |
| :--- | :--- |
| LLM API | `httptest` fake SSE server in Go tests; live check via `GET /providers/{id}/models` with a test key |
| GitHub REST | `httptest` fakes for 201/409/422/429/pending; live check on a scratch repo with a repo-scoped fine-grained PAT |
| git push | temp repo + `git init --bare` remote in tests; scratch repo live |
| Keyring | in-memory `SecretStore` in tests; `GET /api/v1/system` `keyring` block live |
| MCP (V2) | `@modelcontextprotocol/inspector` + `server-everything` (docs/MCP.md §4) |
| Updater (post-v1) | local file server with a pre-release `latest.json` |

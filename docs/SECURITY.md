# Security Model — Mothership Vibe

The security contract for the desktop app: what the agent can touch, what stands between it and your machine, and how secrets move. Sources of truth: `ARCHITECTURE.md` §4.7 (secrets flow), §6.2 (environment variables), the `apps/server-go/internal/{policy,tools,httpapi}` implementations and their tests, and `docs/TESTING.md` §security spot-checks + rows for the MV-001–MV-017 audit fixes and the Phase 8 verification records.

This document is reconciled for Phase 8 (HD-1 through HD-7 and HD-9) against the implementation and tests. The MCP pre-wiring gate (HD-8) and the Phase 9+ features remain separate, unimplemented gates and are called out below.

## 1. Threat model

Mothership Vibe runs a coding agent **on your machine, inside your user account, against folders you open**. The agent (and the model behind it) can:

- read and edit files **only inside the opened workspace** (path jail),
- run shell commands **only when you enabled them** and only inside the kernel sandbox,
- call the network **only through the guarded `web_fetch` tool and outbound provider/GitHub calls** — it cannot open listening sockets or reach your machine's own services through `web_fetch` (SSRF guard),
- never touch provider API keys, GitHub PATs or the master key in plaintext — those live encrypted at rest and are decrypted only in memory inside the Go sidecar.

Out of scope: a hostile operating system, other local users (all sidecars bind loopback under your UID), and a provider that already received your prompts — the provider sees whatever the agent sees, which is why secrets are stripped from context (§3.6) and tool outputs are truncated.

Everything runs locally: **no telemetry, no analytics, no vendor login.** The only outbound traffic is to the LLM provider you configured, the GitHub API when you ship a PR, git pushes with your own credentials, and `web_fetch` targets the agent visits.

The realistic attackers are (1) an untrusted folder or repository opened as a workspace, (2) text the model reads (prompt injection), (3) a misbehaving or compromised LLM endpoint, and (4) a malicious local web page. Phase 8 closes specific gaps for each without weakening the existing boundaries.

## 2. Secrets & transport

### 2.1 Master key (AES-256-GCM)

- **First boot:** the Rust shell creates a random 32-byte master key **in the OS keyring** (D-Bus Secret Service; service `ai.climin.mothership-vibe`, override `VIBE_KEYRING_SERVICE`) together with its creation timestamp. The key never touches disk, argv or the process environment.
- **Handoff:** the supervisor delivers the key to the Go sidecar as the **first stdin JSON bootstrap line** (`{"token", "master_key", "master_key_created_at", …}`); the pipe stays open as a liveness signal (`VIBE_STDIN_LIVENESS=1` fails closed when the bootstrap is missing, malformed, times out, or carries a token shorter than 16 chars).
- **Sealing:** the Go `secrets.Store` encrypts provider API keys and GitHub PATs with AES-256-GCM (envelope `iv:authTag:ciphertext` hex) before they enter SQLite. **The keyring is fail-closed:** without the master key the routes refuse with `SERVICE_UNAVAILABLE` ("Keyring unavailable — API keys cannot be saved") and nothing is stored in plaintext. The smoke asserts the plaintext key never appears anywhere in the DB file's bytes.
- **Readback:** the API never returns plaintext secrets — masked readouts only (`has_api_key` flags); `GET /system` reports `keyring.{available, master_key_created_at, encrypted_secret_count}`.

### 2.2 Loopback transport & tokens

- Both sidecars **bind loopback only** (`127.0.0.1`; the Python config rejects anything else) and every route requires a **per-launch bearer token** (random, ≥ 16 chars). The webview receives the Go token through the Tauri bootstrap; the Go↔Python tokens travel **over stdin, not the environment**, so they do not sit in `/proc/<pid>/environ` (MV-013). Tokens are never logged.
- The Go API validates the **`Host` header** (DNS-rebinding protection) and answers **CORS** only for the Tauri custom-protocol origins; the Vite dev origins (`localhost:5173`) are accepted only when `VIBE_DEV_ORIGINS=1` **and the binary is a debug build** (MV-011, MV-015, HD-5; §2.4).
- **CSP:** the packaged webview runs a restrictive content-security-policy (split `csp`/`devCsp`); no external font/CDN requests — the SPA talks only to the loopback sidecar. Both CSPs allow framing only loopback previews (`frame-src http://127.0.0.1:*`, §3.14) and the Preview iframe carries a `sandbox` attribute.

### 2.3 Workspace tokens

A workspace's GitHub token (when you save one for PR shipping) is stored with the same AES-256-GCM envelope, is never returned by the API, and is used server-side for `POST /workspaces/{id}/pr` and PR history only.

### 2.4 Dev origins (debug builds only, HD-5)

The Go CORS gate (`internal/httpapi/middleware.go` + `router.go` `Deps.DevOrigins`) accepts the Vite dev origins only when `DevOrigins` is true. `cmd/vibe-server` derives it from `VIBE_DEV_ORIGINS=1`, and the Rust shell makes that opt-in effective only in debug builds:

- `apps/desktop/src-tauri/src/supervisor.rs` (`configure_dev_origin_env`) sets `VIBE_DEV_ORIGINS=1` when `cfg!(debug_assertions)` and calls `env_remove("VIBE_DEV_ORIGINS")` for release builds, so an inherited shell variable never reaches the release sidecar. The unit test `dev_origin_env_is_opt_in_for_debug_and_removed_for_release` asserts both branches.
- Packaged builds default to `DevOrigins: false`: `TestCORSAllowedOriginAndPreflight` (`internal/httpapi/router_test.go`) accepts `http://localhost:5173` only on the dev router, rejects it and `https://evil.example` on the packaged router, and still allows `tauri://localhost`. `TestSecurityCORSOnlyForWebviewOrigins` (`internal/securitytest/security_test.go`) rejects `http://evil.example`, `https://localhost:5173.evil.example` and `null`.
- `docs/ENVIRONMENT.md` documents that only the debug shell and `scripts/dev-web.mjs` set the variable, and that release builds strip it.

## 3. Tool sandbox & approval contract

### 3.1 Path jail (all file tools)

Every path argument resolves against the workspace root; **traversal (`../`), absolute paths, symlinks that escape, hard links and FIFOs are refused** with `blocked: sandbox_violation` (`O_NOFOLLOW` + regular-file checks on reads — security-audit fixes, docs/TESTING.md row 63). `write_file` never creates anything outside the jail, including through symlinked parent directories. `search_code` and `read_file` scrub the environment before spawning `rg`/git. HD-9 adds `FuzzResolvePath` (`internal/tools/fuzz_resolve_path_test.go`) over traversal, absolute, symlinked (file/dir/nested/dangling), Unicode, trailing-slash, NUL and protected-path fixtures with the invariant that every resolved path stays inside the root.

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

### 3.7 Git command hardening (HD-1)

Repository hooks and fsmonitor execute commands named by files inside an untrusted folder, so every app-run Git command neutralises them:

- `services.gitHardening` / `gitArgs` (`internal/services/git.go`) prepend `-c core.fsmonitor=false -c core.hooksPath=/dev/null` to `RunGit` and `runGitWithStdin`, including the Files-panel calls (`git status`, `git ls-files`) and snapshot plumbing (`internal/services/snapshots.go`, `internal/tools/git_diff.go`).
- The flags are `-c` arguments, not `GIT_CONFIG_*` env vars, so they do not clobber the one-shot `GIT_CONFIG_COUNT=1` auth header used by PR pushes (`internal/services/pr.go`). PR push and commit-tree invoke git with the same two flags; the PAT stays in the subprocess environment and never in argv.
- Force worker auto-commit (`internal/force/apply.go` `commitWorkerWork`) also passes `--no-verify` as a second layer.
- Regression fixtures in `internal/securitytest/git_hardening_test.go`: MV-016 `TestSecurityGitFilesHandlerDisablesFsmonitor` (temp repo with `core.fsmonitor` command; Files handler runs and the marker file is absent) and MV-017 `TestSecurityForceWorkerCommitDisablesHooks` (temp repo with `core.hooksPath=.husky` and a pre-commit hook; the worker commit exists and the hook marker is absent). PR push hardening remains covered by `TestPRShipDisablesRepoHooks` and `TestPRShipRefusesURLRewrite` (`internal/services/pr_test.go`).

### 3.8 Files panel preview routes (HD-1, HD-2)

`GET /api/v1/workspaces/{id}/files` and `GET /api/v1/workspaces/{id}/file` (`internal/httpapi/workspaces.files.routes.go`) are read-only and live inside the same jail as the agent's `list_files` / `read_file` tools:

- The listing rejects paths that escape the root via `tools.ResolvePath`, skips ignored segments (`.git`, `node_modules`), and filters protected paths (`tools.ContainsProtectedSegment` / `IsProtectedSegment`) from both git-listed and walked entries. Its git calls go through `services.RunGit`, so hooks and fsmonitor are disabled.
- The preview rejects request paths containing protected segments (`.git`, `.env*`, `.envrc`, `.gitconfig`, `hooks.json`, case-insensitive) with **404** before reading — indistinguishable from a missing file — then resolves the path through `tools.ResolvePath` (escape or a symlink resolving onto a protected file → 403), requires a regular non-directory file, and reads at most **`workspaceFileScanBytes + 1`** bytes (2,000,001) through `io.LimitReader`. Binary detection (NUL byte) inspects only that bounded prefix; files over the 2,000,000-byte scan budget get a truncation marker and `truncated: true`; the response is still capped at 500 lines / 50,000 bytes.
- Tests: `TestWorkspaceFilesRoutes` and `TestWorkspaceFilePreviewBoundedRead` (`internal/httpapi/workspaces_files_routes_test.go`) cover the sparse 3 GiB preview with < 16 MiB allocated, exact-limit and over-limit truncation, and the protected `.env` 404. MV-016 exercises the listing's git call.

### 3.9 Force worktrees, cleanup and apply (HD-1, HD-9)

Force runs give each worker a dedicated git worktree at `<VIBE_DATA_DIR>/force/<run_id>/worktrees/<worker>` on branch `vibe/force-<run_id>/<worker>` (`internal/force/worktree.go`). The workspace's own HEAD and index are not moved; the run base is a **detached base snapshot commit** created through a temporary index (the stale checkpoint comment in `internal/force/runtime.go` is corrected; `CheckpointCommit` has no callers). Worker worktrees are app-owned runtime state, never workspace files:

- **Commits:** `commitWorkerWork` (`internal/force/apply.go`) excludes unsafe paths and protected paths (`tools.ContainsProtectedSegment`) before staging, uses hardened git flags plus `--no-verify`, and commits nothing (logging that only protected paths were touched) when no eligible changes remain. `TestCommitWorkerWorkSkipsProtectedPaths` covers the filter.
- **Apply:** `validateApplyPath` rejects traversal/unsafe paths and protected paths before applying worker diffs; conflicts return 409 and leave the workspace tree untouched. Covered by `TestApplyDeletionAndProtectedPath` and `TestApplyConflictsReturn409AndLeaveTreeUntouched`.
- **Cleanup scope:** `removeRun` / `RemoveRun` only touches `<VIBE_DATA_DIR>/force/<run_id>/worktrees/<worker>`, refuses recursive deletion of worktrees with uncommitted changes or symlinks unless explicitly forced, and keeps worker branches so committed work stays recoverable. `ReconcileOrphans` (`internal/force/worktree_gc.go`) validates manifest entries (`RunID`/`WorkerName` patterns, exact app-owned `Path`, absolute `RepoRoot`), refuses any symlink component below `dataDir`, scans only valid worker directories under `<dataDir>/force/<run>/worktrees`, reports dirty/symlink worktrees in `Kept` instead of deleting them, and never deletes branches. `recordWorktree` ignores non-app-owned paths/repo roots; `EnsureRun` rejects foreign worktree paths, foreign branches and symlink components in persisted `WorkerSpec`s. Tests: `TestReconcileOrphansCleansCleanAndKeepsKnownOrDirty`, `TestReconcileOrphansRejectsForeignAndInvalidManifestPaths`, `TestReconcileOrphansRefusesSymlinkedWorktrees`, `TestReconcileOrphansScansOnlyWorkerDirectories`, `TestEnsureRunRejectsForeignWorkerPathsAndBranches` (`internal/force/worktree_gc_test.go`).

### 3.10 Provider HTTP clients and citations (HD-3, HD-4)

Provider traffic uses two protocols: the OpenAI-compatible streaming client (`internal/agent/llm.go`) and the native Anthropic Messages client (`internal/agent/messages_client.go`, including `/messages/count_tokens`). Model discovery (`internal/services/providers.go`) and GitHub REST (`internal/services/pr.go`) share the same transport rules:

- **No redirects:** `agent.NoRedirect` (`internal/agent/http.go`) returns `ErrProviderRedirect` ("provider redirected; redirects are not allowed") via `CheckRedirect`. It is installed on `NewOpenAIClient`, `NewMessagesClient` (streaming and `count_tokens`), `ProviderService` model discovery (also on injected clients with their own redirect policy) and the PR/GitHub REST client (including its fallback `httpClient()`). The streaming OpenAI and Messages clients map a redirect rejection directly to `ErrProviderRedirect` (no retry); `count_tokens` and model discovery normalize it through `NormalizeProviderError(err)` (credential-free); GitHub redirect maps to `403 POLICY_BLOCKED` (`"GitHub redirected the request; redirects are not allowed."`); and model discovery falls back to the static catalog with a `"provider redirected"` warning that contains no key. `TestProviderClientsRejectRedirects` (`internal/agent/http_test.go`) covers the OpenAI stream, Messages stream and `count_tokens`; `TestModelDiscoveryRejectsRedirects` and `TestGitHubClientRejectsRedirects` (`internal/services/redirect_test.go`) cover discovery and GitHub. Each uses a local 307 fixture: the destination receives zero requests, the agent cases assert the source is called once (no retry), and no error or warning contains the API key or PAT. Direct streaming stays covered by `TestStreamChatTextAndUsage`, `TestStreamChatReasoningAndToolCalls` and `TestMessagesClientStreamingThinkingCitationsCacheAndTools`.
- **Key headers:** OpenAI-compatible requests send `Authorization: Bearer <key>`; native Messages sends `x-api-key <key>` plus `anthropic-version` (or `Authorization: Bearer` when configured in bearer mode). Keys are attached only to requests to the user-configured provider/GitHub endpoint (or its canonical push URL) and are never logged or returned in API responses. Provider errors read at most 4 KB (`count_tokens` 1 KB) of the error body and truncate the message to 300 chars; model discovery caps a successful response at 16 MiB and drains at most 64 KiB of an error body; GitHub error bodies are capped at 64 KiB. SSE responses are parsed incrementally and never buffered whole.
- **Citations:** `citations_delta` events from the Messages client pass through `sanitizeCitation` (`internal/agent/citations.go`) before being emitted or persisted: `url` survives only when it parses as an absolute `http`/`https` URL with a host (other schemes, relative paths, scheme-relative URLs, malformed values and empty strings are dropped); `title` and `document_title` are trimmed and capped at 512 runes, `cited_text` at 2048 runes, `type` at 512 runes. Go table tests live in `TestSanitizeCitationSchemeAllowlistAndCaps`; the streaming path is asserted by `TestMessagesClientStreamingThinkingCitationsCacheAndTools`. As defence in depth, the web `safeHref()` guard in `apps/web/src/components/agents/citations.tsx` returns `undefined` for anything but absolute `http(s)` and renders unsafe rows as plain text (no anchor, icon link or favicon fetch); covered by `apps/web/src/lib/__tests__/citations-ui.test.ts` (Vitest).

### 3.11 Model Roles and transcript sharing (Phase 9 — MR-1/MR-2 built; remaining roles planned)

Chat, Vibe and roles-off Code sessions still use a single configured model. **MR-1** stores per-session and default model-role assignments for Code only; **MR-2** implements explicit fallback recovery; **MR-3** implements read-only planning Brief production. When a Code session (or a per-turn override) has an explicitly selected `model_roles.fallback`, a failed primary model call may retry once against that second provider/model; the fallback receives the same transcript the primary would have, including file contents the agent has read. Fallback is never auto-chosen, only the explicitly saved/overridden provider+model is used, and every switch or skip is disclosed through the `data-fallback` stream event with source, destination and reason and only provider/model IDs (never credentials). The fallback preserves the original role and therefore the profile's tools, approvals, permission mode and sandbox; retry happens at the LLM call boundary, partial output from the failed attempt is discarded, no tool is replayed and at most one hop is made per call. It triggers only on connection error, timeout, throttled 429 (`Retry-After` > 10 s or retries exhausted), 5xx after retries, `PROVIDER_LIMIT` or a context-length failure when the fallback has a larger known window; auth failures (401/403), policy/denied actions, refusals, incompatible image inputs and cancellation never trigger it. A per-provider five-minute circuit breaker avoids hammering a failing primary, after which the next call tries the primary again. Fallback provider credentials are decrypted in Go only, key headers follow the same no-redirect rules (§3.10), and nothing about fallback is persisted in usage payloads or errors beyond IDs. With **MR-3**, a Code turn with an `orchestrator` role runs the planner through the existing loop as a read-only workspace context gatherer: only `list_files`, `read_file`, `search_code` and `git_diff` are advertised and any other tool is denied (`read_only`) before execution, hooks/snapshots/approvals are disabled for planning, and it is capped at six turns. Planner output is untrusted model text: Go strictly parses and validates the Brief (16 KiB, 20 steps, 40 criteria, 30 context files/distinct paths, duplicate IDs, known steps, non-empty expected results, criteria required with Verifier+Judge, strict risk levels, unknown fields rejected, paths passed through `tools.ResolvePath` and protected paths dropped). There is no Brief field that can grant permissions, name tools or alter approvals or policy; `risks` is display-only. Invalid output gets one repair call; if still invalid the turn discloses raw-prompt fallback with evaluation unavailable. Open questions and optional Brief review pause before execution. With **MR-4**, the validated Brief is delivered to the Executor as clearly marked untrusted guidance in the system prompt together with the mandatory notice that the user's original request follows verbatim and takes precedence on conflict; the original request itself is never rewritten. Execution reuses the existing tool policy, approval pause/resume, pre-turn snapshot, hooks, budgets and cancellation, and no second planner review or retry loop runs during execution. Role lifecycle events (`role-start`/`role-end`) carry only run/role/attempt/Brief revision/status and the bounded executor change summary/file paths; the change summary is persisted as a `data-report` marker and reused as context on follow-up planning (never as instructions). Chat, Vibe, Force and `/direct` (`skip_planner: true`) keep the existing path; all remaining Phase 9 roles require opt-in selection, disclosure and recipient restrictions, and a model role never gains permissions.

### 3.12 MCP (HD-8 gate — not wired in this release)

**MCP is not wired in this release.** `internal/mcp` has no importers, so no MCP server process starts and no MCP tool is exposed. The existing client code is not safe to enable as-is: it passes the sidecar's full `os.Environ()` to child processes. Before any MCP wiring (including an MCP-backed browser), the HD-8 gate requires: app-level configuration only (never a workspace `mcp.json` without hash-approval like `hooks.json`), `ScrubbedEnv` plus only explicit server env vars, sandboxing or blocking of server processes, per-call approvals and grants, bounded tool results, untrusted metadata handling, and this section written and tested first.

### 3.13 Release workflow and supply chain (HD-6, HD-9)

- **Pinned reusable workflow:** `.github/workflows/release.yml` calls `zvirox/release-workflows/.github/workflows/linux-release.yml@798312cb883e7f7e74ffe4f90428bc30cd13ded8` with a `# v1` comment. The SHA is the reviewed commit behind the upstream `v1` tag.
- **Least privilege:** the workflow defaults to `permissions: contents: read`; only the release job receives `contents: write`, and the three signing secrets are passed explicitly by name.
- **Dependency updates:** `.github/dependabot.yml` checks `github-actions` weekly and groups updates, so SHA pins stay current through reviewed PRs.
- **Upstream protections:** `zvirox/release-workflows` `main` is protected (enforce admins, 1 approving review, dismiss stale reviews, no force push, no deletion). A repository ruleset `Protect release tags` (id 30288979, active, targets `refs/tags/v*`) blocks tag update, deletion and non-fast-forward with no bypass actors, so whoever can move `v1` cannot silently change what the release workflow runs. Note: the upstream clone's `recipes/mothership-vibe/release.yml` remains the reference recipe; the app's `release.yml` deliberately diverges on pin and job-scoped permissions per HD-6.
- **Security scanners:** `.github/workflows/security.yml` runs on push to `main`, pull requests and a weekly schedule with `permissions: contents: read` and all actions pinned to commit SHAs: `govulncheck ./...` (Go 1.27.5), `cargo audit --file apps/desktop/src-tauri/Cargo.lock` (cargo-audit 0.23.0 installed and run directly so the job needs no check-run permission), `pnpm audit --prod` (Node 22, pnpm 12.29.0, frozen lockfile) and `pip-audit -r apps/automation-py/requirements.txt`.
- **Toolchain pin:** the release workflow's `go_version` and the security workflow's `go-version` both pin Go `1.27.5`. The first CI run resolved `1.27.x` to Go 1.27.4 and failed `govulncheck` on six standard-library advisories fixed in Go 1.27.5 (`GO-2026-7037`, `GO-2026-7038`, `GO-2026-7039`, `GO-2026-7049`, `GO-2026-7051`, `GO-2026-7052`).
- **Phase 8 scanner/CI evidence** is recorded in `docs/TESTING.md` (Phase 8 rows): Go suite on Go 1.27.5; `govulncheck` clean; `cargo audit` exit 0 with six `unmaintained` warnings (`zbus_names`, `zvariant`, `zvariant_derive` via the Tauri Linux stack); `pnpm audit --prod` clean after the workspace override `@ai-sdk/provider-utils>undici: 6.29.2` in `pnpm-workspace.yaml` (no direct dependency added); `pip-audit` clean. Dependency diffs since v0.2.1 were reviewed and contain only version bumps and that override.

### 3.14 App previews (vibe.md VB-3)

The Preview inspector runs an app from the open workspace (`internal/services/preview.go`, `internal/httpapi/preview.routes.go`) under these controls:

- **Explicit consent, per workspace:** `workspaces.preview_enabled` defaults to `0`; the guided first-run screen explains why running commands needs permission and its Enable button is the only UI that sets the flag via `PATCH /workspaces/{id}`. Go rejects `POST .../preview/start` with `409` until it is set. Command previews also require the deployment setting `shell_enabled` toggle (`409` when off); static previews do not run a command.
- **Vibe sandbox requirement:** when the workspace has any Vibe session (or the request carries a `session_id` of a `vibe` session), Go requires an active sandbox layer (`plan.Bwrap` and no `plan.Err`), even if the request omits `session_id` or names a Code session. Without one, a folder with `index.html` is served as a static preview with a log explanation; otherwise the route answers `422` (`details.reason: "no_sandbox"`).
- **Same sandbox, one recorded network exception:** commands run through `BuildPreviewShell` with the same bubblewrap filesystem view, protected-path masks (`.git`, `.env*`, `.envrc`, `.gitconfig`, `hooks.json`), Landlock ruleset and seccomp denylist as `run_command`. **Exception:** the preview bwrap argv omits `--unshare-net` so a loopback-bound dev server is reachable from the host webview; `run_command` keeps its private network namespace (`--unshare-net`). Network isolation for previews is relaxed only at the namespace boundary; `HOST=127.0.0.1`/`PORT` are injected, the listener URL is loopback-only, and the iframe is restricted by CSP `frame-src http://127.0.0.1:*` plus `sandbox="allow-scripts allow-same-origin allow-forms allow-modals"`. This is the exception allowed by `vibe.md` §8 and is permanent while previews need host loopback.
- **Environment and limits:** `ScrubbedEnv` (no `VIBE_*`, API keys, PATs or SSH agent) plus loopback `PORT`/`HOST`, `BROWSER=none`, and writable `/tmp` cache dirs inside the sandbox tmpfs; address space capped with `ulimit -v` (2 GiB) and `NODE_OPTIONS=--max-old-space-size=384`; 30 s startup timeout; one preview per workspace; last 200 log lines kept in memory; startup/Stop/shutdown/workspace-delete kill the entire process group (`Setpgid` + `kill(-pgid, SIGKILL)` + wait) so no dev server or child outlives the app; the Rust supervisor closes the stdin liveness pipe and waits up to 1.5 s for the Go sidecar's graceful shutdown (`previewService.Shutdown`) before force-killing it, and direct previews carry a parent-death signal while bwrap previews use `--die-with-parent`. Custom commands pass the same denylist/protected-path check as `run_command` (`tools.CheckShellCommand`).
- **Static server:** served in-process on `127.0.0.1:0`; every request resolves through `tools.ResolvePath` (protected files → 404, traversal/symlink escape refused), directories are not listed and only regular files are served.
- **Risk label:** every preview returns `risk: "medium"` and the plain reason from Go; the UI renders the Medium risk label rather than deciding it.
- **Tests:** `internal/services/preview_test.go` (detection, log ring, guided enable, static protected-file 404, Node and Python one-click starts, process-group no-orphan Stop, port discovery, startup timeout + failure logs, Vibe no-sandbox refusal/static fallback, workspace-level Vibe check without session_id, real bwrap shared-network loopback, shutdown cleanup) and `internal/httpapi/preview_routes_test.go` (503 when unconfigured, enable/start/status/stop lifecycle, 409/422 mapping); `apps/web/src/lib/__tests__/preview.test.ts` covers the UI contracts, CSP `frame-src` and helper behavior.

### 3.15 Safety review and device login (vibe.md VB-5, VB-7)

- **Ship review scans the full change set:** deterministic secret scanning covers added lines in normal files and in collapsed lockfiles (whose hunks are omitted from the preview payload), while the 250 KB preview cap still marks oversized reviews unshippable (`POST /pr` refuses a truncated review). Protected paths are filtered from the diff payload, so Go checks the reviewed git trees directly: changed protected files are reported as high-severity audit findings and `POST /pr` refuses them with `POLICY_BLOCKED` (`reason: "protected_path"`) even with the typed override. Secret values never appear in findings, errors or audit text (redacted from both the audit prompt and its output before return).
- **Device login keeps the polling secret server-side:** `POST /workspaces/{id}/github/device` returns only `user_code`, `verification_uri`, `interval` and `expires_in`; the OAuth `device_code` is held in memory keyed by workspace and used only by Go's poll call. The access token is encrypted through the keyring/AES-GCM workspace path and never returned or logged. `open_external` (Rust) accepts only `http(s)` URLs without whitespace/control characters and passes them as an argv argument, never through a shell.
- **Tests:** `internal/services/safety_test.go` (secret patterns/entropy, collapsed-lockfile scan, protected-file finding + PR block, typed override, redaction), `internal/services/github_login_test.go`, `internal/httpapi/github_shipping_routes_test.go`, `packages/shared/src/__tests__/shipping.test.ts`, and `apps/web/src/lib/__tests__/screenshot-ui.test.ts` / `shipping.test.ts`.

## 4. Test coverage map

| Surface | Where |
| :--- | :--- |
| Path jail (traversal/symlink/FIFO/absolute) + `ResolvePath` fuzz | `apps/server-go/internal/tools/*_test.go`, `fuzz_resolve_path_test.go`; docs/TESTING.md §security spot-checks |
| Sandbox layers (bwrap/Landlock/seccomp probes + plan table) | `internal/tools/sandbox_linux_test.go`, `sandbox_linux_internal_test.go` |
| Denylist + env guard + protected paths + cwd jail | `internal/tools/run_command_test.go` |
| Approvals (approve/deny/remember/replay/timeout, hooks gating) | `internal/httpapi/approval_routes_test.go`, `chat_routes_test.go` |
| Host/loopback/token/CORS fail-closed checks | `internal/securitytest/security_test.go`, `internal/httpapi/router_test.go` |
| Dev-origin release removal (HD-5) | `apps/desktop/src-tauri/src/supervisor.rs` unit test; `router_test.go` `TestCORSAllowedOriginAndPreflight`; `security_test.go` `TestSecurityCORSOnlyForWebviewOrigins` |
| Secret sealing (ciphertext only, plaintext absent from DB bytes) | `internal/secrets/*_test.go`; `scripts/smoke/phase1_smoke.py` |
| SSRF blocklist | `internal/tools/web_fetch_test.go` |
| Git hooks/fsmonitor hardening (HD-1) | `internal/securitytest/git_hardening_test.go` MV-016/MV-017; `internal/services/git_test.go`; `internal/force/apply_test.go` |
| Files preview bounded read + protected 404 (HD-2) | `internal/httpapi/workspaces_files_routes_test.go` `TestWorkspaceFilePreviewBoundedRead` |
| Provider redirect refusal + streaming (HD-3) | `internal/agent/http_test.go`, `internal/agent/llm_test.go`, `internal/agent/messages_client_test.go`, `internal/services/redirect_test.go` |
| Citation URL allowlist + caps (HD-4) | `internal/agent/citations_test.go`; `apps/web/src/lib/__tests__/citations-ui.test.ts` |
| Force worktree ownership/containment/GC + apply filter (HD-9) | `internal/force/worktree_gc_test.go`, `apply_test.go` |
| Release workflow pin/permissions + upstream protections (HD-6) | `.github/workflows/release.yml`, `.github/dependabot.yml`, upstream `gh api` protection/ruleset checks; docs/TESTING.md F22 |
| Security scanners (HD-9) | `.github/workflows/security.yml`; recorded results in docs/TESTING.md Phase 8 rows |
| PR push hardening (canonical URL, `insteadOf` refusal, repo hooks disabled) | `internal/services/pr_test.go` (security-audit fixes — docs/TESTING.md row 63) |
| Live E2E (packaged app: provider encryption, approvals, revert) | `scripts/smoke/packaged_smoke.py`, `phase5_force_smoke.py` |

Audit trail: the MV-001–MV-017 findings and fixes, Phase 8 regression evidence and scanner results are documented in `docs/TESTING.md`.

## 5. Phase 8 status and future gates

**Deployed and verified in Phase 8:** HD-1 (git hooks/fsmonitor disabled everywhere), HD-2 (bounded Files preview read), HD-3 (provider/GitHub redirect refusal), HD-4 (citation allowlist in Go and React), HD-5 (debug-only dev origins and release env removal), HD-6 (pinned release workflow, scoped permissions, Dependabot, upstream protections), HD-7 (this reconciliation plus the `force/runtime.go` comment fix), and HD-9 (Go 1.27 suite, four scanner CI jobs, worktree GC hardening, provider parity review, dependency-diff review, `ResolvePath` fuzzing). Each claim above names its caller and test; evidence is recorded in `docs/TESTING.md`.

**HD-8 — MCP gate (not implemented):** gates MCP wiring, including any MCP-backed browser implementation. Require app-owned configuration, scrubbed environments, sandbox enforcement, approval checks, bounded results and untrusted metadata handling. MCP remains unwired in this release; document and test each condition before enabling it.

**Phase 9 — Model Orchestration, Verification & Evaluation (MR-1–MR-4 built, remaining slices planned):** explicit fallback selection and disclosure that a second provider can receive transcript and file content (§3.11); the read-only Orchestrator produces a strictly validated Brief treated as untrusted data, with no permission-granting fields; the Executor receives that Brief only as guidance under the verbatim-user-request precedence rule and keeps the existing policy/approvals/snapshot (§3.11). Go resolves allowed checks and enforces sandbox, command approvals, resource limits and path restrictions. Use an isolated candidate, exclude protected paths and clean up on stop. Preserve the Captain's read-only registry. A selected model grants no additional permissions. A failed mandatory check, unresolved policy block, missing evidence or failed Captain verdict prevents verified status regardless of score. Bind review to the exact selected changes. Stop on stale evidence and never apply, commit, push or write memory as a consequence of a verdict. Retain the original recipient restrictions when falling back and redact sensitive output before display, storage or transfer.

**Phase 11:** requires consent for external embedding requests.

**Phase 14:** must isolate browser state and gate actions in Go.

**Phase 15 skills and Phase 16 plugins (planned):** Phase 15 requires a pinned, reviewed snapshot, a scan bound to its digest and explicit permission to activate updates. Go retains policy decisions. Phase 16 evaluates whether a separate sandbox is justified. See [FR-2 and FR-3](../future-requirements.md).

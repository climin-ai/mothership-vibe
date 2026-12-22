# Adoption Plan — lessons from the five-agent landscape analysis

Historical comparison. For delivery status use [PLAN.md](../PLAN.md). Skills are scheduled separately from MCP in Phase 15.

Source: `~/rea.md` (static analysis of five anonymized AI coding agents: One = Electron + QEMU microVM, Two = AOT Bun CLI, Three = Rust core + Electron shell, Four = Effect-TS plugin server + thin Electron shell, Five = Go backend + Electron hub).

Filter: Mothership Vibe is a single-user Linux desktop app — Tauri 2 (Rust) + Go API sidecar + Python automation sidecar + React/shadcn/@ai-sdk/react. We adopt only what earns its complexity for that shape.

## 0. What the analysis validates (no change needed)

| Our decision | Validated by |
| :--- | :--- |
| Rust native shell spawning sidecar services over loopback | Agent Three (Rust app-server + JSON-RPC), Agent Four (thin shell spawns CLI `serve`), Agent Five (Electron spawns Go backend) |
| Go API core as a single sidecar binary | Agent Five ships its whole agent engine as a Go backend behind a thin UI shell |
| Python automation sidecar | Agent Five's **dynamic Python workflows** (`run_workflow` with `agent()` / `parallel()` / `pipeline()` / `phase()`) — the industry precedent for Python-owned orchestration |
| shadcn/ui + `@ai-sdk/react` SPA | Agent Four's desktop is a thin shell around a web UI; nobody hand-rolls native widgets for chat canvases |
| 7 locked tools + permission modes | Agent Four proves policy-ruleset-only containment is viable; Agents Two/Three/Five add kernel sandboxing on top — we should too (see 1.2) |

## 1. Adopt in v1 (fold into M2–M6) — cheap, high leverage

### 1.1 Sidecar supervision hardening (M2.4) — from Agent Five
- **Never pass tokens in argv.** Hand the bearer token to sidecars via environment + stdin (hidden from `ps` / `/proc/<pid>/cmdline`).
- **Loopback request triage:** every request must pass (a) loopback peer check, (b) exact `Host` header check (DNS-rebinding defense), (c) timing-safe `Bearer` token compare. We planned (a)+(c); add (b).
- **Bounded crash restarts:** max 3 restarts within 60 s, 2 s cooldown; capture last 100 KB of stderr for the crash report.
- **Stdin liveness pipe:** sidecar exits if the parent dies (no orphans).
- **Single-instance lock** for the desktop app.

### 1.2 Real kernel sandbox for `run_command` (M3.2) — from Agents Two & Three
Desktop has no Docker — so the denylist alone is thin. Adopt the layered Linux sandbox as an **opt-in per-workspace/permission setting** (default: folder jail + bwrap if available):
- `bubblewrap` (`bwrap --unshare-user --unshare-net` where appropriate) + **Landlock** FS rules + **seccomp-bpf** syscall filter.
- **Env scrubbing** for child processes: strip `MOTHERSHIP_*`, provider keys, PATs, SSH agent vars (Agent Two's `SUBPROCESS_ENV_SCRUB`).
- Process-group kill on timeout (already planned) + 20 KB caps.
- Report which layer actually engaged in the tool result (agents expose `allow_unsealed_bwrap` style checks).

### 1.3 Permission ruleset engine (M3.6) — from Agent Four (`PermissionNext`) and Agent Two prefix rules
Extend the 4 permission modes with a declarative layer:
- `{ tool, resource-pattern, effect: allow | ask | deny }` rules with wildcard matching; per-tool prefix rules (`run_command:git *` → allow).
- Built-in guards: `*.env` / `*.env.*` → **ask**, `*.env.example` → allow; `external_directory` check for any path outside the workspace; **`doom_loop`** prompt after repeated identical failing tool calls (we have a breaker; make it user-visible).
- Approvals are remembered per session and surfaced in Settings.

### 1.4 Lifecycle hooks — small set (M3.6) — from Agent Five (6 events) / Agent Two (35 events)
Start with six events, shell-command hooks from `hooks.json` (30 s timeout, JSON stdin/stdout, `PROJECT_ROOT` env):
`SessionStart`, `PreInvocation`, `PostInvocation`, `PreToolUse` (can block / rewrite args), `PostToolUse`, `Stop`.
Internal Go interface stays extensible; do not expose all 35 Agent Two events in v1.

### 1.5 Context & prompt-cache engineering (M3.3) — from Agents Two & Three
- **Static/dynamic system prompt split:** keep the system prompt stable across turns (instructions + tool specs); put cwd, git status, env, date in a separate dynamic block at the end or first user message — maximizes provider prompt-cache hits (Agent Two `--exclude-dynamic-system-prompt-sections`, Agent Three `environment_context`).
- **Two-stage compaction:** prune old bulky tool outputs (we have G7) *before* summarizing (`/compact`); keep recent turns protected.
- **AGENTS.md hierarchy + live reload:** walk up from workspace root (`AGENTS.md`, `AGENTS.override.md`); file-watch loaded instruction files and tell the model when instructions change mid-session (Agent Four `InstructionPrompt`).

### 1.6 Per-turn git snapshot & revert (M3.5) — from Agent Three (`ghost_snapshot`)
- Capture a lightweight git tree snapshot before each agent turn; render `turn diff` and offer **Revert this turn**.
- Complements the existing snapshot-bound diff/PR shipper; makes desktop work on local folders safe to experiment with.

### 1.7 Session full-text search (M3.1) — from Agent Four (`session_search_document`)
- SQLite FTS5 index over messages; powers the rail panel session search already in the UI.

### 1.8 Python workflow primitives (M5) — from Agent Five (`run_workflow`)
Design the automation sidecar's registry around a workflow model:
- Primitives: `agent(prompt, schema=..., workspace=...)`, `parallel(items, fn)`, `pipeline(items, fn)`, `phase(name)`, `log(...)`, `call_tool(name, **args)`.
- Each workflow runs in its own Python process (sandboxable with bwrap); no interactive prompts inside workflows; permission denials raise a typed `ToolError`.
- `/next` becomes the first workflow; lint-fix loops, changelog generation etc. are additive scripts.

### 1.9 Desktop hygiene — from Agents Two & Five
- **Login-shell env capture** at startup (PATH for `git`, `rg`, `node` when launched from a GUI launcher).
- Native menu with Edit/View wrappers (undo/redo/copy/paste/zoom) and platform zoom aliases.
- **System notifications** on run completion / PR created (planned).

## 2. Post-v1 (v1.1 / v2 backlog)

| Idea | Source | Notes |
| :--- | :--- | :--- |
| **MCP client** + skills (`SKILL.md` progressive disclosure, `references/`/`scripts/`) | all five | Biggest extensibility lever after v1; Go MCP client over stdio/Streamable HTTP; skills loaded on demand |
| **Subagents** with worktree isolation (`spawn_agent` / `send_message` / wait) | Two, Three, Four | Agent Three's hierarchical task names are a clean model |
| **Local network proxy** with domain allowlist + credential brokering (inject secrets at proxy, never in child env) | Three | Pairs with 1.2; MITM proxy is real work |
| **Guardian-style auto-approval reviewer** (deterministic vetting + LLM judge) | Three, Five | Reduces approval fatigue for low-risk calls |
| **`models.dev` catalog** for live capabilities/pricing/context windows | Four | We already fetch `/models`; catalog adds metadata |
| **LSP client tool** (diagnostics/symbols) | Two, Four | Nice for edit verification |
| **Scheduled automations** + background daemon | Two, Three | Python sidecar already the natural home |
| **`apply_patch` freeform tool + `update_plan` tool** | Three, Four | Only if the 7-tool lock is relaxed post-v1 |
| **Cross-session memory** (`MEMORY.md` / dream-memory consolidation) | Two, Three, Four, Five | Start with user-editable `MEMORY.md` injection |
| **Voice/audio + generative UI + artifact review** | Five | Nice-to-have, not core |
| **External agent session import** | Five | Low priority |

## 3. Explicitly skipped

- **QEMU/KVM microVM** (Agent One) — VM boot/memory cost doesn't fit a desktop coding app; bwrap+Landlock+seccomp covers us.
- **Swarm mode, team/remote boards, battle mode** (Agent Five) — multi-agent orchestration at scale is out of scope for a single-user desktop app.
- **Browser automation / computer use** (Agents One, Three, Five) — not part of the v1 coding-agent contract.
- **Electron fuse hardening** — N/A (Tauri, not Electron); equivalent care applies to Tauri capabilities/CSP.
- **Multi-provider SDK router** (17+ `@ai-sdk/*`) — we stay OpenAI-compatible; catalog expansion is provider-agnostic.

## 4. PLAN.md changes

Slices added: M2.4 hardened supervision (token via env/stdin, Host check, restart caps, liveness pipe, single-instance); M3.2 sandbox layers + env scrubbing; M3.3 static/dynamic prompt split + AGENTS.md live reload; M3.5 per-turn snapshot/revert; M3.6 permission ruleset + hooks; M3.1 session FTS search; M5 workflow primitives.

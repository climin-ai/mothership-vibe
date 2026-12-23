# languages.md — Language Split for Mothership Vibe

**Status:** Binding. Read this before adding or moving code. If a change breaks a rule here, update this file in the same PR and explain why.

**One-line principle:** Rust handles the OS, Go handles the brain, Python handles scripting and analysis, TypeScript handles pixels.

**Related docs:** `cockpit.md` (Cockpit landing dashboard — C0–C3) and `vibe.md` (Vibe Mode — VB-0…VB-11) are binding proposals scheduled in `PLAN.md` Phase 7; they add no language-boundary change (all new decisions stay in Go, per `vibe.md` §4).

---

## 1. Quick map

| Language | Owns | Lives in | Never owns |
| :--- | :--- | :--- | :--- |
| **Rust** | Native shell, OS glue, secrets handoff | `apps/desktop/src-tauri/` | Business logic, agent logic, database |
| **Go** | Agent, tools, policy, database, git, Force, MCP/LSP | `apps/server-go/` | UI, user-authored scripts |
| **Python** | Automation workflows, document analysis, dev scripts | `apps/automation-py/` (planned), `scripts/` | Policy decisions, database writes, direct disk/command access, direct LLM calls |
| **TypeScript** | UI, stream rendering, shared API contracts | `apps/web/`, `packages/shared/` | Secrets, business rules, direct disk access |

---

## 2. Rust — the native edge

**Rule:** Rust code touches the operating system or the desktop shell. Nothing else.

| Owns | Why | How |
| :--- | :--- | :--- |
| Window, menus, tray, notifications | Tauri's native layer is Rust; there is no alternative | Tauri commands and plugins in `main.rs` |
| Sidecar supervisor (spawn, restart, kill) | Needs reliable OS process control and exit handling | `supervisor.rs`: random loopback ports, 3 restarts per 60 s, stdin liveness pipe |
| OS keyring and master key | Mature `keyring` crate; keeps the key out of env, argv and disk | `keyring.rs` creates or reads the key and passes it to Go over stdin only |
| Folder picker and native dialogs | Dialogs are native, not web | `dialogs.rs` exposes `pick_folder` as a Tauri command |
| Token bootstrap for the UI | The shell generates per-launch tokens | `bootstrap.rs` returns `{ apiBaseUrl, token, dataDir }` to the SPA |
| Auto-updater (V2) | Tauri ships a signed updater | Tauri updater plugin against GitHub Releases |
| Sandbox launcher helper (later, optional) | Memory-safe, direct syscall access for bwrap, Landlock and seccomp | Small helper binary that Go calls. Stays in Go until there is a concrete need to move it |

**Rust never:** runs the agent loop, evaluates policy, writes to SQLite, or parses `PLAN.md`.

---

## 3. Go — the brain

**Rule:** Anything long-running, concurrent, stateful, networked, or security-enforcing lives in Go.

| Owns | Why | How |
| :--- | :--- | :--- |
| HTTP API and SSE streaming | Cheap goroutines and immediate `http.Flusher` writes give low-latency streaming | `internal/httpapi/` with `chi`, loopback + Host + token middleware |
| Agent loop and LLM client | Context cancellation gives clean stop and abort; retry with backoff on 429/5xx | `internal/agent/` |
| The 7 locked tools and the path jail | One trusted place enforces all file and command access | `internal/tools/` with `EvalSymlinks` + prefix checks |
| Policy engine (modes, rules, approvals, hooks) | Single decision point means no bypass | `internal/policy/`: deployment toggle, mode, ruleset, doom loop, grants |
| SQLite (the only writer) | One owner avoids corruption and keeps migrations consistent | `internal/db/` with pure-Go driver, WAL, FTS5 |
| Secrets encryption | Keys are encrypted at rest and never returned by the API | `internal/secrets/`: AES-256-GCM using the key Rust passes in |
| Snapshots, diff, PR shipping | Git work is simple to drive from Go and must be consistent | `internal/services/`: git tree snapshots, revert, commit, push, GitHub REST |
| Force runtime | Built through P5.10 with continuous work in P6.8 |
| MCP client and LSP client | Long-lived JSON-RPC subprocesses are easy to supervise in Go | `internal/mcp/`, `internal/lsp/` (planned) |
| Scheduler and trigger table | Scheduled jobs must survive a Python crash | Go owns the schedule table and fires triggers to Python (V2.8) |

**Go never:** renders UI, runs user-authored scripts in-process, or embeds Python.

---

## 4. Python — automation and analysis

**Rule:** Python is for scripting, workflows, and heavy document or data handling. It is a *client* of Go, never a peer.

| Owns | Why | How |
| :--- | :--- | :--- |
| `/next` and workflow primitives (`agent`, `parallel`, `pipeline`, `phase`, `call_tool`) | Fast to write and easy to change | FastAPI sidecar, loopback + bearer token, PyInstaller binary |
| User-written automations | It is the language users already know | Run in a sandboxed subprocess (bwrap, scrubbed env). Reach tools only through `call_tool()` |
| Document and project analysis helpers (PDF, docx, text processing, embeddings) | Best library ecosystem for parsing and analysis | Plain Python modules called from workflows. Results go back to Go as data |
| Dev scripts and smoke tests | The repo already uses Python for these | `scripts/smoke/` |

**Python never:**
- Writes to SQLite. State goes through Go.
- Reads or writes files or runs commands directly. It uses `call_tool()` so the jail, modes and approvals apply.
- Calls LLM providers directly. It uses `agent()` so keys, budgets and policy apply.
- Holds API keys or PATs.
- Decides allow, ask or deny.

---

## 5. TypeScript — pixels and contracts

**Rule:** TypeScript renders and validates. It never decides.

| Owns | Why | How |
| :--- | :--- | :--- |
| React UI (canvas, diff cards, inspector, composer, command palette) | Richest component and rendering ecosystem for streaming UI | `apps/web/` with React 19, Vite, Tailwind, shadcn over UI SDK |
| Stream consumer | The AI SDK `useChat` is TypeScript | Consume Go's AI SDK UI Message Stream; golden tests keep the protocol stable |
| Shared contracts | One source of truth for API shapes prevents drift | Zod schemas in `packages/shared`; export JSON Schema so Go and Python validate against the same shapes |
| UI state | Keeps the UI responsive and predictable | Stores in `apps/web/src/store/`. No business rules |

**TypeScript never:** touches disk, holds or displays provider keys, enforces policy, or talks to Python directly. It talks to Go over HTTP and to Rust only for native actions.

---

## 6. Hard boundary rules

1. **Only Go writes to SQLite.**
2. **Only Go decides allow, ask or deny.**
3. **Python reaches files, commands and LLMs only through Go** (`call_tool()`, `agent()`).
4. **TypeScript talks to Go over HTTP, and to Rust only for native actions** (folder picker, notifications).
5. **Rust holds no business logic**, only OS glue.
6. **Secrets never cross into TypeScript or Python.** The master key goes Rust → Go over stdin only.
7. **Contracts are defined once** in `packages/shared` and exported as JSON Schema. Do not hand-copy types between languages.

---

## 7. Decision tree for new code

1. Does it draw something or validate UI input? → **TypeScript**
2. Does it touch the OS, window, keyring, or process lifetime? → **Rust**
3. Does it enforce security, hold state, run concurrently, or call the network or git? → **Go**
4. Is it a script, workflow, user-extensible step, or heavy document parsing? → **Python**
5. None of the above? Default to **Go**, and note it in the PR.

---

## 8. Exceptions

An exception needs a short note in the PR: what rule is bent, why there is no alternative, and when it will be removed. Update this file if the exception becomes permanent.

- **Vite build plugins (`apps/web/src/lib/theme-bootstrap.ts`, `apps/web/vite.config.ts`)** read files at build time to emit the pre-paint `/theme.js` asset (P1.9). This is build tooling, not browser code; the browser bundle never touches disk. `scripts/check-languages.mjs` allowlists `apps/web/src/lib/theme-bootstrap.ts`. Permanent while the theme bootstrap plugin exists.
- **`scripts/` (dev scripts and smoke tests)** may read files, drive the desktop and talk to loopback test servers directly — `languages.md` §4 assigns them to Python as dev tooling; they are not part of the app. `scripts/check-languages.mjs` does not scan `scripts/`.

---

## 9. PR checklist

- [ ] Code is in the language this file assigns to its job.
- [ ] No new database writes outside Go.
- [ ] No new policy logic outside Go.
- [ ] No direct file, command or LLM access from Python.
- [ ] No secrets in TypeScript or Python.
- [ ] Shared types come from `packages/shared`, not hand-copied.
- [ ] Any exception is noted in the PR and listed here if permanent.

---

## 10. Current status vs plan

| Area | Status |
| :--- | :--- |
| Rust shell (supervisor, keyring, dialogs, bootstrap) | Built |
| Go API, agent, tools, policy, diff/PR, snapshots, attachments backend | Built |
| TypeScript UI and shared contracts | Built, in progress |
| Python automation sidecar | Done (P4.1–P4.6; Phase 4 DoD met) |
| Force runtime | Built (P5.1–P5.9) |
| Cockpit landing dashboard (cockpit.md C0–C3) | Built |
| Vibe Mode (vibe.md VB-0…VB-11) | VB-0 through VB-4, VB-6, VB-8 and VB-11 built; VB-5, VB-7, VB-9, VB-10 planned |
| MCP and LSP clients | MCP package exists, runtime wiring gated by HD-8. LSP planned |
| Skills and plugins | Developer router vendored. App skills planned in Phase 15. Phase 16 evaluates plugin isolation |
| Rust sandbox helper | Optional, later |

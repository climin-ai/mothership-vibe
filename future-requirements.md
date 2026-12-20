# future-requirements.md — Mothership Vibe

**Status:** Parking lot for ideas that are not scheduled yet. Each item has a trigger that says when to revisit it. When a trigger is met, turn the item into PRD entries and `PLAN.md` slices.

**Related docs:** `PRD.md` (V2 and Later lists), `ARCHITECTURE.md`, `languages.md` (language ownership rules).

> **Not in this parking lot:** the Cockpit landing dashboard and Vibe Mode are **scheduled proposals**, not unscheduled ideas — they live in [cockpit.md](cockpit.md) (C0–C3) and [vibe.md](vibe.md) (VB-0…VB-11) and are tracked as `PLAN.md` Phase 7. Items below stay parked until their revisit trigger is met.

---

## FR-1 — RAG over project documents

**Status:** Not scheduled.
**Revisit when:** keyword search over documents starts missing relevant passages, or the document-analysis ("analyse this folder and recommend") mode is being built.
**Related PRD items:** V2.9 cross-session memory; the document-analysis idea (not yet in the PRD).

### What it is

RAG (Retrieval-Augmented Generation) finds the few relevant pieces of the user's files first, then gives only those pieces to the model. It avoids pasting a whole folder into the prompt.

### Why we might need it

- A folder of PDFs, notes and specs will not fit in the model's context window.
- Sending less, and more relevant, text lowers cost and improves answers.
- Document analysis needs to find the right passages across many files, even when the wording differs from the search term.
- For code, `search_code` (ripgrep) and FTS5 already cover exact-text search, so RAG is not needed for plain coding tasks.

### How it works

1. **Chunk:** split each file into pieces of roughly 500 tokens, with a little overlap.
2. **Embed:** an embedding model turns each chunk into a vector that captures its meaning.
3. **Store:** save the vector, the chunk text and the file path in an index.
4. **Search:** embed the question and find the nearest chunks. Combine this with FTS5 keyword search (hybrid) for better results.
5. **Answer:** put the top chunks into the prompt with file names so the model answers from them and cites its sources.
6. **Stay fresh:** a file watcher re-embeds only files whose content hash changed.

### Staged plan

| Stage | Scope | Notes |
| :--- | :--- | :--- |
| 0 | FTS5 keyword search over document files, no embeddings | Cheapest step; gives much of the value |
| 1 | Chunking and embedding in Python, storage in SQLite, new read-only `search_docs` tool | Tool goes through the normal policy engine |
| 2 | Hybrid search, reranking, citations in the UI | Show file and chunk for every answer |
| 3 | Incremental indexing with a file watcher and content hashes | Only changed files are re-embedded |
| 4 | Optional: retrieval over past sessions and memory | Ties into V2.9 |

### Ownership (per `languages.md`)

| Part | Language | Reason |
| :--- | :--- | :--- |
| Parsing documents, chunking, calling the embedding model | Python | Best library ecosystem for document handling |
| Storing and querying the index, the `search_docs` tool, policy checks | Go | Go is the only database writer and the only policy decision point |
| Citations and index status in the UI | TypeScript | UI rendering |

### Design rules

- Indexing is opt-in per workspace.
- The index lives in the app data directory, never inside the user's workspace.
- Exclude `.git/`, `.env*`, `node_modules/` and anything the folder jail blocks.
- `search_docs` is read-only and subject to the same permission modes as the other tools.
- Offer a local embedding model so documents never leave the machine. Sending text to an embedding provider requires the user's explicit opt-in.
- Delete the index when the workspace is removed.
- Cap corpus size, chunk count and per-file size, and report when a cap is hit.

### Vector storage options (decide after measuring real corpus sizes)

- Compute similarity in Go over stored vectors. Likely fine for a few thousand chunks.
- Keep vectors in a separate store alongside SQLite.
- Switch to a WASM-based SQLite driver that supports loadable extensions such as `sqlite-vec`. The current pure-Go driver cannot load them.

### Acceptance criteria

- Asking a fuzzy question about a document folder returns answers that cite the right file and chunk.
- Editing a file updates the index within a short, documented delay, and only that file is re-processed.
- Turning indexing off or removing the workspace removes the index.
- No document text is sent to a remote embedding provider without explicit opt-in.

### Open questions

- Which embedding model: Climin gateway, a local model, or both?
- Chunk size and overlap defaults.
- Supported formats at first: Markdown and text only, or also PDF and docx?
- Maximum corpus size for the first release.

---

## FR-2 — WebAssembly sandbox for third-party plugins

**Status:** Not scheduled.
**Revisit when:** the plugin marketplace (L5 in the PRD) is planned and third-party plugins need sandboxed execution.

### What it is

WebAssembly (WASM) is a sandboxed runtime. It is not a language the app is written in. Plugin authors could write plugins in any language that compiles to WASM, and the app would run them inside the sandbox. This does not add a fifth language pillar. The host stays in Go.

### Why it might fit

- Code runs sandboxed by default and can only use capabilities the host gives it.
- Plugins are portable and small, and do not need a language runtime installed.
- It limits the damage a malicious or buggy plugin can do.

### Sketch

- The Go sidecar embeds a pure-Go WASM runtime such as wazero. This keeps the no-cgo approach used for SQLite.
- Plugins get only explicit capabilities through host functions. Each one goes through the normal policy engine, in line with `languages.md` rule 3.
- Enforce limits on memory, CPU time and run time for every call.
- Distribute plugins as signed bundles, and show the requested capabilities to the user before installing.

### Check first

MCP servers (V2.2) run as subprocesses and can be sandboxed with bwrap. Together with skills, this may be enough, and WASM may not be needed. Only adopt WASM if that setup cannot give third-party plugins the isolation and portability the marketplace requires.

### Acceptance criteria

- A plugin cannot read, write or run anything outside the capabilities the user approved.
- A plugin that exceeds its memory or time limit is stopped without affecting the app.
- All plugin file, command and network access is visible in the same approval and audit flow as built-in tools.

---

## FR-3 — Built-in open-source skills, protected by HOL Guard

**Status:** Not scheduled. Depends on the skills system (V2.2).
**Revisit when:** the skills loader (V2.2) is being built.
**Related PRD items:** V2.2 (MCP client and skills), V2.3 (subagent tool), L5 (plugin marketplace), FR-2.

### Goal

Ship a curated set of popular open-source skills inside the app so users can use them with nothing to install. The Python automation sidecar keeps them updated, and a security layer vets every skill before it can be used.

### Candidate skills (licenses checked on GitHub)

| Skill | Repo | License | Notes |
| :--- | :--- | :--- | :--- |
| UI UX Pro Max | `nextlevelbuilder/ui-ux-pro-max-skill` | MIT | Python search scripts (standard library only, no network calls per its README). Has a separate paid Premium tier: do not bundle it |
| Superpowers | `obra/superpowers` | MIT | Relies on subagents and git worktrees. Has an optional telemetry companion: disable it |
| Impeccable | `pbakaus/impeccable` | Apache-2.0 | Started from Anthropic's frontend-design skill and ships a NOTICE file. Live mode runs `package.json` scripts and there is a Chrome extension and telemetry: disable all of these |
| Unslop | Not decided | Unknown | Several unrelated repos share this name. Pick one exact repo and verify its license |
| Security audit | Not decided | Unknown | Too generic. Pick one exact repo and verify its license |
| hey-hi-hello (first-party) | `zvirox/hey-hi-hello` | MIT | Your own skill router, v1.2.0. Already vendored in this repo at `.claude/skills/hey-hi-hello/`. See the router section below |

### Licensing rules

- Keep each skill's LICENSE and NOTICE files and add a `THIRD_PARTY_NOTICES.md`.
- Show each skill's source, license and version in the Skills screen.
- Apache-2.0 skills: note any changes we make to them.
- Never bundle a paid or premium part of a skill.
- Confirm the license of every new skill before adding it.

### Delivery model

- Bundle a reviewed snapshot of each skill in every release, so it works offline.
- Add an update channel: the Python automation checks a signed index, scans new versions, and asks the user to approve updates.
- Pin every skill to a commit hash. Never track `main`.

### Protection rules

- Every skill is scanned before it is admitted and again on every update (see HOL Guard below).
- Strip or disable telemetry, network calls, live modes and install scripts.
- Skill scripts run only through `run_command` inside the sandbox, under the normal approvals.
- Skills cannot widen permissions or change policy.
- Users can switch each skill on or off. Enable only a few by default, because skill descriptions use context on every request.
- Treat skill text as untrusted input, because it can carry prompt injection.

### Compatibility

These skills were written for agents with more tools than ours. Add a `requires` field to each skill (for example subagents, worktrees, browser, LSP). If a requirement is missing, show it as unavailable instead of letting it fail silently. Superpowers needs the subagent tool (V2.3) and Force. Impeccable's live mode and Chrome extension are not supported.

### Built-in skill router (hey-hi-hello) and trust tiers

**What it is:** `zvirox/hey-hi-hello` (v1.2.0, MIT, first-party) is a router that ranks which skills apply to a task and returns the top three, so only those are loaded. This keeps context cost low when many skills are bundled. It is already vendored at `.claude/skills/hey-hi-hello/`.

**Problems to solve before shipping**
- **It runs through Node and the shell.** Its `SKILL.md` tells the agent to run `node .../cli.js` through a shell command. `run_command` is off by default and users may not have Node, which breaks the "nothing to install" goal.
  - Fix: Go calls the router directly before each turn. The agent should not run it as a shell command.
  - Option A: port the ranking to Go.
  - Option B: ship it as a single-file sidecar binary.
  - Avoid bundling a Node runtime. It would be a fifth runtime, so record an exception in `languages.md` if it is ever chosen.
- **The bundle is hard to review.** `dist/cli.js` and `dist/hybrid-worker.js` are about 2.5 MB of vendored, minified JavaScript. They contain references to `child_process` and URLs, probably from bundled dependencies (not verified). Build them from source in CI with a lockfile, and scan the output.
- **Paths are Claude-Code-style.** It uses `.claude/skills/` and `CLAUDE_PROJECT_DIR`. In the app it should read the app's skills folder plus the user's own.

**Trust tiers (proposed)**

| Tier | Examples | Rules |
| :--- | :--- | :--- |
| First-party | hey-hi-hello, other skills we write | Trusted source, but they go through the same pin and scan pipeline |
| Third-party bundled | UI UX Pro Max, Superpowers, Impeccable | Pinned, scanned, telemetry and live modes stripped |
| User-added | Skills the user adds themselves | Off by default, scanned, and need explicit approval |

### HOL Guard (planned protection layer)

**What it is** (from HOL's published README and architecture page, cached October 2026; re-verify before relying on it):
- An open-source (Apache-2.0), local-first "antivirus for AI agents".
- It reviews agent actions (shell commands, file access, package installs, MCP calls, prompts, tool results) and inventories skills, plugins and agent config, flagging new or changed ones.
- The CLI is Python (`pipx install hol-guard`, Python 3.10+). A Rust native runtime makes the decisions. It keeps a local SQLite store and runs a local daemon on 127.0.0.1. Cloud sync is optional.
- A separate `plugin-scanner` CLI checks packages (manifests, secrets, MCP config, skills, lockfiles, GitHub Actions permissions) and outputs text, JSON, Markdown or SARIF.

**How we would use it, in stages**

| Stage | Use | Notes |
| :--- | :--- | :--- |
| 1 | Scan each skill snapshot with `plugin-scanner`, in CI and in the Python update flow, before it is admitted | Lowest risk. JSON or SARIF output feeds the admit-or-reject decision |
| 2 | Inventory and diff skills on disk to detect changes after install | Complements commit-hash pinning |
| 3 | Screen skill text and tool results for prompt injection | Check what works outside its supported agent harnesses |
| 4 | Runtime guard for tool calls | Overlaps our policy engine and sandbox. Evaluate only after stages 1 to 3 |

**Ownership (per `languages.md`):** Python runs the scans and the update flow. Go ingests the verdicts and enforces them. TypeScript shows scan results in the Skills screen.

**Important rule:** Go stays the only decision point (`languages.md` rule 2). Guard's output is advisory input to Go's policy engine, not a second decision-maker. If stage 4 is adopted, update `languages.md` and record the exception.

**Cautions**
- Guard's published integrations hook into other agents (Codex, Claude Code, Cursor, OpenCode and others). Mothership Vibe is its own agent, so those hooks will not attach by themselves. The scanner and CLI are the easiest fit.
- HOL's pages do not document a stable public API or SDK for third-party apps. Check the daemon's HTTP interface and the database schema in the repo before relying on them.
- Guard keeps its own state in `~/.hol-guard` (config and `guard.db`). Decide whether to isolate it with its home override so it does not mix with a user's separate Guard install.
- Keep the optional Guard Cloud off. Its `supply-chain sync` pulls advisory data over the network, so decide whether that is allowed.
- Guard fails closed if its native runtime is missing. Bundle the correct per-platform packages.
- It adds Python 3.10+ and a Rust binary to packaging. Check the size impact.
- Guard is one layer. It does not replace review, pinning or the sandbox.

### Acceptance criteria

- A skill with a planted known-bad pattern is rejected before it can be enabled.
- An update to a pinned skill requires a new scan and user approval.
- No bundled skill makes network calls or sends telemetry unless the user turns it on.
- Each skill shows its source, license, version and scan result.
- A skill that needs an unavailable tool is shown as unavailable.
- The router picks at most three relevant skills before each turn without running a shell command, and works on a machine that has no Node installed.
- First-party skills pass the same scan as third-party ones.

### Open questions

- Which exact repos for Unslop and security audit?
- Is `plugin-scanner` enough, or do we also want the runtime guard?
- Isolated Guard home or shared with the user's own install?
- How are updates signed, and who holds the key?
- Which skills are on by default?
- Port the router to Go, or ship it as a sidecar binary?
- Should users be able to add their own skills (the user-added tier)?

---

## How to promote an item

1. Confirm the revisit trigger is met.
2. Add the requirement to `PRD.md` and the work to `PLAN.md` as slices of 1–2 hours.
3. Update `languages.md` if ownership changes.
4. Remove or mark the item here as scheduled.

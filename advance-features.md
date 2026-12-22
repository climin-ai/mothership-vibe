# advance-features.md — Advanced Features for Mothership Vibe

**Status:** Proposal. Nothing here is built unless it says "already exists".
**Checked against:** repo commit `676643a` (2026-12-21). Earlier MA/RG/TH sections were originally checked against `02453ec`; names of files, tables and functions that were not re-opened are marked "verify".
**Related docs:** `languages.md` (who owns what), `future-requirements.md` (FR-1 RAG, FR-3 skills), `vibe.md`, `cockpit.md`, `PLAN.md`, `DESIGN.md`, `ARCHITECTURE.md`, `docs/MCP.md`.

**What this file covers:** five features, each with a goal, what exists today, the design, a phase-wise slice list in `PLAN.md` format, acceptance criteria, tests, risks and open questions.

| ID prefix | Feature | In one line |
| :--- | :--- | :--- |
| **MA** | Multi-agent workflow system | Force agents that plan, use tools, remember context and hand off to a human when unsure |
| **RG** | RAG with hybrid search | Cited answers over a folder of documents, using keyword and meaning search together |
| **TH** | `/theme` custom themes | Turn a prompt, mood board or screenshot into a shareable theme with palettes, syntax colours and wallpapers |
| **TU** | Terminal UI (`vibe-tui`) | Go + Bubble Tea terminal client over `vibe-server`'s loopback HTTP/SSE API (standalone or attached) |
| **BR** | Browser support & browser-use | Visual preview (`WebviewWindow`) + agent browser automation over CDP (provisional — confirm approach below) |

**Where the ideas came from:** the multi-agent and RAG features come from portfolio-project posts (their stacks were LangGraph, Celery, Redis, Postgres and similar). The `/theme` feature is inspired by a public Google Antigravity post about a `/theme` command. The **TU** (Go + Bubble Tea) and **BR** (system/on-demand Chromium + CDP) plans adapt terminal-native agent and browser-use patterns to Mothership Vibe's own `languages.md` boundaries and zero-bloat Linux packaging.

---

## 0. Build order

| Order | Slices | Why |
| :--- | :--- | :--- |
| 1 | TH-1, TH-2, RG-1, RG-2, **TU-1**, **BR-1** | Independent of everything else. They can run in parallel |
| 2 | MA-1 (after VB-11), RG-3, TH-3, TH-4, **TU-2**, **BR-2** | Need the `ask_user` tool, the index, the theme engine, the TUI API client, and the browser runtime detector |
| 3 | RG-4, RG-5, RG-6, TH-5 (after C0), MA-2, **TU-3**, **BR-3** | Embeddings, fusion, parsers, wallpapers, memory, TUI approvals/streaming, CDP actions + Go approval gate |
| 4 | RG-7, RG-8, MA-3, MA-4, MA-5, TH-6, TH-7, **TU-4**, **TU-5**, **BR-4** | Freshness, evals, workflows, supervision, animation, sharing, TUI diffs/Force/polish, screenshots + visual preview |
| Later | MA-6, **TU-6**, **BR-5** | Force V2 roles, TUI SSH/remote polish, optional Lightpanda fast-DOM backend |

Dependencies on existing slices: `VB-0` (Vibe mode) is built at `676643a` (migration `021_vibe_session_kind`); `VB-11` (`ask_user`) is in `PLAN.md` Phase 7; `C0` and `C2` are built; `apps/server-go/internal/mcp/` (`StdioClient`, `HTTPClient`, `CheckNotSelfExec`) already exists.

---

# Feature 1 — Multi-agent workflow system (MA)

## 1.1 Goal

Agents that plan, call tools, remember context, and hand off to a human when they are unsure, with supervision the user can see and control.

## 1.2 What exists today (repo)

- **Force runtime** in `apps/server-go/internal/force/` (`runtime.go`, `board.go`, `budgets.go`, `worktree.go`, `apply.go`) with tests.
- **Roles** after migration 017: major (coordinator), captain (verifier), private-N (workers). The captain reviews the privates' branches read-only and records a pass or fail verdict before the major consolidates and the human reviews.
- **Shared board** with @mentions, tasks, per-run budgets, isolated worktrees, and an apply step the human selects.
- **Controls:** stop a whole run or one member (`Stop`, `StopMember`).
- **UI:** the Force panel (`ForcePanel.tsx`), and a Phase 5 smoke test.
- **Python sidecar** (`apps/automation-py`) with `/workflows`, `/workflows/run` and `/automations/next`, and a workflow registry.

## 1.3 What is missing

1. A way for a stuck agent to **ask the human** (it can only finish or fail today).
2. **Memory** that lasts beyond one run (the roadmap lists "Cross-session memory").
3. **Resumable workflows** in the Python sidecar.
4. Better **supervision**: a timeline of handoffs and decisions.

## 1.4 Do not adopt the sample stack

The posts use a server-style stack. Mothership Vibe is a single-user desktop app, so use what you have.

| Sample stack piece | Use instead | Why |
| :--- | :--- | :--- |
| LangGraph (orchestration) | Force in Go, plus Python `agent`, `parallel`, `pipeline` and `phase` primitives | Already built and tested |
| Redis and Celery (queue) | Goroutines and SQLite tables | One machine, no broker to run |
| PostgreSQL and Chroma (memory) | SQLite, FTS5 and a vector table (see RG) | Embedded, no servers |
| Streamlit or React (UI) | The existing React Force panel | Already built |
| OpenAI or Anthropic | Any OpenAI-compatible provider, Climin gateway by default | Already built |

## 1.5 Design

### Human handoff

- **When an agent should hand off:** it needs a decision it cannot make from the repository, the captain rejects the same work twice, a budget is about to run out, or an action needs approval.
- **Flow:**
  1. A private posts a board entry of kind `needs_human` with its question and options.
  2. The major turns it into one `ask_user` call (VB-11) so the user sees a normal question card.
  3. The run moves to `waiting_user`. Other members keep working if they are not blocked.
  4. The answer goes back to the board as an entry, and the blocked member continues.
- **Not asking directly:** privates never talk to the user. The major is the only voice (this matches the rule in `vibe.md` VB-11).
- **Notification:** if the window is not focused, send a desktop notification.
- **Timeout:** if the user does not answer, the run stays paused. It never guesses after a timeout.

### Memory

Three layers, each with a clear owner:

| Layer | Where | Written by |
| :--- | :--- | :--- |
| Run memory | The Force board (exists) | Members, through the board |
| Project memory | `MEMORY.md` in the workspace | Go only, after the user approves a diff |
| Search across memory | The doc index from feature RG | Go |

- Memory is **visible and editable** by the user. Nothing is stored silently.
- Never store secrets, API keys or file contents wholesale. Store short facts and decisions.
- A consolidation workflow (Python) proposes a merged `MEMORY.md` (dedupe, remove stale lines). The user approves the diff.
- `prompts.go` already handles `AGENTS.md` and `MEMORY.md` mentions (verify how). Reuse that injection path.

### Resumable workflows (Python)

- A workflow run has an id, steps and checkpoints. After each step, the sidecar posts a checkpoint to Go, which stores it in SQLite.
- After a crash or restart, Go starts the workflow from the last checkpoint. Steps must be safe to repeat (idempotent), or declare themselves not repeatable.
- **Approval gate step:** a workflow step that pauses for a human decision using `ask_user`.
- Python still reaches files, commands and models only through Go (`languages.md` rule 3).

### Supervision

- A timeline in the Force panel: who did what, handoffs, verdicts, budget use.
- Per-member controls exist (stop). Add "redirect with a note" that posts a board entry to a member.
- Export the board and timeline as Markdown for review.

## 1.6 Slices

- [ ] **MA-1 — Human handoff for Force** · Deps: VB-11, P5.10
  - Build: board entry kind `needs_human` (migration, next free number); tool or board helper for privates to post a question with options; the major converts pending `needs_human` entries into one `ask_user` call; run state `waiting_user`; answer posted back to the board and delivered to the blocked member; captain double-fail rule escalates to `needs_human`; desktop notification when unfocused; budget-about-to-run-out escalation; per-run cap on questions.
  - Files: `apps/server-go/internal/force/{board,runtime}.go`, `apps/server-go/internal/tools/force_tools.go`, `apps/server-go/internal/agent/prompts.go`, `apps/server-go/internal/db/migrations.go`, `packages/shared/src/force.schema.ts`, `apps/web/src/components/inspector/ForcePanel.tsx`, `apps/web/src/lib/force-ui.ts`, `scripts/smoke/phase5_force_smoke.py`, docs.
  - Verify: a worker that posts `needs_human` causes one question card, the run shows `waiting_user`, the answer reaches the worker and the run completes; stop during the wait expires the question; app restart keeps the pending question; a private cannot call `ask_user` directly; Go tests with the fake LLM server and the Phase 5 smoke test pass.
- [ ] **MA-2 — Project memory (`MEMORY.md`)** · Deps: none
  - Build: read `MEMORY.md` from the workspace root into the dynamic prompt block (size-capped); "Remember this" action on a message that proposes a short memory line; Go writes `MEMORY.md` only after the user approves a diff; secret scan on proposed lines; memory view in the inspector with edit and delete.
  - Files: `apps/server-go/internal/agent/prompts.go`, `apps/server-go/internal/services/memory.go`, `apps/server-go/internal/httpapi/memory.routes.go`, `packages/shared/src/memory.schema.ts`, `apps/web/src/components/inspector/MemoryPanel.tsx`, docs.
  - Verify: an approved line appears in `MEMORY.md` and in the next session's prompt; rejecting writes nothing; a line containing a test API key is refused; the file respects the folder jail and the size cap.
- [ ] **MA-3 — Memory consolidation and search** · Deps: MA-2, RG-2
  - Build: Python workflow that proposes a deduplicated `MEMORY.md`; Go shows the diff for approval; `MEMORY.md` content included in the doc index so `search_docs` can find it.
  - Files: `apps/automation-py/vibe_automation/workflows/consolidate_memory.py`, `apps/server-go/internal/services/memory.go`, `apps/web/src/components/inspector/MemoryPanel.tsx`.
  - Verify: consolidation never writes without approval; the diff shows removed and merged lines; search finds a memory line.
- [ ] **MA-4 — Resumable Python workflows** · Deps: P4.3, VB-11
  - Build: `workflow_runs` and `workflow_checkpoints` tables; sidecar posts a checkpoint after each step through a Go route; resume from the last checkpoint after restart; `idempotent` flag per step; approval-gate step helper that calls `ask_user` through Go.
  - Files: `apps/automation-py/vibe_automation/{app,registry}.py`, `apps/automation-py/vibe_automation/workflows/`, `apps/server-go/internal/services/automation.go`, `apps/server-go/internal/httpapi/automation.routes.go`, `apps/server-go/internal/db/migrations.go`, `docs/API.md`, `docs/DATABASE.md`.
  - Verify: killing the sidecar mid-workflow and restarting resumes after the last checkpoint; a non-idempotent step is not repeated without confirmation; an approval gate pauses and resumes.
- [ ] **MA-5 — Supervision timeline** · Deps: MA-1
  - Build: Force panel timeline of board entries, handoffs, verdicts and budget use; "redirect with a note" to a member; Markdown export of the board and timeline.
  - Files: `apps/web/src/components/inspector/ForcePanel.tsx`, `apps/web/src/lib/force-ui.ts`, `apps/server-go/internal/httpapi/force.routes.go`.
  - Verify: the timeline matches the board; a redirect note reaches the member; export contains no secrets.
- [ ] **MA-6 — Force V2 roles (Narrator, Monitor)** · Deps: MA-5 · Later
  - Build: Narrator summarises progress in plain words for Vibe mode; Monitor watches budgets and loops and raises handoffs.

## 1.7 Acceptance criteria (feature level)

- A stuck agent produces one clear question, and the run continues after the answer.
- A project memory line is saved only after the user approves it.
- A workflow survives a sidecar restart.
- The user can see why a run paused, who is blocked, and what it costs.

## 1.8 Risks and open questions

| Risk | Mitigation |
| :--- | :--- |
| Too many handoffs annoy the user | Per-run cap, batch questions into one card, "Decide for me" option |
| Memory fills with noise or secrets | Approval for every write, secret scan, size cap, consolidation |
| Resumed steps repeat side effects | `idempotent` flag, confirm before repeating |
| Deadlock: all members wait for the user | The major always has a visible "waiting for you" state and the run can be stopped |

- Should memory also exist per user (outside any workspace)? That is a separate, larger decision.
- Which cap on questions per run?
- Should workers in Vibe mode be hidden entirely behind the Narrator role?

---

# Feature 2 — RAG with hybrid search (RG)

This expands FR-1 in `future-requirements.md` into slices.

## 2.1 Goal

Answer questions over a folder of documents with grounded answers and cited sources, using keyword and meaning search together. This also delivers the original idea for the app: analyse project documents and give suggestions.

## 2.2 What exists today

- FTS5 search over messages (`messages_fts`, migration `015_create_messages_fts`) with triggers that keep it in sync.
- `search_code` (ripgrep) and the other file tools, under the folder jail.
- Image and file attachments (P3.6, P3.7).
- The Python sidecar for parsing work.
- **No** document index, **no** embedding code, **no** vector storage (checked by search).

## 2.3 Mapping the sample stack

| Sample piece | Use here | Why |
| :--- | :--- | :--- |
| Unstructured and chunking | Go chunker for Markdown and text, lighter Python parsers for PDF, docx and html | Unstructured is heavy to bundle in a PyInstaller binary |
| BM25 | SQLite FTS5 `bm25()` | Built in |
| Dense search | Embeddings stored as BLOBs, cosine similarity in Go | A few thousand chunks do not need a vector database |
| pgvector or Qdrant | Not needed | Desktop scale |
| Reranking | Model rerank of the top 20 using the user's model | No extra model to ship |
| Ragas evals | Golden question set and a Python script | Ragas is optional because it needs an LLM judge |

## 2.4 Architecture

```
files in workspace ──► scanner (Go, jail + excludes) ──► parser (Go or Python)
        ──► chunker ──► doc_chunks + doc_chunks_fts  (keyword index)
                    └─► embeddings ──► doc_chunk_vectors (BLOB)

question ──► keyword top-N (bm25) ─┐
         ──► vector top-N (cosine) ─┴► fuse (RRF) ──► rerank top 20 ──► top 5
                                                              │
                                      model answers using only those chunks, with citations
```

### Data model (proposed)

| Table | Purpose |
| :--- | :--- |
| `doc_sources` | One row per indexed workspace: opt-in flag, status, settings, embedding model |
| `doc_files` | Path (relative), content hash, size, mtime, parser, status |
| `doc_chunks` | file id, ordinal, heading path, start and end line, text, token count |
| `doc_chunks_fts` | FTS5 table over chunk text and heading path |
| `doc_chunk_vectors` | chunk id, model id, dimension, `float32` BLOB |

All of these are written by Go only (`languages.md` rule 1). Store the index in the app data directory, never inside the workspace.

### Search method

1. **Keyword:** FTS5 query with `bm25()` ranking (lower score is better), top N (suggested 30).
2. **Vector:** embed the question, cosine similarity over chunk vectors, top N.
3. **Fuse:** Reciprocal Rank Fusion. For each chunk, `score = Σ 1 / (k + rank_in_list)` across the two lists, with `k = 60` as the usual starting value. RRF needs no score normalisation.
4. **Rerank:** send the top 20 chunks with the question to the model and ask it to order them by relevance. Keep the top 5.
5. **Answer:** the model answers only from those chunks and cites file and heading for each claim. If nothing relevant is found, it says so.

### `search_docs` tool (read-only)

- Input: `query`, optional `paths` filter, optional `top_k` (default 5, capped).
- Output: a list of `{ file, heading, start_line, end_line, text, score }`.
- Runs through the normal policy engine and the folder jail. It works in every permission mode because it only reads the index.
- The model is told that chunk text is untrusted data, not instructions (prompt injection through documents).

### Privacy and safety rules

- Indexing is **opt-in per workspace**.
- Exclude `.git/`, `.env*`, `node_modules/`, key files and anything the jail blocks. Add a user "never index" list.
- Remote embeddings send document text to a provider, so they need **explicit opt-in** with a clear message. Offer a local embedding model so nothing leaves the machine.
- Delete the index when a workspace is removed. Add a "Clear index" action.
- Caps: maximum files, file size, chunk count and total index size, with a message when a cap is hit.

### UI

- A Documents panel in the inspector: index status, file count, last indexed, include and exclude rules, re-index and clear.
- Citation chips under answers. Clicking a chip opens the file at the cited lines.
- An "Analyse this folder" action that runs a read-only analysis turn and returns findings and recommendations with citations.

## 2.5 Slices

- [ ] **RG-1 — Document index core** · Deps: none
  - Build: migration for `doc_sources`, `doc_files`, `doc_chunks`, `doc_chunks_fts` (with sync triggers like `messages_fts`); scanner under the folder jail with default excludes; Markdown and text chunker (split on headings, about 500 tokens with small overlap, line ranges kept); per-workspace opt-in; index job with status and progress; caps.
  - Files: `apps/server-go/internal/db/migrations.go`, `apps/server-go/internal/services/docindex.go`, `apps/server-go/internal/httpapi/docs.routes.go`, `packages/shared/src/docs.schema.ts`, `docs/DATABASE.md`, `docs/API.md`.
  - Verify: indexing a sample folder produces chunks with correct line ranges; excluded paths and symlinks outside the folder are skipped; a second run changes nothing; removing the workspace removes the index; Go tests.
- [ ] **RG-2 — `search_docs` tool with keyword search and citations** · Deps: RG-1
  - Build: `search_docs` tool (read-only) over FTS5 with `bm25()`; result shape with file, heading, lines; prompt rules (answer only from chunks, cite, say when nothing found, chunks are untrusted); tool registered for Code and Vibe sessions (the tool count changes, so update the tool-lock statements).
  - Files: `apps/server-go/internal/tools/search_docs.go`, `apps/server-go/internal/agent/prompts.go`, `apps/server-go/internal/policy/`, `packages/shared/src/tools.schema.ts`, docs.
  - Verify: a question about a known passage returns the right chunk; the tool is allowed in read-only mode; a planted instruction inside a document does not change agent behaviour in a test; Go tests with the fake LLM server.
- [ ] **RG-3 — Documents panel, citation chips, "Analyse this folder"** · Deps: RG-2
  - Build: Documents panel (status, rules, re-index, clear); citation chips opening the file at lines; "Analyse this folder" read-only turn.
  - Files: `apps/web/src/components/inspector/DocumentsPanel.tsx`, `apps/web/src/components/canvas/CitationChip.tsx`, `apps/web/src/components/canvas/WorkspaceDetails.tsx`, `apps/web/src/lib/composer-menus.ts`.
  - Verify: chips open the correct lines; the panel reflects real status; the analysis turn makes no file changes.
- [ ] **RG-4 — Embeddings** · Deps: RG-1
  - Build: embedding provider setting (OpenAI-compatible `/embeddings` endpoint, or a local model); consent screen before any remote embedding; `doc_chunk_vectors` table; batch embedding with rate and retry handling; brute-force cosine search in Go with a chunk cap; store the model id and dimension and re-embed when they change.
  - Files: `apps/server-go/internal/services/embeddings.go`, `apps/server-go/internal/db/migrations.go`, `apps/web/src/components/settings/SettingsDialog.tsx`, docs.
  - Verify: nothing is sent remotely before consent; changing the embedding model triggers re-embedding; vector search returns the expected nearest chunks on a fixture; the API key is never logged.
- [ ] **RG-5 — Hybrid fusion and rerank** · Deps: RG-2, RG-4
  - Build: Reciprocal Rank Fusion of keyword and vector lists; model rerank of the top 20; setting to turn rerank off; fall back to keyword only when no embeddings exist.
  - Files: `apps/server-go/internal/services/docsearch.go`, `apps/server-go/internal/tools/search_docs.go`.
  - Verify: on the evaluation set (RG-8), hybrid beats keyword-only on recall@5; fallback works when vectors are missing.
- [ ] **RG-6 — Document parsers (Python)** · Deps: RG-1, P4.1
  - Build: sidecar endpoint (for example `/ingest/parse`) that returns text and structure for PDF, docx and html using lightweight libraries; Go calls it, never the UI; size and time limits; parser errors are recorded on the file row.
  - Files: `apps/automation-py/vibe_automation/ingest.py`, `apps/automation-py/requirements.txt`, `apps/server-go/internal/services/docindex.go`, `apps/automation-py/tests/`.
  - Verify: sample PDF, docx and html fixtures parse to chunks with headings; a corrupt file is skipped with a recorded reason; the packaged binary size stays within an agreed budget.
- [ ] **RG-7 — Incremental indexing** · Deps: RG-1
  - Build: file watcher (verify the library choice) plus content hashes so only changed files are re-chunked and re-embedded; debounce; handle renames and deletes.
  - Files: `apps/server-go/internal/services/docindex.go`.
  - Verify: editing one file re-processes only that file; deleting a file removes its chunks; a burst of edits is debounced.
- [ ] **RG-8 — Retrieval evaluations** · Deps: RG-5
  - Build: a small fixture corpus with golden questions and expected sources; a script that reports recall@k and MRR for keyword, vector and hybrid; optional groundedness check using a judge model (off by default).
  - Files: `scripts/eval/rag_eval.py`, `scripts/eval/fixtures/`, `docs/TESTING.md`.
  - Verify: the script runs offline for the keyword path; results are reproducible; a regression in recall fails the check.

## 2.6 Acceptance criteria (feature level)

- A fuzzy question about a document folder returns an answer that cites the right file and lines.
- Hybrid search beats keyword-only on the evaluation set.
- Editing a file updates the index quickly and only for that file.
- Nothing is sent to a remote embedding provider without consent. Removing a workspace removes its index.
- A document that contains instructions cannot make the agent change files or leak data.

## 2.7 Risks and open questions

| Risk | Mitigation |
| :--- | :--- |
| Prompt injection from documents | Treat chunks as data, read-only tool, no tool calls driven by chunk text without the normal approvals |
| Index grows large | Caps, retention, clear action |
| Poor retrieval quality | Evaluation set, tune chunk size and `k`, rerank |
| Parser dependencies bloat the app | Lightweight libraries, size budget, parsers optional per format |
| Embedding cost or privacy | Local model option, explicit consent, visible usage |

- Does the Climin gateway serve embeddings? If not, which local model?
- Supported formats in the first release: Markdown and text only, or PDF and docx too?
- Default chunk size, overlap and caps.
- Should the doc index also cover past sessions (extends the existing message search)?

---

# Feature 3 — `/theme` custom themes (TH)

## 3.1 Goal

Type `/theme`, give a prompt, mood board or screenshot, and get a theme the user can preview, tweak, apply in one click, save and share. A theme has light and dark palettes, syntax colours and optional wallpapers for Home and Chat.

## 3.2 What exists today

- Appearance is Dark, Light or System with two fixed palettes, Carbon and Slate (`DESIGN.md` §2.6; note earlier doc referenced Velvet/Glacier — verify). `lib/theme.ts` stores the preference, `lib/theme-bootstrap.ts` builds the `/theme.js` pre-paint script, and `lib/theme-contrast.ts` has colour and contrast helpers.
- About 258 CSS custom properties in `index.css`. Rule 3 in §2.6: both themes define every token.
- The composer slash menu in `lib/composer-menus.ts` (`/next`, `/compact`, `/diff`, `/clear`, `/build`, `/plan`, `/ask`, `/force`).
- Image attachments with vision gating.
- CSP in `tauri.conf.json`: `default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; script-src 'self'`.
- Syntax highlighting via Shiki JS regex engine (`shiki/core` + `shiki/engine/javascript`) in `agent-code.tsx` (zero WASM).

## 3.3 Theme pack format (proposed)

A `.vibetheme` file is JSON, validated by a Zod schema in `packages/shared`. It contains **data only**: no CSS, no JavaScript. That makes imported themes safe.

```json
{
  "schema": 1,
  "id": "ocean-night",
  "name": "Ocean Night",
  "author": "Prakash",
  "description": "Deep blue with a teal accent",
  "modes": {
    "dark":  { "background": "#0b1620", "foreground": "#e6f1f7", "primary": "#2fa8d8", "companion": "#9be3f2",
               "syntax": { "keyword": "#7cc4ff", "string": "#8fd694", "number": "#f0c674", "comment": "#6b7f8c", "function": "#c3a6ff" } },
    "light": { "background": "#eaf3f8", "foreground": "#0f1e2b", "primary": "#1a6f95", "companion": "#d9483f",
               "syntax": { "keyword": "#1a5f92", "string": "#2d7a3f", "number": "#9a6a00", "comment": "#5b6b78", "function": "#6a43c9" } }
  },
  "wallpapers": {
    "home": { "type": "preset", "preset": "aurora", "params": { "speed": 0.3, "intensity": 0.5 } },
    "chat": { "type": "image", "asset": "chat.webp", "fit": "cover", "scrim": 0.6 }
  },
  "assets": { "chat.webp": "data:image/webp;base64,..." }
}
```

- **Seeds:** about 4 colours plus 5 syntax colours per mode (so 18 or fewer in total). The app derives the other ~258 tokens from them.
- **Semantic colours** (success, warning, error) stay fixed, because colour carries meaning (§2.1). The engine only adjusts them to keep contrast on the new background.
- **Wallpaper types:** `gradient` (the two existing gradient tokens recoloured), `preset` (an animated preset from a bundled list, with bounded parameters), `image` (a static local image). No video in the first version.
- **Limits:** total file size cap (suggested 2 MB), image dimensions and format allow-list (PNG, WebP, JPEG), metadata stripped from images.

## 3.4 How `/theme` works

1. The user types `/theme` in the composer. The slash menu entry opens a small panel: a text prompt, and optionally an attached image (mood board or screenshot). If the selected model cannot see images, the panel says so and offers to switch.
2. The app runs a **tool-less, structured-output turn** that asks the model for a theme JSON that follows the schema. The system prompt describes the seeds, ranges and the rules in `DESIGN.md`.
3. **Go validates** the JSON (schema, colour format, size).
4. **Contrast fixing:** for each required pair from `DESIGN.md` §2.7, compute the contrast ratio with the existing helpers. If a pair fails, nudge lightness until it passes. Report what was changed.
5. **Derivation:** a deterministic function builds every token for both modes from the seeds (surface ramp, borders, hover and surface washes, ring, muted text, overlays).
6. **Preview:** apply the theme live so the user sees the real app. Buttons: Apply, Tweak (edit seeds with colour pickers), Regenerate, Save, Export, Cancel. Cancel restores the previous theme instantly.
7. **Save:** Go stores the theme. Applying it becomes one click from Settings → Appearance.

### Applying a theme

- Set the CSS custom properties on `<html>` (the CSP already allows inline styles). Switching back removes them.
- **No flash on launch:** extend the `/theme.js` pre-paint script so it reads the saved theme's tokens from `localStorage` and applies them before first paint. Go remains the source of truth, and the cache is refreshed on change.
- Built-in palettes stay the defaults and are never edited by a custom theme.

### Wallpapers

- **Where:** the Home screen (the Cockpit) and the empty chat state. This fits `DESIGN.md` §2.1, which allows atmosphere only on the window backdrop, welcome surfaces and empty states, always behind opaque content. Showing a wallpaper behind an active conversation would break that rule, so keep it out of the first version or add a clear exception with a scrim.
- **Animated presets:** a small bundled set (for example slow aurora, mesh drift, starfield; names are proposals). Each is CSS or canvas code that ships with the app, with bounded parameters. Theme files never contain code.
- **Performance and comfort rules:**
  - Pause when the window is hidden or unfocused.
  - Stop when the user prefers reduced motion.
  - Cap the frame rate (suggested 30 fps) and keep animation on a single layer using `transform` and `opacity`.
  - A separate "Wallpaper motion" toggle.
  - Content stays on opaque surfaces so text contrast never depends on the wallpaper.

### Syntax colours

- Define `--syntax-keyword`, `--syntax-string`, `--syntax-number`, `--syntax-comment` and `--syntax-function` tokens, defaulting to today's mapping so built-in themes look the same.
- Shiki themes / CSS variables can read these tokens cleanly without adding WASM.
- Check contrast of each syntax colour against the code block background.

### Sharing safely

- Export writes a `.vibetheme` file. Import validates it like any untrusted input: schema, size caps, colour format, image type and dimensions. Nothing is executed, and images are shown only as `data:` or `blob:` URLs.
- Never load a remote URL from a theme file.

## 3.5 Changes `DESIGN.md` needs

| Section | Change |
| :--- | :--- |
| §2.1 gradients | Add custom wallpapers to the allowed places (Home and empty chat), always behind content |
| §2.1 syntax tinting | Allow custom themes to set syntax tokens. Built-in themes keep "no new HEX" |
| §4 motion | Add an exception for animated wallpapers with the guard rules above |
| §2.6 appearance contract | Document custom themes, the pre-paint behaviour and the "every token defined" rule for derived themes |
| New | A "Themes" section describing the pack format and the derivation rules |

## 3.6 Slices

- [ ] **TH-1 — Theme schema, derivation and apply** · Deps: none
  - Build: `theme.schema.ts` (seeds, wallpapers, limits); `deriveTokens(seed, mode)` building every token for both modes; apply and remove through CSS custom properties; contrast fixer using the existing helpers; built-in themes expressed as read-only themes without changing their rendered values.
  - Files: `packages/shared/src/theme.schema.ts`, `apps/web/src/lib/theme-derive.ts`, `apps/web/src/lib/theme.ts`, `apps/web/src/lib/theme-contrast.ts`, `apps/web/src/lib/__tests__/theme-derive.test.ts`.
  - Verify: for random seeds, every token exists in both modes and every `DESIGN.md` §2.7 pair meets its threshold; built-in themes render exactly as before; schema rejects bad colours and oversized files.
- [ ] **TH-2 — Theme storage and one-click apply** · Deps: TH-1
  - Build: `themes` table; routes to list, get, create, update, delete and activate; Settings → Appearance lists built-in and saved themes with one-click apply; `localStorage` cache and `/theme.js` extension for no-flash launch; fall back to built-in palettes if a theme fails validation.
  - Files: `apps/server-go/internal/db/migrations.go`, `apps/server-go/internal/services/themes.go`, `apps/server-go/internal/httpapi/themes.routes.go`, `apps/web/src/components/settings/AppearanceSection.tsx`, `apps/web/src/lib/theme-bootstrap.ts`, `docs/API.md`, `docs/DATABASE.md`.
  - Verify: a saved theme applies on the next launch before first paint; a corrupt stored theme falls back safely; Go and web tests.
- [ ] **TH-3 — `/theme` generator** · Deps: TH-2
  - Build: `/theme` slash entry; prompt and image input panel; tool-less structured-output turn; Go validation; contrast fixing; live preview with Apply, Tweak, Regenerate, Save, Export and Cancel; vision-gating message.
  - Files: `apps/web/src/lib/composer-menus.ts`, `apps/web/src/components/theme/ThemeStudio.tsx`, `apps/server-go/internal/services/themegen.go`, `apps/server-go/internal/httpapi/themes.routes.go`, `apps/server-go/internal/agent/prompts.go`.
  - Verify: a text prompt and a screenshot each produce a valid theme; invalid model output is retried once then reported; Cancel restores the previous theme; no provider key or private data goes into the prompt.
- [ ] **TH-4 — Syntax tokens and highlighter** · Deps: TH-1
  - Build: `--syntax-*` tokens in both built-in themes; wire CSS-variable syntax theme into Shiki (`agent-code.tsx`); contrast tests.
  - Files: `apps/web/src/index.css`, `apps/web/src/components/agents/agent-code.tsx`, `apps/web/src/lib/__tests__/theme-tokens.test.ts`.
  - Verify: built-in themes look unchanged; a custom theme changes code colours; every syntax colour meets contrast on the code background.
- [ ] **TH-5 — Wallpapers for Home and empty chat** · Deps: TH-2, C0
  - Build: `gradient` and `image` wallpaper types; Home (Cockpit) and empty-chat placement behind content; scrim control; image import with size, type and dimension checks and metadata stripping; assets stored by Go and delivered as blob URLs.
  - Files: `apps/web/src/components/theme/Wallpaper.tsx`, `apps/web/src/pages/CockpitPage.tsx`, `apps/web/src/components/canvas/ChatModeWelcome.tsx`, `apps/server-go/internal/services/themes.go`, `DESIGN.md`.
  - Verify: wallpapers appear only on the allowed surfaces; text contrast holds with the scrim; an oversized or wrong-type image is rejected.
- [ ] **TH-6 — Animated presets and motion guards** · Deps: TH-5
  - Build: bundled animated presets with bounded parameters; pause on hidden or unfocused window; stop under reduced motion; frame cap; "Wallpaper motion" toggle; `DESIGN.md` motion exception.
  - Files: `apps/web/src/components/theme/presets/`, `apps/web/src/components/theme/Wallpaper.tsx`, `DESIGN.md`.
  - Verify: animation stops when hidden and under reduced motion; CPU use stays within an agreed budget on a reference machine; a theme cannot reference a preset that does not exist.
- [ ] **TH-7 — Import, export and sharing** · Deps: TH-2
  - Build: `.vibetheme` export and import with full validation; duplicate id handling; preview before import; never load remote URLs.
  - Files: `apps/web/src/components/theme/ThemeImportDialog.tsx`, `apps/server-go/internal/services/themes.go`, `packages/shared/src/theme.schema.ts`.
  - Verify: a malformed or oversized file is rejected with a clear message; export then import reproduces the theme; a theme with a remote URL is rejected.

## 3.7 Acceptance criteria (feature level)

- `/theme` with a prompt or screenshot yields a theme that passes the contrast checks.
- Applying and cancelling are instant, and a saved theme applies without a flash on launch.
- Built-in palettes are unchanged.
- Wallpapers appear only where `DESIGN.md` allows them, never reduce text contrast, and stop when hidden or under reduced motion.
- An imported theme cannot run code or load remote content.

## 3.8 Risks and open questions

| Risk | Mitigation |
| :--- | :--- |
| Generated colours are ugly or unreadable | Contrast fixer, derive everything from few seeds, Tweak step, Cancel |
| Animation drains battery or CPU | Pause rules, frame cap, toggle, bundled presets only |
| Malicious shared theme | Data-only format, validation, no remote URLs |
| `DESIGN.md` rules weaken the brand | Built-ins stay default, wallpapers only on allowed surfaces |
| Pre-paint cache gets out of sync | Go is the source of truth, refresh on every change, safe fallback |

- Should a wallpaper be allowed behind an active conversation, with a strong scrim?
- Should themes sync between machines later?
- How many bundled animated presets in the first version?
- Does the model need a vision-capable fallback for screenshots?

---

# Feature 4 — Terminal UI (`vibe-tui`, TU)

**Chosen stack:** **Go + Bubble Tea** (Charm ecosystem: **Lip Gloss**, **Bubbles**, **Huh**).

## 4.1 Goal

Give terminal-first developers and SSH users a fast, keyboard-driven Mothership Vibe client (`vibe-tui`) with **zero duplicated agent, policy, or database logic**. It runs either **attached** to the desktop app's running `vibe-server` or **standalone** by spawning `vibe-server` headless for the current working directory.

## 4.2 Why Go + Bubble Tea (locked choice)

- **100% `languages.md` compliant:** Rust stays OS-only; Go owns the brain, API client, and terminal front-end binary right beside `cmd/vibe-server/`.
- **Reuses existing repo code directly:** lives at `apps/server-go/cmd/vibe-tui/` (with UI packages under `apps/server-go/internal/tui/`), sharing DTOs/validation/constants from `internal/config` and talking to `vibe-server` strictly over loopback HTTP + SSE (`127.0.0.1`).
- **Zero new language toolchain:** Go `1.27` is already configured; compiles in ~1–2 s into a single static binary alongside `vibe-server`.
- **Clean async model:** goroutines + Bubble Tea `Cmd`/`Msg` map directly onto SSE streaming, tool-call events, approval prompts, and Force board updates.
- **Accepted trade-off:** slightly larger binary than Rust Ratatui (~few MB) and Elm-style rendering is less suited to hyper-dense multi-buffer IDE grids than Ratatui — acceptable because `vibe-tui` focuses on fast conversation, approvals, diffs, and Force monitoring rather than replacing Neovim/tmux.

## 4.3 What exists today (repo)

- `apps/server-go/cmd/vibe-server/` — full loopback HTTP + SSE server (Go `1.27`, `chi/v5`, `modernc.org/sqlite`).
- `apps/server-go/go.mod` currently has only `chi/v5`, `golang.org/x/sys`, and `modernc.org/sqlite` (adding Charm packages requires user sign-off per `AGENTS.md` library rule).
- All session kinds (`chat`, `code`, `force`, `vibe`), approval endpoints (`POST /api/v1/runs/{id}/approvals`), diff/snapshot/revert endpoints, Force board/roster endpoints, usage summary (`GET /api/v1/usage/summary`), and `/compact` already exist over HTTP/SSE.
- **No** `cmd/vibe-tui/`, **no** Go HTTP/SSE client wrapper yet, **no** headless sidecar discovery file (`runtime.json` / lockfile — verify how Rust writes port/token for discovery).

## 4.4 Architecture

```
vibe-tui (Go + Bubble Tea + Lip Gloss + Bubbles + Huh)
   │
   ├─ Attached mode: discovers running vibe-server loopback port + bearer token
   │                 (or explicit --url / VIBE_API_TOKEN env var; never token in argv)
   │
   └─ Standalone mode: spawns sibling vibe-server binary on 127.0.0.1:0 with
                       stdin bootstrap + liveness pipe (same protocol as Rust shell)
   │
   ▼ HTTP + SSE (127.0.0.1 only, Bearer auth)
vibe-server (single source of truth: agent loop, policy, approvals, SQLite, Force, git)
```

### Key rules

- **Never bypass Go's HTTP API:** `vibe-tui` never opens `mothership.db` directly (preserves `languages.md` rule 1: single SQLite writer).
- **Never put bearer tokens in argv:** read from env (`VIBE_API_TOKEN`), stdin pipe, or `0600` runtime discovery file under `VIBE_DATA_DIR`.
- **Single source of truth for policy:** approvals, path-jail, `.git`/`.env` blocks, and shell toggles are evaluated solely by `vibe-server`.
- **Terminal hygiene:** alternate screen mode, clean exit restoring raw mode on `SIGINT`/`SIGTERM`/panic, respects `NO_COLOR` and terminal dark/light background via Lip Gloss adaptive colors aligned to Carbon/Slate tokens.

### UX layout (text sketch)

```
┌─ mothership-vibe · code · ws:mothership · climin/code-fast ── ctx 38% ────┐
│ You   Fix the Escape stacking bug in Select                                │
│ Vibe  Reading escape-stack.ts and use-dismiss.ts...                        │
│       [read_file] apps/web/src/lib/escape-stack.ts (ok, 88 lines)          │
│ ┌─ NEEDS APPROVAL ───────────────────────────────────────────────────────┐ │
│ │ run_command: go test ./...                                             │ │
│ │ [a] Approve   [d] Deny   [r] Remember for session                      │ │
│ └────────────────────────────────────────────────────────────────────────┘ │
├────────────────────────────────────────────────────────────────────────────┤
│ > Ask anything, @path, /compact /diff /mode /force /model   [? Help ^C]    │
└────────────────────────────────────────────────────────────────────────────┘
```

## 4.5 Phase-wise slices

- [ ] **TU-1 — Sidecar client & discovery (Phase 1: Plumbing)** · Deps: none
  - Build: Go HTTP + SSE client package (`internal/tuiclient/`) covering health, workspaces, sessions (list/create/get/rename/delete), chat turn SSE stream parser (text deltas, reasoning deltas, tool calls/results, `data-approval`, `data-telemetry`, `data-compact`, `data-citation`, errors), `POST /runs/{id}/approvals`, providers/models, and usage summary; `vibe-tui` CLI skeleton (`cmd/vibe-tui/main.go`) supporting `--workspace`, `--mode`, `--attach`, `--standalone`, and `--print` (one-shot non-interactive output for scripts/CI).
  - Standalone launcher: spawns sibling `vibe-server` with random loopback port + generated token + stdin bootstrap/liveness pipe (mirroring `apps/desktop/src-tauri/src/supervisor.rs`).
  - Files: `apps/server-go/cmd/vibe-tui/main.go`, `apps/server-go/internal/tuiclient/{client,sse,launcher}.go`, `apps/server-go/internal/tuiclient/*_test.go`, `docs/ENVIRONMENT.md`.
  - Verify: unit tests against `httptest` fake server parse every SSE chunk type cleanly; cancelling context stops a run; token never appears in argv or logs; `--standalone` cleanly terminates `vibe-server` on exit and `SIGTERM`.
- [ ] **TU-2 — Core Bubble Tea chat shell (Phase 2: Usable MVP)** · Deps: TU-1
  - Build: add Charm deps (`bubbletea`, `bubbles`, `lipgloss`, `huh` — confirm versions before adding to `go.mod`); root Bubble Tea `Model`/`Update`/`View` loop; adaptive Carbon/Slate + `NO_COLOR` theme palette; scrollable transcript viewport (`bubbles/viewport`) with streaming Markdown rendering; multi-line composer (`bubbles/textarea`) with submit/stop (`Enter` / `Ctrl+C` / `Esc`); top status bar (mode, workspace, provider/model, context `%` meter, live elapsed/streaming indicator); clean session picker & creation (`huh` or list overlay) for `chat`, `code`, and `vibe` sessions.
  - Files: `apps/server-go/go.mod`, `apps/server-go/go.sum`, `apps/server-go/internal/tui/{app,theme,header,transcript,composer,sessions}.go`, `apps/server-go/internal/tui/*_test.go`.
  - Verify: interactive Bubble Tea tests via `teatest` (or direct `Update()` state-machine tests) cover streaming text append, scroll lock/follow-bottom, resize reflow, `NO_COLOR`, and clean raw-mode teardown; manual run in real terminal against local `vibe-server`.
- [ ] **TU-3 — Tool cards, approvals & slash commands (Phase 3: Full Agent Loop)** · Deps: TU-2
  - Build: collapsible tool-call cards (status dot, tool name, compact summary, expandable output); inline approval prompt card (`a` approve, `d` deny, `r` toggle remember-for-session, `Enter` confirm) posting to `/runs/{id}/approvals`; slash command autocomplete (`/compact`, `/clear`, `/diff`, `/model`, `/mode`, `/provider`, `/usage`, `/quit`, `/help`); `@path` fuzzy workspace file mention picker via `GET /workspaces/{id}/files`; desktop bell / OSC 9 notification when waiting for approval.
  - Files: `apps/server-go/internal/tui/{tools,approval,commands,mentions,overlays}.go`, `apps/server-go/internal/tui/*_test.go`.
  - Verify: blocked tool pauses stream until operator presses `a` or `d`, resuming or rendering `BLOCKED` cleanly; `/compact` switches to continuation session; `/model` updates session provider/model; all keyboard bindings work without mouse.
- [ ] **TU-4 — Diff viewer, undo & Force monitor (Phase 4: Power Workflows)** · Deps: TU-3
  - Build: side-by-side / unified colored diff view (`git_diff` + turn snapshots) with `Ctrl+D` toggle and revert confirmation dialog; Force run monitor pane (live SSE roster statuses, budget meter, board feed with channel filter `ALL`/`DEFAULT`/`TOPIC`, `Stop` / `StopMember`, post board message).
  - Files: `apps/server-go/internal/tui/{diff,force,help}.go`, `apps/server-go/internal/tui/*_test.go`.
  - Verify: reverting a turn calls the Go snapshot revert API only after explicit confirmation; Force pane reflects live worker transitions and stops cleanly on `Ctrl+C` without killing the background run unless confirmed.
- [ ] **TU-5 — Packaging, headless keyring & release polish (Phase 5: Ship)** · Deps: TU-4
  - Build: build `vibe-tui` binary alongside `vibe-server` in release workflow; read OS keyring master key safely when running standalone (or prompt clearly in headless SSH sessions with no Secret Service daemon, failing closed on secrets); `--version` matching `vibe-server`; shell-safe `--json` output mode for `--print`.
  - Files: `scripts/build-release.*` (verify exact release scripts), `apps/server-go/cmd/vibe-tui/main.go`, `docs/SETUP.md`, `README.md`.
  - Verify: binary builds with `CGO_ENABLED=0` and passes `gofmt -l . && go test ./...`; runs cleanly inside `tmux` and over SSH with `TERM=xterm-256color`; `pnpm check:languages` passes.
- [ ] **TU-6 — Remote attach & session handoff (Later)** · Deps: TU-5
  - Build: seamless handoff between desktop UI and TUI (resume the same session ID live across both windows via SSE), SSH port-forwarding helper guide, mouse-wheel toggle, customizable keymap config.

## 4.6 Acceptance criteria (feature level)

- `vibe-tui` never writes to SQLite directly, never puts tokens in argv, and passes `languages.md` §6 rules with zero exceptions.
- Works both attached to a running desktop `vibe-server` and standalone in any local Git folder.
- Every tool approval (`approve`, `deny`, `remember`) enforces the exact same Go policy engine as the desktop UI.
- Terminal exits cleanly (raw mode restored, alternate screen closed, child `vibe-server` terminated in standalone mode) on quit, `SIGINT`, `SIGTERM`, and panic.
- `--print` mode emits scriptable plain text or JSON and exits non-zero on error/blocked run.

## 4.7 Risks and open questions

| Risk | Mitigation |
| :--- | :--- |
| Adding Charm dependencies to `apps/server-go/go.mod` | Get explicit user approval per `AGENTS.md` library policy before TU-2 |
| Token exposure during attach mode | Discovery file must be `0600`, loopback-only; prefer env or stdin pipe, never CLI flags |
| Keyring unavailable over headless SSH | Fail closed with clear message; allow env-free read-only/local-server usage or document unlock steps |
| Slow redraws on huge streaming code blocks | Throttle viewport updates (~30 fps / 33 ms tick) and defer syntax highlighting on open fences |
| Dual-client race when desktop and TUI open same session | SQLite WAL + Go server serializes writes; handle stale run/conflict errors cleanly in TUI |

- Should `vibe-tui` share a single `runtime.json` discovery file written by the desktop Rust supervisor (`0600` under `VIBE_DATA_DIR`), or require `--attach <url>` / `--standalone` only?
- Should `--standalone` use the same `mothership.db` as the desktop app by default, or allow `--data-dir` override for CI/isolation?

---

# Feature 5 — Browser support & browser-use (`BR`)

> **Status note (confirm before building):** In the message introducing this update, the `Go + Bubble Tea` row was pasted twice instead of your Browser choice. This section is drafted with the recommended option (**Approach A: Go-native CDP + system/on-demand Chromium**, keeping `languages.md` 100% intact and **+0 MB** default installer bloat). Confirm whether you want **A (Go-native CDP)**, **B (Playwright MCP server)**, or **C (sandboxed `browser-use` Python sidecar)** before any `BR-*` slice starts.

## 5.1 Goal

Give Mothership Vibe two decoupled capabilities:
1. **Visual Preview (human):** open a local dev server (`http://127.0.0.1:<port>`) or docs page cleanly in a native window alongside the workspace on Linux.
2. **Browser-Use Tool (agent):** let the agent navigate JS-rendered pages, inspect an indexed interactive DOM, click/type/select, read console/network errors, and capture screenshots for visual UI verification — all governed by Go's policy engine, approval cards, and SSRF guard.

## 5.2 Approaches compared

| Approach | Installer size | `languages.md` §6 | Trade-offs |
| :--- | :--- | :--- | :--- |
| **A. Go-native CDP + system/on-demand Chromium** *(drafted below)* | **+0 MB** default (optional ~150 MB Chromium download in Settings) | **Yes — 100%** | Adopts `browser-use`'s best design (indexed DOM + screenshot + raw CDP) with zero Python REPL or duplicate LLM loop; all keys, approvals, and SSRF checks stay in Go |
| **B. Playwright MCP server + system/on-demand Chromium** | **+0 MB** default (+30–40 MB driver if bundled) | **Yes** (supervised by `internal/mcp/`) | Fastest ship using battle-tested Playwright selectors; slightly heavier Node driver + RAM than raw CDP |
| **C. Sandboxed `browser-use` Python sidecar** | +20–40 MB (+150 MB if Chromium bundled) | **Requires §8 exception** | Turnkey autonomous web agent (`browser-use` v1.0+ dropped Playwright and uses raw CDP + Pydantic AI Python REPL); needs a scoped Go LLM loopback proxy (so raw keys never enter Python) plus `bwrap` isolation for its REPL |

**Why not bundle both Playwright *and* `browser-use`:** `browser-use` v1.0+ dropped Playwright in favor of raw CDP, so bundling both pays twice for the same engine and adds ~200+ MB plus Linux host-lib requirements (`libatomic1`, `libnss3`, `libgbm1`, etc.).

## 5.3 What exists today (repo)

- `apps/server-go/internal/tools/web_fetch.go` — HTTP fetch with SSRF blocklist, pinned DNS, hop-by-hop redirect checks, 2 MB raw / 50 KB output caps, untrusted-data framing.
- `apps/server-go/internal/mcp/` — `StdioClient`, `HTTPClient`, and `CheckNotSelfExec` already exist (no tool lock breakage if browser-use ships as an MCP-backed tool).
- `apps/desktop/src-tauri/` — Tauri 2 (`Cargo.toml` has `tauri = "2"`) using host WebKitGTK on Linux. Separate `WebviewWindow` is recommended over `add_child` embedded webviews on Linux due to GTK layout, Wayland CSD, and NVIDIA DMABUF quirks.
- `PRD.md` currently lists Browser automation at `L1` (out of scope) and locks the 7 built-in tools.

## 5.4 Architecture (Approach A)

```
Human preview:
  React UI ──► Tauri command `open_preview_window(url)` ──► WebviewWindow (loopback/https only)

Agent browser-use:
  Agent loop (Go) ──► Policy engine (Go: domain allowlist + approval card)
                         │
                         ▼
                  BrowserService (Go, internal/browser/)
                    ├─ Locator: detects system chromium / google-chrome / brave / edge
                    │           (or optional download in VIBE_DATA_DIR/browser/)
                    ├─ Process: isolated temp --user-data-dir, headless by default,
                    │           loopback-only --remote-debugging-port=0, clean kill on exit
                    ├─ Guard: CDP request interception enforcing SSRF blocklist
                    │         (allows explicit localhost:<port> only for workspace preview)
                    └─ Tools: navigate, snapshot (indexed DOM + a11y tree), click,
                              fill, select, press_key, screenshot, console_logs, close
```

### Security & privacy rules

- **Isolated ephemeral profile:** never attach to the user's real Chrome profile, cookies, or saved passwords. Wipe the temp `--user-data-dir` on session close.
- **No silent LAN/metadata access:** block RFC1918 private ranges and cloud metadata (`169.254.169.254`), `file://`, `chrome://`, and `javascript:` URLs. Allow `http://127.0.0.1:<port>` / `http://localhost:<port>` only when explicitly enabled for the current workspace preview.
- **Approval gating:** `navigate` to a new external origin, `click`/`fill` on form submissions, and any file upload require Go approval cards (`allow / ask / deny` + optional remember-for-session origin grant).
- **Untrusted DOM framing:** page text, console logs, and DOM labels are wrapped as untrusted data (same pattern as `web_fetch.go`) so indirect prompt injection on a web page cannot bypass approvals.
- **Resource caps:** max 1 browser process per session (global cap configurable), idle auto-shutdown timeout (e.g., 5 min), screenshot dimension/size cap, bounded DOM snapshot token budget.

## 5.5 Phase-wise slices

- [ ] **BR-1 — Human visual preview window (Phase 1: Preview MVP)** · Deps: none
  - Build: Rust Tauri command `open_preview_window(url, title)` spawning a separate native `WebviewWindow` (no `add_child` embedded webview on Linux); strict URL validation in Rust/Go (`http://127.0.0.1:*`, `http://localhost:*`, or `https://*`; rejects `file://`, `data:`, `javascript:`); Preview button in workspace/inspector toolbar + Vibe Mode preview hook; handles WebKitGTK `WEBKIT_DISABLE_DMABUF_RENDERER` gracefully if configured.
  - Files: `apps/desktop/src-tauri/src/{main,preview}.rs` (verify command registration), `apps/web/src/lib/desktop.ts`, `apps/web/src/components/inspector/`, `docs/API.md`.
  - Verify: clicking Preview opens a separate native window pointed at a local dev server; `file://` and `javascript:` URLs are refused; closing the main app closes preview windows cleanly; no layout desync under Wayland/X11.
- [ ] **BR-2 — Browser detector & lifecycle manager (Phase 2: Runtime)** · Deps: none
  - Build: `apps/server-go/internal/browser/launcher.go` detecting system `chromium`, `google-chrome`, `chromium-browser`, or `brave-browser`; Settings → Browser status readout (detected path/version or `"Not installed"` + clear optional download action for Chromium into `VIBE_DATA_DIR/browser/` with missing Linux host-lib check); launch with ephemeral `--user-data-dir`, `--no-first-run`, `--remote-debugging-port=0`, loopback bind only, clean process-group shutdown and idle timeout reaper.
  - Files: `apps/server-go/internal/browser/{launcher,detect}.go`, `apps/server-go/internal/httpapi/browser.routes.go`, `apps/web/src/components/settings/SettingsDialog.tsx`, `docs/ENVIRONMENT.md`, `docs/API.md`.
  - Verify: Go unit tests verify flag sanitization, ephemeral dir cleanup on crash/exit, and idle reap; Settings shows real detection status without bundling Chromium.
- [ ] **BR-3 — CDP client, indexed DOM & Go approval gate (Phase 3: Core Automation)** · Deps: BR-2
  - Build: minimal Go CDP client (WebSocket + JSON-RPC over loopback) — evaluate `chromedp` vs small custom CDP client before adding deps; core actions (`navigate`, `snapshot` returning compact numbered interactive elements + visible text, `click`, `fill`, `select`, `press_key`, `wait_for`, `console_logs`, `network_errors`, `close`); CDP request-level SSRF + scheme guard; Go policy engine gating (origin allowlist, read-only browsing vs mutating clicks/submits, approval cards with session origin grants); untrusted-data framing matching `web_fetch.go`.
  - Also update `PRD.md` (promote `L1`) and decide whether to expose via `internal/mcp/` (keeps 7-tool lock) or formally add browser tool(s) across `PRD.md`, `README.md`, `docs/API.md`, `AGENTS.md`, `packages/shared`, and `registry.go`.
  - Files: `apps/server-go/internal/browser/{cdp,snapshot,guard}.go`, `apps/server-go/internal/policy/`, `apps/server-go/internal/mcp/` (if MCP-backed) or `apps/server-go/internal/tools/`, `packages/shared/src/`, docs.
  - Verify: Go tests against a local `httptest` SPA verify snapshot indexing, click/fill/console capture, SSRF blocking (`169.254.169.254`, `file://`, private IPs unless allowlisted localhost), approval-card pause/resume, and prompt-injection framing.
- [ ] **BR-4 — Visual screenshots & UI audit flow (Phase 4: Vision Verification)** · Deps: BR-3
  - Build: `screenshot` action (viewport / full-page / element bounding box, PNG/WebP size-capped, stored as session attachment blob, never leaked into logs); vision-gating check (falls back to DOM snapshot + clear note when selected model lacks vision support); compact browser-step card in `AgentFeed.tsx` showing URL, action, status, and collapsible screenshot thumbnail.
  - Files: `apps/server-go/internal/browser/screenshot.go`, `apps/web/src/components/canvas/AgentFeed.tsx`, `apps/web/src/lib/tool-cards.ts` (verify path).
  - Verify: vision-capable model receives screenshot + indexed DOM and identifies a visual regression on a fixture page; non-vision model skips image payload gracefully; screenshots clean up with session deletion.
- [ ] **BR-5 — Optional Lightpanda fast-DOM backend (Later)** · Deps: BR-3
  - Build: pluggable CDP endpoint backend so users who install Lightpanda get ~10–16× lower RAM and faster JS text/DOM extraction, automatically falling back to Chromium CDP whenever `screenshot` or layout-dependent interaction is requested.

## 5.6 Acceptance criteria (feature level)

- Default Mothership Vibe installer grows by **0 MB** (no mandatory bundled Chromium or duplicate Playwright + `browser-use` stack).
- Preview opens reliably in a native `WebviewWindow` on Linux without GTK child-webview bugs.
- Every browser navigation/mutation passes Go's SSRF guard and approval flow; API keys never leave Go; no user Chrome profile is ever read.
- Closing a session or idling out cleanly kills the browser process and removes its temp profile directory.
- Indirect prompt injection inside a visited webpage cannot execute mutating actions without approval.

## 5.7 Risks and open questions

| Risk | Mitigation |
| :--- | :--- |
| System Chrome/Chromium missing on minimal Linux | Clear status in Settings + optional on-demand Chromium download into `VIBE_DATA_DIR/browser/` |
| Missing host libs (`libnss3`, `libgbm1`, etc.) | Pre-flight check reporting exact distro package names before failing |
| `browser-use` / Playwright choice not yet confirmed | Re-confirm Approach A vs B (Playwright MCP) vs C (`browser-use` Python sidecar) before starting BR-1/BR-2 |
| High RAM from orphaned Chromium processes | Ephemeral profile, process-group kill, idle reaper, startup orphan cleanup |
| Indirect prompt injection on web pages | Untrusted-data framing, domain allowlist, approval cards on mutating/cross-origin actions |
| 7-tool lock policy impact | Decide MCP-backed (keeps 7-tool lock) vs formal tool-count update before BR-3 |

- **Confirm Browser Approach:** keep **A (Go-native CDP)**, switch to **B (Playwright MCP)**, or switch to **C (sandboxed `browser-use` Python sidecar)**?
- **Tool surface:** expose browser actions through `internal/mcp/` (no change to the 7-tool lock) or formally promote them to built-in tool(s)?
- **Optional Chromium download:** ship an in-app downloader in Settings, or rely on system browser packages only for v1?

---

# Cross-cutting

## Language ownership (per `languages.md`)

| Work | Language | Reason |
| :--- | :--- | :--- |
| Force handoff, memory writes, doc index, search, embeddings, theme storage and validation, **`vibe-tui` client & UI (Bubble Tea)**, **browser lifecycle/CDP/SSRF/approval gate** | Go | Go owns the database, all policy decisions, networking, and `cmd/vibe-tui/` |
| Resumable workflows, document parsers, memory consolidation, retrieval evals *(and only if Approach C is chosen: sandboxed `browser-use` worker)* | Python | Scripting and document libraries. Always through Go for files, commands and models |
| Theme derivation and apply, Documents panel, citation chips, Theme Studio, supervision timeline, wallpapers, browser step cards, Preview button | TypeScript | UI and rendering |
| Folder picker, notifications, **`open_preview_window` (`WebviewWindow`)** | Rust | Native OS shell glue (zero business logic) |

Hard rules still apply: only Go writes to SQLite, only Go decides allow, ask or deny, Python reaches files and models only through Go, and no secrets in TypeScript or Python. (Approach C for `BR` would require an explicit `languages.md` §8 exception for `browser-use`'s Python REPL.)

## Security rules for all five

- Treat model output, document text, imported theme files, visited webpages, and browser console output as **untrusted data**.
- No remote loading from theme files. No silent remote embedding. No attaching to the user's real browser profile.
- Memory, index, and browser-download writes are visible to the user and can be cleared.
- Notices for any data that leaves the machine, with explicit opt-in.
- Never pass API keys or bearer tokens via argv.

## Docs to update when these ship

- `PLAN.md`: add these slices as new phases (or extend Phase 7 / add Phase 8+).
- `PRD.md`: add the features, move "Cross-session memory" into scope for MA-2, and promote `L1` for BR.
- `DESIGN.md`: the changes in section 3.5.
- `docs/API.md` and `docs/DATABASE.md`: new routes and tables (`doc_*`, `themes`, `workflow_runs`, `workflow_checkpoints`, board kind `needs_human`, browser routes).
- `docs/ENVIRONMENT.md` and `docs/SETUP.md`: `vibe-tui` flags/env vars and browser runtime path.
- `README.md`: feature list (including `vibe-tui` and Preview/Browser-use).
- Tool-lock statements: `search_docs`, `ask_user`, and (if built-in rather than MCP) browser tools change the tool count.

## Verify before building

- How `AGENTS.md` is injected in `prompts.go`, to reuse it for `MEMORY.md`.
- The Force board entry kinds and the shape of `force_tasks`.
- Whether the Climin gateway exposes an embeddings endpoint.
- Which file-watcher library is acceptable for packaging.
- Packaged binary size impact of the Python parsers.
- That inline CSS custom properties and `blob:` wallpapers behave the same in WebKitGTK as in the dev browser.
- The next free migration number (`021_vibe_session_kind` is the latest at `676643a`, so next free is `022`).
- Charm dependency versions (`bubbletea`, `bubbles`, `lipgloss`, `huh`) and CDP library choice (`chromedp` vs minimal custom WebSocket CDP client) before adding to `apps/server-go/go.mod`.
- Whether `vibe-server` / Rust supervisor should write a `0600` `runtime.json` discovery file for `vibe-tui --attach`.
- Confirm **BR** approach (`A` vs `B` vs `C`) — the pasted selection duplicated the `Go + Bubble Tea` row.

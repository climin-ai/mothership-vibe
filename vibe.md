# vibe.md — Building Mothership Vibe for Vibe Coders

**Status:** Proposal (binding spec) — shipped: Cockpit C0–C3 and Vibe mode VB-0…VB-2 are built (see `PLAN.md` Phase 7); remaining Vibe features VB-3…VB-11 are tracked below and in `PLAN.md`.
**Related docs:** `PRD.md`, `ARCHITECTURE.md`, `PLAN.md`, `languages.md` (who owns what), `future-requirements.md` (RAG, skills, HOL Guard), `cockpit.md` (the landing dashboard where users pick a mode).

**How to read this file:** every feature (VB-0 to VB-11) has the same parts: goal, what the user sees, how to build it, data and API changes, and acceptance criteria. File and folder names follow the current repo layout. Where I have not checked that something exists, it says "verify".

---

## 1. Who we are building for

**Persona: Sam, the idea-first builder.** Sam builds apps by talking to AI. Sam may not read code, rarely reads diffs, and is afraid of breaking things or leaking something. Sam wants working results, plain words and an easy undo.

The PRD personas (Maya, Arun, Lena) are all developers. Add Sam to the PRD so these defaults have a stated reason.

### Design principles for Sam

1. **Safe by default.** Nothing Sam does should be unrecoverable.
2. **Plain words first.** Technical detail is one click away, never in the way.
3. **Show, don't tell.** A running preview beats a description.
4. **Small steps.** Plan, build one step, check, repeat.
5. **No git or token knowledge needed.** Git stays underneath.
6. **Honest about cost and risk.** Say what will happen and what it may cost.

### The three modes

Mothership Vibe has three modes. **Vibe mode** is new and is the subject of this file. **Code mode** and **Chat mode** stay exactly as they are today, so developers never see their defaults change. This replaces the earlier idea of an "Experience level" setting.

| | Chat mode | Code mode | Vibe mode (new) |
| :--- | :--- | :--- | :--- |
| For | Questions and writing | Developers | Vibe coders (Sam) |
| Workspace | None | Local folder | Local folder |
| Tools | `web_fetch` only | The 7 tools | The 7 tools plus `ask_user` |
| Permissions | Not applicable | You choose the permission mode | Folder jail only, set by the app |
| Flow | Free chat | Build, Plan, Ask, `/next`, Force | Guided: idea, plan, build one step, preview, ship |
| Plan approval | Not applicable | Optional | Required before any code is written |
| Questions (VB-11) | Off | Open question (see VB-11) | "Ask a lot" |
| Turn summary | Normal message | Tool cards and raw diff | Plain-language "what changed and why" first |
| Approval cards | Not applicable | Tool name, arguments, rule | Plain wording plus a risk level |
| Run command | Not applicable | Off by default, toggle in settings | Guided one-time enable, sandbox required |
| Checkpoints | Not applicable | Per-turn snapshot, Revert button | Automatic, shown as a timeline |
| Shipping | Not applicable | Diff, commit, PR | Safety review checklist, then easy shipping |
| Force (multi-agent) | Not applicable | Available | Hidden at first |
| Jargon | Normal | Normal | Short tooltips |

All three modes run on the same agent engine. Each mode is a configuration (a "profile") of that engine, so a bug fix lands in all of them. See VB-0.

---

## 2. Where the work goes (per `languages.md`)

| Language | Vibe work |
| :--- | :--- |
| Go (`apps/server-go`) | Mode profiles and the `vibe` session kind, Plan enforcement, risk levels, preview process manager, safety scanner, checkpoints, budgets, GitHub device login, `ask_user` tool and question store |
| TypeScript (`apps/web`, `packages/shared`) | Cockpit (see `cockpit.md`) and Vibe layout, Plan card, question card, plain-language views, preview pane, timeline, ship checklist, glossary, new schemas |
| Rust (`apps/desktop/src-tauri`) | Open the browser for GitHub login, native notifications |
| Python (`apps/automation-py`) | `/next` and PLAN.md workflows (the guided build loop) |

All new decisions (allow, ask, deny, block shipping) stay in Go.

---

## 3. Build order

| Phase | Features | Why first |
| :--- | :--- | :--- |
| 0: Foundation | VB-0 Vibe mode (profile, `vibe` session kind, Vibe card on the Cockpit) | Every other feature lives inside Vibe mode, so it comes first |
| A: Trust | VB-1 Plain-language summaries, VB-2 Enforced Plan mode, VB-11 Ask-the-user questions, VB-6 Undo timeline | Sam must feel safe, understand what happens and stay in control of decisions. VB-4 builds on VB-11 |
| B: Results | VB-3 Run and preview, VB-4 Idea-to-plan interview, VB-8 Cost and loop control | Sam wants to see a working app |
| C: Ship | VB-5 Safety review, VB-7 Easy shipping | Sam must ship without leaking secrets |
| D: Learn | VB-9 Explain mode, VB-10 Screenshot-to-UI | Helps Sam grow and describe what they want |

Size key: S = small, M = medium, L = large.

---

## VB-0 — Vibe mode: the third session kind (Size: L)

**Goal:** A third mode where the app behaves exactly as this file describes, so vibe coders get one guided experience without configuring anything. Code mode and Chat mode do not change.

### What the user sees

- The Cockpit landing screen (see `cockpit.md`) with three big mode cards (Chat, Code, Vibe) as the way to start a session, and the mode shown on the session tab.
- **Vibe layout:** a guided stepper on the left (Idea, Plan, Build, Preview, Ship), the conversation in the middle, and the live preview and checkpoint timeline on the right. Raw tool cards, the permission-mode picker and the Force tab are hidden, with a "Show details" toggle for the curious.
- A one-time welcome that explains what Vibe mode does, what it will and will not touch, and that everything can be undone.
- An "Open in Code mode" action for users who grow into developers.

### Rules of Vibe mode

1. Folder jail only. No Extended Path or Full Disk.
2. Plan approval is required before any code is written (VB-2).
3. `ask_user` is on, at the "Ask a lot" level (VB-11).
4. Plain-language summaries and risk labels (VB-1).
5. Automatic checkpoints (VB-6).
6. Commands run only when a sandbox layer is active (VB-3).
7. Shipping goes through the safety review (VB-5).
8. Force is hidden at first.

### How to build it

1. **One engine, three profiles.** Add `internal/agent/profiles.go` with a profile type that bundles: the prompt block, the tool set, the default permission mode and which modes may be chosen, the default ask level, the summary style, and the step and question limits. Chat, Code and Vibe each map to one profile. The orchestrator takes a profile and does not branch on mode names anywhere else. Do not fork the agent loop.
2. **Session kind.** Sessions have a `kind` of `code`, `chat` or `force`. Add `vibe`.
   - **Database:** the `sessions` table has `CHECK (kind IN ('code', 'chat', 'force'))` in `internal/db/migrations.go`. SQLite cannot alter a CHECK constraint, so the migration must rebuild the table: create the new table, copy rows, drop the old one, rename, then recreate the indexes (for example `idx_sessions_kind_activity`) and re-add the other constraints (such as the rule that `force` needs a workspace). Run `PRAGMA foreign_key_check` afterwards and test that migrating twice is safe, like the existing migration tests.
   - **Service:** `internal/services/sessions.go` currently accepts only `code` and `chat` and checks which kinds need a workspace. Add `vibe` with the same workspace rule as `code`.
   - **Shared schema:** add `vibe` to `SESSION_KINDS` in `packages/shared/src/workspace.schema.ts` and to the create-session validation.
3. **Composer modes.** Code sessions use the composer modes `build`, `plan`, `next` and `ask`. In Vibe mode the guided flow sets these itself: the Plan step runs in `plan` (read-only, see VB-2) and the Build step runs in `build`. The user never picks them. This should avoid adding a new mode value, but verify against `SESSION_MODES` and the chat route's mode validation first.
4. **Enforce in Go, not only in the UI.** The profile must reject attempts to change the permission mode, enable Force, or skip plan approval, even from a hand-crafted request. Hiding a button is not enforcement (`languages.md` rule 2).
5. **UI.** Enable the Vibe card on the Cockpit (`cockpit.md`, step C3) and add the Vibe shell layout in `apps/web`. Reuse the existing components and hide, rather than rebuild, what Vibe mode does not need.
6. **Settings.** Vibe-specific settings (ask level, budget) live in their own section. This replaces the earlier `experience_level` setting, which is no longer needed.
7. **Convert.** Add an action that changes a `vibe` session to `code` in the same workspace, keeping its history and checkpoints. Do not allow the reverse by default.

### Decisions (proposed)

| Question | Proposal | Why |
| :--- | :--- | :--- |
| No git repo in the folder | Offer to run `git init` with consent when Vibe mode opens the folder | Snapshots and checkpoints depend on git |
| Commands without a sandbox | Refuse, and limit Vibe mode to static previews with a clear message | The user cannot judge the risk of running code |
| Force in Vibe mode | Hide at first | Too much complexity for a beginner |
| Switching modes | Vibe to Code only, through "Open in Code mode" | An escape hatch for users who grow |
| Naming | Keep "Vibe mode" and explain it on first run | The app is also called Mothership Vibe, which can confuse |

### Acceptance criteria

- A new Vibe session can be created only with a workspace, and appears with its mode on the tab.
- A hand-crafted request cannot change a Vibe session to Full Disk, enable Force, or skip plan approval.
- Code and Chat sessions behave exactly as before. All existing tests still pass.
- The migration succeeds on an existing database with sessions and Force data, passes `foreign_key_check`, and is safe to run twice.
- "Open in Code mode" keeps the session's messages and checkpoints.

### Tests

- **Go:** profile table tests (tools, permission mode, allowed modes per profile); session service tests for the `vibe` kind; migration test on a database that already contains code, chat and force sessions; policy tests that a Vibe session refuses forbidden changes.
- **Web (Vitest):** the Vibe card on the Cockpit, the hidden panels, and the convert action.
- **End to end:** create a Vibe session, run the plan approval flow, and convert to Code.

### Risks

- **Mode logic scattering.** If code checks mode names in many places, the modes drift apart. Keep decisions in the profile.
- **Table-rebuild migration.** A mistake could damage existing sessions. Back up the database before migrating and test on a copy with real data.
- **Two UIs to maintain.** Reuse components and limit Vibe mode to a layout and visibility layer.

---

## VB-1 — Plain-language summaries (Size: M)

**Goal:** Sam understands every turn without reading code.

**What the user sees**
- After each turn, a "What I did" card in simple words: what changed, why, and what to check.
- Approval cards that say what will happen ("The agent wants to install a package called express") plus a risk label: Low, Medium or High.
- Diff cards that show the plain summary first and the raw diff behind a "Show code" toggle.

**How to build it**
- **Where it applies:** only in Vibe mode, through the Vibe profile (VB-0). There is no separate setting. Files to check: `internal/agent/prompts.go` and the new `internal/agent/profiles.go`.
- **Prompt:** in `internal/agent/prompts.go`, add a Vibe-profile block to the system prompt asking the model to end each turn with a short summary in plain words, avoiding jargon. Put it in the dynamic part so the static prefix keeps its cache hits.
- **Summary chunk:** have the model produce the summary in a fixed block that Go converts into a `data-summary` stream chunk (same mechanism as the existing `data-run` and `data-telemetry` chunks in `internal/agent/stream.go`). If the block is missing, fall back to the normal message.
- **Risk levels:** add a function in `internal/policy/` that maps a tool call to Low, Medium or High.
  - Low: edit a file inside the folder (snapshots protect it).
  - Medium: run a command, install a package, fetch a web page.
  - High: touch a path outside the folder, delete files, anything the ruleset marks as `ask` because of `.env` guards.
- **Plain reasons:** add a lookup from `Decision.Rule` and `Decision.Source` (see `modes.go`) to a plain-language sentence. Code mode keeps the technical reason.
- **UI:** new components `SummaryCard` and a risk badge in `apps/web/src/components/canvas/`. Wrap the existing diff card with a "Show code" toggle.
- **Glossary:** a small `glossary.ts` of terms (commit, branch, dependency, port, build) rendered as tooltips.

**Data and API changes:** new `data-summary` chunk, new `risk` field on approval payloads. Update `packages/shared` schemas and `docs/API.md`.

**Acceptance criteria**
- In Vibe mode, every completed turn shows a summary card with no unexplained jargon.
- Every approval card shows a risk label and a plain sentence.
- Code mode views are unchanged.

---

## VB-2 — Enforced Plan mode with approval (Size: M)

**Goal:** Sam approves what will be built before any code changes. In Vibe mode this is required. In Code mode it stays optional, but the Plan composer mode becomes truly read-only.

**Current gap:** Plan mode is only a one-line prompt hint in `prompts.go`. The server accepts `plan` as a mode, but nothing in the policy code makes it read-only.

**What the user sees**
- Sam sends a request in Plan mode. The agent investigates and shows a Plan card: goal, steps in plain words, files likely to change, and risks.
- Buttons: Approve and build, Edit plan, Ask a question, Reject.
- After approval, the session switches to Build and follows the plan step by step.

**How to build it**
1. **Enforce read-only.** In the orchestrator, when the mode is `plan`, evaluate every tool call as if the permission mode were `read_only`. The policy engine already has a `read_only` mode (`internal/policy/modes.go`), so reuse it rather than inventing a new check. Blocked calls return the normal `POLICY_BLOCKED` result.
2. **Structured plan.** Require the model to finish a plan turn with a plan block in a fixed JSON shape: `{ goal, steps: [{ id, title, detail, files[], risk }], assumptions[], questions[] }`. Validate it in Go. If invalid, ask the model once to fix it.
3. **Stream chunk.** Emit a `data-plan` chunk so the UI renders a Plan card.
4. **Approval.** Add a route such as `POST /sessions/{id}/plan/approve` with the plan id and any edited steps. Go stores the approved plan in the session and switches the mode to `build`.
5. **Follow the plan.** In build mode, inject the approved plan into the dynamic prompt block, and mark steps done as the agent reports progress. Show progress in the UI.
6. **Edit.** Let Sam edit step text, remove steps, or add a note. Edits are saved with the plan version.

**Data and API changes:** a `plans` table (id, session_id, version, status, json, created_at) and a migration. Update `docs/DATABASE.md` and `docs/API.md`.

**UI:** `PlanCard` with step checkboxes, an edit mode, and the four buttons. Place it in `apps/web/src/components/canvas/`.

**Acceptance criteria**
- In Plan mode, a write or shell call is blocked and the agent is told why.
- No file changes until the user approves.
- An approved plan is visible during the build and marks steps done.
- Rejecting a plan changes nothing on disk.

---

## VB-3 — Run and preview (Size: L)

**Goal:** Sam sees the app working and can send errors straight back to the agent.

**What the user sees**
- A "Run app" button. The app starts and a live preview appears in the inspector.
- Logs in a small panel. If something fails, a "Fix this error" button sends the error to the agent.
- A one-time guided screen explains why running commands needs permission.

**How to build it**
- **Guided enable.** Today `run_command` is off by default (`VIBE_SHELL_ENABLED`). Add a first-run explanation with a clear Enable button that sets the workspace setting. Keep it per workspace. In Vibe mode, require an active sandbox layer before running anything (see VB-0). If none is available, limit the preview to static sites and explain why.
- **Detect how to run.** Add a Go service (for example `internal/services/preview.go`) that looks at the folder:
  - `package.json` scripts (`dev`, `start`).
  - Python (`app.py`, `manage.py`, `main.py`).
  - Static `index.html` (serve with a simple file server).
  Let the agent or Sam pick when unsure.
- **Start and supervise.** Spawn the command with the same sandbox and env scrubbing as `run_command`. Kill the whole process group on stop or app exit. Stream stdout and stderr to the UI.
- **Port discovery.** Read the port from the log output, or assign one through the `PORT` environment variable. Bind to loopback only.
- **Preview pane.** Show the page in an iframe in the inspector. Verify the webview content security policy: the current policy allows connections to `127.0.0.1` but you will need to allow framing of `http://127.0.0.1:*`. Use the iframe `sandbox` attribute.
- **Error capture.** Keep the last N log lines. The "Fix this error" button sends them to the agent with a short instruction. Optionally parse common error shapes to highlight the failing file.
- **Limits.** One preview per workspace, a timeout for startup, a memory cap, and a clear Stop button.

**Risks to handle**
- A sandboxed network may block the preview server. Test what bwrap allows for loopback.
- Dev servers can run arbitrary code from dependencies. Keep them inside the sandbox and show the Medium risk label.

**Acceptance criteria**
- A new static site and a basic Node or Python app can be started with one click.
- Closing the app or pressing Stop leaves no orphan process.
- An error in the log can be sent to the agent in one click.

---

## VB-4 — Idea-to-plan interview and guided build (Size: M)

**Goal:** Sam starts with an idea and ends with a step-by-step build.

**What the user sees**
- A "New idea" start screen. The agent asks a few short questions with quick-reply buttons (who is it for, what must it do, any look in mind).
- The agent writes a `PLAN.md` and shows it as a checklist with a progress bar.
- A "Build next step" button runs the next unchecked slice, and Sam reviews the result before continuing.

**How to build it**
- **Interview.** Use the `ask_user` tool from VB-11. The agent asks up to five questions as multiple-choice cards. (The PRD lists a `request_user_input` tool as V2.11. VB-11 is that tool.)
- **PLAN.md format.** Generate it in the exact format `/next` already expects: checkbox slices sized for roughly one to two hours, each with Build, Files and Verify lines. Look at the existing `PLAN.md` in the repo as the template.
- **Progress.** Count checked and unchecked boxes in Go (the workspace service already detects `PLAN.md`) and expose it on workspace details.
- **Build loop.** `/next` runs the first unchecked slice and marks it done. This is the Python automation work already on the roadmap (Phase 4). Until it ships, run the slice as a normal Build turn.
- **Checkpoint per step.** Create a named checkpoint after each slice (see VB-6).

**Acceptance criteria**
- Starting from a one-sentence idea produces a valid `PLAN.md` that `/next` can run.
- The progress bar matches the checkboxes.
- Each finished step has a checkpoint Sam can return to.

---

## VB-5 — Safety review before shipping (Size: L)

**Goal:** Sam does not leak keys or ship obvious security problems.

**What the user sees**
- Before commit or PR, a "Ready to ship?" checklist with plain-language findings and fixes.
- Secrets found in the changes block shipping until fixed or explicitly overridden.

**How to build it**
1. **Secret scan (Go).** A new service (for example `internal/services/safety.go`) scans changed files for API keys, tokens, private keys and passwords, using patterns plus an entropy check. Run it on the diff being committed. Never print the secret itself, only the file, line and type.
2. **Dependency check.** When `package.json`, `requirements.txt` or lockfiles change, list the new packages and flag known-bad or suspicious ones. Use HOL Guard's scanner here when FR-3 in `future-requirements.md` is built. Until then, list new dependencies for the user to confirm.
3. **Security audit pass.** Run the security-audit skill as a read-only review turn (Plan-style permissions) that returns findings in a fixed shape: `{ severity, file, line, title, plain_explanation, suggested_fix }`.
4. **Ship checklist UI.** Show findings grouped by severity. Each finding has a "Fix it" button that sends it to the agent. High-severity secrets block the Commit button unless Sam overrides with a typed confirmation.
5. **Decision point.** Go decides whether shipping is blocked (`languages.md` rule 2). HOL Guard and the skill only add findings.

**Existing protections to build on:** `.env` guards in the ruleset and the blocked `.env*` writes in the file tools.

**Acceptance criteria**
- A file containing a test API key is detected and blocks the commit.
- The finding never shows the full secret.
- Fixing the issue and re-running the check clears the block.

---

## VB-6 — Undo timeline (Size: M)

**Goal:** Sam can go back to any earlier point with one click.

**What the user sees**
- A Timeline tab listing checkpoints with names ("Added login page", "Before installing packages") and times.
- A Restore button on each. Restoring is itself undoable.

**How to build it**
- **Build on snapshots.** The app already captures a git tree snapshot before every turn and has "Revert this turn" (`internal/services/snapshots.go`). Extend it rather than adding a new mechanism. Verify the current snapshot endpoints in `docs/API.md` before adding routes.
- **Names.** Add a `label` to each snapshot, taken from the plan step or the first line of the prompt, or generated by the model.
- **Auto checkpoints.** Create extra snapshots before risky steps: before a command runs, before installing packages, before applying Force workers, and after each plan step.
- **Restore any point.** Restoring an older snapshot returns the working tree and index to that state. Keep the newer snapshots so the restore can be undone (redo).
- **Safety.** Warn if there are uncommitted changes that are not in any snapshot, and snapshot them first.

**Data and API changes:** `label` and `kind` (auto, manual, plan_step) on snapshots, a list route, and a restore route. Update the shared schemas and docs.

**Acceptance criteria**
- Sam can restore to a checkpoint from three turns ago and then restore forward again.
- A checkpoint exists before every command run and package install.
- Restoring never loses work that was not already snapshotted.

---

## VB-7 — Easy shipping (Size: M)

**Goal:** Publish to GitHub without knowing about tokens or git.

**What the user sees**
- "Connect GitHub": a code appears, the browser opens, Sam approves, done.
- A "Save and share" button that commits and pushes with a plain message.
- "Export as zip" for people who do not use GitHub.

**How to build it**
- **Device login.** Replace the personal access token step with GitHub's device flow. Register an OAuth app for Climin. Go requests a device code, shows it, then polls for the token. Rust opens the browser. Store the token the same way provider keys are stored (encrypted, never returned by the API).
- **Simple commit and push.** Wrap the existing commit, push and PR service (`internal/services/pr.go`) in a friendlier flow. Generate the commit message from the plain-language summary (VB-1).
- **Run the safety review first** (VB-5).
- **Zip export.** Create an archive of tracked files, respecting `.gitignore`, using git to list files and Go to write the zip.
- **Keep the PAT option** for developers.

**Acceptance criteria**
- A user with no token can connect GitHub and open a PR.
- The login token is never visible in logs or API responses.
- The zip excludes `.git`, `.env*` and ignored files.

---

## VB-8 — Cost and loop control (Size: S to M)

**Goal:** No surprise bills and no silent infinite loops.

**What the user sees**
- A session budget ("Stop after about X") with a plain warning at 80% and a stop at 100%.
- "The agent seems stuck. Try a different approach?" when the loop breaker fires.
- When the 20-step limit is reached, a Continue button instead of a silent stop.

**How to build it**
- **Budget.** Force already has token ceilings. Add a similar per-session ceiling in the orchestrator, with soft warning and hard stop events surfaced as stream chunks. Show cost only when pricing is known (the PRD's model catalog, V2.6, would supply it). Otherwise show tokens.
- **Doom loop.** The policy engine already detects repeated failing calls (default threshold 3). Show it as a plain message with options: try another approach, give a hint, or stop.
- **Step limit.** `DefaultMaxSteps` is 20 in `internal/agent/orchestrator.go`. When reached, finish with a checkpoint and offer Continue, which starts a new run from the same state.

**Acceptance criteria**
- A run that hits its budget stops with a clear message and a checkpoint.
- Hitting the step limit offers Continue, and continuing keeps context.

---

## VB-9 — Explain mode (Size: S)

**Goal:** Sam can learn what the code does.

**What the user sees**
- Right-click or `/explain` on a file, error or diff: a plain-language explanation.
- Tooltips on jargon.

**How to build it**
- Use Chat Mode or a read-only session so nothing can change.
- Add `/explain` to the composer commands (`apps/web/src/lib/composer-menus.ts`) and an "Explain this" action on files and errors.
- Prompt: explain for a beginner, short, with an analogy, then offer a deeper version.
- Glossary tooltips share the glossary from VB-1.

**Acceptance criteria**
- Explaining a file or error makes no changes on disk.
- The explanation avoids unexplained jargon in Vibe mode.

---

## VB-10 — Screenshot-to-UI (Size: S)

**Goal:** Sam can say "make it look like this".

**Already exists:** image attachments with vision gating per model.

**Add**
- A "Match this design" button that attaches an image and sets a prompt template.
- If the selected model cannot see images, say so and offer to switch to one that can.
- Pair with the design skills from `future-requirements.md` (FR-3) once they exist.
- After the change, show a before and after preview using VB-3.

**Acceptance criteria**
- With a vision-capable model, an attached screenshot leads to matching changes.
- With a model that cannot see images, the user gets a clear message instead of a silent failure.

---

## VB-11 — Ask-the-user questions (Size: L)

**Goal:** The agent asks instead of guessing. Whenever it is making an assumption, hits a conflict, sees several possible outcomes, or cannot decide, it stops and asks a multiple-choice question in the chatbox.

**Why Sam needs it:** Sam cannot judge technical trade-offs but can pick between plain-language options. Questions mean fewer wrong assumptions, fewer rebuilds, and a user who stays in control.

### What the user sees

- **Question card above the composer.** It has a short header chip, the question, and two to four option buttons. Each option has a one-line trade-off. The recommended option comes first and is labelled.
- **Single or multi-select**, plus an "Other…" text box and a "Decide for me" button. "Decide for me" is explicit delegation: the agent picks the recommended option and says which one it chose.
- **Several questions** (up to four) appear as steps with Back and Next, then a review screen before submitting.
- **Keyboard:** keys 1 to 4 pick an option, Enter confirms, Esc collapses the card. The run stays paused and a "Question waiting" pill stays visible.
- **While waiting:** the composer shows "Waiting for your answer". If Sam sends a normal message instead, the question is marked skipped, and the agent is told it was skipped.
- **After answering:** the card collapses to a line like "You chose: SQLite". It stays in the transcript and in exports.

### When the agent should ask

- It is making an assumption that changes the result.
- Instructions, files or docs conflict.
- There are several valid approaches with different outcomes.
- A choice is hard to undo.
- Required information is missing.

### When it should not ask

- The answer can be found by reading the repository or an earlier answer.
- The same thing was already decided in this session (see the decisions log).
- The choice is trivial and easy to change, and the ask level is Balanced or Autonomous.

### Ask level setting

| Level | Behaviour |
| :--- | :--- |
| Ask a lot (default) | Ask whenever it would otherwise assume or decide |
| Balanced | Ask only for choices that change the result or are hard to undo |
| Autonomous | Decide with the recommended option, and say what was chosen |

Vibe mode is fixed at "Ask a lot" by its profile (VB-0). In Code mode the level is a setting, and its default is an open question below. Chat mode has no questions tool.

Add a per-run cap on question calls (suggested default: 5, configurable). After the cap, the agent continues with recommended options and says so. Without a cap, even "Ask a lot" can become annoying.

### The `ask_user` tool

```json
{
  "name": "ask_user",
  "parameters": {
    "questions": [
      {
        "id": "q1",
        "header": "Database",
        "question": "Which database should the app use?",
        "options": [
          { "label": "SQLite (Recommended)", "description": "Simple, no setup, good for one user" },
          { "label": "Postgres", "description": "Better for many users, needs a server" }
        ],
        "multiSelect": false
      }
    ]
  }
}
```

**Result returned to the model:** `{ "answers": [{ "id": "q1", "selected": ["SQLite (Recommended)"], "other": null, "delegated": false }], "skipped": false }`

**Validation in Go:** one to four questions, two to four options each, unique labels, a short header (suggested maximum 12 characters), no empty text. On invalid input, return a tool error once so the model can fix it.

### How to build it

1. **Shared schema.** Add the tool and answer schemas to `packages/shared` (Zod, exported as JSON Schema).
2. **Go tool.** Add `internal/tools/ask_user.go` and register it. The tool does not touch the disk, but the orchestrator treats it specially because it must pause. The tool list grows from 7 to 8.
3. **Question store.** Add a `questions` table: `id`, `session_id`, `run_id`, `tool_call_id`, `payload` (JSON), `status` (`pending`, `answered`, `skipped`, `expired`), `answer` (JSON), `created_at`, `answered_at`, with an index on `(session_id, status)`.
4. **Pause and resume.** When the model calls `ask_user`, the orchestrator saves a pending row, emits a stream chunk (for example `data-question` with the question id), sets the run to `waiting_user`, and blocks on a channel with the run context. Reuse the existing approval pause and resume mechanism (`internal/policy/approvals.go` and the approval routes). Add `POST /api/v1/questions/{id}/answer` taking `{ answers[] }` or `{ skipped: true }`. Validate against the stored payload: chosen labels must exist, and free text has a length cap. The normal loopback, Host and token checks apply.
5. **Stop, close and crash.** If the user stops the run, mark the question `expired`. If the app closes or crashes, the pending question stays saved. On restart the card is shown again, and answering starts a continuation turn that includes the earlier question and the answer, because the old in-memory run is gone.
6. **Policy.** `ask_user` is allowed in every permission mode, including Plan and read-only. It is not subject to rules or approvals, is excluded from doom-loop counting, and does not count toward the step limit. It does count toward the per-run question cap.
7. **Prompt.** Add the tool description to the static prompt prefix, and add the ask level and the decisions log to the dynamic block (see the prompt guidance below).
8. **Decisions log.** After each answer, add it to a per-session list that is injected into the prompt so the agent does not ask again. Show it in the inspector Context tab, and let the user change an earlier decision.
9. **UI.** Add `QuestionCard` to `apps/web/src/components/composer/` (the composer dock) with states: pending, answering, submitted, skipped. Handle the keyboard shortcuts and focus. Use radio and checkbox group roles, announce new questions to screen readers, respect reduced motion, and use the Velvet and Glacier tokens. The session store handles the new stream part and exposes a `pendingQuestion` selector. In the transcript, render a compact `QuestionSummary` line.
10. **Force and `/next`.** Force workers cannot ask the user directly. A worker posts to the Coordinator through the board, and the Coordinator calls `ask_user`. The Force panel shows a "Question for you" badge. For `/next` running unattended, pause the slice as `waiting_user` and send a desktop notification.
11. **Notifications.** When a question is pending and the window is not focused, send a desktop notification (Rust, through Tauri).
12. **Export and search.** Include questions and answers in the Markdown transcript export as quote blocks, and index them in FTS session search.

### Prompt guidance (add to `prompts.go`)

```
You may ask the user questions with the ask_user tool.
Ask instead of guessing when: you are making an assumption that changes the result;
instructions, files or docs conflict; there are several valid approaches with different
outcomes; a choice is hard to undo; or required information is missing.
Before asking, check the repository and earlier answers. Do not ask what you can find out yourself.
Ask all related questions in one call (maximum 4).
Give 2 to 4 distinct options, each with a one-line trade-off.
Put your recommended option first and add "(Recommended)" to its label.
Never ask for passwords, API keys or other secrets.
Do not ask the same thing twice. Use the decisions log.
In Vibe mode, use plain words.
```

### Data and API changes

- New `questions` table and migration (update `docs/DATABASE.md`).
- New route `POST /api/v1/questions/{id}/answer` (update `docs/API.md`).
- New stream chunk for questions, and new tool schema in `packages/shared`.
- New settings: ask level and per-run question cap.

### Acceptance criteria

- Given an ambiguous request at the "Ask a lot" level, the agent calls `ask_user` before changing any files, including in Plan mode.
- Answering resumes the same run with the answer as the tool result, and the agent does not repeat the question.
- "Decide for me" and skipping both work, and the agent states what it chose.
- Closing and reopening the app keeps a pending question, and answering it continues the work.
- Stopping a run expires its pending question.
- The per-run cap is respected.
- The card works fully by keyboard and with a screen reader.
- The Markdown export includes questions and answers.

### Tests

- **Go:** orchestrator tests with the fake LLM server for pause, answer and resume; invalid input; skipped; stop during wait; restart recovery; allowed in read-only mode; a golden stream test for the new chunk; route tests for an unknown id, an already-answered question and an invalid option.
- **Web (Vitest):** card keyboard handling, stepper, delegation and skip.
- **End to end:** ask, answer, continue.

### Risks

- **Over-asking annoys users.** Mitigate with the ask level, the per-run cap, the look-first rule and the decisions log.
- **Models misuse the tool** (invalid schema, yes/no spam). Mitigate with validation, one retry, and tests.
- **Untrusted files can influence the model's questions.** Render question and option text as plain text, never as HTML, never auto-open links, and never ask for secrets.
- **A long pending question blocks `/next`.** Mitigate with a notification and a saved, resumable state.

### Open questions

- Default ask level for Code mode: Off, "Balanced" or "Ask a lot"?
- What per-run cap is right?
- Should answers be saved across sessions as project preferences (for example "always use pnpm"), perhaps in `AGENTS.md`?

---

## 4. Changes to existing docs

- `PRD.md`: add the Sam persona, Vibe mode as the third mode, and VB-0 to VB-11 to the feature list (V2 or a new "Vibe" section). The PRD's "Dual-mode UI" item (G2) becomes three modes.
- `README.md`: the "Dual-mode workspace" feature line becomes three modes.
- `docs/DATABASE.md` and `internal/db/migrations.go`: the `sessions.kind` CHECK constraint gains `vibe` through a table-rebuild migration.
- `packages/shared`: add `vibe` to `SESSION_KINDS` and the create-session rules.
- `ARCHITECTURE.md`: add the preview service, safety service, plans and questions tables and new stream chunks.
- `docs/API.md` and `docs/DATABASE.md`: new routes, new tables and fields (plans, snapshot labels, settings).
- `packages/shared`: schemas for plan, summary, choices, findings, checkpoint.
- `languages.md`: no change needed. All new decisions stay in Go.
- Tool lock: the PRD, README and `docs/API.md` say the agent has exactly 7 locked tools. VB-11 adds an eighth (`ask_user`), so update those statements. The PRD already lists a `request_user_input` tool as V2.11.

---

## 5. Success measures

- Time from install to a first running app.
- Share of new users who finish a first build.
- Share of ships that pass the safety review without an override.
- Number of restores used (a sign the safety net is trusted).
- Runs stopped by budget or loop limits, compared with runs that finished.

---

## 6. Risks

| Risk | Mitigation |
| :--- | :--- |
| Sam trusts the agent too much | Plain summaries and risk labels. Required plan approval. Safety review before shipping |
| Preview servers run untrusted code | Sandbox, loopback only, iframe sandbox, Medium risk label |
| Plain summaries can be wrong | Always keep the raw diff one click away |
| Cost surprises | Budgets and visible usage |
| More features dilute the core | Build in the order of section 3 and ship each phase on its own |
| Vibe defaults annoy developers | Vibe is a separate mode. Code mode keeps today's behaviour |
| Three modes drift apart | One engine with profiles. Decisions live in the profile, not in scattered mode checks (VB-0) |
| The agent asks too many questions | Ask level setting, per-run cap, look-first rule and decisions log (VB-11) |

---

## 7. Open questions

- Should Vibe mode auto-approve low-risk edits inside the folder, relying on snapshots as the safety net?
- Vibe mode decisions in VB-0 (git init, sandbox requirement, Force hidden, switching, naming): confirm or change them.
- Which stacks does "Run app" support first: static sites, Node, Python?
- Should the idea interview (VB-4) be the first step inside Vibe mode (proposed), or start in Chat mode and hand over to Vibe mode?
- Who registers and owns the GitHub OAuth app?
- Is a preview pane acceptable on WebKitGTK across target distros? Test early.
- See also the open questions inside VB-11 (default ask level, per-run cap, saving answers as project preferences).

---

## 8. Verify before building

- Existing snapshot and diff endpoints in `docs/API.md`.
- Current webview content security policy for framing `127.0.0.1`.
- How settings and preferences are stored and exposed to the UI.
- What the sandbox allows for loopback networking.
- The exact shape of existing `data-*` chunks in `internal/agent/stream.go`.
- Every place that checks session kind or mode names (`internal/services/sessions.go`, `internal/httpapi/chat.routes.go`, the web composer and stores), so that adding `vibe` does not miss one.
- How the existing table-rebuild style migrations are written and tested in `internal/db/migrations.go`.
- How the existing approval pause and resume works (`internal/policy/approvals.go` and the approval routes), since `ask_user` should reuse it.
- How the AI SDK version in `apps/web` handles tool parts, to decide between its tool-result mechanism and the custom answer route.

### Verification results (2026-12-20)

Checked against the repo; VB-0 and VB-11 below assume these facts.

- **Snapshots & diff** (`docs/API.md` §5.8, §5.11): `GET /workspaces/{id}/diff` (with `turn_snapshot_id`), `POST /workspaces/{id}/revert` (`{turn_snapshot_id, confirm}`), `GET /sessions/{id}/runs` exposes `turn_snapshot_id` / `turn_reverted_at`. `turn_snapshots` stores `snapshot_ref`, `base_head`, `reverted_at`; there is no `label`/`kind` column yet (VB-6 adds them).
- **CSP** (`apps/desktop/src-tauri/tauri.conf.json`): `default-src 'self'; connect-src 'self' http://127.0.0.1:* ws://localhost:5173 http://localhost:5173; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; font-src 'self' data:; script-src 'self'`. There is **no `frame-src`**, so a preview iframe from `http://127.0.0.1:<port>` is blocked by `default-src 'self'` until VB-3 adds `frame-src http://127.0.0.1:*` (plus `sandbox` on the iframe).
- **Settings vs preferences:** UI preferences live in `localStorage` under `mothership.preferences` (`apps/web/src/lib/preferences.ts`, guarded storage, defaults merged by `parsePreferences`); app-level settings live in SQLite `app_settings` via `GET/PATCH /api/v1/settings` (`shell_enabled`, `shell_timeout_seconds`, `sandbox_mode`, `force_*`, `default_provider_id`). Vibe-specific settings (ask level, budget) and usage retention belong in `app_settings`; "Open Cockpit on launch" is a preference.
- **Sandbox & loopback:** `run_command` runs in `bwrap` + Landlock + seccomp when available (`VIBE_SANDBOX_MODE=auto`), with a private network namespace — a preview server started inside the sandbox is **not reachable from the host webview over loopback** unless the network namespace is shared. VB-3 must test this early; the fallback is to run the preview server outside `bwrap` with the same env scrubbing and process-group kill, or to relax only the network namespace for previews and record the exception.
- **`data-*` chunks** (`internal/agent/stream.go`): `data-run`, `data-telemetry`, `data-approval` are emitted by `Emitter.DataRun` / `DataTelemetry` / `DataApproval` as `{"type":"data-…","data":…}` frames. `data-summary`, `data-plan`, `data-question` follow the same shape.
- **Session kind / mode checks:** `packages/shared/src/workspace.schema.ts` `SESSION_KINDS = ['code','chat','force']`, `SESSION_MODES = ['build','plan','next','ask','chat','force']`; `internal/services/sessions.go` accepts `code`/`chat` only (`force` via the Force runtime) and checks which kinds need a workspace; `internal/httpapi/chat.routes.go` branches on `session.Kind` (`chat` / `code` / `force`) and validates `mode`; the web compares `kind` in ~34 places (session store, rail, tabs, composer, canvas). Adding `vibe` touches: `migrations.go` (`sessions.kind` CHECK rebuild), `db/queries.go` scan, `services/sessions.go` create/update rules, `httpapi/chat.routes.go` (kind branch → profile), `packages/shared` (`SESSION_KINDS` + create-session validation), and the web stores/components.
- **Migrations:** `internal/db/migrations.go` has 15 migrations (`001`–`015`, all `CREATE TABLE/INDEX/TRIGGER`, `ALTER TABLE ADD COLUMN`, and FTS rebuild); **no table-rebuild migration exists yet**. `docs/DATABASE.md` §7 documents the rebuild pattern (`PRAGMA foreign_keys=OFF` outside the transaction → create `*_new` → copy → drop → rename → recreate indexes → `PRAGMA foreign_key_check` → `PRAGMA foreign_keys=ON`); `internal/db/db_test.go` and `queries_test.go` show the idempotency + `foreign_key_check` test style. VB-0 writes the first one.
- **Approval pause/resume** (`internal/policy/approvals.go`): `RequestForCall(runID, sessionID, toolCallID, toolName, mode, resource, reason)` returns a pending approval + decision channel; the orchestrator blocks on it (`onApproval` in `chat.routes.go`); `POST /runs/{id}/approvals` calls `ResolveCall` / `WasDecided` / `DiscardRun` under a mutex and emits `data-approval`. `ask_user` can mirror this with a `questions` table + `POST /questions/{id}/answer`.
- **AI SDK tool parts:** `ai` ^5.0.0 + `@ai-sdk/react` ^2.0.0. Assistant messages store parts as `{type: "tool-<name>", toolCallId, state: "output-available" | "output-error", input, output | errorText}` (`storedPart` in `chat.routes.go`); the feed renders them from `UIMessage.parts`. A custom `data-question` chunk + a `POST /questions/{id}/answer` route fits the existing approval pattern better than trying to suspend a tool call inside the SDK's tool-result path.

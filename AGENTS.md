# AGENTS.md — Mothership Vibe rulebook

## Project summary
1. Mothership Vibe is a single-user Linux desktop AI coding agent (no login, no cloud) that opens local folders as workspaces.
2. Shell: Tauri 2 (Rust) — window, keyring, dialogs, sidecar supervision, notifications.
3. Backend: Go sidecar (`apps/server-go`, chi + SQLite via `modernc.org/sqlite`) — agent loop, 7 + `ask_user` locked tools, diff/PR, Force runtime.
4. Automation: Python FastAPI sidecar (`apps/automation-py`) — `/next` PLAN.md slices and workflows.
5. UI: React + Vite + Tailwind + shadcn/ui wrappers over **UI SDK** (`@ui-sdk/core`, `@ui-sdk/react`) + `@ai-sdk/react` (`apps/web`), styled only by the original "Sleek Pro" design system in `DESIGN.md`, with icons only from **Neat Icons** (`@neaticons/react`), brand logos from **SVGL**, and animation/animated components from **Animate UI** (`@animate-ui/react` over Motion).
6. Modes: Chat, Code and Vibe share one engine. See PLAN.md Phase 7 for completed Cockpit and Vibe work and remaining slices.

## Source of truth — read before changing anything (priority order)
1. `languages.md` — **binding** language ownership and hard boundary rules; read it before adding or moving code.
2. `PRD.md` — product scope, features, flows, decisions.
3. `cockpit.md` — **binding spec** for the Cockpit landing dashboard (three mode cards, three settings shortcut cards, usage tracking, build order C0–C3); read it before any Cockpit or usage work.
4. `vibe.md` — **binding spec** for Vibe Mode (third session kind, profiles, VB-0…VB-11, build order); read it before any Vibe-mode work.
5. Local planning specifications
   - `HARDENING.md` governs Phase 8 security work, HD-8 and Phase 9 Model Orchestration, Verification & Evaluation.
   - `advance-features.md` governs Phases 10–14 covering themes, document search, Force workflows, the terminal client and browser support.

   Both files are binding local sources of truth, intentionally Git-ignored. Keep their task IDs, design requirements and acceptance criteria synchronized with the tracked [roadmap](PLAN.md). A fresh clone can use the tracked slices for scope and verification. Obtain the relevant local spec before resolving an unspecified design choice. PLAN.md owns order and completion. Existing language boundaries, approvals and tool limits apply throughout.
6. `DESIGN.md` — UI tokens, components, layouts, accessibility.
7. `ARCHITECTURE.md` — stack, folder structure, data flows, env vars.
8. `docs/DATABASE.md` — SQLite schema, indexes, migrations.
9. `docs/API.md` — REST/SSE contracts, error format, versioning.
10. `PLAN.md` — slice roadmap; `/next` runs the first unchecked slice. Phase 7 carries the C0–C3 and VB-0…VB-11 slices derived from `cockpit.md` and `vibe.md`.
11. `future-requirements.md` — requirements and decision record for document retrieval (Phase 11), skills (Phase 15) and plugin isolation (Phase 16).

## DO rules
- Follow the folder structure in `ARCHITECTURE.md` §3 exactly. Put new code in its existing package/module.
- Check `languages.md` §7 (decision tree) before adding or moving code: Rust handles the OS, Go handles the brain, Python handles scripting and analysis, TypeScript handles pixels. Keep the hard boundary rules in `languages.md` §6 intact, and run `pnpm check:languages` (also part of `pnpm lint`) after touching app code. When a change touches a language boundary, fill in the `languages.md` §9 PR checklist in the PR description.
- Reuse existing components, helpers and tokens before writing new ones. Extend `src/components/ui/` wrappers instead of adding new primitives.
- Use Neat Icons (`@neaticons/react`, Rounded Line) for every icon; icon-only buttons carry `aria-label`. Brand logos come only from SVGL (`@svgl/<name>`).
- Use Animate UI (`@animate-ui/react` / Motion) for animation and animated components per DESIGN.md §4: transform/opacity only, strong ease-out, keyboard actions never wait, hover motion gated, reduced motion automatic.
- Agent-specific UI components (chat composer, response stream, tool call card, approval card, reasoning summary, token budget, context window, model picker, trace waterfall, agent crew/fleet) may start from Affect UI (affectui.com) and be restyled to DESIGN.md.
- For standard transitions and agent-state motion (thinking states, reasoning stream, streaming text), use Transitions.dev recipes (transitions.dev/library.html) as the reference, adapted to DESIGN.md §4 — where a recipe conflicts with §4 (duration, easing, keyboard, reduced motion), §4 wins.
- If a required component is not covered by UI SDK + Animate UI + Affect UI, ask before pulling it from Astryx or Aceternity UI; wrap it in `src/components/ui/` and restyle it to DESIGN.md tokens.
- Write small, focused functions and files with one responsibility; keep handlers thin and move logic into services.
- Add comments only where logic is non-obvious (sandbox rules, stream protocol, budget math, recovery states).
- Handle every state: loading, empty, error and retry — in Go responses and in the UI (see `DESIGN.md` §5).
- Validate all input at the boundary (Go structs/Zod/Pydantic); use parameterized SQL only.
- Use `snake_case` for DB, API JSON and tool names; match `docs/API.md` field names exactly.
- Follow `DESIGN.md` strictly (the "Sleek Pro" design system): only its colors, fonts, sizes, radii, shadows and permitted gradients/translucency; micro-labels uppercase, everything else sentence case.
- Write tests for behavior you add (Go table-driven, Vitest, pytest) and run the relevant tests before claiming done.
- Update the matching doc in the same change when behavior, schema, API or env vars change.
- For any Cockpit work, follow `cockpit.md` §12 build order (C0 → C1 → C2 → C3) and its acceptance criteria in §10; for any Vibe-mode work, follow `vibe.md` §3 build order (Phase 0 VB-0 first, then A → B → C → D) and each feature's acceptance criteria. Keep `PLAN.md` Phase 7 slices in sync with those two files when either changes.
- Keep the mode split intact — one engine, three profiles: Chat Mode and Code Mode keep today's defaults; Vibe Mode is a separate profile of the same agent engine (`internal/agent/profiles.go`, VB-0), never a fork of the loop and never a change to Code/Chat behaviour.
- Put every new allow/ask/deny/block-shipping decision in Go (`languages.md` rule 2) — the Cockpit starts things and decides nothing; the Vibe UI renders findings and risks, it never decides them.
- Usage numbers come from Go (`GET /api/v1/usage/summary`, cockpit.md C2): `cost` is `null` unless pricing is known (V2.6); missing values are `null` and render `—`, never `0`; prompt/response text is never copied into usage data.

## DO NOT rules
- Do not break a `languages.md` §6 hard boundary rule: only Go writes to SQLite; only Go decides allow, ask or deny; Python reaches files, commands and LLMs only through Go (`call_tool()`, `agent()`); TypeScript talks to Go over HTTP and to Rust only for native actions; Rust holds no business logic; secrets never cross into TypeScript or Python; contracts are defined once in `packages/shared`. If a rule must be bent, record the exception in `languages.md` §8 in the same change and explain why.
- Use only promoted PRD and PLAN slices for future requirements. Unresolved options, runtime integrations and WS-2 through WS-4 require separate approval before implementation.
- Preserve the VB-0 session and profile guards and C3 launch checks. Phase 9 model roles are opt-in for Code and explicitly launched Force runs. Keep Chat and Vibe unchanged. Reuse the Phase 5 roster and Apply, and the Phase 12 memory approval path. Go enforces mandatory checks and correction limits.
- Do not implement Cockpit or Vibe features out of the documented order or without a `PLAN.md` Phase 7 slice; do not change Code Mode or Chat Mode defaults, permissions or tool sets to suit Vibe coders.
- Do not let TypeScript compute usage totals, costs or risk decisions, and do not add a ninth tool beyond the locked 7 + `ask_user` (`VB-11`) without updating the tool-lock statements in `PRD.md`, `README.md`, `docs/API.md`, `AGENTS.md`, `packages/shared` and the Go registry in the same change.
- Do not change the tech stack (Tauri 2 + Rust, Go, Python FastAPI, React + UI SDK + `@ai-sdk/react`, SQLite `modernc.org/sqlite`).
- Do not add new libraries, fonts, UI kits or services without asking first. No Radix/MUI/Headless UI or extra CSS systems. No other icon library or emoji icons — Neat Icons is the locked icon set; no other logo source than SVGL; no other animation library (no GSAP, react-spring or standalone Framer Motion) — Animate UI + Motion is the motion stack; never adopt Affect UI's, Astryx's or Aceternity UI's themes, styling systems or defaults (vendor components are restyled to DESIGN.md on request only); never copy paid/Pro vendor source or Pro Transitions.dev recipes without a purchased licence/plan.
- Do not modify the database schema without updating `docs/DATABASE.md` (tables, indexes, migration order) in the same change.
- Do not add, rename or remove an API endpoint or SSE event without updating `docs/API.md`.
- Do not delete or rewrite working code, tests or docs unless the user asked for it. No drive-by refactors.
- Do not hardcode secrets, tokens, keys or PATs anywhere (code, tests, logs, seed data, docs). Use the keyring + AES-256-GCM flow.
- Do not weaken safety invariants: loopback-only bind, bearer token, path-jail, `.git`/`.env` write blocks, denylist, shell off by default, env scrubbing, SSRF guards.
- Do not use raw colors, arbitrary font sizes, glows or gradients/`backdrop-blur` outside the cases `DESIGN.md` §2.1 permits.
- Do not log or return `api_key_encrypted`, `github_pat_encrypted` or the master key; never put tokens in argv.
- Do not commit `node_modules/`, build output, `target/`, `.env` files or local data.

## Workflow
0. **Route the task through the project-native skill.** Before planning, run `.claude/skills/hey-hi-hello/SKILL.md` (bundled offline at `.claude/skills/hey-hi-hello/dist/cli.js`): rank the task with `--stdin --json --top 3 --cwd .` and read any `selected` skill files. If nothing is selected, continue normally.
1. **Plan first.** Read the relevant source-of-truth sections (`cockpit.md` / `vibe.md` for Cockpit or Vibe work), and check `languages.md` §7 for where the new code belongs. State the files you will touch and the approach. If the task is multi-step, list the steps.
2. **Code.** Make the smallest change that satisfies the request, in the existing style and structure. Run tests, typecheck and lint on what you touched (`pnpm lint` includes `node scripts/check-languages.mjs`, which enforces the `languages.md` §6 boundaries; Go changes also need `gofmt -l .` and `go test ./...`).
3. **Explain.** Finish with a short summary: what changed, which files, what was verified, and anything left open.

## Conflict rule
If a request conflicts with `HARDENING.md`, `advance-features.md`, `future-requirements.md`, `languages.md`, `PRD.md`, `cockpit.md`, `vibe.md`, `DESIGN.md`, `ARCHITECTURE.md`, `docs/DATABASE.md` or `docs/API.md` — or would require violating a DO NOT rule — **stop and ask the user before proceeding**. Never silently override a source-of-truth file. For a new requirement, follow “How to promote an item” in `future-requirements.md`. Reuse an existing slice when one already covers it.

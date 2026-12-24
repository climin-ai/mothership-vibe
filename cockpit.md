# cockpit.md — The Cockpit (landing dashboard)

**Status:** Proposal (binding spec) — shipped: C0–C3 and VB-0…VB-2 are built (see `PLAN.md` Phase 7); remaining Vibe features VB-3…VB-11 are tracked in `vibe.md` and `PLAN.md`.
**Related docs:** `vibe.md` (Vibe mode, VB-0), `languages.md` (who owns what), `future-requirements.md`, `DESIGN.md`, `PRD.md`, `ARCHITECTURE.md`.

**One-line summary:** The Cockpit is the first screen users see. Three big cards start Chat, Code or Vibe mode. Three small cards jump to the most-used settings: Providers, Appearance and Usage.

---

## 1. Goal and principles

**Goal:** A user opens the app, sees the three ways to work, picks one, and is working within a few seconds. No hunting through menus.

1. **Two clicks to work.** Pick a mode, pick a folder (if the mode needs one), and the session starts.
2. **Never a dead end.** If something blocks work (for example no provider key), the Cockpit says so and fixes it first.
3. **Status, not just links.** Small cards show live state (connected, theme, tokens used).
4. **Calm and uncluttered.** Six cards, one purpose each.
5. **The Cockpit decides nothing.** It starts things. Policy, sessions and data stay in Go (`languages.md`).

---

## 2. What exists today (checked in the repo)

- C0–C3 are built (`PLAN.md` Phase 7): `apps/web/src/pages/CockpitPage.tsx` with the three live mode cards and three shortcut cards, `components/cockpit/{ModeCard,ShortcutCard,FolderPicker}.tsx`, `store/app-view-store.tsx` (`view: 'cockpit' | 'workspace'`) and the `openCockpitOnLaunch` preference.
- Settings is a full-pane dialog (`SettingsDialog.tsx`) with sections General, Appearance, Shortcuts, AI providers, Models, Projects, Commands, Security, Usage and About; `openSettings(trigger?, section?)` opens directly on a section via the shared `SETTINGS_SECTIONS` (`lib/settings-sections.ts`).
- Usage is real (`GET /api/v1/usage/summary`): the Usage shortcut card shows 7-day tokens + meter and Settings → Usage shows the range selector, per-day table and breakdowns (provider, model, role, mode). `cost` stays `null` (`unavailable`) until pricing exists.
- The Vibe card is live since VB-0: `vibe` session kind, one-time welcome, and a non-git folder offers `git init` with consent via `POST /workspaces/{id}/git/init` (C3).
- **Verified against the repo on 2026-12-20** — the `runs` columns, theme preference API, providers/workspaces/sessions API shapes, `openSettings`, Welcome Tour gating and card tokens are recorded at the end of section 14.

---

## 3. Layout

```
┌──────────────────────────────────────────────────────┐
│ Cockpit                        [Continue: last session]│
│                                                        │
│ ┌────────────┐  ┌────────────┐  ┌────────────┐        │
│ │    CHAT    │  │    CODE    │  │    VIBE    │        │
│ │ Ask, write,│  │ Full agent │  │ Guided app │        │
│ │ think      │  │ for devs   │  │ building   │        │
│ │  [ Start ] │  │  [ Start ] │  │  [ Start ] │        │
│ └────────────┘  └────────────┘  └────────────┘        │
│                                                        │
│ ┌────────────┐  ┌────────────┐  ┌────────────┐        │
│ │ Providers  │  │ Appearance │  │   Usage    │        │
│ │ status     │  │ status     │  │ status     │        │
│ └────────────┘  └────────────┘  └────────────┘        │
└──────────────────────────────────────────────────────┘
```

- **Placement:** the Cockpit replaces the main canvas. The rail stays so sessions remain one click away.
- **Wide window:** three big cards in a row, three small cards in a row below.
- **Narrow window:** cards stack in one column, big cards first.
- **Header:** the title, and an optional "Continue" link to the most recent session.

---

## 4. The three big mode cards

Each card is one large button-like surface.

| Card | Promise (one line) | Who it is for | Needs a folder |
| :--- | :--- | :--- | :--- |
| **Chat** | Ask questions, write and think. No project needed. | Anyone | No |
| **Code** | The full coding agent with every control. | Developers | Yes |
| **Vibe** | Describe an idea and be guided from plan to a working app. | Vibe coders | Yes |

**Card contents:** an icon, the mode name, the one-line promise, a short "best for" line, a Start button, and a "Continue: <session name>" link when a recent session exists in that mode.

**Start flows**

- **Chat:** create a chat session with no workspace and open it. Nothing else to choose.
- **Code:** open the folder step (below), then create a code session.
- **Vibe:** open the same folder step, then create a Vibe session. First time only, show the Vibe welcome (what it will and will not touch, and that everything can be undone). If the folder is not a git repository, offer to run `git init` with consent (VB-0/C3).

**Folder step (Code and Vibe)**
- A small panel listing recent workspaces, plus "Open folder…" using the native picker (the existing `pick_folder` command).
- Registering a folder uses the existing workspace flow, which already rejects duplicates and non-directories.
- Cancelling returns to the Cockpit with nothing created.

**States**

| State | What the card shows |
| :--- | :--- |
| Ready | Normal, Start enabled |
| No provider key | Start leads to provider setup first, then continues the chosen mode |
| Vibe first session | One-time Vibe welcome explains scope, boundaries and undo |
| Non-git Vibe folder | Consent card offers `Initialize git` / `Not now`; `git init` runs only on consent |
| Sidecar error | The existing connection error screen, not the Cockpit |

**Keyboard:** keys 1, 2 and 3 start Chat, Code and Vibe. Tab order is the three big cards, then the three small cards.

---

## 5. The three small shortcut cards

Each small card is a live status card that opens a place in Settings.

| Card | Shows | Opens |
| :--- | :--- | :--- |
| **Providers** | Connected state, for example "Climin AI connected" or "Add your API key". Highlighted while no provider has a key | Settings, Providers section |
| **Appearance** | Current theme: Dark, Light or System, with the palette name (Carbon or Slate) | Settings, Appearance section |
| **Usage** | Tokens used in the last 7 days with a small meter. Shows `—` when there is no data, never `0` | Settings, Usage section (new) |

The set of three is fixed for now. Making the shortcuts user-configurable is a later idea (section 13).

---

## 6. Behaviour

- **On launch:** show the Cockpit by default. A preference, "Open Cockpit on launch" (default on), lets users reopen their last session instead.
- **First run:** show the existing Welcome Tour once, then the Cockpit. With no provider key, the Providers card is highlighted.
- **Getting back:** a "Cockpit" entry in the rail and in the Ctrl+K command palette ("Go to Cockpit").
- **Continue link:** shows the most recent session across all modes. Hidden when there is none.
- **After a session starts:** the app shows the normal workspace. The Cockpit is not shown again until the user chooses it.

---

## 7. Implementation guide

### Front end (`apps/web`, TypeScript)

1. **View state.** Add a small store (for example `store/app-view-store.tsx`) with `view: 'cockpit' | 'workspace'`. `App.tsx` renders the Cockpit or `WorkspacePage` from it. A full router is not needed yet.
2. **Page.** Add `pages/CockpitPage.tsx`, with components `ModeCard`, `ShortcutCard` and `FolderPicker` (the folder step) in a new `components/cockpit/` folder. Reuse existing UI primitives and the layout shell.
3. **Open settings at a section.** Change the settings open action to accept an optional section, and make `SettingsDialog` start on it. Verify how `openSettings` is shared (RailPanel, StatusStrip and the dialog all use it).
4. **Data hooks.** Providers status from the providers API, theme from the theme preference, usage from the new summary endpoint (section 8), recent sessions and workspaces from the existing list endpoints.
5. **Session creation.** Chat, Code and Vibe call the existing create-session API with the right `kind`. After creation, switch the view to `workspace` and select the session.
6. **Preferences.** Add `openCockpitOnLaunch` to the preferences module, with the same guarded storage as the others.
7. **Rail and palette.** Add the Cockpit entry to the rail and a command to the command palette.
8. **Shared schema.** Add the usage summary schema to `packages/shared`.

### Back end (`apps/server-go`, Go)

1. **Usage summary endpoint.** See section 8.
2. **Vibe kind (shipped, VB-0).** Creating a Vibe session uses the `vibe` session kind, migration and agent profile in `vibe.md`.
3. **Git-init consent (C3).** `POST /api/v1/workspaces/{id}/git/init` runs `git init` through the workspace service only on explicit request (invalidates nothing outside the folder; already a repo is `409`). The Cockpit adds no other policy or write paths.

### Desktop shell (`apps/desktop/src-tauri`, Rust)

- No new work. The existing folder picker is reused.

---

## 8. Usage tracking (new)

**Goal:** Users see how much they are using, without leaving the app or sending data anywhere.

**Source of data:** the per-run telemetry the app already records (the stream emits `data-run` and `data-telemetry` chunks, and runs are stored in SQLite). **Verify first** which fields the `runs` table stores (tokens in and out, model, provider, mode, duration, time). If a field is missing, add it in a migration and record it from the orchestrator.

**Endpoint:** `GET /api/v1/usage/summary?range=7d`, with ranges `24h`, `7d`, `30d` and `all`.

```json
{
  "range": "7d",
  "totals": { "runs": 42, "tokens_in": 120000, "tokens_out": 34000, "cost": null },
  "by_day": [{ "date": "2026-12-14", "tokens_in": 9000, "tokens_out": 2500, "runs": 3 }],
  "by_provider": [{ "provider_id": "prov_climin", "tokens": 154000, "runs": 42 }],
  "by_model": [{ "model": "climin/code-fast", "tokens": 154000, "runs": 42 }],
  "by_mode": [{ "kind": "code", "tokens": 120000, "runs": 30 }]
}
```

- `cost` is `null` unless pricing is known (needs the model catalog, V2.6). Never estimate silently.
- Missing values are `null` and render as `—`, never `0` (this matches the rule in the existing usage card).
- The endpoint is read-only and goes through the same loopback, Host and token checks as every other route.

**UI**
- **Small card:** total tokens for 7 days, a tiny meter, and a "View details" action.
- **Usage section in Settings:** range selector, totals, a per-day chart, and breakdowns by provider, model, role and mode. Charts need a text alternative or table for screen readers.
- **Empty state:** "No usage yet. Start a session to see it here."

**Privacy and retention.** Usage aggregates stay local and contain no prompt or response text. Clear usage history updates the `usage_cleared_at` marker without deleting runs. A configurable retention period remains an open design question.

**Ownership:** Go aggregates and serves the numbers. TypeScript renders them. This is the first slice of the PRD's L8 usage dashboard, so promote L8 partly into scope.

---

## 9. Design and accessibility

- Follow `DESIGN.md`: Carbon and Slate tokens, one primary accent, DM Sans and JetBrains Mono, and the existing card, border and shadow styles. Check `DESIGN.md` for the exact card tokens before building.
- Cards are real buttons or links with visible focus rings and clear accessible names, for example "Start Code mode".
- Keyboard: Tab order, keys 1 to 3, Enter and Space to activate.
- Motion is limited to transform and opacity, and respects reduced motion.
- Status is never shown by color alone. Pair it with text or an icon.
- Contrast meets the project's token tests (see `theme-tokens.test.ts`).
- The layout works from small windows up to wide screens.

---

## 10. Acceptance criteria

- On launch the Cockpit appears (unless the user turned it off) with three big cards and three small cards.
- Chat starts a session in two clicks or fewer. Code and Vibe start after choosing a folder.
- With no provider key, starting any mode first leads to provider setup, then continues into the chosen mode.
- The Providers, Appearance and Usage cards each open Settings on the matching section.
- The Providers card reflects whether a key exists, without ever showing the key.
- The Usage card shows real numbers from the summary endpoint, or `—` when there is no data.
- Keys 1, 2 and 3 start the matching mode, and the whole screen works by keyboard and screen reader.
- Turning off "Open Cockpit on launch" reopens the last session at startup.
- Vibe starts after choosing a folder. The first Vibe session shows the one-time welcome explaining scope, boundaries and undo; a non-git folder offers `git init` and runs it only on consent.

---

## 11. Tests

- **Web (Vitest):** card rendering for each state, keyboard shortcuts, the folder step, the open-settings-at-section behaviour, the preference, and the empty usage state.
- **Go:** usage summary tests over seeded runs for each range, null handling and empty database; route test for auth and bad range.
- **End to end:** launch, start Chat, return to the Cockpit, start Code with a folder, and open each small card.

---

## 12. Build order

| Step | Scope | Depends on |
| :--- | :--- | :--- |
| C0 | View store, Cockpit page, Chat card, Providers and Appearance cards, settings-at-section, rail entry and palette command | Nothing new |
| C1 | Code card with the folder step, Continue link, launch preference | C0 |
| C2 | Usage endpoint, Usage card and Settings Usage section | Verify `runs` fields |
| C3 | Enable the Vibe card, Vibe welcome and `git init` offer | VB-0 in `vibe.md` |

C0–C3 shipped; C3 shipped with VB-0. VB-1/VB-2 are also built; remaining Vibe features VB-3…VB-11 are tracked in `vibe.md` and `PLAN.md`.

---

## 13. Later ideas (not in scope)

- Let users choose which settings shortcuts appear.
- A "Recent sessions" strip under the cards.
- Tips or what's-new card.
- Per-mode quick-start prompts.

---

## 14. Verify before building

- Which fields the `runs` table stores, and how telemetry is recorded.
- The theme preference API (`lib/theme.ts`) and how to read the palette name.
- The providers API response, to derive "connected" without exposing keys.
- The workspaces and recent-sessions list endpoints, and their sorting.
- How `openSettings` is shared across `RailPanel`, `StatusStrip` and `SettingsDialog`.
- How the Welcome Tour decides to show, so first run flows into the Cockpit.
- Card and layout tokens in `DESIGN.md`.

### Verification results (2026-12-20)

Checked against the repo; the build steps in section 7 and the build order in section 12 assume these facts.

- **`runs` fields** (`apps/server-go/internal/db/migrations.go` `006_create_runs` + `010`): `session_id`, `provider_id`, `model_id`, `status`, `input_tokens`, `output_tokens`, `cache_read_tokens`, `context_tokens`, `context_limit`, `tokens_per_sec`, `cost_usd`, `duration_ms`, `error_code`, `created_at`. There is no `kind`/`mode` column on `runs`; `by_mode` joins `runs.session_id → sessions.kind` (`code`/`chat`/`force`/`vibe`). `cost_usd` is recorded as `0.0` today (no price table), so `GET /api/v1/usage/summary` must return `cost: null` until pricing exists (V2.6). **No new `runs` columns are needed for C2.**
- **Telemetry recording:** `POST /chat` writes the `runs` row (`CreateRun` → `FinishRun` in `internal/httpapi/chat.routes.go`) and emits `data-run` and `data-telemetry` chunks (`internal/agent/stream.go`: `DataRun`, `DataTelemetry`, `DataApproval`). Force worker runs use the same table.
- **Theme preference** (`apps/web/src/lib/theme.ts`): `getThemePreference()` → `'dark' | 'light' | 'system'` (localStorage key `mothership.appearance`); `resolveTheme(preference, prefersDark)` → `'dark' | 'light'`. The palette name follows the resolved theme: `dark` → **Carbon**, `light` → **Slate** (DESIGN.md §2.2/§2.3).
- **Providers API** (`GET /api/v1/providers`): each item exposes `id`, `name`, `has_api_key` (boolean — never the key), `is_default`, `default_model`. "Connected" = at least one active provider with `has_api_key: true`; the selected provider comes from the session store (`selectedProvider`).
- **Workspaces / sessions lists:** `GET /api/v1/workspaces` is cursor-paginated, newest `updated_at` first (`ORDER BY updated_at DESC, id DESC`); `GET /api/v1/sessions` is newest `last_activity_at` first, with `kind` and `q` filters. The "Continue" link takes the first item of `GET /sessions?limit=1`; the folder step takes `GET /workspaces?limit=20`.
- **`openSettings`** (`apps/web/src/store/workspace-store.tsx`): originally `openSettings(trigger?)` took no section; C0 added the optional `section` argument and one shared `SETTINGS_SECTIONS` constant used by the rail, the search and the section ids (shipped).
- **Welcome Tour** (`apps/web/src/pages/WorkspacePage.tsx`): shown when `preferences.showWelcomeTour && !isWelcomeTourDismissed()` (`lib/welcome-tour.ts`, localStorage `mothership.tour.dismissed`); it is a modal over the shell, so after the tour closes the Cockpit is the first screen the user sees (first run: tour → Cockpit).
- **Card tokens.** Follow the mode and shortcut patterns in `DESIGN.md` §5.15. Use sentence-case labels and tabular numbers for usage.
- **Usage card rule:** the existing `UsageCard` renders `—` for unknown values; `formatCost(null)` → `unavailable` (`lib/utils.ts`). The Usage card and Settings → Usage follow the same rule.
- **Sidecar/env:** the Go sidecar is configured with `VIBE_API_TOKEN`; the SPA gets `{apiBaseUrl, token, dataDir}` from `vibe_bootstrap`. The new `GET /api/v1/usage/summary` and `DELETE /api/v1/usage` routes go through the same loopback + Host + bearer checks (`router.go` middleware).

---

## 15. Risks

| Risk | Mitigation |
| :--- | :--- |
| Usage numbers are wrong or incomplete | Show `—` when unknown, label cost as unavailable, and test the aggregation against seeded data |
| Extra screen before work annoys power users | "Open Cockpit on launch" preference and the Continue link |
| Vibe card looks live without the guided flow | C3 pins the card, one-time welcome and consent-only `git init` offer with tests; Go enforces the session kind and plan gate |
| Usage data grows without limit | Clear action resets totals. Evaluate storage retention separately |
| Settings dialog changes break the shortcuts | Section ids come from one shared constant, with a test |

---

## 16. Open questions

- Should the Cockpit open on every launch, or only when there is no session to resume?
- Should "Continue" resume the last session or show a short recent list?
- Which retention period for usage data by default?
- Should usage be its own page later instead of a Settings section?

---

## 17. Changes to other docs

- `PRD.md`: add the Cockpit to the shell features (G1) and update the mode item (G2) to three modes. Move the first slice of L8 (usage) into scope.
- `README.md`: mention the Cockpit in the feature list and the screenshots section.
- `DESIGN.md`: add the Cockpit screen and card specs.
- `docs/API.md`: add `GET /api/v1/usage/summary`.
- `docs/DATABASE.md`: document any new `runs` fields and the retention setting.
- `vibe.md`: VB-0 now uses the Cockpit as the mode picker (updated).

### Planned Phase 9 usage extension

**MR-6 (built):** C2 is extended with a per-role breakdown (`by_role`) over per-call `model_calls` rows linked to parent turn, logical role, attempt and fallback relationship (legacy runs without call rows remain included once). Reuse the existing range selector and reset marker. Go counts each underlying model call once, including reported usage for failed calls, corrections and fallback (fallback preserves its logical role), and returns null for unknown costs. Provider, model, mode, role and total views reconcile. No prompts, responses, tool output, transcripts, criteria or evidence are stored in usage.

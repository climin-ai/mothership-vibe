# Settings Overhaul & beUI Motion/Blocks Replacement Plan

**Historical design record.** Commit `cdd9ef9` delivered S0–S5. Provider setup changed again in `af0578c`. Use [DESIGN.md](../DESIGN.md) for current behavior and [PLAN.md](../PLAN.md) for outstanding work.

*Created:* 2026-12-21  
*Source evidence:* Visual audit of 12 dark-mode Settings screenshots (`Screenshot_20261221_172229.png`–`172335.png`), full code review of `apps/web/src/components/settings/SettingsDialog.tsx` (2,180 lines), `UsageSection.tsx` (232 lines), `apps/web/src/index.css`, and the `beui.dev/components/motion` + `/components/blocks` catalog.

---

## 1. Why Settings Looks Broken Today (Root-Cause Diagnosis)

1. **Zero surface contrast (`#1E2022` on `#1E2022`).**  
   In `SettingsDialog.tsx:714–776`, the outer modal, header, left nav, and content pane all use `bg-sidebar` (`#1E2022` dark / `#E6EBEF` light). Every card inside uses `bg-card` (`#1E2022` dark / `#E6EBEF` light) — **the exact same hex value**. Result: flat wireframes with zero depth or figure/ground separation.
2. **2,180-line monolith mixing 10 sections, raw HTML controls, and inline helpers.**  
   - **7 raw `<input type="checkbox">`** (`PreferenceToggle` lines 2160–2180 + `connectIsDefault` line 1314) render default OS blue squares that clash with the theme and contradict the pill switches in `Commands`.
   - **5 raw native `<select>` elements** (lines 795, 898, 914, 1044, 1113).
   - **2 duplicated hand-rolled toggle switches** (`shell_enabled` line 1614, `auto_compact_enabled` line 1778).
   - **Raw `<button className={buttonClass}>` everywhere**, bypassing our upgraded spring-press `@/components/ui/button` and `StatefulButton`.
   - **Raw `<input>` fields** instead of `components/motion/input.tsx` (already vendored).
   - **Flat text-only sidebar** with no icons and no active-pill transition (`shared-layout-bg.tsx` is already vendored).
3. **Concrete UI & logic bugs caught in screenshots + code:**
   - **Double-plus bugs:** `<Plus /> <span>+ Connect</span>` (`SettingsDialog.tsx:1259–1260`) and `<Plus /> <span>+ Open Folder</span>` (`SettingsDialog.tsx:1543–1544`) render `+ + Connect` and `+ + Open Folder`.
   - **`DEFAULT PROVIDER` label collision** (`SettingsDialog.tsx:1041–1056`): inline uppercase label hugs the oversized raw `<select>` with ~1px gap and vertical misalignment.
   - **Duplicate model names** (`Models`, screenshot `172303`): bold title and monospace subtitle print the exact same slug (e.g. `google/gemma-3-12b-it` twice).
   - **Contradictory pricing filter counts** (`Models`, screenshot `172303`): OpenRouter shows `z-ai/glm-5.3:free`, yet filter pills read `Free (0)` / `Paid (0)`.
   - **Triplicated sandbox readout** (`Commands`, lines 1720–1752): prints `bwrap`, `landlock`, and `seccomp` 3 consecutive times.
   - **Orphaned unheaded runtime cards + `0 B / 0 B` bar** (`Commands`, lines 1869–1921): no section heading, `COMMAND ACCESS` duplicates `SHELL EXECUTION` on the same tab, `SERVER STORAGE` renders an empty bar reading `0 B / 0 B`, and the 2-1-1 grid leaves a 50% gap.
   - **Raw ISO timestamp & lazy pluralization** (`Security`, lines 1955–1961): `2026-12-19T09:25:25.000Z` with no `"Created"` label, and `3 encrypted secret(s)`.
   - **Already-connected presets still active + orphan 7th card** (`AI providers`, lines 66–98, 1242–1263): `POPULAR_PROVIDERS` has 7 entries (4th-row orphan) and still shows active `+ + Connect` buttons for providers already connected; `Fireworks Nexus` clips mid-path (`https://api.fireworks.ai/infer...`); `nvidia nim` is lowercase while others are Title Case.
   - **Misaligned `Shortcuts`** (`172245`): chorded combos (`Ctrl Shift I`, `Ctrl 1...9`, `Enter / Shift Enter`) sit inside single monolithic boxes instead of separate `<kbd>` keycaps, with zero grouping.
   - **Empty / weak `Appearance` & `Projects` & `About`**: `Appearance` has 3 huge flat bars with redundant subtitles (`Dark` / `Dark theme`); `Projects` shows only a destructive `Remove` button; `About` underlines `zvirox.in` inside a button box while sibling links aren't underlined and mixes a bare wordmark with rounded icon tiles.
   - **Usage chart polish** (`UsageSection.tsx:135–178`): flat solid `#0047AB` blocks with no gridlines, no Y-axis ticks, no bar value labels, misaligned dates, harsh blue active range pill, and unexplained `Cost: —`.

---

## 2. Per-Tab Visual Critique Summary (All 12 Screenshots)

| Tab (Screenshot) | Key Flaws | Target Upgrade |
| :--- | :--- | :--- |
| **General** (`172229`) | 6 raw OS checkboxes, 2 raw `<select>`s, undifferentiated 8-row mega-card, no current sidebar px readout, ~40% dead space | Split into **Workspace**, **Startup & Behaviour**, and **Agent Defaults** cards; beUI `Switch`, `Select`, and `AnimatedNumber`/reset readout |
| **Appearance** (`172239`) | 3 stretched monochrome bars, redundant subtitles, no preview thumbnails, ~50% empty | 3-column **mini window-preview cards** (`Dark` / `Light` / `System`) + `ThemeToggle` feel + move `Welcome tour` into a compact footer card (or General/About) |
| **Shortcuts** (`172245`) | Monolithic chord boxes, 12 ungrouped rows, inconsistent keycap sizes | Grouped cards (**Navigation**, **Sessions & Workspaces**, **Composer**) with individual bevelled `<kbd>` caps separated by `+` / `/` + search filter |
| **AI providers** (`172252`, `172257`) | Label collision on Default Provider, 5 huge open password inputs, ragged action columns, `default` pill looks like `Set default`, `+ + Connect`, 7-card orphan grid, already-connected presets still active | Clean Default Provider row (`Select`), collapsible/masked `"Update key"` per connected card, consistent icon/action column, `AnimatedBadge` (`Default` / `Key saved` / `Connected`), normalized casing (`NVIDIA NIM`), single `+` icon, balanced 2-col grid with `"Connected"` state |
| **Models** (`172303`) | Same slug printed twice, `Free (0)` / `Paid (0)` bug despite `:free` model, 35 heavy floating cards | Fix pricing tier classification; single-line clean display + context/vision/tier `AnimatedBadge`s; `SharedLayoutBackground` filter tabs; compact grouped list inside `Collapsible` provider sections |
| **Projects** (`172308`) | `+ + Open Folder`, single card with only `Remove`, ~75% blank | Single `+` icon, click-to-open/`Open` action, relative last-opened time, descriptive `PLAN.md` badge + subtle empty/add-folder card |
| **Commands** (`172314`, `172320`) | Toggles buried below paragraphs, raw number input + `Save`, 3× repeated sandbox layers, unheaded server block, `0 B / 0 B` bar, duplicate `COMMAND ACCESS` | Right-aligned header `Switch`es, timeout preset pills (`30s / 60s / 120s / Custom`), single compact Sandbox Status row with semantic chips, explicit **Runtime & Server** heading (or moved), hide/replace `0 B / 0 B` with local DB size / meaningful state, symmetrical grid |
| **Security** (`172324`) | Raw ISO timestamp, `secret(s)`, missing green status dots, `Automation sidecar` misplaced, ~65% empty | Human-readable date + ISO tooltip, proper pluralization, emerald/amber `AnimatedBadge` + status dots, move sidecar health to Runtime, add concise path-jail / sandbox posture summary card |
| **Usage** (`172329`) | No Y-axis/gridlines/hover values, harsh blue range pill, cramped 5-col KPI row, unexplained `Cost: —`, uneven breakdown cards | `SharedLayoutBackground`/`Tabs` range switcher, `AnimatedNumber` KPIs with tooltip on `Cost: —`, polished chart with gridlines/Y-axis/tooltips, compact aligned breakdown cards |
| **About** (`172335`) | Mixed underline/non-underline links, orphaned `Open Welcome tour`, inconsistent logo framing, bottom crowding | Uniform link buttons with Neat Icons, inline hero action row, matching logo tiles, tighter vertical spacing |

---

## 3. Full `beui.dev/components/motion` & `/components/blocks` Replacement Audit

Legend: **Vendored** = already in `apps/web/src/components/motion/`; **Adopt** = add & wire; **Optional** = nice-to-have later; **Skip** = wrong fit / bloat for a desktop coding agent.

### A. Adopt in Settings Overhaul (High Impact)

| beUI Component | Status | Where to Wire |
| :--- | :--- | :--- |
| **`shared-layout-bg`** (`shared-layout-bg.tsx`) | **Vendored (unused)** | Settings left nav active pill, Models pricing filter tabs, Usage range selector, Sandbox mode & Compaction threshold segmented controls |
| **`input`** (`input.tsx`) | **Vendored (unused)** | Settings search, Models search, Projects search, API key fields, Add-provider form, Shell timeout input |
| **`checkbox`** (`checkbox.tsx`) | **Vendored (unused)** | `connectIsDefault` in Add-provider form; Approval remember-for-session checkbox (app-wide) |
| **`radio`** (`radio.tsx`) | **Vendored (unused)** | Appearance Dark/Light/System (preserving E4 ARIA/keyboard contract), Sandbox mode, Compaction threshold |
| **`switch`** (`motion/switch`) | **Add** | All 6 `PreferenceToggle` rows (General), `shell_enabled` (Commands), `auto_compact_enabled` (Context) — replaces all raw checkboxes + duplicated custom switches |
| **`select`** (`motion/select`) | **Add** | Default message mode, Default reasoning level, Default provider, Provider protocol (replacing all 5 raw `<select>`s) |
| **`alert`** (`motion/alert`) | **Add** | `providerError` / `providerNotice`, `modelError`, `shellError` / `shellNotice`, `connectError` (replacing plain `<p>` text) |
| **`animated-badge`** (`motion/animated-badge`) | **Add** | `key saved` / `no key`, `Default`, `Connected`, `messages`, `Free`/`Paid`/`Images`, sandbox layer chips (`bwrap`/`landlock`/`seccomp`), `available`/`healthy`/`reachable` |
| **`collapsible`** (`motion/collapsible`) | **Add** | Saved API key `"Update key"` drawer inside provider cards; per-provider model groups in Models; expandable details in Security |
| **`animated-number`** (`animated-number.tsx`) | **Vendored (unused)** | Usage KPI counters (`Runs`, `Input`, `Output`, `Cache reads`), Model counts in filter pills, encrypted secret count |
| **`table`** (`motion/table`) | **Add** | Usage `Tokens by day` table + Shortcuts table polish |
| **`tabs`** (`motion/tabs`) | **Add** | Usage range selector / optional sub-tabs inside Commands (`Execution` / `Context` / `Runtime`) |
| **`theme-toggle`** (`motion/theme-toggle`) | **Add** | Compact sun/moon/system preview affordance inside Appearance (and optionally Cockpit header) |
| **`tooltip`** (`tooltip.tsx`) | **Vendored (unused)** | `Cost: —` ("Pricing unavailable"), raw ISO Master Key timestamp hover, truncated URLs, `PLAN.md` badge explanation |
| **`button` / `StatefulButton`** (`motion/button`) | **Already wired** | Replace remaining raw `<button className={buttonClass}>` inside Settings (`Save key`, `Set default`, `Refresh`, `Remove`, `Save` timeout, `Connect`, `Open Folder`, `Open Welcome tour`) |
| **`action-swap`** (`action-swap.tsx`) | **Vendored (unused)** | Copy feedback / icon state swaps (URL copy, secret-saved confirmation, refresh icon → check) |
| **`loader`** (`loader.tsx`) | **Vendored (unused)** | Inline refresh/loading states in Usage, Models, Commands (keep subtle per `DESIGN.md`) |

### B. High-Value App-Wide Replacements (Outside Settings)

| beUI Component | Status | Where to Wire |
| :--- | :--- | :--- |
| **`animated-sidebar`** (`animated-sidebar.tsx`) | **Vendored (unused)** | Optional upgrade to `RailPanel.tsx` collapse/expand motion (only after verifying Cockpit C0 + rename/delete menus stay intact) |
| **`dropdown-menu`** (`dropdown-menu.tsx`) | **Vendored (unused)** | Compare with `ui/dropdown-menu.tsx` (PermissionSelector, Mode selector, rail context menus) |
| **`popover`** (`popover-morph.tsx`) | **Vendored (unused)** | Model/provider quick-picker or inspector popovers |
| **`command-palette`** (`blocks/command-palette`) | **Add / adapt** | Reference polish for `CommandPalette.tsx` (`Ctrl+K`) and `QuickOpen.tsx` (`Ctrl+P`) |
| **`animated-toast-stack`** (`motion/animated-toast-stack`) | **Optional** | Upgrade `ui/toast.tsx` stacking motion if desired |
| **`center-morph-modal` / `morphing-modal`** | **Optional** | Smooth open/close transition for `SettingsDialog` / `ModelProviderModal` (keep keyboard focus trap & zero delay under reduced motion!) |
| **`combobox` / `multi-select`** | **Optional** | Searchable model picker in `ModelProviderModal` (`>30` models) |
| **`file-tree`** (`motion/file-tree`) | **Optional** | Upgrade `FilesPanel.tsx` workspace file tree |
| **`drawer`** (`motion/drawer`) | **Optional** | Narrow-viewport Inspector / mobile sidebar drawer |
| **`range-slider`** (`motion/range-slider`) | **Optional** | Compaction threshold (`70–90%`) or Shell timeout slider in Settings |
| **`breadcrumb`** (`motion/breadcrumb`) | **Optional** | Workspace / session breadcrumb in `MainHeader.tsx` |
| **`card`** (`motion/card`) | **Optional** | Subtle surface wrapper for Cockpit `ModeCard` / `ShortcutCard` |
| **`notification-stack` / `expandable-action-bar` / `overflow-actions`** (`blocks/*`) | **Optional** | Force worker notifications / canvas bulk actions |
| **`file-upload`** (`blocks/file-upload`) | **Optional** | Composer drag-and-drop empty overlay / attachment picker |
| **`morphing-search`** (`blocks/morphing-search`) | **Optional** | Rail search bar |

### C. Skip (Wrong Fit, Redundant, or Conflicts with Desktop Agent Scope)
- **Already covered:** `preview-rail` (already used by `MessageScroller`), `text-shimmer` / `text-scramble` (`ThinkingShimmer` / `ReasoningText`), `magnetic` (removed — desktop calm), `metallic` (removed — raw hex gradients).
- **Consumer / demo / crypto / travel widgets (skip):** `bookshelf`, `cylinder-carousel`, `date-range-picker`, `dock`, `flight-seat-map`, `infinite-masonry`, `knockout-bracket`, `otp-input`, `prediction-market`, `pull-to-refresh`, `qr-code`, `signup-form`, `split-flap`, `swap` (Multi-chain Swap), `swipe-deck`, `swipeable-list`, `wallet-card`, `availability-scheduler`, `before-after-slider`, `arc-picker`, `wheel-picker`, `aspect-ratio`, `avatar-group`, `image-viewer`, `pagination`, `tilt-card`, `shader-background`, `wave-reveal`, `scroll-animation`, `bloom-menu`, `card-dealer`, `card-folder`, `dynamic-island`, `expandable-tabs`, `feedback-widget`, `liquid-action-menu`, `morphing-tabs`, `project-folder`, `color-picker`, `color-selector`, `adaptive-stepper`, `bouncy-accordion`, `bounce-sidebar`, `bottom-sheet`, `expandable-control`, `expanding-arrow-button`, `timeline`.

---

## 4. Phase-Wise Settings Overhaul Plan

> **Rule for every phase:** keep all existing Go API contracts, `SETTINGS_SECTIONS` IDs (`settings-sections.ts`), E4 Appearance ARIA/keyboard semantics, and `data-*` / `aria-label` attributes relied on by tests. Run `pnpm check:languages`, `pnpm --filter @mothership/web typecheck`, `pnpm --filter @mothership/web test`, and `pnpm --filter @mothership/web build` after each phase.

### Phase S0 — Surface Tokens, `DESIGN.md`, & Quick Bug Fixes (Fastest Visible Win)
- **Goal:** Kill the `#1E2022`-on-`#1E2022` flatness and every embarrassing screenshot bug before rewriting controls.
- **Changes:**
  - `SettingsDialog.tsx` shell: outer modal & nav rail stay `bg-sidebar`; **content pane becomes `bg-background`** (`#121314` dark / `#F2F5F7` light) so `bg-card` (`#1E2022` / `#E6EBEF`) cards **immediately pop with crisp layered depth** in both Carbon and Slate!
  - Fix **`+ + Connect`** (`SettingsDialog.tsx:1260`) → `Connect` and **`+ + Open Folder`** (`SettingsDialog.tsx:1544`) → `Open Folder`.
  - Fix **`DEFAULT PROVIDER` label collision** (`1041–1056`): stack label cleanly above control with `mt-1.5` and proper gap.
  - Normalize provider display casing (`nvidia nim` → `NVIDIA NIM` display fallback) and balance `POPULAR_PROVIDERS` grid (6 or 8 items, no orphan card; mark already-connected presets as `Connected`).
  - Fix **`Models` `Free (0)` / `Paid (0)` bug**: inspect `apps/web/src/lib/model-filters.ts` so `:free` model suffixes / pricing tiers are counted consistently with row badges.
  - Deduplicate `Models` title vs ID (don't print identical slug twice).
  - Fix `Commands`: right-align `Shell execution` and `Auto-compact` switches in the card header row; collapse 3× repeated `Sandbox status` into one crisp line with semantic chips; add `Runtime & Server` heading; remove duplicate `Command access` card; handle `0 B / 0 B` cleanly (hide empty progress bar or show local DB/state label).
  - Fix `Security`: human-readable Master Key creation date (ISO in tooltip) + proper pluralization (`encrypted secret` vs `encrypted secrets`).
  - Fix `About`: unify link button styling (no lone underline on `zvirox.in`), match logo container framing (`ZVIROX` vs `Climin` vs `VibeGlyph`), tighten hero vertical spacing.
- **Tests:** Keep `settings-appearance.test.ts`, `settings-polish.test.ts`, `appearance-contract.test.ts`, `theme-tokens.test.ts`, `g5-ui.test.ts`, `native-touches.test.ts`, `cockpit-c0.test.ts` green; add assertions for single `+`, no raw ISO display, and surface contrast separation.

### Phase S1 — Modularize `SettingsDialog.tsx` into Clean Section Components
- **Goal:** Break the 2,180-line monolith into readable, focused files matching `UsageSection.tsx` (following `ARCHITECTURE.md` §3).
- **Target structure under `apps/web/src/components/settings/`:**
  - `SettingsDialog.tsx` (shell, search, nav rail, modal focus trap, Esc, mobile picker)
  - `GeneralSection.tsx`
  - `AppearanceSection.tsx` (preserving E4 radiogroup ARIA/keyboard contract verbatim!)
  - `ShortcutsSection.tsx`
  - `ProvidersSection.tsx`
  - `ModelsSection.tsx`
  - `ProjectsSection.tsx`
  - `CommandsSection.tsx` (Execution + Context + Runtime & Server — or split `RuntimeSection.tsx` if desired)
  - `SecuritySection.tsx`
  - `AboutSection.tsx`
  - `UsageSection.tsx` (already extracted)
  - `SettingsPrimitives.tsx` (shared `SettingCard`, `SettingRow`, `SettingBadge`, `KbdChord`)
- **Behavior change:** zero (pure structural refactor verified by existing tests + visual parity).

### Phase S2 — Add & Adopt Core beUI Form/Feedback Primitives
- **Goal:** Eliminate every raw OS checkbox, raw `<select>`, hand-rolled switch, and raw `<button className={buttonClass}>` inside Settings.
- **Vendor/wire (zero new external npm deps — uses already-installed `motion` + `@neaticons/react` + Tailwind 4):**
  - `Switch` (replaces 6 `PreferenceToggle` checkboxes, `shell_enabled`, `auto_compact_enabled`).
  - `Select` (replaces all 5 raw `<select>`s: Default mode, Default reasoning, Default provider, Provider protocol, mobile section picker).
  - `Input` (already vendored at `components/motion/input.tsx` — Settings/Models/Projects search, API keys, Add-provider form, timeout).
  - `Checkbox` (already vendored at `components/motion/checkbox.tsx` — `connectIsDefault`).
  - `Button` + `StatefulButton` (replace every `buttonClass` raw `<button>` with `@/components/ui/button` and `StatefulButton` on `Save key`, `Refresh`, `Save` timeout, `Clear usage history`).
  - `Alert` (inline animated error/notice banners replacing plain `<p>` text).
  - `AnimatedBadge` (semantic emerald/amber/rose/blue status badges matching `DESIGN.md` §2.1 beUI status palette).
  - `SharedLayoutBackground` (already vendored — smooth active pill on Settings nav rail, Models pricing filter, Sandbox mode, Compaction threshold, Usage range).
  - Neat Icons added to every Settings nav item (matching `SETTINGS_SECTIONS`).

### Phase S3 — High-Craft Section Redesigns (Visual Polish Pass)
- **General:** Split into **Workspace**, **Startup & Behaviour**, and **Agent Defaults** cards; show current sidebar width readout + `Reset`.
- **Appearance:** Replace 3 stretched bars with a **3-column visual window-preview grid** (`Dark`, `Light`, `System` mini mockups + active ring + `ThemeToggle` icon swap) and compact Welcome tour card.
- **Shortcuts:** Group into **Navigation**, **Sessions & Workspaces**, and **Composer** cards with individual bevelled `<kbd>` caps (`Ctrl` + `Shift` + `I`) and search filtering.
- **AI providers:** Default Provider card at top; connected cards collapse `"Update key"` behind a `Collapsible` trigger when `key saved`; uniform action column; crisp `Default` badge vs `Set default` button; clean URL display (strip `https://` or tooltip full URL); balanced Popular Providers grid with `"Connected"` state.
- **Models:** Grouped compact list rows inside `Collapsible` provider headers; friendly title + single monospace ID + `AnimatedBadge` chips (`Free`/`Paid`/`Images`/`200k`); disabled/muted empty filter tabs.
- **Projects:** Rich rows with folder identity tile, click-to-open/`Open` action, relative last-opened time, `PLAN.md` badge with tooltip, and subtle `"Open another folder"` empty/footer card.
- **Commands & Context:** Right-aligned header switches; preset timeout pills (`30s / 60s / 120s / Custom`); single compact Sandbox Status card; clean **Runtime & Server** section below (hostname, service health, automation sidecar moved here from Security, accurate storage/DB size).
- **Security:** Consistent emerald/amber dots + `AnimatedBadge`s for Keyring, Master Key (human date + proper pluralization), Encryption at rest, plus a concise read-only Sandbox & Path-Jail summary (loopback bind, `.git`/`.env` write blocks, bwrap/landlock/seccomp layers).
- **Usage:** `AnimatedNumber` KPIs with tooltip on `Cost: —` (`"Pricing unavailable"`); polished bar chart with horizontal gridlines, Y-axis scale ticks, max bar width, hover value tooltips, and aligned ISO date labels; `beui` `Table` styling; softer range pill with `SharedLayoutBackground`.
- **About:** Symmetrical hero actions, matching icon tiles, uniform link pills with Neat Icons, balanced vertical rhythm with no bottom crowding.

### Phase S4 — App-Wide beUI Motion Rollout (Follow-Up, Separate from Settings)
- Apply `Switch`, `Select`, `Alert`, `AnimatedBadge`, `Input`, `Checkbox`, and `SharedLayoutBackground` across the rest of the app where raw controls remain (`ModelProviderModal`, `ApprovalCard`, `ForcePanel`, `FilesPanel`, `MainHeader`, `RailPanel`, `CockpitPage`).
- Optionally evaluate `morphing-modal`, `combobox`, `file-tree`, and `animated-toast-stack` one at a time with live WebKitGTK checks.

### Phase S5 — Live Visual & A11y Verification
- Test **both** Carbon (dark) and Slate (light) themes across all 10 tabs in the packaged Tauri WebKitGTK app (and narrower ~1024px min-width window).
- Keyboard-only walkthrough: `Tab` focus rings, `Arrow` keys inside Appearance/Sandbox/Threshold radiogroups, `Esc` to close, `Enter`/`Space` zero-delay activation, `prefers-reduced-motion: reduce`.
- Check console: **0** CSP violations, **0** React errors, **0** missing keys.
- Run `pnpm check:languages`, `pnpm lint`, `pnpm --filter @mothership/web typecheck`, `pnpm --filter @mothership/web test`, `pnpm --filter @mothership/web build`.

---

## 5. Risks & Guardrails
- **Do not break E4 Appearance accessibility contract** (`role="radiogroup"`, arrow-key navigation, `tabIndex` roving focus) tested by `settings-appearance.test.ts`.
- **Keep `SETTINGS_SECTIONS` IDs untouched** (`settings-sections.ts` is shared with `CockpitPage`, `workspace-store`, and tests).
- **Keep `zero inline <style>` rule in `apps/web/index.html`** so Tauri 2 CSP never blocks runtime `<style>` tags (`metal-fx`, `border-beam`, `text-shimmer`, `reasoning-text`).
- **Keep `beui` color tokens within `DESIGN.md` §2.1 & §2.7 contrast (≥ 4.5:1 text)** — never introduce raw hex outside `index.css`.
- **Keep `liquid-gooey.test.ts` passing:** `liquid-gooey` is already removed from `SettingsDialog.tsx` (the test asserts it stays unimported; removing the npm dependency itself is optional and requires user confirmation).
- **Keep `appearance-contract.test.ts` accurate:** update its allowlist only for adopted beUI primitives in `components/motion/*` and `components/settings/*` matching `DESIGN.md` §2.1.

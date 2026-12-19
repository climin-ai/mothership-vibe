# DESIGN.md — Mothership Code UI Design System

* **Product:** Mothership Code (`https://github.com/climin-ai/mother-ship-code`)
* **UI Stack:** React + Vite + Tailwind CSS 4 + shadcn (`ui-sdk-luma` preset, Base UI SDK) + `@ai-sdk/react`
* **Default Theme:** Dark Mode (Light Mode supported via CSS variables)
* **Strict Rule:** Every UI screen, component, and state built for Mothership Code **MUST** follow this file strictly. Do **not** invent new colors, fonts, shadows, or radii outside this specification. **No neon glows, no neon colors, and no glassmorphism (`backdrop-blur` or frosted overlays) are permitted anywhere.** Surface colors stay solid and opaque.

---

## 1. Brand Feel & Design Principles

### Brand Feel
**Mothership Code** feels like a precision-engineered mission-control terminal for senior developers: **matte, quiet, solid, and authoritative**. It draws from the utilitarian clarity of Linear and OpenCode—near-black surfaces, crisp hairlines, a cherry-red primary accent, a restrained royal-blue secondary accent that marks tools and permissions, and monospace telemetry that puts the agent's live work front and center.

### 3 Core Design Principles
1. **Solid & Matte, Never Flashy:** Surfaces are opaque near-blacks separated by `1px` hairlines. Zero neon, zero gradient washes, zero frosted glass. Hierarchy comes from surface elevation, typography, and the two brand accents used sparingly. **Option A Login-only Showcase Exception (G8):** the left showcase panel of the split-screen `/login` screen alone may use an animated obsidian-to-cherry radial mesh gradient (`#111215`, `#2b1219`, `#8e132d`, `#a81837`) with solid `#16181D` / `#23262E` / `#F2F4F7` showcase tiles; the workspace and the right-hand auth form remain strictly solid and matte.
2. **Execution First, Chrome Second:** The full-width Agent Execution Canvas is the hero. Navigation, telemetry, and file trees stay compact or live in on-demand drawers; on desktop the right drawers dock in-flow and the left sidebar resizes without stealing focus from the canvas.
3. **Explicit State & Safety:** Because the agent runs real commands on a Linux VPS, every destructive action, permission level, and tool state (running, passed, failed, aborted) must be unmistakable through color-coded badges and clear keyboard-accessible controls.

---

## 2. Color Palette

`PRD.md` §5 owns the brand identity and outranks this file. The tokens below are
the **Mothership theme built on the shadcn `ui-sdk-luma` foundation** (preset id
`b51GFh7y6`): the preset still supplies the variable vocabulary, the radius scale
and the neutral `secondary` / `muted` / `accent` surfaces, so generated
components resolve unchanged, while the surfaces, the cherry primary and the
royal secondary carry the PRD values.

They are **not** the preset's verbatim defaults. Where a brand colour cannot meet
the contrast threshold for a role, an accessible variant is used for that role
only and the measurement is recorded in §2.7.

**G8 Option A Login-only Showcase Exception:** every workspace surface, component
and state stays strictly solid and matte (no blur, no translucency, no gradient
washes). The one exception is the left showcase panel of the split-screen Login
screen, which renders the animated `.login-showcase-mesh` obsidian-to-cherry
radial mesh using `#111215`, `#2b1219`, `#8e132d` and `#a81837`, with solid
`#16181D` / `#23262E` / `#F2F4F7` feature tiles. The right auth panel keeps the
standard solid tokens and the real single-admin password form (no fake OAuth
buttons).

### 2.1 Rule: two brand accents, semantic colour only where it means something

* **Chrome stays neutral.** Backgrounds, surfaces, borders and text are the charcoal / grey ramp. A screen whose *surfaces* read red, blue or green has gone too far.
* **Cherry red is the primary accent.** It marks the primary action and the one number that matters. It appears once or twice per screen.
* **Royal blue is a restrained secondary accent** with a fixed job: tool badges, permission indicators, `/next` and plan indicators, diff hunk headers and the selected state in the reasoning-effort list. It never becomes a general surface colour, a secondary button, or a card background.
* **Semantic colour carries meaning only:** green for a passing check, amber for a file edit, red for a failure. Never decoration.
* **Icons take a text role** (`--muted-foreground` or `--text-muted`), never the accent, unless the colour carries meaning: a diff line, a passing check, a failed command. An amber pencil next to every file edit is decoration; an amber `M` in a changed-file list is information.

**G5 IDE surfaces:** syntax tinting and the status bar reuse the approved
semantic tokens only — keywords `text-royal-text`, strings `text-emerald-text`,
numbers `text-amber-text`, comments `text-ink-secondary`, plain code `text-ink`;
live/healthy status `text-emerald-text`, shell warning `text-amber-text`, error
`text-crimson-text`, and neutral chrome `text-ink-secondary`. No new HEX,
opacity modifier, blur or translucency is introduced.

### 2.2 Dark Mode (default)

PRD §5 values for the matte charcoal foundation and both brand accents.

| Role | Token | Value | Measured | Usage |
| :--- | :--- | :--- | :--- | :--- |
| Background (Base) | `--background` | `#0A0B0D` | — | Canvas, terminal output, diff base |
| Surface (Card) | `--card` | `#16181D` | — | Composer, tool cards, modals, inputs |
| Surface (Elevated) | `--muted` / `--accent` / `--secondary` | `#1C1F26` | — | Hover states, secondary buttons, active tabs |
| Sidebar | `--sidebar` | `#111215` | — | Top bar, left sidebar, drawers |
| Popover | `--popover` | `#16181D` | — | Menus, dialogs |
| Border (Default) | `--border` | `#23262E` | hairline | Dividers and resting card borders |
| Border (Strong) | `--input-border` | `oklch(0.56 0.021 213.5)` | `3.85:1` on card | Interactive input boundaries |
| Input Fill | `--input` | `#2A2E36` | `1.30:1` | `bg-input/50` tint inside generated inputs |
| Primary | `--primary` | `#8E132D` | white `9.21:1` | Primary CTAs, Send/Stop, active tab underline |
| Primary Hover | `--sidebar-primary` | `#A81837` | white `7.37:1` | Primary button hover |
| Primary Surface | `--primary-surface` | `#2B1219` | text `5.12:1` | Active chips, diff deletions |
| Primary Text | `--primary-text` | `#E85A76` | `5.77:1` on base | Cherry text on dark surfaces |
| Royal Surface | `--royal-surface` | `#15233D` | text `6.44:1` | Tool badges, permission pills, `/next`, hunk headers |
| Royal Border | `--royal-border` | `#254173` | — | Badge edge |
| Royal Text | `--royal-text` | `#7BA7F0` | `8.09:1` on base | Badge and indicator text |
| Text Primary | `--foreground` | `#F2F4F7` | `17.87:1` | Headings, active labels, body copy |
| Text Secondary | `--muted-foreground` | `#A3AAB4` | `8.41:1` | Labels, metadata, descriptions |
| Text Muted | `--text-muted` | `#6F7783` | `4.35:1` | **Decorative only** — never meaningful text |
| Ring (Focus) | `--ring` / `--sidebar-ring` | `#8B939D` | `6.34:1` | Focus rings and the context ring |
| Destructive | `--destructive` | `oklch(0.704 0.191 22.216)` | `6.81:1` | Failures, validation errors |
| Backdrop | `--backdrop` | `#000000` | — | Opaque modal backdrop |

### 2.3 Light Mode (explicit choice)

The same brand identity on a light foundation. The cherry reds carry over
unchanged — white on `#8E132D` is `9.21:1` — while the surfaces, the royal accent
and the neutral text ramp have accessible light equivalents. Every token the dark
theme defines is defined here too, so nothing inherits a dark-only value.
`--radius` is theme-independent and is declared once on `:root`.

| Role | Token | Value | Measured |
| :--- | :--- | :--- | :--- |
| Background | `--background` | `#FFFFFF` | — |
| Foreground | `--foreground` | `oklch(0.148 0.004 228.8)` | `19.71:1` |
| Card | `--card` | `#FFFFFF` | `19.71:1` foreground |
| Popover | `--popover` | `#FFFFFF` | `19.71:1` foreground |
| Primary | `--primary` | `#8E132D` | white `9.21:1` |
| Primary Foreground | `--primary-foreground` | `#FDF2F4` | — |
| Primary Hover | `--sidebar-primary` | `#A81837` | white `7.37:1` |
| Secondary / Muted / Accent | `--secondary`, `--muted`, `--accent` | `oklch(0.963 0.002 197.1)` | neutral |
| Secondary / Accent Foreground | `--secondary-foreground`, `--accent-foreground` | `oklch(0.218 0.008 223.9)` | `15.61:1` |
| Muted Foreground | `--muted-foreground` | `oklch(0.535 0.02 213)` | `5.13:1` base, `4.61:1` muted, `4.91:1` sidebar |
| Destructive | `--destructive` | `oklch(0.577 0.245 27.325)` | `4.76:1` |
| Border | `--border` | `oklch(0.905 0.005 214.3)` | hairline |
| Input Fill | `--input` | `oklch(0.945 0.003 214)` | `1.17:1` |
| Border (Strong) | `--input-border` | `oklch(0.55 0.01 214)` | `4.83:1` on card |
| Ring | `--ring` / `--sidebar-ring` | `oklch(0.45 0.02 214)` | `7.38:1` base, `7.07:1` sidebar |
| Sidebar | `--sidebar` | `oklch(0.985 0.002 197.1)` | `19.00:1` foreground |
| Sidebar Foreground | `--sidebar-foreground` | `oklch(0.148 0.004 228.8)` | — |
| Sidebar Accent | `--sidebar-accent` | `oklch(0.963 0.002 197.1)` | `15.61:1` foreground |
| Sidebar Border | `--sidebar-border` | `oklch(0.905 0.005 214.3)` | hairline |
| Primary Surface | `--primary-surface` | `#FDF0F3` | text `8.30:1` |
| Primary Text | `--primary-text` | `#8E132D` | `9.21:1` on base |
| Royal Surface | `--royal-surface` | `#EAF1FC` | text `7.68:1` |
| Royal Border | `--royal-border` | `#93B2E8` | decorative edge |
| Royal Text | `--royal-text` | `#1C4A8C` | `8.72:1` on base |
| Text Muted | `--text-muted` | `oklch(0.65 0.015 214)` | `3.22:1` — **decorative only** |
| Backdrop | `--backdrop` | `#FFFFFF` | opaque canvas colour |

### 2.3.1 Input fill vs interactive boundary

`--input` and `--input-border` are deliberately two tokens:

* `--input` is the **fill tint**. The generated primitives paint `bg-input/50`,
  so this value must stay light enough to keep text and placeholders readable.
  Setting it to a 3:1 boundary would drop the light placeholder to `2.59:1` and
  the dark one to `4.00:1`.
* `--input-border` is the **boundary**, mapped to `line-strong`, and carries the
  `3:1` requirement. Dark `3.85:1`, light `4.83:1`.

### 2.4 Semantic extensions (defined by this project, not the preset)

The preset ships `--destructive` only. Three semantic families are added so status is never conveyed by the accent alone:

| Family | Dark `bg` / `border` / `text` | Light `bg` / `border` / `text` |
| :--- | :--- | :--- |
| Success | `#0F2920` / `#1D5441` / `#34D399` | `#E6F6F0` / `#A7E3CE` / `#0F6E4E` |
| Warning | `#2B1E0A` / `#664615` / `#F59E0B` | `#FEF4E5` / `#F7D49C` / `#9A5B06` |
| Error | `#2D0E14` / `#7F1D1D` / `#F87171` | `#FDECEC` / `#F5B7B7` / `#B42318` |

Diff line colours, identical in both themes and driven by semantic tokens:
addition `--success-bg` / `--success-text`; deletion `--primary-surface` /
`--primary-text`; hunk header `--royal-surface` / `--royal-text`.

### 2.5 Vocabulary alias

Components from the original build use project names. They resolve to the same variables, so both vocabularies work during the component migration:

| Project alias | Resolves to |
| :--- | :--- |
| `base`, `surface`, `elevated` | `background`, `card`, `muted` |
| `sidebar` | `sidebar` |
| `line`, `line-strong` | `border`, `input-border` |
| `ink`, `ink-secondary`, `ink-muted` | `foreground`, `muted-foreground`, `text-muted` |
| `cherry`, `cherry-hover`, `cherry-surface`, `cherry-text`, `cherry-border` | `primary`, `sidebar-primary`, `primary-surface`, `primary-text`, `primary` |
| `input` (fill) | `input` — the tint inside generated inputs, not the boundary |
| `royal`, `royal-border`, `royal-text` | `royal-surface`, `royal-border`, `royal-text` |
| `emerald-*`, `amber-*`, `crimson-*` | success, warning, error families |

---

## 2.6 Appearance contract (Dark / Light / System)

Three appearances, one token set, one markup structure. The contract is fixed
here; the runtime that honours it is implemented in E2 and the selector in E4.

| Appearance | How it resolves | When it applies |
| :--- | :--- | :--- |
| **Dark** *(default)* | `.dark` on `<html>` | Always, on a first visit — `apps/web/index.html` ships `class="dark"`, so the first paint is dark **even when the operating system prefers light** |
| **Light** | no `.dark`; `:root` wins | Only when the operator explicitly selects Light |
| **System** | follows `prefers-color-scheme` | Only when the operator explicitly selects System |

Rules:

1. **No flash of the wrong theme.** Dark is the markup default, so no script has
   to run before paint to get the first-visit appearance right.
2. **`color-scheme` follows the theme.** `:root` declares `light` and `.dark`
   declares `dark`, so native scrollbars, form controls and the browser canvas
   match the resolved tokens.
3. **Both themes define every token.** Nothing inherits a dark-only value; a
   missing declaration would be a bug, not a fallback. `--radius` is the one
   theme-independent token and is declared once on `:root`.
4. **One component tree.** Appearance is expressed only through CSS custom
   properties, never through conditional markup or a second set of components.
5. **Solid surfaces only.** No appearance may introduce translucency, blur,
   gradients or a glow. Borders and elevation do the work. (The sole exception is
   the documented G8 Option A login-only showcase panel mesh in §1/§6.1; the
   workspace and auth form never use it.)
6. **The accents do not move.** Both themes keep the same cherry red and the
   same royal blue; only the neutral ramp and the accessible variants of the
   surface / text roles differ between them.

### 2.7 Measured contrast outcomes

Measured from the resolved sRGB values with WCAG 2.x relative luminance. Alpha is
composited in **gamma-encoded sRGB**, which is what the browser does; compositing
in linear light overstates a translucent edge (the old `oklch(1 0 0 / 15%)` dark
boundary read `3.46:1` that way and is really `1.58:1`). Every pair below is
asserted by `apps/web/src/lib/__tests__/theme-tokens.test.ts`.

Resolved at E1, all against the approved brand palette:

| Previously failing pair | Was | Now |
| :--- | ---: | ---: |
| Light focus ring / background | `2.44:1` | `7.38:1` |
| Light interactive boundary / card | `1.25:1` | `4.83:1` |
| Dark interactive boundary / card | `1.58:1` | `3.85:1` |
| Light secondary text / sidebar | `4.45:1` | `4.91:1` |
| Light secondary text / muted | `4.15:1` | `4.61:1` |
| Light diff hunk header | `4.19:1` | `7.68:1` |
| Dark primary hover / white text | `3.76:1` | `7.37:1` |
| Light primary hover / foreground | `4.10:1` | `7.37:1` |

Resolved at E3, in the component layer:

| Finding | Was | Now |
| :--- | ---: | ---: |
| Focus indicator painted at 30% alpha | `1.59:1` light / `1.63:1` dark | full `--ring`, 2px with a 2px offset (`7.38:1` / `6.34:1`) |
| Inputs rested at `border-transparent bg-input/50` | boundary `1.17:1` light / `1.30:1` dark | solid `border-input-border` (`4.83:1` / `3.85:1`) on a solid `--background` fill |
| Popover and dropdown surfaces were `bg-popover/70` behind `backdrop-blur-2xl` | translucent + blurred | solid `--popover` with a `--border` hairline |
| The fixed 240 px sidebar consumed 61% of a 390 px viewport | canvas `150px`, Send unreachable | off-canvas below `lg`, full-width canvas, every composer control reachable |

The only remaining component-level caveat is recorded in `VERIFICATION.md` §29.

The token set itself passes every required pair in both themes, including body
and secondary text on background, card, muted and sidebar, popover text, primary
and hover button text, secondary and accent buttons, the royal badges and
indicators, the success / warning / error families, diff additions, deletions and
hunk headers, focus rings and interactive boundaries.

## 3. Typography

Only **two** font families are permitted:
* **UI / Sans:** `'Geist', ui-sans-serif, system-ui, sans-serif`
* **Code / Telemetry / Mono:** `'Geist Mono', ui-monospace, SFMono-Regular, monospace`

Both are bundled locally via `@fontsource/geist` and `@fontsource/geist-mono` and imported in `apps/web/src/main.tsx` at the weights the type scale uses (Geist 400 / 500 / 600, Geist Mono 400 / 600), so Vite serves the assets from the same origin and the CSP can stay `default-src 'self'`. No external font host is requested.

### Label case rule
**Labels are sentence case.** `Section label`, not `SECTION LABEL`. Uppercase with wide tracking reads as a template and costs legibility at `10.5px`; hierarchy comes from size and colour instead. Letter spacing stays `0` for anything below `18px`.

### Type Scale

| Token | Size | Line Height | Weight | Usage |
| :--- | :--- | :--- | :--- | :--- |
| `text-page-title` | `20px` | `28px` | `600` | Login heading, empty-state titles |
| `text-section-title` | `15px` | `22px` | `600` | Modal headers, drawer titles |
| `text-body` | `13.5px` | `22px` | `400` | Agent narrative, composer, paragraphs |
| `text-ui` | `12.5px` | `18px` | `500` | Sidebar items, tabs, buttons |
| `text-code` | `11.5px` | `18px` | `400` | Shell output, diff, file paths |
| `text-micro` | `10.5px` | `14px` | `500` | Section labels, status text, readouts |

Numbers use `tabular-nums` and one format across a screen.

---

## 4. Spacing, Radius, Shadows & Breakpoints

### Spacing (`4px` grid)
Tailwind's standard scale, strictly: `1, 1.5, 2, 2.5, 3, 4, 5, 6, 8`. Fixed structural sizes are written as explicit values because Tailwind 4 has no named `width`/`height` theme keys:

| Element | Size |
| :--- | :--- |
| Top Workspace Tab Bar | `h-[44px]` |
| Workspace Sub-Header | `h-[44px]` |
| Left Collapsible Sidebar | default `240px`, resizable `180px–380px` (persisted), off-canvas below `lg` |
| Right Drawers | `340px` (VPS Files) / `360px` (Context), docked in-flow at `lg+`, overlay below `lg` |
| Agent Execution Canvas | `max-w-[960px]` Comfortable / `max-w-[1200px]` Wide, centered with `px-6 sm:px-8` |

**G8 layout and brand notes:** the desktop sidebar width is persisted as
`sidebarWidth` (`180..380`, default `240`) with an RTL-aware pointer/keyboard
resize separator (double-click resets to `240`). On `lg+`, open right drawers are
static flex children inside the workspace row so `<main>` stays symmetrically
centred between panels; below `lg` they remain anchored overlays. The
`MothershipMark` logo is theme-aware: `/mothership-logo.png` (dark navy tile,
`dark:hidden`) in Light and `/mothership-logo-dark.png` (pale tile,
`hidden dark:block`) in Dark, both 512×512. The live model activity strip
(`Thinking…` / `Working…` / `Writing…`) uses a compact solid `bg-surface` card
with a pure-CSS animated orbital SVG and 3-bar telemetry pulse, accented royal
for thinking/working and cherry for writing, paused under reduced motion.

### Border Radius
Derived from `--radius: 0.625rem` (`10px`):

| Token | Size | Usage |
| :--- | :--- | :--- |
| `rounded-sm` | `6px` | Badges, inline code, chips |
| `rounded-md` | `8px` | Buttons, inputs, dropdown items |
| `rounded-lg` | `10px` | Tool cards, diff cards, alerts |
| `rounded-xl` | `14px` | Composer, modals |
| `rounded-full` | — | Status dots, context ring |

Nested radius: an inner radius equals the outer radius minus the padding between them, never less than `4px`.

### Shadows (no glows)
Resting cards use a `1px` hairline, never a shadow. Shadows are reserved for floating layers, pure neutral drops without colour:

* **Popover / Toast:** `0 8px 24px` neutral
* **Modal / Slide-Over Drawer:** `0 16px 40px` neutral

### Breakpoints (Tailwind default)
`sm 640px` · `md 768px` · `lg 1024px` · `xl 1280px`

---

## 5. Component Specifications

Every component implements all 6 states: **Default, Hover, Focus, Disabled, Loading, Error**. Where a component omits a state, it inherits the treatment in §5.0.

### 5.0 State inheritance
Default uses the component surface. Hover uses `--muted` on interactive children. Focus uses §7. Disabled keeps readable secondary text and suppresses interaction. Loading uses an inline spinner or a solid skeleton. Error uses the error surface with an explicit message. Static containers inherit hover and focus through their interactive children.

### 5.1 Buttons
* **Primary** (`Commit & Open PR`, `Clone to /workspaces`, `Send`): `bg-primary text-primary-foreground` with a hairline `--border` border and `text-ui font-semibold`. Hover `bg-sidebar-primary`. Focus `ring-2 ring-ring` with a `2px` offset. Disabled `bg-border text-muted-foreground`. Loading shows a `14px` monochrome spinner and disables pointer events. Error switches to the error surface.
* **Secondary:** `bg-muted text-foreground`, hover `bg-accent`.
* **Ghost / Icon:** `bg-transparent text-muted-foreground`, hover `bg-muted text-foreground`.
* **Quiet text button:** no border, no fill — `text-muted-foreground`, hover `bg-muted`. Used for preferences that are not guard states (mode, provider).

### 5.2 Inputs
* **Text / Password:** `bg-background text-foreground placeholder:text-muted-foreground` with a `1px --input-border` border, `rounded-md`. Hover `border-foreground`. Focus `border-ring ring-2 ring-ring`. Disabled `bg-sidebar text-muted-foreground`. Error: `border-destructive` + `11px` helper text below.
* **Floating Composer Container:** `bg-card border --input-border rounded-xl`. `focus-within` switches the border to the ring colour; the nested textarea renders without its own pill/outline and the outer surface takes the `2px --ring` outline via `.composer-surface:has(.composer-input:focus)` (with a `@supports not selector(:has(*))` `:focus-within` fallback). The native textarea keeps its implicit textbox semantics (no invalid `combobox` role on a multiline control) and uses `aria-autocomplete="list"`, `aria-controls` and `aria-activedescendant` for `/` and `@` listbox palettes, guards IME composition (`isComposing`/229), and the `!` hint reflects effective shell availability (deployment policy + mode + permission, including explicit unknown fail-closed state). `@file` mentions resolve the active mention at the caret (multiple mentions per line, Unicode and spaced filenames, nested paths); completed mention metadata is reconciled against the actual edit boundaries (the explicit selection edit range or the textarea input range inferred from input type/data/caret) and the old → inserted value before the new range is appended (preserving earlier/later valid mentions, rebasing shifted ranges, invalidating intersected/deleted ones, keeping independently completed identical mentions as separate range-valid entries, deduplicating overlapping ranges, clearing on clear/replace/submit and scoping to the composer/session). A completed selection closes its menu and is suppressed until a new `@` starts a new query, so Enter after selection submits and `Shift+Enter` always inserts a newline even with an active palette. Selecting `/next` completes the command and closes the palette without submitting; the next unmodified Enter submits exactly `/next` through the guarded submission path, and editing/clearing the command re-enables suggestions. While streaming, the submit button becomes a solid square Stop icon. The toolbar uses `@container/composer`: provider details collapse into a labelled icon trigger below `@2xl/composer`, and controls arrange into two intentional compact rows below `@lg/composer` while Send/Stop and the bordered permission selector stay visible and accessible. In **Chat Mode** the Build/Plan/Ask/Run `/next` dropdown and Permission selector are hidden, the placeholder is `Message the model…`, the hint is `/ commands · attach files or images`, `@` file / `#` skill / `!` shell triggers are disabled, and the slash palette offers only `/compact` and `/clear`; Attach files, Provider/Model/Reasoning Effort and Send/Stop remain.

### 5.3 Cards (Tool Execution, Diff, Telemetry)
* Default: `bg-card border --border rounded-lg overflow-hidden` (hairline only, no resting shadow; compact `--card-spacing: 16px`).
* Diff card states: loading, clean (`Working tree clean` only after a successful zero-file diff), changed/truncated, and error/unavailable with an explicit Retry. Stale workspace responses are discarded rather than painted over the new tab; a current response whose `workspace_id` does not match the requested workspace is rejected at the store boundary before `diff`/`diffLoaded` are published, producing a retryable unavailable/error state that never exposes another workspace's paths, branch, diff, snapshot or counts to the card, Files drawer, status bar or recovery controls. Shipping and discard require a current successful non-truncated review and are disabled while a refresh is pending or conflicting; the discard confirmation is bound to the workspace + snapshot that opened it and invalidates permanently on any refresh/snapshot/workspace/error change. Legitimate D5 shipping recovery stays available on a clean tree or failed preview refresh. A retryable pushed-branch recovery keeps its payload and Retry action (including across offline retries). A terminal non-retryable conflict preserves its failure explanation, branch name, full commit identity, safe PR link and any incomplete-rollback warning; it never replays the terminal payload or reinterprets the conflict as an unknown push. Incomplete rollback is a distinct checkout-safety state: it is displayed and persisted even when the server supplies no `commit_sha` (or no shipment identity at all), never fabricates identity, suppresses retry/payload even if the server returns `retryable: true` alongside `rollback: "incomplete"`, and blocks stale shipping/discard. Its explicit **Review current changes** action fetches a fresh preview and distinguishes five outcomes: failed/unavailable, clean zero-file preview, truncated preview (reduce the change set; never called clean), changed-but-incomplete without a usable snapshot, and complete non-truncated current preview with a snapshot (which supersedes recovery and restores editable review after workspace/current-review validation). Transient fresh-review outcomes are bound to the shared preview request that produced them: any newer independent preview refresh clears the stale outcome immediately without clearing recovery identity/warnings or enabling controls, and an older delayed response cannot overwrite a newer refresh or another workspace.
* Diff review is responsive to the available container width (`@container/diff`): fields stack below the container breakpoint, action rows stack deliberately, and long branch names wrap without orphaning `on`.
* Hover: `bg-muted`
* Focus: `ring-2 ring-ring` on the trigger
* Loading: a `--secondary` badge with a static `RUNNING` label and a pulsing dot
* Error: header border `--destructive`; badge switches to the error surface
* **Read-only tool rows (G6/G10):** compact `Read File` / `Search Code` / `List Files` / `Web Fetch` calls render as quiet flat inline rows — a small `text-royal-text` icon (`Globe` for `Web Fetch`), a neutral mono verb (`text-ink-secondary`) and a truncated mono target (`text-ink`, the fetched URL for `web_fetch`) — never a filled royal pill. Blocked or failed `Web Fetch` calls remain expandable with the `BLOCKED` / `ERROR` badge visible. Mutating `Edit File`, `Git Diff`, `Shell` cards and their `RUNNING` / `BLOCKED` / `EXIT` / `TRUNCATED` states stay unchanged.
* **Grouped exploration (G6/G10):** two or more consecutive completed, clean read-only calls (including clean `Web Fetch` calls) collapse into a hairline `<details className="rounded-lg border border-line bg-surface">` (collapsed by default, `CaretRight` summary with muted label + count + file/query preview); expanding renders each `ToolCallCard` in a `border-t border-line` row. Running, failed, blocked, truncated, mutating and non-tool parts remain individual in order.

### 5.4 Modals & Popovers
* Backdrop: opaque `--backdrop`. No blur.
* Modal: `bg-card border --border rounded-xl` with a bordered header, scrollable body and a `--sidebar` footer.
* Popover: `bg-card border --border rounded-lg`.
* Escape closes, focus is trapped inside, and focus returns to the control that opened it. Confirm buttons are disabled while loading. Radio menu items close on selection. Overlays register Escape handlers on a shared priority stack so the visually topmost active layer closes first (drawer < mobile sidebar < composer palette < Settings), while visible native/UI-SDK dialogs and menus own Escape themselves so lower drawers/Settings stay open; Settings yields to a nested confirm dialog, and inline provider/connect confirmations close first. The mobile sidebar remains open beneath Settings so Escape closes Settings first, then the sidebar.
* **Docked Document Canvas (G9):** a `SlideOverDrawer` at `width="document"` (`lg:w-[440px]`, overlay below `lg`) with presets (`PLAN.md`, `AGENTS.md`, `README.md`, `NOTES.md`), editable filename, `Preview` / `Edit` toggle, monospace `Textarea`, safe `MarkdownText` preview, and `Copy` (`Copied ✓`) / `Export .md` / `Clear` actions; empty preview copy reads `Click Send to Document on any reply or code block, or switch to Edit to write Markdown.`
* **Full-pane Settings & About (G5):** replaces the small Settings popup with a viewport-covering workspace (`fixed inset-0 h-dvh bg-canvas overflow-hidden`), a `48px` sidebar header with `← Back to app`, a left rail (`w-56`, `bg-sidebar`, search + categories) on desktop, a search + section picker below `sm`, and a scrollable content pane. Escape closes it (unless a nested confirm dialog is open; an open inline form or provider-removal confirmation closes first, returning focus to that provider's Remove trigger), focus is trapped in the real tab order (`tabIndex >= 0`, visible, not inert/disabled) and returns after close to the opening trigger or the visible mobile sidebar trigger. The mobile section picker mirrors the current search filter; when the filter excludes the active section the content pane shows a matching-section fallback instead of unrelated content, and search clears on close. Model refresh is guarded/deduplicated with partial-failure reporting, provider mutation labels distinguish default vs remove actions, mutation buttons guard overlaps, and API-key/PAT drafts are cleared from memory when Settings closes. The Appearance section keeps the E4 radio-group contract (Dark / Light / System, roving tab stop, immediate theme switch) with neutral tokens only.

### 5.5 Top Workspace Bar
* Container: `h-[44px] bg-sidebar border-b border-border px-2.5`
* Tab states: default `text-muted-foreground`; hover `bg-card text-foreground`; active `bg-background font-medium` with a `2px --primary` top accent bar (`border-t-2 border-cherry`, `rounded-b-md`); focus ring per §7.
* The VPS SSD readout is quiet plain mono text (`font-mono text-micro text-ink-secondary xl:flex`), never a bordered pill.
* Tabs are non-destructive: closing a tab removes it from the strip while the repository stays in the sidebar and reopens on selection. Reconciliation distinguishes intentionally closed known repositories (stay closed across refreshes) from newly discovered ones (open once); removing a repository never leaves the active workspace outside the open strip. When every tab was intentionally closed and a genuinely new repository is discovered, that newly opened repository becomes active (deterministic first in list order for multiple discoveries); an existing active selection stays stable when other new repositories appear. With every tab closed, the canvas distinguishes **No open workspace** from **No repositories yet**, and it never claims all tabs are closed while open tabs exist. The status bar reports the no-workspace state once. The active tab scrolls into view.
* When the bottom StatusBar is hidden (`!preferences.showStatusBar`), the top bar carries one compact `Shell disabled` dot + plain label; when the StatusBar is visible it owns that status so it never appears twice.
* The `tok/s` readout is plain mono text in the success colour, shown only while a run streams.
* In **Chat Mode** the repo tabs are replaced by a quiet `Chat Mode · no repo` mono badge while `+ Clone Repo` remains pinned outside the tab strip.

### 5.6 Status indicators
* A status is a `6px` dot (`h-1.5 w-1.5 rounded-full`) plus neutral text (`text-ink-secondary`) — never a filled chip. The dot carries the semantic colour (`bg-emerald-text`, `bg-amber-text`, `bg-crimson-text`).
* A command (like `/next`) is plain mono text.
* Telemetry readouts are plain mono text, not bordered pills.
* The StatusBar uses comfortable vertical padding (`py-0.5 leading-4`) inside its `h-7` frame so text never clips at the bottom edge; `Shell disabled`, `API OK` and `API DOWN` all use the dot + neutral label pattern.

### 5.7 Attachments (F0)

Attachment UI uses the existing tokens only — no blur, no glow, no translucency,
no new colour, and logical properties throughout (`ps-*`/`pe-*`, `ms-*`/`me-*`,
`text-start`). Every element implements the six states in §5.0.

**Composer attachment bar** (above the textarea, inside the floating composer):

* **Pick:** a quiet icon button (`bg-transparent text-muted-foreground`, hover
  `bg-muted text-foreground`) with an accessible name (`Attach files`). The file
  input is visually hidden, never the button.
* **Drag-and-drop:** while a drag is over the composer, the container switches to
  `border-focusring` with a `bg-elevated` inner hint (`Drop to attach`); it never
  uses a coloured wash or a glow. Dropping outside the composer is ignored.
* **Paste:** pasting an image into the textarea behaves exactly like a picked
  image; pasting text stays plain text.
* **Chips:** `bg-elevated border border-border rounded-md px-2 py-1 text-ui
  text-ink` with the filename truncated (`max-w-[160px] truncate`), a size
  readout in `text-micro text-ink-secondary`, and a remove button
  (`aria-label="Remove <name>"`). Image chips carry a `40px` thumbnail on
  `bg-card` with a `1px --border`.
* **Upload progress:** a solid `2px` bar in `--primary` on a `--border` track,
  plus `aria-live="polite"` status text. No shimmer, no gradient.
* **Processing:** the chip shows `text-micro text-ink-secondary` "Processing…"
  and **Send is disabled** until every attachment is `ready`.
* **Error:** the chip switches to `bg-error-bg border-error-border text-error-text`
  with a `Retry` button (`text-ui underline-offset-2`) and an `role="alert"`
  message naming the reason (too large, unsupported type, unreadable file).
* **Disabled / loading:** disabled keeps readable `text-ink-secondary`; loading
  shows the inline spinner, never a skeleton over the chip.

**Persistent attachment cards in `AgentFeed`:**

* `bg-card border border-border rounded-lg px-3 py-2` — filename (`text-ui
  text-ink truncate`), size (`text-micro text-ink-secondary`), type badge
  (`border-border bg-elevated text-ink-secondary`, sentence case).
* Image cards render an authorized preview from `GET /api/v1/attachments/:id/raw`
  at `max-h-48` with `object-contain`, on `bg-canvas`.
* Download is a quiet text button (`Download`), never the accent.
* **Unavailable attachment** (deleted, failed, or another session): the card
  stays in place with `text-ink-secondary` "Attachment unavailable" and no
  preview — history is never rewritten to hide it.
* Attachment cards are inert in the feed: they never use cherry or royal, which
  stay reserved for their §2.1 roles.

**`Attachments` group in `VpsFilesDrawer`:**

* A section header (`label-micro`) above a list of `bg-card border border-border
  rounded-md` rows with filename, size and an authorized preview/download action.
* Empty state: `text-ink-secondary` "No attachments in this session".
* This group lists session attachments; it is **not** part of the workspace
  changed-files list, because attachments never enter `/workspaces/<slug>`.

### 5.8 Toasts
* Position bottom-right (`bottom-5 right-5`), `z-50`, `rounded-lg px-3.5 py-2 text-[12px]`.
* `error` / `warning` use `role="alert"`; `success` / `info` use `role="status"`.
* Error: `--error-bg` fill with `--error-border` border and `--error-text` text. Success uses the success family.

### 5.9 IDE Status Bar (G5)
* A `28px` (`h-7`) footer bar (`border-t border-line bg-sidebar px-2.5 font-mono text-micro text-ink-secondary`) pinned below the canvas; hidden when Settings → Preferences disables **Show bottom IDE status bar**.
* Left: `● session streaming` (`text-emerald-text`) or `● ready` (`text-ink-secondary`), `workspace@branch` (truncated), and a `N changed` quiet button that opens the VPS Files drawer.
* Right: shell status from the effective composer mode + confirmed permission (`Shell disabled`, `Shell unavailable`, or the effective block such as `Shell off in Plan`/`Shell read-only`), the active permission label, `tok/s`, `API checking…`/`API OK`/`API DOWN` (`text-emerald-text`/`text-crimson-text`), and a quiet `Settings / About` trigger. Health, workspace list and system capability each use latest-request protection so an older success cannot overwrite a newer failure/disabled/unknown result and a stale failure cannot erase a newer success; offline marks health unavailable and capability unknown (fail closed), and reconnect rechecks both. The changed-files shortcut shows `diff loading…`/`diff unavailable` rather than `0 changed` until a current diff succeeds.
* In **Chat Mode** the bar avoids fake repo branch, changed-files and `Workspace Jail` status: it shows `● ready`/`● live`, `Chat Mode (no repo)`, `tok/s`, `API OK` and `Settings / About`.
* All controls are real buttons with the §7 focus ring; status is text plus a `6px` dot, never a filled chip.

### 5.10 Code Blocks & File Preview (G5)
* **Fenced code blocks:** bordered `bg-canvas` container with a language pill (`border-line bg-elevated text-ink-secondary`), `Copy` / `Copied ✓` button (`aria-label="Copy code"`), line numbers (`select-none`, `aria-hidden`, `text-ink-secondary`), and syntax tinting via the approved tokens above. No `dangerouslySetInnerHTML`.
* **Wrap preference:** when **Wrap code blocks** is on, code and diff lines use `whitespace-pre-wrap break-words`/`break-all` inside the scroll container; otherwise wide code scrolls horizontally inside its own `overflow-x-auto` box so the page never widens.
* **VPS Files drawer preview:** collapsible directory/file tree (`<details>/<summary>`, caret rotates, `data-file-tree`), click a file to fetch `GET /api/v1/workspaces/:id/file?path=...`; read-only line-numbered preview with `Copy` and `Insert @path in prompt`, a loading spinner, crimson `role="alert"` errors, and a `text-amber-text` note when truncated at 500 lines / 50 KB.

### 5.11 Preferences & Repository Removal (G5)
* **Preferences** (`localStorage` key `mothership.preferences`, guarded like `theme.ts`) control real UI: timeline width (`Comfortable` `max-w-[960px]` / `Wide` `max-w-[1200px]`), persisted resizable sidebar width (`180–380px`, default `240px`), wrap code blocks, collapse long assistant messages (with `Show full message` / `Show less`), expand diff viewer automatically, show bottom IDE status bar, show Welcome Tour on startup, default composer mode (`Build`/`Plan`/`Ask`) and default reasoning effort.
* **Remove repository:** confirmation dialog (`max-w-md`) naming the repo, explaining sessions/history are soft-deleted, an optional checkbox **Also delete repository files from /workspaces**, `Cancel` and crimson `Remove Repo` buttons; errors use `role="alert"` and a crimson toast. Available from WorkspaceDetails and Settings → Projects.

---

## 6. Page Layouts

### 6.1 Single-Admin Login Screen (`/login`, G8 Option A split screen)
Responsive two-column split (`grid min-h-dvh bg-canvas p-4 sm:p-6 lg:grid-cols-2 lg:p-8`):
1. **Left Showcase Panel (Option A login-only exception):** rounded frame
   (`rounded-2xl border border-cherry-border`) with the **static**
   `.login-showcase-mesh` obsidian-to-cherry studio backdrop (`#111215`,
   `#2b1219`, `#8e132d`; pure CSS, no drift animation, no `color-mix(`/blur),
   decorative horizontal ruler ticks on both edges, and the single
   `MothershipMark` + `Mothership Code` lockup. An interactive 3D WebGL `cobe`
   globe (`Globe` in `apps/web/src/components/ui/globe.tsx`) is sized
   responsively (`280px` mobile, `360px` `sm`, `400px` `lg`) and is the one
   living visual on the panel: bright silver-white sphere (`dark: 0`, `diffuse:
   0.4`, `mapBrightness: 1.2`, `baseColor [0.96, 0.97, 0.99]`, `glowColor
   [0.92, 0.94, 0.98]`) with Mothership Cherry markers (`markerColor
   [0.91, 0.22, 0.36]`), crisp global node markers (Tokyo, Mumbai, N. Virginia,
   Frankfurt, Singapore, São Paulo, London, Sydney), horizontal pointer-drag
   rotation, paused idle spin under `prefers-reduced-motion: reduce` with manual
   drag still active, and a guarded no-WebGL fallback. A quiet `"Code"` wordmark
   (`font-semibold`, `text-[#F2F4F7]`, subtle hairline, `animate-fade-in`) sits
   centered above the globe rim — no gradient shimmer, drop-shadow or negative
   tracking. Below it: display headline `Ship code from any browser`
   (`text-page-title sm:text-3xl font-semibold`), subtitle `Self-hosted AI coding
   workspace on your VPS with path-jailed tools, Nexus Auto vision, and one-click
   GitHub PRs.`, and a quiet left-aligned mono capability strip
   (`font-mono text-micro text-[#F2F4F7]`, `Workspace Jail · Nexus Auto Vision ·
   Git Diff & PRs · Isolated Shell · @file & /compact`) above a subtle hairline
   (`border-b border-line pb-3`), replacing floating pill chips. Beneath the
   strip, a quiet `text-micro text-[#A3AAB4]` legal note reads: `Nexus Auto is a
   trademark of Fireworks AI, Inc. Used for API integration attribution;
   Mothership Code is an independent project.` Bright text uses
   `text-primary-foreground` / `#F2F4F7`, never `text-white`.
2. **Right Auth Panel:** centered on solid `bg-canvas` inside `max-w-[380px]`
   with heading `Welcome to Mothership Code!`, tagline `"Find your vibe. Ship your
   code."`, `Super User Sign in!` label, and mono host domain directly beneath (no
   duplicate logo), then a solid `bg-surface border border-line rounded-xl p-6`
   form containing the single `Super Password` input (`rounded-md`, matching
   `Button`), inline validation/401/429/network `role="alert"` errors using
   `text-micro`, full-width cherry `Sign In` button (loading `Signing in…`), and
   footer note `Self-hosted VPS · HTTP-only JWT session`. Real single-admin auth
   only — no fake OAuth buttons.
3. **Mobile (`390px`):** the columns stack with a compact showcase header above
   the form and zero horizontal overflow.

### 6.2 Main Agent Workspace (`/`)
Strict 5-zone full-viewport (`h-screen w-screen overflow-hidden`) shell:
1. **Top Horizontal Workspace Tab Bar (`44px`):** Sidebar toggle, brand mark, VPS SSD indicator from `GET /api/v1/system`, horizontally scrollable repo tabs with close (`×`), `+ Clone Repo` trigger, and a `tok/s` readout shown only while streaming.
2. **Left Resizable Collapsible Sidebar (`240px` default, `180–380px`):** `Home`, live `Search sessions...`, `Automations` with a quiet `/next` label, and directly below it a two-button **Code Mode / Chat Mode** switcher (`Code`/`Chats` icons, `aria-pressed`). Code Mode shows `New session` (`border-line bg-surface hover:border-line-strong hover:bg-elevated`) and the `VPS Projects` accordion with nested Code sessions (active `Home`/session rows use `bg-elevated font-medium text-ink border-s-2 border-cherry`; active project summaries use `text-ink font-medium`; `plan` is quiet mono `text-royal-text`). Chat Mode shows `+ New chat` (works with zero cloned repositories when a provider exists) and a flat `Chat Sessions` list with relative timestamps and a compact model badge; empty copy is `No chat sessions yet.` / `No chats match that search.` A footer holds the `/workspaces` mount path plus a `Docker OK` status dot. Every session row in both `VPS Projects` and `Chat Sessions` is a `group/session` flex row with a sibling `Trash` delete button (`aria-label="Delete <title>"`, `title="Delete session"`, hover/focus reveal on desktop and always visible below `lg`); clicking it opens a solid `Delete session?` confirmation dialog naming the session, explaining soft-delete + attachment purge, with `Cancel` and a crimson `Delete session` button with `CircleNotch` spinner, guarded against closing mid-request. A desktop-only trailing-edge separator (`role="separator"`, `180..380`) resizes and persists the width with RTL-aware pointer drag, keyboard arrows (`±16px`, `Home`/`End`) and double-click reset to `240px`; below `lg` the sidebar remains an off-canvas drawer.
3. **Full-Width Agent Execution Canvas (`flex-1`):** Sub-header (`44px`) with the project/session breadcrumb, `...` session actions menu, the circular Context Usage Ring, **`Export .md`** transcript download (visible when a session exists, `aria-label="Export chat as Markdown"`), the VPS Files drawer toggle in Code Mode or **Document** toggle in Chat Mode (`aria-label="Toggle document canvas"`), and a compact **Setup Provider** button (`Cpu` icon + label visible at `@2xl/canvas`, `aria-label="Setup provider"`). The provider/model/effort readout stays in the bottom composer rather than duplicating in the sub-header. In **Chat Mode** the canvas is unlocked and repo-free: an active chat session renders the `web_fetch`-only streaming canvas with no `DiffViewerCard`; otherwise `ChatModeWelcome` shows `Start New Chat`, `Open Document Canvas` and quick starts (`Draft a PLAN.md`, `Draft an AGENTS.md`, `Compare reasoning`). Below it a scrollable feed centred at `max-w-[960px]` (**Comfortable**) or `max-w-[1200px]` (**Wide**) with symmetric `px-6 sm:px-8` spacing, quiet read-only tool rows, collapsed grouped exploration batches (hairline `<details>`, summary + preview, expandable to `border-t border-line` rows), collapsible Shell cards, `Edit File` badges, summaries, long assistant messages collapsed with `Show full message` when the preference is on, and collapsible `Changed files` diff cards (auto-expanded per preference) with a **Commit & Open PR** button in Code Mode. While `useChat()` is `submitted`/`streaming`, a solid `AgentActivityIndicator` strip at the bottom of the feed derives `Thinking…` / `Working…` / `Writing…` from the trailing assistant parts (with the running tool verb and an animated orbital + 3-bar telemetry pulse, royal for thinking/working and cherry for writing, paused under reduced motion) and vanishes when the run completes. **G8 smart sticky auto-scroll** (`apps/web/src/lib/auto-scroll.ts`): the canvas stays pinned to the bottom during streaming tokens, tool-card/activity growth and the post-completion diff refresh (via coalesced `requestAnimationFrame` + `ResizeObserver`), lands at the bottom after the run settles, and disengages when the operator scrolls more than `80px` from the bottom. While disengaged above a scrollable conversation, a centered solid floating pill (`bottom-3 start-1/2 -translate-x-1/2 rtl:translate-x-1/2`, `rounded-full border border-line bg-surface px-3 py-1.5 text-ui text-ink shadow-popover`, `ArrowDown` icon, `aria-label="Scroll to latest response"`) jumps back to the bottom (smooth unless reduced motion) and re-engages follow. WorkspaceDetails adds **Remove Repo** with the purge confirmation.
4. **On-Demand Right Drawers (docked `lg+`, overlay below `lg`):**
   * **Context & Telemetry Inspector (`360px`):** metric grid, raw message log, `Export JSON`, and **Compact** action (spinner while summarizing into a continuation session).
   * **VPS Files & `PLAN.md` Drawer (`340px`):** collapsible workspace file tree (5 levels) with read-only line-numbered preview, `Copy`, `Insert @path in prompt`, `Changed on VPS` list, `Attachments` (quiet `Loading attachments…` line) and the `/next` slice queue — all four sections separated by `border-t border-line pt-3` hairlines, with the queue on a neutral `mt-4 rounded-lg border border-line bg-card p-3` card (never a royal surface).
   * **Document Canvas (`440px`, Chat Mode):** docked in-flow on `lg+`, overlay below `lg`, with Markdown `Preview` / `Edit`, filename presets, safe filename input, `Copy`/`Copied ✓`, `Export .md` and `Clear`; assistant text and Markdown code blocks expose `Send to Document` to write the draft and open this drawer.
   * On `lg+` drawers are static flex children inside the workspace row (`border-s border-line bg-sidebar`, no shadow) so the canvas stays symmetrically centred between open panels; below `lg` they remain anchored overlay drawers with `max-lg:shadow-drawer`. Switching to Chat Mode closes the Files drawer; switching to Code Mode closes the Document drawer.
5. **Floating Bottom Composer (`max-w-[960px]` / `max-w-[1200px] mx-auto`, `px-6 sm:px-8`, `@container/composer`):** removable context chips, an auto-growing textarea supporting keyboard-navigable `@file` mention and `/` command popovers (`bg-popover border-border` above the composer), `#` skills and an honest `! shell (disabled)` hint when D2.1 disables shell execution, plus a bottom toolbar where only the **VPS SSD Permission** pill is bordered. Provider/model/effort details collapse into a labelled icon trigger below `@2xl/composer`; below `@lg/composer` controls form two intentional compact rows while Send/Stop and the permission selector remain visible. The sub-header responds to the central canvas container (`@container/canvas`): workspace/session breadcrumb stays visible, the **Setup Provider** label collapses to its icon below `@2xl/canvas`, and Context/Files or Document/session actions stay reachable independent of the viewport width. **Jump to latest** lives in normal flow between the scroll area and composer rather than overlaying review fields/actions. In **Chat Mode** the composer hides the coding mode dropdown and Permission selector, disables `@`/`#`/`!` triggers, limits slash commands to `/compact` and `/clear`, and keeps Attach files, Provider/Model/Reasoning and Send/Stop.
6. **Bottom IDE Status Bar (`28px`, toggleable):** live/ready dot, `workspace@branch`, changed-files shortcut, shell/permission status, `tok/s`, API health and `Settings / About`, using 6px semantic dots + neutral labels per §5.6 and `py-0.5 leading-4` so text never clips.
7. **Full-Pane Settings & About (overlay workspace):** replaces the Settings popup; sections Preferences, Appearance, Shortcuts, Providers (connected keys + popular `+ Connect` presets), Models (live browser with Search/All/Free/Paid/Refresh/badges/default), Projects (search, PLAN badge, PAT add/rotate, `+ Clone Repo`, remove), Server & Security and About (`MothershipMark` theme-aware `/mothership-logo.png` Light / `/mothership-logo-dark.png` Dark, Version 1.0.0, stack, Buildathon credit, domain/GitHub/Docs links, Replay Welcome Tour, Maintainer & Agentic AI Builder card, Native AI Gateway card, and a hairline-separated Fireworks Nexus trademark/copyright attribution note).

### 6.3 Modals
* **Shared bordered-header pattern:** dialogs with a hairline header row (`ModelProviderModal`, `WelcomeTourDialog`, `CloneRepoModal`) pass `showCloseButton={false}` to `DialogContent`, render `DialogHeader` as a `flex flex-row items-center justify-between gap-2 border-b border-border px-4 py-3` row, and place `<DialogClose render={<Button variant="ghost" size="icon-sm" aria-label="Close" />}><X aria-hidden="true" /></DialogClose>` inside the header so the close control stays vertically centered above the hairline.
* **Welcome & Feature Tour (`max-w-lg`):** five-card first-login tour with Previous/Next, `1 / 5` step indicator, Skip, and Get Started / Clone Your First Repo; reopenable from Settings → Product Tour and WorkspaceDetails.
* **Provider & Model Selector (`max-w-2xl`):** search bar filtering grouped providers, with a `208px` right column for Reasoning Effort and model capabilities, an `All` / `Free` / `Paid` segmented filter with counts under search, a **Refresh** action with spinner on configured providers, a subtle `Vision` badge plus `Free`/`Paid` pricing badges on models, and a collapsible **+ Add Provider** form (name, base URL, default model, optional encrypted API key, default toggle). The right rail summarizes **Reasoning** (`Supported` + API-advertised levels, `Model-managed`, or `Unverified`), **Model Capacity** (`1M context`, `128k context`, `Router-managed`, or `unavailable`), and **Supported Inputs** (`Text`, `Image`, `Tools` neutral pills with `Text` fallback), subtly marking API-advertised reasoning levels. The body scrolls inside the `90dvh` dialog so fields and actions stay reachable at 320px, short heights and 200% zoom; long model names/identifiers truncate with titles and focus returns to the trigger after close. Unconfigured providers collapse to their clickable header and `Add an API key below to load models` note — no placeholder models are shown before a key is saved.
* **Clone GitHub Repo Modal (`max-w-md`):** repository URL, optional encrypted PAT, `Cancel` and `Clone to /workspaces`.
* **Remove Repository Dialog (`max-w-md`):** names the repository, explains soft-deletion of sessions/history, checkbox **Also delete repository files from /workspaces**, `Cancel` and crimson `Remove Repo` with loading state; errors show `role="alert"`.
* **Full-Pane Settings & About:** see §5.4 — viewport-covering workspace with `← Back to app`, searchable left rail, responsive mobile section picker, and Escape/focus return.
* **VPS Files drawer sections:** hairline-separated `Workspace Files`, `Changed on VPS`, `Attachments`, and neutral `PLAN.md Queue` card; grouped read-only exploration lives in the feed as described in §5.3.
* **Document Canvas (G9, Chat Mode):** `SlideOverDrawer` titled `Document Canvas` at `440px` on `lg+`, presets `PLAN.md` / `AGENTS.md` / `README.md` / `NOTES.md`, editable filename, `Preview` / `Edit` segmented toggle, monospace `Textarea`, safe `MarkdownText` preview, and `Copy` / `Export .md` / `Clear` footer actions.

### 6.4 About & attribution
The About section keeps its centered `MothershipMark`, Version 1.0.0, stack, Buildathon credit, domain/GitHub/Docs links, and Replay Welcome Tour, followed by two solid matte `rounded-xl border border-line bg-card p-4` cards:
1. **Maintainer & Agentic AI Builder:** `/zvirox-logo.png` (280px transparent PNG, `h-9 w-auto object-contain`), `Prakashpuri Gauswami (@zvirox)`, the cybersecurity/SOC/agentic-builder/Gujarat subtitle, the concise Zvirox open-source bio, and quiet links to `zvirox.in`, `https://github.com/zvirox`, `mailto:info@zvirox.in`, and `mailto:zvirox@proton.me`.
2. **Native AI Gateway:** framed `/climin-logo.png` (256×256 PNG on `bg-[#FFFFFF]` inside `rounded-md border border-line p-1`), `Climin AI Gateway` / `climin-ai-gateway`, the unified TypeScript inference gateway/billing/model-qualification description, and `https://github.com/climin-ai`.
A hairline-separated footer carries the Fireworks Nexus trademark/attribution note plus `© 2026 Mothership Code`; no emojis, gradients, or glows are used.

---

## 7. Accessibility

* **Contrast (WCAG AA minimum):** `4.5:1` for body and UI text, `3:1` for large text, icons, interactive borders and focus rings. Verified numerically, not by eye: every token pair in §2.7 is asserted by `apps/web/src/lib/__tests__/theme-tokens.test.ts`, which resolves the declared OKLCH/HEX values and composites alpha in sRGB the way the browser does. `--text-muted` is decorative only and is never used for text that carries information.
* **Token-level vs component-level.** The token contract is verified. A component that renders a token below its threshold is a component defect, tracked in E3 — the two must not be conflated when reporting accessibility.
* **Focus Rings:** always visible, `2px` with a `2px` offset, `--ring` colour. Never `outline: none` without a replacement.
* **Keyboard Navigation:** `Tab` moves Top Bar → Sidebar → Sub-Header → Feed → Composer. `Enter` submits the composer (after a completed mention selection, Enter submits rather than reopening the palette); `Shift+Enter` inserts a newline. `Escape` closes the visually topmost overlay (palette, native menu/dialog, Settings, drawer, mobile sidebar) and restores focus appropriately; IME composition never submits. `Ctrl+K` focuses session search.
* **Screen Readers & Semantics:** native `<button>`, `<details>/<summary>`, `<aside>` and `<main>`. Streaming output uses `aria-live="polite"`; error toasts use `role="alert"`. Only **one** element announces a given failure: ship/offline failures use the toast as the single live owner (persistent recovery text and rollback warnings are non-live and not duplicated), while fresh-review failures/outcomes use one inline alert/status with duplicate preview-error and truncation surfaces suppressed; transient fresh-review messages are request-bound and disappear after an independent preview refresh.

---

## 8. Right-to-Left

`components.json` declares `"rtl": true`, so components generated by the shadcn CLI emit logical properties and mirror correctly.

Hand-written components follow the same rule:
* Use logical properties: `ps-*`/`pe-*`, `ms-*`/`me-*`, `start-*`/`end-*`, `text-start`, `border-s`/`border-e`.
* Never use `ml-*`, `mr-*`, `pl-*`, `pr-*`, `left-*`, `right-*`, `text-left` or `text-right`, except for a centring pair like `left-1/2 -translate-x-1/2`, which is direction-neutral.
* Mirror directional icons only; keep media controls and objects as they are.

---

Part of the design system follows [unslop by @heydamir](https://x.com/heydamir) (CC BY 4.0) for its label-case, icon and badge rules.

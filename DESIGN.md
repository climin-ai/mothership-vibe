# DESIGN.md — Mothership Vibe UI Design System

* **Product:** Mothership Vibe — Linux desktop AI coding agent with a multi-agent force ([climin-ai/mothership-vibe](https://github.com/climin-ai/mothership-vibe))
* **Source of truth for scope:** `PRD.md`. Where PRD.md and this file conflict, PRD.md wins and this file is updated.
* **UI Stack:** React + Vite + Tailwind CSS 4 + shadcn-style wrappers over **UI SDK** ([ui-sdk.dev](https://ui-sdk.dev/): `@ui-sdk/core`, `@ui-sdk/react`) + `@ai-sdk/react` (`useChat`) — rendered inside the Tauri 2 WebKitGTK window
* **Default Theme:** Dark Mode (Light Mode supported via CSS variables; System follows `prefers-color-scheme`)
* **Strict Rule:** Every UI screen, component, and state built for Mothership Vibe **MUST** follow this file strictly. Do **not** invent new colors, fonts, shadows, or radii outside this specification. **No neon glows, no neon colors, and no glassmorphism (`backdrop-blur` or frosted overlays) are permitted anywhere.** Surface colors stay solid and opaque. Raw values live only in the token layer (§2).

---

## 1. Brand Feel & Design Principles

### Brand Feel
**Mothership Vibe** feels like a **precision-engineered mission-control terminal built for the Linux desktop**: matte, quiet, solid, and authoritative. It draws from the utilitarian clarity of Linear and OpenCode — near-black surfaces, crisp hairlines, a cherry-red primary accent, a restrained royal-blue secondary accent that marks tools, permissions, plans and the Force, and monospace telemetry that puts the agent's live work front and center. It is a native app, not a website: no login screen, no marketing chrome — it opens straight into your folders and your agent canvas.

### 3 Core Design Principles
1. **Solid & Matte, Never Flashy:** Surfaces are opaque near-blacks separated by `1px` hairlines. Zero neon, zero gradient washes, zero frosted glass. Hierarchy comes from surface elevation, typography, and the two brand accents used sparingly. Borders and elevation do the work; shadows belong to floating layers only.
2. **Execution First, Chrome Second:** The full-width Agent Execution Canvas is the hero. Navigation, telemetry, file trees and the Force panel stay compact or live in on-demand drawers; on desktop (`lg+`) right drawers dock in-flow and the left sidebar resizes without stealing focus from the canvas.
3. **Explicit State & Safety:** The agent runs real commands on your machine and the Force runs several agents at once. Every destructive action, permission level, sandbox layer, worker state (idle, working, waiting, done, failed, stopped) and tool state (running, passed, failed, blocked, truncated, aborted) must be unmistakable through colour-coded badges, plain-text labels, and clear keyboard-accessible controls. Nothing merges or deletes without an explicit user action.

---

## 2. Color Palette

The palette is the **Mothership theme**: the charcoal/grey neutral ramp carries the chrome, cherry red is the primary accent, royal blue is the fixed secondary accent, and three semantic families carry meaning. Every colour is a CSS custom property; components reference tokens, never raw values.

### 2.1 Rule: two brand accents, semantic colour only where it means something

* **Chrome stays neutral.** Backgrounds, surfaces, borders and text are the charcoal / grey ramp. A screen whose *surfaces* read red, blue or green has gone too far.
* **Cherry red is the primary accent.** It marks the primary action (`Send`, `Stop`, `Commit & Open PR`, `Open Folder`) and the one number that matters. It appears once or twice per screen.
* **Royal blue is a restrained secondary accent** with a fixed job: tool badges, permission indicators, `/next` and plan indicators, diff hunk headers, the **Force** indicator / coordinator badge, and the selected state in the reasoning-effort list. It never becomes a general surface colour, a secondary button, or a card background.
* **Semantic colour carries meaning only:** green for a passing check / success / done, amber for a file edit / warning / waiting, red for a failure / error / blocked. Never decoration.
* **Icons take a text role** (`--muted-foreground` or `--text-muted`), never the accent, unless the colour carries meaning: a diff line, a passing check, a failed command. An amber pencil next to every file edit is decoration; an amber `M` in a changed-file list is information.
* **Syntax tinting** reuses the approved semantic tokens only — keywords `text-royal-text`, strings `text-emerald-text`, numbers `text-amber-text`, comments `text-ink-secondary`, plain code `text-ink`. No new HEX, opacity modifier, blur or translucency is introduced.

### 2.2 Dark Mode (default)

| Role | Token | HEX | Measured | Usage |
| :--- | :--- | :--- | :--- | :--- |
| Background (Base) | `--background` | `#0A0B0D` | — | Canvas, terminal output, diff base |
| Surface (Card) | `--card` | `#16181D` | — | Composer, tool cards, modals, inputs |
| Surface (Elevated) | `--muted` / `--accent` / `--secondary` | `#1C1F26` | — | Hover states, secondary buttons, active tabs |
| Sidebar / Navbar | `--sidebar` | `#111215` | — | Top bar, left sidebar, drawers, status bar |
| Popover | `--popover` | `#16181D` | — | Menus, dialogs, composer palettes |
| Border (Default) | `--border` | `#23262E` | hairline | Dividers and resting card borders |
| Border (Strong) | `--input-border` | `#67787C` | `3.85:1` on card | Interactive input boundaries |
| Input Fill | `--input` | `#2A2E36` | `1.30:1` | `bg-input/50` tint inside generated inputs |
| Primary | `--primary` | `#8E132D` | white `9.21:1` | Primary CTAs, Send/Stop, active tab underline |
| Primary Hover | `--sidebar-primary` | `#A81837` | white `7.37:1` | Primary button hover |
| Primary Surface | `--primary-surface` | `#2B1219` | text `5.12:1` | Active chips, diff deletions |
| Primary Text | `--primary-text` | `#E85A76` | `5.77:1` on base | Cherry text on dark surfaces |
| Royal Surface | `--royal-surface` | `#15233D` | text `6.44:1` | Tool badges, permission pills, `/next`, Force badge, hunk headers |
| Royal Border | `--royal-border` | `#254173` | — | Badge edge |
| Royal Text | `--royal-text` | `#7BA7F0` | `8.09:1` on base | Badge and indicator text |
| Text Primary | `--foreground` | `#F2F4F7` | `17.87:1` | Headings, active labels, body copy |
| Text Secondary | `--muted-foreground` | `#A3AAB4` | `8.41:1` | Labels, metadata, descriptions |
| Text Muted | `--text-muted` | `#6F7783` | `4.35:1` | **Decorative only** — never meaningful text |
| Ring (Focus) | `--ring` / `--sidebar-ring` | `#8B939D` | `6.34:1` | Focus rings and the context ring |
| Destructive | `--destructive` | `#FF6467` | `6.81:1` | Failures, validation errors |
| Backdrop | `--backdrop` | `#000000` | — | Opaque modal backdrop |

### 2.3 Light Mode (explicit choice)

The same brand identity on a light foundation. The cherry reds carry over unchanged — white on `#8E132D` is `9.21:1` — while the surfaces, the royal accent and the neutral text ramp have accessible light equivalents. Every token the dark theme defines is defined here too, so nothing inherits a dark-only value. `--radius` is theme-independent and is declared once on `:root`.

| Role | Token | HEX | Measured |
| :--- | :--- | :--- | :--- |
| Background | `--background` | `#FFFFFF` | — |
| Foreground | `--foreground` | `#090B0C` | `19.71:1` |
| Card | `--card` | `#FFFFFF` | `19.71:1` foreground |
| Popover | `--popover` | `#FFFFFF` | `19.71:1` foreground |
| Primary | `--primary` | `#8E132D` | white `9.21:1` |
| Primary Foreground | `--primary-foreground` | `#FDF2F4` | — |
| Primary Hover | `--sidebar-primary` | `#A81837` | white `7.37:1` |
| Secondary / Muted / Accent | `--secondary`, `--muted`, `--accent` | `#F1F3F3` | neutral |
| Secondary / Accent Foreground | `--secondary-foreground`, `--accent-foreground` | `#161B1D` | `15.61:1` |
| Muted Foreground | `--muted-foreground` | `#617174` | `5.13:1` base, `4.61:1` muted, `4.91:1` sidebar |
| Destructive | `--destructive` | `#E7000B` | `4.76:1` |
| Border | `--border` | `#DCE0E2` | hairline |
| Input Fill | `--input` | `#EBEDEE` | `1.17:1` |
| Border (Strong) | `--input-border` | `#6B7375` | `4.83:1` on card |
| Ring | `--ring` / `--sidebar-ring` | `#49585C` | `7.38:1` base, `7.07:1` sidebar |
| Sidebar / Navbar | `--sidebar` | `#F9FAFA` | `19.00:1` foreground |
| Sidebar Foreground | `--sidebar-foreground` | `#090B0C` | — |
| Sidebar Accent | `--sidebar-accent` | `#F1F3F3` | `15.61:1` foreground |
| Sidebar Border | `--sidebar-border` | `#DCE0E2` | hairline |
| Primary Surface | `--primary-surface` | `#FDF0F3` | text `8.30:1` |
| Primary Text | `--primary-text` | `#8E132D` | `9.21:1` on base |
| Royal Surface | `--royal-surface` | `#EAF1FC` | text `7.68:1` |
| Royal Border | `--royal-border` | `#93B2E8` | decorative edge |
| Royal Text | `--royal-text` | `#1C4A8C` | `8.72:1` on base |
| Text Muted | `--text-muted` | `#859295` | `3.22:1` — **decorative only** |
| Backdrop | `--backdrop` | `#FFFFFF` | opaque canvas colour |

### 2.3.1 Input fill vs interactive boundary

`--input` and `--input-border` are deliberately two tokens:

* `--input` is the **fill tint**. Generated primitives paint `bg-input/50`, so this value must stay light enough to keep text and placeholders readable.
* `--input-border` is the **boundary**, mapped to `line-strong`, and carries the `3:1` requirement. Dark `3.85:1`, light `4.83:1`.

### 2.4 Semantic extensions

Three semantic families are defined so status is never conveyed by the accent alone:

| Family | Dark `bg` / `border` / `text` | Light `bg` / `border` / `text` |
| :--- | :--- | :--- |
| Success | `#0F2920` / `#1D5441` / `#34D399` | `#E6F6F0` / `#A7E3CE` / `#0F6E4E` |
| Warning | `#2B1E0A` / `#664615` / `#F59E0B` | `#FEF4E5` / `#F7D49C` / `#9A5B06` |
| Error | `#2D0E14` / `#7F1D1D` / `#F87171` | `#FDECEC` / `#F5B7B7` / `#B42318` |

Diff line colours, identical in both themes and driven by semantic tokens: addition `--success-bg` / `--success-text`; deletion `--primary-surface` / `--primary-text`; hunk header `--royal-surface` / `--royal-text`.

Force worker status colours: idle `--muted-foreground` dot · working `--royal-text` dot · waiting `--amber-text` dot · done `--emerald-text` dot · failed `--crimson-text` dot · stopped `--text-muted` dot. Always dot + plain label (§5.6).

### 2.5 Vocabulary alias

Project aliases resolve to the same variables, so both vocabularies work:

| Project alias | Resolves to |
| :--- | :--- |
| `base`, `canvas`, `surface`, `elevated` | `background`, `background`, `card`, `muted` |
| `sidebar` | `sidebar` |
| `line`, `line-strong` | `border`, `input-border` |
| `ink`, `ink-secondary`, `ink-muted` | `foreground`, `muted-foreground`, `text-muted` |
| `cherry`, `cherry-hover`, `cherry-surface`, `cherry-text`, `cherry-border` | `primary`, `sidebar-primary`, `primary-surface`, `primary-text`, `primary` |
| `input` (fill) | `input` — the tint inside generated inputs, not the boundary |
| `royal`, `royal-border`, `royal-text` | `royal-surface`, `royal-border`, `royal-text` |
| `emerald-*`, `amber-*`, `crimson-*` | success, warning, error families |

### 2.6 Appearance contract (Dark / Light / System)

| Appearance | How it resolves | When it applies |
| :--- | :--- | :--- |
| **Dark** *(default)* | `.dark` on `<html>` | Always on a first visit — `apps/web/index.html` ships `class="dark"`, so the first paint is dark **even when the OS prefers light** |
| **Light** | no `.dark`; `:root` wins | Only when the user explicitly selects Light |
| **System** | follows `prefers-color-scheme` | Only when the user explicitly selects System |

Rules:
1. **No flash of the wrong theme.** Dark is the markup default.
2. **`color-scheme` follows the theme.** `:root` declares `light`, `.dark` declares `dark`.
3. **Both themes define every token.** A missing declaration is a bug, not a fallback. `--radius` is declared once on `:root`.
4. **One component tree.** Appearance is expressed only through CSS custom properties.
5. **Solid surfaces only.** No appearance introduces translucency, blur, gradients or glows.
6. **The accents do not move.** Both themes keep the same cherry red and royal blue; only the neutral ramp and the accessible variants of surface/text roles differ.

### 2.7 Measured contrast outcomes

Measured from the resolved sRGB values with WCAG 2.x relative luminance; alpha composited in gamma-encoded sRGB (as browsers do). Asserted by the theme-token tests in `apps/web/src/lib/__tests__/theme-tokens.test.ts`.

| Pair | Was | Now |
| :--- | ---: | ---: |
| Light focus ring / background | `2.44:1` | `7.38:1` |
| Light interactive boundary / card | `1.25:1` | `4.83:1` |
| Dark interactive boundary / card | `1.58:1` | `3.85:1` |
| Light secondary text / sidebar | `4.45:1` | `4.91:1` |
| Light secondary text / muted | `4.15:1` | `4.61:1` |
| Light diff hunk header | `4.19:1` | `7.68:1` |
| Dark primary hover / white text | `3.76:1` | `7.37:1` |
| Light primary hover / foreground | `4.10:1` | `7.37:1` |
| Focus indicator painted at 30% alpha | `1.59:1` light / `1.63:1` dark | full `--ring`, 2px with 2px offset (`7.38:1` / `6.34:1`) |
| Inputs rested at `border-transparent bg-input/50` | `1.17:1` light / `1.30:1` dark | solid `border-input-border` on solid `--background` fill |
| Popover/dropdown at `bg-popover/70` behind blur | translucent + blurred | solid `--popover` with `--border` hairline |

The token set passes every required pair in both themes (body and secondary text on background/card/muted/sidebar, popover text, primary and hover button text, secondary and accent buttons, royal badges and indicators, success/warning/error families, diff additions/deletions/hunk headers, focus rings, interactive boundaries).

---

## 3. Typography

Only **two** font families are permitted:
* **UI / Sans:** `'Geist', ui-sans-serif, system-ui, sans-serif`
* **Code / Telemetry / Mono:** `'Geist Mono', ui-monospace, SFMono-Regular, monospace`

Both are bundled locally via `@fontsource/geist` and `@fontsource/geist-mono` and imported in `apps/web/src/main.tsx` at the weights the type scale uses (Geist 400 / 500 / 600, Geist Mono 400 / 600), so Vite serves the assets from the same origin and the CSP can stay `default-src 'self'`. No external font host is requested.

### Label case rule
**Labels are sentence case.** `Section label`, not `SECTION LABEL`. Uppercase with wide tracking reads as a template and costs legibility at `10.5px`; hierarchy comes from size and colour instead. Letter spacing stays `0` for anything below `18px`. (Exception: status tokens that are literal identifiers such as `RUNNING`, `BLOCKED`, `EXIT 1`, `TRUNCATED` render as mono text — they are values, not labels.)

### Type Scale

| Token | Size | Line Height | Weight | Usage |
| :--- | :--- | :--- | :--- | :--- |
| `text-page-title` | `20px` | `28px` | `600` | Empty-state titles, onboarding headings, Force run title |
| `text-section-title` | `15px` | `22px` | `600` | Modal headers, drawer titles, panel titles |
| `text-body` | `13.5px` | `22px` | `400` | Agent narrative, composer, paragraphs |
| `text-ui` | `12.5px` | `18px` | `500` | Sidebar items, tabs, buttons, table cells |
| `text-code` | `11.5px` | `18px` | `400` | Shell output, diff, file paths, board messages |
| `text-micro` | `10.5px` | `14px` | `500` | Section labels, status text, readouts, badges |

Numbers use `tabular-nums` and one format across a screen. Weights in use: `400` (regular), `500` (medium), `600` (semibold). No `700+` in UI.

---

## 4. Spacing, Radius, Shadows & Breakpoints

### Spacing (`4px` grid)
Tailwind's standard scale, strictly: `1, 1.5, 2, 2.5, 3, 4, 5, 6, 8`. Fixed structural sizes are written as explicit values because Tailwind 4 has no named `width`/`height` theme keys:

| Element | Size |
| :--- | :--- |
| Window default / minimum | `1440 × 900` / `960 × 640` (Tauri `tauri.conf.json`) |
| Top Workspace Tab Bar | `h-[44px]` |
| Workspace Sub-Header | `h-[44px]` |
| Left Collapsible Sidebar | default `240px`, resizable `180px–380px` (persisted), off-canvas below `lg` |
| Right Drawers | `340px` (Files & PLAN.md) / `360px` (Context) / `440px` (Document Canvas), docked in-flow at `lg+`, overlay below `lg` |
| Agent Execution Canvas | `max-w-[960px]` Comfortable / `max-w-[1200px]` Wide, centered with `px-6 sm:px-8` |
| Bottom IDE Status Bar | `h-7` (`28px`) |
| Force panel | `360px` docked right drawer at `lg+`, overlay below `lg` |

### Border Radius
Derived from `--radius: 0.625rem` (`10px`):

| Token | Size | Usage |
| :--- | :--- | :--- |
| `rounded-sm` | `6px` | Badges, inline code, chips |
| `rounded-md` | `8px` | Buttons, inputs, dropdown items |
| `rounded-lg` | `10px` | Tool cards, diff cards, alerts, table containers |
| `rounded-xl` | `14px` | Composer, modals |
| `rounded-full` | — | Status dots, context ring, floating pills |

Nested radius: an inner radius equals the outer radius minus the padding between them, never less than `4px`.

### Shadows (no glows)
Resting cards use a `1px` hairline, never a shadow. Shadows are reserved for floating layers, pure neutral drops without colour:

* **Popover / Toast:** `0 8px 24px` neutral
* **Modal / Slide-Over Drawer:** `0 16px 40px` neutral

### Breakpoints (Tailwind default)
`sm 640px` · `md 768px` · `lg 1024px` · `xl 1280px`

Container queries: `@container/composer`, `@container/canvas`, `@container/diff`, `@container/force` for component-level responsiveness.

### Motion
Durations: `120ms` (hover/press), `180ms` (popover/modal enter), `240ms` (drawer slide). Easing `cubic-bezier(0.2, 0, 0, 1)`. Everything collapses to `0ms` under `prefers-reduced-motion: reduce` (orbital activity pulse, globe drag idle spin, drawer slides, toasts fade).

---

## 5. Component Specifications

Every component implements all states it can reach: **Default, Hover, Focus, Disabled, Loading, Error**, plus **Selected / Active**, **Empty** and **Pressed** where applicable. Where a component omits a state, it inherits the treatment in §5.0. All components are built on **UI SDK** primitives (`@ui-sdk/react/*`) wrapped in `apps/web/src/components/ui/`.

### 5.0 State inheritance
Default uses the component surface. Hover uses `--muted` on interactive children (never the only affordance). Focus uses §7 (`ring-2 ring-ring` + `2px` offset). Active/pressed uses a distinct pressed tone (`--accent`) or `aria-pressed="true"`. Selected/current uses tone plus a non-colour marker (weight, bar, check). Disabled keeps readable secondary text and suppresses interaction (`cursor: not-allowed`). Loading uses an inline spinner or a solid skeleton at final size; repeat submits are blocked. Error uses the error surface with an explicit message and a recovery action. Static containers inherit hover and focus through their interactive children.

### 5.1 Buttons

| Variant | Default | Hover | Focus | Disabled | Loading | Error |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **Primary** (`Send`, `Open Folder`, `Commit & Open PR`, `Apply selected`) | `bg-primary text-primary-foreground` hairline `--border`, `text-ui font-semibold` | `bg-sidebar-primary` (`#A81837`) | `ring-2 ring-ring` offset `2px` | `bg-border text-muted-foreground` | `14px` monochrome spinner, pointer events off, label kept for assistive tech | error surface `--error-bg` / `--error-border` / `--error-text` + inline reason |
| **Secondary** | `bg-muted text-foreground` | `bg-accent` | ring | opacity + `not-allowed` | spinner | error surface |
| **Ghost / Icon** (`aria-label` required) | `bg-transparent text-muted-foreground` | `bg-muted text-foreground` | ring | `text-text-muted` | spinner | — |
| **Destructive** (`Delete session`, `Revert turn`, `Remove workspace`) | `bg-error-bg text-error-text border --error-border` | `bg-destructive text-white` (contrast-checked) | ring | `bg-border text-muted-foreground` | spinner + disabled confirm | `role="alert"` message under the action |
| **Quiet text button** | no border, no fill — `text-muted-foreground` | `bg-muted` | ring | `text-text-muted` | — | — |
| **Segmented / toggle** (`aria-pressed`, e.g. Code/Chat, Preview/Edit, Dark/Light/System) | `text-muted-foreground` | `bg-muted text-foreground` | ring | — | — | — |
| **Selected / pressed** | `bg-elevated text-ink font-medium` + non-colour marker (check or `border-s-2 border-cherry`) | — | ring | — | — | — |

Sizes: `sm` (`h-7 px-2.5 text-ui`), `md` (`h-8 px-3 text-ui`), `icon-sm` (`h-7 w-7`). While a run streams, the primary submit button becomes a solid square **Stop** icon button (same primary colour). Every icon-only button carries an `aria-label`.

### 5.2 Inputs

| Input | Default | Hover | Focus | Disabled | Loading | Error |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **Text / Password / Search** | `bg-background text-foreground placeholder:text-muted-foreground` + `1px --input-border`, `rounded-md` | `border-foreground` | `border-ring ring-2 ring-ring` | `bg-sidebar text-muted-foreground` | inline spinner in trailing slot | `border-destructive` + `11px` helper text below, linked by `aria-describedby` |
| **Textarea** (Document Canvas, forms) | as Text, `min-h-[120px]`, `font-mono text-code` in Document Canvas | `border-foreground` | `border-ring ring-2 ring-ring` | as Text | — | as Text |
| **Select / Combobox** (provider, model, effort) | `bg-background border --input-border rounded-md text-ui` + chevron | `border-foreground` | `border-ring ring-2 ring-ring` | `text-muted-foreground` | spinner replaces chevron | `border-destructive` + message |
| **Checkbox / Radio** (remember approval, apply worker, theme radio-group) | `border --input-border`, checked `bg-primary` + check glyph (non-colour) | `border-foreground` | ring on the control | `text-muted-foreground` | — | — |
| **Switch / Toggle** (shell execution, preferences) | `bg-border` track, `bg-foreground` thumb; on = `bg-primary` + `aria-checked` | track `--input-border` | ring | `opacity-50` | — | — |
| **Floating Composer Container** | `bg-card border --input-border rounded-xl`; textarea has no own pill/outline | — | `:has(.composer-input:focus)` paints the outer `2px --ring` (with `:focus-within` fallback) | `opacity-60` | submit shows Stop while streaming | inline error strip above toolbar (`role="alert"`) |

Composer textarea keeps implicit textbox semantics (no `combobox` role on a multiline control), uses `aria-autocomplete="list"`, `aria-controls`, `aria-activedescendant` for `/` and `@` palettes, guards IME composition (`isComposing` / 229), supports multiple `@file` mentions per line (Unicode and spaced filenames, nested paths), and shows an honest `! shell (disabled)` hint when shell execution is off. While streaming, the submit button becomes a solid square Stop icon. The toolbar uses `@container/composer`: provider details collapse into a labelled icon trigger below `@2xl/composer`; controls arrange into two intentional compact rows below `@lg/composer` while Send/Stop and the permission selector stay visible.

In **Chat Mode** the mode dropdown (`Build`, `Plan`, `Run /next`, `Ask`, `Force`) and Permission selector are hidden, the placeholder is `Message the model…`, the hint is `/ commands · attach files or images`, `@` file / `#` skill / `!` shell triggers are disabled, and the slash palette offers only `/compact` and `/clear`; Attach files, Provider/Model/Reasoning Effort and Send/Stop remain.

### 5.3 Cards (Tool Execution, Diff, Telemetry, Force)

* **Default:** `bg-card border --border rounded-lg overflow-hidden` (hairline only, no resting shadow; compact card padding `16px`).
* **Hover:** `bg-muted` on interactive rows.
* **Focus:** `ring-2 ring-ring` on the trigger.
* **Loading:** a `--secondary` badge with a static `RUNNING` label and a pulsing dot.
* **Error:** header border `--destructive`; badge switches to the error surface.
* **Read-only tool rows:** compact `Read File` / `Search Code` / `List Files` / `Web Fetch` calls render as quiet flat inline rows — a small `text-royal-text` icon (`Globe` for `Web Fetch`), a neutral mono verb (`text-ink-secondary`) and a truncated mono target (`text-ink`). Blocked or failed `Web Fetch` calls remain expandable with the `BLOCKED` / `ERROR` badge visible. Mutating `Edit File`, `Git Diff`, `Shell` cards and their `RUNNING` / `BLOCKED` / `EXIT` / `TRUNCATED` states stay unchanged.
* **Grouped exploration:** two or more consecutive completed, clean read-only calls collapse into a hairline `<details className="rounded-lg border border-line bg-surface">` (collapsed by default, `CaretRight` summary with muted label + count + preview); expanding renders each `ToolCallCard` in a `border-t border-line` row. Running, failed, blocked, truncated, mutating and non-tool parts remain individual in order.
* **Diff card states:** loading, clean (`Working tree clean` only after a successful zero-file diff), changed/truncated, and error/unavailable with an explicit Retry. Stale workspace responses are discarded rather than painted over the new tab. Shipping and discard require a current successful non-truncated review and are disabled while a refresh is pending or conflicting. Diff review is responsive to the available container width (`@container/diff`): fields stack below the container breakpoint, action rows stack deliberately, and long branch names wrap without orphaning `on`.
* **Approval card** (tool call awaiting the user): `bg-card border --amber-border` (warning family edge) `rounded-lg`, header with the tool verb + `NEEDS APPROVAL` amber badge, body showing command / path / cwd / mode / reason in mono `text-code`, footer buttons `Deny` (secondary) and `Approve` (primary) plus a `Remember for session` checkbox. States: default, focus ring per button, disabled while submitting, loading spinner on the chosen button, error inline `role="alert"` if the decision fails. Denied calls render as a `BLOCKED` card (error family badge) with the reason.
* **Revert-turn affordance:** a quiet text button on the turn card (`Revert this turn`) that opens the confirm dialog (§6.6); loading shows a spinner; success shows a success toast.
* **Telemetry cards** (Context & Telemetry drawer): `bg-card border --border rounded-lg p-3`, label `text-micro text-muted-foreground`, value `font-mono text-body tabular-nums text-foreground`. Missing values render `—`, never `0`.
* **Force roster card** (Force panel): `bg-card border --border rounded-lg p-3`; header row = status dot (§5.6) + agent name (`text-ui font-medium text-ink`) + role badge (`Coordinator` = royal badge, `Worker` = neutral badge); body = current tool (mono `text-code text-ink-secondary`), tokens used (`font-mono text-micro tabular-nums`), and a 1-line diff summary (`N files +a −d`, additions `--emerald-text`, deletions `--primary-text`); footer = quiet actions `Message` and `Stop`. Selected row: `border-royal-border bg-royal-surface` (royal selected state). States: idle/working/waiting/done/failed/stopped per §2.4; loading skeleton rows at final size; error = error-family border + `Retry` quiet action.

### 5.4 Modals & Popovers

* **Backdrop:** opaque `--backdrop`. No blur.
* **Modal:** `bg-card border --border rounded-xl` with a bordered header, scrollable body and a `--sidebar` footer. `rounded-xl` uses `0 16px 40px` neutral shadow.
* **Popover / Menu:** `bg-card border --border rounded-lg`, `0 8px 24px` neutral shadow.
* **States:** Default (open, focus trapped), Hover (menu item `bg-muted`), Focus (ring on items), Disabled (disabled confirm while loading), Loading (confirm button spinner; repeat submits blocked), Error (`role="alert"` inline in the body; the modal stays open so the user can retry), Selected (radio menu item closes on selection; checked marker non-colour).
* **Behaviour:** Escape closes; focus is trapped inside and returns to the control that opened it. Overlays register Escape handlers on a shared priority stack so the visually topmost active layer closes first (drawer < mobile sidebar < composer palette < Settings), while visible native/UI-SDK dialogs and menus own Escape themselves so lower drawers/Settings stay open. Confirm buttons are disabled while loading.
* **Docked Document Canvas:** a `SlideOverDrawer` at `width="document"` (`lg:w-[440px]`, overlay below `lg`) with presets (`PLAN.md`, `AGENTS.md`, `README.md`, `NOTES.md`), editable filename, `Preview` / `Edit` toggle, monospace `Textarea`, safe `MarkdownText` preview, and `Copy` (`Copied ✓`) / `Export .md` / `Clear` actions; empty preview copy reads `Click Send to Document on any reply or code block, or switch to Edit to write Markdown.`
* **Full-pane Settings & About:** viewport-covering workspace (`fixed inset-0 h-dvh bg-canvas overflow-hidden`), a `48px` sidebar header with `← Back to app`, a left rail (`w-56`, `bg-sidebar`, search + categories) on desktop, a search + section picker below `sm`, and a scrollable content pane. Escape closes it (unless a nested confirm dialog is open; an open inline form or provider-removal confirmation closes first, returning focus to that provider's Remove trigger); focus is trapped in real tab order and returns after close to the opening trigger or the visible mobile sidebar trigger. API-key/PAT drafts are cleared from memory when Settings closes.

### 5.5 Navigation — Top Workspace Bar, Sidebar, Tabs

* **Top Workspace Bar (navbar):** `h-[44px] bg-sidebar border-b border-border px-2.5`. Contains: sidebar toggle, brand mark, `Open Folder` trigger, horizontally scrollable workspace tabs with close (`×`), `tok/s` readout (plain mono text in `--emerald-text`, shown only while a run streams), and the Force indicator when a Force run is active.
* **Tabs:** default `text-muted-foreground`; hover `bg-card text-foreground`; active `bg-background font-medium` with a `2px --primary` top accent bar (`border-t-2 border-cherry rounded-b-md`); focus ring per §7. Tabs are non-destructive: closing a tab removes it from the strip while the workspace stays in the sidebar and reopens on selection. Reconciliation distinguishes intentionally closed workspaces (stay closed across refreshes) from newly discovered ones (open once). The active tab scrolls into view. With every tab closed, the canvas distinguishes **No open workspace** from **No workspaces yet**.
* **Sidebar:** `bg-sidebar border-e border-border`, default `240px`, resizable `180px–380px` via a trailing-edge `role="separator"` (pointer drag, keyboard arrows `±16px`, `Home`/`End`, double-click resets to `240px`, persisted). Below `lg` it is an off-canvas drawer. Contains `Home`, live `Search sessions…`, `Automations` with a quiet `/next` label, the two-button **Code Mode / Chat Mode** switcher (`aria-pressed`), then either `New session` + `Workspaces` accordion with nested Code sessions, or `+ New chat` + flat `Chat Sessions` list with relative timestamps and a compact model badge. Empty copy: `No chat sessions yet.` / `No chats match that search.` Active rows: `bg-elevated font-medium text-ink border-s-2 border-cherry`; active workspace summaries `text-ink font-medium`; `plan` is quiet mono `text-royal-text`. Every session row is a `group/session` flex row with a sibling `Trash` delete button (`aria-label="Delete <title>"`, hover/focus reveal on desktop, always visible below `lg`) that opens the `Delete session?` confirm dialog. Footer: data directory path + keyring status dot.
* **Sub-header (`44px`):** project/session breadcrumb, `…` session actions menu, circular Context Usage Ring, `Export .md`, Files drawer toggle (Code Mode) or Document toggle (Chat Mode), compact `Set up provider` button (`Cpu` icon + label visible at `@2xl/canvas`). In Chat Mode a quiet `Chat Mode · no repo` mono badge replaces repo tabs.

### 5.6 Status indicators
* A status is a `6px` dot (`h-1.5 w-1.5 rounded-full`) plus neutral text (`text-ink-secondary`) — never a filled chip. The dot carries the semantic colour (`bg-emerald-text`, `bg-amber-text`, `bg-crimson-text`, `bg-royal-text` for working, `bg-muted-foreground` for idle).
* A command (like `/next` or `/force`) is plain mono text.
* Telemetry readouts are plain mono text, not bordered pills.
* The StatusBar uses comfortable vertical padding (`py-0.5 leading-4`) inside its `h-7` frame so text never clips at the bottom edge.

### 5.7 Attachments

Attachment UI uses the existing tokens only — no blur, no glow, no translucency, no new colour, and logical properties throughout (`ps-*`/`pe-*`, `ms-*`/`me-*`, `text-start`). Every element implements the six states in §5.0.

**Composer attachment bar** (above the textarea, inside the floating composer):
* **Pick:** quiet icon button (`bg-transparent text-muted-foreground`, hover `bg-muted text-foreground`) with accessible name `Attach files`. The file input is visually hidden, never the button.
* **Drag-and-drop:** while a drag is over the composer, the container switches to `border-focusring` with a `bg-elevated` inner hint (`Drop to attach`); never a coloured wash or glow. Dropping outside the composer is ignored.
* **Paste:** pasting an image into the textarea behaves like a picked image; pasting text stays plain text.
* **Chips:** `bg-elevated border border-border rounded-md px-2 py-1 text-ui text-ink` with the filename truncated (`max-w-[160px] truncate`), size readout in `text-micro text-ink-secondary`, remove button (`aria-label="Remove <name>"`). Image chips carry a `40px` thumbnail on `bg-card` with a `1px --border`.
* **Upload progress:** solid `2px` bar in `--primary` on a `--border` track, plus `aria-live="polite"` status text. No shimmer, no gradient.
* **Processing:** chip shows `text-micro text-ink-secondary` `Processing…` and **Send is disabled** until every attachment is `ready`.
* **Error:** chip switches to `bg-error-bg border-error-border text-error-text` with a `Retry` button and a `role="alert"` message naming the reason (too large, unsupported type, unreadable file).
* **Disabled / loading:** disabled keeps readable `text-ink-secondary`; loading shows the inline spinner, never a skeleton over the chip.

**Persistent attachment cards in `AgentFeed`:** `bg-card border border-border rounded-lg px-3 py-2` — filename (`text-ui text-ink truncate`), size (`text-micro text-ink-secondary`), type badge (`border-border bg-elevated text-ink-secondary`, sentence case). Image cards render an authorized preview at `max-h-48` with `object-contain` on `bg-canvas`. Download is a quiet text button. **Unavailable attachment** stays in place with `text-ink-secondary` `Attachment unavailable` and no preview — history is never rewritten to hide it. Attachment cards are inert in the feed: they never use cherry or royal.

**`Attachments` group in the Files drawer:** section header (`label-micro`) above `bg-card border border-border rounded-md` rows with filename, size and an authorized preview/download action. Empty state: `No attachments in this session`. This group lists session attachments; it is not part of the workspace changed-files list.

### 5.8 Toasts
* Position bottom-right (`bottom-5 right-5`), `z-50`, `rounded-lg px-3.5 py-2 text-[12px]`, `0 8px 24px` neutral shadow.
* `error` / `warning` use `role="alert"`; `success` / `info` use `role="status"`.
* **States:** enter (fade + 4px rise, `180ms`), visible (auto-dismiss `4s` for success/info, manual dismiss for errors), hover (pauses timer), focus (dismiss button ring), exit (`120ms` fade). Error: `--error-bg` fill, `--error-border` border, `--error-text` text. Success: success family. Warning: warning family. Info: `--card` with `--border` hairline and `text-foreground`. A single live owner announces a given failure (toast or inline alert, never both).

### 5.9 Bottom IDE Status Bar
* A `28px` (`h-7`) footer bar (`border-t border-line bg-sidebar px-2.5 font-mono text-micro text-ink-secondary`) pinned below the canvas; hidden when Settings → Preferences disables **Show bottom IDE status bar**.
* Left: `● session streaming` (`text-emerald-text`) or `● ready` (`text-ink-secondary`), `workspace@branch` (truncated), and a `N changed` quiet button that opens the Files drawer.
* Right: shell status from the effective composer mode + confirmed permission (`Shell disabled`, `Shell unavailable`, `Shell off in Plan`, `Shell read-only`, or `Shell sandboxed: bwrap+landlock`), the active permission label, the Force status (`Force: 2 working · 1 done`) when a run is active, `tok/s`, `API checking…` / `API OK` / `API DOWN`, and a quiet `Settings / About` trigger.
* In **Chat Mode** the bar avoids fake repo branch, changed-files and Folder Jail status: it shows `● ready` / `● live`, `Chat Mode (no repo)`, `tok/s`, `API OK` and `Settings / About`.
* All controls are real buttons with the §7 focus ring; status is text plus a `6px` dot, never a filled chip.

### 5.10 Code Blocks & File Preview
* **Fenced code blocks:** bordered `bg-canvas` container with a language pill (`border-line bg-elevated text-ink-secondary`), `Copy` / `Copied ✓` button (`aria-label="Copy code"`), line numbers (`select-none`, `aria-hidden`, `text-ink-secondary`), and syntax tinting via the approved tokens above. No `dangerouslySetInnerHTML`.
* **Wrap preference:** when **Wrap code blocks** is on, code and diff lines use `whitespace-pre-wrap break-words` / `break-all` inside the scroll container; otherwise wide code scrolls horizontally inside its own `overflow-x-auto` box so the page never widens.
* **Files drawer preview:** collapsible directory/file tree (`<details>/<summary>`, caret rotates, `data-file-tree`); clicking a file fetches `GET /api/v1/workspaces/:id/file?path=...`; read-only line-numbered preview with `Copy` and `Insert @path in prompt`, a loading spinner, crimson `role="alert"` errors, and a `text-amber-text` note when truncated at 500 lines / 50 KB.

### 5.11 Tables

Tables are used for PR history, model browser rows, the Force roster summary and telemetry metrics.

* **Container:** `bg-card border border-border rounded-lg overflow-hidden`; horizontal scroll inside its own `overflow-x-auto` on narrow containers (`@container`-aware), never widening the page.
* **Header row:** `bg-sidebar border-b border-border`, cells `px-3 py-2 text-micro font-medium text-muted-foreground` — sentence case labels.
* **Body row:** `border-t border-border` (first row none), cells `px-3 py-2 text-ui text-ink`; numeric cells `font-mono text-code tabular-nums text-end`; primary cell may be `font-medium`.
* **Row states:** Default (surface) · Hover (`bg-muted`) · Focus (`ring-2 ring-ring` inset on the row action) · Selected (`bg-elevated` + `border-s-2 border-cherry` non-colour marker) · Disabled (`text-muted-foreground`, no pointer) · Loading (3 skeleton rows at final height) · Empty (single full-width cell with the empty-state copy + next action, e.g. `No pull requests yet.` / `Open a PR from a diff card`) · Error (single full-width cell, error family, `Retry` quiet button).
* **PR history table:** columns `PR`, `Branch`, `Status`, `Created`. PR link is `text-royal-text` (secondary accent role for links in tables), status badge uses semantic families (open = success, merged = royal, closed = error), created = relative time `text-micro text-ink-secondary`.
* **Force roster summary table** (inside Force panel, when > 4 workers): columns `Agent`, `Role`, `Status`, `Tokens`, `Files`. Status cell = dot + label per §5.6.
* **Model browser table:** columns `Model`, `Context`, `Price`, `Vision`. `Free`/`Paid` and `Vision` badges use neutral `border-border bg-elevated text-ink-secondary`; the selected model row uses `bg-elevated` + check marker.

### 5.12 Badges & Chips
* **Neutral badge:** `rounded-sm border border-border bg-elevated px-1.5 py-0.5 text-micro text-ink-secondary`.
* **Royal badge** (tool, permission, `/next`, plan, `Coordinator`): `border border-royal-border bg-royal-surface text-royal-text`.
* **Cherry badge** (`ACTIVE`, primary status): `border border-primary bg-primary-surface text-primary-text`.
* **Semantic badges:** success / warning / error families (`RUNNING` neutral secondary; `BLOCKED`/`ERROR`/`EXIT n` error; `TRUNCATED` warning; `DONE` success; `NEEDS APPROVAL` warning).
* Badges never carry meaning by colour alone — the label text is always present.

### 5.13 Force panel components
* **Board feed item:** `border-b border-border px-3 py-2`; meta line = agent name (`text-micro font-medium text-ink`) + channel chip (`ALL` / `DEFAULT` / `TOPIC`, neutral) + time (`text-micro text-ink-secondary tabular-nums`); body = `font-mono text-code text-ink whitespace-pre-wrap break-words`; `@mentions` render as `text-royal-text` inline chips (non-interactive unless a jump target exists, then a quiet button with ring focus).
* **Mention graph:** rendered as a compact `text-micro text-ink-secondary` line `@alice → @bob, @all` under the board header; never a chart or canvas visual.
* **Per-worker diff summary:** `N files` + additions (`--emerald-text`) / deletions (`--primary-text`), expands into the standard diff card.
* **Apply selected workers dialog:** list of worker rows with checkbox (`Apply`), branch name mono, files count; footer `Cancel` + primary `Apply selected` (disabled when nothing selected or while applying; loading spinner; error inline `role="alert"`; on conflict shows the conflict report with `Back to review`).
* **Stop / message controls:** `Message` opens an inline mono input under the roster card (`Send` primary, `Shift+Enter` newline); `Stop` is a destructive-variant button per card with confirm for the whole run (`Stop force?`).

### 5.14 Empty, loading & error states (data states)
* **Empty:** icon (`aria-hidden`, `text-muted-foreground`) + `text-section-title text-ink` + one-line `text-body text-muted-foreground` + one primary action. Examples: `No open workspace` / `Open a folder to start.` + `Open Folder`; `No sessions yet` / `New session`; `No chat sessions yet.`; `Working tree clean`; `No attachments in this session`; `No pull requests yet.`
* **Loading:** skeletons at final size for lists/tables/cards; spinners inline for buttons; `diff loading…` / `attachments loading…` plain text where the surface is small. Never a layout shift.
* **Error:** error-family surface + explicit message + `Retry` (or the documented recovery action). Never a silent blank panel.

---

## 6. Page Layouts

Every screen in `PRD.md` maps to one of these layouts. All screens are inside the Tauri window (default `1440×900`, min `960×640`); no login screen exists.

### 6.1 First run & onboarding (PRD Flow 1)
1. **Welcome Tour dialog** (`max-w-lg`): five-card tour — `Welcome to Mothership Vibe`, `Open a folder`, `Chat with the agent`, `Review diffs & ship PRs`, `Force: parallel agents` — with Previous/Next, `1 / 5` step indicator, `Skip`, and `Get Started` / `Set up provider`; reopenable from Settings → Product Tour.
2. **Set up provider modal** (PRD Flow 1 step 4): preset cards for Fireworks Nexus and Climin AI Gateway plus `Custom`; fields name, base URL, API key (password input, never echoed), default model; `Test & Save` primary button (loading spinner; inline error `role="alert"` on failure; success closes modal and shows a success toast). The key is written to the keyring-backed store — the modal never shows it again.
3. **Open Folder:** native Tauri dialog (OS-rendered). If the chosen folder is not a git repository, a quiet inline notice explains that Force mode and PR shipping need git; the folder still opens as a workspace.
4. **Empty main workspace:** the 5-zone shell (§6.2) renders with `No open workspace` / `Open a folder to start.` + primary `Open Folder` centred in the canvas.

### 6.2 Main Agent Workspace — Code Mode (PRD §5.1 G, Flow 2/3/4)
Strict 5-zone full-viewport (`h-screen w-screen overflow-hidden`) shell plus the status bar:
1. **Top Horizontal Workspace Tab Bar (`44px`):** sidebar toggle, brand mark, workspace tabs with close (`×`), `Open Folder` trigger, `tok/s` readout (streaming only), Force indicator when active.
2. **Left Resizable Collapsible Sidebar (`240px` default, `180–380px`):** `Home`, live `Search sessions…`, `Automations` with quiet `/next` label, Code/Chat switcher, `New session` + `Workspaces` accordion with nested Code sessions, session delete controls, footer data path + keyring status.
3. **Full-Width Agent Execution Canvas (`flex-1`):** Sub-header (`44px`) with breadcrumb, `…` menu, Context Usage Ring, `Export .md`, Files drawer toggle, `Set up provider` button. Below: scrollable feed centred at `max-w-[960px]` (Comfortable) or `max-w-[1200px]` (Wide) with symmetric `px-6 sm:px-8` spacing — quiet read-only tool rows, collapsed grouped exploration batches, collapsible Shell cards, `Edit File` badges, approval cards, summaries, long assistant messages collapsed with `Show full message` when the preference is on, collapsible `Changed files` diff cards (auto-expanded per preference) with `Commit & Open PR`. While streaming, a solid `AgentActivityIndicator` strip derives `Thinking…` / `Working…` / `Writing…` with an orbital + 3-bar telemetry pulse (royal for thinking/working, cherry for writing, paused under reduced motion) and vanishes when the run completes. Smart sticky auto-scroll stays pinned during streaming and disengages when the user scrolls more than `80px` from the bottom; a centred floating pill (`rounded-full border border-line bg-surface px-3 py-1.5 text-ui text-ink shadow-popover`, `ArrowDown`, `aria-label="Scroll to latest response"`) jumps back.
4. **On-Demand Right Drawers (docked `lg+`, overlay below `lg`):**
   * **Context & Telemetry Inspector (`360px`):** metric grid, raw message log, `Export JSON`, and **Compact** action (spinner while summarizing into a continuation session).
   * **Files & `PLAN.md` Drawer (`340px`):** collapsible workspace file tree (5 levels) with read-only line-numbered preview, `Copy`, `Insert @path in prompt`, `Changed files` list, `Attachments` group, and the `/next` slice queue — sections separated by `border-t border-line pt-3` hairlines, queue on a neutral `mt-4 rounded-lg border border-line bg-card p-3` card.
   * On `lg+` drawers are static flex children inside the workspace row (`border-s border-line bg-sidebar`, no shadow) so the canvas stays symmetrically centred between open panels; below `lg` they remain anchored overlay drawers with `max-lg:shadow-drawer`. Switching to Chat Mode closes the Files drawer; switching to Code Mode closes the Document drawer.
5. **Floating Bottom Composer (`max-w-[960px]` / `max-w-[1200px] mx-auto`, `px-6 sm:px-8`, `@container/composer`):** removable context chips, auto-growing textarea with keyboard-navigable `@file` and `/` command palettes (`bg-popover border-border` above the composer), `#` skills placeholder, honest `! shell (disabled)` hint, bottom toolbar with mode selector (`Build`, `Plan`, `Run /next`, `Ask`, `Force`), Provider/Model/Reasoning Effort trigger, bordered Permission selector pill, Attach files, and the cherry Send/Stop button.
6. **Bottom IDE Status Bar (`28px`, toggleable):** per §5.9.
7. **Full-Pane Settings & About:** §6.5.

### 6.3 Chat Mode + Document Canvas (PRD Flow 6)
1. Sidebar switches to Chat Mode: `+ New chat` (works with zero workspaces) and the flat `Chat Sessions` list.
2. Top bar replaces repo tabs with the quiet `Chat Mode · no repo` mono badge while `Open Folder` stays pinned outside the tab strip.
3. Canvas: active chat renders the `web_fetch`-only streaming canvas with no `DiffViewerCard`; otherwise `ChatModeWelcome` shows `Start New Chat`, `Open Document Canvas`, and quick starts (`Draft a PLAN.md`, `Draft an AGENTS.md`, `Compare reasoning`).
4. Docked **Document Canvas** (`440px` on `lg+`, overlay below `lg`): presets `PLAN.md` / `AGENTS.md` / `README.md` / `NOTES.md`, editable filename, `Preview` / `Edit` toggle, monospace `Textarea`, safe `MarkdownText` preview, and `Copy` (`Copied ✓`) / `Export .md` / `Clear` actions. Assistant replies and Markdown code blocks expose `Send to Document`.
5. Composer: Chat Mode contract per §5.2.
6. Status bar: Chat Mode contract per §5.9.

### 6.4 Force mode — multi-agent force (PRD §5.1 D, Flow 5)
1. **Launch:** user picks **Force** in the composer mode selector (or types `/force <goal>`). The composer shows an inline Force config row: worker count stepper `1–8` (default `3`), max turns per worker, and the active budgets readout (`wall-clock`, `token ceiling`). Primary button becomes `Launch force` (loading → `Launching…`, disabled if the workspace is not a git repo or the tree is dirty, with the reason shown inline).
2. **Force panel (`360px` docked right drawer at `lg+`, overlay below `lg`, `@container/force`):** header `Force · <run title>` + status dot + `Stop force` destructive button; roster cards (§5.3) or roster table (§5.11) when > 4 workers; board feed (§5.13) with channel filter tabs (`ALL` / `DEFAULT` / `TOPIC`) and the mention graph line; budgets readout (`tokens used / ceiling`, `elapsed / timeout`) as mono text; `Message` / `Stop` per agent. Panel is collapsible via the top bar Force indicator (`Force · 2 working`) which shows a royal badge.
3. **Coordinator and worker sessions** appear in the sidebar under the workspace as indented sessions with a small `Coordinator` / `Worker n` badge; opening one shows its own streaming canvas with the standard feed (tool cards, diffs) scoped to its worktree.
4. **Completion & apply:** when the coordinator consolidates, the canvas shows a `Force complete` summary card with per-worker diff summaries and a primary `Review & apply` action opening the Apply selected workers dialog (§5.13). Applying produces a single snapshot in the main workspace; the normal diff card then offers `Commit & Open PR`. Nothing merges automatically.
5. **Read-only history:** a finished Force run re-opens from the sidebar with a `Read-only · finished <relative time>` mono badge; the panel shows roster, board and per-worker diffs with no action buttons.
6. **Budget/error states:** soft-warn at 80% shows a warning-family banner in the panel (`Approaching token ceiling`); hard-stop shows an error-family banner with `Stopped at ceiling` and the partial results remain reviewable; a worker crash shows its card in `failed` state with a `Retry worker` quiet action.

### 6.5 Full-Pane Settings & About (PRD §5.1 G5)
Viewport-covering workspace (`fixed inset-0 h-dvh bg-canvas overflow-hidden`):
* `48px` header with `← Back to app`.
* Left rail (`w-56`, `bg-sidebar`, search + categories): **Preferences** (timeline width Comfortable/Wide, sidebar width reset, wrap code blocks, collapse long assistant messages, expand diff viewer automatically, show bottom status bar, show Welcome Tour on startup, default composer mode, default reasoning effort), **Appearance** (Dark / Light / System radio-group with roving tab stop and immediate switch, neutral tokens only), **Shortcuts**, **Providers** (connected keys + `+ Connect` presets), **Models** (live browser with Search / All / Free / Paid / Refresh / badges / default), **Workspaces** (search, PLAN badge, `Open Folder`, remove), **Shell & Sandbox** (shell execution toggle default off, timeout seconds, sandbox layer status `bwrap · landlock · seccomp` with which engaged, extended paths, approval rules), **Security** (keyring status, master key created date, encrypted secret count), **About** (`MothershipMark` theme-aware logo, Version, stack, GitHub/Docs links, Replay Welcome Tour, Maintainer & Agentic AI Builder card, Native AI Gateway card, Fireworks Nexus attribution note).
* Below `sm`: search + section picker instead of the rail; the section picker mirrors the current search filter; when the filter excludes the active section the content pane shows a matching-section fallback; search clears on close.
* Inline confirmations (provider removal, workspace removal) close first on Escape and return focus to their trigger.

### 6.6 Modals & dialogs inventory
| Modal | Width | Contents / actions |
| :--- | :--- | :--- |
| Welcome Tour | `max-w-lg` | 5 cards, `1 / 5`, Skip, Get Started |
| Set up Provider / Add Provider | `max-w-2xl` | preset cards + form, `Test & Save`, collapsible `+ Add provider` |
| Provider & Model Selector | `max-w-2xl` | search + grouped providers, `All` / `Free` / `Paid` counts, Refresh, `208px` right column for Reasoning Effort + capabilities (`Supported` / `Model-managed` / `Unverified`, context capacity, `Text` / `Image` / `Tools` pills), collapsible `+ Add provider` |
| Remove Workspace | `max-w-md` | names the workspace, explains sessions/history are soft-deleted, checkbox `Also delete workspace files` (default off), `Cancel`, crimson `Remove workspace` |
| Delete Session | `max-w-md` | names the session, soft-delete + attachment purge, `Cancel`, crimson `Delete session` |
| Revert Turn | `max-w-md` | names the turn, explains working tree + index return to the pre-turn snapshot, `Cancel`, crimson `Revert turn` |
| Stop Force | `max-w-md` | names the run, lists running workers, `Cancel`, crimson `Stop force` |
| Apply Selected Workers | `max-w-lg` | worker checklist, branch names, files count, `Cancel`, primary `Apply selected` |
| Open Folder (native) | OS | Tauri dialog plugin |

All dialogs use the shared bordered-header pattern: `showCloseButton={false}` on `DialogContent`, `DialogHeader` as `flex flex-row items-center justify-between gap-2 border-b border-border px-4 py-3`, and `<DialogClose render={<Button variant="ghost" size="icon-sm" aria-label="Close" />}><X aria-hidden="true" /></DialogClose>` inside the header.

### 6.7 Notifications & tray (native, outside the SPA)
* Desktop notifications (via Tauri notification plugin) use the app name **Mothership Vibe** and plain text: `Run complete` / `PR created` / `Force finished`. No icons beyond the app icon; no marketing copy.
* Tray menu: `Open Mothership Vibe`, `Open Folder…`, `Quit`.
* Window title: `Mothership Vibe` — optionally `Mothership Vibe — <workspace>`.

---

## 7. Accessibility

* **Contrast (WCAG AA minimum):** `4.5:1` for body and UI text, `3:1` for large text, icons, interactive borders and focus rings. Verified numerically, not by eye: every token pair in §2.7 is asserted by the theme-token tests, which resolve the declared OKLCH/HEX values and composite alpha in sRGB the way the browser does. `--text-muted` is decorative only and is never used for text that carries information.
* **Token-level vs component-level.** The token contract is verified. A component that renders a token below its threshold is a component defect and must be fixed, not re-tokened.
* **Focus Rings:** always visible, `2px` with a `2px` offset, `--ring` colour. Never `outline: none` without a replacement. Focus rings are never clipped by `overflow: hidden` parents.
* **Keyboard Navigation:** `Tab` moves Top Bar → Sidebar → Sub-Header → Feed → Force panel (when open) → Composer → Status Bar. `Enter` submits the composer (after a completed mention selection, Enter submits rather than reopening the palette); `Shift+Enter` inserts a newline. `Escape` closes the visually topmost overlay (palette, native menu/dialog, Settings, drawer, mobile sidebar) and restores focus appropriately; IME composition never submits. `Ctrl+K` focuses session search. All dialogs and the Force panel trap focus while open and return focus to their trigger on close. Drawers and modals are reachable by keyboard alone; every control has a visible focus state.
* **Screen Readers & Semantics:** native `<button>`, `<details>/<summary>`, `<aside>`, `<main>`, `<table>` for tables, `role="separator"` with `aria-orientation` for the sidebar resize handle, `aria-pressed` for toggles, `aria-live="polite"` for streaming output and Force roster status changes, `role="alert"` for error toasts and inline errors. Only **one** element announces a given failure. Icon-only controls have `aria-label`; decorative icons are `aria-hidden="true"`.
* **Colour is never the only signal:** every status dot is paired with a text label; every selected row carries a weight/border/check marker; diff additions/deletions carry `+`/`−` and line numbers.
* **Reduced motion:** `prefers-reduced-motion: reduce` disables the activity orbital pulse, globe idle spin, drawer slides and toast fades.
* **Touch / zoom:** text resizes to 200% and reflows at 320px without horizontal scrolling; interactive targets are at least `24×24` CSS px (primary actions `32px` high).
* **Right-to-Left:** use logical properties (`ps-*`/`pe-*`, `ms-*`/`me-*`, `start-*`/`end-*`, `text-start`, `border-s`/`border-e`). Never `ml-*`, `mr-*`, `pl-*`, `pr-*`, `left-*`, `right-*`, `text-left`, `text-right`, except a direction-neutral centring pair (`left-1/2 -translate-x-1/2`). Mirror directional icons only.

---

## 8. Compliance Checklist (for every UI change)

1. Colours come only from §2 tokens — no new HEX, no opacity hacks, no blur/gradients/glows.
2. Fonts are only Geist and Geist Mono; sizes and line heights come from the §3 type scale.
3. Spacing uses the 4px grid; radii/shadows from §4; breakpoints from §4.
4. Every component implements its §5 states: default, hover, focus, disabled, loading, error (+ selected/empty where applicable).
5. Interactive components are built on UI SDK primitives wrapped in `src/components/ui/`.
6. Every screen matches its §6 layout and every PRD screen has a layout here.
7. §7 accessibility rules pass (contrast, focus ring, keyboard, screen reader, reduced motion, logical properties).
8. If a PRD requirement needs a token that does not exist, stop and add it here first — never inline a raw value.

---

Part of the design system follows [unslop by @heydamir](https://x.com/heydamir) (CC BY 4.0) for its label-case, icon and badge rules.

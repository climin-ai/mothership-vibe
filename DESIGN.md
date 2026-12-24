# DESIGN.md — Mothership Vibe Design System ("Sleek Pro")

* **Product:** Mothership Vibe — Linux desktop AI coding agent with a multi-agent force ([climin-ai/mothership-vibe](https://github.com/climin-ai/mothership-vibe))
* **Source of truth for scope:** `PRD.md`. Where PRD.md and this file conflict, PRD.md wins and this file is updated.
* **UI Stack:** React 19 + Vite + Tailwind CSS 4 + shadcn/ui wrappers over **UI SDK** ([ui-sdk.dev](https://ui-sdk.dev/): `@ui-sdk/core`, `@ui-sdk/react`) + **Animate UI** ([animate-ui.com](https://animate-ui.com/), `@animate-ui/react` over Motion) for animated components and motion + `@ai-sdk/react` (`useChat`) + **Neat Icons** (`@neaticons/react`) for icons + **SVGL** ([svgl.app](https://svgl.app/)) for brand logos, with **Affect UI** ([affectui.com](https://www.affectui.com/)) as the preferred source for agent-specific UI components, **Transitions.dev** ([transitions.dev/library.html](https://transitions.dev/library.html)) as the motion-recipe reference and **Astryx** / **Aceternity UI** as optional sources when required (§9) — rendered inside the Tauri 2 WebKitGTK window
* **Origin:** designed **from scratch** for this desktop app. It is **not** derived from Mothership Code — no Mothership Code palette, typography, layout or component styling is reused. PLAN tasks **P1.10** (tokens, fonts, theme tests) and **P1.11** (Vibe Shell) replaced the copied scaffold's tokens, fonts, icons, motion and shell; later UI tasks build only against this design system.
* **Default Theme:** Dark Mode (Light Mode supported via CSS variables; System follows `prefers-color-scheme`)
* **Strict Rule:** Every UI screen, component, and state built for Mothership Vibe **MUST** follow this file strictly. Do **not** invent new colors, fonts, radii, shadows or gradients outside this specification. Raw values live only in the token layer (§2). Gradients and translucency are allowed **only** where §2.1 permits them.

---

## 1. Brand Feel & Design Principles

### Brand Feel
**Mothership Vibe** is a **sleek, dark-first desktop command surface**: layered **Carbon** surfaces (`#121314` → `#1E2022` → `#2A2C2E`), hairline dividers, one crisp deep-blue primary accent (`#0047AB`) with a bright-orange companion (`#E66A3B`), color-card code and diff hues (emerald, crimson, warm yellow), restrained spotlight and mesh gradients as ambient light, high-contrast DM Sans typography, and JetBrains Mono for code and telemetry. Light mode is its **Slate** twin — cool grey surfaces (`#F2F5F7` canvas → `#E6EBEF` sidebar/chat box, text `#272F36`) with the same primary, accent and code/diff colours. It takes the calm precision of Linear, Raycast and Vercel: quiet chrome, zero clutter, keyboard-first command palettes and snappy micro-animations. It is a native app, not a website — it opens straight into your folders and your agent canvas.

The brand mark is the **official Mothership Vibe logo**: a magenta rocket on a teal → amber gradient tile (`apps/web/public/mothership-logo.png`, rendered through `VibeGlyph`; the Tauri app icon `apps/desktop/src-tauri/icons/icon.png` and the package icons under `packaging/icons/hicolor/` use the same artwork). The signature motif is the **Vibe line**: a small primary-accent waveform (`VibeWaveform`).

The window itself is **a flat two-column shell** — a rail panel and a main panel — separated by a hairline divider inside a rounded, transparent frameless window, so the shell reads as a native desktop object rather than a web page. The rail stays quiet and scannable: brand on top, one primary action, a Search row, collapsible project trees and conversations, and a single Settings row at the bottom. The main header carries only the breadcrumb, the context ring and the window controls.

### 5 Core Design Principles
1. **Dark first, light respected.** Dark is the default first paint. Light is a first-class twin with every token defined and every contrast pair passing — never an afterthought.
2. **One primary accent, zero decoration.** The primary accent (`--primary`: deep blue `#0047AB` in both themes) is the only action colour. It marks the primary action, the active tab, the streaming state and selection — once or twice per screen. The companion accent (bright orange `#E66A3B`) only lights the focus ring, the ambient gradient and the heatmap's hot end. Semantic colour (green / amber / red) appears only where it carries meaning. Everything else is the theme's surface ramp.
3. **Keyboard-first command surface.** `Ctrl+K` opens the command palette, `Ctrl+P` quick-opens files, and every primary action has a shortcut and a visible `kbd` hint. The mouse is never required.
4. **Calm depth.** Depth comes from layered near-black surfaces, translucent hairlines and ambient spotlight/mesh gradients — never from neon glows, coloured shadows or busy chrome. Gradients are atmosphere behind content; they never sit behind text blocks or inside controls.
5. **Explicit state & safety.** The agent runs real commands on your machine and the Force runs several agents at once. Every destructive action, permission level, sandbox layer, member state (idle, working, waiting, done, failed, stopped) and tool state (running, passed, failed, blocked, truncated, aborted) must be unmistakable through colour-coded badges, plain-text labels, and clear keyboard-accessible controls. Nothing merges or deletes without an explicit user action.

---

## 2. Color Palette

The palette is **Carbon / Slate**, built on the **Carbon** neutral ramp (dark) and the **Slate** ramp (light) plus the accent card (bright orange `#E66A3B`, deep blue `#0047AB`, emerald `#009E60`, warm yellow `#E8D124`, cream `#F2EBD5`, magenta `#DC143C`): **Carbon** for dark mode and **Slate** for light mode.

| Palette | Canvas | Sidebar / chat box | Primary | Accent | Text |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **Carbon** (dark) | `#121314` | `#1E2022` | `#0047AB` | `#E66A3B` | `#F8F7F4` |
| **Slate** (light) | `#F2F5F7` | `#E6EBEF` | `#0047AB` | `#E66A3B` | `#272F36` |

Carbon is the Carbon neutral ramp (`#121314` canvas, `#1E2022` sidebar and chat box, `#2A2C2E` elevated, `#F8F7F4` text) with deep-blue primary, orange companion accent and the color-card syntax/diff hues. Slate is the cool grey twin (`#F2F5F7` canvas, `#E6EBEF` sidebar and chat box, `#D3DBE2` elevated, `#272F36` text) with the same primary, accent and syntax/diff hues. Three semantic families carry meaning. Every colour is a CSS custom property; components reference tokens, never raw values.

### 2.1 Rules: one primary accent, light as atmosphere, translucency only when floating

* **Chrome stays on the theme's surface ramp.** Backgrounds, surfaces, borders and text use the Carbon neutral ramp (dark) or the Slate grey ramp (light). A screen whose *surfaces* read blue, orange, green or red has gone too far.
* **The primary accent is the only action colour.** `--primary` (deep blue `#0047AB` in both themes) marks the primary action (`Send`, `Stop`, `Open folder`, `Apply selected`), the streaming state and selected markers. It is never a card background or a general decoration colour.
* **The companion accent lights, never fills.** `--brand-accent` (bright orange `#E66A3B` in both themes) is the second brand colour. It powers the dark-mode focus ring (`--ring`; light mode uses deep blue `#0047AB` to hold 3:1), the ambient gradient's second light and the heatmap's hot end. It never fills a button, a badge or a surface.
* **Semantic colour carries meaning only:** emerald for success / done / passing check, yellow/amber for warning / waiting / truncation, crimson/magenta for failure / error / blocked. Never decoration.
* **beUI status palette (adopted).** The vendored beUI agent components (`components/agents/*` — FileDiff, ToolResult, ToolApproval, ApprovalCard, ContextMeter, CodeBlock, StreamingResponse) **and adopted beUI Settings / motion primitives** (`components/motion/*` and `components/settings/*` per `docs/SETTINGS_OVERHAUL_PLAN.md` — Switch, Select, Checkbox, RadioGroup, Input, Alert, AnimatedBadge, Collapsible, SharedLayoutBackground, AnimatedNumber, Table, ThemeToggle) carry the beUI design system's own status palette, **adopted as an approved colour set** for those components: success **emerald** (`bg-emerald-500/10` wash, inset `emerald-500` edge, `text-emerald-600` dark: `text-emerald-400`), failure **rose** (same pattern with `rose-500`/`rose-600`/`rose-400`), warning **amber** (`amber-500/30` border, `amber-500/10` wash, `amber-600`/`amber-400` text), running/info **blue** (`blue-500`/`blue-600`/`blue-400`). Each pairs 1:1 with a semantic family from §2.4 (emerald = success, rose = error, amber = warning, blue = the running state that `--primary-text` carries in app chrome) and the dark-theme `*-400` variants keep text contrast ≥ 4.5:1 on their 10% washes. App-authored chrome outside those components keeps the `--success-*` / `--error-*` / `--warning-*` / `--primary-*` token pairs.
* **Settings surface elevation (`docs/SETTINGS_OVERHAUL_PLAN.md` Phase S0).** Full-pane dialogs with a navigation rail (`SettingsDialog`) **must** separate the nav rail (`bg-sidebar`) from the scrolling content pane (`bg-background`) so `bg-card` containers sit on a contrasting surface instead of flat `#1E2022`-on-`#1E2022` (Carbon) or `#E6EBEF`-on-`#E6EBEF` (Slate).
* **Identity tiles are the only colour outside meaning.** Small `20px`/`24px` rounded-square tiles (workspace initial, provider glyph, agent avatar) may use the primary, success, warning or error wash + text pair (§2.4) as their fill and glyph — never a new hue, and never outside a tile.
* **Icons take a text role** (`--muted-foreground`), never the accent, unless the colour carries meaning (a diff line, a passing check, a failed command, a running tool). An amber pencil next to every file edit is decoration; an amber `M` in a changed-file list is information.
* **Gradients are atmosphere, never paint.** Only two gradient tokens exist — `--gradient-spotlight` and `--gradient-mesh` — both low-alpha washes of the theme's primary and companion accents. They may appear **only** on the window backdrop, the welcome/onboarding surface and empty-canvas states, always behind content. Never on buttons, cards, inputs, headers or text backgrounds.
* **Translucency only when floating.** Translucent surfaces are reserved for floating layers: the command palette, popovers, menus and toasts (`--overlay-surface` + `backdrop-blur-xl`), plus the translucent `--border` hairlines and `--primary-surface` washes anywhere. In-flow surfaces — cards, panels, the rail, the inspector, the composer — are opaque. `backdrop-blur` never appears on an in-flow surface.
* **No glows on controls; no coloured shadows.** Shadows are neutral black alpha (§4). A `1px` inner top highlight (`--highlight`) gives raised surfaces their sheen.
* **Syntax tinting** reuses the approved tokens only — keywords `text-primary-text` (deep blue), strings `text-success-text` (emerald), numbers `text-warning-text` (warm yellow / orange), comments `text-muted-foreground`, plain code `text-foreground`. No new HEX is introduced.
* **Diff lines** use the dedicated `--diff-add-*`, `--diff-del-*` and `--diff-hunk-*` tokens drawn from the color card: emerald for additions, crimson/magenta for deletions, deep blue for hunk headers. Where an exact card value cannot meet a contrast threshold, an accessible variant of the same hue is used for the text role only.

### 2.2 Dark Mode — Carbon (default)

| Role | Token | Value | Measured | Usage |
| :--- | :--- | :--- | :--- | :--- |
| Background (canvas) | `--background` | `#121314` | — | Window canvas, terminal output, diff base |
| Sidebar / chat box | `--sidebar` | `#1E2022` | — | Rail panel, inspector frame, dialog footer |
| Panel / card | `--card` | `#1E2022` | — | Composer, tool cards, panels, modals body |
| Elevated | `--muted` / `--secondary` / `--accent` | `#2A2C2E` | — | Hover rows, secondary buttons, active tabs, skeletons |
| Input fill | `--input` | `#262829` | — | Fill behind text inputs and the palette trigger |
| Popover / dialog | `--popover` | `#242628` | — | Dialogs, full menus, model browser |
| Floating overlay | `--overlay-surface` | `rgba(30, 32, 34, 0.92)` + `backdrop-blur-xl` | — | Command palette, popovers, menus, toasts |
| Hairline border | `--border` | `rgba(242, 240, 235, 0.10)` | `#302F2F` on card | Dividers and resting card borders |
| Interactive boundary | `--border-strong` | `rgba(242, 240, 235, 0.42)` | `3.66:1` on card | Input boundaries and focused controls at rest |
| Text primary | `--foreground` | `#F8F7F4` | `15.26:1` on card | Headings, active labels, body copy |
| Text secondary | `--muted-foreground` | `#B4B0A7` | `7.56:1` on card | Labels, metadata, descriptions, placeholders |
| Text muted | `--text-muted` | `#7B7870` | `3.71:1` on card | **Decorative only** — never meaningful text |
| Primary fill | `--primary` | `#0047AB` | white `8.44:1` | Primary buttons, Send/Stop, active indicators |
| Primary hover | `--primary-hover` | `#003B8E` | white `10.42:1` | Primary button hover |
| Primary text | `--primary-text` | `#7AA7FF` | `6.85:1` on card | Primary accent text, icons, links, selected markers |
| Primary wash | `--primary-surface` | `rgba(0, 71, 171, 0.22)` | wash over card; text `6.18:1` | Active chips, primary badges, selection wash |
| Primary border | `--primary-border` | `rgba(122, 167, 255, 0.45)` | — | Primary badge and selected-card edge |
| Companion accent | `--brand-accent` | `#E66A3B` | `5.05:1` on card | Gradient second light, heatmap hot end, waveform peak |
| Focus ring | `--ring` | `#E66A3B` | `5.05:1` on card, `4.33:1` on muted | Focus rings |
| Destructive text | `--destructive` | `#FF6B7A` | `5.94:1` on card | Validation errors, `text-destructive` |
| Destructive fill | `--destructive-fill` | `#C93A3F` | white `5.05:1` | Solid destructive hover / confirm state |
| Destructive hover | `--destructive-fill-hover` | `#DC2626` | white `4.83:1` | Solid destructive hover |
| Highlight | `--highlight` | `inset 0 1px 0 rgba(255, 255, 255, 0.06)` | — | Top sheen on raised cards, dialogs, palette |
| Spotlight | `--gradient-spotlight` | `radial-gradient(1000px 460px at 50% -160px, rgba(0, 71, 171, 0.28), transparent 70%)` | — | Ambient light on the canvas / welcome surface |
| Mesh | `--gradient-mesh` | `radial-gradient(680px 380px at 12% 0%, rgba(0, 71, 171, 0.28), transparent 65%), radial-gradient(560px 340px at 88% 8%, rgba(230, 106, 59, 0.14), transparent 65%), radial-gradient(520px 320px at 50% 110%, rgba(0, 71, 171, 0.10), transparent 70%)` | — | Welcome / onboarding and empty states only |
| Backdrop | `--backdrop` | `rgba(0, 0, 0, 0.62)` | — | Modal, palette and inspector overlay scrim backdrop |

### 2.3 Light Mode — Slate (explicit choice)

The same identity on the Slate foundation: `#F2F5F7` canvas, `#E6EBEF` sidebar and chat box, `#D3DBE2` elevated, `#272F36` text, the same deep-blue primary, orange companion accent and syntax/diff hues. Every token the dark theme defines is defined here too, so nothing inherits a dark-only value. `--radius` is theme-independent and declared once on `:root`.

| Role | Token | Value | Measured |
| :--- | :--- | :--- | :--- |
| Background (canvas) | `--background` | `#F2F5F7` | — |
| Sidebar / chat box | `--sidebar` | `#E6EBEF` | — |
| Card | `--card` | `#E6EBEF` | `11.31:1` foreground |
| Elevated | `--muted` / `--secondary` / `--accent` | `#D3DBE2` | neutral |
| Input fill | `--input` | `#DCE3E9` | — |
| Popover / dialog | `--popover` | `#FFFFFF` | `13.97:1` foreground |
| Floating overlay | `--overlay-surface` | `rgba(230, 235, 239, 0.94)` + `backdrop-blur-xl` | — |
| Hairline border | `--border` | `rgba(39, 47, 54, 0.12)` | `#D8DFE4` on card |
| Interactive boundary | `--border-strong` | `rgba(39, 47, 54, 0.55)` | `3.17:1` on card |
| Foreground | `--foreground` | `#272F36` | `11.31:1` on card |
| Muted foreground | `--muted-foreground` | `#4E5B66` | `5.81:1` on card |
| Text muted | `--text-muted` | `#64707B` | `4.22:1` on card — **decorative only** |
| Primary fill | `--primary` | `#0047AB` | white `8.44:1` |
| Primary hover | `--primary-hover` | `#003B8E` | white `10.42:1` |
| Primary text | `--primary-text` | `#0047AB` | `7.03:1` on card |
| Primary wash | `--primary-surface` | `rgba(0, 71, 171, 0.10)` | wash over card; text `5.99:1` |
| Primary border | `--primary-border` | `rgba(0, 71, 171, 0.40)` | — |
| Companion accent | `--brand-accent` | `#E66A3B` | graphic use only |
| Focus ring | `--ring` | `#0047AB` | `7.03:1` on card, `6.03:1` on muted |
| Destructive text | `--destructive` | `#B0102E` | `5.91:1` on card |
| Destructive fill | `--destructive-fill` | `#C93A3F` | white `5.05:1` |
| Destructive hover | `--destructive-fill-hover` | `#DC2626` | white `4.83:1` |
| Highlight | `--highlight` | `inset 0 1px 0 rgba(255, 255, 255, 0.90)` | — |
| Spotlight | `--gradient-spotlight` | `radial-gradient(1000px 460px at 50% -160px, rgba(0, 71, 171, 0.10), transparent 70%)` | — |
| Mesh | `--gradient-mesh` | `radial-gradient(680px 380px at 12% 0%, rgba(0, 71, 171, 0.10), transparent 65%), radial-gradient(560px 340px at 88% 8%, rgba(230, 106, 59, 0.08), transparent 65%), radial-gradient(520px 320px at 50% 110%, rgba(0, 71, 171, 0.05), transparent 70%)` | — |
| Backdrop | `--backdrop` | `rgba(39, 47, 54, 0.32)` | — |

### 2.3.1 Input fill vs interactive boundary

`--input` and `--border-strong` are deliberately two tokens:

* `--input` is the **fill tint** behind text fields and the palette trigger. It stays close to the surface so text and placeholders read comfortably (placeholder `--muted-foreground` on `--input`: `6.85:1` dark, `5.38:1` light).
* `--border-strong` is the **boundary** and carries the `3:1` non-text requirement (`3.66:1` dark, `3.17:1` light on card). Hairline `--border` is decorative separation only and never the sole boundary of an interactive control.

### 2.4 Semantic extensions

Three semantic families are defined so status is never conveyed by the accent alone:

| Family | Dark `bg` / `border` / `text` | Light `bg` / `border` / `text` |
| :--- | :--- | :--- |
| Success | `#0F2A1F` / `#1D5A41` / `#3ED598` | `#E6F5EE` / `#A7DFC7` / `#007A4A` |
| Warning | `#2B2510` / `#6B5A16` / `#E8D124` | `#FBEFE6` / `#F0C4A8` / `#A6451A` |
| Error | `#2E1119` / `#7A1F33` / `#FF6B7A` | `#FCE9EC` / `#F3B4BE` / `#B0102E` |

Diff line colours, driven by the color-card palette and semantic tokens:

| Role | Dark | Light |
| :--- | :--- | :--- |
| Addition | bg `rgba(0, 158, 96, 0.16)` · text `#3ED598` | bg `rgba(0, 158, 96, 0.12)` · text `#006B41` |
| Deletion | bg `rgba(220, 20, 60, 0.14)` · text `#FF7A8A` | bg `rgba(220, 20, 60, 0.10)` · text `#A30D2D` |
| Hunk header | bg `rgba(0, 71, 171, 0.20)` · text `#7AA7FF` | bg `rgba(0, 71, 171, 0.10)` · text `#0047AB` |

Force member status colours: idle `--muted-foreground` dot · working `--primary-text` dot · waiting `--warning-text` dot · done `--success-text` dot · failed `--error-text` dot · stopped `--text-muted` dot. Always dot + plain label (§5.7).

### 2.5 Vocabulary

shadcn's variable names are canonical, so generated UI SDK primitives resolve unchanged. Vibe aliases resolve to the same variables:

| Vibe alias | Resolves to |
| :--- | :--- |
| `--surface-1`, `--surface-2`, `--surface-3` | `--card`, `--muted`, `--popover` |
| `--hairline`, `--hairline-strong` | `--border`, `--border-strong` |
| `--brand`, `--brand-hover`, `--brand-text`, `--brand-surface`, `--brand-border` | `--primary`, `--primary-hover`, `--primary-text`, `--primary-surface`, `--primary-border` |
| `--brand-accent` | the companion accent (bright orange `#E66A3B`) |
| `--success-bg` / `--success-border` / `--success-text` | success family |
| `--warning-bg` / `--warning-border` / `--warning-text` | warning family |
| `--error-bg` / `--error-border` / `--error-text` | error family |
| `--diff-add-bg` / `--diff-add-text`, `--diff-del-bg` / `--diff-del-text`, `--diff-hunk-bg` / `--diff-hunk-text` | diff roles above |
| `--status-idle` / `--status-working` / `--status-waiting` / `--status-done` / `--status-failed` / `--status-stopped` | muted-foreground / primary-text / warning-text / success-text / error-text / text-muted |
| `--sidebar-foreground`, `--sidebar-primary`, `--sidebar-primary-foreground`, `--sidebar-accent`, `--sidebar-border`, `--sidebar-ring` | shadcn sidebar set (`--sidebar-primary` = `--primary`, ring = `--ring`) |
| `--heat-0` … `--heat-4` | heatmap intensity steps: `--heat-0` = `--muted`; dark `--heat-1` `rgba(0, 71, 171, 0.30)`, `--heat-2` `rgba(0, 71, 171, 0.55)`, `--heat-3` = `--primary`, `--heat-4` = `--brand-accent`; light `--heat-1` `rgba(0, 71, 171, 0.18)`, `--heat-2` `rgba(0, 71, 171, 0.42)`, `--heat-3` = `--primary`, `--heat-4` = `--brand-accent` |

No other aliases exist. In particular, no legacy names from any other product's palette are carried forward.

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
5. **Gradients and translucency follow §2.1 in both themes.** No appearance introduces blur on in-flow surfaces, coloured shadows or glows.
6. **The accents follow the theme.** Both themes use deep blue `#0047AB` primary and bright orange `#E66A3B` companion accent; Carbon uses the orange focus ring and Slate uses the deep-blue focus ring. Where a card value cannot meet a contrast threshold, an accessible variant of the same hue is used for that role only.

### 2.7 Measured contrast outcomes

Measured from the resolved sRGB values with WCAG 2.x relative luminance; alpha composited in gamma-encoded sRGB (as browsers do). Asserted by the theme-token tests in `apps/web/src/lib/__tests__/theme-tokens.test.ts`.

| Pair | Carbon (dark) | Slate (light) |
| :--- | ---: | ---: |
| Body text / card | `15.26:1` | `11.31:1` |
| Body text / background | `17.36:1` | `12.40:1` |
| Secondary text / card | `7.56:1` | `5.81:1` |
| Secondary text / background | `8.60:1` | `6.37:1` |
| Secondary text / input fill | `6.85:1` | `5.38:1` |
| Primary text / card | `6.85:1` | `7.03:1` |
| Primary text / primary wash over card | `6.18:1` | `5.99:1` |
| White on primary fill | `8.44:1` | `8.44:1` |
| White on primary hover | `10.42:1` | `10.42:1` |
| Focus ring / card | `5.05:1` | `7.03:1` |
| Focus ring / muted | `4.33:1` | `6.03:1` |
| Interactive boundary / card | `3.66:1` | `3.17:1` |
| Interactive boundary / background | `3.74:1` | `3.27:1` |
| Success text / success bg | `8.15:1` | `4.81:1` |
| Warning text / warning bg | `9.88:1` | `5.33:1` |
| Error text / error bg | `6.31:1` | `6.08:1` |
| Diff addition text / addition bg over card | `7.11:1` | `4.85:1` |
| Diff deletion text / deletion bg over card | `6.05:1` | `5.63:1` |
| White on destructive fill / hover | `5.05:1` / `4.83:1` | `5.05:1` / `4.83:1` |
| Text muted / card *(decorative only)* | `3.71:1` | `4.22:1` |

The token set passes every required pair in both themes (body and secondary text on background/card/muted/sidebar/popover, placeholder on input, primary and hover button text, primary text on washes, success/warning/error families, diff additions/deletions/hunk headers, focus rings, interactive boundaries).

---

## 3. Typography

Only **two** font families are permitted:
* **UI / Sans:** `'DM Sans Variable', 'DM Sans', ui-sans-serif, system-ui, sans-serif`
* **Code / Telemetry / Mono:** `'JetBrains Mono Variable', 'JetBrains Mono', ui-monospace, SFMono-Regular, monospace`

Both are bundled locally via `@fontsource-variable/dm-sans` and `@fontsource-variable/jetbrains-mono` and imported in `apps/web/src/main.tsx` at the weights the type scale uses (DM Sans 450 / 550 / 600, JetBrains Mono 400 / 500), so Vite serves the assets from the same origin and the CSP can stay `default-src 'self'`. No external font host is requested.

### Label case rule
* **Section labels.** Use sentence case, 12px DM Sans and normal tracking for navigation, Settings and inspector labels. Reserve uppercase for short codes and compact data headers.
* **Everything else is sentence case.** Buttons, menu items, titles, body copy, badges (`Blocked`, `Needs approval`). Never all-caps sentences.
* **Literal identifiers stay mono.** Status values that are identifiers — `FAILED (EXIT 1)`, file paths, commands — render in `font-mono` with normal case as written.

### Type Scale

| Token | Size | Line Height | Weight | Tracking | Usage |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `text-display` | `26px` | `32px` | `600` | `-0.02em` | Welcome / onboarding headings, empty-state titles, Force run title |
| `text-title` | `16px` | `22px` | `600` | `-0.01em` | Dialog headers, inspector panel titles, Settings section titles |
| `text-body` | `14px` | `22px` | `450` | `0` | Agent narrative, composer, paragraphs, settings copy |
| `text-ui` | `13px` | `18px` | `550` | `0` | Rail items, buttons, menu items, table cells |
| `text-code` | `12px` | `18px` | `400` | `0` | Shell output, diff, file paths, board messages, code blocks |
| `text-micro` | `12px` | `16px` | `550` | `0` | Section labels, badges, readouts, `kbd` chips |

Numbers use `tabular-nums` and one format across a screen. Weights in use: `450` (body), `550` (UI/micro), `600` (titles). No `700+` in UI.

---

### Iconography — Neat Icons

All icons come from **Neat Icons** ([neaticons.com](https://neaticons.com/), `@neaticons/react`). No other icon library (no Phosphor, no Lucide, no emoji as icons, no hand-drawn SVGs; the only image assets are the official logo and its resized copies).

* **Style:** **Rounded Line** (the package's default entry, `@neaticons/react`) on the 24px grid at `1.5px` stroke. The filled `@neaticons/react/rounded-solid` subpath is used only for the pressed/active state of a toggle or the solid Stop glyph — never mixed inside one row.
* **Sizes:** `size={14}` inline in `text-micro` rows and badges, `size={16}` (default) in buttons, rail rows, tabs and menus, `size={20}` in the palette trigger, empty-state tiles and the main header. Never scale an icon with CSS transforms or arbitrary sizes.
* **Colour:** icons inherit `currentColor` (`--muted-foreground` by default; `--foreground` on hover/active; `--primary-text` for the selected nav/tab glyph and the running-tool glyph). Semantic colours only where §2.1 allows meaning. Never hardcode a hex on an icon.
* **Accessibility:** icon-only buttons always carry `aria-label`; icons beside a visible label are decorative (`aria-hidden="true"`, no `title`). An icon with no visible label uses the `title` prop, which gives it an accessible name.
* **Component names** used in this file are Neat Icons component names: `Search`, `Plus`, `Close`, `Check`, `ChevronRight`, `ChevronDown`, `ChevronUp`, `ChevronLeft`, `ArrowDown`, `ArrowUp`, `MoreHorizontal`, `MoreVertical`, `Trash`, `Settings`, `Sliders`, `Command`, `Code`, `Chat`, `Users`, `UserGroup`, `Folder`, `FolderOpen`, `Files`, `FileText`, `GitBranch`, `Terminal`, `Attachment`, `Send`, `Stop`, `Play`, `Pause`, `Refresh`, `Undo`, `Redo`, `Copy`, `Download`, `Upload`, `Eye`, `Globe`, `Shield`, `Lock`, `Unlock`, `Notification`, `Clock`, `Hourglass`, `AlertCircle`, `AlertTriangle`, `InfoCircle`, `CheckCircle`, `CloseCircle`, `HelpCircle`, `LayoutSidebar`, `List`, `Grid`, `Table`, `Sparkles`, `Bot`, `Brain`, `Activity`, `ChartLine`, `ChartBar`, `Database`, `Wrench`, `Flag`, `Ban`, `Tag`, `Star`, `Bookmark`, `Calendar`, `Mail`, `Image`, `Link`, `ExternalLink`, `Filter`, `Layers`, `Monitor`, `Laptop`, `Browser`, `MagicWand`.
* **Editions:** the free npm edition ships **201 icons** in all six styles under the free license — free for personal and commercial use, but do not resell or redistribute them as an icon set. The full 8,832-icon set needs a Neat Icons Personal or Team license; until a license key is added, use only free-edition icons (pick the nearest free glyph when one is missing) and never copy paid icons into the repo.
* **Brand mark:** the official logo (§1) is an image asset rendered through `VibeGlyph`, not an icon — never a Neat Icons import.
* **Brand logos — SVGL:** third-party brand marks (GitHub, model providers, integrations) come from **SVGL** ([svgl.app](https://svgl.app/), MIT) through its shadcn registry (`@svgl/<name>`). A brand logo is brand artwork, not a UI icon: it keeps its own colours (use the light/dark variant when SVGL provides both), is never recoloured to a token, and appears only where the brand itself is the subject — provider cards, PR links, About/attribution. Everything else uses Neat Icons.

---

## 4. Spacing, Radius, Elevation, Motion & Breakpoints

### Spacing (`4px` grid)
Tailwind's standard scale, strictly: `1, 1.5, 2, 2.5, 3, 4, 5, 6, 8`. Fixed structural sizes are written as explicit values because Tailwind 4 has no named `width`/`height` theme keys:

| Element | Size |
| :--- | :--- |
| Window default / minimum | `1440 × 900` / `1024 × 680` (Tauri `tauri.conf.json`) |
| Shell gutter | `8px` around and between the floating panels (`p-2 gap-2`) |
| Rail panel | floating `rounded-xl` panel — expanded `256px` default, resizable `200px–360px` (persisted), collapsed icon rail `56px`; off-canvas overlay below `lg` |
| Main panel | floating `rounded-xl` panel filling the rest; top **main header** `h-11` (`44px`) — drag region, window controls |
| Session tab strip | `h-9` (`36px`) inside the main panel |
| Right inspector | `360px` default (`440px` when the Document tab is active), resizable `300px–560px`; docked inside the main panel at `xl` (≥ 1280px), overlay below `xl` |
| Agent canvas | one width: `max-w-[1080px]` (`CANVAS_MAX_WIDTH`), centered with symmetric `px-6 sm:px-8` for both transcript and composer |
| Composer dock | `max-w-[860px]` / `max-w-[1080px]` matching the canvas width, `px-6 sm:px-8` |
| Command palette | `max-w-[640px]`, top offset `88px`, results `max-h-[380px]` |
| Force panel | inspector Force tab (or `360px` overlay below `xl`) |

### Border Radius
Derived from `--radius: 0.5rem` (`8px`):

| Token | Size | Usage |
| :--- | :--- | :--- |
| `rounded-sm` | `4px` | Badges, inline code, `kbd` chips |
| `rounded-md` | `6px` | Buttons, inputs, menu items, nav rows, identity tiles |
| `rounded-lg` | `8px` | Tool cards, diff cards, alerts, tables, empty-state icon tiles |
| `rounded-xl` | `12px` | Settings, shared dialogs and command palette |
| `rounded-2xl` | `16px` | Composer and welcome overlay |
| `rounded-full` | — | Status dots, context ring, pills, switches |

Nested radius: an inner radius equals the outer radius minus the padding between them, never less than `4px`.

### Elevation & gradients
Resting cards and rows use a hairline. Reserve depth for overlays. Hover changes the surface or text color without moving the control or adding a shadow.

* **Popover, menu and toast** use `shadow-popover` with a short contact shadow and a softer 20px blur.
* **Dialog and palette** use `shadow-dialog` and `shadow-palette` with a 12px contact shadow and 48px falloff. Use one shadow utility per surface. Adding `shadow-highlight` overrides elevation during class merging.
* **Raised cards** may use the inset `--highlight` on its own.
* **Rail and main panel** share a hairline with no gap or shadow.

Ambient gradients (`--gradient-spotlight`, `--gradient-mesh`) follow §2.1: window backdrop, welcome surface and empty-canvas states only, behind content.

### Breakpoints (Tailwind default)
`sm 640px` · `md 768px` · `lg 1024px` · `xl 1280px`. The window minimum is `1024px`, so `lg` is always satisfied; the shell adapts to window width with `xl` (inspector docking), `lg` and container queries: `@container/composer`, `@container/canvas`, `@container/diff`, `@container/force`, `@container/inspector`.

### Motion (Animate UI + Motion)
Motion is provided by **Animate UI** ([animate-ui.com](https://animate-ui.com/), `@animate-ui/react`, built on **Motion**) — springs and short tweens with a strong ease-out. The same rules govern any Vibe-specific motion written with Motion directly.

* **Easing tokens:** `--ease-out: cubic-bezier(0.23, 1, 0.32, 1)` (strong ease-out for enters), `--ease-in-out: cubic-bezier(0.77, 0, 0.175, 1)` (on-screen movement), `--ease-drawer: cubic-bezier(0.32, 0.72, 0, 1)` (panel slides). Never `ease-in` on UI.
* **Durations:** `100ms` press feedback, `140ms` pointer-opened popovers, menus and tab indicators, `200ms` inspector and rail slides. Exits are quicker than entrances (`90ms`). UI motion stays under `300ms`.
* **Properties:** `transform` and `opacity` only. Entrances start from `scale(0.97)` + `opacity: 0` (never `scale(0)`); trigger-anchored popovers and menus set `transform-origin` at the trigger, modals stay centred. `height` only where a disclosure has no transform equivalent.
* **Springs:** for gesture-driven or interruptible motion (drag, swipe, magnetic/ripple buttons) use Motion springs — `{ type: "spring", duration: 0.4, bounce: 0 }` by default; bounce `0.1–0.3` only after a flick. Never bounce a menu that simply faded in.
* **Keyboard never waits.** Keyboard-initiated actions change state at once: the command palette (`Ctrl+K`) opens and closes with no entrance animation, arrow-key highlights and tab/radio selections take effect immediately while the highlight glides, and focus returns to the trigger at once — never after an exit animation.
* **Hover motion is gated** on `@media (hover: hover) and (pointer: fine)`.
* **Animate UI components:** `AnimateUIProvider` (from `@animate-ui/react/provider`) wraps the app with `tempo={1}` (one pace multiplier for every animation) and `checkAnimation="draw"`. Animate UI's animated primitives and components (tabs, switch, checkbox, radio-group, toast, progress, sliding number, tooltip, auto-height, …) live in `src/components/ui/` like every other primitive and keep their library's roles, ARIA and focus management. Where a shadcn/ui component is built on Radix UI, Base UI or React Aria, `pnpm dlx @animate-ui/cli@latest animate <component>` swaps its primitive import for `@animate-ui/react/primitives/<base>`; UI SDK-based components are animated with Motion under the same rules. The CLI removes the tw-animate-css utilities it replaces — those classes are never hand-written.
* **Micro-animations:** pointer-opened popovers and menus fade + rise `4px` and scale `0.98 → 1`; the ThinkingOrb animates while a run streams (the only looping motion in the app — it unmounts when the run ends); the streaming caret blinks; the context ring and ring meter ease their arc over `200ms`; toasts slide in and out on the same path.
* **Transition recipes — Transitions.dev:** the standard transition recipes and the agent-state recipes (thinking states, reasoning stream, streaming text, matrix dot loader) follow the **Transitions.dev** library ([transitions.dev/library.html](https://transitions.dev/library.html), CSS + React): modal open/close, panel reveal, toast open/close, tabs sliding, accordion, tooltip, origin-aware menu dropdown, checkbox check, toggle, skeleton loader and reveal, error state shake, success check, number pop-in / spinning counter, text states swap, icon swap. Install the free skill with `npx skills add Jakubantalik/transitions.dev` (add `-s transitions-polish` to align existing motion to its token scale); Pro recipes need a Transitions Pro plan and are not used by default. A recipe is a reference, not a dependency: where it conflicts with this section (duration, easing, transform/opacity, keyboard rule, reduced motion, hover gating), **§4 wins**. Our Vibe-specific motion (waveform, ring meter, heatmap) stays custom under §4.
* **Reduced motion:** handled by Animate UI with no setup — `prefers-reduced-motion: reduce` drops movement and keeps meaning: overlays fade in place, disclosures change height at once, indicators and thumbs jump, icons and looping effects (the waveform, caret, heatmap pulse) stop.
* **Reduced transparency:** under `prefers-reduced-transparency: reduce`, `--overlay-surface` resolves to solid `--popover` and `backdrop-blur` drops to none.

---

## 5. Component Specifications

Every component implements all states it can reach: **Default, Hover, Focus, Disabled, Loading, Error**, plus **Selected / Active**, **Empty** and **Pressed** where applicable. Where a component omits a state, it inherits the treatment in §5.0. All components are built on **UI SDK** primitives (`@ui-sdk/react/*`) wrapped in `apps/web/src/components/ui/`.

Agent-specific components — chat composer, response stream, AI answer, reasoning summary, thinking state, run controls, tool call card, tool activity, approval card/gates, permission request, token budget, context window/compaction, model picker, trace waterfall, agent monitor/crew/fleet/handoff — may start from **Affect UI** ([affectui.com](https://www.affectui.com/)) and be restyled to this section (§9). Where §5 defines a component, the §5 spec wins on structure, states, colour and accessibility.

### 5.0 State inheritance
Animated primitives come from Animate UI and keep their library's accessibility (roles, ARIA, focus management); animation never delays focus return or keyboard interaction. Default uses the component surface. Hover uses `--muted` on interactive children (never the only affordance). Focus uses §7 (`ring-2 ring-ring` + `2px` offset). Active/pressed uses a distinct pressed tone (`--accent`) or `aria-pressed="true"`. Selected/current uses `--muted` plus a non-colour marker (weight, primary bar, check). Disabled keeps readable secondary text and suppresses interaction (`cursor: not-allowed`). Loading uses an inline spinner or a solid `--muted` skeleton at final size; repeat submits are blocked. Error uses the error surface with an explicit message and a recovery action. Static containers inherit hover and focus through their interactive children.

### 5.1 Buttons

| Variant | Default | Hover | Focus | Disabled | Loading | Error |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **Primary** (`Send`, `Open folder`, `Apply selected`) | `bg-primary text-white rounded-md text-ui font-medium` | `bg-primary-hover` | `ring-2 ring-ring` offset `2px` | `bg-muted text-text-muted` | `14px` monochrome spinner, pointer events off, label kept for assistive tech | error surface `--error-bg` / `--error-border` / `--error-text` + inline reason |
| **Secondary** | `bg-muted text-foreground border border-border rounded-md` | `bg-accent border-border-strong` | ring | `text-text-muted` | spinner | error surface |
| **Ghost / Icon** (`aria-label` required) | `bg-transparent text-muted-foreground rounded-md` | `bg-muted text-foreground` | ring | `text-text-muted` | spinner | — |
| **Destructive** (`Delete session`, `Revert turn`, `Remove workspace`) | `bg-error-bg text-error-text border border-error-border rounded-md` | `bg-destructive-fill-hover text-white border-transparent` | ring | `bg-muted text-text-muted` | spinner + disabled confirm | `role="alert"` message under the action |
| **Quiet text button** | no border, no fill — `text-muted-foreground` | `bg-muted text-foreground` | ring | `text-text-muted` | — | — |
| **Segmented / toggle** (`aria-pressed`, e.g. Code/Chat, Preview/Edit, Dark/Light/System) | `text-muted-foreground rounded-md` | `bg-muted text-foreground` | ring | — | — | — |
| **Selected / pressed** | `bg-muted text-foreground font-medium` + non-colour marker (check or `border-s-2 border-primary`) | — | ring | — | — | — |

Use `sm` (32px) for compact actions, default (36px) for form actions, and matching `icon-sm` or `icon` sizes. Shared controls use a 6px radius. Merge variant classes through `@/lib/utils` so project type sizes survive foreground color changes. While a run streams, the primary submit button becomes a solid square **Stop** icon button (same primary fill). Every icon-only button carries an `aria-label`. Shortcut-bearing buttons render a trailing `kbd` chip (§5.7).

### 5.2 Inputs

| Input | Default | Hover | Focus | Disabled | Loading | Error |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **Text / Password / Search** | `bg-background text-foreground placeholder:text-muted-foreground` + `1px --border-strong`, `rounded-md`, `text-ui` | `border-muted-foreground` | keyboard outline | `bg-sidebar text-text-muted` | inline spinner in trailing slot | `border-destructive` + `11px` helper text below, linked by `aria-describedby` |
| **Textarea** (Document panel, forms) | as Text, `min-h-[120px]`, `font-mono text-code` in the Document panel | `border-foreground` | `border-ring ring-2 ring-ring` | as Text | — | as Text |
| **Select / Combobox** (provider, model, effort) | `bg-background border --border-strong rounded-md text-ui` + chevron | `border-muted-foreground` | keyboard outline | `text-text-muted` | spinner replaces chevron | `border-destructive` + message |
| **Checkbox / Radio** (remember approval, apply private, theme radio-group) | `border --border-strong`, checked `bg-primary` + check glyph (non-colour) | `border-foreground` | ring on the control | `text-text-muted` | — | — |
| **Switch / Toggle** (shell execution, preferences) | 40 × 24px track with 16px thumb. Off uses `bg-border-strong`. On uses `bg-primary` in Slate and `bg-primary-text` in Carbon with `aria-checked` | track `--muted-foreground` | ring | `opacity-50` | — | — |
| **Composer container** | `bg-card border border-border rounded-2xl`; textarea has no own pill/outline; toolbar controls are pills and circles — circular `+` attach (`h-8 w-8 rounded-full border border-border`), mode / permission / model triggers as `h-8 rounded-full border border-border bg-muted px-3` pills (permission keeps its semantic wash), silver send button with a contrasting fallback and no halo. The monochrome border runs only during streaming with motion enabled | — | keyboard focus paints the outer `2px --ring` (pointer focus keeps the `--border` hairline) | `opacity-60` | submit shows Stop while streaming | inline error strip above toolbar (`role="alert"`) |

Composer textarea keeps implicit textbox semantics (no `combobox` role on a multiline control), uses `aria-autocomplete="list"`, `aria-controls`, `aria-activedescendant` for `/` and `@` palettes, guards IME composition (`isComposing` / 229), supports multiple `@file` mentions per line (Unicode and spaced filenames, nested paths), and shows an honest `! shell (disabled)` hint when shell execution is off. While streaming, the submit button becomes a solid square Stop icon. The toolbar uses `@container/composer`: provider details collapse into a labelled icon trigger below `@2xl/composer`; controls arrange into two intentional compact rows below `@lg/composer` while Send/Stop and the permission selector stay visible.

In **Chat Mode** the mode dropdown (`Build`, `Plan`, `Run /next`, `Ask`, `Force`) and Permission selector are hidden, the placeholder is `Message the model…`, the hint is `/ commands · attach files or images`, `@` file / `#` skill / `!` shell triggers are disabled, and the slash palette offers only `/compact` and `/clear`; Attach files, Provider/Model/Reasoning Effort and Send/Stop remain.

### 5.3 Command palette & quick open (`Ctrl+K` / `Ctrl+P`)

The command palette is the keyboard-first entry point to every action; quick open is the same component in files mode.

* **Overlay:** fixed inset-0 `bg-backdrop` (no blur on the backdrop); the palette sits at top `88px`, centered, `max-w-[640px]`, `bg-overlay-surface backdrop-blur-xl border border-border rounded-xl shadow-palette`.
* **Search row (`h-12 px-4`):** search glyph (`text-muted-foreground`), borderless input `text-body`, trailing `kbd` `Esc` chip.
* **Scope chips (`px-3 py-2 border-b border-border`):** `All` · `Commands` · `Sessions` · `Files` (`h-7 rounded-full px-2.5 text-ui`; selected `bg-primary-surface text-primary-text border border-primary-border`).
* **Results (`max-h-[380px] overflow-y-auto p-1.5`):** sections with uppercase `text-micro text-muted-foreground` headers (`Commands`, `Sessions`, `Workspaces`, `Files`, `Models`). Items are `h-9 rounded-md px-2.5 text-ui` rows: leading glyph, label, optional description (`text-micro text-muted-foreground`), trailing `kbd` hint. Hover `bg-muted`. Selected item `bg-muted text-foreground` with a `2px` primary leading bar and `aria-selected="true"`. Disabled items `text-text-muted`.
* **Footer (`h-8 px-4 border-t border-border font-mono text-micro text-muted-foreground`):** `↑↓ navigate · ↵ select · esc close`.
* **States:** Default (open, focus trapped, selection on first item); Loading (sessions/files still loading — inline spinner + `Loading…`); Empty (`No commands match "<query>"`, with a quiet `Clear search` action); Error (inline error family row + `Retry`); Disabled (items whose precondition is unmet — e.g. `Run /next` without `PLAN.md` — show the reason in the description).
* **Behaviour:** opens with `Ctrl+K` (commands, sessions, workspaces) or `Ctrl+P` (files in the active workspace); typing filters all sections; `↑`/`↓`/`Home`/`End` move; `Enter` runs; `Esc` closes and returns focus to the previously focused control. Commands: `New session`, `New chat`, `Open folder`, `Toggle sidebar`, `Toggle inspector`, `Switch theme`, `Run /next`, `Launch Force`, `Compact session`, `Export .md`, `Open settings`, plus the open workspaces and recent sessions. Quick open with no workspace shows `Open a folder to search files`.
* **Entry points:** the rail palette trigger (§5.6) and the `Ctrl+K` shortcut.

### 5.4 Modals, popovers & overlays

* **Backdrop:** `--backdrop`. No blur on the backdrop.
* **Dialog:** `bg-popover border border-border rounded-xl shadow-dialog` with a bordered header (`border-b border-border px-4 py-3`), scrollable body and a `--sidebar` footer (`border-t border-border`). Focus is trapped; Escape closes; focus returns to the control that opened it.
* **Popover / Menu:** `bg-popover border border-border rounded-lg shadow-popover`; items `h-8 rounded-md px-2.5 text-ui`; hover/selected `bg-muted text-foreground`; destructive item `text-error-text` hover `bg-error-bg`.
* **States:** Default (open, focus trapped), Hover (menu item `bg-muted`), Focus (ring on items), Disabled (disabled confirm while loading), Loading (confirm button spinner; repeat submits blocked), Error (`role="alert"` inline in the body; the dialog stays open so the user can retry), Selected (radio menu item closes on selection; checked marker non-colour).
* **Behaviour:** Escape closes; focus is trapped inside and returns to the control that opened it. Overlays register Escape handlers on a shared priority stack so the visually topmost active layer closes first (inspector overlay < mobile rail < command palette < Settings), while visible native/UI-SDK dialogs and menus own Escape themselves so lower layers stay open. Confirm buttons are disabled while loading.
* **Inspector — Document panel:** the inspector's Document tab (`lg:w-[440px]`, overlay below `xl`) with presets (`PLAN.md`, `AGENTS.md`, `README.md`, `NOTES.md`), editable filename, `Preview` / `Edit` toggle, monospace `Textarea`, safe `MarkdownText` preview, and `Copy` (`Copied`) / `Export .md` / `Clear` actions; empty preview copy reads `Click Send to Document on any reply or code block, or switch to Edit to write Markdown.`
* **Settings and About** share the floating dialog in §6.5. Trap focus inside the topmost dialog. Escape dismisses a menu or confirmation first. When Settings closes, clear API key drafts and return focus to the opening control or the visible rail trigger.

### 5.5 Cards (Tool Execution, Diff, Telemetry, Force)

* **Default:** `bg-card border border-border rounded-lg shadow-highlight overflow-hidden` (compact card padding `16px`).
* **Hover:** `bg-muted` on interactive rows.
* **Focus:** `ring-2 ring-ring` on the trigger.
* **Loading:** a `--muted` badge with a static `RUNNING` label and a pulsing primary dot.
* **Error:** header border `--error-border`; badge switches to the error surface.
* **Read-only tool rows:** compact `Read file` / `Search code` / `List files` / `Web fetch` calls render as quiet flat inline rows — a small `text-primary-text` icon (`Globe` for `Web fetch`), a neutral mono verb (`text-muted-foreground`) and a truncated mono target (`text-foreground`). Blocked or failed `Web fetch` calls remain expandable with the `Blocked` / `Failed` status visible. Mutating `Edit file`, `Git diff`, `Run command` cards use sentence-case labels and plain statuses (`Running`, `Blocked`, `Failed (exit N)`, `Truncated`, `Done`) with no boxed uppercase badges.
* **Grouped exploration:** two or more consecutive completed, clean read-only calls collapse into a hairline `<details className="rounded-lg border border-border bg-card">` (collapsed by default, `ChevronRight` summary with muted label + count + preview); expanding renders each `ToolCallCard` in a `border-t border-border` row. Running, failed, blocked, truncated, mutating and non-tool parts remain individual in order.
* **Diff card states:** a single collapsible `Changes` card (files count, `+`/`−`, Refresh icon button, file list, diff preview, `Discard changes` footer with confirmation dialog). Loading (`Loading changes…`), empty (`No changes yet.`), changed, truncated (`This diff is too large to preview. Review it in the terminal or editor.`), and error/unavailable (`Could not load changes.` / `Changes unavailable.`) with an explicit Retry. Stale workspace responses are discarded rather than painted over the new tab. Discard requires a current successful non-truncated review and is disabled while a refresh is pending or conflicting. There is no PR shipping, branch, commit or GitHub token UI — the agent uses the shell with the user's own SSH/auth. Diff review is responsive to the available container width (`@container/diff`).
* **Approval card** (tool call awaiting the user): `bg-card border --warning-border rounded-lg shadow-highlight`, header with the tool verb + `NEEDS APPROVAL` warning badge, body showing command / path / cwd / mode / reason in mono `text-code`, footer buttons `Deny` (secondary) and `Approve` (primary) plus a `Remember for session` checkbox. States: default, focus ring per button, disabled while submitting, loading spinner on the chosen button, error inline `role="alert"` if the decision fails. Denied calls render as a `BLOCKED` card (error family badge) with the reason.
* **Revert-turn affordance:** a quiet text button on the turn card (`Revert`) that opens the confirm dialog (§6.6); loading shows a spinner; success shows a success toast.
* **Telemetry cards** (inspector Context panel): `bg-card border border-border rounded-lg p-3 shadow-highlight`, label `text-micro uppercase text-muted-foreground`, value `font-mono text-body tabular-nums text-foreground`. Missing values render `—`, never `0`.
* **Force roster card** (inspector Force panel): `bg-card border border-border rounded-lg p-3 shadow-highlight`; header row = status dot (§5.7) + agent name (`text-ui font-medium text-foreground`) + role badge (`Major` = primary badge, `Captain` = outline badge, `Private` = neutral badge); body = current tool (mono `text-code text-muted-foreground`), tokens used (`font-mono text-micro tabular-nums`), and a 1-line diff summary (`N files +a −d`, additions `--success-text`, deletions `--error-text`); footer = quiet actions `Message` and `Stop`. Selected row: `border-primary-border bg-primary-surface` (primary selected state). States: idle/working/waiting/done/failed/stopped per §2.4; loading skeleton rows at final size; error = error-family border + `Retry` quiet action.

### 5.6 Navigation — Rail panel, Main header, Inspector

The shell is a full-bleed two-column layout (§6.2): the **rail panel** on the start side and the **main panel** holding the main header, canvas and inspector, separated by a hairline divider. The window itself is frameless and transparent with `rounded-lg` (8px) corners, so no panel carries a rounded card border or shadow. There is no session tab strip, no bottom status strip and no native menubar — the sidebar lists every project and conversation, and the header shows the active conversation. Pressing and holding on any non-interactive surface drags the window.

* **Rail panel (`w-64` expanded / `w-14` collapsed, full height, `bg-sidebar border-e border-border`, resizable `200–360px` via a trailing-edge `role="separator"` — pointer drag, keyboard arrows `±16px`, `Home`/`End`, double-click resets to `256px`, persisted; toggle `Ctrl+B`):**
  * **Brand row (`h-11 px-3`):** the **Vibe logo** (`VibeGlyph`, 24px rounded tile, §1) + `Mothership Vibe` (`text-ui font-medium text-foreground`), then the **Collapse sidebar** icon button (`Ctrl+B`).
  * **New session** and **New chat** share the compact, start-aligned Search row treatment. The active Cockpit row uses the blue selection surface. Below 768px, keep the compact icon rail and expand navigation over the canvas. Escape closes navigation before the inspector. Preserve desktop collapse preferences across resizes.
  * **Search row (`h-8 rounded-lg px-2.5 text-ui text-muted-foreground`):** search glyph + `Search`; hover `bg-muted text-foreground`; focus ring; opens the command palette (§5.3). No inline search input.
  * **Projects section** (quiet `text-micro text-muted-foreground` header with a trailing `+` icon button, `Open folder`): workspace rows (`h-8 rounded-lg px-2 text-ui`) with an expand chevron, a 20px **identity tile** (first letter, §5.7), and the name; hover reveals a `+` button (`New session in <name>`). Each expanded workspace nests its session rows (title + relative time, hover `Trash` delete with `aria-label="Delete <title>"` opening the `Delete conversation?` confirm dialog); the active session is `bg-muted text-foreground font-medium`. No branch/status/model metadata on rows.
  * **Chats section** (quiet header; trailing `+` only when the primary button is not `New chat`): flat chat rows with title + relative time; empty copy `No chats yet.`
  * **Force runs section** (when any run exists): run rows with status dot + title + relative time; finished runs open read-only.
  * **Footer (`p-2 border-t border-border`):** a single `Settings` row (`Ctrl+,`).
  * Collapsed rail (`56px`): logo-only expand button, Search, primary `+`, workspace identity tiles, Settings; each with `aria-label` and a tooltip.
* **Main header (`h-11 px-3`, `bg-background border-b border-border`, Tauri `decorations: false` + `data-tauri-drag-region`):**
  * Left: breadcrumb `Chat | <workspace name> | No folder / <session title>` (`text-ui`, muted parent, foreground current), inline rename input, and the `…` session actions menu (`Rename`, `Export as Markdown`, `Delete`).
  * Right: the **Force indicator** when a Force run is active (primary badge `Force · 2 working` + status dot, toggles the inspector Force tab), the **inspector toggle** (`Ctrl+Shift+I`), and the **window controls** (`minimize`, `maximize/restore`, `close`, each `40×40`; close hover `bg-destructive-fill text-white`). The ContextMeter lives in the composer dock (§6.2), next to Send/Stop — not in the header.
  * There is no native menubar or window title bar — `decorations: false` plus a transparent window with `8px` (`rounded-lg`) shell corners, so the header drag region is the only chrome. Tray actions live in the system tray (§6.8).
* **Inspector (right, docked inside the main panel, `w-[360px]` default, `w-[440px]` on Document, `bg-sidebar border-s border-border`, resizable `300–560px`, toggle `Ctrl+Shift+I`; docked in-flow at `xl`, overlay below `xl`):** tab bar (`min-h-9 border-b border-border px-2`, wrap to keep every tab visible at larger text sizes, tabs `h-7 rounded-md px-1.5 text-ui`, active `bg-muted text-foreground font-medium` with `2px` primary bottom bar): **Context** (telemetry, activity heatmap, sparkline rows, raw message log, `Export JSON`, **Compact**), **Files** (collapsible file tree + read-only line-numbered preview, `Changes`, `Attachments`, `/next` PLAN queue), **Document** (Chat Mode only), **Force** (when a Force run is active or selected). Switching to Chat Mode closes the Files tab; switching to Code Mode closes the Document tab.
* **Timeline** appears for a Git workspace session in Code or Vibe. Show named saves above a newest-first list with local times. Restore warns that files and staging will change. Confirm saves the current state first, then offers **Undo restore**. Keep older and newer entries available. Show a connected list in batches of 50. Left and right arrows follow the reading direction across inspector tabs. Home and End select the first and last tab.
* **Settings** keeps the navigation and content independently scrollable. Use the panel width to decide when to stack controls and collapse multi-column provider and appearance layouts.

### 5.7 Status indicators, badges & chips

* **Status dot:** `6px` (`h-1.5 w-1.5 rounded-full`) plus neutral text (`text-muted-foreground`) — never a filled chip. The dot carries the semantic colour (`--status-done`, `--status-waiting`, `--status-failed`, `--status-working`, `--status-idle`, `--status-stopped`).
* **Badge:** `rounded-full border px-2 py-0.5 text-micro font-medium`:
  * **Neutral:** `border-border bg-muted text-muted-foreground`.
  * **Primary** (tool, permission, `/next`, plan, `Major`, `ACTIVE`): `border-primary-border bg-primary-surface text-primary-text`.
  * **Semantic:** success / warning / error families (`RUNNING` neutral; `BLOCKED` / `ERROR` / `EXIT n` error; `TRUNCATED` warning; `DONE` success; `NEEDS APPROVAL` warning).
* **Count badge:** `min-w-5 h-5 rounded-full bg-muted px-1.5 text-center font-mono text-micro tabular-nums text-muted-foreground` (inline, no border) — right-aligned in nav rows and section rows; selected/attention state `bg-primary-surface text-primary-text`.
* **Identity tile:** `h-5 w-5` (20px) or `h-6 w-6` (24px) `rounded-md` tile with a centred letter or glyph (`text-[10px] font-semibold`); fill + text come from one token family — neutral (`bg-muted text-muted-foreground`), primary (`bg-primary-surface text-primary-text`), or the success / warning / error washes (§2.4). Used only for workspace initials, provider glyphs and agent avatars — never as a surface.
* **Status text:** mono `text-micro` trailing value on a row — `/main` (`--success-text`) for a git branch, `no git` (`--muted-foreground`), `N changed`, `/LIVE` (`--success-text`) while streaming. Literal values, not badges.
* **Section header:** sentence case `text-micro text-muted-foreground` label (`h-7 px-2.5`) with an optional trailing quiet icon button (`+`) or collapse chevron.
* **`kbd` chip:** `rounded-sm border border-border bg-muted px-1.5 py-0.5 font-mono text-[10.5px] leading-none text-muted-foreground` (`Ctrl K`, `Esc`, `↵`).
* **Vibe waveform:** five `2px`-wide primary bars (`rounded-full bg-primary-text`, heights `6/10/14/10/6px`) animating with a staggered scaleY loop while streaming; static under reduced motion. The brand motif (`VibeWaveform`).
* **Activity row (ThinkingOrb):** the single live thinking indicator in the feed — `<ThinkingOrb size={20} theme="auto" aria-hidden>` (Libraries.dev `thinking-orbs`) in a `rounded-lg border border-border bg-card px-3.5 py-2.5` row beside `Thinking…` / `Working…` / `Writing…` + detail. Its state names the activity (`breathing`, `searching`, `solving`, `composing`, `working`); the row unmounts when the run completes. No second indicator sits above the composer.
* A command (like `/next` or `/force`) is plain mono text. Telemetry readouts are plain mono text, not bordered pills.

### 5.8 Attachments

Attachment UI uses the existing tokens only — no new colour, and logical properties throughout (`ps-*`/`pe-*`, `ms-*`/`me-*`, `text-start`). Every element implements the six states in §5.0.

**Composer attachment bar** (above the textarea, inside the composer):
* **Pick:** quiet icon button (`bg-transparent text-muted-foreground`, hover `bg-muted text-foreground`) with accessible name `Attach files`. The file input is visually hidden, never the button.
* **Drag-and-drop:** while a drag is over the composer, the container switches to `border-ring` with a `bg-muted` inner hint (`Drop to attach`); never a coloured wash or glow. Dropping outside the composer is ignored.
* **Paste:** pasting an image into the textarea behaves like a picked image; pasting text stays plain text.
* **Chips:** `bg-muted border border-border rounded-md px-2 py-1 text-ui text-foreground` with the filename truncated (`max-w-[160px] truncate`), size readout in `text-micro text-muted-foreground`, remove button (`aria-label="Remove <name>"`). Image chips carry a `40px` thumbnail on `bg-card` with a `1px --border`.
* **Upload progress:** solid `2px` bar in `--primary` on a `--border` track, plus `aria-live="polite"` status text. No shimmer, no gradient.
* **Processing:** chip shows `text-micro text-muted-foreground` `Processing…` and **Send is disabled** until every attachment is `ready`.
* **Error:** chip switches to `bg-error-bg border-error-border text-error-text` with a `Retry` button and a `role="alert"` message naming the reason (too large, unsupported type, unreadable file).
* **Disabled / loading:** disabled keeps readable `text-muted-foreground`; loading shows the inline spinner, never a skeleton over the chip.

**Persistent attachment cards in `AgentFeed`:** `bg-card border border-border rounded-lg px-3 py-2` — filename (`text-ui text-foreground truncate`), size (`text-micro text-muted-foreground`), type badge (`border-border bg-muted text-muted-foreground`, sentence case). Image cards render an authorized preview at `max-h-48` with `object-contain` on `bg-background`. Download is a quiet text button. **Unavailable attachment** stays in place with `text-muted-foreground` `Attachment unavailable` and no preview — history is never rewritten to hide it. Attachment cards are inert in the feed: they never use the primary accent.

**`Attachments` group in the inspector Files tab:** section header (uppercase `text-micro`) above `bg-card border border-border rounded-md` rows with filename, size and an authorized preview/download action. Empty state: `No attachments in this session`. This group lists session attachments; it is not part of the workspace changed-files list.

### 5.9 Toasts
* Position bottom-right (`bottom-5 end-5`), `z-50`, `rounded-xl border border-border px-3.5 py-2.5 text-ui`, `bg-overlay-surface backdrop-blur-xl`, `0 12px 32px` neutral shadow.
* `error` / `warning` use `role="alert"`; `success` / `info` use `role="status"`.
* **States:** enter (fade + 4px rise, `140ms`), visible (auto-dismiss `4s` for success/info, manual dismiss for errors), hover (pauses timer), focus (dismiss button ring), exit (`90ms` fade). Error: `--error-bg` fill, `--error-border` border, `--error-text` text. Success: success family. Warning: warning family. Info: `--card` with `--border` hairline and `text-foreground`. A single live owner announces a given failure (toast or inline alert, never both).

### 5.10 Code Blocks & File Preview
* **Fenced code blocks:** bordered `bg-background border border-border rounded-lg` container with a language pill (`border-border bg-muted text-muted-foreground rounded-sm`), `Copy` / `Copied` button (`aria-label="Copy code"`), line numbers (`select-none`, `aria-hidden`, `text-text-muted`), and syntax tinting via the approved tokens above. No `dangerouslySetInnerHTML`.
* **Wrap preference:** when **Wrap code blocks** is on, code and diff lines use `whitespace-pre-wrap break-words` / `break-all` inside the scroll container; otherwise wide code scrolls horizontally inside its own `overflow-x-auto` box so the page never widens.
* **Inspector Files preview:** collapsible directory/file tree (`<details>/<summary>`, caret rotates, `data-file-tree`); clicking a file fetches `GET /api/v1/workspaces/:id/file?path=...`; read-only line-numbered preview with `Copy` and `Insert @path in prompt`, a loading spinner, `text-destructive` `role="alert"` errors, and a `text-warning-text` note when truncated at 500 lines / 50 KB.

### 5.11 Tables

Tables are used for model browser rows, the Force roster summary and telemetry metrics.

* **Container:** `bg-card border border-border rounded-lg shadow-highlight overflow-hidden`; horizontal scroll inside its own `overflow-x-auto` on narrow containers (`@container`-aware), never widening the page.
* **Header row:** `bg-sidebar border-b border-border`, cells `px-3 py-2 text-micro uppercase text-muted-foreground`.
* **Body row:** `border-t border-border` (first row none), cells `px-3 py-2 text-ui text-foreground`; numeric cells `font-mono text-code tabular-nums text-end`; primary cell may be `font-medium`.
* **Row states:** Default (surface) · Hover (`bg-muted`) · Focus (`ring-2 ring-ring` inset on the row action) · Selected (`bg-muted` + `border-s-2 border-primary` non-colour marker) · Disabled (`text-muted-foreground`, no pointer) · Loading (3 skeleton rows at final height) · Empty (single full-width cell with the empty-state copy + next action) · Error (single full-width cell, error family, `Retry` quiet button).
* **Force roster summary table** (inside the inspector Force panel, when > 4 privates): columns `Agent`, `Role`, `Status`, `Tokens`, `Files`. Status cell = dot + label per §5.7.
* **Model browser table:** columns `Model`, `Context`, `Price`, `Vision`. `Free`/`Paid` and `Vision` badges use neutral `border-border bg-muted text-muted-foreground`; the selected model row uses `bg-muted` + check marker.

### 5.12 Force panel components
* **Board feed item:** `border-b border-border px-3 py-2`; meta line = agent name (`text-micro font-medium text-foreground`) + channel chip (`ALL` / `DEFAULT` / `TOPIC`, neutral) + time (`text-micro text-muted-foreground tabular-nums`); body = `font-mono text-code text-foreground whitespace-pre-wrap break-words`; `@mentions` render as `text-primary-text` inline chips (non-interactive unless a jump target exists, then a quiet button with ring focus).
* **Mention graph:** rendered as a compact `text-micro text-muted-foreground` line `@alice → @bob, @all` under the board header; never a chart or canvas visual.
* **Per-private diff summary:** `N files` + additions (`--success-text`) / deletions (`--error-text`), expands into the standard diff card. The captain's verdict shows as a `Captain: PASS` (primary badge) / `Captain: FAIL` (destructive badge) badge in the panel header and on the `Force complete` card.
* **Apply selected privates dialog:** list of private rows with checkbox (`Apply <private>`), branch name mono, files count; footer `Cancel` + primary `Apply selected` (disabled when nothing selected or while applying; loading spinner; error inline `role="alert"`; on conflict shows the conflict report with `Back to review`).
* **Stop / message controls:** `Message` opens an inline mono input under the roster card (`Send` primary, `Shift+Enter` newline); `Stop` is a destructive-variant button per card with confirm for the whole run (`Stop force?`).

### 5.13 Empty, loading & error states (data states)
* **Empty:** icon (`aria-hidden`, `text-muted-foreground`) in a `40px` `rounded-lg bg-muted border border-border` tile + `text-display text-foreground` + one-line `text-body text-muted-foreground` + one primary action. On the canvas, an empty state may sit over `--gradient-mesh` / `--gradient-spotlight`. Examples: `No folder open` / `Open a folder to start working with the agent.` + `Open folder`; `What can I help with?` / `Ask the agent to read, edit or test this folder.`; `No chats yet.`; `No changes yet.`; `No attachments in this session`.
* **Loading:** skeletons (`bg-muted`, subtle pulse; static under reduced motion) at final size for lists/tables/cards; spinners inline for buttons; `diff loading…` / `attachments loading…` plain text where the surface is small. Never a layout shift.
* **Error:** error-family surface + explicit message + `Retry` (or the documented recovery action). Never a silent blank panel.

### 5.14 Data widgets (heatmap, sparkline, ring meter)
Data widgets show telemetry only — they never carry actions other than opening the panel they summarise.

* **Ring meter:** SVG circle, `2px` stroke, `--border` track, `--primary` arc starting at 12 o'clock, eases over `200ms`; kept in `components/widgets/RingMeter.tsx` for tests and reuse. The **composer dock** (§6.2) uses the beUI **ContextMeter** (ring pill + breakdown panel) beside Send/Stop, always visible: it is fed from the latest completed run's context telemetry, and before any run reports it falls back to the model catalog's verified capacity for the selected model (`getContextLimit`).
* **Heatmap:** 7 rows (days) × 24 columns (hours) grid of `10px` cells (`rounded-sm`, `2px` gap) coloured by intensity with `--heat-0` … `--heat-4`; axis labels `text-micro font-mono text-muted-foreground` (`00 06 12 18 23`, `UTC`) and a `Low ▢▢▢▢ High` legend. Every cell carries an `aria-label` / `title` with its exact value (`Tue 14:00 · 12.4k tokens`). Empty series shows `No activity yet`. Used in the inspector Context panel (tokens per hour, last 7 days) and the Force panel (member activity).
* **Sparkline:** inline SVG polyline `56×16`, `1.5px` stroke (`--primary-text`, or a semantic text colour when the metric has a status), no fill, `vector-effect="non-scaling-stroke"`; paired with a label and a mono value (`74.8%`). A flat or empty series draws a hairline baseline. Used in Context panel rows (tok/s trend, tokens per run).

---

### 5.15 Cockpit cards (cockpit.md — C0–C3 built, Phase 7)

The Cockpit uses the flat workspace canvas. Align the header, launch cards and settings shortcuts inside one 56rem column. Let session titles truncate with their full value available on hover.

* **Mode cards.** Each mode uses a 24px line icon, keycap, title, short promise, audience and Start action. Keep the launch buttons aligned when only some modes have a recent session. Chat and Code have outlined buttons. Vibe uses blue. Continue is a separate action.
* **Settings shortcuts.** A hairline separates mode cards from Providers, Appearance and Usage. Use subdued status text and tabular numbers. Highlight provider setup with the blue selection surface when a key is missing.
* **FolderPicker panel (Code and Vibe cards' folder step, C1/C3):** `max-w-xl bg-card border border-border rounded-xl p-5 shadow-highlight` — a 36px icon tile + `Open a folder` (`text-title`) with the hint line, the recent-workspace list (`aria-label="Recent workspaces"`, rows name + path, truncated), the `No recent workspaces yet.` empty state, and a footer `Cancel` (ghost) + `Open folder…` (primary, spinner while the native flow runs). Cancel returns to the cards with nothing created; the panel itself calls no API.
* **Layout.** Use three columns when the Cockpit container has at least 42rem of space. Stack both sets of cards below that point. In the conversation canvas, collapse Vibe steps into a disclosure below 42rem. The composer wraps whole controls before shortening the model name.
* **Keyboard:** `1` `2` `3` start Chat, Code and Vibe from anywhere on the Cockpit (when the mode is available); Tab order is the three mode cards, then the three shortcut cards; Enter/Space activate.

---

### 5.16 Model roles, Brief and fallback UI (Phase 9 MR-5)

* **Single model first.** The composer keeps its existing single-model chip unchanged. Role controls live behind the existing **Provider & Model** dialog for eligible **Code** sessions only; Chat, Vibe and roles-off Code views render no role controls. In the dialog the `Model roles` section is a collapsible disclosure, closed by default while roles are off, with a concise current-preset trigger.
* **Presets and selectors.** Offer `Single model`, `Plan + Execute` and `Verify results` as an ARIA `radiogroup` of buttons with roving focus (`tabIndex` 0/-1, Arrow/Home/End). Show only the roles required by the preset plus optional `Fallback model` and `Memory role` checkboxes. Each assignment row shows the role label, its one-line purpose, provider/model Select triggers (`aria-label="<Role> provider"` / `"<Role> model"`), and a compact current `Provider · Model · window` readout. The Executor row is read-only and reflects the session's selected model. Sharing one model across slots is valid and shows a muted info line.
* **Warnings and missing capabilities.** Use warning tokens (`--warning-border` / `--warning-bg` / `--warning-text`) for distinct-provider sharing, identical fallback provider/model, fallback context not larger than the primary, fallback without vision when the primary supports images, and a role context window smaller than the Executor. Show an empty-state card (`Connect an AI provider with an API key to configure model roles.`) instead of disabled controls when no provider is connected.
* **Disclosure and explicit consent.** A `bg-primary-surface border-primary-border` panel explains provider data sharing, lists each selected role's provider/model, shows the pricing estimate only when known (free / paid / unavailable — never a guessed number), and includes an explicit consent `Checkbox`. Saving roles is disabled until the assignment is valid and consent is checked; the Save button (`Save roles` in the session dialog, `Save defaults` in Settings) shows loading/notice/error states inline.
* **Brief review and correction limit.** A `Review Brief before running` Switch pauses Code turns after planning; the Brief card then shows an `Approve Brief and continue` primary action on the latest message. A `Correction limit` radiogroup offers `0` / `1` / `2` and explains that corrections never weaken criteria.
* **Feed cards.** `data-brief` renders as a bordered `bg-sidebar` Brief card labelled `Planning Brief` with an `Orchestrator` badge, version/status badges, goal, context files, steps, criteria, constraints/acceptance, advisory risks, and an Open questions warning block; raw-prompt fallback uses warning tokens and states evaluation is unavailable. Persisted `data-report` renders as a `Change summary` card with an `Executor` badge, status, summary text and monospace changed files. Live `data-fallback` renders a visible notice (`Fallback used` neutral, `Fallback skipped` warning) naming the role, source → destination models and reason.
* **Keyboard and focus.** The dialog keeps its focus trap, Escape close and trigger focus restoration; role controls use the existing beUI Select/Checkbox/Switch primitives; `/direct <request>` is offered as a composer slash command for Code only and runs one turn without planning.

### 5.17 Final report and human review (Phase 9 MR-16)

* **One collapsible report.** `ReportCard` renders in the canvas feed for persisted/live `data-review` parts and in the Force panel as a section labelled `Final report` (separate from the Force timeline). It starts collapsed with a focusable disclosure button (`aria-expanded`, `aria-controls`) showing the outcome badge (`Passed` / `Failed` / `Blocked` / `Incomplete` / `Cancelled`), `Stale` when invalidated, review state, unresolved-check count, optional Captain verdict/Brief version and report id. The lead sentence always states the outcome and explains incomplete or stale results in plain text.
* **Expandable evidence.** Expanded content uses the §5 card/section language (`bg-sidebar`, hairline borders, `label-micro` section headers, `text-micro` metadata): unresolved/missing checks in the warning pair; criteria with status badges, expected/finding/evidence refs and per-check rows (`check_type`, status, exit, duration, evidence ref, sandbox layer, optional bounded output disclosure); Judge summary, advisory scores and findings; corrections (used/remaining/limit/stop reason/events); fallback calls (`source → destination`, skipped/reason/message); usage totals and per-call table (`cost` renders `—` when null); and changed files with the bounded candidate diff (diff tokens: added/deleted lines, hunk headers) behind a `Show candidate diff` disclosure.
* **Human review.** `Review note` textarea plus `Request changes` (outline) and `Accept report` (primary) buttons are native keyboard-reachable controls; submitting shows a spinner and inline `role="alert"` error. Accepting or requesting changes records the decision only — helper copy states it never commits, pushes or applies; Force Apply stays separate. Stale reports disable the buttons and explain that a fresh report is required; state reopens from the persisted report after restart.
* **States.** Passed (success), failed (danger), blocked/incomplete (warning), cancelled (neutral); missing Judge/evidence renders explanatory text rather than a fake pass; expired/stale overrides the outcome colour to warning. On narrow containers content wraps and tables/diff scroll within their own container.

## 6. Page Layouts

Every screen in `PRD.md` maps to one of these layouts. All screens are inside the Tauri window (default `1440×900`, min `1024×680`); no login screen exists.

### 6.1 First run & onboarding (PRD Flow 1)
1. **Welcome overlay** (`max-w-xl`, `bg-popover border border-border rounded-2xl shadow-dialog shadow-highlight`, with `--gradient-mesh` behind a header band carrying the Vibe logo): a three-step tour — `Connect a provider`, `Open a folder`, `Start a session` — with `1 / 3` step dots, Previous/Next, `Skip`, and `Get started` / `Set up provider`; reopenable from Settings → About.
2. **Set up provider dialog** (PRD Flow 1 step 4): preset cards for **Climin AI Gateway** (default), Fireworks Nexus and `Custom`; fields name, base URL, API key (password input, never echoed), default model; `Test & Save` primary button (loading spinner; inline error `role="alert"` on failure; success closes the dialog and shows a success toast). The key is written to the keyring-backed store — the dialog never shows it again.
3. **Open Folder:** native Tauri dialog (OS-rendered). If the chosen folder is not a git repository, a quiet inline notice explains that Force mode needs git; the folder still opens as a workspace.
4. **Empty main workspace:** the Vibe Shell (§6.2) renders with `No folder open` / `Open a folder to start working with the agent.` + primary `Open folder` centred in the canvas over `--gradient-spotlight`.
5. **Cockpit (built — [cockpit.md](cockpit.md) C0–C3):** after the Welcome Tour closes (first run: tour → Cockpit) the main canvas shows the Cockpit (§6.9) instead of the empty workspace. With no provider key the Providers shortcut card is highlighted; starting a mode leads to provider setup first, then continues into that mode.

### 6.2 Main Agent Workspace — Code Mode (PRD §5.1 G, Flow 2/3/4)
Full-viewport (`h-dvh w-screen overflow-hidden rounded-lg`) **Vibe Shell** — flat sidebar and main columns separated by a hairline, no floating panel borders or shadows:
1. **Rail panel (`256px` default, `200–360px`, full height with a trailing hairline):** brand row (Vibe logo, `Mothership Vibe`, Collapse), primary `New session` / `New chat` button, `Search` row, `Projects` section with identity tiles + collapsible session tree + delete, `Chats`, `Force runs`, footer `Settings` (§5.6).
2. **Main panel (`flex-1`, flat `bg-background`):**
   * **Main header (`44px`):** breadcrumb `Chat | <folder> | No folder / <session>`, `…` session actions menu (`Rename`, `Export as Markdown`, `Delete`); right cluster: Force indicator, inspector toggle, window controls (§5.6).
   * **Agent canvas (`flex-1`, flat `bg-background`):**
     * **Feed (beUI):** the conversation renders on the beUI agent primitives — `Message` / `MessageGroup` / `MessageBubble` (`components/agents/`): user messages right-aligned in a `soft` bubble (`max-w-[85%]`), assistant messages full-width `ghost` bubbles; `ToolResult` cards (collapsible, `Done` / `Failed (exit N)` / `Blocked` status, copy output) for agent tool calls; grouped read-only exploration batches collapse into beUI `AgentActivity` disclosures (`Explored …` summary, `working`/`complete`); approval cards and summaries unchanged; assistant actions (the response row: `Copy`, `Fork from this reply`, 👍/👎 rating, the reply's relative time, plus `Send to document` in Chat Mode) hide while streaming; the working-tree `Changes` card with `Discard changes` lives in the inspector Files tab, so the transcript keeps only the per-turn change cards. Centred at one width, `max-w-[1080px]`, with symmetric `px-6 sm:px-8` spacing shared by the composer dock.
     * **Activity row:** while streaming, one ThinkingOrb + `Thinking…` / `Working…` / `Writing…` + detail sits at the bottom of the feed; it vanishes when the run completes. Nothing sits between the feed and the composer.
     * **Sticky auto-scroll (beUI MessageScroller):** the feed scrolls inside a beUI `MessageScroller` (`viewportRef` bound to the workspace scroll container, `followOutput`, `busy={streaming}`, `label="Agent conversation"`, `jumpButton`) — it stays pinned during streaming, disengages when the user scrolls away, and its built-in jump pill returns to the latest response.
   * **Right inspector (`360px`, closed by default, toggle `Ctrl+Shift+I`):** tabs Context · Files · Timeline (Git) · Document (Chat) · Force (§5.6).
   * **Composer dock (floating, `max-w-[860px]` / `max-w-[1080px]` centred, `px-6 sm:px-8`, `@container/composer`):** The dock and any open plan or question share a scrollable area capped at 60% of the window height so the conversation stays visible. The composer has removable context chips, an auto-growing textarea with keyboard-navigable `@file` and `/` menus (`bg-popover border border-border rounded-lg` above the composer), placeholder `Ask anything, @ to mention files, / for commands`, and a toolbar with circular `+` attach on the left; mode (`Build` / `Plan` / `Run /next` / `Ask` / `Force`), permission and model/effort pill dropdowns (`h-8 rounded-full border border-border bg-muted px-3`); circular liquid-metal Send/Stop on the right; the beUI **ContextMeter** (ring pill, fed from the latest completed run's context telemetry) sits just left of Send/Stop and appears once a run has context telemetry — the only context readout in the shell.
3. **Command palette / quick open overlay** (`Ctrl+K` / `Ctrl+P`): §5.3.
4. **Settings and About** §6.5.

### 6.3 Chat Mode + Document Canvas (PRD Flow 6)
1. Rail panel shows `New chat` as its primary button (works with zero folders), `Chats` lists conversations, and `Open folder` stays available in the `Projects` section header.
2. Canvas: active chat renders the `web_fetch`-only streaming canvas with no `DiffViewerCard`; otherwise `ChatModeWelcome` shows `What can I help with?`, `Chat with your AI model — no folder needed.`, `Start new chat`, `Open document`, and a `Quick starts` group (`Draft a PLAN.md`, `Draft an AGENTS.md`, `Compare reasoning`) over `--gradient-mesh`.
3. **Document panel** in the inspector (`440px` on `lg+`, overlay below `xl`): presets `PLAN.md` / `AGENTS.md` / `README.md` / `NOTES.md`, editable filename, `Preview` / `Edit` toggle, monospace `Textarea`, safe `MarkdownText` preview, and `Copy` (`Copied`) / `Export .md` / `Clear` actions. Assistant replies and Markdown code blocks expose `Send to Document`.
4. Composer: Chat Mode contract per §5.2.

### 6.4 Force mode — multi-agent force (PRD §5.1 D, Flow 5)
1. **Launch:** user picks **Force** in the composer mode selector (or types `/force <goal>`). The composer shows an inline Force config row: private count stepper `1–8` (default `3`, labelled `Privates`), max turns per private, and the active budgets readout (`wall-clock`; tokens are unlimited — the app never token-limits a run, the provider's own account limits do); the hint explains that a major plans, each private runs in its own git worktree and the captain verifies their branches. Primary button becomes `Launch force` (loading → `Launching…`, disabled if the workspace is not a git repo, with the reason shown inline). Launch includes eligible local changes through a detached snapshot. The user’s branch and index remain untouched. Apply requires a clean working tree.
2. **Force panel** (inspector **Force** tab, auto-opened on launch, `@container/force`): header `Force · <run title>` + status dot + `Stop force` destructive button; roster cards (§5.5) or roster table (§5.11) when > 4 privates; the captain's verdict badge (`Captain: PASS` / `Captain: FAIL`) appears next to the status; board feed (§5.12) with channel filter tabs (`ALL` / `DEFAULT` / `TOPIC`) and the mention graph line; budgets readout (`tokens used · unlimited`, `elapsed / timeout`) as mono text; `Message` / `Stop` per agent. The main-header Force indicator (`Force · 2 working` primary badge) toggles the panel.
3. **Major, captain and private sessions** appear in the rail under the workspace as indented sessions with a small `Major` / `Captain` / `Private n` badge; opening one shows its own streaming canvas with the standard feed (tool cards, diffs) scoped to its worktree (the captain's canvas is read-only in the main workspace).
4. **Completion & apply:** when the major consolidates (after the captain's pass/fail report), the canvas shows a `Force complete` summary card with the captain's verdict badge, per-private diff summaries and a primary `Review & apply` action opening the Apply selected privates dialog (§5.12). Applying produces a single snapshot in the main workspace; the normal `Changes` diff card then shows the result with `Discard changes`. Nothing merges automatically.
5. **Read-only history:** a finished Force run re-opens from the rail with a `Read-only · finished <relative time>` mono badge; the panel shows roster, board, the captain's verdict and per-private diffs with no action buttons.
6. **Budget/error states:** there is no app-side token ceiling; when the provider's account limit is hit (HTTP 429/402, quota/usage-limit body) the run stops with `PROVIDER_LIMIT`, the panel shows the badge and a `Continue` action that resumes the same run (same roster, branches, tasks) once the user's quota window resets, and the partial results remain reviewable; the wall-clock timeout shows a `Stopped (wall clock)` state; a member crash shows its card in `failed` state with a `Retry member` quiet action.

### 6.5 Settings and About (PRD §5.1 G5)

* Center Settings over the backdrop at up to 1040px wide and the smaller of 780px or 90dvh tall. Keep the 48px header and Close button fixed above two independently scrolling panes.
* The rail has 12px padding, 36px navigation rows and 4px gaps. Use a blue selection surface for the active section and a neutral hover only on actionable targets. The content pane starts each section at the top, with 24px padding on desktop and 16px below `sm`.
* Use 16px horizontal and 12px vertical padding on preference rows. Align 32px search fields, selects and small actions. Let descriptions wrap and move controls to their own line when the pane gets narrow. Clip neither open menus nor keyboard focus.
* Projects shows 50 matches at a time. Search the complete list before limiting visible results. Wrap long project names and paths and keep Remove available.
* Settings rail (`w-56`, `bg-sidebar`, search + categories): **General** (sidebar width reset, wrap code blocks, collapse long assistant messages, expand diff viewer automatically, show Welcome tour on startup, **Open Cockpit on launch** (default on — cockpit.md C1), default composer mode, default reasoning effort, notifications), **Appearance** (Dark / Light / System radio-group with roving tab stop and immediate switch), **Shortcuts** (the §6.7 map), **AI providers** (connected keys + `+ Connect` presets), **Models** (live browser with Search / All / Free / Paid / Refresh / badges / default), **Projects** (`Folders you have opened.` — search, PLAN badge, path, `Open folder`, remove; no per-project GitHub tokens), **Commands** (`Let the agent run terminal commands, with a timeout and sandbox.` — shell execution toggle default off, timeout seconds, sandbox layer status `bwrap · landlock · seccomp` with which engaged, extended paths, approval rules), **Security** (keyring status, master key created date, encrypted secret count; copy: `API keys are encrypted with the keyring-backed master key. Plaintext secrets are never written to SQLite or returned by the API.`), **Usage** (built — cockpit.md C2: range selector `24h` / `7d` / `30d` / `all`, totals, per-day chart with a text/table alternative, breakdowns by provider, model and mode, `Clear usage history` + retention; empty state `No usage yet. Start a session to see it here.`; `cost` shows `unavailable` until pricing exists), **Vibe** (planned — vibe.md VB-8/VB-11: ask level, session budget), **About** (Vibe logo, Version, stack, GitHub/Docs links, Replay Welcome tour, Maintainer & Agentic AI Builder card, Native AI Gateway card, Fireworks Nexus attribution note).
* Below `sm`: search + section picker instead of the rail; the section picker mirrors the current search filter; when the filter excludes the active section the content pane shows a matching-section fallback; search clears on close.
* Inline confirmations (provider removal, workspace removal) close first on Escape and return focus to their trigger.

The Models page and composer picker share each provider’s saved pricing filter. Refresh replaces the previous list. Show one model name per row and the model ID on hover. Switching models resets reasoning to Default. The composer uses the selected model’s capacity and only reuses token counts from matching runs.

### 6.6 Modals & dialogs inventory
| Modal | Width | Contents / actions |
| :--- | :--- | :--- |
| Welcome overlay | `max-w-xl` | 3 steps, `1 / 3`, Skip, Get started, mesh header band |
| Add or update provider | `max-w-md` | Choose a preset or Custom provider. The dialog shows the endpoint, protocol, masked key, Both / Free / Paid filter and default model. Remove key keeps the configuration. |
| Provider & Model Selector | `max-w-2xl` | search + grouped providers, `All` / `Free` / `Paid` counts, Refresh, `208px` right column for Reasoning Effort + capabilities (`Supported` / `Model-managed` / `Unverified`, live context capacity, `Text` / `Image` / `Audio` / `Tools` pills), collapsible `+ Add provider` |
| Remove Workspace | `max-w-md` | names the workspace, explains sessions/history are soft-deleted, checkbox `Also delete workspace files` (default off), `Cancel`, destructive `Remove workspace` |
| Delete Session | `max-w-md` | names the session, soft-delete + attachment purge, `Cancel`, destructive `Delete session` |
| Revert Turn | `max-w-md` | names the turn, explains working tree + index return to the pre-turn snapshot, `Cancel`, destructive `Revert turn` |
| Stop Force | `max-w-md` | names the run, lists active members (major, captain, privates), `Cancel`, destructive `Stop force` |
| Apply Selected Privates | `max-w-lg` | private checklist, branch names, files count, `Cancel`, primary `Apply selected` |
| Open folder (native) | OS | Tauri dialog plugin |
| Folder step (Cockpit, built C1/C3) | inline panel | recent workspaces + `Open folder…`; Cancel returns to the Cockpit |
| Vibe welcome (built, VB-0/C3) | `max-w-lg` | what Vibe mode does / will not touch, everything can be undone, `Get started` |
| Connect GitHub (planned, VB-7) | `max-w-md` | device code, `Open browser`, waiting state, `Cancel` |

All dialogs use the shared bordered-header pattern: `showCloseButton={false}` on `DialogContent`, `DialogHeader` as `flex flex-row items-center justify-between gap-2 border-b border-border px-4 py-3`, and `<DialogClose render={<Button variant="ghost" size="icon-sm" aria-label="Close" />}><Close aria-hidden="true" /></DialogClose>` inside the header.

### 6.7 Keyboard map (keyboard-first contract)

| Shortcut | Action |
| :--- | :--- |
| `Ctrl+K` | Command palette (§5.3) |
| `Ctrl+P` | Quick open files in the active workspace |
| `Ctrl+B` | Toggle sidebar (expanded / icon rail) |
| `Ctrl+Shift+I` | Toggle right inspector |
| `Ctrl+N` / `Ctrl+Shift+N` | New session / new chat |
| `Ctrl+1…9` | Switch workspace |
| `Ctrl+F` | Open search (command palette) |
| `Ctrl+,` | Open Settings |
| `1` / `2` / `3` (Cockpit) | Start Chat / Code / Vibe from the Cockpit |
| `1`–`4` (question card, planned) | Pick an option; `Enter` confirms; `Esc` collapses the card while the run stays paused |
| `Enter` / `Shift+Enter` | Send / newline in the composer (Enter submits after a completed mention selection; IME composition never submits) |
| `Escape` | Stop streaming when the composer is focused and a run is live; otherwise close the visually topmost overlay |
| `?` (in the palette) | Show this shortcut map |

### 6.8 Notifications & tray (native, outside the SPA)
* Desktop notifications (via Tauri notification plugin) use the app name **Mothership Vibe** and plain text: `Run complete` / `Force finished` / `Question waiting` (planned, VB-11, when the window is unfocused). No icons beyond the app icon; no marketing copy.
* Tray menu: `Open` (raise/focus the window; left-clicking the icon does the same), `Open Folder…` (raise + run the File → Open Folder… action), `Quit`.
* Window title: `Mothership Vibe` — optionally `Mothership Vibe — <workspace>`.

### 6.9 Cockpit — landing dashboard (cockpit.md — C0–C3 built, Phase 7)
1. **Placement:** the Cockpit replaces the main canvas inside the Vibe Shell; the rail stays so sessions remain one click away. It is the default view on launch while the "Open Cockpit on launch" preference is on; turning it off reopens the last session at startup.
2. **Header:** `Cockpit` (`text-display`) and, when a session exists, a quiet `Continue: <most recent session>` link (hidden when there is none). A `--gradient-mesh` band sits behind the header only (DESIGN.md §2.1).
3. **Three mode cards** (Chat / Code / Vibe) per §5.15 — Start flows: Chat creates a chat session and opens it; Code and Vibe open the folder step (recent workspaces + `Open folder…`; Cancel returns to the Cockpit with nothing created), then create a `code` / `vibe` session. With no provider key, Start leads to provider setup first, then continues into the chosen mode. All three cards are live (VB-0 shipped the Vibe kind).
4. **Three shortcut cards** (Providers / Appearance / Usage) per §5.15, each opening Settings on its section (`openSettings(trigger, section)`).
5. **Returning:** a `Cockpit` entry in the rail primary nav and a `Go to Cockpit` command in the `Ctrl+K` palette; starting a session switches to the normal workspace view.
6. **States:** Ready · No provider key (Providers card highlighted; Start routes through provider setup) · Vibe first session (one-time welcome) · Non-git Vibe folder (`data-git-init-offer` consent card, never auto-run) · sidecar error (the existing connection error screen, not the Cockpit) · Usage empty (`—` / `No usage yet…`).
7. **Accessibility:** cards are real buttons with visible focus rings and clear names (`Start Code mode`, `Open Providers settings`, …); Tab order is the three mode cards then the three shortcut cards; keys `1`–`3` start the modes; status is text + icon, never colour alone.

### 6.10 Vibe mode layout (vibe.md — VB-0…VB-2 built, VB-3…VB-11 planned)
1. **Shell (VB-0):** the same Vibe Shell; the session kind is `vibe` and the tab shows its mode. Raw tool cards, the permission-mode picker and the Force entry are hidden behind a **`Show details`** toggle in the shell column (Go enforces what the UI hides: folder jail only, `plan`/`build`/`ask` modes, Force refused, build turns refused until `POST /sessions/{id}/plan/approve` stamps `plan_approved_at`).
2. **Guided stepper (`components/canvas/VibeShell.tsx`, VB-0):** a `w-60` column left of the transcript — `Idea → Plan → Build → Preview → Ship` as bordered step cards; the current step carries the `--primary-surface` wash + `aria-current="step"`, done steps get the success pair + check icon, and Preview/Ship render muted with a `Coming soon` chip until VB-3 / VB-5. The Plan step pairs with a primary **`Approve plan & build`** button (plan approval, VB-0's minimal gate; VB-2 adds the plan card), and the column ends with **`Open in Code mode`** (converts the session in place, history kept) and the `Show details` checkbox.
3. **One-time welcome (`VibeWelcomeDialog`, VB-0/C3):** opens the first time a Vibe session does (`mothership.vibe-welcome-seen` in localStorage): what Vibe mode does, what it will and will not touch (folder-only, sandboxed commands), that everything is checkpointed and revertible, and the Code-mode escape hatch. The shell column also renders the `data-git-init-offer` card (warning pair, `Initialize git` / `Not now`) for a non-git active workspace; nothing runs until the user clicks `Initialize git`, and Go executes it via `POST /workspaces/{id}/git/init` (409 if already a repo).
4. **Conversation (middle):** the standard feed, plus Vibe components — `SummaryCard` ("What I did": what changed, why, what to check — **VB-1 built**: the Go side lifts it from the model's `--- summary ---` block into a `data-summary` chunk + a persisted `data-summary` part, so the card survives reloads; plain rows, glossary tooltips on jargon); approval cards with a plain sentence and a Low / Medium / High risk badge (**VB-1 built**: the `data-approval` chunk carries `risk` + `plain_reason`; the badge uses the semantic pairs — success for Low, warning for Medium, error for High — text + icon); diff cards with the plain summary first and a `Show code` toggle (**VB-1 built** on the per-turn card); `PlanCard` (goal, steps with checkboxes, edit mode, `Approve and build` / `Edit plan` / `Ask a question` / `Reject`); `QuestionCard` docked above the composer (header chip, question, 2–4 option buttons with one-line trade-offs, recommended first, single or multi-select, `Other…`, `Decide for me`; 1–4 stepper with Back/Next/review; collapsed `You chose: <option>` summary in the transcript).
5. **Right side:** live preview pane (iframe with `sandbox`, loopback only, `Run app` / `Stop`, log panel, `Fix this error`) and the checkpoint timeline (`Timeline` tab: named checkpoints with times and `Restore`).
6. **Shipping:** `Ready to ship?` checklist grouped by severity (secret findings show file, line and type — never the secret; `Fix it` sends the finding to the agent; high-severity secrets block Commit unless overridden with a typed confirmation), then `Save and share` (GitHub device login or zip export).
7. **Glossary (VB-1 built):** jargon tooltips (`lib/glossary.ts` + `GlossaryTerm`) on commit, branch, dependency, port, build, sandbox, checkpoint, diff, shell; plain words first, technical detail one click away.
8. **Accessibility:** plain language, no unexplained jargon in Vibe mode; the question card and plan card are keyboard-first (`1`–`4`, Enter, Esc) and announce changes to screen readers; reduced motion respected.

---

## 7. Accessibility

* **Contrast (WCAG AA minimum):** `4.5:1` for body and UI text, `3:1` for large text, icons, interactive borders and focus rings. Verified numerically, not by eye: every token pair in §2.7 is asserted by the theme-token tests, which resolve the declared HEX/RGBA values and composite alpha in sRGB the way the browser does. `--text-muted` is decorative only and is never used for text that carries information.
* **Token-level vs component-level.** The token contract is verified. A component that renders a token below its threshold is a component defect and must be fixed, not re-tokened.
* **Focus Rings:** keyboard-only, `2px` with a `2px` offset, `--ring` colour. `lib/input-modality.ts` tracks the last input on the document root (`data-input-modality="pointer" | "keyboard"`): pointer clicks, typing and programmatic focus (e.g. a dialog returning focus to its trigger after a mouse close) draw no ring, while `Tab`, navigation keys outside text fields and shortcuts restore it. The composer ring follows the same rule, and pointer focus keeps its resting `--border` hairline. Never `outline: none` without a replacement. Focus rings are never clipped by `overflow: hidden` parents.
* **Keyboard Navigation:** `Tab` moves Rail panel → Main header → Canvas → Inspector (when open) → Composer. `Ctrl+K` / `Ctrl+P` open the palette from anywhere; `Ctrl+B`, `Ctrl+Shift+I`, `Ctrl+N`, `Ctrl+F`, `Ctrl+,` and `Ctrl+1…9` work globally (§6.7). `Enter` submits the composer; `Shift+Enter` inserts a newline. `Escape` closes the visually topmost overlay (palette, native dialog, Settings, inspector overlay, rail overlay) and restores focus appropriately; IME composition never submits. All dialogs and the Force panel trap focus while open and return focus to their trigger on close. Every control has a visible focus state.
* **Screen Readers & Semantics:** native `<button>`, `<details>/<summary>`, `<aside>`, `<main>`, `<nav>`, `<table>` for tables, `role="separator"` with `aria-orientation` for the rail and inspector resize handles, `aria-pressed` for toggles, `aria-selected` in the command palette and tabs, `aria-live="polite"` for streaming output and Force roster status changes, `role="alert"` for error toasts and inline errors. Only **one** element announces a given failure. Icon-only controls have `aria-label`; decorative icons are `aria-hidden="true"`.
* **Colour is never the only signal:** every status dot is paired with a text label; every selected row carries a weight/border/check marker; diff additions/deletions carry `+`/`−` and line numbers.
* **Reduced motion:** `prefers-reduced-motion: reduce` disables the Vibe waveform, streaming caret, context-ring and ring-meter easing, heatmap pulse, palette/popover scale-and-rise, tab indicator slide, inspector/rail slides and toast fades; the ThinkingOrb renders a static frame.
* **Reduced transparency:** `prefers-reduced-transparency: reduce` makes `--overlay-surface` solid `--popover` and removes `backdrop-blur` from the palette, popovers, menus and toasts.
* **Touch / zoom:** text resizes to 200% and reflows at 320px without horizontal scrolling; interactive targets are at least `24×24` CSS px (primary actions `32px` high).
* **Right-to-Left:** use logical properties (`ps-*`/`pe-*`, `ms-*`/`me-*`, `start-*`/`end-*`, `text-start`, `border-s`/`border-e`). Never `ml-*`, `mr-*`, `pl-*`, `pr-*`, `left-*`, `right-*`, `text-left`, `text-right`, except a direction-neutral centring pair (`left-1/2 -translate-x-1/2`). Mirror directional icons only.

---

## 8. Compliance Checklist (for every UI change)

1. Colours come only from §2 tokens — no new HEX, no opacity hacks outside the declared translucent tokens, no ad-hoc gradients or glows.
2. Gradients appear only via `--gradient-spotlight` / `--gradient-mesh` on the window backdrop, welcome surface and empty-canvas states, behind content.
3. Translucency and `backdrop-blur` appear only on floating layers (command palette, popovers, menus, toasts) and in the declared translucent border/wash tokens — never on in-flow surfaces; the floating rail and main panels are opaque panels with hairlines and the `8px` gutter.
4. Fonts are only DM Sans Variable and JetBrains Mono Variable; sizes, line heights and tracking come from the §3 type scale. Micro-labels uppercase; everything else sentence case.
5. Spacing uses the 4px grid; radii, shadows and motion come from §4; breakpoints/container queries from §4.
6. Icons come only from Neat Icons (`@neaticons/react`) per §3 Iconography — Rounded Line, 16px default, `currentColor`, no other icon library, no emoji icons; brand logos only from SVGL (`@svgl/<name>`), never tokenised.
7. Animation uses Animate UI / Motion per §4 — transform/opacity only, strong ease-out, keyboard actions never wait, hover motion gated, reduced motion automatic; no hand-written tw-animate-css classes.
8. Every component implements its §5 states: default, hover, focus, disabled, loading, error (+ selected/empty where applicable).
9. Interactive components are built on UI SDK primitives wrapped in `src/components/ui/`; animated components come from Animate UI.
10. Every screen matches its §6 layout and every PRD screen has a layout here; keyboard shortcuts match §6.7.
11. §7 accessibility rules pass (contrast, focus ring, keyboard, screen reader, reduced motion, logical properties).
12. Identity tiles and data widgets (heatmap, sparkline, ring meter) use only the §2.4/§2.5 tokens — no new hues; count badges, status text and section headers follow §5.7.
13. Optional vendor components (Affect UI / Astryx / Aceternity UI) are requested from the user first, wrapped in `src/components/ui/` and restyled to §2–§4 tokens like every other component; free items only unless a licence has been bought.
14. If a PRD requirement needs a token that does not exist, stop and add it here first — never inline a raw value.

---

## 9. Implementation notes (stack mapping)

* **Tokens:** declared once in `apps/web/src/index.css` as CSS custom properties (`:root` = light, `.dark` = dark) and mapped into Tailwind 4 with `@theme inline` (`--color-background: var(--background)`, …) plus the Vibe aliases of §2.5. No component references raw values.
* **Primitives:** shadcn/ui components generated on the `ui-sdk-luma` style over **UI SDK** (`@ui-sdk/react/*`) live in `apps/web/src/components/ui/` and consume the shadcn variable vocabulary unchanged.
* **Motion & animated components:** `@animate-ui/react` + `motion` (v14+) — `AnimateUIProvider` (`tempo={1}`, `checkAnimation="draw"`) wraps the app in `apps/web/src/main.tsx`; Animate UI components live in `src/components/ui/`. `pnpm dlx @animate-ui/cli@latest animate <component>` (Node ≥ 22.12) swaps Radix UI / Base UI / React Aria primitive imports; our shadcn style is UI SDK-based, so the CLI applies only to components added from those bases — everything else is animated with Motion under the §4 rules. License: MIT + Commons Clause (use freely in the app; do not resell or redistribute the components themselves).
* **Brand logos:** SVGL registry — `apps/web/components.json` declares `"registries": { "@svgl": "https://svgl.app/r/{name}.json" }`; add a logo with `pnpm dlx shadcn@latest add @svgl/github` (installs a `.tsx` component). The public API (`https://api.svgl.app`) is available for runtime lists (cache responses); prefer the registry components for the few brand marks the app ships.
* **Motion recipes — Transitions.dev:** the free skill (`npx skills add Jakubantalik/transitions.dev`, plus `-s transitions-polish`) supplies CSS + React recipes for the transitions named in §4; the Pro skill (`npx transitions-dev skill`) and MCP server (`https://api.transitions.dev/ui/mcp`) need a Transitions Pro plan and are not used by default. Recipes are adapted to §4 tokens — no runtime dependency, no Pro source copied without a plan.
* **Agent UI components — Affect UI:** agent-specific surfaces may be taken from **Affect UI** ([affectui.com](https://www.affectui.com/)) — 196 React components for AI products (chat composer, response stream, AI answer, cited answer, reasoning summary, thinking state/loader, run controls, message actions, tool call card, tool activity, approval card, approval gates, permission request, token budget/flow/forecast, context window/compaction/map, model picker/router, trace waterfall, cost waterfall, agent monitor/crew/fleet/tree/handoff/queue, decision card/inbox, review center). Each component is one file with no dependencies, shadcn-compatible: install with `pnpm dlx shadcn@latest add https://www.affectui.com/r/<component>.json` (imports from `@/components/ui/<component>`) or copy the single file; it switches with the `.dark` class and is themed through CSS variables. Rules: use the free items first (the free tier is a subset of the catalogue); Pro items (Individual $249 / Team $699, one-time, commercial licence) are used only after the user has bought a licence — never copy Pro source without one; copy into `src/components/ui/` and restyle to §2–§4 tokens; Affect UI is not adopted as the design system (its defaults, colours and themes do not apply).
* **Other optional component sources (only if required):** when a component is not covered by UI SDK + Animate UI + Affect UI, it may be taken from **Astryx** ([astryx.atmeta.com](https://astryx.atmeta.com/), Meta's MIT-licensed React 19 design system — chat composer/messages/tool calls, code block, markdown, command palette, tree list, table hooks, drawer, toast) or **Aceternity UI** ([ui.aceternity.com](https://ui.aceternity.com/), free Tailwind + Motion components via the shadcn registry `@aceternity/<name>` — backgrounds, effects, text effects, cards). Rules: ask the user first, one component at a time; copy it into `src/components/ui/` and restyle it to §2–§4 tokens — no raw colours, no foreign gradients or glows beyond §2.1, no second styling system, no foreign theme; Astryx is **not** adopted as the design system (its StyleX runtime + theme package are an extra dependency; its theme is mapped to our tokens through CSS custom property overrides and its `init` must not overwrite `AGENTS.md`); Aceternity free components are used under its licence (commercial use allowed, no redistribution as source files; Pro blocks need an All-Access token and are not used by default); both keep their accessibility and follow §4 motion.
* **Fonts:** `@fontsource-variable/inter` + `@fontsource-variable/jetbrains-mono` imported in `apps/web/src/main.tsx`; no CDN.
* **Icons:** `@neaticons/react` — Rounded Line from the default entry, `@neaticons/react/rounded-solid` only for filled/active states, `@neaticons/react/rounded-solid/<icon>` for one-icon imports. P1.10 removes `@phosphor-icons/react` and `lucide-react`; no other icon package is installed.
* **Window chrome:** Tauri `tauri.conf.json` sets `decorations: false`, window `minWidth: 1024`, `minHeight: 680`; the Main header (§5.6) carries `data-tauri-drag-region` and the window controls call the Tauri window API for minimize / maximize / close. The shell is two floating panels (`p-2 gap-2`) — rail (`bg-sidebar`) and main (`bg-background`) — each `rounded-xl border border-border shadow-highlight`.
* **Theme tests:** `apps/web/src/lib/__tests__/theme-tokens.test.ts` resolves the tokens and asserts every pair in §2.7 in both themes; it is rewritten alongside the token layer in **P1.10**.
* **Migration:** **P1.10** replaced the copied scaffold's tokens, fonts, icons, motion provider and theme tests; **P1.11** replaced its 5-zone shell with the Vibe Shell (floating rail + main panels, session tabs, inspector, command palette / quick open, data widgets, Open Folder wiring) and removed the VPS/domain bits. Later UI tasks (P2.7, P3.x, P5.7) build only against this design system.

---

Part of the label-case and icon rules follow [unslop by @heydamir](https://x.com/heydamir) (CC BY 4.0).

## Planned interaction requirements · Phases 9–16

Use [PLAN.md](PLAN.md) for status and the linked requirements and local specifications for acceptance criteria. Retain the existing UI until the corresponding slice ships.

- MR-5 keeps the single-model chip by default. Offer role presets and an expandable list of assignments for eligible Code runs. Show missing capabilities, disclose cross-provider data sharing and announce switches. Support keyboard-only use and restore focus on close.
- MR-16 uses one collapsible report (§5.17 — built). Lead with the outcome and unresolved checks, then expose evidence, changes, attempts, scores and usage. Explain incomplete results in text. Keep human review, Force Apply and saving an MR-15 lesson separate. Reuse the Phase 12 memory diff when available.
- TH-1 through TH-7 preserve Carbon and Slate, validate contrast in both modes and respect reduced motion. Wallpaper must never determine text contrast.
- RG-3 and MA-5 show source locations and handoffs in the existing panels. Keep approvals keyboard accessible.
- TU-3 mirrors desktop decisions with keyboard controls. BR-1 keeps preview separate from BR-3 agent control. Indicate the active origin and the action awaiting approval.
- SK-5 shows the source, license, scan result and missing capabilities for each skill. WS-4 permission controls remain conditional on the plugin isolation decision.

# PRD — Mothership Vibe

**Product:** Mothership Vibe — Linux desktop AI coding agent
**Sibling:** Mothership Code (self-hosted VPS web app, [climin-ai/mother-ship-code](https://github.com/climin-ai/mother-ship-code))
**Repo:** [climin-ai/mothership-vibe](https://github.com/climin-ai/mothership-vibe)

## 1. Summary

Mothership Vibe brings the Mothership Code agent to the Linux desktop as a native app (Tauri 2). Instead of cloning repos onto a VPS, the user opens any **local folder** as a workspace and lets the agent read, search, edit, run commands and ship PRs — with the same DESIGN.md UI, the same 7 sandboxed tools, the same dual Code/Chat modes, and BYO OpenAI-compatible providers.

## 2. v1 Scope — parity minus VPS bits

In scope:
- Native Tauri 2 window (WebKitGTK) with the full Mothership Code SPA adapted: 5 layout zones, TopWorkspaceBar, LeftSidebar, AgentFeed, drawers (Context/Document/Files), FloatingComposer, WelcomeTour.
- Dual-mode workspace: **Code Mode** (local folder, 7 tools, diff/PR) and **Chat Mode** (repo-free, `web_fetch` only, Document Canvas).
- Open local folder via native picker (no GitHub-clone flow in v1).
- 7 tools with identical safety contracts (PRD §4 of Mothership Code): `list_files`, `read_file`, `write_file`, `search_code`, `run_command`, `git_diff`, `web_fetch`.
- Permission modes: Folder Jail (default), Read-Only, Extended Path, Full Disk — approval-gated per docs/API.md §3.6 of the sibling project.
- Shell execution toggle (default **off**).
- Providers: Fireworks Nexus, Climin AI Gateway, custom OpenAI-compatible; encrypted keys in system keyring.
- Diff review → branch/commit/push → GitHub PR.
- `/next` PLAN.md slice execution via the Python automation sidecar.
- Attachments (text/code + images with vision-model gating).
- Native touches: menu bar, desktop notifications, tray icon.
- Packaging: AppImage, .deb, .rpm (+ PKGBUILD for Arch/CachyOS).

Out of scope (v1): login/auth screen (OS user is the boundary), Docker/Caddy/VPS, multi-user RBAC, GitHub clone-to-workspaces flow, auto-update (post-v1).

## 3. Tech Stack (locked)

| Layer | Tech |
| :--- | :--- |
| Shell | Tauri 2 — Rust (`apps/desktop/src-tauri`) |
| API/agent | Go (`apps/server-go`), `modernc.org/sqlite` |
| Automation | Python FastAPI sidecar (`apps/automation-py`), PyInstaller |
| UI | React + Vite + Tailwind + shadcn/ui + **UI SDK** ([ui-sdk.dev](https://ui-sdk.dev/): `@ui-sdk/core`, `@ui-sdk/react`) + `@ai-sdk/react` |

> **UI development rule:** every interactive component in `apps/web` is built with **UI SDK** primitives (`@ui-sdk/react/*` — button, dialog, menu, toast, input, separator, … via the shadcn-style wrappers in `src/components/ui/`) styled strictly to `DESIGN.md`. Do not add competing component/behavior libraries (Radix, MUI, Headless UI, etc.); see [AGENTS.md](AGENTS.md).
| Contracts | Zod schemas in `packages/shared` |

## 4. UI/UX

Carried over verbatim from Mothership Code's `DESIGN.md` (charcoal `#0a0b0d`, cherry `#8e132d`/`#e85a76`, Geist fonts, 5 zones). See `DESIGN.md`.

## 5. Security model

- Sidecars bind `127.0.0.1` on random ports with per-launch bearer tokens (timing-safe compare).
- Workspace jail by default; `.git/` and `.env` writes blocked through file and shell tools.
- `run_command` denylist + timeout + 20 KB caps + process-tree kill; shell off by default.
- `web_fetch` SSRF blocklist with pinned DNS, manual redirect validation, 2 MB/50 KB caps, untrusted-data framing.
- Secrets AES-256-GCM encrypted; master key in the system keyring.

# AGENTS.md — Mothership Vibe rulebook

## Sources of truth
- `PRD.md` — product scope and locked decisions.
- `ARCHITECTURE.md` — process topology and module responsibilities.
- `DESIGN.md` — UI tokens and layout rules (do not invent new colors/radii).
- `PLAN.md` — slice-by-slice roadmap; `/next` runs the first unchecked slice.

## Conventions
- **Rust** (`apps/desktop/src-tauri`): stays thin — no business logic. Format with `cargo fmt`, lint with `cargo clippy`.
- **Go** (`apps/server-go`): `gofmt`, `go vet`, table-driven tests. Pure-Go SQLite (`modernc.org/sqlite`) — no cgo.
- **Python** (`apps/automation-py`): type hints, `ruff`, pytest.
- **TypeScript** (`apps/web`, `packages/shared`): strict mode, no `any`, Prettier (2-space, single quotes, semicolons), ESLint.
- **UI** (`apps/web`): **must use UI SDK** ([ui-sdk.dev](https://ui-sdk.dev/)) — `@ui-sdk/react/*` primitives (`@ui-sdk/core` underneath) wrapped in `src/components/ui/`, styled strictly to `DESIGN.md` tokens. Add missing behaviors via UI SDK primitives; never introduce another component/behavior library (Radix, MUI, Headless UI, …).
- Files: `kebab-case.ts`, `snake_case.go` (exported `PascalCase`), `snake_case.py`.
- Tool names and JSON params are locked to Mothership Code `PRD.md` §4: `list_files`, `read_file`, `write_file`, `search_code`, `run_command`, `git_diff`, `web_fetch`.

## Safety invariants (never regress)
- Sidecars bind `127.0.0.1` only and require the per-launch bearer token (timing-safe compare).
- Workspace jail by default; block path traversal; block `.git/` and `.env` writes via file and shell tools.
- `run_command`: denylist, hard timeout, 20 KB output cap, process-group kill; shell execution default **off**.
- `web_fetch`: SSRF blocklist + pinned DNS, manual redirect validation, 2 MB raw / 50 KB output caps, untrusted-data framing.
- Never expose the app DB, credentials or keyring secrets to tools.
- Secrets encrypted at rest (AES-256-GCM); master key from the system keyring.

## Build & test
```bash
pnpm install && pnpm build:web      # web
cd apps/server-go && go test ./...  # Go
cd apps/automation-py && pytest     # Python
pnpm dev:desktop                    # Tauri shell (dev)
```

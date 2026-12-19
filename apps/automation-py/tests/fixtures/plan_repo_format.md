# Demo Project — Plan

## Phase 1 — Foundation

- [x] **1.1 — Scaffold repo** · Deps: —
  - Build: create the folders.
  - Verify: `pnpm test:shared` passes.
- [ ] **1.2 — API client** · Deps: 1.1
  - Build: loopback HTTP client with timeouts/token.
  - Files: `internal/automation/client.go`.
  - Verify: `go test ./internal/automation/` passes.
- [ ] **1.3 — Routes** · Deps: 1.2
  - Build: `POST /api/v1/automations/next`.

---

## Phase 2 — UI

- [ ] **2.1 — Composer mode** · Deps: 1.3
  - Build: `Run /next` composer mode.
  - Verify: `pnpm test:web` passes; click `Run /next` in the composer.

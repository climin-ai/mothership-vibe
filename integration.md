# Integrating Mammoth and Sabretooth into Mothership Vibe

[Three-project reference](./reference.md) · [Phase 10A tasks](./PLAN.md#phase-10a--mammoth-and-sabretooth-integration) · [Architecture](./ARCHITECTURE.md) · [Design system](./DESIGN.md)

**Target design for Linux.** Vibe provides the local connection, canvas and project execution services. The siblings run independently. This document maps proposed behavior to existing code. No bot route, grant or native host is available merely because its underlying Vibe service exists.

## 1. Process boundaries

```mermaid
flowchart TB
  subgraph V["Mothership Vibe"]
    R["Tauri · visibility and lifecycle"]
    W["React · Settings, canvas, composer and review"]
    G["Go · proposed scoped bot adapter"]
    E["Go · sessions, policy, tools, verification and Force"]
    D[("Vibe database")]
    R -->|window state| G
    W <-->|selection, status and user decisions| G
    G -->|authorized operation| E
    E -->|evidence and usage| G
    E --> D
    G -->|receipts| D
  end
  M["Mammoth Go · consent, context and voice"]
  S["Sabretooth Go · goals, checks and budgets"]
  M <-->|Mammoth grant| G
  S <-->|Sabretooth grant| G
  S -->|optional redacted notification| M
  S <-->|bounded job API| C["Cloud runner"]
```

Vibe’s Tauri shell supervises Vibe’s own sidecars. Each sibling supervises its own Go service and floating desktop window. Vibe hosts a React representation of each connected bot. Closing Vibe releases the canvas and invalidates its launch credentials. It does not quit the sibling processes.

| Boundary | Existing Vibe source | Phase 10A change |
| --- | --- | --- |
| Native window | [Tauri entry](./apps/desktop/src-tauri/src/main.rs), [supervisor](./apps/desktop/src-tauri/src/supervisor.rs), [bootstrap](./apps/desktop/src-tauri/src/bootstrap.rs) | Report visibility, minimize, restore and shutdown. Preserve the private bootstrap used by Vibe’s webview. |
| Web selection | [Workspace page](./apps/web/src/pages/WorkspacePage.tsx), [workspace store](./apps/web/src/store/workspace-store.tsx), [session store](./apps/web/src/store/session-store.tsx) | Report selection revision, nullable workspace and session IDs, session kind and canvas readiness. Clear stale selection during navigation. |
| Go adapter | [Router](./apps/server-go/internal/httpapi/router.go), [middleware](./apps/server-go/internal/httpapi/middleware.go) | Add restricted handlers and a proposed `apps/server-go/internal/bots/` package. Validate peer, scope and action before calling existing services. |
| Contracts and storage | [Shared exports](./packages/shared/src/index.ts), [migrations](./apps/server-go/internal/db/migrations.go) | Publish versioned schemas and fixtures. Persist Vibe action receipts and references to Vibe records. Keep companion memory and goal ledgers in their owning applications. |
| Execution | [Chat](./apps/server-go/internal/httpapi/chat.routes.go), [Force](./apps/server-go/internal/httpapi/force.routes.go), [verification](./apps/server-go/internal/agent/verification.go) | Preserve existing profiles, approvals, sandbox, snapshots and Force review. Python workflows remain behind Vibe Go. No additional agent tool is required. |

## 2. Day-zero connection · BOT-1–BOT-8

The first demonstration uses a real Vibe build and one minimal Go client at a time. No model call, sensor, project mutation or cloud account is needed. Both clients begin with the same read-only protocol and separate grants.

1. **Discover and confirm.** Review the proposed private Linux socket under `$XDG_RUNTIME_DIR` for discovery. Validate socket ownership and peer identity. Show the named requesting bot, requested access and expiry in Vibe Settings. Bind confirmation to the pending instance. A matching local username alone cannot grant access.
2. **Issue limited access.** Exchange protocol version, peer identity, launch ID, supported capabilities and limits. Vibe Go grants only approved presence and selection access initially. Keep short-lived credentials in the two Go processes. Do not pass Vibe’s webview token, provider secrets or automation credentials to either sibling.
3. **Read a snapshot.** Use authenticated loopback HTTP and SSE. Preserve loopback peer checks, exact Host validation including port and timing-safe authentication. An adapter grant must fail on ordinary operator routes. Avoid probing ports or placing credentials in URLs, logs or frontend storage.
4. **Follow changes.** Scope sequence numbers to a producer launch. Include event ID, instance ID, kind and validated payload. Ignore duplicates. On a gap or restart, stop applying deltas and fetch a fresh snapshot. On revocation, close that peer’s streams, withdraw its display grant and deny further actions.
5. **Prove isolation.** Open two disposable workspaces and a workspace-free Chat session. Switch, minimize, restore, revoke, restart and pair again in both launch orders. Record observed IDs and zero newly submitted turns or jobs. A Mammoth credential must fail as Sabretooth and vice versa.

Vibe’s `@mothership/shared` is workspace-private. BOT-2 should export a pinned schema bundle with valid and invalid examples for Zod and both Go consumers. Reject unsupported major versions and unknown action kinds. Keep each app buildable independently. Update [API](./docs/API.md), [database](./docs/DATABASE.md) and [security](./docs/SECURITY.md) documentation as the corresponding interfaces ship.

### Data allowed after pairing

| Proposed capability | Minimum information | What it authorizes |
| --- | --- | --- |
| Presence and selection | Window state, readiness, selection revision, mode and authorized IDs | Read-only context. No history, file content, drafts or session creation. |
| Presentation | Bot identity, host generation, look, activity, accessible status and expiry | Render or release one avatar. Display events never submit a turn. |
| Mammoth context and reply | Scoped failure summary, change counts, suggestion ID or text deliberately addressed to Mammoth | Offer help or answer in the same conversation. No raw media or unrelated messages. |
| Mammoth reviewed intent | Final prompt, target, mode, expiry, intent ID and approval reference | One reviewed request, subject to all Vibe checks. |
| Sabretooth goal action | Goal ID, revision, pinned target, operation, candidate, deadline and reserved allowance | One supported step under the approved scope. No change to the contract or its limits. |
| Status, evidence and stop | Caller-owned action ID, run identity, usage, check references and terminal state | Observe or request cancellation of that authorized operation. No access to another caller’s runs. |

## 3. Canvas and desktop UI · BOT-9–BOT-10

Keep the [Cockpit](./cockpit.md) launch choices Chat, Code and Vibe. Both bots use the workspace the developer already has open. Pairing, receiving a suggestion and restoring the window must leave the current mode, unsent text and attachments intact.

### Placement in the existing shell

| Surface | Integration behavior |
| --- | --- |
| [Settings → Security](./apps/web/src/components/settings/SecuritySection.tsx) | Show separate rows for Mammoth and Sabretooth with connection state, scope, expiry, Pair and Revoke. Route Mammoth privacy choices to its owner. Display a reason when a feature is unavailable. |
| [AgentWorkspace](./apps/web/src/components/canvas/AgentWorkspace.tsx) | Coordinate avatar slots with the active canvas. Keep the existing Vibe steps, message scroller, dock and inspector. Release the slot when the destination is no longer valid. |
| [AgentFeed](./apps/web/src/components/canvas/AgentFeed.tsx) | Render a labeled Mammoth suggestion or a Sabretooth progress entry in the bound conversation. Key entries by origin and event ID. Update progress in place and preserve scroll position when the reader has moved away. |
| [AgentActivityIndicator](./apps/web/src/components/canvas/AgentActivityIndicator.tsx) | Reuse the existing status row and 20 px orb. For bot-only work, delay the orb two seconds. If the same Vibe turn is already shown, use its indicator once. Clear bot activity during cloud waits and on stop. |
| [FloatingComposer](./apps/web/src/components/composer/FloatingComposer.tsx) | Route only a deliberate reply to Mammoth to its channel. Keep ordinary Send, Stop, file mentions and attachments on their existing paths. During authorized voice activity use a numeric level or state for the composer effect. |
| [PlanCard](./apps/web/src/components/canvas/PlanCard.tsx), [ApprovalCard](./apps/web/src/components/canvas/ApprovalCard.tsx) and [ReportCard](./apps/web/src/components/canvas/ReportCard.tsx) | Preserve plan approval, tool decisions and human review as separate steps. Keep worker selection and Apply in Force. A bot message cannot respond to these controls on the user’s behalf. |

**Shared components, distinct identities.** Consume pinned exports from the [two bot previews](./reference.md#read-the-three-projects-together) with React as a peer and scoped styles. Exclude preview URL parameters, simulated states, backgrounds and global CSS. Use Vibe tokens for surrounding controls. Keep the blue Clover and amber fanged Cat recognizable in both themes. Pair color with a name and status such as “Mammoth, privacy shutter closed” or “Sabretooth, goal paused.”

| Vibe state | Avatar location | Conversation behavior |
| --- | --- | --- |
| Visible with ready canvas, including unfocused | One 64 px avatar per enabled bot in the canvas | Show only content scoped to this conversation. Never change selection to surface an update. |
| Visible without a ready canvas | Retain the previous valid host until the replacement is ready or its grant expires | Withhold targeted messages. Leave Cockpit and empty-state navigation intact. |
| Minimized | Each sibling owns its 96 px avatar in a transparent 144 px HUD | Restore the intended context only on deliberate activation. A drag moves the HUD. |
| Closed or disconnected | Sibling-owned HUDs with local status | Mammoth may keep local features available. Sabretooth pauses dependent work while monitoring existing jobs and charges. Reconnect and validate before acting. |

Use a separate generation and renewable display grant for each bot. Prepare the destination, hide the old avatar, acknowledge release and then show the new one. On a crash wait for the previous grant to expire. Ignore stale acknowledgements. With both bots present, avoid overlap and keep independent keyboard targets. Respect reduced motion, visible focus and Vibe’s existing live status announcements. No focus theft, duplicate speech, floating transcript or extra composer.

## 4. Shared execution path · BOT-11–BOT-13

Vibe Go records the caller, stable action ID, authorized target, payload digest, expiry and pending receipt before dispatch. Recheck authority and workspace state immediately before each effect. Associate session creation and run submission with durable identities. Identical retries return the known receipt. A conflicting payload with the same ID fails. After a lost response, reconcile the receipt with the underlying run. Keep uncertain outcomes blocked.

Existing routes below are relative to Vibe’s `/api/v1`. They identify services for Vibe to reuse internally. The scoped adapter must never forward arbitrary URLs or expose the full router to either bot.

| Operation | Existing Vibe surface | Required behavior |
| --- | --- | --- |
| Resolve a target | `GET /workspaces`, `GET /sessions`, `GET /sessions/{id}` | Check membership, session kind and authority. Workspace-free Chat cannot authorize a project mutation. |
| Delegate a turn | `POST /sessions`, `POST /chat`, `GET /sessions/{id}/runs` | Create only the requested session. Keep the execution stream in Vibe. Preserve [Vibe Mode](./vibe.md) plan approval and profile restrictions. |
| Launch Force | `POST /force`, `GET /force/{id}`, `GET /force/{id}/diffs` | Require an explicit eligible Force action. Recheck worker selection and branch tips. Never enable Force inside a restricted Vibe Mode session. |
| Review or stop | `POST /force/{id}/apply`, `POST /force/{id}/stop` | Keep Apply separately reviewed. Confirm actual termination. The baseline router lacks the documented `POST /runs/{id}/stop` for single turns. SAB-3 must supply and test scoped cancellation. |

## 5. Mammoth workflow · MAM-1–MAM-5

1. **Observe within scope.** Vibe supplies minimal fresh context. Mammoth decides whether a repeated failure merits a suggestion. Its shutter, quiet hours, calls and cooldowns may suppress the suggestion. No camera, microphone or screen data crosses the bridge.
2. **Offer help.** Show a short, attributed proposal in the correct conversation. The user can reply, edit, accept, dismiss or ignore it. An informational reply follows the Mammoth channel. It never goes through the coding endpoint.
3. **Review the exact action.** Bind explicit acceptance to the final prompt, selection revision, destination, mode and expiry. A changed selection or subsequent edit invalidates acceptance. A generic spoken “yes” is insufficient. Return ambiguity to the canvas.
4. **Track the result.** Submit the approved action once and report its receipt. A dismissed proposal produces zero runs. On shutter closure stop effects promptly, discard stale updates and let Mammoth control capture and playback. During voice use one composer effect or the sibling’s HUD ring, never both.

## 6. Sabretooth workflow · SAB-1–SAB-7

1. **Pin the goal.** Sabretooth owns the reviewed objective, workspace, checks and limits. Switching tabs changes what Vibe displays. It cannot redirect the goal. Stop new work if the bound target disappears, changes identity or loses authorization.
2. **Bound each step.** Sabretooth reserves against the whole goal. Vibe enforces the delegated deadline, tokens and cost across planner, workers, corrections and fallback. [Force currently sets the token ceiling to zero](./apps/server-go/internal/force/runtime.go), meaning unlimited. Refuse an unattended action whose maximum cost cannot be enforced. Reconcile final usage once.
3. **Verify the deliverable.** Return [structured evidence](./packages/shared/src/evidence.schema.ts) for the matching criteria, candidate digest or worker tips. Where required evidence is unavailable, add a policy-checked runner in Vibe. Report denied, skipped, timed-out and missing checks accurately. Sabretooth alone declares goal completion.
4. **Protect user edits.** Bind a [named checkpoint](./apps/server-go/internal/services/checkpoints.go) to the verified tree. Revalidate permissions and current content before restoring. A pre-turn `turn_snapshot_id` can undo its matching step. Passing a review `snapshot_id` to [revert](./apps/server-go/internal/httpapi/diff.routes.go) discards toward HEAD and may remove untracked files. Never treat it as a last-good checkpoint.
5. **Show progress.** Vibe shows the current stage and result for the bound goal. A deliberate action opens Mission Control for budget details, metrics, Pause, Resume, Steer and Abort. Distinguish cancellation requested from cancellation confirmed. Keep the original Vibe controls for active Vibe operations.
6. **Wait for external jobs.** Vibe prepares an approved versioned artifact. Sabretooth owns submission, polling, billing and cancellation. Show “Waiting for training” without a thinking orb or model calls. A retry after failure requires reconciliation of the prior job and a fresh bounded Vibe action.

## 7. Integration acceptance · BOT-14

| Exercise | Evidence required |
| --- | --- |
| Vibe alone and each peer independently | Existing Chat, Code, Vibe Mode and Force behavior preserved. Both startup orders work. An incompatible client gets no authority. |
| Both bots present | One Clover and one Cat, distinct accessible labels and independent revocation. Shutter closure leaves the goal unchanged. Pausing a goal leaves privacy settings unchanged. |
| Context changes during work | A pending Mammoth proposal expires. Sabretooth retains its original target. No content leaks into the new conversation. |
| Lost reply or restart | One receipt per authorized operation, no duplicate session or run, no automatic replay of unresolved writes. |
| Failed build and correction | A dismissal creates zero turns. A confirmed handoff creates one. A goal requires fresh passing checks. Three equivalent failures under the default policy stop a fourth dispatch. |
| Optional escalation | Mammoth receives only an event ID, opaque goal reference, status, expiry and redacted summary. Suppression is respected. A missing companion leaves Sabretooth usable. |

Use disposable repositories and synthetic markers. Record revisions, capabilities, event counts, run IDs and observed outcomes in [testing notes](./docs/TESTING.md). Verify visible, minimized, closed and restored windows on Linux. A browser preview or fixture alone cannot establish native integration.

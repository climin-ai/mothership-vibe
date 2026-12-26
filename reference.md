# Mothership Vibe development reference

[Bot architecture and UI integration](./integration.md) · [Phase 10A delivery plan](./PLAN.md#phase-10a--mammoth-and-sabretooth-integration) · [Vibe architecture](./ARCHITECTURE.md) · [Vibe design](./DESIGN.md)

**Mothership Vibe is the execution platform. Mammoth and Sabretooth are sibling bots built for its canvas.** Mammoth decides when to offer help. Sabretooth works toward a goal the developer has explicitly set. Vibe decides which project actions are allowed and performs them.

At [Vibe c68cada](https://github.com/climin-ai/mothership-vibe/commit/c68cadaae3f9ee77b93a8fc217ffb6a09260fe7da7d8a2996ede8f40e888f4ed), Phase 10A is planned. Both siblings have working React previews. Pairing, native hosting and delegated execution still need implementation and live verification. Use this guide to decide where a change belongs. Use [PLAN.md](./PLAN.md) for order and completion.

## What belongs where

| Question | Mothership Vibe | Mammoth | Sabretooth |
| --- | --- | --- | --- |
| What starts work? | A user action or a validated request under Vibe policy | A permitted signal may prompt an offer. The user chooses whether to act. | A reviewed Goal Contract specifies the workspace, checks, limits and allowed actions. |
| What does it own? | Workspace identity, sessions, conversation, Code, Chat, Vibe Mode, tools, approvals, Git and Force | Local sensing, privacy shutter, memory, interruption timing, feedback and voice | Planning across iterations, verification decisions, budgets, cloud jobs, recovery and Mission Control |
| What appears in Vibe? | Existing canvas, composer, approval cards, reports and inspector | Blue Clover, a suggestion or an explicitly addressed reply | Amber Cat, current goal stage, check result and a link to the goal |
| What survives a Vibe shutdown? | Persisted sessions, run records and checkpoints | Local companion features and its own floating avatar | Its own avatar, goal ledger and monitoring of billable jobs. Vibe-dependent work pauses. |
| What counts as success? | A recorded operation and its evidence | A useful, timely offer that respects dismissal and privacy | Every required check passes for the exact deliverable within the approved limits. |

Each application has an independent Linux process lifetime, settings and local data. Each Go service is the sole writer of its own database. The bots never open Vibe’s database, edit project files, run project commands or manage Git directly. Vibe works with neither, either or both bots installed.

## Read the three projects together

The links below pin the sibling revisions used to plan Phase 10A. Check the current revisions before changing a contract. Each repository controls its own behavior and release evidence.

| Source | Vibe | Mammoth · 7c4fbd7 | Sabretooth · 4a750a6 |
| --- | --- | --- | --- |
| Product requirements | [Vibe PRD](./PRD.md) | [Ambient companion](https://github.com/climin-ai/mammoth/blob/7c4fbd7e6524f9469cb116b74af2f3e97229cc1c59c3176d6ca0013e158c22d8/prd.md) | [Goal-driven engineer](https://github.com/climin-ai/sabretooth/blob/4a750a61bf206733cd2838848329ca6250977fea211918131b52a92356574289/prd-sabretooth.md) |
| Development rules | [Project rules](./AGENTS.md) and [language ownership](./languages.md) | [Mammoth reference](https://github.com/climin-ai/mammoth/blob/7c4fbd7e6524f9469cb116b74af2f3e97229cc1c59c3176d6ca0013e158c22d8/referance.md) | [Sabretooth reference](https://github.com/climin-ai/sabretooth/blob/4a750a61bf206733cd2838848329ca6250977fea211918131b52a92356574289/referance.md) |
| Runtime | [Architecture](./ARCHITECTURE.md) | [Presence, consent and initiative](https://github.com/climin-ai/mammoth/blob/7c4fbd7e6524f9469cb116b74af2f3e97229cc1c59c3176d6ca0013e158c22d8/architecture.md) | [Contracts, ledger and verification](https://github.com/climin-ai/sabretooth/blob/4a750a61bf206733cd2838848329ca6250977fea211918131b52a92356574289/architecture.md) |
| Interface | [Vibe design system](./DESIGN.md) | [Clover, shutter and speech](https://github.com/climin-ai/mammoth/blob/7c4fbd7e6524f9469cb116b74af2f3e97229cc1c59c3176d6ca0013e158c22d8/design.md) | [Cat, progress and steering](https://github.com/climin-ai/sabretooth/blob/4a750a61bf206733cd2838848329ca6250977fea211918131b52a92356574289/design.md) |
| Implementation order | [Phase 10A](./PLAN.md#phase-10a--mammoth-and-sabretooth-integration) | [Mammoth P0–P7](https://github.com/climin-ai/mammoth/blob/7c4fbd7e6524f9469cb116b74af2f3e97229cc1c59c3176d6ca0013e158c22d8/plan.md) | [Sabretooth P0–P7](https://github.com/climin-ai/sabretooth/blob/4a750a61bf206733cd2838848329ca6250977fea211918131b52a92356574289/plan.md) |
| UI source | [Workspace canvas](./apps/web/src/components/canvas/AgentWorkspace.tsx) | [Mammoth exports](https://github.com/climin-ai/mammoth/blob/7c4fbd7e6524f9469cb116b74af2f3e97229cc1c59c3176d6ca0013e158c22d8/apps/web/src/index.ts) | [Sabretooth exports](https://github.com/climin-ai/sabretooth/blob/4a750a61bf206733cd2838848329ca6250977fea211918131b52a92356574289/apps/web/src/index.ts) |

Start a Vibe change with the owning source. [Cockpit](./cockpit.md) governs the three launch choices. [Vibe Mode](./vibe.md) governs guided planning and mandatory approval. Check [API contracts](./docs/API.md) against the [Go router](./apps/server-go/internal/httpapi/router.go), and consult [storage](./docs/DATABASE.md), [security](./docs/SECURITY.md) and [testing](./docs/TESTING.md) for the behavior affected. [Third-party integrations](./docs/INTEGRATIONS.md) covers external services. The [sibling integration guide](./integration.md) covers local bot connections.

## How the relationships work

**Vibe and Mammoth.** Mammoth may observe an authorized summary of the active context. A workspace switch invalidates a pending proposal. Showing a suggestion, dismissing it or replying to Mammoth must never start a coding turn. When the user approves a specific prompt and target, Vibe checks them again and applies its usual execution rules.

**Vibe and Sabretooth.** Sabretooth pins the reviewed target for the lifetime of a goal. Switching tabs does not retarget it. Vibe validates every delegated operation, enforces its allowance and returns run identities, usage and evidence. Sabretooth accounts for the entire goal and decides whether to continue, pause or finish. A completed Vibe turn alone cannot complete a goal.

**Mammoth and Sabretooth.** Their shared UI uses the same component conventions with different silhouettes, colors and accessible status labels. Their permissions remain independent. Sabretooth may send a redacted completion or escalation event to an authorized Mammoth receiver. Mammoth may defer or suppress it. A notification carries no permission to resume, increase a budget, apply changes or publish work.

### The same failed build in three situations

| Situation | Expected outcome |
| --- | --- |
| Only Mammoth is connected | Mammoth can offer “Ask Vibe to plan a fix?” Declining leaves the workspace untouched. |
| Sabretooth has an active goal | Sabretooth can request a bounded correction under the existing contract. Vibe records the attempt and returns fresh check evidence. |
| Both bots are connected | Sabretooth remains responsible for its goal. If the same failure repeats three times under the default policy, it stops and offers next steps. Mammoth can announce the decision once if permitted. Hearing the announcement starts no new run. |

## Keep the work aligned from day zero

| Vibe tasks | Sibling checkpoint | Evidence to retain |
| --- | --- | --- |
| BOT-1–BOT-6 | Both P0 | Versioned contract, peer isolation, selection and visibility trace, denied writes |
| BOT-7 and BOT-8 | Mammoth P0 and Sabretooth P0–P1 independently | Real read-only pairing, revocation, restart and correct target identity for each client |
| BOT-9–BOT-10 | Mammoth P1 and Sabretooth P4 | One avatar per enabled bot across canvas and desktop, no stolen focus |
| BOT-11–BOT-13 | Mammoth P5 and Sabretooth P2 | Durable receipts, exact session and run counts, independent approval and Force review |
| MAM-1–MAM-5 | Mammoth P2–P6 | Context expiry, privacy controls, text routing, reviewed handoff and voice interruption |
| SAB-1–SAB-7 | Sabretooth P2–P6 | Enforced limits, confirmed stop, candidate evidence, guarded restore and cloud handoff |
| BOT-14 | Both P7 | Independent upgrades and shutdown, coexistence, missing peers and incompatible versions |

Record the revisions, capability versions, relevant local edits, checks run and remaining gaps for each task. Keep simulated previews, real process traces, native window checks and live provider results distinct. Never copy credentials, private transcripts, raw media or project diffs into compatibility records.

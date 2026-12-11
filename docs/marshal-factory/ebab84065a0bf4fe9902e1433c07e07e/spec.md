The spec is the design document reproduced below, docs/studio-fleet-factory/factory-subagents-design.md on branch docs/factory-subagents (draft PR #254). It is not in this checkout: wherever the plan links ../factory-subagents-design.md, read the text below.

State of main when this was submitted (2026-12-10): main is at ef270028 (it carries #251). Two pull requests may land while this runs and touch nearby code: the routing fix (branch fix/factory-worker-routing: factory worker session routing in internal/acp, internal/app and web/bridge/factory_*.go) and the Floor PR (branch fix/floor-lanes-parked-workers: AgentStatus todo and route fields, the factory store's failed-write recovery, Floor UI). The factory's legibility plan 1 (PR #252) adds web/bridge/factory_status.go; do not edit that file. Re-read every anchor against main before editing.

Commit once per task, titled `factory-subagents-1: task <n> — <title>`.

---

# Factory subagents: workers that delegate, and a Floor that shows it

Status: design, 2026-12-10. Plans:
[1 delegation](plans/2026-12-10-factory-subagents-1-delegation-plan.md) ·
[2 bridge](plans/2026-12-10-factory-subagents-2-bridge-plan.md) ·
[3 Floor](plans/2026-12-10-factory-subagents-3-floor-plan.md).

Authored against `main` at `ef270028`.

## Why

Factory workers are allowed to delegate, but none ever has.

- **The settings are there.** Every approval freezes per-role subagent
  settings (`FactorySubagentSettings`: enabled, model, concurrency). The
  bridge passes them to the worker's `session/new` as `subagentSettings`
  (`web/bridge/factory_ownership.go:285–314`), once the runtime says it can
  bind them. On strix, plan 22 and legibility 1 both run with subagents
  enabled for both roles, three at a time.
- **Nobody uses them.** On 2026-12-10, the session databases of all five
  factory workers on strix held no `agent.run` call and no subagent
  workspace. Plan 22's implementer alone made 170 `shell.run`, 62
  `file.edit` and 60 `file.read` calls, all in its own turns.
- **Nothing asks for it.** `BuildFactoryPrompt`
  (`web/bridge/factory_prompts.go:309`) never mentions delegation. Plans mark
  tasks "Parallel-safe with: Task N", but nothing turns that into "send these
  to children". A fast model given a sequential plan works sequentially.

The machinery for doing it well already exists, agent-side:

- **`agent.run`** (`internal/agent/subagent.go:338`) runs a child in the
  background, up to the session's cap. By default the child gets its own git
  worktree and branch from the parent's committed HEAD, and commits its own
  work there.
- **`agent.integrate` and `agent.discard`**
  (`internal/agent/subagent_lifecycle.go`) merge a reviewed child candidate
  into the parent's branch, or abandon it. Both are addressed by task key and
  exact candidate commit, and a conflict aborts only that merge.
- **The session status reports its children** as `acpwire.Subagent`
  (`internal/acpwire/runs.go:11`, carried on `status.Subagents`). Each has
  its label, status, model, provider, headline, whether it can be drilled
  into, and its workspace evidence, including integration state.
- **The Studio can already read a child's transcript:**
  `BridgeClient.stack(sessionId, subagentId:)`
  (`app/lib/src/client/bridge_client.dart:1207`).

The bridge is ready for delegating workers too:

- **A turn that launched children waits for them.**
  `factoryWorkers.delegatedTurn` (`web/bridge/factory_workers.go:477`)
  compares the worker session's child projection before and after the turn.
  - When the turn launched children that have not all settled, the effect is
    not completed. A `FactoryDelegatedTurn` (`contract/factory.go:356`: effect,
    worker, session, parent turn, child ids, state) is persisted beside it as
    `delegated`.
  - Unknown children never count as settled.
- **The bridge already reads a session's children.** `sessionChildren` and
  `factoryChildProjection` (`factory_workers.go:406–452`) read
  `status.Subagents` into `FactoryChild` (session, id, label, status,
  terminal). The projection drops the model, provider, headline, drill and
  workspace fields the agent sends.

What is missing:

- the instruction to delegate;
- a guard against delegated work that settled but never reached the pull
  request;
- a way to see children on the Floor.

## Principles

- **The plan says what may run in parallel; the worker decides to.** The
  factory tells a worker that delegation is available and where the plan
  allows it. It does not force a fan-out, and it never splits a plan itself.
- **Delegated work must reach the pull request or be accounted for.** The
  factory publishes the parent's HEAD. A child's branch that was never
  integrated is work silently lost, so the report has to account for every
  child, and the factory checks that account against the session's own
  evidence.
- **Children are part of their worker, not lanes.** A child runs inside its
  worker's runtime and holds no factory lane. The Floor shows it under its
  worker, never as a worker of its own.
- **Show, don't summarise away.** Each child is visible on its own: what it
  was asked, where it is, on which model, and its transcript, one click away.

## Decisions

### D1. Delegation is offered in the prompt, and only when enabled

When the effect's role has subagents enabled in its approved snapshot,
`BuildFactoryPrompt` adds one delegation section.

- **Implementer:**
  - It names the cap (`concurrency`).
  - It says tasks the plan marks parallel-safe may be dispatched with
    `agent.run` in the default isolated workspace, one task per child, after
    the parent commits what the children need.
  - Each child commits its own task with the plan's commit title.
  - The parent integrates each child with `agent.integrate` once it has
    inspected the candidate, or abandons it with `agent.discard` and does the
    task itself.
  - It runs the relevant tests on the integrated result before reporting.
  - Tasks that are not marked parallel-safe stay in the parent, in plan
    order.
- **Reviewer:**
  - It may split a large review by area, each child taking disjoint paths in
    the shared workspace.
  - The children are told to read only and edit nothing. The parent merges
    their findings into one report and removes duplicates.
  - This follows the reviewing procedure the repository already uses
    (`.marshal/skills/marshal-reviewing-work.md`).
- **Disabled:** when subagents are disabled, the section is absent, so the
  prompt is byte-identical to today's.

### D2. Delegated work must be integrated before it is published

Settlement is already enforced: a delegated turn waits until every child it
launched has finished. Integration is not. A child can finish, commit to its
own branch, and never be merged into the parent's checkout. The factory would
then publish a head without that work.

The check uses the session's own evidence, not the worker's word. The worker
report gains no new field: a weaker model would get one wrong, and the
evidence is already recorded agent-side.

- **When:** an implementer's completed report is accepted only after the
  bridge reads the session's children, with the same `sessionChildren` call
  the delegated turn uses. It then checks every child in the worker session
  that owned an isolated workspace, not only the children of this effect's
  turns. A child an earlier round left unintegrated is the same lost work,
  and checking the whole session needs no bookkeeping of which turn launched
  which child.
- **What it checks:** the child's recorded integration state
  (`internal/subagentwork/types.go:61`) must be one of these:
  - `integrated`, with its candidate commit an ancestor of the head being
    reported;
  - `no_changes`;
  - `discarded`.

  Any other state is rejected: `intent`, `conflict`, `refused`, `unknown`,
  or no record at all.
- **On rejection:** the completion fails as an invalid result
  (`ErrFactoryInvalidResult`), which today becomes the `invalid_result`
  decision. The reason names each child and its state, for example
  "subagent 2 (task 3) finished but was never integrated (state conflict)".
  The worker's checkout and the children's branches are kept, so a Retry
  resumes the worker to integrate them.
- **A discarded child must be explained.** When any child was discarded, the
  narration's `limitations` must name it. The PR description then says what
  was abandoned. Otherwise the report is rejected the same way.
- **Shared-workspace children** own no workspace and are not checked: their
  edits are already in the parent's checkout.
- **Reviewers** are checked only for edits. A reviewer's checkout must stay
  clean, which is enforced today (`obs.Dirty`), and that covers its children.

### D3. Children do not hold lanes, and their model follows the worker

- **Lanes:** a child runs inside its worker's runtime, so it takes no factory
  lane and no fleet agent slot.
- **Load:** the real limit is the provider. Four lanes, each with a cap of
  three, can mean sixteen concurrent model requests. This design keeps the
  per-worker cap as the only limit. A host-wide child budget is listed under
  *Not in this design*.
- **Model:** a child's model is the snapshot's `model` when set, otherwise the
  worker's own route. That makes D3 depend on the routing fix in progress
  (branch `fix/factory-worker-routing`): until then a worker's route can fall
  back to the host default, and its children with it.

### D4. The bridge reports a worker's children

- **On the agent status:** the bridge's `AgentStatus` gains a `subagents`
  list.
  - Each entry has: id, label, status (`running`, `done`, `failed` or
    `cancelled`, as the agent reports it), model, provider, headline (running
    children only), whether it can be drilled into, and, for an isolated
    child, its integration state.
  - The list is filled from the worker session's `status.Subagents`. The
    bridge's existing child projection is widened to keep the fields it
    drops today; it is not a second reader.
  - It is updated on the fleet stream with a `subagents` delta whenever the
    session reports a change.
  - While an effect waits on a delegated turn, the item's `delegated` record
    already names the children. The Floor uses it to say "waiting for 2
    subagents" on the worker card.
- **The rules:**
  - It is additive, `omitempty`.
  - `web/` stays standard-library-only, and the data crosses as contract
    JSON.
  - A worker whose session does not report children has no list, not an
    empty one, so the Studio can tell "none" from "unknown".

### D5. The Floor shows children under their worker

- **Worker card:**
  - Under its summary and progress rows, a worker card shows one children
    line, for example "3 subagents: 2 running · 1 done".
  - The line is a disclosure. Opening it lists one compact row per child: its
    label, status, model, and headline while running.
  - Each row opens the child's transcript in the same popup the worker's
    transcript uses, through `stack(sessionId, subagentId:)`.
- **Failed children:**
  - A failed child shows in the error tint.
  - A discarded one shows muted, with its reason as the row's detail.
- **Lanes:** children never appear in "Lanes & workers" as workers of their
  own, and never change a lane's fill.
- **Plan-task progress:** "Plan tasks n of m" already counts tasks by their
  commits. A child commits with the task's title, and an integrated child's
  commits become ancestors of the worker's head, so they count with no new
  rule. A task whose child is still running is not counted until it is
  integrated.
- **Kit:** every piece is drawn from the kit. If the worker rack lacks a
  disclosure row, the design system is extended first (§10): the document,
  the kit, the gallery and the goldens.

## Not in this design

- **A host-wide budget for children across factory workers.** Revisit once
  real runs show the provider's limits. The Ollama Cloud plan, not strix, is
  the likely ceiling.
- **The factory splitting a plan itself**, or dispatching children directly.
  The worker decides.
- **Delegation for external-agent workers** (Claude Code over ACP). Their
  sessions do not expose `agent.run`.
- **Controls on children from the Floor** (cancel, steer). The ACP controls
  exist (`session/subagent_cancel`, `session/subagent_steer`). Offering them
  in the Studio is a later step.

## Order

| Plan | Runs after |
|---|---|
| 1. Delegation in the prompt, and the integration check (Go) | `main`; the routing fix (`fix/factory-worker-routing`) should land first so children get the approved model |
| 2. The bridge reports children (Go, contract, Dart) | 1 is not required; the Floor PR (`fix/floor-lanes-parked-workers`) must land first, because it adds the neighbouring `AgentStatus` fields and the worker card this builds on |
| 3. Children on the Floor (app) | 2, and the Floor PR |

## Open questions

1. **Should the reviewer delegate at all?** It runs in ask mode, and its
   children inherit that. The split helps on large diffs, but a weaker model
   may duplicate findings or miss a cross-cutting one. The switch already
   exists: the reviewer's own subagent setting. Turning it off for the
   project, or for one item, removes the reviewer's section. The question is
   only which default to ship. This design keeps the current default
   (enabled), and the first real runs should decide.
2. **Should D2's check also cover a run with subagents disabled** (no
   children may exist)? It costs nothing, and it catches a runtime that
   ignored the snapshot. Plan 1 includes it.
3. **Is a discarded child acceptable without the person's say?** D2 accepts
   it with an explanation in the narration, and the reviewer then judges the
   result. The stricter choice is a `question` decision on every discard.

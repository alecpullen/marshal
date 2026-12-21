# Blocker blast radius and soft-need override

**Factory key** `factory-queue-parallelism-1-blast-radius`
**Authored against** `origin/main` at `29ded43f3`.

## Problem

When a root item parks in `needs_input` or `recovering` (as `46f1802d` and
`cf5aa1db` did on 19–20 December 2026), downstream queued items wait silently
with no indication on the blocker card that one stop is freezing an entire
subtree. In that incident, **2** stopped roots silently blocked **7** queued
items while the daemon sat at **0** active operations for ~10 hours.

Separately, when a blocked parent already has a working published PR branch,
the operator currently has no deliberate override to let a downstream child
start early on that current head without editing/dropping the `need` edge
altogether.

## Decisions

### D1 — Compute transitive blocked-count in the queue context

Add a read-only projection on the item summary/status contract:
- `BlockedQueuedCount int \`json:"blockedQueuedCount,omitempty"\`` — count of
  distinct `queued` items whose transitive `needs` graph includes this item.
- `BlockedQueuedIDs []string \`json:"blockedQueuedIds,omitempty"\`` — direct
  or transitive IDs (bounded/sorted) so the Studio and MCP can inspect them.

Compute this inside `factoryQueueContext` using the existing `needs` graph
(cycle-safe BFS/DFS over queued items only). Never count `closed` or stopped
items.

### D2 — Surface blast radius on blocker cards and the Floor

In the Studio (`app/lib/src/ui/`):
- On a `needs_input` / `recovering` card and its Floor row, when
  `blockedQueuedCount > 0`, show a concise badge/line:
  - singular: `Blocking 1 queued item`
  - plural: `Blocking N queued items`
- Sort/prioritize Waiting for Me items by `blockedQueuedCount` descending (then
  existing `waitingSince` / priority order) so the highest-leverage unblock is
  always at the top.

### D3 — Add a deliberate `start_on_current_head` soft-need override

For a `queued` item blocked on a `need` that is currently `needs_input` /
`recovering` (or otherwise unmerged) **and** already has a published PR head:
- Add command `soft_start` (`FactoryCommand.Kind = "soft_start"`) gated by
  `expectedVersion` and the normal operator authority.
- The override records the parent's current PR head as the child's stack base
  (reusing `factoryStackNeed`) without removing the `need` edge.
- Hard merge-gating stays intact: the child still cannot transition to
  `set_ready` / merge before its `need` merges (or is explicitly dropped).
- In the Studio, offer a `"Start on current head"` action on blocked queued
  items (and link to it from the blocker card when `blockedQueuedCount > 0`),
  clearly stating that a later restack may be required.

## Constraints

- `web/` stays standard library only.
- Any wire change in `web/bridge/contract` regenerates
  `app/lib/src/client/contract.g.dart` via
  `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
- Old journals remain byte-stable (`omitempty` on any new field).
- Studio UI uses only kit components and `tokens.dart`; follow
  `docs/studio-flutter/design-system.md`.
- Never silently auto-override a `need` edge: `soft_start` is always explicit.

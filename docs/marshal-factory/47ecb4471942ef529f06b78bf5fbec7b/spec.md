# Factory queue priority

Date: 2026-12-12
Status: approved, 2026-12-12; plans written in `plans/2026-12-12-factory-queue-priority-*`.
Authored against `main` at `3b01a687c`.

**Builds on (landed and in flight):**

- [Factory queue and backlog](factory-queue-design.md) (`Rank`, `Needs`,
  `NotAlongside`, lanes, `factory_queue`, `factory_rank`, `factory_set_edges`).
- **PR #356** (`fix/factory-lane-priority`): `web/bridge/factory_lanes.go` —
  `factoryLaneStarted`, `factoryLaneBefore`, `factoryLaneWants`,
  `factoryLaneWaitersAhead`, `advanceFactoryGated`, and CI evidence recorded
  while waiting for a lane.
- **PR #311** (`docs/factory-manager`, Plans 1–7; Plan 1 merged in #317, Plan 2
  in #332): `factory_status`, `factory_act`, `factoryCommandSurfaces` parity
  tests (D2), capability-filtered `tools/list`, and `TestManagerToolListSize`
  token budget (D8).
- **PR #306** (`docs/factory-authoring`, Plans 1–7; Plans 1–4 merged, Plan 5 in
  #324): structured field refusals, dry runs (`FactoryDryRunItem`), submission-
  level defaults, and Studio authoring surfaces.
- **PR #298** (`docs/floor-attention-list`, Plans 1–5; Plans 1–2 merged): the
  Floor's **List · Timeline · Queue** views, `waitingOn` / `waitingSince` on
  `FactoryItemStatus`, the Item modal and Pin-to-side panel, and touch-first
  narrow layouts (D10).
- **PR #250** (`docs/factory-legibility`, Plans 1–5; Plan 3 in #304): Now panel,
  `activitySentence`, and "work item" naming.
- **PR #342** (`docs/factory-journal-size`, Plans 1–3): small request index and
  format-2 journal compaction.
- **PR #336** (`B11`): factory and coordinator state-machine hardening.

---

## Why

The queue already has manual ordering (`Rank`, a fractional-index string over
`0-9a-z`), `Needs` / `NotAlongside` edges, and lane rationing (PR #356). That
works for ordering a small queue by hand, but breaks down under a realistic
factory backlog:

1. **Background batches block drop-in work.** When 10–15 hardening or cleanup
   items (e.g. B1–B16) are queued and running, every newly approved bugfix or
   feature joins the **bottom** of the queue (`factoryRankBetween(last, "")`).
   Getting a bugfix next means reading the whole queue and dragging it past
   every item — or repeatedly calling `factory_rank` with a neighbour id.
2. **Started low-priority work always beats fresh urgent work.** Today
   (`factory-queue-design.md` D11 and PR #356), any already-started item
   waiting for a lane (e.g. a low-priority hardening item waiting to resume
   review or CI repair) takes every freed lane ahead of a newly approved urgent
   fix.
3. **Intent is lost at authoring time.** Neither `FactoryCreate` nor
   `factory_submit_plans` can say "this feature is high priority" or "this
   cleanup batch is low priority". A person or agent has to submit, approve,
   and then re-rank item by item.
4. **Priority inversion over `needs`.** If an urgent item B `needs` a normal
   item A, manually raising B alone leaves A buried behind other normal work
   unless the person remembers to bump A too — and remembers to lower A again
   if B is later stopped or drops the need.

This design adds a **four-tier priority system** (`urgent`, `high`, `normal`,
`low`) layered cleanly on top of `Rank`, with **derived transitive priority
inheritance** over `needs`, **priority-first lane allocation**, full **MCP**
access, and quiet **Studio** controls that fit the post-floor-attention Floor
and Ember design system.

---

## What exists and in-flight touchpoints

| Area | Current / in-flight state | How priority integrates |
|---|---|---|
| **Queue order (`web/bridge/factory_queue.go`)** | `factoryRankLess` sorts by `(Rank, ApprovedAt, ID)`. `factoryApplyRank` moves one item `before` / `after` a neighbour or to the bottom. | Sort key becomes `(effectivePriority, factoryRankLess)`. Moving beside a neighbour in another tier adopts that tier; moving below an inherited floor is refused with a clear reason. |
| **Lane rationing (`web/bridge/factory_lanes.go`, PR #356)** | `factoryLaneBefore(a, b)` orders `(factoryLaneStarted, factoryRankLess)`. `factoryLaneWaitersAhead` holds free lanes for higher-priority standing `laneWants`. `factoryScheduleOrder` uses `len(Effects) > 0` + `factoryRankLess`. | Unify both `factoryScheduleOrder` and `factoryLaneBefore` on `(effectivePriority, factoryLaneStarted, factoryRankLess)`. Higher-priority fresh work takes the next free lane ahead of lower-priority started work; live workers are never preempted. |
| **Journal & compaction (`web/bridge/factory_store.go`, PR #342)** | Append-only JSONL; replay re-marshals records and compares bytes. PR #342 adds format-2 compaction snapshots of full `FactoryItem` structs and a small request index. | Append optional `Priority string` (`json:"priority,omitempty"`) to `FactoryItem`, `FactoryCreate`, and `FactoryQueueCommand`. `"normal"` stores as `""` (omitted), preserving byte-identical replay for existing journals and surviving format-2 compaction automatically. |
| **Derived status (`web/bridge/factory_status.go`, `contract/factory_status.go`)** | `FactoryItemStatus` carries `Cause`, `Next`, `WaitingOn`, `WaitingSince`, and (PR #332) `Actions`. | Add `Priority`, `EffectivePriority`, and `InheritedFrom` to both `FactoryQueueEntry` and `FactoryItemStatus`, computed from one shared bridge helper so the Floor's List, Queue, Item modal, and Marshal can never disagree. |
| **Authoring & dry-run (`factory_submission.go`, `factory_dryrun.go`, PR #306)** | `factory_submit_plans` supports submission-level `spec` / `specSource` (authoring 6) and `dryRun: true` (`FactoryDryRunItem`, authoring 3). Structured field refusals (authoring 2). | Add optional `priority` on `FactoryCreate`, `factory_create_draft`, `factory_update_draft`, and `factory_submit_plans` (submission-level default + per-plan override). Invalid values return structured refusal on field `"priority"` / `"plans[N].priority"`. |
| **MCP parity & tool budget (`mcp_factory_tools.go`, `factory_surfaces.go`, PR #311)** | Plan 4 adds `factoryCommandSurfaces` (`TestEveryCommandKindHasASurface`), capability-filtered `tools/list`, and `TestManagerToolListSize` (baseline + 10% cap). `factory_rank` and `factory_set_edges` require `editDraft`. | Add one batch-capable tool `factory_set_priority` under `editDraft`, mapped from command kind `"set_priority"` in `factoryCommandSurfaces`. Enrich existing read tools (`factory_queue`, `factory_status`, `factory_list`, `factory_get`). Keep schema concise so `TestManagerToolListSize` stays well within budget. |
| **Studio Floor & Item surfaces (`app/lib/src/ui/`, PR #298, PR #250)** | Floor views are **List · Timeline · Queue**; default List groups by Waiting on / Programme / Stage; clicking a row opens the Item modal (or pinned side panel); Queue uses `DagCanvas` + `RankedList`; legibility 3 adds `activitySentence`. | Follow Ember (`design-system.md`): priority uses words + icons (`Pill.icon`), **never** status colours; `normal` is quiet (hidden on rows). Extend `RankedList` (§10) with optional tier headers and trailing control. Add priority pickers to `FloorQueue`, Item modal / `WorkItemScreen`, `HandoffSheet`, and `ApproveTogetherSheet`. |

---

## Principles

- **One contract.** Studio and MCP read the same derived `priority`,
  `effectivePriority`, and `inheritedFrom` fields and mutate through the same
  bridge command rules.
- **The bridge decides, Studio and Marshal word it.** Effective priority and
  inheritance are derived in Go on every read and scheduler pass, never
  re-derived in Dart or inferred by an LLM.
- **Zero friction when unused.** Omitting priority means `normal`. An
  unprioritized queue behaves, schedules, and looks identical to today.
- **Never preempt live work.** Priority governs who gets the next freed lane; a
  running worker always finishes its current step cleanly.
- **Colour means status (Ember §1.3).** Priority is communicated through words,
  icons, and tier grouping — never by borrowing `err`, `warn`, `ok`, or
  `active`.
- **Byte-compatible journals.** Existing journals replay byte-for-byte
  unchanged without migration.

---

## Decisions

### D1. Four closed priority tiers, sparsely stored

A work item's priority is a closed string vocabulary declared in
`web/bridge/contract`:

```go
const (
	FactoryPriorityUrgent = "urgent"
	FactoryPriorityHigh   = "high"
	FactoryPriorityNormal = "normal"
	FactoryPriorityLow    = "low"
)
```

| Tier | Order weight | Intent |
|---|---|---|
| `urgent` | 0 | Drop-in priority; takes the next free lane ahead of all lower tiers |
| `high` | 1 | Elevated work; runs ahead of normal and low work |
| `normal` | 2 (default) | Standard queue work |
| `low` | 3 | Opportunistic / background work (e.g. cleanup, hardening batches); runs when no higher-tier work needs a lane |

**Storage & normalization:**

- On `FactoryItem` and `FactoryCreate`, `Priority string` carries
  `json:"priority,omitempty"`.
- Both `""` and `"normal"` mean `normal`. Normalization on write stores `""`
  for `normal`, so:
  - items created before priorities existed have identical JSON bytes on replay;
  - resetting an item from `high` back to `normal` returns it to the exact
    canonical shape of an item that was always `normal`.
- Any value outside `{"", "urgent", "high", "normal", "low"}` (after
  `strings.TrimSpace`) is refused with a structured input refusal naming the
  field (`"priority"` or `"plans[N].priority"`).
- **Not frozen on `FactoryApproval`.** Priority is a queue-scheduling attribute
  like `Rank`, `Needs`, and `NotAlongside` — never part of `factoryApprovalHash`
  or `FactoryApproval` — so it can be raised or lowered at any time without
  invalidating an approved plan or creating a revision.

### D2. Derived effective priority and transitive `needs` inheritance

To prevent priority inversion without mutating other items' stored priorities,
every item's **effective priority** is derived on demand from the current
journal snapshot:

- **Who donates priority:** every **owned, non-merged** item — i.e.,
  `factoryOwnsState(d.State) && !factoryNeedMerged(d)`.
  - **`draft` items do not donate.** An unapproved draft (which an agent with
    `createDraft` alone can create) must never secretly escalate an approved
    item to `urgent` before a person approves the draft.
  - **`stopped`, `closed`, `discarded`, and merged items do not donate.** As
    soon as a high-priority dependent stops or merges, its dependencies
    immediately return to their own priority.
  - Owned items waiting on a `person` decision (e.g. a question or stop card)
    still count as owned so their unmet dependencies remain ready by the time
    the person answers; stopping the dependent immediately releases the
    inheritance.
- **What edges transmit priority:** `Needs` only, transitively.
  - `NotAlongside` does **not** transmit priority (it is mutual exclusion, not
    a prerequisite).
  - Because `factoryCheckEdges` restricts `Needs` to items in the **same
    repository**, any `InheritedFrom` item ID is guaranteed to belong to the
    same project and repository — it can never leak an item across project or
    repository authorization boundaries.
- **Formula:**
  - For a non-owned item (`draft`, `stopped`, `closed`, `discarded`, merged):
    `effectivePriority = own(item)`, `inheritedFrom = ""`.
  - For an owned item $x$:
    $$\text{effective}(x) = \min\Big(\text{own}(x),\ \min_{d \in \text{OwnedLiveDependents}(x)} \text{effective}(d)\Big)$$
    (comparing weights `0 < 1 < 2 < 3`, with a visited-set guard against cycles
    in hand-edited journals).
- **Root-donor attribution (`InheritedFrom`):**
  - When `effective(x) < own(x)`, `InheritedFrom` names the **root donor** $r$
    (an owned live transitive dependent whose *own* priority equals
    `effective(x)`), not an intermediate `normal` link in the chain. If C
    (`urgent`) needs B (`normal`) which needs A (`normal`), both B and A report
    `effectivePriority: "urgent", inheritedFrom: C`.
  - When multiple root donors tie at the same highest tier, break ties
    deterministically by `factoryRankLess` (earliest in queue order).
  - When `effective(x) == own(x)`, `InheritedFrom` is `""` even if a dependent
    shares the same tier (the item is already there on its own merits).

### D3. Scheduling and lane allocation (building on PR #356)

The scheduler (`web/bridge/factory_controller.go`) and lane gate
(`web/bridge/factory_lanes.go`, PR #356) share **one** comparator, computed
from a single `eff := factoryEffectivePriorities(items)` pass:

```go
func factoryLaneBefore(a, b FactoryItem, eff map[string]factoryEffectivePriority) bool {
	if pa, pb := eff[a.ID].weight(), eff[b.ID].weight(); pa != pb {
		return pa < pb // urgent(0) < high(1) < normal(2) < low(3)
	}
	if sa, sb := factoryLaneStarted(a), factoryLaneStarted(b); sa != sb {
		return sa // started before fresh within the same effective tier
	}
	return factoryRankLess(a, b) // Rank, then ApprovedAt, then ID
}
```

Key consequences:

1. **Priority tier beats started-vs-fresh.** When a lane frees, a `high` or
   `urgent` fresh queued item (whose `needs` are met and whose `not_alongside`
   partners hold no lane) takes the lane ahead of a `normal` or `low`
   already-started item waiting to resume review or CI repair.
2. **Started still beats fresh within each tier.** Inside `normal` (or inside
   `low`), already-started items finish before fresh ones start — preventing
   WIP sprawl and keeping 100% of PR #356's starvation protection intact.
3. **Never preempt a live worker.** An item already holding a lane
   (`factoryHoldsLane(i)`) finishes its current step undisturbed.
4. **Unified `factoryScheduleOrder` and `factoryLaneWaitersAhead`.**
   - `factoryScheduleOrder` switches from `len(i.Effects) > 0` to PR #356's
     `factoryLaneStarted(i)` and sorts by `factoryLaneBefore(a, b, eff)`, so
     the tick's visit order and the lane gate's waiter comparison can never
     disagree.
   - `factoryLaneWaitersAhead(self, items)` computes `eff` from `items` and
     compares `factoryLaneBefore(other, self, eff)`. A lower-priority started
     item's remembered `laneWant` does **not** hold a free lane back from a
     higher-priority queued item; a higher-priority started item's `laneWant`
     **does** hold a free lane back from lower- or same-priority queued work
     until its next poll claims it.
5. **Unmet-need waiter guard (closing a PR #356 + `set_edges` interaction).**
   If a fresh queued item recorded a `laneWant` and later gains an unmet `need`
   via `set_edges`, `factoryLaneWaitersAhead` checks `factoryNeedsMet(view,
   other)` for `other.State == "queued"` so a need-blocked item can never hold
   a lane back while its want TTL expires.
6. **Queue display order (`FactoryController.Queue()`).** Owned items are
   sorted by `(effectivePriority, factoryRankLess)` — tier first, then manual
   rank within each tier — matching the order items are shown and dragged in
   the Queue view.

### D4. Interaction with fractional-index `Rank`

`Rank` remains a fractional-index string over `factoryRankDigits` (`0-9a-z`),
ordering items **within** each effective priority tier:

1. **Globally unique rank generation.** When assigning a new rank
   (`factoryRankBetweenUnique(lo, hi, items)`), if the generated candidate
   string is already held by any item in `items`, bisect `(lo, candidate)`
   until unused. Because `factoryRankDigits` is dense, this terminates in a few
   steps and guarantees that even when an item dynamically enters another tier
   via priority inheritance, its `Rank` cannot collide with an existing item in
   that tier. (For legacy/hand-edited journals where two items might already
   share a rank string, `factoryApplyRank` falls back to scanning outward to
   the nearest distinct rank rather than passing `lo >= hi` to
   `factoryRankBetween`.)
2. **Approval (`approve`).** When `i.Rank == ""`, approval assigns
   `factoryRankBetweenUnique(factoryLastRankInTier(items, effTier), "", items)`,
   placing the newly approved item at the **bottom of its own priority tier**
   (rather than the bottom of `low`).
3. **Explicit priority change (`set_priority`).**
   - Changing an owned/ranked item to a **different** tier updates `i.Priority`
     and sets `i.Rank` to the **bottom of the target tier**
     (`factoryRankBetweenUnique(factoryLastRankInTier(items, target), "", items)`),
     so an old rank string from another tier never causes an accidental jump to
     the top of the new tier.
   - Setting an item to its **existing** own tier is an idempotent no-op on
     `i.Rank` (so bulk-setting a submission when some items are already at that
     tier preserves their order).
   - On a `draft` (`i.Rank == ""`), `set_priority` updates `i.Priority` and
     `i.Draft.Priority` and leaves `i.Rank == ""` until approval.
   - If the item has a higher inherited floor (e.g. own `normal` → `low` while
     an `urgent` dependent still needs it), `set_priority` **succeeds** — it
     records the item's own priority — and the response reports both `priority`
     and `effectivePriority` + `inheritedFrom`.
4. **Relative move (`rank` with `before` / `after`).**
   - `factoryQueueOrder(items, self)` orders non-discarded items by
     `(effectivePriority, factoryRankLess)`.
   - Naming a neighbour `before` or `after` determines `targetTier =
     eff[neighbour.ID].tier`:
     - **Same tier:** `i.Priority` stays unchanged (or keeps its own tier);
       `i.Rank` is computed strictly between the adjacent ranked items **within
       `targetTier`** (never using a rank from an adjacent tier, where strings
       are independent!).
     - **Different tier (cross-tier drag):**
       - First check `i`'s inherited floor (highest effective priority of `i`'s
         owned live dependents). If `targetTier` is **lower** than `i`'s
         inherited floor, **refuse with `ErrFactoryConflict`** naming the root
         donor:
         `"item <id> inherits <tier> priority from <donorId> (<title>); lower <donorId>'s priority or drop its need first"`.
       - Otherwise, update `i.Priority` to `targetTier` (storing `""` for
         `normal`), compute `i.Rank` within `targetTier` beside `neighbour`,
         and append a `priority_changed` history event if the tier changed.
   - Naming **neither `before` nor `after`** moves the item to the **bottom of
     its current effective tier** (never silently demoting an `urgent` or
     `normal` item to `low`). When all items are `normal`, this is identical to
     today's behaviour.

### D5. Lifecycle, commands, and HTTP routes

1. **Single-item command: `set_priority` on `POST /api/factory/items/{id}/commands`.**
   - Uses `FactoryCommand.Queue.Priority` (`"urgent" | "high" | "normal" | "low"`),
     with standard `RequestID`, `ExpectedVersion`, and optional `Reason` (at
     most 500 characters, matching `discard`).
   - Admitted on: `draft`, `queued`, `implementing`, `checking`, `repairing`,
     `reviewing`, `ready`.
   - Refused (`ErrFactoryConflict`) on terminal/ending states: `stopping`,
     `stopped`, `closed`, `discarded`.
   - Appends a `FactoryEvent` (`Kind: "priority_changed"`, `Message: "<old> ->
     <new>"` plus `": <reason>"` if provided, with `Provenance` when called via
     MCP/Marshal) whenever own priority actually changed.
2. **Batch route: `POST /api/factory/priority`.**
   - Mirrors `POST /api/factory/discard` (`web/bridge/factory_discard.go`) so
     both Studio ("Set priority" on a submission / selection) and MCP
     (`factory_set_priority`) can update 1–32 items atomically in one call.
   - Request (`contract.FactorySetPriorityRequest`):
     - `requestId` (required)
     - `priority` (required: `urgent | high | normal | low`)
     - `reason` (optional, max 500 chars)
     - `items`: `[{id, expectedVersion}]` (1..32 items; duplicates refused)
   - **All-or-nothing pre-check** under the store lock: every item exists,
     matches `expectedVersion`, and is in an admissible state (and on MCP,
     every item's project & repository is authorized under the policy lock)
     before the first record is appended.
   - **Preserves relative order:** items in the batch are applied in their
     current queue order (`(effectivePriority, factoryRankLess)`), so moving a
     5-plan submission from `normal` to `high` keeps plans 1–5 in order `1..5`
     at the bottom of `high`.
   - Each item's append uses a derived request ID (`<scopedRequestId>:<itemId>`)
     so a retried batch replays cleanly after a partial failure or crash.
   - Response (`contract.FactorySetPriorityResult`): `{items: [FactoryItem]}` in
     request order.
3. **Authoring (create, replace, submit).**
   - `FactoryCreate` gains optional `Priority string` (`json:"priority,omitempty"`).
   - `Create` / `CreateAuthorized` validates and copies `resolved.Priority` onto
     `i.Priority` (and `i.Draft.Priority`).
   - `ReplaceDraft` validates and updates both `i.Draft.Priority` and
     `i.Priority`. On MCP `factory_update_draft`, omitting `priority` (`nil`
     pointer) preserves the draft's current priority; passing `"normal"` resets
     it.
   - `factory_submit_plans` gains optional submission-level `priority` AND
     optional per-plan `priority` override (mirroring authoring 6's
     submission-level `spec`). Each plan without its own `priority` inherits the
     submission's; `dryRun: true` reports each plan's resolved `priority` on
     `FactoryDryRunItem`.

### D6. Wire contract and journal compatibility (`web/bridge/contract/`)

All new fields are appended at the end of their structs with `omitempty`,
preserving field order for journal replay (`factory_replay_test.go`,
`factory_tags_test.go`):

| Type | Added fields | Notes |
|---|---|---|
| `FactoryCreate` | `Priority string \`json:"priority,omitempty"\`` | Optional; `""` means `normal`. |
| `FactoryItem` | `Priority string \`json:"priority,omitempty"\`` | Journalled; `""` means `normal`. Survives PR #342 compaction snapshots unchanged. |
| `FactoryQueueCommand` | `Priority string \`json:"priority,omitempty"\`` | Used by `set_priority` command. |
| `FactoryQueueEntry` | `Priority string \`json:"priority,omitempty"\``<br>`EffectivePriority string \`json:"effectivePriority,omitempty"\``<br>`InheritedFrom string \`json:"inheritedFrom,omitempty"\`` | Derived on read; `Priority` & `EffectivePriority` carry canonical tier (`urgent \| high \| normal \| low`). |
| `FactoryItemStatus` | `Priority string \`json:"priority,omitempty"\``<br>`EffectivePriority string \`json:"effectivePriority,omitempty"\``<br>`InheritedFrom string \`json:"inheritedFrom,omitempty"\`` | Derived on read in `web/bridge/factory_status.go` from the same helper `Queue()` calls. |
| `FactoryDryRunItem` | `Priority string \`json:"priority,omitempty"\`` | Resolved tier a dry run would store. |
| `FactorySetPriorityItem` / `Request` / `Result` | New contract types matching `FactoryDiscard*` | Used by `POST /api/factory/priority`. |

Regenerate `app/lib/src/client/contract.g.dart` via
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

### D7. MCP surface, parity, and tool-list budget (PR #311)

1. **One new tool: `factory_set_priority`.**
   - **Capability:** `editDraft` — the exact capability `factory_rank` and
     `factory_set_edges` already require. External planners with `editDraft` and
     Marshal sessions with `editDraft` both get it automatically; no new grant
     checkbox is needed.
   - **Arguments:**
     - `projectId` (required)
     - `requestId` (required)
     - `priority` (required; enum `["urgent", "high", "normal", "low"]`)
     - `reason` (optional; max 500 chars)
     - `items` (required; array of `{itemId, expectedVersion}`, 1–32 items)
   - **Response:** `{projectId, priority, items: [{itemId, title, state, stage,
     version, rank, priority, effectivePriority, inheritedFrom?, link}]}` —
     immediately shows whether an item's effective priority is still elevated
     by a dependent.
   - **Scope & auth:** every item must belong to `projectId` (foreign IDs
     answer `not_found`, never revealing existence) and every item's repository
     is authorized for `editDraft` under one policy lock, matching
     `factory_discard`.
   - **Built-in Marshal sessions:** follow the same `withAuthorizedToolMutation`
     path as `factory_rank` and `factory_set_edges`.
2. **Authoring tools gain optional `priority`:**
   - `factory_create_draft`: optional `priority` enum (`urgent | high | normal | low`).
   - `factory_update_draft`: optional `priority` enum (omitted = keep current).
   - `factory_submit_plans`: optional top-level `priority` (submission default)
     and optional per-plan `priority` override.
3. **Existing read & queue responses gain priority fields (zero new read tools):**
   - `factory_queue`: each item adds `priority`, `effectivePriority`, and
     (when inherited) `inheritedFrom`.
   - `factory_status`: automatically carries `priority`, `effectivePriority`,
     and `inheritedFrom` from `contract.FactoryItemStatus`.
   - `factory_list` and `factory_get`: carry `priority`, `effectivePriority`,
     and `inheritedFrom` (effective fields computed from the live store view).
   - `factory_rank` and `factory_set_edges` stored views
     (`factoryToolQueueStoredView`): include `priority`, `effectivePriority`,
     and `inheritedFrom` (since cross-tier `rank` can change `priority`, and
     `set_edges` can change `effectivePriority`!).
4. **Parity & tool-list budget (`factory-manager` Plan 4):**
   - `factoryCommandSurfaces["set_priority"] = factorySurface{Tool: factoryToolSetPriority}`
     satisfies `TestEveryCommandKindHasASurface` and `TestSurfaceToolsExist`.
   - `factoryToolsFor` gates `factory_set_priority` on `editDraft`.
   - `set_priority` is a queue-organization command like `rank` and `set_edges`,
     not a stop-card recovery control, so it stays outside `FactoryItemStatus.Actions`
     and `factory_act`.
   - **Token budget (`TestManagerToolListSize`):** `factory_set_priority` uses a
     one-sentence description and compact schema (~130 tokens), plus the shared
     4-value enum on the three authoring tools (~60 tokens) — ~190 tokens total
     (<5% of the manager tool list, comfortably inside the 10% cap).
5. **Catch-up (`factory-manager` Plan 7 `factory_changes`):**
   - Because `set_priority` journals a `priority_changed` event,
     `factory_changes` includes priority changes automatically.

### D8. Studio UI (Ember design system & post-`floor-attention` Floor)

All UI work obeys [`docs/studio-flutter/design-system.md`](../studio-flutter/design-system.md)
and targets the Floor after `floor-attention` Plans 3–5 (PR #298) and
`factory-legibility` Plans 3 & 5 (PR #250):

1. **Visual language — words and icons, never status colours (§1.3, §1.4):**
   - `normal` (when not inherited) is **silent** on list rows and queue rows —
     no badge, keeping an unprioritized Floor calm.
   - Non-`normal` priorities use the kit's existing `Pill.icon` in standard
     neutral border/muted/fg styling (never `err`, `warn`, `ok`, or `active`):
     - `Urgent` — double-up / arrow-up glyph + word `"Urgent"`
     - `High` — chevron-up glyph + word `"High"`
     - `Low` — chevron-down glyph + word `"Low"`
   - **Inherited priority:** when `effectivePriority != priority`, the pill
     reads e.g. `"Urgent · inherited"` (or `"Urgent"` with a link/arrow glyph)
     and carries a tap-accessible `Tip` (floor-attention Plan 2):
     `"Urgent — inherited from <donor title>. Own priority: Normal."`
2. **Kit extension under design-system §10 (`RankedList`):**
   - Extend `RankedItem` (`app/lib/src/ui/kit/ranked_list.dart`) with two
     optional fields (default `null`, leaving `BacklogTab` and existing callers
     unchanged):
     - `group` (`String?`): when non-null and different from the preceding row's
       `group`, `RankedList` draws a quiet section header (`Label(group)`)
       between rows — while keeping **one** continuous drag-and-drop and arrow
       list so dragging or pressing `↑`/`↓` crosses tier boundaries seamlessly.
     - `trailing` (`Widget?`): placed between the title/reason column and the
       up/down arrows, for row-local controls such as the priority `Menu`.
   - Update `design-system.md`, `gallery.dart`, `ranked_list_test.dart`, and
     Linux gallery goldens together before any screen uses the extension (§10).
3. **Floor — Queue view (`FloorQueue`, `app/lib/src/ui/floor/floor_queue.dart`):**
   - Waiting rows appear in bridge-derived `(effectivePriority, rank)` order.
   - When every row is `normal`, `group` is omitted (identical to today). When
     any row is non-`normal`, each row sets `group` to its effective tier
     (`Urgent`, `High`, `Normal`, `Low`), omitting empty tiers.
   - Each row's `trailing` holds a compact priority `Menu` (`Urgent`, `High`,
     `Normal`, `Low`, each with a one-line explanation), letting a person move
     any item into an empty tier (e.g. first `Urgent` or first `Low` item) in
     two taps on desktop or phone without dragging.
   - Dragging a row across tiers calls the existing `QueueModel.move(id,
     before: ..., after: ...)`, which sends `rank`; the bridge updates priority
     and rank in one atomic command. If the drag tries to drop an item below
     its inherited floor, `QueueModel.moveFailure` renders the bridge's
     explanation in the existing `Box(tone: BoxTone.failing)` banner.
4. **Floor — List view (`FloorList`, post-`floor-attention` Plan 3):**
   - Every non-terminal row in *Waiting on*, *Programme*, and *Stage* groupings
     shows the quiet `Pill.icon` when `effectivePriority != normal`.
   - The *Queued* group lists items in `(effectivePriority, rank)` order.
   - Follows `floor-attention` D3: no mutation buttons directly on list rows;
     tapping opens the item modal.
5. **Item Modal / Pinned Panel (`floor-attention` Plan 4) and `WorkItemScreen`:**
   - Adds a **Priority** row beside Now / metadata:
     - Displays own priority and, when inherited, `"Effective: <tier> (for
       <tappable link to donor item>)"`.
     - For any non-terminal item, shows the priority `Menu` picker calling
       `QueueModel.setPriority` / `FactoryStore.setPriority`.
   - `activitySentence` (`factory-legibility` Plan 3) words `priority_changed`
     events cleanly: `"Priority set to urgent (was normal)"` (appending the
     reason when present).
6. **Authoring & approval sheets (`HandoffSheet`, `ApproveTogetherSheet`):**
   - `HandoffSheet` adds an optional **Priority** `Menu` (default `Normal`),
     included in `FactoryCreate.priority`.
   - `ApproveTogetherSheet` displays non-`normal` priorities on each draft row
     and adds a per-submission **Set priority** `Menu` that calls the batch
     `POST /api/factory/priority` route so a person can mark an entire
     programme `High` or `Low` before clicking **Approve all**.
7. **Narrow screens & touch (`floor-attention` D10):**
   - Every priority `Menu` anchor meets the 44px minimum target height below
     `Layout.narrow`.
   - Inherited-priority `Tip` opens on tap as well as hover.
   - All updated screens (including non-`normal` and inherited fixtures) pass
     `overflow_test.dart` at 390, 800, and 1440 wide and at text scale 2, plus
     `design_rules_test.dart`, `tooltips_test.dart`, `states_test.dart`,
     `contrast_test.dart`, and `boundary_test.dart`.

---

## Merge order and plan breakdown

This work merges **after** the currently running factory items that touch the
same files. It is split into four factory-ready plans in [`plans/`](plans/):

| Plan | Scope | Runs after (in-flight dependencies) |
|---|---|---|
| [1. Core model, inheritance, lane scheduler, commands and HTTP](plans/2026-12-12-factory-queue-priority-1-core-and-scheduler-plan.md) | Contract fields (`FactoryItem`, `FactoryCreate`, `FactoryQueueCommand`, `FactoryQueueEntry`, `FactoryItemStatus`, `FactoryDryRunItem`, `FactorySetPriority*`), regenerated `contract.g.dart`, `factoryEffectivePriorities`, unified `factoryLaneBefore` / `factoryScheduleOrder` / `factoryLaneWaitersAhead`, `set_priority` command, cross-tier `rank` & globally unique rank generation, `POST /api/factory/priority`, replay/compaction tests. | **PR #356** (`fix/factory-lane-priority`), B11 (`1cec5514`), Factory manager 4 (`4c743dd8`), Factory authoring 5 (`eee4f40c`), Factory journal size 2 (`18b0db82`) |
| [2. MCP surface, authoring, parity and tool-list budget](plans/2026-12-12-factory-queue-priority-2-mcp-and-parity-plan.md) | `factory_set_priority` tool, `priority` on `factory_create_draft` / `factory_update_draft` / `factory_submit_plans` (submission default + per-plan override + dry-run), enriched read/queue responses, `factoryCommandSurfaces` entry, `tools/list` filtering, `TestManagerToolListSize` check. | Plan 1, Factory authoring 6 (`7c730c81`) |
| [3. `RankedList` §10 kit extension and Studio models](plans/2026-12-12-factory-queue-priority-3-kit-and-models-plan.md) | Extend `RankedList` (§10: `design-system.md`, kit, gallery, Linux goldens), `BridgeClient.factorySetPriority`, `FactoryPriority`/`PriorityInfo`, `QueueModel.setPriority`/`setPriorityBatch`, `FactoryStore.setPriority`/`setPriorityBatch`, `activitySentence` for `priority_changed`, `FloorModel`/`FloorListModel`/`WorkItemModel`/`HandoffModel` projections. | Plan 1, Floor attention 3 (`da39e01b`), B15 (`4ec0cd3c`) |
| [4. Studio Floor, Modal, Work Item, Handoff and Approve-Together surfaces](plans/2026-12-12-factory-queue-priority-4-studio-surfaces-plan.md) | Shared `PriorityPill`/`PriorityPickerMenu`, `FloorQueue` tier headers & row priority `Menu`, `FloorList` quiet priority pills, Item modal / Pinned panel & `WorkItemScreen` priority control + inherited donor link, `HandoffSheet` & `ApproveTogetherSheet` priority pickers, fixtures & full Flutter enforcement suite. | Plan 3, Floor attention 5 (`69b48b13`), Factory authoring 7 (`be00501f`) |

---

## Non-goals

- **Preempting a running worker.** A live worker always finishes its current
  step; priority governs allocation of the next freed lane.
- **Project-level default priority or host-level project weights.** Priority is
  a per-item (or per-submission) scheduling choice; every item defaults to
  `normal`.
- **Priority on backlog entries.** Backlog entries (`backlog_store.go`) remain
  a per-project manually ranked list.
- **Automatic aging / anti-starvation escalation.** A `low` item runs when no
  higher-tier work wants a lane; if a person wants a `low` item sooner, they
  raise its priority or drag it up.
- **TUI (`marshal fleet`) surfaces.** May follow once the Studio surfaces are
  settled.

---

## Acceptance

- **Scheduler & lane rationing (Go):**
  - Higher-priority fresh queued item takes a freed lane ahead of a
    lower-priority started item with a standing `laneWant`; lower-priority
    live worker is not preempted.
  - Within a tier, started work still takes lanes ahead of fresh work, and rank
    orders within each group (all PR #356 tests stay green).
  - Transitive `needs` inheritance elevates dependencies (`C urgent → B normal
    → A normal` gives both B and A `effectivePriority: urgent`,
    `inheritedFrom: C`), ignores `draft` / `stopped` / `closed` / `merged`
    dependents, ignores `notAlongside`, and reverts immediately when C stops
    or drops its need.
  - Queued waiter that gains an unmet `need` stops holding a lane back.
- **Ranking & commands (Go):**
  - Cross-tier `rank` updates priority and places cleanly inside the target
    tier without rank collisions even across inherited items.
  - Dragging an item below its inherited priority floor is refused with
    `ErrFactoryConflict` naming the root donor.
  - `set_priority` on single item and batch (`POST /api/factory/priority`) is
    atomic, preserves relative order, replays on repeated `requestId`, refuses
    stale versions and terminal states, and writes `priority_changed` history.
  - Pre-priority journal fixtures replay byte-for-byte unchanged, and
    `Priority` survives format-2 journal compaction.
- **MCP & parity (Go):**
  - `factory_set_priority` enforces `editDraft`, project/repo scoping,
    all-or-nothing batch checks, and replays; `factory_create_draft`,
    `factory_update_draft`, and `factory_submit_plans` (including submission
    default, per-plan override, and dry run) validate and persist priority.
  - `TestWebIsStdlibOnly`, `TestEveryCommandKindHasASurface`,
    `TestSurfaceToolsExist`, and `TestManagerToolListSize` all pass.
- **Studio (Flutter):**
  - `TestDartContractIsCurrent` passes.
  - `RankedList` gallery goldens updated on Linux.
  - `flutter test` enforcement suite (`design_rules_test`, `tooltips_test`,
    `states_test`, `overflow_test` at 390/800/1440 & text scale 2,
    `contrast_test`, `boundary_test`, `gallery_test`) passes.

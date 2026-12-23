# Factory hold H1: the lock — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), D1 to D9, D12, D15 to D17, D19, D21
**Factory key** `factory-hold-1-lock`
**Needs** `factory-pause-close` (e4cd0301): it changes command admission, need states and the action
lists this plan edits.
**Authored against** `main` at `f5dd05e20` and the branch of `factory-pause-close` at its task 7.
Line numbers are from `main`. Re-find each anchor on your base.
**Executed as** one commit per task, `factory-hold-1: task N — <title>`.
**Skill:** `marshal-writing-plans`

## Goal

An item can be held by a named owner. While it is, the factory starts nothing on it, and only its owner
can change it.

## Non-goals

Handing work back, end times and reminders (H2), and all Studio code (H3).

## Assumptions (verified at the base)

- `factoryRevisionWorkPaused(i FactoryItem) bool` (`web/bridge/factory_revision_delivery.go:373`) is
  the existing "do not dispatch" predicate. It is read in `factory_controller.go` at 6832
  (`observeFor`'s neighbour) and 7188 (`scheduleItem`), and in `factory_queue_context.go` at two places
  that decide whether an item wants or takes a lane.
- `scheduleItem` returns first when `factoryEffectInFlight(i)`, so a running step always settles.
- Every item command reaches `FactoryController.command(ctx, itemID, cmd, p *factoryPrincipal)`
  (`factory_controller.go:9312`), except the revision and completion commands, which end in
  `factoryApplyCommandFrom`. `command` handles `stop_worker`, `move`, `answer`, `reconcile`, `recover`,
  `retry` and `accept` before the apply.
- `factoryPrincipal.Actor` (`Kind`, `Name`) is who asked. `p == nil` is the factory itself or a probe.
  `factoryAdmittedActions` probes with a nil principal.
- `contract.Actor` kinds are `owner`, `person`, `unidentified`, `client` and `agent`.
- `factoryNeedStateOf` (`factory_queue.go`) and the paused need's wait added by `factory-pause-close`
  (`factoryPausedNeed`) decide what a dependent waits on.
- History events with a principal are built with `p.event(kind, message, effectID, now)`.

## Contracts

```go
// web/bridge/contract/factory_hold.go — the whole file
package contract

import "time"

// FactoryHoldState is where a hold stands.
type FactoryHoldState string

const (
	// FactoryHoldTaking is a hold recorded while a step still runs. Nothing new
	// starts, and the owner must not push yet.
	FactoryHoldTaking FactoryHoldState = "taking"
	// FactoryHoldInForce is a hold whose workers are parked.
	FactoryHoldInForce FactoryHoldState = "in_force"
)

// FactoryHold says that one person or agent has this item. While it stands the
// factory starts nothing on the item, and only its owner may change it.
type FactoryHold struct {
	ID    string           `json:"id"`
	State FactoryHoldState `json:"state"`
	Owner Actor            `json:"owner"`
	// For is the person an agent's hold acts for, when that is known.
	For    string    `json:"for,omitempty"`
	Reason string    `json:"reason"`
	Since  time.Time `json:"since"`
	// Until is when the owner is asked about it. Nil asks nothing.
	Until *time.Time `json:"until,omitempty"`
	// Head is the branch's commit when the hold was taken. Empty before the item
	// has a branch.
	Head string `json:"head,omitempty"`
	// PushedAt is when the branch was last seen to move under this hold.
	PushedAt *time.Time `json:"pushedAt,omitempty"`
	// AskedAt is when the owner was asked about an end time that passed.
	AskedAt *time.Time `json:"askedAt,omitempty"`
}

// FactoryReleaseMode is what the owner says when handing an item back.
type FactoryReleaseMode string

const (
	// FactoryReleaseContinue has the factory carry on from the branch.
	FactoryReleaseContinue FactoryReleaseMode = "continue"
	// FactoryReleaseFinished has the factory check and review finished work.
	FactoryReleaseFinished FactoryReleaseMode = "finished"
)

// FactoryHoldCommand is the argument of the hold commands.
type FactoryHoldCommand struct {
	// HoldID names the hold the caller read. Release, extend and take over
	// require it, so a hold that changed hands is never changed by mistake.
	HoldID string             `json:"holdId,omitempty"`
	Until  *time.Time         `json:"until,omitempty"`
	For    string             `json:"for,omitempty"`
	Mode   FactoryReleaseMode `json:"mode,omitempty"`
	// StopStep ends the running step now instead of waiting for it.
	StopStep bool `json:"stopStep,omitempty"`
}
```

Also, in `contract/factory.go`: `Hold *FactoryHold` with `json:"hold,omitempty"` on `FactoryItem` and on
the item summary, and `Hold *FactoryHoldCommand` with `json:"hold,omitempty"` on `FactoryCommand`. In
`contract/factory_status.go`: `FactoryWaitingHeld = "held"`.

```go
// web/bridge/factory_hold.go (new)
func factoryHeld(i FactoryItem) bool                        // a hold in either state
func factoryWorkPaused(i FactoryItem) bool                  // factoryRevisionWorkPaused(i) || factoryHeld(i)
func factoryHoldOwnedBy(h contract.FactoryHold, a Actor) bool
func factoryHoldAdmits(i FactoryItem, cmd FactoryCommand, p *factoryPrincipal) error
```

## Task 1: the record and its commands

**Files:** `contract/factory_hold.go`, `contract/factory.go`, `contract/factory_status.go`,
`contract/factory_tags_test.go`, `factory_hold.go`, `factory_controller.go`, `factory_store.go`, the item
summary, the generated Dart, and `factory_hold_test.go` (new).

**Steps:**
1. Add the types. Validate a stored hold in `factory_store.go` beside the item's other fields: it needs an
   id, a known state, an owner kind and a reason.
2. In `factoryApplyCommandFrom`, add:
   - `hold`: refuse on `closed` and `discarded`, on an item already held, on a blank reason, and on an end
     time in the past. Record the owner from `p.Actor` and the head from the last pull request, or else
     the last round. The state is `taking` when `factoryEffectInFlight(i)` or a worker is not parked, and
     otherwise `in_force`. Append `held`.
   - `take_over`: needs the current hold's id and a reason. Replace the owner, keep `Head` and `Since`, and
     append `hold_taken_over` naming both owners.
   - `extend_hold`: the owner only. Set `Until` and clear `AskedAt`.
3. A hold by a `client` or `agent` needs an `Until` at most 24 hours ahead. When it names none, use 24 hours.
4. The item's `State`, decision, rounds and workers do not change. A hold is beside the state, not a state.

**Tests:** `TestHoldRecordsOwnerReasonAndHead`, `TestHoldRefusedWhenHeld`, `TestHoldNeedsReason`,
`TestAgentHoldGetsAnEndTime`, `TestTakeOverNamesBoth`, `TestTakeOverStaleHoldRefused`,
`TestHoldReplaysFromJournal`.

## Task 2: the factory keeps off

**Files:** `factory_hold.go`, `factory_controller.go`, `factory_queue_context.go`, `factory_recovery.go`,
`factory_completion_batch.go`, `factory_workers.go` or the file that answers workers' questions, and tests.

**Steps:**
1. Replace every call of `factoryRevisionWorkPaused` that decides whether to dispatch or take a lane with
   `factoryWorkPaused`. Leave the callers that ask about a revision's own pause.
2. `taking` becomes `in_force` in the scheduler pass, once no effect is in flight. Park each unparked worker
   first, through the path a stop uses to park (`factoryNext(&next, "park", …)` in `scheduleItem`'s stopping
   block), but leave the item's state alone. Append `hold_in_force`.
3. `StopStep` on `hold` cancels the running turn as a stop does. An effect it leaves uncertain stays
   recorded, raises no decision while the item is held, and is settled on release (H2).
4. These passes skip a held item: recovery's automatic retries, restack and update from the target, set_ready
   and set_draft, the automatic answer to a worker's question, stall retries, and a merge batch carried
   forward by itself. Find them with
   `grep -n "for _, item := range\|for _, i := range" web/bridge/factory_*.go`, and list in the pull request
   each pass you checked and what it does with a held item.
5. Observation goes on: pull request, checks, merges and closes are still read and recorded. A head that
   moves forward is recorded as `PushedAt` with a `hold_pushed` event, and is **not** adopted. Guard the
   `factoryPRHeadAdvanced` branch and the ownership-conflict check in `deriveFactoryEffect`
   (`factory_controller.go`, around 1965) so that a held item raises no `conflict`.
6. A merge or close on the forge closes the item as usual, and removes the hold.

**Tests:** `TestHeldQueuedItemNeverStarts` (needs met, over several passes and a store reopen),
`TestHoldWaitsForRunningStep`, `TestHoldStopStepParks`, `TestHeldItemPushIsRecordedNotAdopted`,
`TestHeldItemRaisesNoDecision`, `TestHeldItemMergedOnForgeCloses`, `TestHeldReadyItemStaysPut`.

## Task 3: who may act

**Files:** `factory_hold.go`, `factory_controller.go`, `factory_actions.go`, `factory_status.go`,
`mcp_factory_tools.go`, `factory_surfaces.go`, `audit_fragments.go`, and tests.

**Steps:**
1. Call `factoryHoldAdmits` at the top of `FactoryController.command`, before any special case, and at the
   top of `factoryApplyCommandFrom`, so that no path misses it. Both are needed: `command` acts on workers
   before it applies anything.
2. It answers nil for an item that is not held, and for `set_priority`, `rank`, `take_over`, and links and
   comments. Otherwise:
   - with no principal, it refuses. The factory's own writes go through `internalUpdate`, not here;
   - for an owner's `retry`, `recover`, `approve`, `accept` or `soft_start`: "Release the hold first: this would
     start the factory on the item";
   - for the owner's other commands: allowed;
   - for anyone else: `ErrFactoryConflict` with "<owner> holds this item: <reason>. Take it over to act on it."
3. `factoryHoldOwnedBy` compares kind and name. An `unidentified` or nameless owner matches **nobody**, so
   everyone is asked to take over or confirm. The machine's `owner` kind matches itself.
4. `factoryAdmittedActions` probes with no principal, so it reports what others may do: `take_over`,
   `set_priority` and reading. Add `ownerActions []string` to the status for a held item, probed as the owner.
5. The status of a held item is `waitingOn: "held"`, and never "person".
6. Add `hold`, `extend_hold`, `release_hold` and `take_over` to `factoryRunControls` and `factoryActionKinds`,
   to the MCP `factory_act` arguments, and to the audit fragments ("held", "extended the hold on", "released",
   "took over"). `release_hold` answers "not available yet" until H2. An MCP `take_over` of a **person's** hold
   always needs a user-direction receipt, even under standing authority.
7. A caller who takes over a hold needs the same capability as the `operate` commands.

**Tests:** one table test of every kind in `factoryActionKinds` against owner, other person, agent, nameless
and nil; `TestHeldRefusalNamesOwner`; `TestNamelessOwnerMatchesNobody`; `TestHeldWaitingOn`;
`TestMCPTakeOverFromPersonNeedsReceipt`; `TestStopWorkerRefusedWhenHeldByAnother`.

## Task 4: dependents

**Files:** `factory_queue.go`, `factory_status.go`, `factory_stack.go`, and tests.

**Steps:** a need on a held item waits, whatever the item's state, unless its pull request has merged. A held
`ready` item does not satisfy a need: its branch may still move. Fill the status's waiting items, with the
reason "Waiting for <title>, held by <owner>".

**Tests:** `TestNeedOnHeldItemWaits`, `TestHeldReadyItemDoesNotSatisfyNeed`,
`TestHeldStoppedNeedDoesNotFail`.

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
```

## Review focus

- No path starts work on a held item, including after a daemon restart.
- No command changes a held item for anyone but its owner, including commands handled before the apply.
- A journal written before this change replays unchanged.

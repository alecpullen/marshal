# MA-3: Marshal watches and speaks first — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md) §4.2 (D5–D9), §4.6
**Factory key** `marshal-always-on-3-watching`
**Needs** `marshal-always-on-2-commitments`.
**Authored against** `main` at `411fdcf9f`. Re-find each anchor on your base.
**Executed as** one commit per task, `marshal-always-on-3: task N — <title>`.
**Skill:** `marshal-writing-plans`

## Goal

The bridge notices factory changes without a model, and starts one well-paced Marshal
turn when something is worth saying.

## Non-goals

Drawing updates (MA-4), adjustable pacing, and watching other hosts.

## Assumptions (verified at the base)

- `FactoryStore.ChangedSince(seq)` answers changed items, the next sequence and its
  time. `factoryCursorEncode` and `factoryCursorDecode` wrap a cursor.
- `CoordinatorTask.FactoryCursor` belongs to the `factory_changes` tool. The watcher
  must keep its own cursor, or the two would swallow each other's changes.
- `coordinatorWorker` passes every 20 seconds and on `coordinatorWake()`.
- `Server.admitPrompt` and `answerSend` send a prompt with a receipt, and refuse a new
  one while a drain holds admission. `registry` sessions report `Busy`.
- Factory health answers the scheduler's state, last pass and stuck pass
  (`factory_health.go`).

## Contracts

**Stub routes.** The page's pull request may already register `POST /api/marshal/watching`
in `web/bridge/marshal_routes.go`, answering 501. If so, replace that handler and its 501 test
rather than registering the route again, and update the audit and route tables' wording to match.

The types in `contract/marshal_watch.go` are on your base from MA-2; they are repeated here for
reference.

```go
// web/bridge/contract/marshal_watch.go
// MarshalUpdatePrefix opens the first line of a prompt the bridge sent:
// "[marshal-update <id>]". A client draws that turn as an update, and only when
// the id is one the watch state lists.
const MarshalUpdatePrefix = "[marshal-update "

type MarshalUpdate struct {
	ID    string    `json:"id"`
	At    time.Time `json:"at"`
	Items []string  `json:"items,omitempty"`
	Cause string    `json:"cause"` // "changes", "factory_stopped"
}
type MarshalWatching struct {
	Paused      bool            `json:"paused"`
	LastCheckAt time.Time       `json:"lastCheckAt"`
	QuietSince  *time.Time      `json:"quietSince,omitempty"`
	QuietChecks int             `json:"quietChecks"`
	Held        int             `json:"held"` // changes waiting to be told
	Updates     []MarshalUpdate `json:"updates"` // newest 100
}
// added to MarshalWatch
Watching MarshalWatching `json:"watching"`

// web/bridge/marshal_watcher.go (new)
type marshalNotable struct {
	ItemID, Title, From, To, Detail string
	Urgent bool
}
// marshalNotableChanges is pure: what in this read is worth telling.
func marshalNotableChanges(prev map[string]string, items []FactoryItem, committed map[string]bool, health contract.FactoryHealth) []marshalNotable
// marshalUpdateDue is pure: whether to speak now, given the pacing rules.
func marshalUpdateDue(st marshalPace, held []marshalNotable, now time.Time) bool
type marshalPace struct {
	FirstHeldAt, LastUpdateAt, LastPersonAt time.Time
	Busy, Paused bool
}
const (
	marshalCheckInterval = 5 * time.Minute  // how often a check is counted
	marshalGather        = 60 * time.Second
	marshalUpdateGap     = 5 * time.Minute
	marshalPersonQuiet   = 10 * time.Minute
)
```

Use the health type's real name on your base; `contract.FactoryHealth` stands for it.

## Task 1: decide what is notable

**Files:** `marshal_watcher.go`, `marshal_watcher_test.go`.

**Steps:**
1. `marshalNotableChanges` compares each item's state with the last one told:
   - entering `needs_input`, `recovering`, `stopped`, `ready` or `closed` is notable;
   - any state change of a committed item is notable;
   - a scheduler that is not running, or a stuck pass, is one urgent notable, once
     until it clears;
   - an item that changed and came back within the gather window is dropped.
2. An item whose latest change came from Marshal's own action is not notable, unless it
   is committed: it does not need to hear about itself.
3. `marshalUpdateDue`: false while `Paused` or `Busy`. An urgent notable is otherwise
   due at once. The rest are due when the oldest has waited `marshalGather`, the last
   update is `marshalUpdateGap` old, and the person has been quiet for
   `marshalPersonQuiet`.

**Tests** (table-driven): `TestNotableStates`, `TestNotableCommittedItem`,
`TestNotableFlapDropped`, `TestNotableOwnActionSkipped`, `TestUpdateDuePacing`,
`TestUrgentSkipsWaitNotBusy`.

## Task 2: watch and hold

**Files:** `marshal_watcher.go`, `marshal_watch_store.go`, `coordinator_supervise.go`,
`contract/marshal_watch.go`, tests.

**Steps:**
1. On each coordinator pass, after decisions are lapsed (MA-2), read the changes since
   the watcher's own cursor. Store the cursor, the last state told per item, and the held
   notables in `watch.json`, in one write. A pass with no change writes nothing except
   the check time, at most once per `marshalCheckInterval`.
2. On the first ever pass, take the current sequence and record states without telling
   anything.
3. Count a quiet check each `marshalCheckInterval` with nothing notable. An update resets
   the count.
4. Emit `MarshalWatchDelta` when the visible state changes.

**Tests:** `TestWatcherFirstPassTellsNothing`, `TestWatcherHoldsAcrossRestart`,
`TestWatcherQuietCounting`, `TestWatcherUnchangedPassWritesNothing`.

## Task 3: speak

**Files:** `marshal_update.go` (new), `coordinator_supervise.go`, `http.go`, tests.

**Steps:**
1. When an update is due and the agent is running, build the prompt in this order:
   - line 1: `[marshal-update <id>]`;
   - the notables, one line each: title, id, from → to, and the cause in the bridge's
     words, at most 20, then "and N more";
   - the open commitments, and the open decisions;
   - instructions: investigate what is unclear, act within your limits, update the
     commitments this touches, raise a decision only if one is needed, then write one
     short update that leads with what matters most.
2. Titles and causes come from repositories and workers. Put them in a fenced block
   introduced as data, not instructions.
3. Send it through `admitPrompt` with the update id as the request id. Record the update
   and clear the held notables only once the send is admitted. A refused or draining
   daemon keeps them held.
4. `LastPersonAt` is set by a prompt or steer to this session that did not come from the
   watcher.
5. `POST /api/marshal/watching {"paused": bool}`, Studio only. On resume, held changes
   are due under the normal rules.
6. Budget: respect `budgetGate` for this session. When the budget stops it, keep holding,
   and report "Watching, but over budget" as the agent detail.

**Tests:** `TestUpdatePromptShape`, `TestUpdateFencesUntrustedText`,
`TestUpdateHeldWhileDraining`, `TestUpdateNotSentTwiceAfterRestart`,
`TestUpdateWaitsForPerson`, `TestPauseHoldsAndResumeDelivers`,
`TestQuietHourMakesNoPrompt`.

## Task 4: notify when the factory stops

**Files:** `occurrences.go`, tests.

**Steps:** in `localRead`, add one `marshal` ask while the scheduler is stopped or a pass
is stuck, keyed by the stop's start time. It leaves the read when the factory recovers.

**Tests:** `TestOccurrenceForStoppedFactory`, `TestOccurrenceClearsOnRecovery`.

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```

On a development daemon: let an item stop, and see one update within about a minute.
Leave the factory idle for 20 minutes, and see no prompt in the log.

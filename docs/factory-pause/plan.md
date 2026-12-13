# Plan: pausing the factory

Spec: [`docs/factory-pause/design.md`](design.md) (approved).
Authored against base commit `9a77f23d2`.

## Goal

A person can halt a host's factory: `POST /api/factory/pause` and
`POST /api/factory/resume`, MCP `factory_act`'s `pause`/`resume`, and a control
on the Studio's floor. While paused, no new step is prepared into dispatch, work
already in flight settles normally, every held item says so, health says
`paused`, and only a person resumes it — including across a daemon restart.

## Non-goals

- no aborting an in-flight turn;
- no blocking intake, cron fires or coordinator spawns (work still arrives and
  queues);
- no per-project or per-agent pause;
- no auto-resume on restart, and no timed pause;
- no drain that pauses, and no pause that drains;
- no pausing of non-factory work (hand-started agents, Studio sessions);
- no relaxation of `PutHostSettings`' `Lanes < 1` refusal.

## Assumptions

- The pause lives in `FactoryHostSettings` beside the journal, so it is durable
  by construction: the store already writes that file atomically and renames it
  into place (`factory_store.go:1256`).
- `omitempty` on the four new fields keeps a pre-feature settings file
  byte-identical, so an older daemon and a newer one read the same record.
- **The controller keeps a read-through memory mirror of the pause.** The
  admission gate must not read the settings file while it holds the controller's
  mutex, and `Health()` documents that it reads memory only
  (`factory_health.go:52`). So the store stays the durable source of truth and
  the controller holds an `atomic.Pointer[contract.FactoryPause]`, refreshed at
  the top of every tick and on every pause/resume control. This is the spec's
  own escape hatch ("the pause is read once per pass and held for that pass,
  never cached across passes"), spelled out as an implementation.

### Two corrections to the spec

1. **`FactoryHold` has no `Message` field.** It has `Reason`, `Step` and
   `DrainID` (`contract/factory_status.go:87`), and `Reason` is a closed
   vocabulary, so a person's words cannot go there. This plan adds
   `Detail string \`json:"detail,omitempty"\`` to `FactoryHold` and puts
   `"Paused by <who>: <reason>"` there. `Detail` is additive and `FactoryHold`
   is not in the tag table, so nothing else moves.
2. **The pause is not consulted per item by a new scheduler hook.** The gate
   lives at the one prepared→dispatched seam
   (`factory_controller.go:3866`, `reserveDispatch`), which both the step path
   (`:3897`) and the continuation path (`:4136`) already pass through. No second
   consultation site is added, which is what makes "no path can dispatch around
   it" structural rather than a claim.

## Contracts

### `web/bridge/contract/factory_pause.go` (new file, complete)

```go
package contract

// FactoryPause is a person's halt of a host's factory: whether it is set, when
// it was set, who set it and why. It is nil on a health read when the factory
// is not paused.
type FactoryPause struct {
	Paused bool   `json:"paused"`
	At     string `json:"at,omitempty"`     // RFC3339, UTC
	By     string `json:"by,omitempty"`     // empty records "operator"
	Reason string `json:"reason,omitempty"`
}
```

### Contract edits (existing files)

```go
// contract/factory.go — FactoryHostSettings (at :973) gains four fields.
// omitempty keeps an unpaused settings file byte-identical to one written
// before this feature, which is what lets an older daemon read it.
	Paused       bool   `json:"paused,omitempty"`
	PausedAt     string `json:"pausedAt,omitempty"`
	PausedBy     string `json:"pausedBy,omitempty"`
	PausedReason string `json:"pausedReason,omitempty"`

// contract/factory.go — FactoryQueueStatus (at :1001) gains one.
// Lanes is deliberately NOT reduced: pausing does not pretend the host has
// fewer lanes.
	Paused bool `json:"paused"`

// contract/factory_status.go — FactoryHealth (at :127) gains one.
// Nil when the factory is not paused.
	Pause *FactoryPause `json:"pause,omitempty"`

// contract/factory_status.go — beside FactoryHoldDaemonUpdate (at :84).
// FactoryHoldPaused means a person paused the host's factory.
const FactoryHoldPaused = "paused"

// contract/factory_status.go — FactoryHold (at :87) gains one. Detail carries
// the person's words, which Reason cannot, because Reason is a closed
// vocabulary.
	Detail string `json:"detail,omitempty"`
```

### Controller declarations Tasks 3–5 share

```go
// factory_pause.go

// errFactoryPaused says the factory is paused, not that anything failed. It is
// returned by the admission seam, which the dispatcher treats as "not now".
var errFactoryPaused = errors.New("factory: paused")

// factoryPause returns the pause this controller holds in memory, or nil.
func (c *FactoryController) factoryPause() *contract.FactoryPause

// refreshPause re-reads the pause from the durable settings. An unreadable
// record is not a pause.
func (c *FactoryController) refreshPause()

// SetFactoryPause sets or clears the pause durably, then refreshes the mirror.
// It answers the settings state a GET would.
func (c *FactoryController) SetFactoryPause(paused bool, by, reason string) (contract.FactoryHostSettingsState, error)

// factoryHoldStep derives which step a held item waits on, from its journal.
// It is extracted from Fleet.factoryHold so the drain hold and the pause hold
// share one derivation.
func factoryHoldStep(item FactoryItem) (string, bool)
```

`SetFactoryPause` returns `contract.FactoryHostSettingsState` because both
control routes answer with it (spec: "Both answer `200` with the same
`FactoryHostSettingsState` a `GET` returns").

---

## Task 1: Contract types and the generated clients

**Goal** — the pause is expressible on the wire: four settings fields, a queue
flag, a health `Pause`, a hold reason and a hold detail.

**Files**

- `web/bridge/contract/factory_pause.go` (new — the file above)
- `web/bridge/contract/factory.go` (`FactoryHostSettings`, `FactoryQueueStatus`)
- `web/bridge/contract/factory_status.go` (`FactoryHealth`, `FactoryHold`, the
  new constant)
- `web/bridge/contract/factory_tags_test.go`
- `web/bridge/contract/dartgen/testdata/*` (generated)
- `app/lib/src/client/contract.g.dart` (generated)

**Steps**

1. Create `web/bridge/contract/factory_pause.go` exactly as in *Contracts*.
2. Apply the four contract edits from *Contracts*.
3. In `factory_tags_test.go`, replace **two** existing entries — the map already
   has one line per type, so these are edits, not additions:

```go
	reflect.TypeOf(FactoryHostSettings{}):        {"CheckoutGrace": "checkoutGrace,omitempty", "DiskFloor": "diskFloor,omitempty", "Lanes": "lanes", "Paused": "paused,omitempty", "PausedAt": "pausedAt,omitempty", "PausedBy": "pausedBy,omitempty", "PausedReason": "pausedReason,omitempty"},
	reflect.TypeOf(FactoryQueueStatus{}):         {"Held": "held", "Items": "items", "Lanes": "lanes", "Paused": "paused"},
```

   `FactoryHealth` and `FactoryHold` are **not** in this table — it pins the
   types `contract/factory.go` declares, and both live in
   `contract/factory_status.go`. Do not add them: the test fails on an entry for
   a type it does not enumerate, and on a missing one it does.
4. Regenerate the Dart module:

```bash
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update
```

**Verify**

```bash
go test ./web/bridge/contract/...
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
```

Expected: both pass; the currency test passes afterwards without `-update`.

**Parallel-safe with:** nothing. This task and the routes plan's Task 1 both edit
`factory_tags_test.go` and `contract.g.dart`. Serialize — this one runs second.

---

## Task 2: Durable pause in the store

**Goal** — a pause can be written and read back through the store, and a
settings edit that does not mention the pause cannot clear it.

**Files**

- `web/bridge/factory_store.go`
- `web/bridge/factory_store_pause_test.go` (new)

**Steps**

1. Add `SetFactoryPause` beside `PutHostSettings` (`factory_store.go:1256`):

```go
// SetFactoryPause writes the host's pause as one unconditional durable write.
//
// It is a decision, not an edit of a record a client read first, so it takes no
// If-Match: last writer wins, which is the right semantics for two people
// reaching for the same switch. The file is replaced atomically by
// factoryWriteFileAtomic, so a reader sees the old pause or the new one.
func (s *FactoryStore) SetFactoryPause(paused bool, by, reason string) (FactoryHostSettings, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused() {
		return FactoryHostSettings{}, "", ErrFactoryUnavailable
	}
	cur, _, err := s.hostSettings()
	if err != nil {
		return FactoryHostSettings{}, "", err
	}
	cur.Paused = paused
	cur.PausedAt, cur.PausedBy, cur.PausedReason = "", "", ""
	if paused {
		cur.PausedAt = time.Now().UTC().Format(time.RFC3339)
		cur.PausedBy = strings.TrimSpace(by)
		if cur.PausedBy == "" {
			cur.PausedBy = "operator"
		}
		cur.PausedReason = strings.TrimSpace(reason)
	}
	raw, err := json.Marshal(cur)
	if err != nil {
		return FactoryHostSettings{}, "", err
	}
	if err := factoryWriteFileAtomic(s.factoryHostSettingsPath(), raw); err != nil {
		return FactoryHostSettings{}, "", err
	}
	return cur, factoryDigest(raw), nil
}
```

2. In `PutHostSettings`, immediately after the existing `_, current, e :=
   s.hostSettings()` succeeds and **before** the `ifMatch` comparison, carry the
   pause through unchanged:

```go
	// A settings edit never starts or ends a pause. The pause is a person's
	// decision, and this route must not be able to resume a halted factory by
	// omission — it is also where a client's stale-ETag retry lands.
	v.Paused, v.PausedAt, v.PausedBy, v.PausedReason = current.Paused, current.PausedAt, current.PausedBy, current.PausedReason
```

3. `factoryValidateHostSettings` (`factory_store.go:1192`) needs no change: the
   new fields are not constrained (an empty `PausedAt` on an unpaused host is
   valid, and the `paused` flag with no timestamp is what an older daemon
   writes).

4. `factory_store_pause_test.go`, one test per behaviour:

   - `TestFactorySetPauseRoundTrips` — set, then `HostSettings` reads it back
     with the four fields, and the returned ETag names the bytes on disk.
   - `TestFactorySetPauseIsIdempotentAtTheStore` — setting twice leaves one
     record; resuming a host that is not paused succeeds and clears the fields.
   - `TestFactoryPutHostSettingsKeepsThePause` — pause, then
     `PutHostSettings{Lanes: 4}`, and the settings read back still carry
     `Paused` and its three companions.
   - `TestFactorySetPauseIsDurableAcrossReopen` — write the pause, construct a
     second `FactoryStore` over the same directory, read it back.
   - `TestFactorySetPauseRefusesWhenTheStoreIsReadOnly` — a refused store
     answers `ErrFactoryUnavailable` and leaves the file alone.

**Verify**

```bash
go test ./web/bridge -run 'TestFactorySetPause|TestFactoryPutHostSettings|TestFactoryHostSettings'
```

**Parallel-safe with:** the routes plan's Task 2 and Task 3. Those touch
`factory_routing.go`, `factory_routes.go` and their tests; this one touches
`factory_store.go`. No overlap.

---

## Task 3: The admission gate

**Goal** — no effect moves from `prepared` to `dispatched` while the host is
paused, and nothing is written when it does not move.

**Files**

- `web/bridge/factory_pause.go` (new)
- `web/bridge/factory_controller.go` (the `reserveDispatch` gate, the pause
  mirror field, and the tick's refresh)
- `web/bridge/factory_status.go` (`factoryHoldStep` is extracted out of
  `Fleet.factoryHold` here, which then calls it)
- `web/bridge/factory_pause_test.go` (new)

**Steps**

1. Create `web/bridge/factory_pause.go` with `errFactoryPaused`,
   `factoryPause()`, `refreshPause()`, `SetFactoryPause()` and
   `factoryHoldStep()` (declarations in *Contracts*):

```go
func (c *FactoryController) factoryPause() *contract.FactoryPause {
	if c == nil {
		return nil
	}
	return c.pause.Load()
}

// refreshPause re-reads the pause from the durable settings.
//
// An unreadable record is not a pause: a corrupt settings file must not become
// a factory nothing can release except a person who does not know why.
func (c *FactoryController) refreshPause() {
	if c == nil || c.store == nil {
		return
	}
	settings, _, err := c.store.HostSettings()
	if err != nil || !settings.Paused {
		c.pause.Store(nil)
		return
	}
	c.pause.Store(&contract.FactoryPause{Paused: true, At: settings.PausedAt, By: settings.PausedBy, Reason: settings.PausedReason})
}

func (c *FactoryController) SetFactoryPause(paused bool, by, reason string) (contract.FactoryHostSettingsState, error) {
	settings, etag, err := c.store.SetFactoryPause(paused, by, reason)
	if err != nil {
		return contract.FactoryHostSettingsState{}, err
	}
	c.refreshPause()
	return c.factoryHostSettingsState(settings, etag), nil
}
```

   `factoryHoldStep` is the switch currently inside `Fleet.factoryHold`
   (`factory_status.go:330`): the last effect's `Kind` when it is `prepared`,
   `"continuation"` for a prepared delegated step whose status is `dispatched`
   or `uncertain`, and "no step" otherwise. Move it verbatim — its two cases and
   the `len(item.Effects) == 0` guard — and have `factoryHold` call it. The
   ownership, `stopping` and `Decision != nil` guards stay in `factoryHold`,
   because they are about the item, not the step.

2. Add the field to `FactoryController` beside `healthMu`/`obsMu`
   (`factory_controller.go:2181-2188`):

```go
	// pause is the host's pause as the last tick read it. It is a read-through
	// mirror of the durable setting, not a second source of truth: the gate
	// must not read the settings file while it holds mu, and Health reads
	// memory only. Nil means not paused.
	pause atomic.Pointer[contract.FactoryPause]
```

3. Gate the one seam, at the top of `reserveDispatch`
   (`factory_controller.go:3866`), **before** `seam := c.drain()`:

```go
	// One consultation, at the only point an effect becomes dispatched. A
	// refusal leaves the effect prepared and writes nothing, so the journal
	// never records a dispatch that did not start — the same shape a drain
	// leaves behind.
	if c.factoryPause() != nil {
		return nil, errFactoryPaused
	}
```

   Then read the continuation caller (`factory_controller.go:4136`) and confirm
   it treats a non-nil error as "not now" and not as a failure to report. If it
   distinguishes the drain's error from others, add `errors.Is(gateErr,
   errFactoryPaused)` to the "not now" arm — do not let a pause be journaled as
   a failed step.

4. Refresh the mirror at the top of `tick` (`factory_controller.go:3017`):

```go
	c.refreshPause()
```

5. `factory_pause_test.go`, one test per behaviour:

   - `TestFactoryPauseLeavesAnEffectPrepared` — paused, a would-be dispatchable
     item keeps its `prepared` effect, its state and `Version` do not move, and
     the executor is never called.
   - `TestFactoryPauseLetsInFlightWorkSettle` — a `dispatched` effect still
     reports while paused and its outcome is recorded.
   - `TestFactoryResumeDispatchesTheSameItem` — resume, next tick dispatches.
   - `TestFactoryPauseIsDurableAcrossAController` — pause, build a new
     controller over the same store, `refreshPause`, and its gate still holds.
   - `TestFactoryPauseHoldsAContinuation` — a prepared delegated continuation is
     held too, which proves the gate covers `:4136` and not only `:3897`.
   - `TestFactoryPauseFailsOpenOnACorruptSettingsFile` — write an invalid
     settings file, `refreshPause`, and the gate admits.

**Verify**

```bash
go test ./web/bridge -run 'TestFactoryPause|TestFactoryResume|TestFactoryDrain'
go vet ./web/bridge
```

Expected: the new tests pass and the existing drain-refusal tests still pass,
which is the evidence the gate did not steal the drain's behaviour.

**Parallel-safe with:** the routes plan's Task 2 and Task 3. Those do not touch
`factory_controller.go` (its ownership note makes that explicit), and this task
does not touch `factory_routing.go` or `factory_routes.go`.

---

## Task 4: The hold, health and the queue

**Goal** — a paused host reports itself three ways: a per-item hold, `health`
saying `paused`, and a queue flag.

**Files**

- `web/bridge/factory_status.go` (`factoryHold`)
- `web/bridge/factory_health.go` (`Health`)
- `web/bridge/factory_controller.go` (`Queue`)
- `web/bridge/factory_pause_hold_test.go` (new)

**Steps**

1. `Fleet.factoryHold` takes the pause and reports it. Its signature becomes
   `func (f *Fleet) factoryHold(item FactoryItem, pause *contract.FactoryPause) *contract.FactoryHold`:

```go
func (f *Fleet) factoryHold(item FactoryItem, pause *contract.FactoryPause) *contract.FactoryHold {
	if !factoryOwnsState(item.State) || item.State == "stopping" || item.Decision != nil {
		return nil
	}
	step, ok := factoryHoldStep(item)
	if !ok {
		return nil
	}
	// A live drain wins: it names the operation that blocks and carries the
	// id a client needs. A paused factory therefore reports the deploy while
	// one is in flight, and the pause after it ends.
	if d := f.drainOwners(); d != nil && d.busy() {
		return &contract.FactoryHold{Reason: contract.FactoryHoldDaemonUpdate, Step: step, DrainID: d.c.Status().OperationID}
	}
	if pause != nil {
		return &contract.FactoryHold{Reason: contract.FactoryHoldPaused, Step: step, Detail: factoryPauseDetail(pause)}
	}
	return nil
}

// factoryPauseDetail is the hold's one line about the pause.
func factoryPauseDetail(pause *contract.FactoryPause) string {
	by := pause.By
	if by == "" {
		by = "operator"
	}
	if pause.Reason == "" {
		return "Paused by " + by
	}
	return "Paused by " + by + ": " + pause.Reason
}
```

   Update the call site (`factory_status.go:302`, `st.Held =
   a.fleet.factoryHold(item)`) to pass the pause the same struct already has a
   controller for (`a.controller`, used two lines below):

```go
			var pause *contract.FactoryPause
			if a.controller != nil {
				pause = a.controller.factoryPause()
			}
			st.Held = a.fleet.factoryHold(item, pause)
```

   Any test that calls `factoryHold` directly gains the second argument; pass
   `nil` where the test is not about the pause.

2. `Health()` (`factory_health.go:52`): after the scheduler state is chosen from
   the `health` record and before the `obsMu` section, report the pause:

```go
	if pause := c.factoryPause(); pause != nil && out.Scheduler != factorySchedulerStopped {
		// A stopped scheduler is the more severe fact and keeps its word; a
		// paused one is a person's decision, which is what a client shows.
		out.Scheduler = factorySchedulerPaused
		out.Pause = pause
	}
```

   Add `factorySchedulerPaused = "paused"` beside the other three constants
   (`factory_health.go:43-47`), and widen the `FactoryHealth.Scheduler`
   doc comment to the four words.

3. `Queue()` (`factory_controller.go:2724`): set `Paused` on the result.

```go
	status := FactoryQueueStatus{Lanes: c.factoryLanesNow(), Paused: c.factoryPause() != nil, Items: []FactoryQueueEntry{}}
```

   Leave `Lanes` alone: a paused host still has its lanes, and `Effective` keeps
   meaning `min(lanes, slotLimit)`.

4. `factory_pause_hold_test.go`, one test per behaviour:

   - `TestFactoryHoldReportsPausedForAPreparedEffect` — reason `paused`, step
     the effect's kind, detail `Paused by operator: <reason>`.
   - `TestFactoryHoldReportsPausedForAContinuation` — step `continuation`.
   - `TestFactoryHoldIsQuietForADecisionEndedOrStopping` — three items, one
     waiting on a `Decision`, one ended, one `stopping`: no hold on any.
   - `TestFactoryDrainHoldWinsOverPause` — both set reports `daemon_update`
     with the drain id, and withdrawing the drain reports `paused`.
   - `TestFactoryHealthReportsPausedAndThePause` — `Scheduler == "paused"` and
     `Pause` non-nil with the by and reason; a stopped controller still reports
     `stopped`.
   - `TestFactoryQueueReportsPaused` — the flag is set and `Lanes` is unchanged.

**Verify**

```bash
go test ./web/bridge -run 'TestFactoryHold|TestFactoryHealth|TestFactoryQueue|TestFactoryDrainFactoryHold'
```

**Parallel-safe with:** the routes plan's Task 2 and Task 3 (disjoint files).
Not parallel-safe with this plan's Task 3 — both edit `factory_controller.go`
and `factory_status.go`, so this task runs after it.

---

## Task 5: HTTP control routes and the MCP `pause`/`resume` actions

**Goal** — a client can pause and resume over HTTP and over MCP, idempotently,
and gets the settings state back either way.

**Files**

- `web/bridge/factory_http.go`
- `web/bridge/factory_http_test.go`
- `web/bridge/factory_pause_http_test.go` (new — keep the pause's HTTP tests
  together rather than growing the shared table)
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/factory_actions.go`
- `web/bridge/mcp_factory_tools_test.go`

**Steps**

1. Register both routes in `factory_http.go` beside `PUT
   /api/factory/host-settings` (`factory_http.go:1086`). Copy that handler's
   `concrete, ok := api.(*factoryAPI)` guard verbatim. Bodies:

   - `POST /api/factory/pause` decodes `{"reason": ..., "by": ...}`, calls
     `concrete.controller.SetFactoryPause(true, body.By, body.Reason)`, answers
     `200` with the state.
   - `POST /api/factory/resume` decodes `{"reason": ...}`, calls
     `SetFactoryPause(false, "", body.Reason)`, answers `200` with the state.

   Neither takes or checks `If-Match`. Errors go through
   `factoryWriteError(w, err, "", 0)` unchanged, so an unreadable or read-only
   store is `503`.

2. Append one audit record when — and only when — the state actually changed.
   The fleet's log is `f.audit` (`fleet.go:264`), written with
   `Append(AuditEvent{...})` (`audit.go:136`), and the handler reaches it as
   `concrete.fleet.audit`. So the handler reads the previous value from the
   controller's mirror before writing and compares:

```go
	wasPaused := concrete.controller.factoryPause() != nil
	state, err := concrete.controller.SetFactoryPause(true, body.By, body.Reason)
	if err != nil {
		factoryWriteError(w, err, "", 0)
		return
	}
	// A pause is a host fact, so it is audited here and never in an item's
	// journal. A repeat of the same request records nothing: the switch is
	// idempotent, and an audit line per retry would bury the one that mattered.
	if !wasPaused {
		_ = concrete.fleet.audit.Append(AuditEvent{
			Event:  "factory_pause",
			Origin: "operator",
			Reason: strings.TrimSpace(body.Reason),
			Detail: strings.TrimSpace(body.By),
		})
	}
	writeJSON(w, 200, state)
```

   The resume handler is the mirror image: `wasPaused := … != nil`, and it
   appends `Event: "factory_resume"` only when `wasPaused` was true.

   `AuditEvent` has no credential-shaped field and must not gain one; `Detail`
   carries the operator's name and `Reason` the words.

3. `factory_actions.go`: extend `factoryIsHostAction` to also return true for
   `"pause"` and `"resume"`. Leave `factoryActionKinds` (`:35`) alone.

4. `mcp_factory_tools.go`: the host-action branch and the
   `len(a.Items) == 0 && !factoryIsHostAction(action)` guard are added by the
   routes plan's Task 4. If that task has not landed, add them here following
   its instructions verbatim. Then extend `factoryToolHostAction` with the two
   new kinds: `pause` calls `SetFactoryPause(true, a.By, a.Reason)`, `resume`
   calls `SetFactoryPause(false, "", a.Reason)`, both returning the
   `contract.FactoryHostSettingsState`. Add `By string \`json:"by,omitempty"\``
   to `factoryToolActArgs`, and advertise `by` in the `factory_act`
   `inputSchema` (`mcp_factory_tools.go:5023`).

**Verify**

```bash
go test ./web/bridge -run 'TestFactoryPauseHTTP|TestFactoryActPause|TestFactoryActResume'
go test ./web/bridge -run TestWebIsStdlibOnly
```

Tests:

- `factory_pause_http_test.go`: `TestFactoryPauseHTTPAnswersTheState` (200,
  `settings.paused` true, `pausedBy`, `pausedReason`, an ETag header),
  `TestFactoryPauseHTTPIsIdempotent` (two pauses: same state, **one** audit
  line, asserted by reading the audit file),
  `TestFactoryResumeHTTPClearsThePause`, and
  `TestFactoryPauseHTTPDecodesStrictly` (unknown field, trailing JSON: 400).
- `mcp_factory_tools_test.go`: `TestFactoryActPauseMatchesHTTP` — same request
  through both surfaces yields the same state.

**Parallel-safe with:** nothing. It edits `factory_http.go`, `factory_actions.go`
and `mcp_factory_tools.go`, which the routes plan's Task 4 also edits. Serialize
after that task.

---

## Task 6: Studio — the pause control and the banner

**Goal** — a paused host is impossible to miss on the floor, and resuming is one
tap with the reason visible.

**Files**

- `app/lib/src/client/bridge_client.dart`
- `app/lib/src/model/factory_store.dart`
- `app/lib/src/ui/floor/floor_screen.dart`
- `app/test/support/screens.dart`
- `app/test/ui/floor/floor_pause_test.dart` (new)

**Steps**

1. `bridge_client.dart`, beside `putFactoryHostSettings`
   (`bridge_client.dart:1749`): add `futurePauseFactory({String reason = '', String by = ''})`
   and `futureResumeFactory({String reason = ''})`, each a `POST` through
   `_send(Request(method: 'POST', path: …, body: …))` decoding
   `FactoryHostSettingsState.fromJson(_object(response))`.

2. `factory_store.dart`, beside `retry` (`factory_store.dart:616`): add
   `pause(reason)` and `resume(reason)` that call the client and then refresh.
   Do not mutate the local model optimistically: the bridge's answer is the
   state, and a stale optimistic flag would contradict the banner.

3. `floor_screen.dart`: the header action region already exists near
   `floor_screen.dart:602` (`Btn.primary('New work item', …)`). Add

   - a *Pause* action when the floor's queue is not paused, and *Resume* when it
     is, each opening a `Sheet` with one `Field` for the reason (the resume
     sheet prefills nothing and its confirm is enabled with an empty reason);
   - a standing `Notice`-style banner while paused, naming who and why, reading
     `QueueStatus.paused` and the health `Pause` the model already holds;
   - the item actions that would start work remain offered but render disabled
     with a `note:` saying the factory is paused (§9), rather than disappearing.

   Use the kit only: `Btn`, `Field`, `Sheet`, `Notice`/`StateMessage` — no new
   component, no new token.

4. `app/test/support/screens.dart`: add a paused fixture beside
   `name: 'factory floor'` (`screens.dart:2082`).

**Verify**

```bash
cd app && flutter test test/ui/floor/floor_pause_test.dart
cd app && flutter test
```

`floor_pause_test.dart` asserts: paused shows the banner with who and why and
offers *Resume*; not paused offers *Pause*; a pause with an empty reason still
confirms; a work-starting action is disabled with the pause note while paused.
The full `flutter test` run covers the design-system tests, all of which must
pass because this task adds a screen state they enumerate.

**Parallel-safe with:** nothing. It shares `bridge_client.dart`,
`factory_store.dart` and `floor_screen.dart` with the routes plan's Task 5.
Serialize — that task runs first.

---

## Task 7: Full verification

**Goal** — the whole tree builds and the suite is green with both features in.

**Files** — none.

**Steps**

```bash
cd /home/alec-strix/projects/marshal
gofmt -l .
CGO_ENABLED=1 go build ./...
go vet ./...
scripts/test.sh quick
cd app && flutter analyze && flutter test
```

Expected: `gofmt -l .` prints nothing; build and vet clean; `scripts/test.sh
quick` passes including `TestWebIsStdlibOnly` and
`TestTUIStaysOnTheClientSeam`; `flutter analyze` clean; `flutter test` passes.

Then prove the two features together, which no single task can:

```bash
go test ./web/bridge -run 'TestFactoryPause|TestFactoryChangeRoutes|TestFactoryDrain|TestFactoryHold|TestFactoryHealth'
```

Expected: paused + routes-changed on the same item reports the pause hold and
still records the new approval — a route change is a decision a person made, and
a pause must not refuse it.

**Integration notes**

- Commit one task per commit, message `factory-pause: task N — <title>`.
- The settings record stays readable by a pre-feature daemon: the four fields
  are `omitempty`, and an unpaused host writes the same bytes as before.
- `lanes` is untouched by this feature, so a host throttled to `lanes: 1` during
  the investigation keeps that value until a person changes it.

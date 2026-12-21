# Pausing the factory

Status: approved design, not implemented.

## Context

The factory has no way to stop starting work. Asked to "stop anything new from
starting", an operator found that every available lever meant something else:

- **A drain is a restart.** `POST /api/daemon/drain/start` takes
  `instanceId` + `targetId` and ends with the daemon activating a staged build
  (`web/bridge/drain.go`). On a host already running its target, the drain
  record says `reason: "the requested build is running"`, `action: "Nothing."`.
  Starting another either refuses or restarts the daemon onto itself — which
  kills the very sessions the operator was trying to let finish.
- **Lanes are a count, not a switch.** `PutHostSettings` refuses `Lanes < 1`
  ("host settings need at least one lane"), so a lane setting cannot express
  "none". Dropping lanes to 1 is the closest approximation, and it does not
  even mean what it looks like: it caps the factory at one item at a time
  rather than stopping it.
- **Nothing else holds dispatch.** `factoryHold`
  (`web/bridge/factory_status.go`) derives a hold from the drain gate only. A
  daemon with no drain in flight has every item unheld by construction, and
  `GET /api/factory/health` has no state in its vocabulary that means "idle by
  request".

So an operator who wants to stop the factory has to lie in one of those
vocabularies. This design adds the honest one.

## Scope and architecture

A pause is a **host-scoped admission decision**: while it is set, the factory
prepares and dispatches no new step, and every step already in flight is left
to settle on its own.

Four properties define it:

1. **It is durable.** The pause lives in `FactoryHostSettings`, beside the
   journal, where lanes already live. It survives a daemon restart — deploy,
   crate rebuild or crash — and only a person clears it.
2. **It is not a drain.** No owners, no reservations, no seal/thaw handshake,
   no restart, no target build. Pausing and draining are independent: a pause
   never blocks a drain, and a drain never clears a pause.
3. **It gates steps, not intake.** By decision, new work may still enter the
   factory — backlog submissions, cron fires and coordinator spawns are
   untouched — and it queues. The pause is about work starting, not about work
   arriving.
4. **It is host-wide.** The controller, its journal and its lane accounting are
   per host. A per-project pause would need a second scope for the same
   decision and is out of scope.

An in-flight step is never cancelled. A pause means "nothing new starts", not
"everything stops now": an implementer or reviewer turn already dispatched runs
to its own boundary, reports, and the item then waits.

## Components and data flow

### Durable state

`contract.FactoryHostSettings` gains four fields:

```go
Paused       bool   `json:"paused,omitempty"`
PausedAt     string `json:"pausedAt,omitempty"`     // RFC3339, UTC
PausedBy     string `json:"pausedBy,omitempty"`
PausedReason string `json:"pausedReason,omitempty"`
```

`omitempty` keeps a settings file written before this feature byte-identical
when the factory is not paused, which is what lets an older daemon and a newer
one read the same record. `PausedAt` is a string rather than a `time.Time`
because a zero `time.Time` would be written into every settings record and
change bytes for a pause that never happened.

**`PutHostSettings` carries these fields through unchanged.** A `PUT
/api/factory/host-settings` that changes lanes or the checkout grace never
starts or ends a pause: it reads the stored pause and writes it back. This
matters because that route is the one a client's stale ETag retry lands on, and
a settings write must never be able to resume a halted factory by omission.

### The admission check

The controller gains one predicate — is the factory paused, read from the same
stored settings `factoryLanesNow` already reads
(`web/bridge/factory_controller.go`) — and consults it at the **single point an
effect transitions from `prepared` to `dispatched`**, the point that already
consults the drain gate and leaves effects prepared rather than dispatched
while a drain holds admission. No per-step site is added: one predicate, one
consultation, so no path can dispatch around it.

While paused, an effect that would have been dispatched stays `prepared`, the
item's state does not move, and the item's `Version` does not move. That is the
same shape a drain leaves behind, and it is why the hold below is derived
rather than stored.

### The hold

`contract.FactoryHold` already exists to distinguish "has nothing running" from
"is running", with `Reason`, `Step`, `DrainID` and a message
(`web/bridge/contract/factory_status.go`). It gains a second reason:

```go
// FactoryHoldPaused means a person paused the host's factory.
const FactoryHoldPaused = "paused"
```

The step derivation is shared, not duplicated: the switch that decides which
step is held (a `prepared` effect's kind, or `"continuation"` for a prepared
delegated step) is extracted from `Fleet.factoryHold` and both holds use it.

Precedence in the status builder:

1. A live drain's hold wins, because it names the operation that is blocking
   and carries the drain ID a client needs. A paused factory therefore reports
   `daemon_update` while a drain is in flight.
2. Otherwise, if paused and the same eligibility rules apply — the state is
   owned, not `stopping`, the item has effects, and `Decision == nil` — the
   item reports `{Reason: "paused", Step: <step>, Message: "Paused by <who>:
   <reason>"}`.

A person's outstanding question is still not the pause's hold: an item waiting
for an answer has no "next step" for the pause to block. When the person
answers during a pause, the answer is durably recorded and the item *then*
reports the pause hold, because the step the answer authorised is what the
pause refuses to start. Answering is never refused.

### Control

Two routes, registered beside the host-settings routes in
`web/bridge/factory_http.go`:

- `POST /api/factory/pause` — body `{"reason": "...", "by": "..."}`; both
  optional. Sets `Paused`, stamps `PausedAt`, and stores reason and by (empty
  `by` records `"operator"`).
- `POST /api/factory/resume` — body `{"reason": "..."}`; clears the flag.
- Both answer `200` with the same `FactoryHostSettingsState` a `GET` returns
  (settings, slot limit, effective lanes, ETag), so a client never needs a
  follow-up read.
- Both are **idempotent**: pausing a paused factory and resuming a running one
  return the current state and change nothing, including no new audit entry.
- Neither takes `If-Match`. A pause is a decision, not an edit of a record a
  client had to read first; the durable write is unconditional and last-writer
  wins, which is the correct semantics for two people reaching for the same
  switch.

Each transition that *changes* the state appends one entry to the bridge audit
log (`web/bridge/audit.go`) naming the action, the reason and the by. Item
journals are deliberately untouched: a pause is a host fact, and writing it
into every item would add a record per item per toggle.

### Reporting

- `GET /api/factory/health` — `Scheduler` is `"waiting"`, `"running"`,
  `"stopped"` or the new `"paused"`. `FactoryHealth` gains
  `Pause *FactoryPause` (`Paused`, `At`, `By`, `Reason`), nil when not paused.
- `GET /api/factory/queue` — `FactoryQueueStatus` gains `Paused bool`
  (`json:"paused"`). Lanes are reported unchanged: pausing does not pretend the
  host has fewer lanes, and `effective` keeps meaning `min(lanes, slotLimit)`.
- Per item — the hold above, in `GET /api/factory/items` statuses and in
  `factory_get`'s view.

### Surfaces

- **MCP** — `factory_act` gains `pause` and `resume`, taking `reason` (and `by`
  for pause), returning the settings state. One implementation shared with HTTP.
- **Studio** — a *Pause* / *Resume* control on the factory screen header, with
  a reason field, the current state and who set it. A paused host shows a
  standing banner, each held item shows the pause chip in place of its
  activity, and the item actions that would start work are offered but explain
  that the factory is paused rather than silently doing nothing. Built from the
  kit only: existing button, existing field, existing `StateMessage` — no new
  component, and the screen keeps its loading/empty/stale/error/unavailable
  states.
- **CLI** — none. The command surface for the factory is the Studio and the MCP
  tool; a third entry point would need its own tests for no new capability.

## Error handling

| Situation | Behaviour |
|---|---|
| pause when already paused | `200`, current state, no audit entry |
| resume when not paused | `200`, current state, no audit entry |
| unreadable settings | `500` with the store's error through `factoryWriteError`; the factory is **not** treated as paused — an unreadable record must not silently halt a host |
| paused while the store is read-only | `500`; the flag was not durable, so the request did not succeed |
| a drain during a pause | the drain proceeds; items report the drain hold first, and remain paused after it ends |
| a restart during a pause | the pause is still set; the scheduler runs its passes and dispatches nothing; health says `paused` |
| answering a decision during a pause | recorded durably; the item then reports the pause hold |
| a worker finishing during a pause | reported normally; the item's next step is held |

The fail-open rule on an unreadable record is deliberate and is the one place
this design prefers running to stopping: a corrupted settings file must not
become an un-resumable factory that nothing can release except a person who
does not know why.

## Testing

- `web/bridge/factory_pause_test.go` (new):
  - while paused, a would-be dispatchable item's effect stays `prepared`, its
    state and `Version` do not move, and nothing is executed;
  - in-flight work is not cancelled: a dispatched effect still settles and its
    report is recorded;
  - `resume` lets the next pass dispatch the same item;
  - `pause` then `resume` then `pause` twice is idempotent at the settings and
    audit level;
  - durability: write the pause, reopen the store (a new controller over the
    same file), and the factory is still paused;
  - `PutHostSettings{Lanes: 4}` while paused leaves `Paused` true;
  - `FactoryHold` reports `paused` with the right step for a prepared effect
    and for a prepared continuation, and reports nothing for an item waiting on
    a decision, an ended item, or a `stopping` one;
  - a drain plus a pause reports `daemon_update` first, then `paused` after the
    drain is withdrawn;
  - unreadable settings do not pause the factory.
- `web/bridge/factory_http_test.go`: both control routes' decode path, their
  `200` state shape, and idempotency at the HTTP level.
- `web/bridge/mcp_factory_tools_test.go`: `pause`/`resume` parity with HTTP.
- `web/bridge/contract/factory_tags_test.go` and the Dart currency test for the
  new fields and constants.
- Studio: a widget test for the header control (paused → resume offered, with
  who and why), the item pause chip, and the disabled/explained actions; a
  fixture for the paused state in `app/test/support/screens.dart`; the standard
  `design_rules`, `tooltips`, `states` and `overflow` tests.
- `TestWebIsStdlibOnly` and `TestTUIStaysOnTheClientSeam` pass unchanged.

## Decisions and trade-offs

- **Durable, not session-only.** A pause that a deploy silently clears is worse
  than no pause: the operator's halt disappears at exactly the moment new code
  is being exercised. The cost is that a forgotten pause strands a queue after
  a restart, which the Studio banner and `health: paused` mitigate by being
  impossible to miss.
- **Not the drain machinery.** Reusing the drain coordinator would have given
  seal/thaw and accounting for free, but it would also have made "paused" and
  "restarting" the same state, with a lifecycle far heavier than a person's
  toggle, and would have required a target build that does not exist. The hold
  vocabulary is shared; the machinery is not.
- **Not `lanes: 0`.** The cheapest implementation would relax the `Lanes < 1`
  refusal. It has no reason, no `by`, no distinct hold and no status word, and
  every item would read "waiting on lane" forever — indistinguishable from a
  saturated host. That refusal stays.
- **Admission, not cancellation.** Cancelling in-flight turns would stop
  spending immediately, but it throws away partial work that must be re-run and
  can lose an implementer's uncommitted report. The chosen semantics let a
  person stop the *next* thing, which is what the operator asked for.
- **Intake stays open.** New items may still be created and queue. This was
  chosen over a full freeze because intake is where a person's own planning
  lands; refusing it would make the pause feel like a broken backlog.
- **Host-wide.** Per-project pause would need a second scope on a per-host
  journal; the operator's need was "this machine stops".
- **No `If-Match` on the control routes.** The switch is a decision, not an
  edit; a stale-read retry must not be able to fail a pause. Last writer wins.

## Assumptions

- The scheduler's per-pass read of stored settings (`factoryLanesNow`) is cheap
  enough that reading the pause on the same path needs no cache. If it turns
  out not to be, the pause is read once per pass and held for that pass, never
  cached across passes.
- `audit.go` is the right place for the host-level record. Item journals stay
  free of pause events by design.
- The Studio's factory screen already has a header region that can host one
  more control without a layout change; if it does not, the control goes in the
  existing actions surface rather than introducing a new one.

## Non-goals

- **Aborting in-flight turns.** Out by decision.
- **Blocking intake, cron or coordinator spawns.** Out by decision.
- **Per-project or per-agent pause.** Out of scope; agent pause already exists
  as a different feature (`RecoveryPaused`) and is not reused or changed here.
- **Auto-resume on restart, or a timed/scheduled pause.** Out: only a person
  resumes.
- **A drain that pauses.** The two stay independent.
- **Pausing the fleet's non-factory work** (studio sessions, agents a person
  started by hand). Only the factory's own dispatch is gated.

## Open questions

None.

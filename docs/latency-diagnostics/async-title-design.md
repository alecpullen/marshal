# Off-path title generation

Status: approved design, not implemented. Work items:
[1](plans/2026-12-11-async-title-1-arm-dispatch-lifecycle-plan.md),
[2](plans/2026-12-11-async-title-2-offpath-metrics-plan.md),
[3](plans/2026-12-11-async-title-3-midturn-visibility-plan.md),
[4](plans/2026-12-11-async-title-4-provider-concurrency-plan.md).

## Context

`prompt_ready_ms` is the gap between the user's prompt and the first provider
request. It is measured per phase (`internal/agent/phases.go`) and it is what
the user feels as "the agent took ten seconds to start". A measured turn:

```
turn preflight prompt_ready_ms=9063
  phases="register=<1ms title=7215ms snapshot=1846ms classify=<1ms
          route=<1ms …"
```

Across the collected log, `title` and `snapshot` account for essentially all of
it. `docs/latency-diagnostics/preflight-phases.md` ranks the async candidates
and names §1 as the best payoff:

> `TitleManager.OnUserTurn` writes only the session title, which is not part of
> the prompt. On a cold session it is a full model round-trip on the critical
> path and the only phase here whose result is never read by the turn.

It also names the blocker: the call is synchronous **by design**
(`runner.go`, "single-model safe"), because two concurrent model calls against
a single-backend local model is the thrash that comment avoids. Moving it is a
product decision, not a mechanical change.

**The decision, taken:** *concurrent, but only once the main request is in
flight.* The title request is issued when the turn's first provider stream event
arrives, never before. The main request is therefore already on the wire (or
being served) when the second call is made, so a single-backend model sees the
title queue behind the answer instead of racing it at turn start.

## Scope

Move the turn-start title call off the critical path. Fire it from the turn's
first provider stream event; apply its result whenever it lands. Nothing else in
turn start changes: `register`, `snapshot`, `classify`, `route`, `memories`,
`semantic`, `todos`, `pins` and `history` keep their current order and
semantics.

The title call itself — prompt, model, the 5 s `titleCallTimeout`, the new-task
re-titling rule, the manual-`/rename` guard and the "never fail the turn" rule —
is unchanged. Only *when* it runs moves.

## Design

### 1. Arm at turn start

In `RunTask` (`internal/agent/runner.go`), the block that today calls
`TitleManager.OnUserTurn` synchronously (in `withSetupOperation`, inside
`phases.span("title", …)`) becomes a latch write:

```go
if r.TitleManager != nil && r.State.SubagentDepth() == 0 {
    phases.span("title", func() {
        r.armOffPathTitle(ctx, goal)
    })
}
```

`armOffPathTitle` does no I/O. It stores the goal and the **turn's** context in a
runner-owned latch and returns. The `title` phase stays in the vocabulary, so the
log's shape does not change; it now measures arming (sub-millisecond) rather
than a model call. That is honest: the wait it used to carry has moved and is
measured separately (§7).

The depth-0 gate stays at arm time, so a child runner never arms and a reused
runner cannot inherit a stale goal.

### 2. Fire from the first stream event

The first event of the turn's first provider stream is proof that the main
request is in flight. At the top of the stream loop in `chatOnce`
(`internal/agent/chat.go`, the `for event := range events` loop):

```go
for event := range events {
    lastEvent.Store(r.Now().UnixNano())
    r.dispatchOffPathTitle()
    …
```

`dispatchOffPathTitle` is once-per-turn by construction: the latch is an
`atomic.Pointer` consumed with `Swap(nil)`, so every later event, every retry in
`chatRetryLadder`, and every later step of the turn finds `nil` and returns.

Placement matters in two directions:

- **After `p.Chat` returned an events channel** and its first event was decoded —
  the request has reached the provider, not merely been constructed.
- **Before the `loopSnippet`/`steeringAbort` drain guards**, so a turn the user
  interrupts still counts as one whose request went out. The title is cancelled
  with the turn anyway (§3).

A request that fails before its first event leaves the latch armed. If the turn
then retries and the retry produces an event, the retry fires the title — still
"the main request is in flight". If the turn never produces an event, nothing
fires and no goroutine is created.

### 3. Ownership and lifetime

The title goroutine is **owned by the turn**, not admitted as a second parent of
the conversation's work gate.

`RunTask` allocates a turn-scoped group at turn start and joins it with a
`defer` before it returns:

```go
group := newOffPathGroup(r.titleGrace()) // TitleManager.TitleTimeout()
r.offPath = group
defer func() {
    r.offPath = nil
    r.titleArm.Store(nil) // a later call cannot fire a stale goal
    group.closeAndWait()  // refuses new work, joins within the grace
}()
```

The title's context derives from the **turn's** context:

```go
ctx, cancel := context.WithCancel(arm.ctx)
```

No `WithoutCancel`. The consequences are the ones we want:

| Event | Effect on the title |
|---|---|
| normal turn end | not cancelled; the `defer` waits for it to finish |
| interrupted turn (Esc) | turn context cancels → title call cancels, as today |
| shutdown / accepted end | runtime root cancels → turn context cancels → title cancels at once, not after its 5 s cap |
| session close | impossible to outlive: `RunTask` joins before returning, and the turn itself is joined by the work gate before `ExitPhaseClosed` |

`group.closeAndWait()` refuses new dispatches (`closed` under the group's
mutex), waits up to the grace for the running call, then cancels what is left
and waits for its goroutine to return. Because dispatch only happens inside the
stream loop, which runs on the turn's own goroutine, a closed group plus the
cleared latch makes a late dispatch a no-op rather than a goroutine that
outlives the turn.

### 5. Timeout semantics

The 5 s `titleCallTimeout` moves from the provider call to the **join**. The
call in flight carries no client deadline of its own; the turn bounds it.

This is not a detail. A single-backend provider (Ollama with
`num_parallel=1`) queues the title request behind the running main request and
holds the connection until the generation slot frees. A call-time deadline
would therefore expire *while queued* on every main turn longer than the
deadline, and titles would be lost on precisely the backends this change is
for. The old deadline was a bound on blocking turn start; once the call no
longer blocks, that purpose is gone.

The bound that remains is the one that matters: after the answer completes, the
turn gives the title up to `TitleManager.TitleTimeout()` (the configured
`[titling] timeout_ms`, default 5 s) to finish, then cancels it and returns. A
cancelled title keeps the current title. The in-flight request is bounded by
the turn itself: an interrupt or a shutdown cancels it immediately, and a turn
cannot outlive its own context.

`TitleManager` therefore reports its bound through `TitleTimeout()` rather than
applying it internally: the manager owns the configured value, the turn owns
when to enforce it.

**Why not `BeginWorkCancelable`/`EndWork`** (this revises the first sketch).
`EndWork` calls `s.end.releaseOldestParent()`
(`internal/app/session/session.go`), which pops the **oldest** parent
registration, not the caller's. A turn held open by the runtime's root
admission has already registered a parent, so the title's `EndWork` would
release the *turn's* item and leave the title's item open. A later stop pass
would then see a stale title item and, worse, stop seeing the running turn.
Parent admission is FIFO and cannot express a second, independently-completing
parent. The turn-owned group gives the same guarantees — cancel on shutdown,
join before close — without touching the gate's pairing.

### 4. What does not change

- `TitleManager`'s behaviour: initial title on an untitled session, re-title only
  for a `new task` message, proposal note for a manually named session.
- `titleGenerator`'s prompt, model, and 5 s timeout.
- `session.State.SetTitleIfNotManual`'s atomic guard against a concurrent
  `/rename`, and the DB write that follows it.
- The rule that titling never fails a turn.
- `internal/worker`: it is the seam for long-lived duties bound to a shutdown
  context, not for one turn's optional side call.

## Accepted trade-offs

1. **On a single-backend local model the title lands after the answer.** The
   title request queues behind the in-flight main request, so the user reads the
   answer first and sees the title appear a few seconds later. Time-to-first-
   token drops by the title's duration, which is the point of the change.
2. **The turn joins the title before returning, bounded by the title's own grace
   period.** Moving the wait from the head of the turn to its tail keeps titles
   working on every backend; cancelling at turn end instead would routinely lose
   them on single-backend models. The grace is measured from the moment the
   answer completes, not from dispatch, so a request that queued behind a long
   answer is not charged for the queue. The typical tail is short (the title
   prompt is tiny); a provider that is slow on a 50-token prompt can add up to
   the configured grace before the turn reports done. This is measured (§7) so it
   can be revisited with data rather than speculation.
3. **A turn that dies before its first stream event produces no title.** Same
   observable outcome as today's failure path (the current title stays), but the
   reason is different: the title was never issued.

## Error handling

- Provider errors keep the current title, silently, as today.
- The join grace expiring cancels the call and keeps the current title. It is
  recorded as `timeout`, not as an error.
- No retry for titles. A failed title call is not retried this turn, and the
  next turn asks again under the existing rules.
- A title that lands after the answer is fine: it is only a title.
- `/rename` during the in-flight call is unchanged: `SetTitleIfNotManual`
  refuses the write, and the new-task path emits the existing proposal note.
- An interrupted or shut-down turn cancels the title; it is recorded as
  `cancelled`, not as a failure.

## Measurement

The `title` phase becomes dispatch-only. The background call gets its own
signal so the wait is not hidden:

- `internal/app/session/preflight.go`: an `OffPathTiming` record (name,
  duration, outcome, turn) in a bounded collector beside the preflight samples.
- One log line when the call finishes: `title off-path duration_ms=… outcome=…`.
- `internal/postmortem/latency.go`: an additive, optional `offpath` array in the
  existing `latency` section, with per-name aggregates, outcome counts and the
  slowest retained samples, under the section's existing byte cap.
- No `turn_metrics` schema change: the sample stays in-memory, like the rest of
  the latency section.

The outcome vocabulary is `applied`, `kept`, `timeout`, `error`, `cancelled`:
`timeout` is the join grace expiring and `cancelled` is the turn being
interrupted or shut down, so a title that was never answered is distinguishable
from one the user stopped. Producing it requires `TitleManager.OnUserTurn` to
report what it did instead of returning nothing; the interface is internal and
every implementation is in-tree.

## Testing

The user-facing promise is an ordering, so it is tested directly with a
recording provider that timestamps the main request's first event and the
title request's arrival: **the main event must be recorded first**.

Alongside it: exactly one title call per turn across retries and steps; no title
for a subagent turn; no title for a turn whose provider fails before its first
event; cancellation on interruption and on shutdown; the turn's join completes
before `RunTask` returns; a main turn that outlasts the grace still produces a
title (proving no call-time deadline expires while queued); `/rename` during the
flight keeps the manual title; and the `latency_probe_test.go` `title` case
re-pinned so title no longer inflates `prompt_ready_ms` but does appear in the
off-path sample. Race detector on `internal/agent`, `internal/app/session` and
`internal/postmortem`.

## Decisions and trade-offs

- **D1 — Concurrent once in flight.** Chosen over "never concurrent": the title
  call is the single largest preflight phase on cold turns and its result is
  never read by the turn. Chosen over "always concurrent": issuing it before the
  main request is exactly the single-backend thrash the original comment
  avoided.
- **D2 — Turn-owned group, not a work-gate parent.** `EndWork` releases the
  oldest parent (`releaseOldestParent`), so a second parent cannot be paired
  with its own `EndWork`; doing so would mispair and hide the running turn from a
  stop pass. The turn-owned group gives shutdown cancellation and a join before
  closure without touching gate pairing.
- **D3 — Join at turn end rather than cancel at turn end.** Preserves titles on
  single-backend models at the cost of a bounded tail. See trade-off 2.
- **D4 — Dispatch on the first stream event, not at request construction.** The
  event is the first point at which the main call is provably being served, and
  it needs no provider-specific notion of "request sent".
- **D5 — Exactly-once via `atomic.Pointer.Swap(nil)`.** Retries, later steps and
  later requests cannot re-fire. No additional flag or generation counter.
- **D6 — Keep the `title` phase name.** The log line keeps its shape and gains
  meaning; the moved cost is reported under a new name instead of being folded
  back into preflight.
- **D7 — Report outcomes by extending `TitleManager`.** A swallowed outcome makes
  the new metrics guesswork. The interface is internal and small.
- **D8 — The timeout is a join grace, not a call deadline.** A call-time deadline
  would expire while the request is queued behind a single-backend main request,
  losing titles on exactly the backends this change targets. The manager reports
  its bound via `TitleTimeout()`; the turn enforces it after the answer.
- **D9 — `TitleManager` keeps owning the configured value.** `[titling] timeout_ms`
  stays the single knob. Moving it to the runner would duplicate configuration
  state across the copy/reload path.

## Assumptions

- **A1.** All three backends emit their first stream event only after the
  request is on the wire. Their decode loops send on the events channel as they
  read, so the first event is evidence of a served request.
- **A2.** A provider may serialize a second request behind the first rather than
  serve both at once. The design accommodates both: a served title lands during
  the turn, a queued one lands after the answer. What is not assumed is that a
  second request is *rejected*; where a provider refuses it, the outcome is
  `error` and the title is kept, which work item 4 verifies.
- **A3.** `RunTask`'s deferred join runs before the turn's root admission is
  released, so the session cannot reach `ExitPhaseClosed` with a title goroutine
  still running. The admission is released by the caller after `RunTask`
  returns.
- **A4.** `r.offPath` is written once per turn before any dispatch and read only
  from the turn's own goroutine, so it needs no lock; the goroutine holds a
  local reference.

## Explicit non-goals

- Snapshot concurrency (candidate #2) and `semantic ∥ history` (#3). Separate
  designs with their own ordering constraints.
- Changing the title prompt, model, or timeout.
- A new background-task subsystem; `internal/worker` is not the seam here.
- Persisting off-path timings to `turn_metrics`.
- Retrying titles.
- Changing `/rename` or the manual-title proposal semantics.

## Open questions

None.

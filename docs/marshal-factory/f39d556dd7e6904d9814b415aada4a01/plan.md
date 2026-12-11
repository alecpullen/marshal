# Work item 1 — arm, dispatch and lifecycle for off-path titling

Factory: `key: async-title-1`, `needs: []`, `notAlongside: []`.

Design: [`../async-title-design.md`](../async-title-design.md) §1–§3 and §5.

## Goal

The turn-start title call stops blocking `prompt_ready_ms`. It is **armed** at
turn start (no I/O), **issued** on the turn's first provider stream event, and
**joined** before `RunTask` returns. Behaviour of the title itself does not
change.

This item does not add the new metrics (item 2) or the mid-turn client update
(item 3). It must leave `prompt_ready_ms` visibly smaller and titles still
produced.

## Files

- new `internal/agent/title_offpath.go`
- `internal/agent/runner.go`
- `internal/agent/chat.go`
- `internal/agent/title_drift.go`
- `internal/agent/title.go`
- new `internal/agent/title_offpath_test.go`
- `internal/agent/runner_copyfrom_test.go` (ordering test re-pinned)
- `internal/agent/latency_probe_test.go` (title case expectation)

## Task 1 — the group and the latch

Create `internal/agent/title_offpath.go`:

```go
package agent

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// offPathTitleArm is one turn's title call waiting for the turn's first
// provider stream event. It is armed once at turn start and consumed once by
// dispatchOffPathTitle, so every later event, retry and step of the turn is a
// no-op rather than a second call.
type offPathTitleArm struct {
	goal string
	// ctx is the TURN's context, not the provider attempt's: an attempt is
	// cancelled when its stream ends, and the title must outlive that until the
	// turn joins it. It is also what cancels the title on an interrupt or a
	// shutdown.
	ctx context.Context
}

// offPathGroup owns one turn's background title work. The turn joins it before
// RunTask returns, so a title cannot outlive the turn, and the turn itself is
// joined by the session's work gate before the conversation closes.
type offPathGroup struct {
	grace time.Duration

	mu     sync.Mutex
	closed bool
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func newOffPathGroup(grace time.Duration) *offPathGroup {
	if grace <= 0 {
		grace = titleCallTimeout
	}
	return &offPathGroup{grace: grace}
}

// goRun starts fn unless the group is closed, in which case nothing runs and
// the caller keeps its own cancel. cancel stops fn and is used when the grace
// expires.
func (g *offPathGroup) goRun(cancel context.CancelFunc, fn func()) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return false
	}
	g.cancel = cancel
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		fn()
	}()
	return true
}

// closeAndWait refuses new work, gives the running call up to grace to finish,
// then cancels it and waits for its goroutine to return. Waiting is not
// optional: the goroutine writes session state, and the conversation must not
// close under it.
func (g *offPathGroup) closeAndWait() {
	g.mu.Lock()
	g.closed = true
	grace, cancel := g.grace, g.cancel
	g.mu.Unlock()

	done := make(chan struct{})
	go func() {
		g.wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-done:
		return
	case <-timer.C:
	}
	if cancel != nil {
		cancel()
	}
	<-done
}

// armOffPathTitle records the turn's title call without making it. The caller
// measures it in the "title" phase span, which now costs no I/O.
func (r *Runner) armOffPathTitle(ctx context.Context, goal string) {
	r.titleArm.Store(nil)
	if r.TitleManager == nil || r.State == nil || r.State.SubagentDepth() != 0 {
		return
	}
	r.titleArm.Store(&offPathTitleArm{goal: goal, ctx: ctx})
}

// titleGrace is the time the turn gives the title after the answer completes.
// It is a join grace, not a call deadline: a call-time deadline would expire
// while the request is queued behind a single-backend main request.
func (r *Runner) titleGrace() time.Duration {
	if r.TitleManager == nil {
		return titleCallTimeout
	}
	if d := r.TitleManager.TitleTimeout(); d > 0 {
		return d
	}
	return titleCallTimeout
}

// dispatchOffPathTitle issues the turn's title call once the main request is
// provably in flight. It is called from the first provider stream event of the
// turn; the latch makes every later call a no-op.
func (r *Runner) dispatchOffPathTitle() {
	arm := r.titleArm.Swap(nil)
	if arm == nil {
		return
	}
	group := r.offPath
	if group == nil {
		return
	}
	ctx, cancel := context.WithCancel(arm.ctx)
	if !group.goRun(cancel, func() {
		r.TitleManager.OnUserTurn(ctx, arm.goal)
	}) {
		cancel()
	}
}
```

On `Runner` (`internal/agent/runner.go`, next to `TitleManager`), add:

```go
// titleArm holds this turn's title call until the first stream event proves
// the main request is in flight. Swapped to nil by dispatchOffPathTitle.
titleArm atomic.Pointer[offPathTitleArm]

// offPath is this turn's background-work group. Written once at turn start on
// the turn's own goroutine and read only from it; the goroutine keeps its own
// reference.
offPath *offPathGroup
```

`atomic.Pointer` needs no other import change (`sync/atomic` is already used in
`runner.go`). If it is not, add it.

## Task 2 — the manager owns the grace, the turn enforces it

`internal/agent/title_drift.go`:

```go
type TitleManager interface {
	// OnUserTurn runs one turn's titling. The caller bounds it: an off-path
	// title carries no deadline of its own, because a single-backend provider
	// queues it behind the running main request.
	OnUserTurn(ctx context.Context, goal string)
	// TitleTimeout is the time the turn gives this call after its answer
	// completes, before cancelling it.
	TitleTimeout() time.Duration
}
```

Give `titleManager` a `timeout time.Duration` field and:

```go
func (m *titleManager) TitleTimeout() time.Duration { return m.timeout }
```

`NewTitleManager` keeps its signature and its `timeout <= 0` fallback; pass the
value to `titleManager` and stop passing it to `titleGenerator`.

`internal/agent/title.go`: remove the `timeout` field from `titleGenerator` and
the `context.WithTimeout` wrap in `request` — the caller's context now carries
whatever bound applies. Update the comments on `titleGenerator` and
`titleCallTimeout` to say the bound is enforced by the turn at the join, not by
the call.

Update the `TitleManager` doc comment: replace "The call is synchronous (safe on
single-model backends)" with a statement of the new contract — armed at turn
start, issued when the main request is in flight, and bounded by the turn.

## Task 3 — arm at turn start

`internal/agent/runner.go`, after the `stopPendingCause` check and before the
existing title block, add:

```go
	// One group owns this turn's off-path title work. The deferred join is what
	// guarantees a title cannot outlive the turn, and the cleared latch keeps a
	// later call from firing a stale goal.
	offPath := newOffPathGroup(r.titleGrace())
	r.offPath = offPath
	defer func() {
		r.offPath = nil
		r.titleArm.Store(nil)
		offPath.closeAndWait()
	}()
```

Replace the synchronous block with:

```go
	// Turn-start titling is armed, not run: the call is issued once the main
	// request is in flight (dispatchOffPathTitle, from the first provider
	// stream event) and joined before this turn returns. Arming costs no I/O;
	// the span stays so the preflight log keeps its shape.
	if r.TitleManager != nil && r.State.SubagentDepth() == 0 {
		phases.span("title", func() {
			r.armOffPathTitle(ctx, goal)
		})
	}
```

Remove the now-unused `withSetupOperation` wrapper **for this call only**; the
snapshot and classify callers keep theirs.

## Task 4 — dispatch from the first stream event

`internal/agent/chat.go`, in `chatOnce`'s `for event := range events` loop, as
the first statement after `lastEvent.Store(...)`:

```go
		// The first event proves the main request is in flight, which is the
		// condition for issuing the title call. Later events are no-ops.
		r.dispatchOffPathTitle()
```

It must sit **before** the `loopSnippet != ""` and `steeringAbort` drain guards
so an interrupted turn still counts as one whose request went out.

## Task 5 — ordering test

Create `internal/agent/title_offpath_test.go`. Build the ordering assertion on
the package's existing scripted provider (`agenttest.ScriptedProvider` with an
`OnChat` hook) plus a title provider whose `OnChat` records:

1. the main request's first event — record it from inside `RunTask`'s consumer
   by wrapping the provider's event channel, or simplest: have the main
   provider's `OnChat` record `mainCalled`, and have `RunTask`'s stream wrapper
   record `firstEvent` when the first event is read;
2. the title request's arrival (`titleCalled`).

Assert `firstEvent` is recorded before `titleCalled`. Use a mutex or an
append-only slice under `sync.Mutex`; do not use time ordering.

Tests to add:

- `TestOffPathTitleIsIssuedAfterFirstMainEvent` — the ordering above.
- `TestOffPathTitleIssuedOncePerTurn` — a turn with two steps / a retried call:
  the title manager counts exactly one call.
- `TestOffPathTitleNotArmedForSubagent` — depth 1: zero calls.
- `TestOffPathTitleNotIssuedWhenProviderFailsBeforeFirstEvent` — provider returns
  an error from `Chat`: zero calls and no goroutine left behind.
- `TestOffPathTitleCancelledByInterruptedTurn` — reuse the existing
  `blockingTitleManager` shape: it blocks on `ctx.Done()`; interrupt the turn and
  assert `RunTask` returns without waiting out the grace.
- `TestOffPathTitleJoinedBeforeRunTaskReturns` — a title manager that sleeps
  longer than the grace but blocks on ctx: assert the title's write happened (or
  the outcome was recorded) before `RunTask` returned.
- `TestOffPathTitleStillLandsWhenMainTurnOutlastsTheGrace` — main stream takes
  longer than the grace; the title is still called and applied. This is the
  queue case that a call-time deadline would have broken.

## Task 6 — re-pin existing tests

- `internal/agent/runner_copyfrom_test.go:184`
  `TestRunnerInvokesTitleManagerOnTurnStart` asserts the titler runs "before the
  turn's first provider Chat". Flip it: the titler must be invoked **after** the
  main request's first event. Update the comment to describe the new contract.
- `internal/agent/latency_probe_test.go:328` — the `title` case injects 80 ms
  into titling and asserts it is attributed to the title phase. That injection is
  no longer synchronous: assert the injected time does **not** appear in
  `prompt_ready_ms`, and that the `title` phase is reported as `<1ms`. Leave a
  `TODO(async-title-2)` comment marking the off-path assertion for item 2 only if
  the test file has no cleaner seam; item 2 replaces it.
- `internal/agent/sendnow_test.go` `countingTitleManager` needs a
  `TitleTimeout()` method; its call count still asserts one title call per turn.
- Every fake `TitleManager` in the package needs `TitleTimeout() time.Duration`
  (return `time.Second`).

## Verification

```bash
gofmt -l internal/agent
CGO_ENABLED=1 go test ./internal/agent -run 'Title|OffPath|SendNow|LatencyProbe' -race -count=1
CGO_ENABLED=1 go test ./internal/agent -count=1
CGO_ENABLED=1 go vet ./internal/agent/...
```

`internal/app` must still build and its wiring unchanged:

```bash
CGO_ENABLED=1 go build ./...
```

## Done when

- The ordering test fails if `dispatchOffPathTitle` is moved above `p.Chat` or
  below the first-event read.
- A turn in `latency_probe_test.go` still produces a title but its
  `prompt_ready_ms` excludes the title time.
- No goroutine from a turn is still running when `RunTask` returns (assert with a
  WaitGroup-backed fake plus `-race`).
- `/rename` during the flight still wins (existing title tests unchanged and
  green).

## Risks

- `chatOnce` is used by non-turn model calls. The latch is cleared at turn end,
  so a call outside a turn cannot fire a stale goal; still, do not add
  `dispatchOffPathTitle` anywhere but the stream loop.
- The deferred join runs after the preflight sample is recorded, so a very slow
  title delays `RunTask`'s return but never `prompt_ready_ms`. That is intended.
- Do not register the title in the work gate: `EndWork` releases the oldest
  parent and would mispair with the turn's admission (design §3).

## Non-goals

- Off-path metrics, the postmortem section, the log line (item 2).
- A client-visible mid-turn title update (item 3).
- Provider-level concurrency tests (item 4).

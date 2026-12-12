# Work item 2 — off-path title accounting

Factory: `key: async-title-2`, `needs: [key:async-title-1]`, `notAlongside: []`.

Design: [`../async-title-design.md`](../async-title-design.md) §5 and
"Measurement".

## Goal

The wait that item 1 moved off the preflight must stay visible. After this item:

- `TitleManager.OnUserTurn` reports what it did (`applied`, `kept`, `timeout`,
  `error`, `cancelled`);
- each off-path title call records a duration and outcome on `session.State`;
- one log line reports it;
- the session postmortem's `latency` section carries an optional `offpath` array;
- `prompt_ready_ms` no longer contains title time, and no metric pretends the
  wait disappeared.

## Files

- `internal/agent/title_drift.go`
- `internal/agent/title.go`
- `internal/agent/title_offpath.go`
- `internal/app/session/preflight.go`
- `internal/postmortem/latency.go`
- `docs/latency-diagnostics/preflight-phases.md`
- tests: `internal/agent/title_drift_test.go`, `internal/agent/latency_probe_test.go`,
  `internal/app/session/preflight_test.go`, `internal/postmortem/latency_test.go`

## Task 1 — the outcome vocabulary

`internal/agent/title_drift.go`:

```go
// TitleOutcome is what one titling attempt did. It never changes the turn's
// result; it exists so the off-path sample can tell a title that was applied
// from one that was kept, cancelled, or never answered.
type TitleOutcome string

const (
	TitleApplied   TitleOutcome = "applied"
	TitleKept      TitleOutcome = "kept"
	TitleTimeout   TitleOutcome = "timeout"
	TitleError     TitleOutcome = "error"
	TitleCancelled TitleOutcome = "cancelled"
)
```

Change the interface method to return it:

```go
OnUserTurn(ctx context.Context, goal string) TitleOutcome
```

`titleManager.OnUserTurn` returns:

| Situation | Outcome |
|---|---|
| untitled, no manual title, title written | `applied` |
| untitled but `SetTitleIfNotManual` refused (a `/rename` won) | `kept` |
| titled, message is not a new task | `kept` |
| titled, new task, title written | `applied` |
| titled, new task, manual title: proposal note emitted | `kept` |
| provider error | `error` |
| caller's context deadline | `timeout` |
| caller's context cancelled (interrupt/shutdown) | `cancelled` |

## Task 2 — `titleGenerator` reports outcomes

`internal/agent/title.go`: `request` returns `(title string, outcome TitleOutcome)`
instead of `(string, bool)`.

- `Chat` error: `errors.Is(err, context.DeadlineExceeded)` → `TitleTimeout`;
  `errors.Is(err, context.Canceled)` → `TitleCancelled`; otherwise `TitleError`.
- Empty/whitespace title or a failed parse → `TitleError`.
- Otherwise `TitleApplied`.

`generate` and `regenerate` return `TitleOutcome`; `applyDrift` returns
`TitleKept` for the manual-title proposal note and `TitleApplied` after a
successful `SetTitleIfNotManual`.

Do not change the prompt or the sanitising of the title.

## Task 3 — the session collector

`internal/app/session/preflight.go`, beside the preflight types:

```go
// OffPathTiming is one turn-start cost that was moved off the critical path and
// finished later. Its duration is not part of PromptReadyMs and must not be
// folded into a phase. DurationMs runs from issue to completion, so on a
// serializing provider it includes the time the request spent queued behind the
// main request; it can legitimately exceed the join grace.
type OffPathTiming struct {
	Name       string
	DurationMs int64
	Outcome    string
	Turn       int
}

// OffPathAggregate is the session-wide aggregate for one off-path name.
type OffPathAggregate struct {
	Name     string
	Count    int
	TotalMs  int64
	MaxMs    int64
	MaxTurn  int
	Outcomes map[string]int
}
```

State fields (guarded by whatever lock guards the preflight fields):

```go
offPathSamples []OffPathTiming
offPathAgg     map[string]*OffPathAggregate
```

```go
// RecordOffPathTiming records one finished off-path call. It is nil-tolerant and
// bounded: name and outcome are length-capped and at most maxPreflightSamples
// detailed samples are retained. Turn is the turn whose preflight was most
// recently recorded, which is the arming turn because the turn joins its
// off-path work before RunTask returns.
func (s *State) RecordOffPathTiming(name string, durationMs int64, outcome string) {
	if s == nil {
		return
	}
	// lock; truncate name/outcome to maxPhaseNameLen; drop sample past the cap
	// (aggregates still include it); update aggregate totals/max; unlock
}
```

Expose:

```go
// OffPathDiagnostics returns a copy of the aggregates (ordered by name) and the
// retained samples, for the postmortem.
func (s *State) OffPathDiagnostics() ([]OffPathAggregate, []OffPathTiming)
```

## Task 4 — record from the dispatch goroutine

`internal/agent/title_offpath.go`:

```go
func (r *Runner) dispatchOffPathTitle() {
	// … as item 1 …
	started := r.Now()
	if !group.goRun(cancel, func() {
		outcome := r.TitleManager.OnUserTurn(ctx, arm.goal)
		r.recordOffPathTitle(started, outcome)
	}) {
		cancel()
	}
}

// recordOffPathTitle stores the sample and logs it. Info when it was slow or did
// not apply, Debug otherwise: the same rule the preflight line uses, so a
// healthy turn stays quiet.
func (r *Runner) recordOffPathTitle(started time.Time, outcome TitleOutcome) {
	if r.State == nil {
		return
	}
	d := r.Now().Sub(started)
	r.State.RecordOffPathTiming("title", d.Milliseconds(), string(outcome))
	msg := "title off-path"
	if d >= preflightWarnThreshold || outcome != TitleApplied {
		r.State.Logger().Info(msg, "duration_ms", d.Milliseconds(), "outcome", string(outcome))
		return
	}
	r.State.Logger().Debug(msg, "duration_ms", d.Milliseconds(), "outcome", string(outcome))
}
```

## Task 5 — the postmortem section

`internal/postmortem/latency.go`:

```go
// LatencyOffPath is one off-path phase's session-wide aggregate.
type LatencyOffPath struct {
	Name     string           `json:"name"`
	Count    int              `json:"count"`
	TotalMs  int64            `json:"total_ms"`
	MaxMs    int64            `json:"max_ms"`
	MaxTurn  int              `json:"max_turn,omitempty"`
	Outcomes []LatencyOutcome `json:"outcomes,omitempty"`
}

// LatencyOutcome is how many of a name's calls ended one way.
type LatencyOutcome struct {
	Outcome string `json:"outcome"`
	Count   int    `json:"count"`
}
```

Add to `Latency`:

```go
OffPath []LatencyOffPath `json:"offpath,omitempty"`
```

`buildLatency` fills it from `state.OffPathDiagnostics()`, ordering outcomes by
name so the shape is stable. The section stays additive and optional: a session
that recorded no off-path sample omits `offpath`. `latencyBytes` already covers
it, so the existing byte cap applies unchanged; aggregates are bounded by the
name vocabulary and need no trimming of their own.

## Task 6 — the doc

`docs/latency-diagnostics/preflight-phases.md`:

- Update the status line: title is no longer an unimplemented candidate; point at
  `async-title-design.md`.
- Rewrite §1 to record the decision (concurrent once in flight), the join
  grace, and the fact that the `title` phase now measures arming.
- Add the `offpath` shape to the postmortem example, and one sentence on reading
  it: a `duration_ms` above the grace is queue time on a serializing provider,
  not a broken bound.

## Task 7 — tests

- `internal/agent/title_drift_test.go`: a table over the six outcomes. `timeout`
  comes from an expired-deadline context and a provider returning `ctx.Err()`;
  `cancelled` from a cancelled one.
- `internal/app/session/preflight_test.go`: name truncation, sample cap, totals,
  max turn, nil receiver, and that `OffPathDiagnostics` returns copies.
- `internal/postmortem/latency_test.go`: `offpath` present with recorded samples,
  absent without; outcomes ordered; byte cap respected.
- `internal/agent/latency_probe_test.go`: replace the item-1 stand-in — the
  injected 80 ms must appear in the off-path `title` sample with outcome
  `applied`, and must not appear in `prompt_ready_ms`.

## Verification

```bash
gofmt -l internal/agent internal/app/session internal/postmortem
CGO_ENABLED=1 go test ./internal/agent ./internal/app/session ./internal/postmortem -run 'Title|OffPath|Preflight|Latency' -race -count=1
CGO_ENABLED=1 go test ./internal/agent ./internal/app/session ./internal/postmortem -count=1
CGO_ENABLED=1 go vet ./internal/agent/... ./internal/app/session/... ./internal/postmortem/...
```

## Done when

- A session with a title call produces `latency.offpath[0].name == "title"` with
  an outcome count, and a session without one omits the field.
- `title off-path` appears once per turn that issued a title.
- `prompt_ready_ms` and the postmortem's `examples` contain no title time.

## Risks

- The sample is in-memory only, like the rest of the latency section. Do not add
  a `turn_metrics` column for it.
- `RecordOffPathTiming` runs on the title goroutine while the turn may be
  recording its preflight; use the same lock as the preflight collector, not a
  new one.
- Keep the name bounded: the postmortem's size cap is a contract.

## Non-goals

- Persisting off-path samples across a process restart.
- Retrying titles.

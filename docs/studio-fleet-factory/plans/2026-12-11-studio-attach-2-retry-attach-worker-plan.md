# Studio attach 2 — a bounded background attach that retries

Factory: `key: studio-attach-2`, `needs: [key:studio-attach-1]`, `notAlongside: []`.

Design: [`../studio-attach-resilience-design.md`](../studio-attach-resilience-design.md) §2 and D1, D2, D4, D5, D6, D8.

## Goal

A session that loses the enrollment race at build time recovers its built-in
Studio tools without being restarted, and says so when it cannot.

Build-time behaviour stays: the one attempt, its 3 s bound, the status-not-error
rule. What changes is that an outcome waiting could fix — a daemon that was not
listening yet — is retried in the background, off the session's start.

## Files

- new `internal/app/studio_attach.go`
- new `internal/app/studio_attach_test.go`
- `internal/app/runtime.go`
- `internal/app/app.go`

## Task 1 — retryability is the error, not the state

`enrollMarshalStudio` (`internal/app/runtime.go:2407-2440`) gains a second return
value. Change the signature and every call site (`newMarshalStudioCredential.enroll`,
`internal/app/runtime.go:2478-2484`, is the only one):

```go
func enrollMarshalStudio(homeDir, projectRoot, sessionID string) (daemon.MarshalEnrollment, bool)
```

The bool is `retryable`. Compute it from the error the client returned, not from
the state after normalisation:

```go
	enrollment, err := client.EnrollMarshal(ctx, projectRoot, sessionID)
	retryable := errors.Is(err, daemon.ErrMarshalUnavailable)
```

Then, **before** the existing token-less downgrade at `:2435`, force
`retryable = false`, with a comment saying why: the daemon *answered*, so the
answer is a protocol mismatch rather than a race, and the downgrade at `:2435`
makes it indistinguishable from `unavailable`.

Leave every other branch alone. `unsupported` and `ambiguous` stay statuses and
are never retried; the early return for an empty session or project root at
`:2408-2413` is `retryable == false`.

## Task 2 — the cell remembers the flag

`newMarshalStudioCredential.record` (`internal/app/runtime.go:2494-2503`) takes
the enrollment. Give `marshalStudioCredential` (`:2451`) one more field and one
accessor:

```go
	// retryable is whether the recorded outcome is one a later attempt could
	// change — a daemon that was not listening yet. It is derived from the
	// enrollment's error, not from its state: a token-less "connected" answer
	// is normalised to unavailable and must not be retried.
	retryable bool
```

```go
// willRetry reports whether this session's recorded outcome is worth another
// attempt: not connected, and not a decision that waiting cannot change.
func (c *marshalStudioCredential) willRetry() bool
```

`willRetry` is `c != nil && !c.connected() && retryable`, read under the same
`RWMutex` the other accessors use. `record` sets the field beside `enrollment`.

## Task 3 — the worker

New `internal/app/studio_attach.go`. Keep it small: one schedule, one loop, one
outcome.

```go
// studioAttachBackoff is how long each retry waits after the previous attempt
// failed. It is a package variable, in the style of marshalEnrollTimeout, so a
// test can run the schedule immediately.
var studioAttachBackoff = []time.Duration{500 * time.Millisecond, 2 * time.Second, 5 * time.Second}
```

The runtime starts it after the build, when the credential cell asks for it:

```go
// startStudioAttach starts this session's bounded background attach, if its
// build-time enrollment failed in a way another attempt could fix.
func (rt *Runtime) startStudioAttach(cred *marshalStudioCredential, mgr *mcp.Manager, reg *registry.Registry, state *session.State)
```

It returns immediately when `cred == nil || mgr == nil || reg == nil || !cred.willRetry()`.
Otherwise it derives a cancellable context from `rt.workCtx`, starts one
goroutine, and appends a closer that cancels and waits:

```go
	ctx, cancel := context.WithCancel(rt.workCtx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); rt.runStudioAttach(ctx, cred, mgr, reg, state) }()
	rt.resourceClosers = append(rt.resourceClosers, func() { cancel(); wg.Wait() })
```

`runStudioAttach` loops over `studioAttachBackoff`, and each iteration:

1. Waits for the delay, returning on `ctx.Done()`.
2. Re-runs `enrollMarshalStudio` and records the result through the cell, so the
   session's reported status tracks the retry.
3. On `connected`: builds the options exactly as the build does
   (`cred.mcpOptions(state)`, `internal/app/runtime.go:2580`), then
   `mgr.AttachMarshalStudio(ctx, *opts)` and `mgr.RegisterTools(reg)`. On success
   log `marshal studio attach outcome=attached tools=<n>` and return. A failed
   attach logs at warn and consumes the attempt; the next attempt re-enrolls, so
   a stale credential cannot wedge the loop.
4. When `!retryable`, stop: a decision is not retried.
5. After the last attempt without a connection, post the notice (Task 4) and log
   `marshal studio attach outcome=gave_up reason=<state> attempts=<n>`.

Per attempt, log once:

```go
	state.Logger().Info("marshal studio attach attempt",
		"attempt", n, "state", <state>, "duration_ms", elapsed.Milliseconds())
```

**Never log the token, the socket path's user part, or a project id** (design
D8; the rule is at `internal/app/runtime.go:2446-2450`). State, count and
duration only.

`RegisterTools` may report a duplicate name (`registry.ErrDuplicateTool`) if an
earlier attempt partially registered; log and continue rather than failing the
attempt.

## Task 4 — the notice, only where a daemon exists

Add `marshalStudioAttachMessage(status daemon.MarshalStatus) string` in the same
file. It names the state in words and nothing else — no token, no path, no
project id.

Post it in the shape `internal/app/app.go:1345-1362` already uses for a failing
external server:

```go
	state.SetNotice(session.Notice{
		Category: session.NoticeConfig,
		Severity: session.SeverityWarn,
		Message:  marshalStudioAttachMessage(<status>),
		Hint:     "The Studio was not reachable when this session started. Run `marshal daemon status`, then restart the session.",
		Source:   "mcp",
	})
```

Post it **only when the daemon's socket exists**:

```go
	if _, err := os.Stat(daemon.PathsFor(homeDir).Socket); err != nil {
		// No daemon is installed here: this is an ordinary local session and
		// it never asked for a Studio. Stay silent; the log line is enough.
		return
	}
```

This is design D4 and it is the rule that keeps the change from warning on every
plain session. `homeDir` is already on the cell.

## Task 5 — the manager gate

`internal/app/app.go:1342-1343` builds the MCP manager only when the session is
already attached or configures servers. A session with no servers and a pending
retry would have nothing to attach through, so add the third case:

```go
	studioOpts, studioAttached := studio.mcpOptions(state)
	if len(cfg.MCP.Servers) > 0 || studioAttached || studio.willRetry() {
```

A manager with zero servers is one struct and a no-op `Start`; its `Close` is
already registered by the build's `cleanup` (`app.go:1365`).

## Task 6 — wiring and lifetime

In `internal/app/runtime.go`, after the build returns `toolReg` and `mcpMgr`
(`:2155`) and after `rt.MCPManager` is assigned (`:2300-2306`), start the worker
beside the status recording (`:2333-2334`):

```go
	marshalStudio.onStatus = rt.recordMarshalStatus
	rt.recordMarshalStatus(marshalStudio.status())
	rt.startStudioAttach(marshalStudio, mcpMgr, toolReg, state)
```

`state` here is the session state already in scope. Do not start it before
`rt.work` and the closers exist, and do not start it in `buildAgentRunnerWithLock`
— the build has no `Runtime`.

## Task 7 — tests

New `internal/app/studio_attach_test.go`. Use `testenv.Run` in `TestMain` (the
package already does) and a temporary home so `daemon.PathsFor(homeDir).Socket`
is a fixture.

- `TestStudioAttachRetriesUntilConnected` — a unix listener at the daemon
  socket that accepts and immediately closes the
  first two connections, then serves `POST /api/marshal/enroll` with a connected
  answer. With `studioAttachBackoff = []time.Duration{0, 0, 0}` and a small
  `marshalEnrollTimeout`, the worker ends connected, `AttachMarshalStudio` ran,
  and `reg.Lookup("mcp.marshal-studio.<tool>")` succeeds. Restore both vars with
  `t.Cleanup`.
- `TestStudioAttachNotRetriedForDecision` — `unsupported` (a daemon that answers
  404 to enrollment) and `ambiguous` never retry; `willRetry()` is false and no
  goroutine runs.
- `TestStudioAttachNotRetriedForTokenlessConnected` — a daemon answering
  `connected` with no token (downgraded at `runtime.go:2435`) is not retried.
  This is the case design D2 exists for.
- `TestStudioAttachSilentWithoutSocket` — retries exhausted, no socket present:
  no notice is posted.
- `TestStudioAttachNoticesWhenSocketExists` — retries exhausted with a socket
  present: exactly one notice, `Source` is `mcp`, and the message contains no
  token.
- `TestStudioAttachJoinedByQuiesce` — `Quiesce` returns only after the worker
  has stopped (a WaitGroup-backed fake, `-race`).
- `TestStudioAttachCancelledWritesNothing` — cancel before the first attempt;
  the registry is unchanged and no notice is posted.
- `TestStudioAttachManagerGate` — a session with no configured servers and a
  retryable outcome gets a non-nil manager (`app.go` Task 5).

The enrollment answer's shape is `daemon.MarshalEnrollment`'s wire form; the
bridge's own fixture (`web/bridge/marshal_studio_integration_test.go:183`) shows
the request/response fields.

## Verification

```bash
gofmt -l internal/app
CGO_ENABLED=1 go test ./internal/app -run 'StudioAttach|MarshalStudio' -race -count=1
CGO_ENABLED=1 go test ./internal/app -count=1
CGO_ENABLED=1 go vet ./internal/app/...
CGO_ENABLED=1 go build ./...
```

## Done when

- A session whose build-time enrollment failed attaches and registers the
  built-in tools with no restart.
- `willRetry()` is false for `unsupported`, `ambiguous` and token-less
  `connected`.
- The notice appears exactly when a daemon socket exists, and names no
  credential.
- `Quiesce` cannot return with the worker still running.
- No goroutine, timer or socket from the worker survives the runtime.

## Risks

- **Do not hold the registry lock across `AttachMarshalStudio`.** Studio attach
  1's lock is inside `Register`/`Lookup`/`listWhere`; call `RegisterTools` and
  let it lock per tool.
- `AttachMarshalStudio` performs a handshake over the network. Bound it: pass a
  context that the runtime's cancellation already covers, and do not invent a
  second timeout that could exceed the backoff schedule.
- The worker writes `state.RecordMarshalSession` through `record` →
  `onStatus` → `rt.recordMarshalStatus`; that path takes the runtime lock, so do
  not call it while holding any lock of your own.
- A test that leaves `studioAttachBackoff` mutated breaks later tests in the
  package; always restore it.
- Do not retry when `sessionID` is empty (the early return at
  `runtime.go:2408-2413` already reports unavailable): there is nothing to bind.

## Non-goals

- Recording or reporting credential presentation (Studio attach 3).
- The end-to-end cold-start test (Studio attach 4).
- Retrying external MCP servers.
- A per-turn retry after the worker has given up (design open question).

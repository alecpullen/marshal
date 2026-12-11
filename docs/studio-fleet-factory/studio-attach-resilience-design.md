# Studio attach resilience: design

Built-in Studio MCP tools are bound once, at runtime build, and a failure at
that moment costs a session its whole Studio toolset for the rest of its life —
silently. This document specifies moving that binding to a retried background
attach, and making the difference between "enrolled" and "attached" visible to
the surface that currently cannot tell them apart.

Related: [`marshal-agent-studio-integration-spec.md`](marshal-agent-studio-integration-spec.md)
(the built-in client's behaviour: discovery, scopes, user direction),
[`marshal-agent-studio-mcp-prototype.md`](marshal-agent-studio-mcp-prototype.md)
(how the client was first wired),
[`../one-daemon/design.md`](../one-daemon/design.md) (the daemon this binds to).

## Context

The failure this fixes was observed directly. A session in this repository ran
for hours with no `mcp.marshal-studio.*` tools while the daemon answered
enrollment normally: `POST /api/marshal/enroll` returned `state: connected`
with a scoped credential, and `POST /mcp` with that credential listed 25 tools.
The session's own log carried 179 `mcp connect name=marshal-studio` lines, none
from that day. Enrollment had lost a cold-start race at build time, and nothing
retried.

Four facts in the current code produce that outcome.

**1. Enrollment is one attempt, on the build's critical path.**
`internal/app/runtime.go:2153-2155` constructs the credential cell, calls
`enroll()` once, and hands the cell to the build:

```go
marshalStudio := newMarshalStudioCredential(homeDir, workingDir, sessionID)
marshalStudio.enroll()
runner, toolReg, …, mcpMgr, … := buildAgentRunnerWithLock(…, marshalStudio, authResolver)
```

`enrollMarshalStudio` (`internal/app/runtime.go:2407`) bounds that attempt with
`marshalEnrollTimeout = 3 * time.Second` (`:2393`) and reports every outcome as
a status rather than an error. A daemon whose socket is not listening yet is
therefore `unavailable`, and that is final.

**2. The toolset is registered once.** In `internal/app/app.go`, the built-in
client is attached only if the cell already holds a credential
(`:1342-1343`):

```go
studioOpts, studioAttached := studio.mcpOptions(state)
if len(cfg.MCP.Servers) > 0 || studioAttached {
```

and the tools reach the registry a few lines later (`:1374`,
`mcpMgr.RegisterTools(reg)`). A session that was not attached contributes
nothing, and `registry.Registry` (`internal/tools/registry/registry.go:22`) is a
plain map with no lock, so nothing may be added later either.

**3. Revalidation exists but cannot fire in this case.**
`marshalStudioCredential.revalidate` is only reached from `token()`, which is
only called by a client that was *built*. The comment at
`internal/app/runtime.go:2430-2434` says it exactly: revalidation "is only ever
provoked by a client that was never built". The one path that could repair this
is unreachable from the state that needs it.

**4. The surface reports the daemon's records, not the session's binding.**
`MarshalAccessView.State` (`web/bridge/http.go:2346`) is computed by
`marshalAccessView` (`:2591`) → `marshalResolveProject`, which answers
`connected` from the daemon's own project mapping:

```go
case len(candidates) == 1:
    return candidates[0], marshalStateConnected
```

The daemon has no channel to the session's runtime, so a session that enrolled
and then failed to attach is indistinguishable from one that attached and
works. The view has no field that could say otherwise.

## Scope

Two defects, four Studio attach items:

- **D-A**: a session that loses the enrollment race never gets Studio tools,
  and nothing says so.
- **D-B**: "connected" cannot be told apart from "actually attached", by the
  user or by a surface.

Studio attach 1 is a foundation (registry concurrency). Studio attach 2 retries
the attach (needs 1). Studio attach 3 records and reports credential
presentation (independent). Studio attach 4 is an end-to-end cold-start race
test (needs 1 and 2).

Nothing here changes discovery, scopes, authorization, the title/manual-rename
path, or any external MCP server's behaviour.

## Design

### 1. The registry accepts late registration (Studio attach 1)

`registry.Registry` gains a `sync.RWMutex`; every method takes it. Registration
is rare, so the write lock also covers schema compilation — simpler than
splitting validation from insertion, and it keeps the change small.

```go
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
}
```

`Register` becomes a thin locking wrapper over an unexported `register`, and
`Replace` takes the lock once so it does not re-enter `Register`:

```go
func (r *Registry) Register(tool Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.register(tool)
}

// register adds one tool. The caller holds r.mu for writing.
func (r *Registry) register(tool Tool) error {
	// body moved verbatim from today's Register
}

func (r *Registry) Replace(tool Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tools, tool.Name)
	return r.register(tool)
}
```

`Lookup`, `listWhere` (and therefore `List`, `ListDeferred`, `ListLoaded`,
`ReadOnlyNames`) take the read lock. **`Dispatch` must not hold it while the
handler runs**: `Lookup` returns a `cloneTool`, so `Dispatch` looks up and
releases, then calls the handler. A handler that registers a tool — which is
exactly what the late attach does — would otherwise deadlock against itself.

`Inherit` already copies through `src.List()` and `r.Register`, so it needs no
change: `List` releases before any `Register` is attempted.

This is a foundation item. It changes no behaviour on its own; its tests are the
concurrency ones that make Studio attach 2 safe.

### 2. The attach is retried in the background (Studio attach 2)

**Retryability is a property of the outcome, not of the state.**
`enrollMarshalStudio` gains a second return value so the caller can tell an
outcome that waiting could change from one it cannot:

```go
func enrollMarshalStudio(homeDir, projectRoot, sessionID string) (daemon.MarshalEnrollment, bool)
```

The bool is `retryable`, true only when the attempt failed with
`daemon.ErrMarshalUnavailable` (dial failure, refusal, timeout, 5xx). It is
false for `unsupported` (the instance serves no enrollment — a decision),
`ambiguous` (candidate projects need the user's selection, `one-daemon`
already refuses to guess), and for the token-less `connected` answer that
`:2435` downgrades to `unavailable`. That last one matters: it *looks* like
`unavailable`, and retrying it forever would turn a protocol mismatch into a
busy loop. `newMarshalStudioCredential.record` stores the flag beside the
enrollment so `willRetry()` can answer without re-deriving it.

**The worker.** A new `internal/app/studio_attach.go` starts one goroutine per
session, after the build, when `willRetry()` is true:

```go
var studioAttachBackoff = []time.Duration{500 * time.Millisecond, 2 * time.Second, 5 * time.Second}
```

Three retries after the build-time attempt — worst case ~7.5 s of waiting, all
of it off the session's start. Each attempt re-runs `enrollMarshalStudio`, so
each is independently bounded by `marshalEnrollTimeout`. A package-level
variable, in the style of `marshalEnrollTimeout` (`runtime.go:2393`), so tests
run the schedule immediately.

On a connected answer the worker does what the build would have done, in the
same order: `mcpMgr.AttachMarshalStudio(ctx, opts)`, then
`mcpMgr.RegisterTools(toolReg)` under Studio attach 1's lock. The credential's
authority is checked per request by the daemon, so a late attach needs no extra policy
step — the scopes were already fixed by the project's access layer when the
credential was minted.

**The manager must exist to be attached to.** Today's gate (`app.go:1343`)
builds a manager only when the session is already attached or configures
servers. A session with no configured servers, no attach and a pending retry
would have nothing to attach to, so the gate gains the third case:

```go
if len(cfg.MCP.Servers) > 0 || studioAttached || studio.willRetry() {
```

A manager with zero servers costs one struct and a no-op `Start`; `Close` is
already registered by the build's `cleanup`.

**Giving up is visible, but only where a daemon exists.** After the last
attempt, when `state` still reports no connection, the worker posts a notice in
the shape `app.go:1345-1362` already uses for a failing MCP server:

```go
state.SetNotice(session.Notice{
	Category: session.NoticeConfig,
	Severity: session.SeverityWarn,
	Message:  marshalStudioAttachMessage(status),
	Hint:     "The Studio was not reachable when this session started. Run `marshal daemon status`, then restart the session.",
	Source:   "mcp",
})
```

`marshalStudioAttachMessage` names the state and never a token, a path, or a
project id.

The notice fires **only when the daemon's socket exists**
(`os.Stat(daemon.PathsFor(homeDir).Socket)`). A machine that runs no daemon is
the ordinary embedded case: the user never asked for a Studio, so the session
stays silent and only logs. This is the rule that keeps the fix from turning
every plain local session into a warning on startup.

**Lifetime.** The worker is owned by the `Runtime`, not by `internal/worker`:
that registry holds long-lived duties bound to shutdown, and a per-session
attach of a few seconds is neither. It derives from `rt.workCtx`, is cancelled
and joined by a closer appended beside the existing ones
(`runtime.go:2301-2313`) so `Quiesce`/`Close` cannot leave it running, and it
checks its context between attempts. A cancelled worker writes nothing.

**Late tools are additive.** A turn already building its prompt does not see a
tool that arrives afterwards; the tool is in the registry, in `tools/list`, and
in the next turn's prompt. Child registries created before the late attach
inherit without Studio tools and keep working — `Inherit` is a copy, and a
second inherit after the attach would add them.

### 3. Presentation is recorded, so the surface can distinguish (Studio attach 3)

The daemon already resolves a presented credential to a live binding on every
`/mcp` request: `marshalBindingFor`
(`web/bridge/marshal_enrollment.go:392`) is what `web/bridge/mcp.go:97` and
`web/bridge/marshal_studio_tools.go:361` turn into a `Builtin` principal. That
is exactly the fact the surface lacks — *the credential was presented at least
once* — and the daemon can record it without any new channel.

`marshalEnrollments` (`marshal_enrollment.go:112`, with `put`/`live`/`revoke`
at `:121`/`:132`/`:147`) gains two timestamps per entry: `issuedAt`, set by
`put`, and `presentedAt`, set once by a new `markPresented(clientID, now)` —
first presentation wins, later requests do not rewrite it. It is called where
the principal is built with `Builtin: true` (`mcp.go:97`), so the record means
"this credential authenticated a request", not "someone asked about it".

`MarshalAccessView` (`http.go:2346`) gains two additive fields:

```go
CredentialIssuedAt    string `json:"credentialIssuedAt,omitempty"`
CredentialPresentedAt string `json:"credentialPresentedAt,omitempty"`
```

`State` does **not** change meaning. It stays the connection state the surface
reports, because other clients and tests read it and because the honest
statement about a session's toolset belongs in a separate field rather than in a
state that would then mean two things. The answer to the question that cost
this investigation ten requests is: `state: connected` with **no**
`credentialPresentedAt` means *enrolled, but this session's runtime has not
presented its credential yet* — the exact silent case. After Studio attach 2
such a session either recovers or posts a notice, so the pair is also the
evidence that the retry failed.

`MarshalAccessView` is defined in `web/bridge/http.go` and is not part of
`web/bridge/contract`, so no Dart module regeneration is involved.

### 4. An end-to-end cold-start race test (Studio attach 4)

A daemon that refuses the first N connections and then answers is the shape that
broke. The test starts one on a temporary unix socket, builds a runtime against
it, and asserts the session ends with `mcp.marshal-studio.*` registered —
without restarting anything. Its companion case runs the same fixture with
retries exhausted and asserts the notice appears exactly when the socket exists.

Studio attach 1 and Studio attach 2 must land first; the test is the regression
guard for both.

### 5. What does not change

Discovery and the access layers; the credential's scopes, TTL and revocation;
the token's confinement (`runtime.go:2441-2450` — never session content, prompt,
tool result, notice, log line, project file or child environment); external MCP
servers and the per-server failure notice; `mcpOptions`'s shape; the
`one-daemon` rule that a project file cannot widen authority.

## Accepted trade-offs

**A retried attach mutates a live registry.** A toolset that grows mid-session
is new: today the set is fixed at build. Every added tool is individually valid
(Studio attach 1's lock, `Register`'s own validation), the set is only ever
additive, and the alternative — restarting the session to pick up a late
daemon — is what the user already has to do wrong. Accepted.

**A session that genuinely has no daemon pays one failed attempt and no more.**
`willRetry()` is only true on `ErrMarshalUnavailable`, which for an absent
socket is the fast `ENOENT` path, and the worker then waits out its schedule
doing nothing visible. On the common no-daemon machine that is three no-op dials
over 7.5 s in the background. Accepted because the notification rule (§2) keeps
it invisible, and because distinguishing "no daemon installed" from "daemon
starting" costs more than it saves.

**Presentation is coarse.** `presentedAt` says a credential was used, not that
every Studio tool works. A session that presented once and then lost access
reads as presented. Accepted: the alternative is per-tool health in the view,
which is a different feature.

**The notice is per session, not per daemon.** Ten sessions that all lose the
race ten times post ten notices. Accepted; `SetNotice` replaces by source, and
the case is rare by construction now that it retries.

## Error handling

- Enrollment failures remain statuses; nothing fails a session's start or its
  turn (`D8` of the existing integration spec).
- The worker never panics into the turn loop and never blocks a turn: it runs
  on its own goroutine and touches only the credential cell, the MCP manager and
  the registry.
- A failed `AttachMarshalStudio` logs at warn (as `app.go:1369` does today) and
  consumes an attempt; the next attempt re-enrolls, so a stale credential cannot
  wedge the loop.
- A cancelled worker between attempts writes nothing: no attach, no notice.
- `markPresented` on an unknown or revoked client records nothing and returns
  false; it never resurrects a revoked enrollment.

## Measurement

- `marshal studio attach attempt=N state=<state> duration_ms=<n>` per attempt.
- `marshal studio attach outcome=attached|gave_up|stopped tools=<n>` once, at
  the end of the worker's life.
- On the daemon side, `marshal studio credential presented client=<id>` at first
  presentation only.
- No new persisted metrics and no postmortem section: these are log lines and
  the view's fields, not a metrics subsystem.

## Testing

Studio attach 1: concurrent `Register`/`Lookup`/`List`/`Dispatch`/`Replace`/`Inherit`
under `-race`; duplicate registration across goroutines returns
`ErrDuplicateTool` exactly once; a handler that registers during `Dispatch`
does not deadlock.

Studio attach 2: a fake daemon (unix socket, refuses N times, then answers)
proves the retry attaches and registers; `willRetry()` false for `unsupported`,
`ambiguous` and token-less `connected`; no retry when the socket does not
exist; the notice appears only with a socket present, and names no token;
`Quiesce` returns with no worker goroutine running; a cancelled worker
registers nothing.

Studio attach 3: `markPresented` is first-write-wins; a revoked client is not
resurrected; the view carries both timestamps; `state` is unchanged by
presentation (the existing access tests stay green).

Studio attach 4: the cold-start race end to end, and the exhausted-retry notice case.

`web/bridge` tests are stdlib-only (`TestWebIsStdlibOnly`); Studio attach 3 adds no
import beyond what `http.go` already uses.

## Decisions and trade-offs

**D1 — retry in the background, not a longer synchronous attempt.** A bigger
build-time budget taxes every session's start, including the no-daemon majority,
and still cannot help a daemon that starts a minute later.

**D2 — retryability is the error, not the state.** `unavailable` is reachable
from four different outcomes and only one of them can change by waiting; a
token-less `connected` is downgraded to `unavailable` at `runtime.go:2435` and
would otherwise loop forever.

**D3 — a lock on the registry, not a batch/staging API.** Every registered tool
is individually valid, the set is additive, and a batch method would need a new
`mcp.Manager` surface for no safety gain. Partial visibility of a growing set is
acceptable; half-valid tools are not, and `Register` already refuses those.

**D4 — notify only when the daemon socket exists.** A plain embedded session
must not report a missing Studio it never asked for.

**D5 — widen the manager gate with `willRetry()`.** Without it a session with no
configured servers has no manager and nothing to attach late tools through.

**D6 — the worker lives in `internal/app` and is joined by `Quiesce`, not in
`internal/worker`.** That registry is for long-lived duties bound to shutdown;
this is per-session work with a bounded schedule and a join at close.

**D7 — presentation is new fields, and `state` keeps its meaning.** Changing
`state`'s derivation would silently redefine a contract other clients and tests
read; two additive timestamps answer the question without that.

**D8 — the credential never appears in the new logs or the notice.** The rule at
`runtime.go:2446-2450` already forbids it; the worker's log lines carry a
state, a count and a duration only.

## Assumptions

- The daemon's project mapping is what `marshalResolveProject` reads, so
  `connected` is the daemon's claim about the session, not about the runtime.
- A daemon that is starting becomes reachable within the ~7.5 s schedule; one
  that is not, is the cold case the notice exists for.
- `mcpMgr.RegisterTools` is safe to call more than once over a growing client
  list (`internal/tools/mcp/manager.go:353` iterates `m.clients` and skips
  individual failures), and duplicate names are the registry's
  `ErrDuplicateTool`, which the worker logs and continues past.

## Explicit non-goals

- Rebuilding the runner or restarting the session to pick up Studio tools.
- Any change to discovery, scopes, TTLs or revocation.
- A Studio (Flutter) surface for the new fields; there is no Dart consumer of
  `MarshalAccessView` today, and adding one is its own item.
- The snapshot/title latency work (`../latency-diagnostics/`).
- Retrying *external* MCP servers on a schedule; they keep the
  fix-and-apply-settings loop their notice already names.
- Persisted attach metrics, or a postmortem section.

## Open questions

- Should a session that gives up retry once more on its next `RunTask` (a
  daemon that came up while the user was away)? Deferred: it needs a decision
  about a background dial per turn, and the notice already covers the case.
- Should `credentialPresentedAt` age out of the view, or is it a fact for the
  life of the enrollment? Leaning to "for the life of the enrollment", matching
  `expiresAt`.

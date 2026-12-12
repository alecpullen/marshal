# Studio attach 4 — the cold-start race, end to end

Factory: `key: studio-attach-4`, `needs: [key:studio-attach-1, key:studio-attach-2]`, `notAlongside: []`.

Design: [`../studio-attach-resilience-design.md`](../studio-attach-resilience-design.md) §4.

## Goal

A regression guard for the exact production failure: a session builds while the
daemon is not yet answering, and ends the race holding Studio tools without a
restart.

Studio attach 1 and Studio attach 2 test their pieces — the registry's
concurrency and the worker's retry loop with a fake manager. This item tests the
composition: a real runtime, a real `mcp.Manager`, a real registry, and a daemon
socket that refuses the first attempts. It is the test that would have failed
before this work and passes after.

## Files

- new `internal/app/studio_attach_race_test.go`

No production file changes. If the test cannot be written without changing
production code, that is a finding: report it rather than widening the item.

## Task 1 — the fixture daemon

One unix listener at `daemon.PathsFor(homeDir).Socket`, behaving in three ways
over its life:

1. **Refuse the first N connections.** Accept and close immediately: the client's
   read fails and `EnrollMarshal` returns `ErrMarshalUnavailable`
   (`internal/daemon/client.go:819-820`), which is the retryable path.
2. **Serve `POST /api/marshal/enroll`** with a connected answer: a token, an
   `expiresAt`, the instance id and generation, and the project id. The wire
   shape is `daemon.MarshalEnrollment`; the bridge's own fixture
   (`web/bridge/marshal_studio_integration_test.go:183`) shows the fields in use.
3. **Serve MCP** on the same socket: `initialize` and `tools/list`, the second
   returning one tool so registration has something to prove. The built-in
   client dials the socket while the URL's host is a placeholder
   (`internal/app/runtime.go:2577-2579`), so the transport is the same listener,
   not a second endpoint.

A minimal JSON-RPC responder is enough. `internal/tools/mcp/http_client_test.go`
already contains this shape (`studioServeSocket` with a responder, and
`studioTools` to drain the handshake, around `:638-652`); it is unexported and in
another package's test binary, so replicate the responder here rather than
importing it. Keep it under ~80 lines: read a POST, decode `{"method":…}`,
answer from a small map, close.

Serve on a goroutine the test stops with `t.Cleanup`.

## Task 2 — the race, from the runtime

Build a runtime through the composition root the package's other tests use
(`testenv.Run` in `TestMain`, a temporary home, a temporary working directory).
Make the enrollment fail: either start the listener only after the runtime is
built, or have it close the first connections (Task 1) — prefer the latter,
because it is deterministic and does not depend on scheduling.

Before the build: `studioAttachBackoff = []time.Duration{0, 0, 0}` and a small
`marshalEnrollTimeout`; restore both in `t.Cleanup`.

Assertions, in order:

1. Immediately after the build, the runtime's registry holds no
   `mcp.marshal-studio.*` tool and `rt.MarshalStatus.State` is `unavailable`.
   This is the pre-fix state; capturing it proves the test is exercising the
   race.
2. Wait (bounded, e.g. 5 s, polling) for the tool to appear:
   `reg.Lookup("mcp.marshal-studio.<tool>")` succeeds — through the runtime's own
   registry, not a fake.
3. The status the runtime reports is now `connected`, and
   `state.RecordMarshalSession`'s association carries the project the daemon
   answered with.
4. No notice with `Source == "mcp"` was posted: this session recovered.

Use the tool name the fixture advertises, so the assertion names one tool rather
than a prefix.

Race-detector clean: the whole point is a registry written while something else
may read it, so run it with `-race`.

## Task 3 — the exhausted case

Same fixture, but the listener refuses every connection and the socket exists.
With the backoff at `{0, 0, 0}` and retries exhausted:

- the registry still holds no Studio tool;
- exactly one notice with `Source == "mcp"` and `Severity == SeverityWarn` is
  posted, and its message names no token, no path and no project id (assert the
  credential string does not appear in it);
- `Quiesce` returns, and no worker goroutine survives it.

Then the companion: the same run with **no socket at all** posts **no** notice.
That pair is design D4, and it is the assertion that keeps a plain embedded
session quiet.

## Task 4 — the sequence is the production one

Write the failure this document was drawn from as a comment at the top of the
file, in one sentence: a session whose enrollment lost a cold-start race ran for
hours with no `mcp.marshal-studio.*` tools while the daemon answered enrollment
normally. A future reader needs to know the test is not a synthetic exercise.

## Verification

```bash
gofmt -l internal/app
CGO_ENABLED=1 go test ./internal/app -run 'StudioAttachRace' -race -count=1 -v
CGO_ENABLED=1 go test ./internal/app -count=1
CGO_ENABLED=1 go build ./...
```

Prove it fails before the fix: with `studioAttachBackoff` set to `nil` (or the
worker disabled), Task 2's second assertion must fail. Record that in the commit
message or the item report.

## Done when

- The race test fails with the worker disabled and passes with it.
- The tool is resolved from the runtime's real registry, not a fake.
- The exhausted case notices only when a socket exists.
- Both cases are `-race` clean and complete well inside a 10 s timeout.

## Risks

- **Do not test the worker in isolation here** — that is Studio attach 2's job.
  If the fixture has to reach into `runStudioAttach`, the composition is not
  being tested; assert through the runtime instead.
- A listener that answers before the build's first attempt makes the test prove
  nothing. Make the refusal deterministic (Task 1) and assert assertion 1 passes
  before waiting for the tool.
- Polling with a fixed `time.Sleep` is fine if bounded; prefer a short poll loop
  with a deadline so a regression fails rather than hangs.
- The MCP responder must answer `initialize` with a protocol version the client
  accepts; copy the version the existing fixture uses rather than inventing one.
- Two runtimes in one test binary can share a home directory if the fixture path
  is not unique per test. Use `t.TempDir()` for the home.

## Non-goals

- Unit tests for the retry policy, the notice rule or the registry lock (Studio
  attach 1 and Studio attach 2).
- Credential presentation and the access view (Studio attach 3).
- Testing external MCP servers.
- Load, timing or throughput assertions.

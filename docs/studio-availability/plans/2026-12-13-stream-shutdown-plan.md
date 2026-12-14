# Close Studio event streams during shutdown

**Goal** — let an open Studio event subscription end as soon as graceful daemon shutdown begins.

**Scope and assumptions** — local fleet, session, workspace build and terminal event streams and their host-forwarded equivalents share the stop signal. Leave the separate preview listener, ACP upgrades and the deadline for finite requests on their existing lifecycles. The reconnect protocol stays unchanged here.

**Base** — `88a965a5ba3757f144b0b222722ffc66332c6f54`, after the [Factory recovery plan](2026-12-13-factory-recovery-plan.md). **Design** — [Studio availability](../README.md).

## Contracts

```go
func (s *Server) SetStreamShutdown(ctx context.Context)
```

Configure this once before serving. Cancellation ends downstream SSE handlers and cancels the upstream request for forwarded SSE. A nil context leaves event streams governed by the request alone.

## Task 1: Give local and forwarded SSE a shutdown context

**Goal** — the bridge can cancel its streaming HTTP handlers without canceling a concurrent finite request.

**Files** — `web/bridge/http.go`, `web/bridge/sse.go`, `web/bridge/hostforward.go`, `web/bridge/terminal.go`, `web/bridge/wshttp.go`, `web/bridge/sse_test.go`, `web/bridge/hostforward_test.go`.

**Steps**

- [ ] Add `TestShutdownContextClosesEventStream` alongside the real HTTP fixtures in `sse_test.go` and `TestHostForwardShutdownCancelsEventStream` alongside `TestAForwardStreams`. Wait for `: connected` before canceling the service context. Assert local EOF, relayed EOF and upstream request cancellation. Hold a concurrent finite request on a channel and prove it can finish successfully after the SSE context is canceled. Use barriers and bounded test deadlines.
- [ ] Add the setter to `Server`. In `sse.go` implement `func (s *Server) streamRequest(r *http.Request) (*http.Request, func())`. Derive a context from the request, register its cancel function with `context.AfterFunc` on the service context, and return cleanup that unregisters and cancels. For an already canceled service context, cancel the derived context synchronously. With no service context, return the original request and a no-op cleanup.
- [ ] Apply the helper at the four local route entries before any stream setup. Wrap GET `/api/events` in `http.go` for both the fleet and registry-only handler. Apply it to `workspaceShellEvents` in `terminal.go` and `workspaceBuildEvents` in `wshttp.go`. In `EventLog.serveSSEKey`, return promptly on cancellation, including while looping over replay or a burst of queued events. Keep subscribe-before-flush, heartbeat emission and replay ordering.
- [ ] In `hostForward`, identify GET event routes from the parsed destination path. Match the same route patterns as `GET /api/events`, `GET /api/workspaces/{name}/shell/{tid}/events` and `GET /api/workspaces/{name}/builds/{n}/events`. Use a private matcher that recognizes exactly those segment layouts, including an escaped ID carried as one segment, and test ordinary requests and misleading suffixes. Give only those forwarded requests the wrapped context before calling the reverse proxy. Keep the current preview response hook, URL rewriting and header rules.

**Verify**

```bash
scripts/test.sh full ./web/bridge -race -run 'SSE|EventStream|Forward|WebIsStdlibOnly' -count=1
```

An open stream ends when the shutdown context is canceled, all upstream subscriptions are released, and the ordinary request still completes. Commit as `stream-shutdown: task 1 — give local and forwarded SSE a shutdown context`.

## Task 2: End event streams before waiting for HTTP shutdown

**Goal** — idle event streams no longer hold up a daemon restart or signal-driven shutdown.

**Files** — `cmd/webbridge/main.go`, `cmd/webbridge/main_test.go`.

**Steps**

- [ ] Add `TestShutdownEndsOpenStudioEventStreams` using the real `run` harness and disposable Unix control/web sockets from `TestTheDaemonServesTheWebListener` in `cmd/webbridge/local_test.go`. Open a fleet stream on each listener, wait for the connected comments and cancel the harness, leaving the clients open. Require EOF and `run` completion within a test budget shorter than the production five-second shutdown timeout. Use a generous sub-five-second budget and synchronize startup on the first flush. Keep the test for finite request grace in Task 1.
- [ ] Create a daemon-owned cancellable stream context next to `bridge.NewServer`, call `api.SetStreamShutdown` before binding and defer cancellation for failed startup. Call the cancel function first in the shared teardown, before waiting on any of its HTTP servers. Also cancel before closing HTTP listeners on any startup or serving-error path that skips the normal shutdown sequence. Keep the five-second overall deadline. If graceful HTTP shutdown times out, close each affected HTTP server before releasing the Factory store or fleet so a blocked client write cannot retain an HTTP connection into teardown. Preserve the existing ownership and shutdown rules for upgraded ACP connections.
- [ ] In the integration test, diagnose failures by the end of the SSE reads, daemon completion and the absence of an HTTP shutdown timeout. Exercise a normal durable restart with the existing drain suite so the process still activates the same validated build.

**Verify**

```bash
scripts/test.sh full ./cmd/webbridge -run 'TestShutdownEndsOpenStudioEventStreams|TestDurableDrainReleasesHeldWorkAfterActivation' -count=1
```

Both idle streams end within the shorter deadline, and durable activation still succeeds. Commit as `stream-shutdown: task 2 — end event streams before waiting for HTTP shutdown`.

## Final verification

Run the shared [integration checks](2026-12-13-stream-reconnect-plan.md#final-verification). Leave Studio subscriptions open throughout the restart scenario. The sockets must close promptly and the HTTP shutdown timeout must not appear in that fixture.

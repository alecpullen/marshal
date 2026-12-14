# Serve Studio during Factory recovery

**Goal** — make the Studio shell and local status usable while unfinished Factory items are reconciled.

**Scope and assumptions** — retain exclusive journal ownership, synchronous replay, the current order of worker reconciliation, and durable activation. Use the existing Factory health response to report waiting. Keep the current wire types and Studio layout. No live daemon state is needed for the tests.

**Base** — `88a965a5ba3757f144b0b222722ffc66332c6f54`. **Design** — [Studio availability](../README.md).

## Contracts

Pass the barrier as an option in the existing variadic argument list to `bridge.NewServer`, alongside the public URL and Factory API. Closing the channel releases requests and coordinator supervision. Omit it to retain immediate startup for existing callers.

```go
type StartupBarrier <-chan struct{}
```

A gated operation receives HTTP 503 with `Retry-After: 1` and the body `{"code":"daemon_recovering","error":"the daemon is recovering Factory work; try again shortly"}`.

## Task 1: Gate requests that could interfere with startup recovery

**Goal** — the existing web and socket handlers can serve a small, explicit set of local reads behind a recovery barrier.

**Files** — `web/bridge/http.go`, `web/bridge/coordinator_supervise.go`, `web/bridge/fleet.go`, new `web/bridge/startup_test.go`.

**Steps**

- [ ] Add `TestStartupBarrierServesLocalStatus` and `TestStartupBarrierDefersWork`. Exercise both `Server.ServeHTTP` and `SocketHandler` with real route registration, a temporary workspace and a recovery channel. Assert Studio HTML and asset serving, Factory health and daemon status while held. Use handler sentinels or counters to prove blocked requests never enter the mux or a direct socket handler. Close the channel and prove a request reaches its original handler without constructing a new server.
- [ ] In `ServeHTTP`, run the recovery check after `webGuard`. In `SocketHandler`, run it before project and agent attach, pin, restart, drain supersede and coordinator handling. Implement a shared check with a nonblocking channel read. With the barrier held, allow only GET or HEAD for `/api/daemon`, `/api/agents`, `/api/projects`, `/api/inbox`, `/api/hosts`, `/api/factory/items` and `/api/factory/health`. Defer the fleet SSE handshake until admission opens. Its eventual connection triggers the existing snapshot refresh in `FleetStore._followState`, including reads that previously received 503. Allow GET and HEAD to reach the existing Studio asset and SPA fallback and the `/next` redirect. Keep the preview-origin guard and web socket-only refusals. Explicitly exclude public status-link and forge hook prefixes, `/mcp`, and all other API paths from the fallback. Permit socket `PUT /api/daemon/hosts` so helper status can be published. Keep ordinary host forwarding gated.
- [ ] In `NewServer`, recognize the typed barrier in its argument scan before `coordinatorSetup`. In `coordinatorStartWorker`, have the worker wait for the barrier or `fleet.done` before its first pass when the option is present. The existing wake channel can queue the tunnel host report meanwhile. Test that the worker stays idle while held and stops without a pass if the fleet closes first.
- [ ] In `Fleet.ProjectStatus`, copy `f.orphans` and its slice values while `f.mu` is held alongside the existing runtime-error snapshot. Size the output from the captured roots and runtime-error map. Read the copied orphan lists when building the response so concurrent worker recovery or worktree reconciliation cannot race a Studio projects read. Include `/api/projects` in the concurrent read assertions when exercising recovery under `-race`.
- [ ] Add cases for a cross-site write and a web request to a socket-only attach route, a Factory mutation, a session load, a socket attach, a hook and MCP. Preserve the web host/origin refusal and socket-only route visibility. Verify only the socket admits the tunnel report exception. Confirm that an ordinary ungated server still follows the original routing rules.

**Verify**

```bash
scripts/test.sh full ./web/bridge -run 'StartupBarrier|WebIsStdlibOnly|WebGuard' -count=1
```

Both handlers must serve the allowed reads while the channel is open and release gated operations when it closes. Commit as `factory-recovery: task 1 — gate requests that could interfere with startup recovery`.

## Task 2: Serve before reconciling Factory items

**Goal** — a real daemon serves Studio during stalled Factory reconciliation and releases admission only after a successful startup.

**Files** — `cmd/webbridge/main.go`, `cmd/webbridge/factory_test.go`.

**Steps**

- [ ] Add `TestStartupServesWhileFactoryRecoveryIsBlocked`. Keep `run` as a production wrapper and pass instance-scoped Factory effects construction and controller recovery functions to an internal runner. Use `bridge.NewFactoryEffects` and `(*bridge.FactoryController).Recover` in the production wrapper. Reuse `startupEffects` and the persisted queued-item fixture in `TestFactoryStartupRecoveryBeforeDispatchAndParkedSkip`. Give its observer entry and release channels and let it return on context cancellation. Start with a short private control socket via `localSocketPath(t)` and `--web-listen unix`, using the daemon and web clients from `TestTheDaemonServesTheWebListener`. Assert both listeners answer before releasing the observer, Factory health says `waiting`, and no effect or prompt dispatches. Release the observer and prove gated routes reach their original handlers. Add `TestStartupFactoryRecoveryCancellation`, `TestStartupFactoryRecoveryFailure` and `TestStartupActivationWaitsForFactoryRecovery`. Inject the recovery error at the controller boundary to exercise the daemon failure path. A failing observation alone is absorbed by reconciliation. Adapt `TestDrainActivationCrashPoints` for a committed activation fixture and assert the drain record stays pending until recovery succeeds.
- [ ] Replace `openRecoveredFactory` with an open-and-wire helper that obtains the store, constructs and installs the controller and returns before `Recover`. Open the journal at the existing location. Create `startupReady := make(chan struct{})` and pass `bridge.StartupBarrier(startupReady)` to `bridge.NewServer`. Gate the separate preview listener with the same channel, returning HTTP 503 and `Retry-After: 1` before invoking `api.PreviewHandler()` during recovery. Start cancellation from the caller and SIGINT/SIGTERM before the listener/recovery phase. After both listeners are serving, run controller recovery with that cancellable context. Run recovery in a goroutine and select on its result, `serveErr` and the signal context. If termination wins, cancel and join recovery before closing the store or fleet. Move or reuse the existing failure cleanup so listener errors, shutdown and recovery failures share the same ownership rules. Create the signal context only once for this path.
- [ ] After successful recovery, finish the existing activation readiness block beginning `if gated || settledByRestart`. Keep the barrier closed to work through that block and through synchronous `fleet.StartRecovery(ctx)` admission accounting. Start the occurrence ledger and remaining dispatch-capable background services only at their existing logical point after Factory recovery, preserving the owner discovery and drain gates. Then close the startup barrier. The existing Factory scheduling goroutine continues to wait on `fleet.RecoveryAdmitted()`. On failure, return the original recovery error with its phase, leave activation pending, cancel and join owned work, and release the store and listeners. Keep `TestFactoryStartupOrdering` passing for an already-owned journal.
- [ ] Log separate elapsed durations for Factory store open/replay and reconciliation using structured timings. The reconciliation timing covers the blocked period without logging repository URLs, command output or credentials.

**Verify**

```bash
scripts/test.sh full ./cmd/webbridge -run 'TestFactoryStartup|TestStartupServesWhile|TestStartupFactoryRecovery|TestStartupActivation' -count=1
scripts/test.sh full ./cmd/webbridge ./web/bridge -race -run 'Startup|Activation|Drain' -count=1
```

The new fixture stays blocked until both read surfaces respond. Cancellation and failure leave no live listener or journal lock, and success records readiness only after reconciliation. Commit as `factory-recovery: task 2 — serve before reconciling Factory items`.

## Final verification

Run the shared [integration checks](2026-12-13-stream-reconnect-plan.md#final-verification) after all three plans. During the blocked-observer test, verify pending activation remains visible while static assets and local Factory health answer. After release, verify the same client no longer receives the startup 503.

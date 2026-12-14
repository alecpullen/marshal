# Reconnect silent Studio event streams

**Goal** — Studio recovers when an event connection remains open without delivering data, including while waiting for the first response line.

**Scope and assumptions** — retain the 35-second silence deadline, existing backoff and jitter, 401 and proxy sign-out handling, and replay-gap snapshot refresh. Cancellation belongs to one attempt and must reach both transport implementations and host forwarding. Keep this change inside the Studio client and its tests.

**Base** — `88a965a5ba3757f144b0b222722ffc66332c6f54`. **Design** — [Studio availability](../README.md).

## Contracts

Add this named optional constructor parameter and field to the existing `Request` class in `app/lib/src/client/transport.dart` as part of Task 1.

```dart
this.cancelled,
```

```dart
final Future<void>? cancelled;
```

The caller completes the future normally to stop a streaming operation. Task 2 owns the completer per attempt and completes it on timeout, stop, and final cleanup. Ordinary buffered `Transport.send` calls remain unaffected. `Transport.lines(Request)` keeps its current signature.

## Task 1: Carry streaming cancellation to the network

**Goal** — canceling an event read terminates a pending request or body read, including for a forwarded host.

**Files** — `app/lib/src/client/transport.dart`, `app/lib/src/client/transport_web.dart`, `app/lib/src/client/transport_io.dart`, `app/lib/src/client/relayed_transport.dart`, `app/test/client/transport_web_test.dart`, `app/test/client/transport_io_test.dart`, `app/test/client/relayed_transport_test.dart`.

**Steps**

- [ ] Add tests for cancellation before a response starts and after response headers while a body read is pending. For the browser test, extend the existing browser fetch fixture with the abort signal and an abort-aware promise or body reader. Verify two separate attempts get separate signals. For the native test, use the disposable Unix HTTP fixture, leave the response pending, and require the peer to see the connection close. Verify the relayed request preserves the same cancellation future, as well as the current path, query and headers.
- [ ] Add the field and constructor parameter listed in Contracts. Document that the field is for streaming requests. In `_RelayedTransport._forward`, replace the final two lines of the `Request` constructor with:

  ```dart
      headers: request.headers,
      cancelled: request.cancelled,
    );
  ```

  Keep the preceding constructor arguments. The stub has no concrete transport and needs no change.
- [ ] In `WebTransport.lines` create a fresh `web.AbortController` for an attempt with a cancellation future. Have `_fetch` accept an optional `web.AbortSignal? signal` named argument and set `web.RequestInit.signal` when present. Register cancellation before calling fetch so it covers headers, non-success body reads and the streaming reader. Abort only while the attempt is active, and release a held reader in the existing finally block. Let the normal abort error reach the owner of the attempt. Keep manual redirect handling and the existing line decoder.
- [ ] In `_UnixTransport.lines`, bind cancellation to the attempt's private `HttpClient.close(force: true)` while the attempt is active. Register it before `_open`, keep the existing line decoder and cleanup, and guard against a late cancellation touching a finished attempt. Leave both buffered send implementations on their existing call paths.

**Verify**

```bash
cd app
flutter test test/client/transport_io_test.dart test/client/relayed_transport_test.dart
flutter test --platform chrome test/client/transport_web_test.dart
```

A silent read or fetch ends on cancellation, and the browser still treats an opaque manual redirect as sign-out. Commit as `stream-reconnect: task 1 — carry streaming cancellation to the network`.

On this box, use `CHROME_EXECUTABLE=/usr/bin/chromium-browser timeout 90s flutter test --platform chrome test/client/transport_web_test.dart`. The baseline browser harness reached “Connecting channel for suite” and stalled, matching the failure recorded in `.github/workflows/go-checks.yml`. If that recurs, run `flutter analyze lib/src/client test/client/transport_web_test.dart` and verify cancellation in a browser against the disposable daemon. Intercept its fleet event response with a local test proxy that flushes the connected comment and then withholds bytes without closing the response. Confirm the old network request is canceled and a replacement request reaches the proxy after the silence deadline. Static analysis alone does not satisfy the browser acceptance check.

## Task 2: Retry after silence and resume at a complete event

**Goal** — each silent attempt closes and retries through existing backoff, without swallowing a partially received event.

**Files** — `app/lib/src/client/event_stream.dart`, `app/test/client/event_stream_test.dart`.

**Steps**

- [ ] Extend `ScriptedTransport` to observe request cancellation and end the attempt without requiring test-written data. Replace the current stale/returns-to-live cases with tests for silence before the first line, silence after a heartbeat, and a heartbeat arriving before the deadline. Add cases for reconnect after a truncated event, EOF mid-frame, stop while stalled, stop/start while the old attempt is unwinding, and a terminal 401 from the current attempt. Separately verify that an old attempt's late error cannot stop a replacement run. Use `FakeClock` and deterministic backoff.
- [ ] In `EventStream._consume`, create and own one cancellation completer for the request. Replace the `await for` with a subscription and one attempt-completion future. A line from the current attempt updates contact and is parsed. An error or EOF ends the attempt. Arm `_restartWatchdog` before subscribing and restart it on each received line. Tie each deadline to the attempt and run generation. On expiry of the current deadline, set stale and complete the attempt's cancellation. Register once per attempt so cancellation also completes the attempt locally, then cancel the subscription and handle its cleanup future. Local completion must not depend on a fake or wrapper promptly unwinding its read. The production transports abort their pending network work from Task 1. On `stop()`, invalidate the generation and complete the current attempt before setting stopped. Guard the callbacks against obsolete reads and errors. Clear attempt-owned state on every exit, only if it still belongs to that attempt.
- [ ] In `_run`, recheck run ownership after every awaited consume/backoff and before handling `Unauthorized` or changing state. Current-attempt unauthorized stops immediately. A live stream that times out stays stale through backoff, then enters connecting for the next attempt. Initial silence also retries. Keep the existing cap and jitter, reset backoff on contact and leave snapshot refresh to the existing store state and replay-gap listeners.
- [ ] In `_parse`, store the received ID only in the frame's pending ID. Advance `_lastEventId` in `_flush` only when a complete data frame is emitted. Replay overflow still clears the cursor and emits the gap. Clear the pending ID and payload on attempt exit without flushing an unterminated frame into the next one. A comment still counts as contact without changing the cursor.

**Verify**

```bash
cd app
flutter test test/client/event_stream_test.dart test/model/fleet_store_test.dart
flutter test --platform chrome test/client/transport_web_test.dart
```

Tests must show a second request on silence, no retry after stop or current 401, and replay from the last complete event when the failed attempt carried half a frame. Commit as `stream-reconnect: task 2 — retry after silence and resume at a complete event`.

## Final verification

From the repository root, run:

```bash
scripts/test.sh ci
go vet ./...
CGO_ENABLED=1 go build ./cmd/marshal ./cmd/webbridge
git diff --check
(cd app && flutter analyze && dart format --output=none --set-exit-if-changed lib test)
```

Use the disposable daemon from the startup and shutdown tests for the integrated scenario. Build Studio with `cd app && flutter build web --wasm --base-href / --no-web-resources-cdn --output ../share/marshal/studio` when verifying the browser build, and serve that directory with the fixture's `--studio-dir`. Observe an existing Studio page through a restart, with Factory observation held by the test barrier. Once the replacement binds, Studio assets and Factory health must load, while a submission must receive the startup 503. Release recovery and confirm the page refreshes without a reload. Exercise a silent connection separately from a normal EOF, preferably through the browser's abort-aware test transport. Use temporary daemon state and sockets for all restart checks.

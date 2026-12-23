# Unreliable tests: writers that outlive the fleet, and two sessions on one state

Status: draft for review, 2026-12-23.

## Problem

Tests fail now and then for reasons that have nothing to do with the change under test. Between them they failed
three CI runs of #717, a fourth run failed on another test with the first one's cause, and each failure cost a rerun
of the whole Go job.

1. `TestStartupServesWhileFactoryRecoveryIsBlocked` (`cmd/webbridge`) fails with "TempDir RemoveAll cleanup:
   directory not empty". On main at `6ba82eeaa`, 3 of 243 batches of ten failed. The files left behind are
   `occurrences.json` and `coordinator/v1/watch.json`. The daemon's shutdown closes the fleet, which tells the
   occurrence loop and the coordinator's worker to stop, but it does not wait for them. A pass in progress writes after
    the daemon has said it stopped. The bridge's own tests have the same fault: `TestFactoryHTTPCompletion*` failed 18 of
   795 batches of ten on main, always on `watch.json`. About 400 places in 124 test files build a server, and most of
   those with a state directory start this worker.
2. `TestSendNowComposerRoutesSuspendedAsyncResultsOnce` (`internal/app/tui`) fails with "composer did not open". A
   captured stack shows why. Its fixture opens a session with no access resolver on a state, and the test then opens a
   second session, with one, on the same state. The first session's request forwarder calls `ReconcileAccess`, finds
   no resolver, and settles the access request as failed. When it does that before the key press, the panel closes.

## Decisions

- **D1.** `Fleet.Close` waits for the loops it tells to stop, and for notification deliveries still saving their
  receipts, for at most five seconds. It logs a warning when the time runs out: a stuck pass must not stop the daemon
  from exiting. This is in `Close`, and not in each caller, so that the daemon and every test that closes its fleet
  are covered at once.
- **D1a.** A pass in progress is cancelled when the fleet closes, so the wait is short.
- **D2.** A session that cannot answer an access request keeps failing it. That is deliberate, and it is not changed.
- **D3.** The composer test uses one session for its state, opened with the resolver it needs.

## Non-goals

Retrying tests, raising timeouts, and other unreliable tests.

## Acceptance

Each named test passes 500 times in a row with `GOMAXPROCS=2`, or `GOMAXPROCS=1` for the composer test, on a loaded machine.

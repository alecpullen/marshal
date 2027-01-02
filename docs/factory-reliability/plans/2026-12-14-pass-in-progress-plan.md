# Health shows a pass in progress

**Goal**: factory health distinguishes "no pass has completed yet" from "a pass is running and has been for N minutes", and the Studio tells the person when a pass is taking far longer than a pass should.

**Base**: `c4fa8588fdca142db96d179eaec03b2481490ad2`. **Design**: [Factory reliability](../README.md), finding 2.

**Scope and assumptions**: health reporting only. This plan does not change what a pass does. Plan 1 removes the known cause of a stuck pass, and this plan makes any future one visible.

## Background

`web/bridge/factory_health.go` keeps `lastPassAt`, set by `recordGoodPass` only when a pass completes without failing, and the run loop in `web/bridge/factory_controller.go` calls it after `assessPending` and `tick` return. A pass that never returns leaves `lastPassAt` at its previous value, which is zero after a restart, and `scheduler` still reads `running`. On December 14 a pass was blocked from 01:50 to 02:10 UTC and health looked the same as a healthy host that had not finished its first pass.

## Task 1: the bridge records when a pass started

**Files**: `web/bridge/factory_health.go`, `web/bridge/factory_controller.go`, `web/bridge/contract` (the health type), the regenerated Dart contract, `web/bridge/factory_health_test.go` or a new test file.

- [ ] Write the failing test first. Drive the run loop with an injected clock and a tick that blocks until released. Assert that health reports the pass's start time while it is blocked, and that the start time clears and `lastPassAt` moves when the pass completes.
- [ ] Record the start of each pass under the health lock before the pass begins and clear it when the pass ends, whether the pass succeeded or failed.
- [ ] Add the in-progress start time to the health answer as an optional field, so an older client ignores it.
- [ ] Log one warning when a pass has been running for longer than a threshold, set as a named constant with its reasoning in a comment (several poll intervals). Repeat the warning at most every few minutes while the pass stays blocked, and name what the pass was dispatching if the controller knows it.

## Task 2: the Studio says a pass is stuck

**Files**: the Floor's health handling in `app/lib/src/model/floor_model.dart` and the widget that draws the "factory unwell" state, plus the screen registry fixtures in `app/test/support/screens.dart`.

- [ ] When the in-progress start time is older than the same threshold, show the factory as unwell with a sentence saying the scheduler has been in one pass since a given time and that work is not being started. Use the existing unwell presentation and kit components; read `docs/studio-flutter/design-system.md` first.
- [ ] Add a fixture for this state to the screen registry and the gallery, and model tests for the threshold edge.

## Verify

Run the health and controller tests in `./web/bridge` with a short `TMPDIR`, the contract tests, and `flutter analyze` and `flutter test` in `app/`. Commit each task separately.

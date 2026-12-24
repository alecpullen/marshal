# A pass never waits for an agent slot

**Goal**: the factory's scheduling pass can never deadlock on the host's agent slots, and a host's lane setting can never promise more concurrent work than its slots hold.

**Base**: `c4fa8588fdca142db96d179eaec03b2481490ad2`. **Design**: [Factory reliability](../README.md), finding 2.

**Scope and assumptions**: the bridge only, plus the host-settings answer the Studio already reads. No change to how many slots a host has (`--max-concurrent`) or to the slot type itself in `web/bridge/queue.go`, beyond what is stated here. Interactive and non-factory agents keep waiting for a slot as they do today.

## Background

The scheduler's pass (`FactoryController` run loop and `tick` in `web/bridge/factory_controller.go`) dispatches effects synchronously. The spawn and resume paths take an agent slot with the blocking `slots.acquire(ctx)`: `ResumeFactoryWorkerFresh` and the spawn path in `web/bridge/factory_ownership.go`, and `Fleet.Resume` in `web/bridge/fleet.go`. The pass's context has no deadline. Workers started earlier in the same pass are idle until the pass sends their prompts, so with every slot held a blocked acquire is never released. `factoryLanesNow` caps the stored lane count only at the slot limit, while one item can hold an implementer and one or more reviewers at once.

## Task 1: a factory step that finds no slot stays prepared

**Files**: `web/bridge/factory_ownership.go`, `web/bridge/fleet.go`, `web/bridge/factory_effects.go`, `web/bridge/factory_controller.go`, a new test file `web/bridge/factory_slot_wait_test.go`.

- [ ] Write the failing test first. Build a controller over a fleet with a slot limit of two, two items whose workers take both slots, and a third item whose next effect is a resume. Run one pass and assert that it returns, that the third item's resume is still `prepared` (not `dispatched` and not `uncertain`), and that the two earlier items received their prompts in the same pass. Release a slot and assert that the next pass dispatches the resume.
- [ ] Give the factory spawn and resume paths a non-blocking slot claim (the existing `tryAcquire`) and a distinct "no slot free" error that callers can recognise. Do not change the blocking behaviour for non-factory callers of `Fleet.Resume`; add a factory-only entry or an option instead.
- [ ] In the effect dispatcher, treat "no slot free" as "not dispatched": the effect is left prepared and unjournalled as dispatched, nothing is recorded as uncertain, and the pass moves on. The item's queue entry reports the new waiting reason from task 3.
- [ ] Make sure a drain's admission reservation is not taken for an effect that was not dispatched, so a restart or drain is never held by a step that is only waiting for a slot.

## Task 2: lanes are capped by what items can hold

**Files**: `web/bridge/factory_controller.go` (`effectiveLanes`, `factoryLanesNow`, `factoryHostSettingsState`), `web/bridge/contract` (the host-settings state type), the regenerated `app/lib/src/client/contract.g.dart`, and the Studio's host-settings view model `app/lib/src/model/factory_settings_model.dart`.

- [ ] Define the most workers one item can hold at once from the factory's own rules (an implementer plus the reviewers a round may run), as a named constant with a comment saying where the number comes from.
- [ ] Cap the effective lanes at the slot limit divided by that number, never below one. Keep the stored value unchanged, as `effectiveLanes` already does.
- [ ] Report the reason for the cap in the host-settings answer next to `slotLimit` and `effective`, so a person who stores 16 lanes on a 16-slot host is told it runs fewer and why. Show that sentence in the Studio where the lane setting is edited, using the existing kit components.
- [ ] Tests: the effective lanes for several slot limits, the reason text, and the Studio model reading it.

## Task 3: the queue names the wait

**Files**: `web/bridge/factory_controller.go` (queue derivation, near the waiting reasons `lane`, `need`, `not_alongside`, `disk`, `ci`, `person`, `provider`), `web/bridge/contract`, the Dart contract, `app/lib/src/model/work_item_model.dart` and `app/lib/src/model/queue_model.dart`.

- [ ] Add a waiting reason for an item whose next step waits for an agent slot. Treat it as a scheduler wait in `waitsOnScheduler`.
- [ ] Give it plain wording in the Studio beside the other waiting reasons.
- [ ] Tests on both sides, and regenerate the contract with the dartgen currency test's update flag.

## Verify

Run the new slot-wait test and the existing factory queue, recovery and drain tests in `./web/bridge` with a short `TMPDIR`. Then run `go vet ./web/...`, the contract tests, and `flutter analyze` and `flutter test` in `app/`. Commit each task separately.

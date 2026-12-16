# Subscription usage 4: the factory plans around it

Factory: `key: subscription-usage-4`, `needs: [subscription-usage-2]`, `notAlongside: [multi-host-factory-5]`.

The factory reads a provider's usage before it starts a worker turn on it. A
provider close to a limit holds new turns, without taking lanes, until its
window resets. A limit that is hit pauses the provider until the real reset
instead of a guessed backoff.

- **Design:** [design.md](../design.md), U6.
- **Authored against:** `main` at `91c3eb2d4`, plus plans 1 and 2.
- **Also needs the provider pause** (branch `fix/factory-provider-pause`):
  a provider limit pauses that provider, not each item. If it is not on
  `main` when this plan starts, stop and say so: this plan extends it.
- **Executed as:** one commit per task,
  `subscription-usage-4: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **Starting a worker turn.** `FactoryController.reserveDispatch`
   (`web/bridge/factory_controller.go`, around line 3459) reserves a lane and
   a slot before an effect that runs a worker starts. The lane rules are in
   `web/bridge/factory_lanes.go`: started items take lanes before queued
   ones, by rank.
2. **Why an item waits.** The queue's waiting reasons are computed around
   lines 2520–2600 of `factory_controller.go`, and `contract.FactoryWaiting*`
   (`web/bridge/contract/factory_status.go`) is a closed vocabulary of who has
   the next move: person, worker, checks, forge, need, lane, none.
   `FactoryHold` carries a hold's reason, today only `daemon_update`.
3. **Which provider a turn uses.** An item's routes resolve through the
   factory's defaults (`web/bridge/factory_defaults_view.go`,
   `factoryEffectiveRouting`, and `contract.FactoryEffectiveRouting`), each a
   `<provider>/<model>` reference.
4. **Host settings.** `contract.FactoryHostSettings` holds the lanes, read
   and written at `GET`/`PUT /api/factory/host-settings` with an ETag.
5. **The provider pause.** Read the provider-pause PR for how a limit is
   classified, where the pause is kept, how health reports it, and how a
   paused item's effect is retried and releases its lane.
6. **Usage.** Plan 2's holder gives the newest reading for a provider and
   whether it is fresh, and refreshes at most once a minute.

## Decisions

1. **The pause lasts until the reset.** When the provider pause starts and
   the provider's fresh reading has a window at or above 95% with a reset
   time, the pause ends one minute after that reset (or after the latest
   such reset, if several are full). Otherwise the pause keeps its backoff.
2. **Threshold hold.** Before reserving a lane for a worker turn, the
   factory reads the turn's provider's usage. If a fresh reading has a
   window at or above the host's threshold, the turn does not start:
   - the item holds no lane, and its queue entry says it waits with the hold
     reason `provider_limit`, naming the provider and the reset time;
   - it is reconsidered when the reset passes or a newer reading drops below
     the threshold.
3. **The threshold** is a host setting, `providerLimitPercent`, default 95,
   from 50 to 100. 100 turns the hold off.
4. **Never interrupt.** A running turn is never stopped by a reading. Only
   the start of the next one waits.
5. **No reading, no change.** With no reading or a stale one, the factory
   starts turns exactly as before.
6. **Asking while it matters.** While the factory has a worker turn running
   on a provider with a reader, it asks the holder to refresh each minute
   (plan 2, Decision 3), so the hold sees the window climb.
7. **Health and the Studio.** `GET /api/factory/health` lists providers held
   or paused, with the reason and the time they resume. The Studio's
   existing hold display shows `provider_limit` in words ("Waiting for
   ollama-cloud's limit to reset at 14:00"). Add only the words, no new
   screen.

## Non-goals

- Moving work to another provider or model.
- Changing how many lanes exist.
- Interrupting or shortening running turns.
- Per-item thresholds.

## Contracts

- `contract.FactoryHold` reason vocabulary gains `provider_limit`, with the
  provider and the resume time.
- `contract.FactoryHostSettings` gains `providerLimitPercent`.
- The health answer gains a list of held or paused providers.
- Regenerate the Dart contract.

## Tasks

### Task 1: Pause until the reset

1. Extend the provider pause (Decision 1).
2. Tests: a limit with a full window resetting in 40 minutes pauses for 41;
   with no reading it keeps the backoff; with a stale reading it keeps the
   backoff.

**Verify.** `go test ./web/bridge/... -run 'TestFactory.*Provider' -count=1`

### Task 2: The threshold hold

1. Add the setting (Decision 3) and the check before the lane is reserved
   (Decisions 2, 4, 5 and 6).
2. Tests:
   - at 96% with a threshold of 95, the turn waits with `provider_limit`
     and holds no lane;
   - another item on another provider takes the free lane;
   - after the reset, the item starts;
   - a newer reading at 50% releases it;
   - a running turn is not stopped;
   - a threshold of 100 never holds;
   - no reading never holds.

**Verify.** `go test ./web/bridge/... -run 'TestFactory' -count=1`

### Task 3: Health and words

1. Report held and paused providers in health, and add the hold's words to
   the Studio where holds are shown (Decision 7).
2. Tests: health lists the held provider with its resume time; the Studio's
   hold text names the provider and time.

**Verify.** `go test ./web/bridge/... -run 'TestFactoryHealth' -count=1` and `cd app && flutter analyze && flutter test`

## Verification

1. `go vet ./web/... && go test ./web/bridge/... -count=1`
2. `TestWebIsStdlibOnly` passes; the Dart contract is current.
3. Revert each alone and watch a named test fail: the hold; the lane release
   while held; pause-until-reset; no reading means no change.
4. `cd app && flutter analyze && flutter test`

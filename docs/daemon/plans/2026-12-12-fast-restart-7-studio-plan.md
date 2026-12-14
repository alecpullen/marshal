# Fast restart 7: the Floor shows a restart

Factory: `key: fast-restart-7`, `needs: [fast-restart-3, fast-restart-5, fast-restart-6]`, `notAlongside: []`.

While a host's daemon is restarting, the Floor's Factory health block says so:

- the build it is moving to;
- whether it is a hand-over or a full drain;
- what it is waiting on, and for how long.

For a full drain with worker turns running, the block offers *Pause running
work now*, which asks the drain to yield (plan 5). Host detail shows the agents
still rolling onto the new build (plan 4) and the drain's timing (plan 6).

- **Design:** [fast-restart.md](../fast-restart.md), R8.
- **Authored against:** `main` at `f26ea6d2c`, plus fast-restart plans 3, 5
  and 6 (and 4, if it has landed, for the rolling list).
- **Executed as:** one commit per task, `fast-restart-7: task N — <title>`.
- **Before changing anything under `app/lib/src/ui/`,** read
  `docs/studio-flutter/design-system.md`. It is normative.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **The health block.** `factoryHealthRows`
   (`app/lib/src/model/floor_model.dart:189`) turns the bridge's health into
   `HealthRow`s: a name, one sentence and a short trailing value (line 162).
   Its daemon row today says only "Nothing moves until the daemon restarts."
2. **Held items.** `FactoryStore.isHeld` (`app/lib/src/model/factory_store.dart`,
   around line 137) marks an item whose next step a daemon update holds
   (`held.reason == 'daemon_update'`).
3. **The drain's own surface.** Host detail's `_DaemonUpdate`
   (`app/lib/src/ui/settings/hosts_section.dart:568`) already shows a drain
   and offers *Restart when work finishes* and *Withdraw restart* (lines
   791–795), behind the host's Studio drain control opt-in.
4. **Fixtures.** Screens and their state fixtures are registered in
   `app/test/support/screens.dart`. The Floor is registered there (around
   line 354).
5. **The contract.** Plans 3, 5 and 6 add `kind`, `fullReason`, `yield`,
   blockers marked carried over, and timing to `DrainStatus`. Plan 4 adds
   `rolling` to the daemon status. The Dart types are generated into
   `app/lib/src/client/contract.g.dart`.

## Decisions

1. **The Floor's restart row.** While the host's drain is installing,
   draining or activating, the health block draws one row named "Daemon":
   - **Sentence:** "Restarting to `<version>`", plus:
     - for a hand-over: "agents keep running";
     - for a full drain: "waiting for N running turns" (or the blockers'
       kind);
     - with the full reason, if there is one.
   - **Trailing value:** time waiting.
   - The row replaces today's "Nothing moves until the daemon restarts" while
     a drain is under way. It links to host detail's *Daemon update*.
2. **Pause running work now.**
   - **When shown:** on the restart row, only when all of these hold:
     - the drain is full;
     - it has not already asked for a yield;
     - one or more blockers are factory worker turns;
     - the host enables Studio drain control.
   - **Confirmation:** a sheet says what it does, naming the number of turns:
     each worker stops after its current tool call and carries on with the
     same step on the new build, with no round spent.
   - **Action:** it calls plan 5's route with the drain ID.
   - **After:** the row says "Pausing N turns" until the yield shows in
     status.
   - On a host without the opt-in, the sheet shows the CLI command instead,
     as *Daemon update* does today.
3. **Host detail.** *Daemon update* gains:
   - the kind and full reason;
   - blockers marked "carried over" for a hand-over;
   - the timing: requested, activated, longest blocker;
   - plan 4's rolling list: "N agents moving to `<version>`", each with why
     it is waiting.
4. **Held items.** An item `isHeld` reports keeps its existing waiting
   look. On a hand-over its tooltip says the restart will not interrupt its
   worker.
5. **States.** Every new surface handles loading, empty, stale, error and
   unavailable. An older daemon that reports no `kind` draws today's row and
   no button.

## Non-goals

- Starting a drain from the Floor. That stays in host detail.
- Any control over rolling agents.

## Contracts

No new wire types. This plan reads what plans 3–6 add to `DrainStatus` and the
daemon status, through the generated Dart contract.

## Tasks

1. **The restart row.** Implement Decision 1 in `factoryHealthRows` and the
   Floor's health block.
   - Tests in `app/test/model/floor_model_test.dart`:
     - `restart row names the build, kind and time waiting`;
     - `full drain row names its reason`;
     - `older daemon keeps today's daemon row`.
2. **Pause running work now.** Implement Decision 2 with the kit's `Btn` and
   `Sheet`.
   - Tests:
     - `pause appears only for a full drain with worker turns and the opt-in`;
     - `pause sends the drain ID once`;
     - `pausing state shows until status reports the yield`;
     - `without the opt-in the sheet shows the command`.
3. **Host detail.** Implement Decision 3 in `_DaemonUpdate`.
   - Tests: `hand-over shows carried-over blockers`,
     `timing is shown after activation`, `rolling list names each agent's
     wait`.
4. **Held items and states.** Implement Decisions 4 and 5, and register
   fixtures for each drain state (installing, hand-over draining, full
   draining, yield requested, activating, active with rolling agents, older
   daemon) in `app/test/support/screens.dart`.
5. **Documentation.** Update `docs/daemon/durable-restart-drain.md`
   (*Marshal Studio*) and mark R8 done in `fast-restart.md`.

## Verification

`cd app && flutter test`, including `design_rules_test.dart`,
`tooltips_test.dart`, `states_test.dart`, `overflow_test.dart` and
`boundary_test.dart`. The gallery goldens are regenerated on Linux only, if a
kit component changed.

# A turn that survived a restart reads as running

Factory: `key: surviving-turn-legible`, `needs: []`, `notAlongside: []`.

When a restart leaves a worker's step uncertain but the worker's turn is
still running, the item reads as running and is not counted as needing a
person. Only an uncertain step that cannot be collected asks for one. The
item's status names the worker that is doing the work.

- **Design:** [fast-restart.md](../fast-restart.md), R2 (a turn and its asks
  survive a reconnect).
- **Authored against:** `main` at `e3d92d55d`.
- **Executed as:** one commit per task, `surviving-turn-legible: task N — <title>`.

Read `docs/studio-flutter/design-system.md` before changing anything under
`app/lib/src/ui/`. Re-read every anchor below on `main` before starting:
line numbers move.

## Findings

1. **Seen on strix, 17 December 2026.** A drain restart at 13:38Z cut the
   connection to Factory provider pools' implementer mid-turn. The item
   recorded `recovery` — "factory effect outcome uncertain: context
   canceled" — and the Floor listed it under Needs you, offering recover and
   stop. The worker was still running the turn (`shell.run`, reported by
   `GET /api/agents`), and the effect carried its turn id, its pre-turn
   record and its worker.
2. **The factory already collects such a turn.** `collectWorkerEffect`
   (`web/bridge/factory_recovery.go`) is reached from `reconcile` when the
   worker's runtime is live: it asks `session/turn` in the background and
   completes the effect when the turn ends. Until then the item keeps the
   `recovery` decision the restart wrote, and that decision is what every
   surface reads.
3. **A second gap, same night.** While Self-resolving stops 1 parked a
   stopped worker and resumed its implementer (14:00:42–14:02:58Z), it sat in
   `needs_input` with no decision, which the Floor drew as stopped.
4. **The status names the wrong worker.**
   `GET /api/factory/items/{id}/status` answered `worker: reviewer, parked`
   for Self-resolving stops 1 while its implementer was the one running,
   because it reports the item's last-listed worker.

## Decisions

1. **A collection in flight is not a person's decision.** While the
   factory is collecting a live worker's turn for an uncertain step, the
   item carries no `recovery` decision: its status says it is waiting on its
   worker, with a reason such as "the turn kept running through a restart;
   collecting it". It is not counted in Needs you, and recover and stop
   worker are not offered for it. Stop still is.
2. **If the collection fails,** because the runtime goes away or the agent
   no longer names the turn, the item returns to `recovery` with that reason,
   as it does today.
3. **No decisionless `needs_input`.** An item that parks one worker and
   resumes another holds a state that says it is waiting on the factory, not
   on a person, for the whole hand-over.
4. **The status's worker is the one the current step runs on:** the worker
   of the newest dispatched or uncertain effect, falling back to the last
   listed worker only when no step is in flight.
5. **The Floor draws the new reason** under Running, with no action button,
   using the kit's existing row and status words.

## Non-goals

- Changing when a restart cuts a connection, or how a turn is collected.
- The Studio's own worker-state reading for transcripts; that is its own
  plan (a resumed worker's transcript is live).

## Tasks

1. **The bridge.** Implement decisions 1, 2 and 4, with tests: a restart
   with a live turn records no person decision and collects the turn; a
   collection whose runtime is gone returns to `recovery`; the status names
   the running implementer, not a parked reviewer.
2. **The hand-over.** Implement decision 3, with a test that walks a
   stop-worker, park and resume sequence and asserts the item never reads as
   waiting on a person in between.
3. **The Floor.** Draw the waiting-on-worker reason under Running, with
   fixture states in `app/test/support/screens.dart`, and check the Needs you
   count excludes it.

## Verification

- `go test ./web/bridge/...`, `TestWebIsStdlibOnly`, and
  `cd app && flutter analyze && flutter test`.
- On strix, a drain restart while an implementer runs a long command leaves
  the item under Running, not Needs you, and it moves on by itself when the
  turn ends.

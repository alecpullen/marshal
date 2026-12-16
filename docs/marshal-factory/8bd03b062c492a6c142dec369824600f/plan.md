# A resumed worker's transcript is live

Factory: `key: resumed-worker-transcript`, `needs: []`, `notAlongside: []`.

A factory worker that was parked and then resumed is shown as working, and
its transcript modal shows the live session rather than the stored one
labelled "Parked — not live".

- **Authored against:** `main` at `e3d92d55d`.
- **Executed as:** one commit per task, `resumed-worker-transcript: task N — <title>`.

Read `docs/studio-flutter/design-system.md` before changing anything under
`app/lib/src/ui/`. Re-read every anchor below on `main` before starting:
line numbers move.

## Findings

1. **Seen on strix, 17 December 2026.** Factory queue page 3's implementer
   was parked at 13:24Z, resumed at 13:45Z, and was running `file.edit` at
   13:54Z. The bridge's item record had the worker unparked with an
   `implement` effect `dispatched`, and
   `GET /api/factory/workers/{id}/transcript` answered `state: live`. The
   Floor's row said Implementing, but the item's transcript modal, after a
   reload, showed the previous round's final report under "Parked — not
   live".
2. **The cause.** `workerStateOf` in `app/lib/src/model/work_item_model.dart`
   answers parked when the worker record says parked, and otherwise reads
   only the status of the effect that spawned the worker
   (`spawnEffectID`). A resumed worker's spawn effect completed long ago,
   so it reads as finished. The transcript modal in
   `app/lib/src/ui/shell/shell.dart` (`_openFloorTranscriptModal`, through
   `_factoryWorkerOn`) treats parked, finished and failed as "stored" and
   shows `ParkedTranscriptBody`.
3. **Other readers.** `workerStateOf` also feeds the rack
   (`app/lib/src/model/rack_model.dart`), the work item's worker list, and
   the shell's worker status words, so they mislabel a resumed worker the
   same way.
4. **What the record has.** Each effect carries its kind, status and
   `workerRole`, and the item lists its workers in order with `parked`. A
   resume is journalled as a `resume` effect followed by the step it resumes
   (`implement` or `review`).

## Decisions

1. **A worker's state comes from its latest effect, not its first.** For a
   worker that is not parked, read the newest effect that belongs to it: its
   role's newest `implement`, `review`, `resume` or `spawn` effect after its
   spawn. Dispatched is working; completed with an error or a failed report
   is failed; completed otherwise is finished; anything else is unknown, as
   today. A parked worker is still parked.
2. **The live read wins.** If the modal opens the stored body and the
   bridge's transcript route answers `live`, the modal switches to the live
   session instead of keeping a stored body it read earlier.
3. **One function.** Every reader keeps calling `workerStateOf`; the fix is
   in that one place, plus the modal's fallback.

## Non-goals

- Any bridge change: the record and the transcript route are already right.
- Changing how a parked worker's stored transcript is read.

## Tasks

1. **The state.** Change `workerStateOf` as decision 1 says. Add model tests
   for a worker spawned and working, spawned then finished, parked, and
   parked then resumed with its step dispatched, completed and failed.
2. **The modal.** Make the transcript modal follow decision 2, with a test
   that a worker the record calls finished but the route calls live shows
   the live body.
3. **The other readers.** Check the rack, the worker list and the status
   words with a resumed-worker fixture, registered in
   `app/test/support/screens.dart` where a screen draws it.

## Verification

- `cd app && flutter analyze && flutter test`.
- On strix, open the transcript of an item whose implementer has been
  resumed and is working: it shows the live session, not "Parked — not
  live".

# A restart before a worker is prompted does not stop the item

## What happened

On 2026-12-23 at 08:09:26 the daemon was restarted for a deploy. The review of #743
was running its OCR pass, and the reviewer had not been prompted yet. The item
stopped with `worker_failed`, "factory effect refused before dispatch: context
canceled", and waited 15 minutes for a person to press Retry.

Three things came together:

1. The factory's context comes from the process's signal context
   (`cmd/webbridge/main.go`), so a stop signal cancels a running step at once.
   `FactoryController.Quiesce`, which marks the controller as closing, runs later.
   The step's error is therefore settled as an ordinary failure.
2. `factoryWorkers.Execute` calls every failure before the prompt "refused", which
   the controller treats as a confirmed failure of the worker.
3. The OCR run was journalled as `unavailable`, `cancelled`. After the retry the new
   review took that run over, so the review went on without OCR.

A step that is cancelled after its prompt was sent is not affected: it is journalled
as uncertain, and the next daemon collects the turn.

## Decisions

- **D1.** A worker turn (implement, describe, review, or a continuation) whose context
  is cancelled before its prompt is sent was not started. It is settled the way a turn
  refused by a draining process is: the same step goes back to prepared, no round is
  used, no question is asked, and the next daemon sends it.
- **D2.** This is settled even when the controller is already closing. Otherwise the
  step stays dispatched, and the shutdown pass turns it into a recovery question.
- **D3.** An OCR run that was cancelled is not evidence, and is not reused. The next
  review step on the round runs OCR again. Every other settled result, `interrupted`
  included, is still reused, so paid work that finished is never repeated.
- **D4.** A cancellation after the prompt was sent keeps today's behaviour.

## Not in scope

The order of the daemon's shutdown, effects that are not worker turns, and keeping an
OCR pass alive across a restart.

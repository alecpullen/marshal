# A failed check is confirmed on today's target, not a stale merge

Factory: `key: fresh-ci-run`, `needs: []`, `notAlongside: []`.

When the factory confirms a failed check by running it again, the run it gets
tests the item's head merged with the target branch as it is now. A check
whose run was made against an older target is never re-run in place: the
factory asks for a fresh run, and a repair is never sent for a failure only
an old merge had.

- **Design:** "Rounds that count", D6 (*A CI failure is confirmed before it
  costs a round*): a failed check is re-run once, through the forge, before
  the item is sent back for it, and a failure the target's head also has is
  the target's. The design lives with its item:
  `docs/marshal-factory/b337aa58c3671e89ccd0c0ae9ad2bf37/spec.md`.
- **Authored against:** `main` at `550329778`.
- **Executed as:** one commit per task, `fresh-ci-run: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **Seen on strix, 17 December 2026: Native apps 5 (pull request #472).**
   Its only failing check, *App tests and Studio build*, was GitHub Actions
   run 49562583885, created on 15 December for head `8bed11a29`. The factory
   re-ran it through `rerun-failed-jobs` round after round: by 16 December it
   was on attempt 8. Every attempt failed `app/test/client/requests_test.dart`
   ("every client request is recorded"): the recorded
   `web/bridge/testdata/studio_requests.json` did not match the client.
2. **The failure was main's, at the time of the run.** The branch touches
   neither the record nor the client. Main's own run for `d76cfd651`
   (#535, 16 December) failed the same way, and main has since passed. The
   branch merges cleanly with current main.
3. **A GitHub re-run does not re-merge.** A `pull_request` run tests the merge
   commit GitHub made when the run's event fired; re-running it, whole or
   failed jobs only, tests that same merge commit. So every re-run of run
   49562583885 tested the 15 December main.
4. **Why the factory's guards missed it.**
   - The target-failure check (D6's second rule, `factorySharedFailedChecks`
     in `factoryRoundConfirmFailedCI`, `web/bridge/factory_controller.go`)
     compares with the target's *current* head, which passes, so the failure
     was taken as the item's.
   - Each repair round ran the test on the branch, where it passes, and
     changed nothing ("repair did not change the tracked tree"), so the head
     never moved, no fresh run was made, and the next round re-ran the same
     run again. The item stopped for `no_progress` with its rounds spent.
5. **Where re-runs are asked for.** `ReRunFactoryCheck`
   (`web/bridge/forge_github_factory.go`) posts to the run's
   `rerun-failed-jobs`, or re-requests a check run by id.

## Decisions

1. **A run knows what it tested.** When the factory observes a failed check
   whose run is a `pull_request` run, it records the base the run merged
   with: the run's merge commit's first parent, or the pull request's base
   SHA at the run's creation where the forge offers it. A forge that cannot
   say is treated as decision 2's stale case.
2. **A stale run is never re-run in place.** When the base a failed run
   merged with is not the target's current head, D6's confirmation asks for a
   fresh run instead of a re-run. On GitHub that is a new `pull_request`
   event for the same head — the forge adapter chooses the means (for
   example updating the branch with the target when it merges cleanly, which
   the item's next round would have to do anyway); the means and its effect
   on the item's head are written in the adapter and journalled like any
   push. A run on the current target is re-run in place, as today.
3. **A repair is told what the run tested.** A repair sent for a failed check
   names the base the failing run merged with. When that is not the target's
   current head, the prompt says so and tells the implementer to merge the
   target and reproduce on the merge before changing code.
4. **No round is spent on an old merge.** A round whose only failing checks
   ran against an older target costs no repair allowance (the "Rounds that
   count" kinds), and a `no_progress` stop does not follow from it.

## Non-goals

- Forges other than GitHub, beyond keeping the adapter seam honest: an
  adapter that cannot tell what a run tested says so.
- Changing the re-run-once rule for a run on the current target.

## Tasks

1. **Record a run's base** (decision 1), with forge fixtures for a
   `pull_request` run and for a forge that cannot say.
2. **Fresh run for a stale failure** (decision 2), with a test replaying
   Native apps 5: a failure on a run against an older target, the target now
   passing, and the factory asking for a fresh run, not a re-run.
3. **Tell the repair** (decision 3), with a prompt test.
4. **No round for an old merge** (decision 4), with a test that the round's
   cost and the `no_progress` stop follow it.

## Verification

- `go test ./web/bridge/...` and `TestWebIsStdlibOnly`.
- On a running factory: an item whose failing check ran against a main that
  has since been fixed gets a fresh run on current main, not another attempt
  of the old run.

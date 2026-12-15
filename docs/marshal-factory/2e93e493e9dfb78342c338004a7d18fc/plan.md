# CI speed 3: review while CI runs

Factory: `key: ci-speed-3`, `needs: []`, `notAlongside: [ci-speed-4, factory-journal-size-3]`.

When the factory pushes a round, it starts the reviewer on that head at once,
instead of waiting for CI to finish. The repair turn still waits for both the
review and CI, and gets both. A round is ready only when both pass, as today.

- **Design:** [design.md](../design.md), C3.
- **Authored against:** `main` at `3b01a687c`.
- **Executed as:** one commit per task, `ci-speed-3: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move. The
factory lane-priority fix (branch `fix/factory-lane-priority`) changes how a
reviewer spawn gets a lane. If it has merged, build on it.

## Findings

1. **The order today.** In `AdvanceFactory`
   (`web/bridge/factory_controller.go:475`), after an implementer park that
   follows a published round (around line 866):
   - the round's CI evidence is copied from the observation (line 880);
   - while CI is `waiting`, the item stays `checking` and nothing is derived;
   - when CI is `passed` or `failed`, the derivation spawns the reviewer
     (`kind = "spawn"`, `role = "reviewer"`), or goes to `set_ready` when a
     carried review still applies (`factoryReviewCarried`).
2. **After the review.** The reviewer's report goes on the round. A clear
   review with CI passed goes to `set_ready`. Otherwise the implementer
   resumes into a repair.
   - `factoryRoundCIState` (line 19) and `factoryRoundReviewClears`
     (line 1514) decide this.
   - `BuildFactoryRepairPrompt` (`web/bridge/factory_prompts.go:687`) writes
     both the "CI failure" lines (with each failed check's log tail) and the
     review findings.
3. **The reviewer does not read CI.** Its prompt is built from the round's
   diff and the plan. Confirm by reading the reviewer prompt builder before
   changing anything. If it does read CI, the reviewer must wait for CI, and
   this plan stops at that finding.
4. **Lanes.** A reviewer spawn is a lane effect (`factoryLaneEffects`).

## Decisions

1. **Spawn the reviewer at publish.** After an implementer park that follows
   a published round, the derivation spawns the reviewer whether CI is
   waiting, passed or failed. A carried review still goes straight to its
   CI-dependent next step, as today.
2. **After the review, wait for CI.** When the reviewer has reported and CI is
   still waiting, the item stays `checking`, waiting on checks. When CI then
   reports:
   - **both clear:** `set_ready`;
   - **anything else:** the implementer resumes into one repair with both
     the review findings and the CI failures, as today.
3. **CI that finishes first.** If CI fails before the review reports, the
   factory still waits for the review, then repairs once with both. It does
   not start a repair on CI alone, because a second repair would follow the
   review.
4. **A new head during review.** If the head the reviewer is reading changes,
   for example after a restack, the review is of the old head. The existing
   rule that a review applies to its head decides whether it carries.
5. **Status.** While the reviewer runs with CI pending, the item reports both:
   reviewing, and checks running. The Studio's stage strip and the item's
   waiting line show both.

## Non-goals

- Giving the reviewer CI results.
- Merging before CI passes.

## Contracts

No wire changes, unless the derived status needs a value for "reviewing while
checks run". If so, add it to the contract and regenerate the Dart contract.

## Tasks

1. **Confirm Finding 3** and record it in the first commit's message.
2. **Spawn at publish.** Implement Decision 1.
   - Tests: `TestReviewerSpawnsWhileCIIsWaiting`,
     `TestCarriedReviewStillWaitsForCI`.
3. **Join on CI.** Implement Decisions 2 and 3.
   - Tests: `TestClearReviewWaitsForCIThenReady`,
     `TestFailedCIAfterAClearReviewRepairs`,
     `TestCIFailureBeforeReviewWaitsForTheReviewAndRepairsOnce`,
     `TestRepairPromptCarriesBothReviewAndCI`.
4. **A new head during review.** Implement Decision 4.
   - Test: `TestReviewOfAnOlderHeadDoesNotClearTheNewHead`.
5. **Status and the Studio.** Implement Decision 5, with a widget test and a
   fixture in `app/test/support/screens.dart` if the Studio changes.
6. **Documentation.** Update the factory spec's round sequence
   (`docs/studio-fleet-factory/factory-queue-spec.md` or the spec that
   describes the round, whichever holds it) and mark C3 done in
   `docs/ci-speed/design.md`.

## Verification

`CGO_ENABLED=1 go test ./web/bridge/...`, `go vet ./web/...`, `gofmt -l web`,
and `cd app && flutter test` if the Studio changed.

# Factory self-resolving stops — plan

**Factory key** `factory-self-resolving-stops`
**Needs** None. **Not alongside** `factory-restack-merged-branch`, `factory-worker-exit` (shared recovery/restack code; serialize).
**Spec** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Authored against** `main` at `8ec61347e`; resubmitted against `main` at `866ce67b3` (2026-12-22).
**Executed as** one commit per task, `factory-self-resolving-stops: task N — <title>`.

**Goal** The factory stops for a person only when a person's judgement is needed:
request-ceiling failures retry, non-convergence means repeated findings, need
conflicts wait while a need can still move, and scratch files never block a rebase.

Read AGENTS.md and docs/ARCHITECTURE.md first. Re-read each anchor on your base.

## Task 0 — start from the finished branch (resubmission)

This plan was implemented once, by factory item `f84a080e` (PR #670), whose
review was hung by a delegated-recovery bug and whose item then stopped. The
stop is final in the factory, so this item carries the work on. Tasks 1–5 are
already done on that branch; do not write them again.

1. `git fetch origin marshal/factory/f84a080e5cd2e8881208afb282b3b01e` and
   merge it into this item's branch (`git merge --no-ff FETCH_HEAD`). Its five
   commits are `factory-self-resolving-stops: task 1 … task 5` (head
   `08aefbf77`).
2. Merge `origin/main` too. One conflict is expected, in
   `web/bridge/factory_git.go`: main has since landed restack merges (#669),
   publish never rewinds (#684) and the store/journal changes. Keep both
   sides' behaviour: main's `pushRefAt` rewind refusal and restack merge path,
   and Task 4's scratch exclusion from rebases. Re-read Task 4 below before
   resolving.
3. Read each task below and confirm the branch implements it on the new base;
   fix only what the merge broke or what no longer compiles against main.
4. Commit as `factory-self-resolving-stops: task 0 — resume from #670 on main`.

**Verify:** `gofmt -l web/ | (! grep .)`, `go vet ./web/...`,
`go test ./web/bridge/... -count=1`. `TestCompletionBatchNextPassIsNotPacedByThePollDelay`
is flaky on main (about 14 in 100); rerun it alone before treating it as yours.

## Global constraints

- `web/` is standard library only. Journals replay byte-stable; parked items keep
  their decisions. Additive wire change only if R3 needs a waiting reason.
- Tests use `testenv.Run`, injected clocks, fake workers/hosts, temp git repos.

## Task 1 — request ceiling is a stall (R1)

- `web/bridge/factory_workers.go` `factoryStreamStalled`: add the agent's
  request-ceiling marker (find the exact wording at its source under
  `internal/agent` / `internal/llm`; match "request ceiling exceeded").
- Confirm the `factory_controller.go` path at `factoryStreamStalled(runErr)`
  (~7639) and `settleStreamStalled` budget apply; exhausted → `worker_failed`
  with the ceiling setting named.
- Tests in `factory_workers_test.go` / controller tests.

## Task 2 — convergence compares findings (R2)

- `factoryReviewsNotConverging` (`factory_controller.go` ~3476): require the
  newest review's sending-back findings to repeat earlier ones in the window
  (reuse the repeat detection behind `factoryFindingSendsBack`). Skip reviews
  that follow a conflict-merge round when their findings concern only the PR
  description. Keep `factoryNotConvergingReason` text format for real stops.
- Tests: distinct 1,1,1 → no stop; repeated → stop; description-only after
  merge round → ignored.

## Task 3 — need conflicts wait on movable needs (R3)

- Where `need_conflict` is decided (`factory_controller.go` ~1719, ~1763, ~3908,
  ~3920): if any conflicting need is unmerged and in a factory-owned active
  state, do not raise a decision; journal an event (e.g. `need_conflict_waiting`)
  and leave the item queued/waiting; retry stacking when a need's head or merge
  state changes (extend the gate near ~6457 that already withdraws the question).
- Raise the question only when every conflicting need is settled.
- Tests for each path; existing `need_conflict_resolved` tests still pass.

## Task 4 — scratch never blocks a rebase (R4)

- `factory_git.go` `Restack` and the target-merge path: before the rebase/merge,
  remove untracked, ignored files under `.gotmp/` only (`git clean -fdX -- .gotmp`
  or equivalent), after the clean-checkout check.
- Test with a temp repo reproducing ML-04's shape.

## Task 5 — docs

- Update the factory docs where decisions/stops are listed.

## Review focus

- No stop that needs a person is silently removed; each change narrows a stop
  to cases with a real decision.
- Retry budgets stay bounded across restarts.

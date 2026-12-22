# Factory self-resolving stops — plan

**Factory key** `factory-self-resolving-stops`
**Needs** None. **Not alongside** `factory-restack-merged-branch`, `factory-worker-exit` (shared recovery/restack code; serialize).
**Spec** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Authored against** `main` at `8ec61347e`.
**Executed as** one commit per task, `factory-self-resolving-stops: task N — <title>`.

**Goal** The factory stops for a person only when a person's judgement is needed:
request-ceiling failures retry, non-convergence means repeated findings, need
conflicts wait while a need can still move, and scratch files never block a rebase.

Read AGENTS.md and docs/ARCHITECTURE.md first. Re-read each anchor on your base.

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

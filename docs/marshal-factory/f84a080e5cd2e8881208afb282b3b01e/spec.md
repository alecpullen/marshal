# Factory self-resolving stops — spec

## Problem

On 2026-12-21 three items sat in `needs_input` with nothing a person could
usefully decide; each was cleared by a mechanical command anyone could have
sent. A stop is for a person only when a person's judgement changes the outcome.

1. **Request ceiling parks as uncertain.** "Factory queue parallelism 4"
   (`8f6a931c…`) parked twice (12-20 11:10Z, 12-21 07:20Z) on
   `turn failed: request ceiling exceeded: no completion from <model> within 15m0s
   (stream was active)`. `factoryStreamStalled` (`web/bridge/factory_workers.go`)
   does not recognise the phrase, so the effect goes uncertain and asks for
   recovery. A bare `reconcile` settled it at once. The turn's failure is a
   definite answer from the agent, not an unknown outcome.
2. **`not_converging` counts, it does not compare.** "Unified usage tracking —
   Studio plan" (`27878d61…`) stopped with "per review: 0, 0, 1, 1, 1".
   `factoryReviewsNotConverging` (`factory_controller.go`) fires when the
   findings count over the last `factoryConvergenceWindow` reviews never drops.
   The three findings were all different: two "the description is stale" after
   conflict-merge rounds pulled main's changes into the diff, then one concrete
   code bug. Nothing repeated; a repair round was the only sensible next step.
3. **`need_conflict` asks a person while the factory will answer it.**
   "Integrate the coordinator's own work plan and agents" (`4a749b3b…`) asks
   "resolve it in one of them, or drop a need" while one need (Connect work cards)
   is still being implemented. The controller already withdraws the question
   once every need merges (`need_conflict_resolved`); until then the person is
   shown a question whose expected answer is "wait".
4. **Untracked scratch blocks a restack.** ML-04's restack failed before it
   started: replaying a commit that once tracked `.gotmp/*.log` would overwrite
   those untracked files. (Covered for classification by
   `factory-restack-merged-branch`; this spec covers removing the cause.)

## Requirements

- R1 A worker turn that fails with the agent's request-ceiling error is treated as
  a stall: re-dispatched through `settleStreamStalled` within the existing
  `factoryStallRetryLimit`, resuming from its checkpoint. Past the budget it is a
  definite `worker_failed` naming the ceiling and `agent.request_ceiling_seconds`,
  never an uncertain recovery.
- R2 `not_converging` fires only when the newest review's should-fix/blocking
  findings substantially repeat the earlier ones in the window (same path and
  overlapping title/body, using the existing finding-repeat machinery
  `factoryFindingSendsBack`/`Repeat` if it fits), not on counts alone. A review
  that follows a conflict-merge round (target merge or restack repair) does not
  count toward the window when its findings are only about the description.
- R3 A need conflict where at least one conflicting need is unmerged and still
  owned by the factory (queued/implementing/reviewing/repairing/checking) is not
  a `needs_input` question: the item waits in a non-person state (e.g. `queued`
  with a waiting-on-needs reason surfaced as today's need waits), and stacking is
  tried again when a need's head moves or merges. Only when the conflicting needs
  are all settled (merged, stopped or closed) and the conflict persists does it
  become a question, with the existing `drop_need` offer.
- R4 Before a restack or target merge, the factory removes untracked files under
  the factory's own scratch paths (`.gotmp/`) from the checkout, or the rebase
  is run so untracked scratch cannot block it; never touch other untracked files.
- R5 Journals replay unchanged; old decisions already parked stay as they are; no
  wire or stored-field change unless the waiting reason needs one (then additive).

## Acceptance

- A fake worker turn failing with the ceiling text is retried, then after the
  budget is `worker_failed` with no recovery decision.
- Reviews with counts 1,1,1 and distinct findings do not stop; the same finding
  three times does. Description-only findings after a conflict-merge round don't
  count.
- A stack conflict with an unmerged factory-owned need leaves the item waiting,
  not `needs_input`; it stacks when the need merges; it asks once all needs are
  settled and still conflict.
- A restack over a checkout with untracked `.gotmp/x.log` that an older branch
  commit tracked completes (or reports real conflicts).

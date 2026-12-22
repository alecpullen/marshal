# Factory restack of a branch that merged its base — plan

**Factory key** `factory-restack-merged-branch`
**Needs** None. **Not alongside** `factory-worker-exit` (both touch factory recovery; serialize).
**Spec** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Authored against** `main` at `8ec61347e` (#667).
**Executed as** one commit per task, `factory-restack-merged-branch: task N — <title>`.

**Goal** A restack never parks an item as "uncertain" for an ordinary rebase
failure, and never rebases a branch that already merged its base: both go to the
implementer as a merge with the real conflict paths.

Read AGENTS.md and docs/ARCHITECTURE.md first. Re-read each anchor on your base.

## Global constraints

- `web/` is standard library only; no wire or stored-field change; old journals
  replay byte-stable; already-journalled texts unchanged.
- Tests use `testenv.Run`, real temp git repos for git behaviour, fakes for the
  controller. Never enable live-credential tests.

## Task 1 — merged branches take the merge path (R1)

- `web/bridge/factory_git.go` `(*factoryGit).Restack`: after the
  `merge-base --is-ancestor` check, test `git rev-list --merges --count
  oldBase..HEAD`. Non-zero → `return g.restackOffBase(ctx, dir, oldBase, newBase)`
  (or a sibling error type if the off-base reason text would mislead; reuse
  `factoryRestackOffBase` handling in `factory_recovery.go` /
  `factory_controller.go` so the implementer gets `factoryRestackConflict`).
- Peer host (`factory_host_peer.go` Restack) goes through the same code; confirm.
- Tests (`factory_git_test.go`): the acceptance branch shape from the spec;
  a linear branch still rebases as today.

## Task 2 — classify a failed rebase at once (R2, R3)

- Capture git stderr for the rebase (bounded tail, masked with the existing
  redaction helper used for factory git errors) and wrap it into the returned
  error.
- When unmerged paths are empty after the abort: re-read `g.state`; if clean, on
  `item.Branch` and `head` equals the pre-rebase head, fall back to
  `restackOffBase` (merge-tree paths) so the item goes to the implementer.
  Otherwise return the wrapped error (uncertain, as today).
- Controller: confirm the off-base result settles the effect as completed-with-
  conflicts, not uncertain (`settleRestackOffBase`, `factoryRestackRefusedOffBase`).
- Tests: fake/injected git failing exit 1 with no unmerged paths and unchanged
  head → implementer merge, no recovery decision; moved head → uncertain with
  stderr tail in the reason.

## Task 3 — docs

- Note the behaviour in the factory docs section that describes restack.

## Review focus

- No path rebases a branch with merges; no ordinary rebase failure parks an item.
- Stderr in decisions is bounded and masked.

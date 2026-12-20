# Stacked early start: branch children once Round 1 publishes

**Factory key** `factory-queue-parallelism-3-stacked-early-start`
**Authored against** `origin/main` at `29ded43f3`.
**Depends on** PR #611 and PR #616 (already merged on `main`).

## Problem

Serial dependency chains (such as `46f1802d → 1d6849b9 → 2c97abc1 → 4a749b3b →
1a856697`) currently serialize end-to-end across implementation, CI, review,
repair, and human merge. A child item waits in `queued` even after its parent
already has a clean, published Round 1 PR branch.

Marshal already implements stacked items (`factoryStackNeed` in
`web/bridge/factory_stack.go`) and restacking (`factoryRestackDue`), and PR #611
+ #616 fixed the unclean-restack and moved-base loops.

## Decisions

### D1 — Start a child once every `need` has published Round 1 cleanly

A `need` edge is **start-satisfied** when either:
1. the need is `closed` (merged), **or**
2. the need has completed Round 1 with a clean published PR head
   (`len(need.Rounds) >= 1`, `need.Rounds[0].HeadSHA != ""`, a confirmed clean
   `publish` effect exists for that head, and the need's PR is `open`),
   **regardless of whether CI is green or still running**.

### D2 — Preserve hard merge-gating

- `set_ready` and merge actions continue to require every `need` to be merged
  (or explicitly dropped via `drop_need`).
- A child stacked on an unmerged parent PR still targets the parent's branch
  (or integration base for multi-need items) and automatically restacks when the
  parent pushes a repair round.

### D3 — Bound restack churn and opt-out per item

- Add a config/host toggle `stackedEarlyStart` (default `true` once proven; can
  be disabled per submission with `earlyStart: false` for risky refactors).
- If a parent's Round 1 is **not** published yet, or if the parent is in
  `needs_input` before Round 1 publishes, the child stays `queued`.
- Reuse the existing `factoryStackNeed` / `factoryRestackDue` /
  `factoryRestackUncleanPending` machinery — no second stacking path.

## Constraints

- `web/` stays standard library only.
- Regenerate `app/lib/src/client/contract.g.dart` if `FactoryConfig` changes.
- Old journals remain byte-stable (`omitempty` on new config fields).
- Never start a child from a dirty or unpublished parent commit.

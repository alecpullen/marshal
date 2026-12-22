# Factory auto-settle — spec

## Scope note

Most mechanical stops are already being fixed elsewhere:
- `factory-collect-ended-turn` (#667, merged): a restart-collected turn with no
  report.
- `factory-worker-exit` (#668, merged): a step lost to a worker that died.
- `factory-restack-merged-branch`: rebase failures.
- `factory-self-resolving-stops`: request ceiling, finding-identity
  convergence, need conflicts that are still waiting, scratch files.
- `factory-worker-tmp`: disk full.

This spec covers only what those leave: the general fallback for an
**uncertain** effect, and making every automatic action visible.

## Problem

An effect journalled `uncertain` always becomes a `recovery` decision for a
person. On 2026-12-21 all four such decisions we handled (ML-04 describe once and
restack twice, parallelism 4 once) were settled by the
person sending `reconcile`, the "Check again" button, with no judgement
involved. When reconcile can prove an outcome, the factory can run it itself
first.

## Requirements

- R1 Thirty seconds after a `recovery` decision is raised, so a worker that is
  still finishing can settle first, the controller runs one automatic
  reconcile (`FactoryController.reconcile` with attest=false). If it settles
  the effect, the decision clears without a person. If not, the decision stays,
  and its reason says "Checked again automatically at <time>: …".
- R1a It never runs for the shutdown path (`factoryShutdownUnconfirmed`,
  raised while the daemon is draining). That is settled by the restart
  recovery after the next start. It also never runs for a decision a reconcile
  fallback raises directly in `recovering` or `stopping`: only a decision
  already in `needs_input` is checked, and the others wait for the person
  until the fallback settles the effect.
- R2 It runs at most once per effect, and the attempt is journalled (an event
  `auto_reconcile` with its result), so restarts don't repeat it.
- R3 Every automatic action the factory takes in place of a person — this
  reconcile, the stall retries, `need_conflict_resolved` and the self-resolving
  stops' actions — carries `auto: true` on its history event (an additive field)
  so the Studio timeline can mark it, for example "automatically".
- R4 A project setting, `factoryDefaults.autoSettle` (default on), turns R1 off.
- R5 Journals replay unchanged.

## Acceptance

- An uncertain effect that reconcile can prove is settled with no decision, and
  journals `auto_reconcile`.
- One it can't prove raises the decision once, with the automatic-check text.
- After a restart there's no second automatic reconcile.
- Timeline events for automatic actions carry `auto`.

# Factory queue parallelism — specs, plans, and authoring guidance

A 5-part series to keep more Factory work running in parallel instead of
stalling behind single blocked roots or coarse `notAlongside` holds. Authored
against `origin/main` at `29ded43f3`.

## Plans (in recommended execution order)

| # | Key | Spec | Plan | Needs |
| --- | --- | --- | --- | --- |
| 1 | `factory-queue-parallelism-1-blast-radius` | [01-blocker-blast-radius-spec.md](01-blocker-blast-radius-spec.md) | [01-blocker-blast-radius-plan.md](01-blocker-blast-radius-plan.md) | None |
| 2 | `factory-queue-parallelism-2-not-alongside-wait` | [02-not-alongside-wait-release-spec.md](02-not-alongside-wait-release-spec.md) | [02-not-alongside-wait-release-plan.md](02-not-alongside-wait-release-plan.md) | None |
| 3 | `factory-queue-parallelism-3-stacked-early-start` | [03-stacked-early-start-spec.md](03-stacked-early-start-spec.md) | [03-stacked-early-start-plan.md](03-stacked-early-start-plan.md) | None (uses PR #611 + #616) |
| 4 | `factory-queue-parallelism-4-path-leases` | [04-path-scoped-leases-spec.md](04-path-scoped-leases-spec.md) | [04-path-scoped-leases-plan.md](04-path-scoped-leases-plan.md) | Plan 2 |
| 5 | `factory-queue-parallelism-5-idle-backfill` | [05-idle-slot-backfill-spec.md](05-idle-slot-backfill-spec.md) | [05-idle-slot-backfill-plan.md](05-idle-slot-backfill-plan.md) | None |

Plans **1, 2, 3, and 5** have no code dependencies on each other and can be
submitted immediately (mark Plan 2 and Plan 4 `notAlongside` since both touch
`factory_queue_context.go`).

## Authoring flatter dependency graphs (item #5 from our review)

When splitting a large feature into multiple Factory plans:

1. **Fan out from a shared contract commit** instead of building serial chains
   (`A → B → C → D`). Land types/interfaces/wire schema first as one small plan,
   then make all feature plans depend only on that contract plan.
2. **Only add `needs` when B cannot compile or pass tests without A.** If B
   merely touches a similar area or benefits from A's UI later, omit `needs` and
   use `touches` path globs (Plan 4) or `notAlongside` (Plan 2).
3. **Prefer keeping 2–3 approved zero-dependency items in the queue** (docs,
   copy polish, isolated tests, standalone bugfixes) so Plan 5's backfill lane
   always has useful work while longer chains wait on CI or human input.
4. **Watch the blast radius** (Plan 1): if a single item shows
   `Blocking N queued items`, prioritize unblocking it before approving more
   downstream plans.

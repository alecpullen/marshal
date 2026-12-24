# Priority routing 4: an order for each priority: implementation plan

**Goal.** A pool can say which providers high, normal and low work try, and in what order, and a turn's reason names the
provider that had no room.

**Spec.** `docs/priority-routing/feature-spec.md` (R15 to R19).

**Base commit.** `bde0e14d5` on `main`, with "Priority routing 1" and "Priority routing 2" merged. Every name marked
*(plan 1)* or *(plan 2)* below comes from them: read it on the merged code first.

**Non-goals.** Any Studio screen: they are built outside the factory. Changing what an approval freezes. External agents
in a pool.

**Assumptions.**

- `factoryPlanPoolRoutes` *(plan 1)* in `web/bridge/factory_provider_choice.go` turns an approval's routes, the budgets,
  the tier and `waitForFullSpeed` into the ordered attempts. For normal and low it lists the unlimited full-speed
  attempts, then the metered ones, then the unlimited ones again.
- It drops the routes whose provider does not take the tier, and drops none when that would drop them all.
- `dispatch` in `web/bridge/factory_controller.go` is its only caller outside tests. It holds the host settings and the
  item, whose configuration names the pool: `ImplementerPool`, or `ReviewerPool` *(plan 2)* for a review.
- `factoryPoolChoiceReason` *(plan 1)* answers "<tier> priority" and "<tier> priority, on a busy provider".
- `factoryValidateProviderPools` in `web/bridge/factory_provider_pools.go` checks a pool when it is saved, and plan 1
  refuses a pool that has no provider for some tier.

## Contracts

```go
// contract/factory.go — FactoryProviderPool gains, last:

// Orders is the order each priority tier tries this pool's models in, by tier
// ("urgent", "high", "normal", "low"), as canonical "<provider>/<model>"
// references. A model an order leaves out is not used for that tier. A tier
// with no order follows the pool's own order and its providers' Priorities
// (priority routing R15, R16).
Orders map[string][]string `json:"orders,omitempty"`
```

```go
// web/bridge/factory_provider_choice.go

// factoryPoolOrder is the order pool states for tier, and nil when it states
// none. Urgent falls back to high's.
func factoryPoolOrder(pool FactoryProviderPool, tier string) []string

// factoryOrderedRoutes is the approved routes order names, in its order. It
// answers all of them, as they were, when order is empty or names none of them,
// so an item approved before a settings change never waits for ever.
func factoryOrderedRoutes(routes []FactoryProviderPoolRoute, order []string) (ordered []FactoryProviderPoolRoute, applied bool)

// factoryPlanPoolRoutes gains order, after tier. *(plan 1)*
func factoryPlanPoolRoutes(routes []FactoryProviderPoolRoute, budgets map[string]FactoryProviderBudget, tier string, order []string, waitForFullSpeed bool, maySpill func(profile string) bool) []factoryPlannedRoute

// factoryPoolChoiceReason gains missed: the provider first in the turn's order
// when the turn did not run on it, or "". *(plan 1)*
func factoryPoolChoiceReason(tier, missed string, extra bool) string
```

## Task 1 — The setting

**Goal.** A pool stores an order for each tier, and a wrong one is refused.

**Files.** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_tags_test.go`,
`web/bridge/factory_provider_pools.go`, `web/bridge/factory_provider_pools_test.go`,
`app/lib/src/client/contract.g.dart` (generated).

**Steps.**

1. Add the field and its tag to the pinned map. Regenerate the Dart contract:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`. If the generator does not support a
   map of string lists, add that to it with a test beside its other map tests.
2. In `factoryValidateProviderPools`, refuse an order whose tier is not one of the four, that is empty, that names a model
   the pool has no route for, or that names one twice. Each refusal names the pool, the tier and, where there is one, the
   model.
3. Plan 1's check that every tier has a provider passes for a tier that `factoryPoolOrder` answers.
4. Where the store copies a pool, copy the map and its lists.

**Tests.**

- `TestPoolOrdersAreValidated`: each refusal, and one accepted pool.
- `TestAnOrderCoversItsPriority`: a tier no provider's `priorities` takes, with an order for it.
- `TestStoredPoolOrdersAreNotShared`: changing the returned settings leaves the stored ones alone.

**Verify.** `go test ./web/bridge/contract/... -count=1`,
`go test ./web/bridge -run 'ProviderPool|HostSettings|PoolOrder' -count=1`

**Commit.** `Priority routing 4: Task 1 — the setting`, ending with the line `Plan-step: 1`

## Task 2 — A turn follows it

**Goal.** R16 to R19.

**Files.** `web/bridge/factory_provider_choice.go`, `web/bridge/factory_provider_choice_test.go`,
`web/bridge/factory_controller.go`, `web/bridge/factory_provider_pool_schedule_test.go`.

**Steps.**

1. Write the two pure functions. In `factoryPlanPoolRoutes`, when the order applies, use its routes and skip the
   `Priorities` filter:
   - high and urgent: each route once, in order, with `FullSpeed` false;
   - normal and low: each route once, in order, an unlimited one with `FullSpeed` true and a metered one only when
     `maySpill` allows it; then the unlimited ones again with `FullSpeed` false, unless `waitForFullSpeed`. When nothing
     unlimited is in the order, a metered route is kept whatever `maySpill` says, as R6 does.
   With no order the function answers exactly what it did.
2. In `dispatch`, find the pool by the name the item's configuration gives for the turn's role, in the host settings read
   for this turn, and pass its order. A pool that is no longer defined passes none.
3. `missed` is the provider of the first route in the plan's order, when the chosen route's provider is another. The
   words are `<tier> priority, <missed> had no room`, and with extra work
   `<tier> priority, on a busy provider`, as now.
4. Read everything from what `dispatch` already holds. Add no lock and no store read under `c.mu`.

**Tests.**

- `TestPlanPoolRoutesFollowsAnOrder`: one table: high with the unlimited provider first; normal with the metered one
  first; low with three; an order that leaves one out.
- `TestUrgentUsesHighsOrder`
- `TestAnOrderNamingNoApprovedRouteIsIgnored`
- `TestAnOrderChangeAppliesToApprovedWork`: the next turn of an approved item uses the new order.
- `TestAnOrderNeverAddsARoute`
- `TestAReviewFollowsItsOwnPoolsOrder`
- `TestTheReasonNamesTheProviderWithNoRoom`
- plan 1's tests of a pool with no order still pass with only the new argument added.

**Verify.** `go test -race ./web/bridge -run 'Pool|Provider|Order|Tier|Spill' -count=1`

**Commit.** `Priority routing 4: Task 2 — a turn follows it`, ending with the line `Plan-step: 2`

## Final verification

- `go vet ./web/... ./cmd/...`, `gofmt -l web cmd`, `go test ./web/...`
- in `app/`: `dart format lib test`, `flutter analyze` and the app's tests
- `git diff --check`

**Integration note.** A host that states no orders behaves as after plans 1 and 2. The Settings page that edits them comes
after this.

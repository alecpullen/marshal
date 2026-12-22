# Background lanes 1: provider choice — implementation plan

**Goal:** a pooled implementer turn that something waits for runs on the pool's first route, and any other
turn takes an unlimited provider's lane first.
**Spec:** [feature-spec.md](../feature-spec.md), section 3 (D1 to D5), included as the submission's spec.
**Factory key:** `background-lanes-1`
**Needs:** none.
**Authored against:** `main` at `0cf919ef7`.

## Non-goals

- Background jobs, the `background` model slot and the plan check (sections 4 and 5).
- Studio screens. The new fields are served here and drawn in a separate pull request.
- Pools for reviewers, and changing the route of a turn already dispatched.

## Assumptions (verified at the base)

- `FactoryHostSettings`, `FactoryProviderBudget` and `FactoryEffect` are in `web/bridge/contract/factory.go`.
  `FactoryItemStatus` is in `web/bridge/contract/factory_status.go` and has `Route`.
- `TestFactoryContractJSONTagsArePinned` in `web/bridge/contract/factory_tags_test.go` pins every JSON tag of
  these types in one map.
- `factoryValidateProviderBudgets` is in `web/bridge/factory_provider_pools.go`. The host settings check that
  calls it is in `web/bridge/factory_store.go`, beside the `ProviderLimitPercent` range check.
- `factorySelectPoolRoute(routes, capacity, now)` in `web/bridge/factory_provider_pool_schedule.go` returns the
  first route with room, and `factoryPoolRouteProfile(route)` names its provider.
- The controller calls it once, where `var poolRoute *FactoryProviderPoolRoute` is declared in
  `web/bridge/factory_controller.go`. The dispatch append below it sets `last.PoolRoute`.
- `PoolRoute` is cleared in three places: twice in `settleProviderCapacity`
  (`factory_provider_pool_schedule.go`), and once in `factory_provider_limits.go` as
  `fallback.PoolRoute = nil`.
- `factoryBlockedQueuedCounts(items) (map[string]int, map[string][]string)` in
  `web/bridge/factory_queue_context.go` counts the queued items that need each item, transitively.
- `factoryEffectivePriorities(items)` returns entries with `Effective`. The tiers are
  `contract.FactoryPriorityUrgent`, `FactoryPriorityHigh`, `FactoryPriorityNormal` and `FactoryPriorityLow`.
- `factoryProviderWindow(usage, provider, threshold, now) (factoryProviderHold, bool)` answers whether a window
  is at or above a fraction. `c.planUsageSeam().reading(provider)` answers a reading and whether it is fresh.
- `factoryItemPoolRoute(item)` finds the newest implement effect's route, for the status.
- `factory_provider_pool_schedule_test.go` has `schedulePoolRoutes` (alpha, then beta), `schedulePoolSettings`,
  `schedulePoolItem`, `dispatchPoolTurn` and `newPoolBlockEffects`.

## Contracts

```go
// contract/factory.go — FactoryProviderBudget gains, last:
//   Kind says how the provider is limited: "metered" (the default, also when
//   absent) spends a quota, and "unlimited" is limited only by its lanes.
Kind string `json:"kind,omitempty"`

// contract/factory.go
const (
	FactoryProviderMetered   = "metered"
	FactoryProviderUnlimited = "unlimited"
)

// contract/factory.go — FactoryHostSettings gains, last:
//   ProviderSpillPercent is the used percentage of a metered provider's
//   fullest window at which ordinary turns stop spilling onto it. Absent (0)
//   is 50.
ProviderSpillPercent int `json:"providerSpillPercent,omitempty"`

// contract/factory.go — FactoryEffect gains, directly after PoolRoute:
//   PoolReason says why PoolRoute was chosen, in words a person reads.
PoolReason string `json:"poolReason,omitempty"`

// contract/factory_status.go — FactoryItemStatus gains, directly after Route:
//   RouteReason is the PoolReason of the turn Route belongs to.
RouteReason string `json:"routeReason,omitempty"`

// factory_provider_choice.go
func factoryPoolUrgentReason(i FactoryItem, e FactoryEffect, items []FactoryItem) string
func factoryOrderPoolRoutes(routes []FactoryProviderPoolRoute, budgets map[string]FactoryProviderBudget, urgent bool, maySpill func(profile string) bool) []FactoryProviderPoolRoute
func factoryPoolChoiceReason(route FactoryProviderPoolRoute, budgets map[string]FactoryProviderBudget, urgentReason string) string
func (c *FactoryController) factoryMaySpill(settings FactoryHostSettings, now time.Time) func(profile string) bool
```

## Task 1: the settings and wire fields

**Goal:** the new fields exist, are validated and are in the Dart contract.

**Files:** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_status.go`,
`web/bridge/contract/factory_tags_test.go`, `web/bridge/factory_types.go`,
`web/bridge/factory_provider_pools.go`, `web/bridge/factory_store.go`,
`web/bridge/factory_provider_kind_test.go` (new), `app/lib/src/client/contract.g.dart` (generated).

**Steps:**

1. Add the constants and the four fields from Contracts, with those comments. Add their tags to the pinned map.
2. In `factoryValidateProviderBudgets`, refuse a `Kind` that is not empty, `metered` or `unlimited`, with
   `host settings provider budget %q kind %q, want metered or unlimited`. Refuse an `unlimited` budget whose
   `Turns` is 0, with `host settings provider budget %q is unlimited and needs a turn limit: its lane count`.
3. In the host settings check in `factory_store.go`, after the `ProviderLimitPercent` check, refuse a
   `ProviderSpillPercent` below 0 or above 100, with `host settings provider spill percent %d, want 0 to 100`.
4. Regenerate the Dart contract:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
5. Create `factory_provider_kind_test.go` in package `bridge` with:
   - `TestProviderBudgetKindIsValidated`: each accepted value, a refused word, and unlimited with no turns.
   - `TestProviderSpillPercentIsValidated`: 0, 50 and 100 are stored; -1 and 101 are refused.

**Verify:** `go test ./web/bridge/contract/... -count=1` and
`go test ./web/bridge -run 'ProviderBudget|ProviderSpill|ProviderPool' -count=1` pass.

## Task 2: the choice, as pure functions

**Goal:** functions answer whether a turn is urgent and in which order its routes are tried.

**Files:** `web/bridge/factory_provider_choice.go` (new), `web/bridge/factory_provider_choice_test.go` (new).

**Steps:**

1. Create `factory_provider_choice.go`:

   ```go
   package bridge

   import (
   	"fmt"
   	"time"

   	"marshal/web/bridge/contract"
   )

   // Which provider of its pool an implementer turn runs on (background lanes
   // D1 to D4).
   //
   // A metered provider is fast and spends a quota. An unlimited one is limited
   // only by its lanes. A turn something waits for takes the pool in its
   // approved order; any other turn takes the unlimited routes first, and spends
   // a quota only while there is plenty of it.

   // factoryProviderSpillPercentDefault is the used percentage of a metered
   // provider's fullest window at which ordinary turns stop spilling onto it.
   const factoryProviderSpillPercentDefault = 50

   // factoryPoolUrgentReason says why effect e of item i is urgent, or "" when it
   // is not (D2).
   func factoryPoolUrgentReason(i FactoryItem, e FactoryEffect, items []FactoryItem) string {
   	switch tier := factoryEffectivePriorities(items)[i.ID].Effective; tier {
   	case contract.FactoryPriorityUrgent, contract.FactoryPriorityHigh:
   		return tier + " priority"
   	}
   	counts, _ := factoryBlockedQueuedCounts(items)
   	switch n := counts[i.ID]; {
   	case n == 1:
   		return "1 item waits for this"
   	case n > 1:
   		return fmt.Sprintf("%d items wait for this", n)
   	}
   	if e.Round > 1 {
   		return "it repairs a review or a failed check"
   	}
   	return ""
   }

   // factoryPoolUnlimited reports whether a route's provider is limited only by
   // its lanes.
   func factoryPoolUnlimited(route FactoryProviderPoolRoute, budgets map[string]FactoryProviderBudget) bool {
   	return budgets[factoryPoolRouteProfile(route)].Kind == contract.FactoryProviderUnlimited
   }

   // factoryOrderPoolRoutes is the order a turn tries its approved routes in. An
   // urgent turn, and any turn of a pool with no unlimited route, keeps the
   // approved order. An ordinary turn tries the unlimited routes first and then
   // the metered ones it may spill onto (D2, D3). It never adds a route.
   func factoryOrderPoolRoutes(routes []FactoryProviderPoolRoute, budgets map[string]FactoryProviderBudget, urgent bool, maySpill func(profile string) bool) []FactoryProviderPoolRoute {
   	var unlimited, metered []FactoryProviderPoolRoute
   	for _, route := range routes {
   		if factoryPoolUnlimited(route, budgets) {
   			unlimited = append(unlimited, route)
   		} else if maySpill(factoryPoolRouteProfile(route)) {
   			metered = append(metered, route)
   		}
   	}
   	if urgent || len(unlimited) == 0 {
   		return routes
   	}
   	return append(unlimited, metered...)
   }

   // factoryPoolChoiceReason is the sentence recorded with a chosen route (D4).
   func factoryPoolChoiceReason(route FactoryProviderPoolRoute, budgets map[string]FactoryProviderBudget, urgentReason string) string {
   	switch {
   	case urgentReason != "":
   		return urgentReason
   	case factoryPoolUnlimited(route, budgets):
   		return "nothing waits for this"
   	}
   	return "no unlimited lane was free"
   }

   // factoryMaySpill answers whether an ordinary turn may run on a metered
   // provider now: its plan has a fresh reading and every window is under the
   // host's spill percentage. An unknown plan is not spent on ordinary work (D3).
   func (c *FactoryController) factoryMaySpill(settings FactoryHostSettings, now time.Time) func(profile string) bool {
   	percent := settings.ProviderSpillPercent
   	if percent == 0 {
   		percent = factoryProviderSpillPercentDefault
   	}
   	seam := c.planUsageSeam()
   	return func(profile string) bool {
   		if seam.reading == nil {
   			return false
   		}
   		usage, fresh := seam.reading(profile)
   		if !fresh {
   			return false
   		}
   		_, over := factoryProviderWindow(usage, profile, float64(percent)/100, now)
   		return !over
   	}
   }
   ```

2. Create `factory_provider_choice_test.go` with:
   - `TestPoolUrgentReason`: a table of high, inherited urgent, one queued dependent, two queued dependents,
     round 2, and a normal leaf in round 1, which answers "".
   - `TestOrderPoolRoutes`: with alpha metered and beta unlimited, urgent keeps alpha then beta; ordinary with
     spill gives beta then alpha; ordinary without spill gives beta alone; no unlimited route keeps the order.
   - `TestMaySpill`: under, at and over 50 percent; a stale reading; no reader; a set percentage of 80.
   - `TestPoolChoiceReason`: the three sentences.

**Verify:** `go test ./web/bridge -run 'PoolUrgent|OrderPoolRoutes|MaySpill|PoolChoice' -count=1` passes.

## Task 3: use it when a turn is admitted

**Goal:** a dispatched turn runs on the route the rules choose, and its reason is journalled and served.

**Files:** `web/bridge/factory_controller.go`, `web/bridge/factory_provider_pool_schedule.go`,
`web/bridge/factory_provider_limits.go`, `web/bridge/factory_status.go`,
`web/bridge/factory_provider_pool_schedule_test.go`.

**Steps:**

1. In the controller block that declares `poolRoute`, also declare `var poolReason string`, and replace the
   selection with:

   ```go
   			items, now := c.store.List(), c.now()
   			urgentReason := factoryPoolUrgentReason(i, e, items)
   			ordered := factoryOrderPoolRoutes(routes, settings.ProviderBudgets, urgentReason != "", c.factoryMaySpill(settings, now))
   			capacity := c.factoryPoolCapacityFor(ordered, items, settings, now)
   			route, ok := factorySelectPoolRoute(ordered, capacity, now)
   ```

   After `poolRoute = &route`, set
   `poolReason = factoryPoolChoiceReason(route, settings.ProviderBudgets, urgentReason)`.
2. In the dispatch append, where `last.PoolRoute` is set, also set `last.PoolReason = poolReason`.
3. Set `PoolReason` to "" at the three places that clear `PoolRoute`, listed in Assumptions.
4. In `factory_provider_pool_schedule.go`, add `factoryItemPoolReason(item FactoryItem) string`, which walks the
   effects as `factoryItemPoolRoute` does and returns that effect's `PoolReason`. In `factory_status.go`, set
   `RouteReason: factoryItemPoolReason(item)` beside `Route`.
5. Add these tests, with alpha metered and beta unlimited and a plan reading set through `SetPlanUsage`:
   - `TestPooledLeafTurnTakesUnlimitedRoute`: a normal item with no dependents runs on beta, and its status
     has the route and the reason.
   - `TestPooledNeededTurnTakesFirstRoute`: an item a queued item needs runs on alpha.
   - `TestPooledOrdinaryTurnWaitsOverSpill`: beta is full and alpha is at 60 percent. The ordinary turn stays
     prepared and the queue says `pool`, and an urgent one runs on alpha.
   - `TestCapacityRefusalClearsPoolReason`: a capacity refusal clears the route and the reason together.

**Verify:** `go test ./web/bridge -run 'Pool|ProviderCapacity' -count=1` passes, including the existing
`TestFactoryProviderPoolFillsPrimaryThenOverflow` unchanged.

## Task 4: the operator's guide

**Goal:** the pilot document describes the two kinds of provider.

**Files:** `docs/factory-provider-pool/pilot.md`.

**Steps:**

1. After "Replacing either profile", add a section "A metered and an unlimited provider" with this settings
   example, and one bullet each for `kind`, `providerSpillPercent`, and setting `turns` to the plan's lanes
   less the one or two kept for your own sessions:

   ```json
   {
     "providerPools": [
       {"name": "default", "routes": [
         {"model": "ollama-cloud/deepseek-v4.1-flash:1214"},
         {"model": "openscale.so/deepseek/deepseek-v4.1-flash"}
       ]}
     ],
     "providerBudgets": {
       "ollama-cloud": {"turns": 3},
       "openscale.so": {"turns": 14, "requests": 14, "kind": "unlimited", "capacityErrorCodes": ["plan_slots_busy"]}
     },
     "providerSpillPercent": 50
   }
   ```

**Verify:** `grep -n "providerSpillPercent" docs/factory-provider-pool/pilot.md` prints the new lines.

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
(cd app && flutter analyze)
```

## Integration notes

Approvals freeze a pool's routes, not its budgets, so an item approved before this change follows the new
order as soon as a budget says `unlimited`. Items approved with a pinned route are unaffected.

# Priority routing 1: priority decides the implementer's provider: implementation plan

**Goal.** An implementer turn picks its provider by its item's priority alone, unlimited providers can run extra slow
work, and a project can make a pool its default.

**Spec.** `docs/priority-routing/feature-spec.md` (R1 to R8, and the implementer's half of R12).

**Base commit.** `5d8b6c395` on `main`.

**Non-goals.** Reviewers' pools and threads' models (plans 2 and 3). New Studio screens. Changing the route of a turn
already sent, or the routes an approval froze.

**Assumptions.**

- The choice is made once per turn, in `dispatch` in `web/bridge/factory_controller.go`, where
  `var poolRoute *FactoryProviderPoolRoute` is declared. It calls `factoryPoolUrgentReason`, `factoryOrderPoolRoutes`,
  `factoryPoolCapacityFor`, `factorySelectPoolRoute` and `factoryPoolChoiceReason`, holding `c.mu`.
- `web/bridge/factory_provider_choice.go` holds the pure functions, and `factoryMaySpill`.
- `factoryPoolCapacity` in `web/bridge/factory_provider_pool_schedule.go` has `Turns`, `Reserved`, `Until` and `Held`.
- `factoryEffectivePriorities(items)` answers each item's `Effective` tier.
- `TestFactoryContractJSONTagsArePinned` pins every JSON tag in one map.
- `coordinatorPrimaryConversation` and `registrySessionBusy` in `web/bridge/marshal_watcher.go` find the always-on
  conversation and say whether it has a turn running. `coordinatorWatchPass` runs on the coordinator's worker.
- In `app/lib/src/model/factory_settings_model.dart`, `save` builds a new `FactoryHostSettings` from a few fields. Every
  other host setting is lost when the lanes are saved: the spill percentage, the limit percentage, the disk floor, the
  checkout grace and the worker environment.

## Contracts

```go
// contract/factory.go — FactoryProviderBudget gains, last:

// FullSpeedTurns is how many of Turns this provider runs at full speed. More
// than that may start, up to Turns, and run slower (priority routing R3).
// Absent (0) means all of Turns.
FullSpeedTurns int `json:"fullSpeedTurns,omitempty"`
// Priorities are the priority tiers this provider takes work of. Empty is
// every tier (priority routing R5).
Priorities []string `json:"priorities,omitempty"`

// contract/factory.go — FactoryHostSettings gains, last:

// WaitForFullSpeed makes a normal or low turn wait for a full-speed lane
// rather than start as extra, slower work on an unlimited provider (priority
// routing R4).
WaitForFullSpeed bool `json:"waitForFullSpeed,omitempty"`

// contract/projectsettings.go — FactoryDefaults gains, last:

// ImplementerPool names the host provider pool an implementer draws from when
// the handoff states neither a pool nor a route (priority routing R12).
ImplementerPool string `json:"implementerPool,omitempty"`

// contract/factory_status.go — FactoryProviderPoolStatus gains, last:

// FullSpeedTurns is the budget's own field, 0 when it states none.
FullSpeedTurns int `json:"fullSpeedTurns,omitempty"`
// MarshalTurn is true while the always-on Marshal thread runs a turn on this
// provider, which takes one of its lanes (priority routing R7).
MarshalTurn bool `json:"marshalTurn,omitempty"`
```

```go
// factory_provider_choice.go

// factoryPoolTier is the tier item i's turns run at: its effective priority,
// and normal when it has none.
func factoryPoolTier(i FactoryItem, items []FactoryItem) string

// factoryTakesTier reports whether a budget's provider takes work of tier. A
// budget that names no tiers takes them all.
func factoryTakesTier(budget FactoryProviderBudget, tier string) bool

// factoryPlannedRoute is one route a turn may try, in order. FullSpeed is true
// when it may only be taken while a full-speed lane is free.
type factoryPlannedRoute struct {
	Route     FactoryProviderPoolRoute
	FullSpeed bool
}

// factoryPlanPoolRoutes is the order a turn of tier tries its approved routes
// in (R2 to R6). A route may appear twice: once at full speed, and once as
// extra work. It never adds a route the approval did not freeze.
func factoryPlanPoolRoutes(routes []FactoryProviderPoolRoute, budgets map[string]FactoryProviderBudget, tier string, waitForFullSpeed bool, maySpill func(profile string) bool) []factoryPlannedRoute

// factoryPoolChoiceReason is the sentence recorded with a chosen route (R8):
// "<tier> priority", and "<tier> priority, on a busy provider" for extra work.
func factoryPoolChoiceReason(tier string, extra bool) string

// factory_provider_pool_schedule.go — a changed signature:

// factorySelectPoolRoute picks the first planned route with room. extra is
// true when it was taken beyond the provider's full-speed lanes.
func factorySelectPoolRoute(planned []factoryPlannedRoute, capacity map[string]factoryPoolCapacity, now time.Time) (route FactoryProviderPoolRoute, extra, ok bool)

// SetMarshalTurn installs the seam that names the provider the always-on
// Marshal thread is running a turn on now, or "" when it runs none or its
// provider is not known. It is called under the controller's lock, so it must
// answer from memory.
func (c *FactoryController) SetMarshalTurn(fn func() string)
```

`factoryPoolCapacity` gains `FullSpeed int`: the budget's `FullSpeedTurns`, or `Turns` when that is 0.
`factoryPoolUrgentReason` and `factoryOrderPoolRoutes` are removed.

## Task 1 — The settings, and saving lanes keeps them

**Goal.** The new fields exist and are validated, and the Studio's lanes section keeps every setting it does not edit.

**Files.** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_status.go`,
`web/bridge/contract/projectsettings.go`, `web/bridge/contract/factory_tags_test.go`,
`web/bridge/factory_provider_pools.go`, `web/bridge/factory_store.go`, `web/bridge/factory_provider_kind_test.go`,
`app/lib/src/client/contract.g.dart` (generated), `app/lib/src/model/factory_settings_model.dart`,
`app/test/ui/settings/factory_section_test.dart`.

**Steps.**

1. Add the fields from Contracts and their tags to the pinned map.
2. In `factoryValidateProviderBudgets`, refuse: a `FullSpeedTurns` below 0 or above `Turns`
   (`host settings provider budget %q full-speed turns %d, want 0 to its turn limit %d`); a word in `Priorities` that is
   not one of the four tiers; and a tier listed twice. Where the host settings check calls it and
   `factoryValidateProviderPools`, also refuse a pool in which no route's provider takes some tier
   (`host settings provider pool %q has no provider for %s priority`).
3. Regenerate the Dart contract:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
4. In `factory_settings_model.dart`, keep the `FactoryHostSettings` that `_apply` was given. `save` sends that record's
   JSON with only `lanes` and `hostLanes` replaced, read back with `FactoryHostSettings.fromJson`. Drop the lines that
   copy the pools, budgets and reserve one by one.

**Tests.**

- `TestProviderBudgetFullSpeedIsValidated` and `TestProviderBudgetPrioritiesAreValidated`: each refusal, and one
  accepted value.
- `TestAPoolCoversEveryPriority`
- Dart, `saving the lanes keeps every other host setting`: a host with a spill percentage, a limit percentage, a disk
  floor, a checkout grace, a worker environment and `waitForFullSpeed`; after a save the request holds all of them.

**Verify.** `go test ./web/bridge/contract/... -count=1`,
`go test ./web/bridge -run 'ProviderBudget|ProviderPool|HostSettings' -count=1`, and the app tests for the model.

**Commit.** `Priority routing 1: Task 1 — the settings`, ending with the line `Plan-step: 1`

## Task 2 — Priority decides

**Goal.** R1 to R6 and R8.

**Files.** `web/bridge/factory_provider_choice.go`, `web/bridge/factory_provider_choice_test.go`,
`web/bridge/factory_provider_pool_schedule.go`, `web/bridge/factory_provider_pool_schedule_test.go`,
`web/bridge/factory_provider_pool_failover_test.go`, `web/bridge/factory_controller.go`.

**Steps.**

1. Write the pure functions from Contracts. `factoryPlanPoolRoutes` first drops the routes whose provider does not take
   the tier; when that would drop them all, it drops none, so an item approved before a settings change never waits for
   ever. Then, for high and urgent, and for a pool with no unlimited provider, it answers the rest in order with
   `FullSpeed` false. For normal and low it builds the three steps of R3, leaving out the third when `waitForFullSpeed`.
2. `factorySelectPoolRoute` keeps its checks on `Held`, `Until` and `Turns`. For a planned route with `FullSpeed` it
   also needs `Reserved` below the capacity's `FullSpeed`, when that is above 0. `extra` is true when the chosen
   provider has a `FullSpeed` above 0 and `Reserved` has reached it.
3. In `dispatch`, use the tier in place of the urgent reason. When nothing is chosen, keep the call to `notePoolWant`.
4. In `factoryPoolCapacityFor`, fill `FullSpeed`.
5. Change the tests that state the old rule. `TestPooledNeededTurnTakesFirstRoute` becomes a test that an item only a
   normal item needs stays normal. Where a test expects "nothing waits for this" or "no unlimited lane was free",
   expect the new words.

**Tests.**

- `TestPlanPoolRoutesByTier`: one table over the four tiers, with a metered route, an unlimited one, and one that takes
  low only.
- `TestPlanPoolRoutesWaitsForFullSpeed`
- `TestSelectPoolRouteTakesExtraWorkLast`
- `TestARepairRoundKeepsItsTier`
- `TestANormalTurnRunsExtraWhenTheQuotaIsHigh`
- `TestAnApprovedPoolNoProviderTakesStillRuns`

**Verify.** `go test ./web/bridge -run 'Pool|Provider|Spill|Tier' -count=1`

**Commit.** `Priority routing 1: Task 2 — priority decides`, ending with the line `Plan-step: 2`

## Task 3 — The always-on Marshal thread takes a lane

**Goal.** R7.

**Files.** `web/bridge/factory_provider_pool_schedule.go`, `web/bridge/marshal_watcher.go`, `web/bridge/fleet.go`,
`web/bridge/coordinator_supervise.go`, and a new `web/bridge/marshal_lane_test.go`.

**Steps.**

1. Add `SetMarshalTurn`. `factoryPoolCapacityFor` reads the seam once, before it takes `c.obsMu`, and adds 1 to
   `Reserved` for that provider. `providerPoolStatus` sets `MarshalTurn` and `FullSpeedTurns`, and leaves `Reserved` as
   the factory's own turns.
2. Beside the call to `coordinatorWatchPass`, at most once a minute, read the host's models with
   `s.fleet.controlCall(ctx, "config/get", nil, false)`, decoded as `factoryModelConfig` is, and keep the provider of the
   `marshal` slot, or of the default when that is empty. Add the `marshal` slot to the slice of the configuration that
   type reads. Do the read on its own goroutine, one at a time, and keep the last answer when a read fails.
3. Install the seam where the server has both the fleet and the coordinator. It answers the kept provider while
   `registrySessionBusy` is true for `coordinatorPrimaryConversation`, and "" otherwise. That lookup reads the
   coordinator's store and takes the registry's lock, so do it in the pass and on the session's turn start and end, keep
   the answer in an atomic value, and let the seam read only that.

**Tests.**

- `TestAMarshalTurnTakesOneLane`: with two full-speed lanes and one factory turn, the next normal turn is extra work.
- `TestAMarshalTurnOnAnotherProviderTakesNone`
- `TestTheMarshalLaneIsFreedWhenItsTurnEnds`
- `TestAnUnknownMarshalProviderTakesNone`

**Verify.** `go test -race ./web/bridge -run 'Marshal|Pool' -count=1`

**Commit.** `Priority routing 1: Task 3 — Marshal's own lane`, ending with the line `Plan-step: 3`

## Task 4 — A project's default pool

**Goal.** The implementer's half of R12.

**Files.** `web/bridge/factory_defaults.go`, `web/bridge/factory_defaults_view.go`,
`web/bridge/factory_defaults_test.go`.

**Steps.**

1. In `factoryMergeDefaults`, directly before the lines that fill `ImplementerRouting`: when the handoff states neither
   an implementer route nor a pool, take the default pool. Those lines already leave the route empty when a pool is set,
   and so does `factoryApplyProjectAgentDefaults`.
2. `factoryValidateDefaults` refuses a pool name with surrounding white space. Whether the host defines the pool is
   checked at approval, as it is for a handoff's own. Add the field to the probes in `factoryDefaultProblems`.
3. Both a default route and a default pool may be stored: the pool wins, and the answer's source for the route is
   `unset`.

**Tests.**

- `TestADefaultPoolIsInherited`
- `TestAnItemsOwnRouteBeatsTheDefaultPool`: a named model, an external agent, and a route with an effort only.
- `TestADefaultPoolBeatsADefaultRoute`
- `TestAMissingDefaultPoolIsRefusedAtApproval`

**Verify.** `go test ./web/bridge -run 'Defaults|Resolve|Routing' -count=1`

**Commit.** `Priority routing 1: Task 4 — the default pool`, ending with the line `Plan-step: 4`

## Final verification

- `go vet ./web/... ./cmd/...`, `gofmt -l web cmd`, `go test ./web/...`
- in `app/`: `dart format lib test`, `flutter analyze` and the app's tests
- `git diff --check`

**Integration note.** Plan 2 (reviews) builds on this one. A host that sets none of the new fields keeps its order for
high priority work. With no `fullSpeedTurns`,
every turn up to `turns` is full speed, as today.

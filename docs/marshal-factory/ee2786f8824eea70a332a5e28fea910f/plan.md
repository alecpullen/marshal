# Model groups 2: share the work between a group's providers

**Goal:** the factory uses all metered providers of a group evenly, instead of the first one until it is full.
**Spec:** `docs/model-groups/feature-spec.md`, G11 to G18
**Factory key:** `model-groups-2`
**Needs:** `model-groups-1`, which adds `FactoryModelGroup` and fills the pools from groups
**Base commit:** `76ac7bcc77de23d7c7f83c79cc591f427d44a67b`, with `model-groups-1` on top
**Non-goals:** any screen; threads and conversations; prices or busy hours; moving a turn that runs; sharing between different models.

**Assumptions, verified at the base:**

- `choosePoolRoute` (`web/bridge/factory_pool_agent.go`) chooses a turn's route in two steps. `factoryPlanPoolRoutes` lists the routes in the order they are tried, and `factorySelectPoolRoute` takes the first with room. `poolChoices` (`web/bridge/factory_pool_choices.go`) makes the same two calls for the Studio.
- The planned list for normal and low work is: unlimited routes at full speed, metered routes under the spill percentage, unlimited routes again. For high and urgent work it is the pool's order.
- `factoryPlanUsage.day` answers a provider's `ProviderDay` also when its daily share is off. `Room` is what may be used today and `Today` what was used, both as fractions of the plan's window. On the last day `Room` is all that is left.
- `factoryPoolReservedTurns` counts the turns now running on each provider, and `factoryPoolCapacity.Reserved` holds it.
- An effect records its route in `PoolRoute` and the sentence in `PoolReason`.
- One turn of a builder or a reviewer keeps one provider from start to end.

Commit each task with the subject `model-groups-2: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/contract/factory.go

// FactoryModelGroup gains:
	// InOrder keeps the providers in the order a pool lists them. Absent shares
	// the work between them (model groups G18).
	InOrder bool `json:"inOrder,omitempty"`

// web/bridge/contract/factory_status.go

// FactoryPoolChoiceRow gains:
	// Shared names the group whose providers this row shares its work with, ""
	// when it stands alone.
	Shared string `json:"shared,omitempty"`
	// Left is how much of today's share is left there, 0 to 1. It is absent for
	// a provider that reports no figure.
	Left *float64 `json:"left,omitempty"`

// web/bridge/factory_share_work.go (new)

const (
	// factoryShareTurnCost is the part of today's share one running turn is
	// taken to use before the provider's figure shows it (G13).
	factoryShareTurnCost = 0.03
	// factoryShareStay is how far behind the best provider an item's own may
	// be before the item moves (G15).
	factoryShareStay = 0.20
)

// factoryProviderRoom is what one metered provider has left today.
type factoryProviderRoom struct {
	Known bool
	Left  float64 // of today's share, 0 to 1, less the cost of running turns
	Tight bool    // another window is at the spill percentage or over
}

// factoryShareRoutes reorders each run of neighbouring metered routes that
// belong to one sharing group, best first. Every other route keeps its place.
// last is the provider of the item's newest turn in the same role, or "".
func factoryShareRoutes(planned []factoryPlannedRoute, settings FactoryHostSettings, room func(provider string) factoryProviderRoom, last string) []factoryPlannedRoute

// factoryProviderRoom reads what a provider has left today.
func (c *FactoryController) factoryProviderRoom(settings FactoryHostSettings, items []FactoryItem, now time.Time) func(provider string) factoryProviderRoom
```

## Task 1: The rule

**Goal:** a pure function puts the best provider first, and everything else keeps its place.
**Files:** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_tags_test.go`, `web/bridge/factory_share_work.go`, `web/bridge/factory_share_work_test.go`.

**Steps:**

1. `factoryShareRoutes` looks for runs of two or more planned routes, next to each other, whose providers are metered and whose models are in the same group without `InOrder`. An unlimited route, another model or a route of no group ends a run.
2. Within a run, order by: `Known` before unknown, not `Tight` before tight, then more `Left` first. Equal ones keep the order they had. `Left` values closer than 0.005 are equal.
3. When `last` is in the run, is known and not tight, and its `Left` is above zero and less than `factoryShareStay` under the best one's, put it first.
4. `factoryProviderRoom`: `Left` is `(Room - Today) / Room`, less `factoryShareTurnCost` for each running turn, and never under 0. `Room` of 0 gives 0. `Known` needs a day and a fresh reading. `Tight` is true when a window other than the day's own is at the spill percentage, 50 when the host set none.
5. Without any day, `Left` is what is left of the fullest window, so a provider that reports only a short window is still compared.

**Tests:** `TestShareRoutes`, with a table: two providers by what is left; the busier one loses by its running turns; an unlimited route in front and behind keeps its place; an unlimited route between two metered ones means no run; a tight five-hour window; no figure; `InOrder`; two groups in one pool; staying at 19 points behind and moving at 21; staying ends when nothing is left. `TestProviderRoom`: a normal day, the last day, a day with more added, a day ignored, a room of 0, no day.

**Verify:** `go test ./web/bridge/contract/ ./web/bridge/ -run 'TestShareRoutes|TestProviderRoom|FactoryTags'`

## Task 2: Turns use it

**Goal:** a turn takes the provider the rule put first, and says why.
**Files:** `web/bridge/factory_pool_agent.go`, `web/bridge/factory_provider_choice.go`, `web/bridge/factory_share_work_test.go`, `docs/priority-routing/feature-spec.md`.

**Steps:**

1. In `choosePoolRoute`, call `factoryShareRoutes` between the plan and the selection. `last` is the provider of the item's newest completed turn of the same kind that has a `PoolRoute`.
2. `missed` still names the first provider of the turn's order when it had no room. It must not name one that sharing only moved down.
3. The reason of a turn that sharing decided is "<tier> priority, most of today's share left", or "<tier> priority, stays with the provider it used". The other reasons are unchanged.
4. A paused or full provider is passed over by the selection, as now.
5. Add one line to R17 of the priority routing spec that points to G11.

**Tests:**

- `TestTurnsAreSharedBetweenProviders`: twenty ordinary turns on two equal providers whose figures never change are split ten and ten while they run.
- `TestTheUnlimitedLaneStillComesFirst`, for normal work.
- `TestAnItemStaysWithItsProvider`, and moves when the provider is held.
- `TestABuilderAndAReviewerShareApart`: the reviewer's last provider does not hold the builder.
- `TestAPoolWithoutGroupsKeepsItsOrder`.
- `TestShareReasons`.

**Verify:** `go test ./web/bridge/ -run 'TestTurnsAre|TestTheUnlimited|TestAnItemStays|TestABuilder|TestAPool|TestShareReasons|ProviderPool|PoolAgent'`

## Task 3: The Studio can tell

**Goal:** the choice the Studio shows is the one a turn would make.
**Files:** `web/bridge/contract/factory_status.go`, `web/bridge/factory_pool_choices.go`, `web/bridge/factory_pool_choices_test.go`, `app/lib/src/client/contract.g.dart`, and the app's fixtures that build a `FactoryPoolChoiceRow` when they stop compiling.

**Steps:**

1. `poolChoices` reorders with `factoryShareRoutes` too, with no `last`. The rows keep the order the person set; only `next` moves.
2. Fill `Shared` for each row of a run, and `Left` for each metered row with a figure.
3. Read each provider's room once for a health answer, not once for each row.
4. Regenerate the contract: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests:** `TestPoolChoicesShareTheNextTurn`, `TestPoolChoicesAgreeWithATurn`.

**Verify:** `go test ./web/bridge/contract/... ./web/bridge/ -run 'PoolChoices|Dart' && cd app && flutter analyze`

## Final verification

```bash
gofmt -l web
go vet ./...
go test ./web/... ./cmd/webbridge/
```

**Integration note:** nothing changes until a host has a group with two metered providers in one pool.

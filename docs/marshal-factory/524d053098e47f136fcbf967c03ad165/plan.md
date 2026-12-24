# Priority routing 2: reviews draw from a pool too: implementation plan

**Goal.** A Marshal reviewer's turn picks its provider from a pool of its own, by the rules plan 1 gave the implementer.

**Spec.** `docs/priority-routing/feature-spec.md` (R9 to R11, and the reviewer's half of R12).

**Base commit.** `5d8b6c395` on `main`, with plan 1 (`priority-routing-1`) merged. Names plan 1 adds are marked below.

**Non-goals.** External agents in a pool, the automated review's own model, Studio screens.

**Assumptions.**

- A worker's session starts on its approved route, and a turn may run on another: `factoryWorkerTurnRoute(effect)` in
  `web/bridge/factory_workers.go` sends the effect's `PoolRoute` with the prompt, for either role.
- So `ReviewerRouting` stays required, and stays what the reviewer's session, its report and its children read. The
  pool only chooses each review turn's model. No reader of `ReviewerRouting` changes.
- The implementer's pool is limited to it in these places: `dispatch` in `web/bridge/factory_controller.go` and
  `factoryPoolReserves` test `e.Kind == "implement"`; `factoryItemPoolRoute` and `factoryItemPoolReason` read the newest
  implement effect; `providerWait` in `factory_provider_limits.go` and `providerHeld` in `factory_provider_usage.go` read
  `factoryApprovedPoolRoutes(i)`.
- `settleProviderCapacity` and `factorySettleProviderLimited` clear `PoolRoute` for any kind of turn.
- `factoryFreezeProviderPool` resolves a pool for an approval, called twice in `web/bridge/factory_http.go`.
  `factoryAppendRouteOnlyApproval` in `web/bridge/factory_routing.go` carries `ImplementerPoolRoutes` over.
- Plan 1 adds `factoryPlanPoolRoutes`, the changed `factorySelectPoolRoute`, and `FactoryDefaults.ImplementerPool`.

## Contracts

```go
// contract/factory.go — FactoryConfig gains, directly after ImplementerPool:

// ReviewerPool names the host provider pool each review turn draws its model
// from. ReviewerRouting is still what the reviewer's session starts on. A pool
// beside an external agent is refused. Omitted when empty.
ReviewerPool string `json:"reviewerPool,omitempty"`

// contract/factory.go — FactoryApproval gains, directly after ImplementerPoolRoutes:

// ReviewerPoolRoutes is the ordered route list the approval's reviewer pool
// resolved to, frozen as ImplementerPoolRoutes is.
ReviewerPoolRoutes []FactoryProviderPoolRoute `json:"reviewerPoolRoutes,omitempty"`

// contract/factory.go — FactoryCommand gains, directly after ImplementerPoolFreeze:

// ReviewerPoolFreeze carries the routes an approval's reviewer pool resolved
// to. It is server-owned and never read from a request.
ReviewerPoolFreeze []FactoryProviderPoolRoute `json:"-"`

// contract/projectsettings.go — FactoryDefaults gains, last:

// ReviewerPool names the host provider pool reviews draw from when the handoff
// states neither a reviewer pool nor a reviewer route.
ReviewerPool string `json:"reviewerPool,omitempty"`
```

```go
// factory_provider_pool_schedule.go — a changed signature:

// factoryApprovedPoolRoutes is the ordered routes the item's latest approval
// froze for a step of kind: the reviewer's for "review", the implementer's for
// "implement", and nil for any other kind or when no pool was selected.
func factoryApprovedPoolRoutes(i FactoryItem, kind string) []FactoryProviderPoolRoute

// factoryPooledTurn reports whether a step of kind may draw from a pool.
func factoryPooledTurn(kind string) bool

// factory_routing.go — a changed signature:

// factoryFreezeProviderPools resolves both of a configuration's pools for an
// approval. Either answer is nil when that role selects no pool.
func (a *factoryAPI) factoryFreezeProviderPools(ctx context.Context, c FactoryConfig) (implementer, reviewer []FactoryProviderPoolRoute, err error)
```

## Task 1 — The pool on the item and on its approval

**Goal.** A configuration may name a reviewer pool, and an approval freezes its routes.

**Files.** `web/bridge/contract/factory.go`, `web/bridge/contract/projectsettings.go`,
`web/bridge/contract/factory_tags_test.go`, `web/bridge/factory_routing.go`, `web/bridge/factory_http.go`,
`web/bridge/factory_controller.go`, `web/bridge/factory_defaults.go`, `web/bridge/factory_defaults_view.go`,
`web/bridge/mcp_factory_tools.go`, their tests, `app/lib/src/client/contract.g.dart` (generated).

**Steps.**

1. Add the fields and their tags. `FactoryApproval` has a check that it is empty that lists `ImplementerPoolRoutes`: add
   the new list beside it. Regenerate the Dart contract:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. Replace `factoryFreezeProviderPool` as in Contracts. Both callers set both freezes, and the two places that set
   `a.ImplementerPoolRoutes` set the reviewer's too. `factoryAppendRouteOnlyApproval` carries it over, unless the route
   change names a reviewer route: then the new revision has no reviewer pool and its configuration's `ReviewerPool` is
   cleared.
3. In `factoryValidateRoutes`, resolve the reviewer pool with `factoryResolvePoolRoutes`, naming
   `config.reviewerPool` in its refusals: give that function the field name and the role as arguments. Refuse a pool when
   the reviewer route or the follow-up reviewer route names an external agent, with
   `an external agent reviews on its own; remove the reviewer pool`. Keep checking `ReviewerRouting` as today.
4. Defaults: directly before `factoryMergeDefaults` fills `ReviewerRouting`, take the default reviewer pool when the
   handoff states no reviewer pool, no reviewer route and no follow-up reviewer route. Add the field to
   `factoryInheritableFields`, `factoryValidateDefaults` and `factoryDefaultProblems`.
5. The MCP tools' configuration schema names `implementerPool` where it lists the configuration: add `reviewerPool`
   beside it. If the schema does not name `implementerPool`, add neither.

**Tests.**

- `TestAReviewerPoolIsFrozenAtApproval`
- `TestAReviewerPoolRefusesAnExternalAgent`: as reviewer, and as follow-up reviewer.
- `TestADefaultReviewerPoolIsInherited`
- `TestAnItemsOwnReviewerBeatsTheDefaultPool`
- `TestMovingTheReviewerRouteLeavesThePool`

**Verify.** `go test ./web/bridge/contract/... -count=1` and
`go test ./web/bridge -run 'Pool|Defaults|Routing|Route' -count=1`

**Commit.** `Priority routing 2: Task 1 — the reviewer's pool`, ending with the line `Plan-step: 1`

## Task 2 — Review turns draw from it

**Goal.** R9: the choice, the lane it takes, and the waits, for a review.

**Files.** `web/bridge/factory_provider_pool_schedule.go`, `web/bridge/factory_controller.go`,
`web/bridge/factory_provider_limits.go`, `web/bridge/factory_provider_usage.go`, and
`web/bridge/factory_provider_pool_schedule_test.go`.

**Steps.**

1. Give `factoryApprovedPoolRoutes` its kind, and use `factoryPooledTurn` in `dispatch`, `factoryPoolReserves`,
   `factoryItemPoolRoute` and `factoryItemPoolReason`. The last two then name the newest turn of either kind.
2. `providerHeld` asks for the routes of the step it was given. It has the kind; map a spawn or a resume to the worker
   it starts through `factoryStepRole`, as the lines above it do.
3. `providerWait` has no kind. Give it one from the item: "review" when the item is reviewing, or its last effect is a
   review turn or belongs to a reviewer, else "implement".
4. A review turn and a build turn on one provider share its lanes: `factoryPoolReservedTurns` already counts by
   provider, so nothing else changes.

**Tests.**

- `TestAReviewTakesTheUnlimitedRouteAtNormalPriority`
- `TestAReviewAtHighPriorityTakesTheFirstRoute`
- `TestReviewsAndBuildsShareAProvidersLanes`
- `TestAReviewRefusedForCapacityTriesTheNextRoute`
- `TestAReviewWaitsOnlyWhenItsWholePoolIsPaused`
- `TestTheItemsStatusNamesTheReviewersRoute`
- `TestAnItemWithNoReviewerPoolReviewsAsToday`

**Verify.** `go test -race ./web/bridge -run 'Pool|Provider|Review' -count=1`

**Commit.** `Priority routing 2: Task 2 — review turns`, ending with the line `Plan-step: 2`

## Final verification

- `go vet ./web/... ./cmd/...`, `gofmt -l web cmd`, `go test ./web/...`
- in `app/`: `dart format lib test`, `flutter analyze` and the app's tests
- `git diff --check`

**Integration note.** Nothing changes for a project that names no reviewer pool. The Settings page is a later piece.

# Provider lists 1: Claude can be in a priority's list

**Goal:** a host pool can hold a route on an outside agent; the factory chooses it when an implementer starts, keeps the worker on it, and hands the round, unfinished work included, to a new worker on another provider when the agent runs out.

**Spec:** `docs/provider-lists/feature-spec.md`, rules L1 to L11.

**Base commit:** `12a0b3c0f` (`main`). Every anchor below was read there.

**Non-goals:** any change in `app/` (rules S1 to S8 are a later plan); agent routes in a reviewer's pool; two models of one agent in one pool; a change to `web/bridge/contract` types; moving an item back to an agent.

**Assumptions:**

- `web/` stays standard library only. All work is in `web/bridge` plus two documents.
- `FactoryProviderPoolRoute` keeps its two fields. `agent:claude/haiku` already passes `parseBridgeModelRef`, giving provider `agent:claude` and model `haiku`, so `factoryValidateProviderPools`, orders, budgets and `factoryPoolRouteProfile` need no change.
- `factoryAgentProvider(agent, model)` (`factory_provider_limits.go`) is the one place that writes the `agent:` form, and the plan readings use the same name (`agent:claude`).
- A worker's spawn effect is found through `FactoryWorker.SpawnEffectID`.

## Contracts

New file `web/bridge/factory_pool_agent.go`:

```go
// factoryPoolAgentRoute reads the external agent a pool route names:
// "agent:claude/haiku" with thinking "low" is claude with the options model
// haiku and effort low. ok is false for a route that names a Marshal model.
func factoryPoolAgentRoute(route FactoryProviderPoolRoute) (agent factoryAgentRoute, ok bool)

// factoryPoolAgentRouting is route as the routing object a pinned agent route
// is written as, or nil for a route that names a Marshal model.
func factoryPoolAgentRouting(route FactoryProviderPoolRoute) json.RawMessage

// factoryPoolHasAgent reports whether any of routes names an external agent.
func factoryPoolHasAgent(routes []FactoryProviderPoolRoute) bool

// factoryPoolRoutePauses are the names a pause of any of which stops route:
// its provider, and for an agent also the agent's model.
func factoryPoolRoutePauses(route FactoryProviderPoolRoute) []string

// factoryWorkerSeat is the external agent route the pool started worker w on,
// read from w's spawn effect. ok is false for a worker on Marshal's own agent,
// for a pinned route, and when the spawn effect is not in the journal.
func factoryWorkerSeat(i FactoryItem, w *FactoryWorker) (route FactoryProviderPoolRoute, ok bool)

// factorySeatRoutes is the part of routes a turn of worker w may run on: the
// seat alone for a worker on an agent, and the Marshal models for any other
// (L6). A nil w, which is a spawn, may use them all.
func factorySeatRoutes(i FactoryItem, routes []FactoryProviderPoolRoute, w *FactoryWorker) []FactoryProviderPoolRoute

// choosePoolRoute picks the route a pooled step of kind would take now from
// the routes given, by the item's tier, its pool's order and the capacity
// observed, with the reason to record. ok is false when none has room. It
// takes no c.mu and may be called with it held.
func (c *FactoryController) choosePoolRoute(i FactoryItem, kind string, routes []FactoryProviderPoolRoute) (route FactoryProviderPoolRoute, reason string, ok bool)

// implementerMustMove reports whether the item's implementer is on an agent
// whose route has no room now while another approved route has (L7). It is
// false for a worker on a Marshal model and for an item with no pool. It takes
// no c.mu and may be called with it held.
func (c *FactoryController) implementerMustMove(i FactoryItem) bool
```

New file `web/bridge/factory_handover.go`:

```go
// factoryHandoverRef names the ref a worker's unfinished work is kept under in
// its own checkout while a new worker takes it.
func factoryHandoverRef(itemID, effectID string) string

// factoryHandoverFrom is the implementer whose unfinished work a new
// implementer takes: the item's newest one, when it is parked, it is not the
// worker effectID starts, and a pool started it on an agent. nil otherwise.
func factoryHandoverFrom(i FactoryItem, effectID string) *FactoryWorker

// carryUnfinishedWork puts the commits and uncommitted changes of from's
// checkout into to's, leaving the uncommitted ones uncommitted. It reports
// whether anything was carried. from's branch, index and files are left as
// they were. It refuses, changing nothing in to's checkout, when from's head
// does not descend from to's head.
func (g *factoryGit) carryUnfinishedWork(ctx context.Context, item FactoryItem, from, to FactoryWorker, effectID string) (bool, error)
```

Changed signatures:

```go
// factory_routing.go: ctx and conf reach the agent checks (L3).
func (a *factoryAPI) factoryResolvePoolRoutes(ctx context.Context, modelConfig factoryModelConfig, conf FactoryConfig, name, field, role string) ([]FactoryProviderPoolRoute, error)

// factory_controller.go: mustMove answers whether a parked implementer's turn
// goes to a new worker; nil never moves one.
func advanceFactoryGated(view factoryItemView, item FactoryItem, observed FactoryObservation, now time.Time, stepGate func(kind, role string) bool, mustMove func(FactoryItem) bool) (FactoryItem, *FactoryEffect, error)
func deriveFactoryEffect(view factoryItemView, item FactoryItem, observed FactoryObservation, now time.Time, stepGate func(kind, role string) bool, mustMove func(FactoryItem) bool) (FactoryItem, *FactoryEffect, error)
```

`advanceFactory` and the call in `factory_hold.go` pass nil. The scheduler's call beside `stepGate` in `factory_controller.go` passes `c.implementerMustMove` as it is. Everything it reads (the store, `c.obsMu`, the plan usage seam) has a lock of its own, so it runs both there, without `c.mu`, and in `dispatchAdmitted`, under it.

## Task 1: read an agent from a pool route

**Goal:** the helpers that turn `agent:claude/haiku` into an agent route exist and nothing uses them yet.

**Files:** `web/bridge/factory_pool_agent.go`, `web/bridge/factory_pool_agent_test.go`.

**Steps:** write `factoryPoolAgentRoute`, `factoryPoolAgentRouting`, `factoryPoolHasAgent` and `factoryPoolRoutePauses`. The options are `model` always and `effort` only when `thinking` is not empty. An account keeps its `@`: `agent:claude@sam/haiku` is the agent `claude@sam`. `factoryPoolRoutePauses` uses `factoryAgentProvider` for both names.

**Tests:** `TestPoolRouteNamesAnAgent` (table: with and without effort, with an account, a Marshal model, a model holding a second slash such as `openscale.so/deepseek/x`); `TestPoolRoutePauses`; `TestHostSettingsKeepAnAgentPoolRoute` (a pool with `agent:claude/haiku` and an order naming it is stored and read back through `PutHostSettings`; the same agent twice is refused by the existing rule).

**Verify:** `go test ./web/bridge -run 'TestPoolRoute|TestHostSettingsKeepAnAgentPoolRoute' -count=1` passes.

**Commit:** `provider-lists: task 1 — read an agent from a pool route` with trailer `Plan-step: 1`.

## Task 2: approval checks an agent route and freezes it

**Goal:** approving an item on a pool with an agent route freezes it when the project may use it, and leaves it out when not (L2, L3, L4, L9).

**Files:** `web/bridge/factory_routing.go`, `web/bridge/factory_pool_agent_test.go`, `web/bridge/factory_provider_pool_test.go`.

**Steps:**

1. In `factoryResolvePoolRoutes`, before the loop that calls `factoryValidateRouteModel`, split off agent routes. For role `reviewer` drop them, beside the local-model rule. For `implementer`, check each with `factoryValidateAgentRoute(ctx, role, field, factoryPoolAgentRouting(route), conf)`. A configuration refusal leaves the route out and is remembered; any other error is returned. When no route is left, return the remembered refusal. Keep the order of the routes that stay.
2. In `factoryFreezeProviderPools`, after the pool is resolved, give each agent route the approver's account: call `factoryApproverConfig` with a copy of `c` whose only route is `ImplementerRouting` set to that agent route. When it moved, write the new agent name back into the route's `Model`. A configuration refusal leaves the route out; any other error is returned. `openRoutes` then applies `people` as it does today.
3. In `factoryReportRouteWithPool`, skip a pool route `factoryPoolAgentRoute` recognises. In `factoryValidateRoutes`, nothing else changes: the rule after the comment `V7:` then asks for a default model when a pool holds only agents.
4. Update the three callers of `factoryResolvePoolRoutes` in the same file.

**Tests** (reuse `factoryAgentRouteAPI` and `claudeWithOptions` from `factory_agent_route_test.go`): `TestAnAgentPoolRouteIsFrozenAtApproval`; `TestAnAgentPoolRouteIsLeftOutWhereItMayNotRun` (project not allowed; the pool's model stays); `TestAPoolOfOnlyARefusedAgentIsRefused` (the message is the agent's own); `TestAnAgentIsLeftOutOfTheReviewerPool`; `TestAnAgentPoolRouteUsesTheApproversAccount` (moved, and left out for an approver with none); `TestAnAgentPoolRouteFollowsPeople`; `TestReportsSkipAnAgentPoolRoute`.

**Verify:** `go test ./web/bridge -run 'AgentPoolRoute|ReviewerPool|TestReports|TestFactoryProviderPool|TestAPool' -count=1` passes.

**Commit:** `provider-lists: task 2 — approval checks an agent route and freezes it`, `Plan-step: 2`.

## Task 3: capacity knows an agent's pauses

**Goal:** a paused agent, a paused agent model and an agent at the plan threshold are all skipped (L5).

**Files:** `web/bridge/factory_provider_pool_schedule.go`, `web/bridge/factory_provider_usage.go`, `web/bridge/factory_provider_limits.go`, `web/bridge/factory_provider_pool_failover_test.go`.

**Steps:** in `factoryPoolCapacityFor`, `poolProviderHeld` and `poolProviderWait`, where a route's profile is looked up in `c.obs.providers`, look up every name of `factoryPoolRoutePauses(route)` and use the latest `until`. The maps stay keyed by profile, which holds because a pool names a provider once. The plan reading is still read by profile, `agent:claude`.

**Tests:** `TestPoolRouteSkipsAPausedAgent`; `TestPoolRouteSkipsAPausedAgentModel` (pause `agent:claude/haiku`); `TestPoolRouteSkipsAnAgentAtItsPlanThreshold`; `TestPoolWaitNamesThePausedAgent` (every route paused, the agent's lifts first).

**Verify:** `go test ./web/bridge -run 'TestPoolRouteSkips|TestPoolWait|TestProviderHeld|TestPooledItemFailsOver' -count=1` passes.

**Commit:** `provider-lists: task 3 — capacity knows an agent's pauses`, `Plan-step: 3`.

## Task 4: the spawn chooses, and the worker starts on the agent

**Goal:** an implementer of a pool with an agent route starts on the route chosen at its spawn, and its later turns stay on its side (L5, L6).

**Files:** `web/bridge/factory_pool_agent.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_workers.go`, `web/bridge/factory_ownership.go`, `web/bridge/factory_prompts.go`, `web/bridge/factory_provider_pool_schedule.go`, `web/bridge/factory_pool_agent_test.go`.

**Steps:**

1. Move the choice inside `dispatchAdmitted` (the block that starts `if factoryPooledTurn(e.Kind) && e.PoolRoute == nil`) into `choosePoolRoute`, unchanged for a pool with no agent.
2. Run it for two cases. For `implement` and `review`, over `factorySeatRoutes(i, routes, e.Worker)`; for a review that is every route. For a `spawn` whose `WorkerRole` is `implementer`, over all of `factoryApprovedPoolRoutes(i, "implement")`, and only when `factoryPoolHasAgent` is true of them. When it has no room, `notePoolWant` and return, as today. The recorded `PoolRoute` and `PoolReason` ride the dispatch append already there.
3. `factoryPooledTurn` does not change: a spawn holds no reservation, the turn after it does. `factoryItemPoolRoute` and `factoryItemPoolReason` also read a spawn's route, so a starting item says who it starts on. A spawn that chose a Marshal model keeps its route too; the first turn chooses again among models.
4. `spawnFactoryWorkerFrom`: for an implementer, find the effect `effectID` in `item.Effects`; when its `PoolRoute` names an agent, `routing` is `factoryPoolAgentRouting(*route)`. `auto` is then true (L11); a pinned route keeps `conf.ImplementerAuto`. Everything after (`factoryWorkerAgent`, the options, the worker's `Agent` label) then works as for a pinned route. The item handed to the spawn must be the one the dispatch append returned; `dispatchAdmitted` already replaces `e` from it, so check that the item passed on is `dispatched` too.
5. `factoryWorkerTurnRoute` answers nil for an agent route: an agent's session takes no model routing.
6. The fresh resume in `factory_ownership.go` (the code around `agentLabel := factoryRouteAgentLabel(route)`) takes its route from `factoryWorkerSeat(item, &previous)` when that answers, before the agent is resolved, and its `auto` is then true as well.
7. `factory_prompts.go`, at the comment "its prompt has no delegation section": the section is also left out when `factoryWorkerSeat(item, effect.Worker)` answers.

**Tests:** `TestASpawnChoosesTheAgentFirstInItsOrder`; `TestASpawnPassesOverAFullAgent`; `TestASpawnWaitsWhenEveryRouteIsFull`; `TestAPoolWithNoAgentChoosesNothingAtItsSpawn`; `TestAnAgentWorkersTurnStaysOnItsAgent`; `TestAModelWorkersTurnNeverTakesTheAgent`; `TestAnAgentPoolTurnSendsNoModelRouting`; `TestAPoolSpawnStartsTheAgentWithItsOptions` (session start carries `claude`, model `haiku`, effort `low`, and Auto on though the item's is off); `TestAPinnedAgentKeepsTheItemsAuto`; `TestAFreshResumeKeepsThePoolsAgent`; `TestAnAgentPoolWorkersPromptHasNoDelegation`.

**Verify:** `go test ./web/bridge -run 'TestASpawn|TestAPool|TestAnAgent|TestAModelWorker|TestAFreshResume|TestFactoryProviderPool|TestPooled|TestAReview' -count=1` passes.

**Commit:** `provider-lists: task 4 — the spawn chooses and the worker starts on the agent`, `Plan-step: 4`.

## Task 5: another worker takes over when the agent runs out

**Goal:** an item on an agent with no room moves to a free route in the same round (L7).

**Files:** `web/bridge/factory_pool_agent.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_hold.go`, `web/bridge/factory_provider_usage.go`, `web/bridge/factory_provider_limits.go`, `web/bridge/factory_pool_agent_test.go`.

**Steps:**

1. Write `implementerMustMove` from `factoryWorkerSeat` and `choosePoolRoute`: false with no seat; false when the seat's own route can be chosen; else whether any other approved route can.
2. In `deriveFactoryEffect`, directly before the line `if stepGate != nil && factoryLaneEffects[kind] && !stepGate(kind, role)`, add the move. Placement matters: every rule that turns a parked worker's step into a resume has run by then, and the lane gate has not.

```go
if mustMove != nil && kind == "resume" && role == "implementer" &&
	(resumeTo == "" || resumeTo == "implement") && base == "" && directCI == nil &&
	conflictRepair == "" && factoryUnpublishedRoundStep(i) == "" && mustMove(i) {
	kind, round = "spawn", 0
}
```

   A resume that leads to a restack, an update, a describe, a conflict repair or a check repair is left alone and waits for its agent. When the item's parked step (`factoryParkedResumeTo(i)`) is one of those, do not move it either.
3. A live worker due a turn: in `dispatchAdmitted`, when an `implement` effect finds no room, `e.Worker` has a seat and `implementerMustMove` is true, settle the prepared effect with `factorySettleParkedTurn(dst, last, msg, now, false)` in one `internalUpdate` of kind `provider_limited`, with a `factoryEventProviderLimited` history event, instead of `notePoolWant`. When that answers false, wait as today. `msg` reads: `<agent title> has no room, so another worker takes over this round`.
4. `providerHeld` and `providerWait` read a pool through `factorySeatRoutes` only when the item could not move; otherwise through every approved route, as they do now. So an item that can move is never shown as waiting.
5. Pass `mustMove` through the changed signatures.

**Tests** (reuse `poolFailoverEffects` and `schedulePoolItem`): `TestAnAgentThatRunsOutMidTurnIsReplaced` (limit error naming `agent:claude`; the item parks, spawns on the model route, and implements the same round number); `TestAnAgentAtItsThresholdIsReplacedBeforeItsTurn`; `TestAnItemWaitsWhenNoOtherRouteIsFree`; `TestAnAgentWithRoomIsResumed`; `TestARestackWaitsForItsAgent`; `TestAModelWorkerIsNeverReplacedByTheMove`.

**Verify:** `go test ./web/bridge -run 'TestAnAgent|TestAnItemWaits|TestARestack|TestAModelWorker|TestPooledItemFailsOver|TestHold' -count=1` passes, and `go test -race ./web/bridge -run 'TestAnAgentThatRunsOut|TestAnAgentAtItsThreshold' -count=1` passes.

**Commit:** `provider-lists: task 5 — another worker takes over when the agent runs out`, `Plan-step: 5`.

## Task 6: the unfinished work goes along

**Goal:** the new worker's checkout holds what the first one had done, and it is told so (L8).

**Files:** `web/bridge/factory_handover.go`, `web/bridge/factory_handover_test.go`, `web/bridge/factory_workers.go`, `web/bridge/factory_prompts.go`.

**Steps:**

1. `carryUnfinishedWork` reads both agents from `g.fleet.ws.Agent`, making the comparisons `ownedCheckout` makes except that `from` is parked. `g.checkout` cannot be used for `from`: it refuses a parked worker. The order is the contract, and every git call goes through `g.git`:

```text
in from:  head    = rev-parse HEAD
in to:    toHead  = rev-parse HEAD
in from:  merge-base --is-ancestor toHead head     refuse when it fails
          nothing to carry when head == toHead and status --porcelain is empty
          add -A ; tree = write-tree ; snap = commit-tree tree -p head
          update-ref <factoryHandoverRef> snap ; reset --quiet HEAD
in to:    fetch <from's checkout> <factoryHandoverRef>
          reset --hard snap ; reset --quiet <head>
in from:  update-ref -d <factoryHandoverRef>
```

   The last two steps in `to` leave the commits on the branch and the rest as uncommitted changes, deletions and new files included. Use `factoryGitArgs` for `commit-tree`, as `checkpointWorkerWorktree` does. `reset --quiet HEAD` and the ref's deletion in `from` run on the error paths too.
2. In `spawnFactoryWorkerFrom`, just before it returns the new worker, call it when `role` is `implementer` and `factoryHandoverFrom(item, effectID)` answers. An error is logged with `slog` (item, both agents, the reason) and does not fail the spawn.
3. `buildFactoryPromptWithCheckout` for `implement`: when the caller found the new worker's checkout ahead of the round's published head or with changes before its first turn, and `factoryHandoverFrom` answers for its spawn effect, add: `Another worker began this round and its provider ran out. Its unfinished commits and changes are in your checkout: read them with git log and git status, keep what is right, and carry on from there.` Pass it as a new string argument beside `checkoutBehind`, empty for every other caller, so their prompts stay byte for byte the same.

**Tests** (extend `factoryGitFixture`): `TestCarryUnfinishedWork` (one commit, one edited, one deleted and one new file arrive; the commit on the branch, the rest uncommitted; the first checkout unchanged and its ref gone); `TestCarryNothingFromACleanCheckout`; `TestCarryRefusesAnUnrelatedCheckout` (the new checkout is untouched); `TestAHandoverIsOnlyFromAPoolsAgent`; `TestTheNewWorkerIsToldOfTheUnfinishedWork`; `TestAFailedCarryDoesNotFailTheSpawn`.

**Verify:** `go test ./web/bridge -run 'TestCarry|TestAHandover|TestTheNewWorker|TestAFailedCarry|Prompt' -count=1` passes.

**Commit:** `provider-lists: task 6 — the unfinished work goes along`, `Plan-step: 6`.

## Task 7: the documents

**Goal:** the two documents say what now happens.

**Files:** `docs/priority-routing/feature-spec.md`, `docs/external-agents/README.md`.

**Steps:** in the first, replace the "Left for later" entry on outside agents with a pointer to `docs/provider-lists/feature-spec.md`. In the second, under "Building with one in the factory", add a paragraph: a host pool may hold `agent:claude/haiku`, with `thinking` as its effort; the implementer's start chooses it; when it runs out a new worker takes the round and the unfinished work; it is for builds only; it runs with Auto on; the project must be allowed or the route is left out.

**Verify:** `git diff --check` is clean.

**Commit:** `provider-lists: task 7 — the documents`, `Plan-step: 7`.

## Final verification

```bash
gofmt -l web/bridge            # prints nothing
go vet ./web/...
go test ./web/bridge -run 'TestWebIsStdlibOnly' -count=1
scripts/test.sh                # the packages this diff can affect, uncached
```

## Integration note

No stored data changes shape. A host whose pools hold no `agent:` route behaves as before. An older daemon reading a pool with one refuses that pool at approval with "provider unavailable", so take the route out before going back to an older build.

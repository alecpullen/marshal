# Factory steady checks — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `factory-steady-checks`
**Needs** None.
**Authored against** `main` at `411fdcf9f`. Re-find each anchor on your base.
**Executed as** one commit per task, `factory-steady-checks: task N — <title>`.
**Skill:** `marshal-writing-plans`

## Goal

An item whose checks have not changed is not written again, and an item held by a
not-alongside edge says so.

## Non-goals

Scheduling rules, observation cadence and the journal format.

## Assumptions (verified at the base)

- `githubForge.ObserveFactoryCI` ranges over `runs` (a `map[FactoryCheckKey]factoryRun`)
  and `statuses` (a map by context) when it appends to `ci.Checks`.
- `factoryCISameInSubstance` is in `web/bridge/factory_lanes.go`, around line 300, and is
  called only by `factorySameInSubstance` there.
- `FactoryCheckKey` has `Kind`, `Name` and `AppID`. It is comparable, since it is a map key.
- `contract.FactoryWaitingNeed` is in `web/bridge/contract/factory_status.go`, around line
  146. `factory_queue_context.go` maps `"need"` and `"not_alongside"` to it at around line
  1147. `q.waiting(i)` answers the reason and the item ids.

## Task 1: one order for checks

**Files:** `web/bridge/forge_github_factory.go`, `web/bridge/factory_lanes.go`, and their
tests.

**Steps:**
1. Add `func factorySortChecks(checks []FactoryCheck)` in `factory_lanes.go`. It sorts by
   `Key.Kind`, `Key.Name`, `Key.AppID`, then `ID`.
2. Call it in `ObserveFactoryCI` before `ci.Complete = true`.
3. In `factoryCISameInSubstance`, sort both copies with it before the comparison. The copies
   are already private to the function, so neither argument is reordered.

**Tests:**
- `TestObserveFactoryCIStableOrder`: the same `httptest` response read 20 times gives the same
  list.
- `TestCISameInSubstanceIgnoresOrder`
- `TestCISameInSubstanceSeesChanges`: a new conclusion, an added check and a removed check.
- `TestUnchangedChecksWriteNothing`: two controller passes over a parked item, with its checks
  shuffled between them, leave its version unchanged.

**Verify:** `go test ./web/bridge -run 'StableOrder|SameInSubstance|UnchangedChecks' -count=1`

## Task 2: name the wait

**Files:** `web/bridge/contract/factory_status.go`, `web/bridge/factory_queue_context.go`,
`web/bridge/mcp_factory_tools.go`, the generated Dart, the Studio file that words
`waitingOn`, and tests.

**Steps:**
1. Add `FactoryWaitingNotAlongside = "not_alongside"`, and `WaitingItems []string` with
   `json:"waitingItems,omitempty"` on the item status.
2. Where the status calls `q.waiting(i)`, keep the ids it answers. Return
   `FactoryWaitingNotAlongside` for `not_alongside`, and fill `WaitingItems` for both reasons.
3. Carry both through the compact MCP status, and list the new value in its description.
4. Regenerate Dart:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
5. In the Studio, find where `waitingOn`'s `need` value is worded:
   `grep -rn "waitingOn\|factoryWaitingNeed" app/lib/src/model`. Add the new value beside it as
   "Waiting for <title> to finish", linked to the first partner, with "and N more" when there
   are several. An unknown value must keep its existing fallback.

**Tests:** `TestStatusNotAlongsideNamesPartner`, `TestStatusNeedNamesNeeds`, and a Dart model
test for one partner and for several.

**Verify:** `go test ./web/bridge/... -run 'Status|Waiting' -count=1` and
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```

Also run the app's test suite, as AGENTS.md describes it.

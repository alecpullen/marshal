# Factory hold release faults — implementation plan

**Goal:** six confirmed faults in Hold 2's release, take-over and overdue paths are fixed.
**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key:** `factory-hold-release-faults`
**Needs:** Factory hold 2 (87f2cf61, #717). Every name below exists once it has merged.
**Authored against:** #717's head `91e4bfcfd`.

## Non-goals

- New hold actions, wire fields or Studio changes.
- `factoryAdoptForwardHead`'s behaviour for its existing caller, which always has a pull request.

## Assumptions (verified at the base)

- `web/bridge/factory_hold.go`: `factoryApplyReleaseHold` has the branch `if forward {`, which reads
  `i.PRs[len(i.PRs)-1]`. `factoryHoldHead` falls back to the last round's head when no pull request has one.
  `scheduleHeldItem` writes `hold_overdue` through `c.internalUpdate`. `factoryHoldReleaseRecorded` words the release.
- `web/bridge/factory_adopt_head.go`: `factoryRoundAdoptsHead(i, head)` moves the latest round to a head and clears
  its CI, and does not read `i.PRs`.
- `web/bridge/marshal_limits.go`: `marshalMayActAlone` is called only by `marshalCallMayActAlone(binding, …)` and by
  tests. `MarshalSessionBinding` has `SessionID`.
- `web/bridge/occurrences.go`: the hold asks use the ids `<holdID>:taken-over`, `<itemID>:taken-over` and
  `<itemID>:released`.
- `web/bridge/mcp_factory_tools.go`: the `apply` closure sets `p.ActorFor = c.Person` before `factoryToolActApply`,
  which fills `ActorFor` from `ActorFrom(ctx)` only when it is empty.
- `web/bridge/factory_hold_release_test.go` has `releaseTestItem`, `releaseEvidence` and `releaseCommand`.

## Contracts

```go
// web/bridge/factory_hold.go

// factoryHoldEventID names one hold event for the occurrence ledger, so two
// releases of one item are two announcements.
func factoryHoldEventID(itemID string, ev FactoryEvent) string

// web/bridge/marshal_limits.go

// marshalMayActAlone gains the caller's session. A hold is Marshal's own when
// its owner is an agent of that name; an empty session owns nothing.
func marshalMayActAlone(item FactoryItem, cmd FactoryCommand, sessionID string, recent []contract.MarshalAction, now time.Time) bool
```

## Task 1: a release without a pull request, and the overdue race

**Goal:** a release cannot panic, and an extended hold is not asked about early.

**Files:** `web/bridge/factory_hold.go`, `web/bridge/factory_hold_release_test.go`.

**Steps:**

1. In `factoryApplyReleaseHold`'s `if forward {` branch, when `len(i.PRs) == 0`, call
   `factoryRoundAdoptsHead(i, ev.RemoteHead)` in place of building `observed` and calling `factoryAdoptForwardHead`.
   Do not change `i.State` there. The history entry, clearing the hold, `factoryHoldReleaseRecorded` and the
   `finished` mode stay the same for both cases.
2. In `scheduleHeldItem`'s `hold_overdue` mutation, replace the test `dst.Hold == nil || dst.Hold.AskedAt != nil` with
   `!factoryHoldOverdue(*dst, now)`, which covers both. When `internalUpdate` answers `ErrFactoryConflict`, keep `i`
   as it is and go on to the observation instead of returning the error.

**Tests:**

- `TestReleaseForwardWithoutPullRequest`: a round with a head, no pull request and a branch that moved forward. The
  release succeeds, the hold is gone, the round has the new head, and the next step chosen is `create_pr`.
- `TestReleaseFinishedWithoutPullRequest`: the same with mode `finished`. It succeeds and does not panic.
- `TestOverdueSkipsAHoldJustExtended`: the hold is extended between the read and the write. `AskedAt` stays nil and
  no `hold_overdue` entry is written.

**Verify:** `go test ./web/bridge -run 'Release|Overdue|Hold' -count=1` passes.

## Task 2: who released it, and one announcement for each event

**Goal:** the notices are true, and each is sent once.

**Files:** `web/bridge/factory_hold.go`, `web/bridge/occurrences.go`, `web/bridge/factory_hold_release_test.go`.

**Steps:**

1. In `factoryHoldReleaseRecorded`, use the owner's wording when the hold's owner and the caller are both
   `contract.ActorUnidentified`. Leave `factoryHoldOwnedBy` as it is: other callers rely on its answer.
2. Add `factoryHoldEventID`, answering `<itemID>:<ev.Kind>:<ev.At in Unix nanoseconds>`.
3. In `occurrences.go`, use it for the take-over and the release asks, in place of the three ids. The overdue ask
   uses `<holdID>:<AskedAt in Unix nanoseconds>`, so a hold that is extended and passes its new end asks again.

**Tests:**

- `TestUnnamedReleaseIsNotSomeoneElse`: with both unnamed, the read holds no release ask.
- `TestNamedReleaseByAnotherStillTells`: a different named person's release still raises one.
- `TestTwoReleasesAreTwoOccurrences`: two releases a minute apart have different ids.
- `TestTakeOverKeepsItsIDAfterRelease`: the take-over ask's id is the same before and after the release.

**Verify:** `go test ./web/bridge -run 'Release|TakeOver|Occurrence' -count=1` passes.

## Task 3: Marshal's own hold, and the verified person

**Goal:** Marshal acts alone only on its own hold, and a verified name is not replaced.

**Files:** `web/bridge/marshal_limits.go`, `web/bridge/marshal_limits_test.go`, `web/bridge/mcp_factory_tools.go`,
`web/bridge/factory_hold_release_test.go`.

**Steps:**

1. Give `marshalMayActAlone` the `sessionID` argument. `hold` answers `item.Hold == nil`. `release_hold` answers true
   only when the owner's kind is `contract.ActorAgent`, `sessionID` is not empty, and the owner's name equals it.
2. In `marshalCallMayActAlone`, pass `binding.SessionID`. Pass `""` in the existing tests of other commands.
3. In the `apply` closure of `mcp_factory_tools.go`, set `p.ActorFor` from `c.Person` only when `ActorFrom(r.Context())`
   does not answer a `contract.ActorPerson`.

**Tests:**

- `TestMarshalReleasesOnlyItsOwnHold`: its own session's hold is allowed. Another session's, the daemon owner's, the
  factory's and a person's are not.
- `TestVerifiedPersonBeatsClientPerson`: with both present the hold's `For` is the verified person. With only the
  client's person it is that one.
- Change `TestMarshalCannotTakeOver` to pass `"session-1"`, the owner its fixture already names.

**Verify:** `go test ./web/bridge -run 'Marshal|Person|Hold' -count=1` passes.

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/... -count=1
```

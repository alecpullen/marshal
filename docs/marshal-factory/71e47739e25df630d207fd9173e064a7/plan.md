# Release a forgotten hold from the Studio

**Goal.** The Studio offers anyone Release on a hold whose owner was asked about
its end time more than a day ago.

**Spec.** `docs/factory-hold-studio-release/feature-spec.md`, D1 to D4.

**Base.** `main` at `545a7adb9` with PR #734 at `de442ce6d`, which adds
`factoryHoldUnnamedPair` and changes the principal of `st.OwnerActions`.

**Non-goals.** The gate (`factoryHoldAdmits`), `ownerActions`, any Studio code,
and any change to what a caller may do.

**Contracts.** No new functions, types or wire fields.

## Task 1: The status lists what a caller who is not the owner may do

**Files.** `web/bridge/factory_status.go`, `web/bridge/factory_hold_gates_test.go`.

**Steps.**

1. In `factory_status.go`, in the `if item.Hold != nil` block, pass the
   `st.Actions` call this principal in place of its last argument, `nil`:

   ```go
   &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorClient}}
   ```

   Leave the earlier `Actions: factoryAdmittedActions(item, nil, ...)`, which
   serves an item that is not held, and leave `st.OwnerActions`.
2. Say in a comment there why it is this one: no caller at all is refused every
   hold command; an unidentified one may release a hold with no name, which a
   named caller may not; and a client with no name owns no hold.

**Tests.** `TestHeldStatusListsWhatAStrangerMayDo`, reading the status the way
`TestNamelessOwnerStatusListsReleaseAndExtend` does, with these rows:

| Hold | `actions` has | `actions` does not have |
|---|---|---|
| owned by a person named alice | `take_over` | `release_hold`, `extend_hold`, `stop`, `close` |
| owned by a client named laptop | `take_over` | `release_hold`, `extend_hold`, `stop`, `close` |
| no name | `take_over` | `release_hold`, `extend_hold`, `stop`, `close` |
| alice's, its owner asked 25 hours ago | `release_hold`, `take_over` | `extend_hold`, `stop`, `close` |

**Verify.** `go test ./web/bridge/ -run 'Hold|Held|FactoryStatus'`

## Task 2: The stubborn helper ignores the signal before it says it is ready

**Files.** `web/bridge/child_test.go`.

**Steps.** In `runHelperChild`, move the `if mode == "stubborn"` block that calls
`signal.Ignore(syscall.SIGTERM)` to before the line that prints `helper ready`.
The order is the fix: `TestRecycleEscalatesAStubbornGeneration` sends the signal
as soon as it reads that line. Say so in the block's comment. Leave the later
`stubborn` block, which keeps the process alive, where it is.

**Verify.** `go test ./web/bridge/ -run 'TestRecycle' -count=20`

## Task 3: The attach test waits for the stop before it lets the answer go

**Files.** `internal/app/studio_attach_test.go`.

**Steps.** In `TestStudioAttachRebuildRetargetsLiveRegistry`, after the worker
has reached the daemon (`<-arrived`) and before the goroutine that calls
`rt.stopStudioAttach()`:

1. Under `rt.mu`, replace `rt.studioAttachJoin` with a function that closes a new
   channel, `cancelled`, and then calls the join it replaced. The test that wraps
   the same field with `joined` shows the pattern.
2. Before `release()`, wait for `cancelled`, failing after 5 seconds.

`stopStudioAttach` calls the cancel and then the join, so once `cancelled` is
closed the worker's context is cancelled. Say that in the comment. Do not sleep,
and do not change `studio_attach.go`.

**Verify.** `go test ./internal/app/ -run 'TestStudioAttach' -count=20 -race`

## Task 4: Final verification

`go test ./web/... ./internal/app/ && go vet ./web/... ./internal/app/ && gofmt -l web internal/app`.
`gofmt -l` prints nothing. Add both files under
`docs/factory-hold-studio-release/` to the pull request.

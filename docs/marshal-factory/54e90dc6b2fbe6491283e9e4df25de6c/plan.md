# A project's process follows the daemon's build

**Goal.** After a daemon update, every project's shared process moves to the new build at its
next idle moment.

**Spec.** `docs/project-child-follows-build/feature-spec.md`.

**Base.** `main` at `8c4c64884`.

**Non-goals.** No change to the agent side (`internal/acp`), the contract, the Studio, the
TUI, or how generations are staged and pruned. No change to how fleet agents roll.

**Assumptions.** A project child is served over a socket (`Fleet.projectChildForRoot` sets
`Socket: f.socketOptions(root)`), so its record at `agentRecordPath(stateDir, Socket.Key)`
carries `MarshalDigest`, written at each spawn from the binary that was spawned
(`socket.go`). `Child.Recycle` spawns `Child.MarshalBin` again.

## Contracts

`web/bridge/restart.go`:

```go
// reasonNewBuild is the reason a project child on an older build is restarted
// for. It is the text the child itself gives (internal/acp/record.go).
const reasonNewBuild = "a new marshal build"

// childOnOlderBuild reports whether child's process was started from another
// marshal binary than the one a recycle would spawn. The digests decide, never
// the versions: the record is rewritten at each spawn, so a restart always ends
// the difference. It is false when either digest is unknown, which leaves the
// child's own answer to decide.
func (f *Fleet) childOnOlderBuild(child *Child) bool

// staleReasons is what a project child answered, with reasonNewBuild first when
// the daemon knows its build is older. The reason is never given twice, and
// answered is not modified.
func staleReasons(answered []string, olderBuild bool) []string
```

## Task 1: The sweep decides from the record

**Goal.** `SweepRestarts` treats a project child on an older build as stale whatever the child
says.

**Files.** `web/bridge/restart.go`, `web/bridge/restart_test.go`.

**Steps.**

1. Add the constant and the two functions. `childOnOlderBuild` returns false for a nil fleet
   or child, an empty `f.stateDir`, a nil `child.Socket`, or an empty `child.MarshalBin`. It
   reads the record with `readAgentRecord(agentRecordPath(f.stateDir, child.Socket.Key))` and
   the binary's digest with `digestOrEmpty(child.MarshalBin)`. An unreadable record or an
   empty digest on either side is false.
2. In `SweepRestarts`, directly after the `askProjectState` error check and before
   `len(state.Stale) == 0`:

   ```go
   state.Stale = staleReasons(state.Stale, f.childOnOlderBuild(child))
   ```

   Nothing below it changes: the waiting text, the build check, the second busy check and
   `recycleProjectChild` all read `state.Stale` already.
3. Extend the comment on `SweepRestarts` with one sentence on why the daemon checks too: a
   child runs from a private copy of its build that an update does not touch.

**Tests** in `restart_test.go`. The fake project child has no socket, so give the child a
`Socket` with a `StateDir` and `Key`, a `MarshalBin` script, and a record written with
`writeAgentRecord`. Set them under `pc.mu` before the sweep. `roll_test.go` shows the record's
fields.

- `TestAChildOnAnOlderBuildIsRestartedThoughItSaysItIsCurrent`: `project/state` answers no
  stale reasons, and the record names another binary's digest. One sweep gives generation 2
  and one note, "Restarting on v2: a new marshal build."
- `TestAChildOnTheCurrentBuildIsLeftAlone`: the record names the digest of `MarshalBin`. No
  build check, no note, generation 1.
- `TestAChildOnAnOlderBuildWaitsWhileBusy`: busy "a run in s-1" with no stale reasons. The
  child is kept, and the reported restart has the one reason and that waiting text.
- `TestAChildWithNoRecordedBuildDecidesForItself`: with no record, and with a record that has
  a version but no digest, a child that says it is current is kept.
- `TestStaleReasons`: a table of nothing, older only, a config reason with older (build
  first), and the build reason answered by the child as well (given once).

**Verify.** `CGO_ENABLED=1 go test ./web/bridge -run 'Restart|Stale|Build|Child|Roll' -count=1`

## Task 2: A restart ends the difference

**Goal.** Prove with a real process that one restart is enough.

**Files.** `web/bridge/restart_test.go`, or the existing test file that starts a
socket-served project child from a script, if one does.

**Steps.** Start a project child served over a socket from binary A, with the helpers the
socket tests use. Set `MarshalBin` to binary B, whose content differs. Sweep until the child's
generation is 2, then sweep again.

- `TestARestartedChildIsNoLongerOnAnOlderBuild`: after the first restart the record holds B's
  digest, and the second sweep leaves the generation at 2.

If this fails because the record keeps A's digest after a recycle, fix the record at the
spawn, not the comparison.

**Verify.** `CGO_ENABLED=1 go test ./web/bridge -run TestARestartedChildIsNoLongerOnAnOlderBuild -count=5`

## Task 3: Say it in the docs

**Files.** `docs/daemon/p6-daemon-lifecycle.md`.

**Steps.** Where "The reasons." describes "a new marshal build", add that the daemon also
gives this reason itself when the digest in the child's record is not that of the binary a
restart would run, because the child runs from a private copy an update does not change.

**Verify.** `git diff --check`

## Final verification

- `gofmt -l web` prints nothing, and `CGO_ENABLED=1 go vet ./web/...` is clean.
- `CGO_ENABLED=1 go test ./web/... -count=1`

**Integration.** One pull request. Nothing depends on it.

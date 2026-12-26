# Two tests that fail on a slow machine — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `unreliable-tests-tunnels-threads`
**Needs:** nothing.
**Base commit:** `main` at `0f3580e48` (#867). Anchors were checked there.
**Skill:** `marshal-writing-plans`

## Goal

Both tests pass on a slow machine and still catch the faults they were written for (U1–U3).

## Non-goals

Production code, other tests, longer fixed sleeps, and skipping either test.

## Assumptions (verified at the base)

- `internal/tunnels/tunnels.go`: when hosts are removed, the runner cancels each tunnel, waits for `t.stopped`, and only
  then removes `removedSockets`. `sshd_linux_test.go` waits for `masters(t, soloControl)` to be empty and then calls
  `os.Stat(solo.Socket)` and `os.Stat(soloControl)` once each.
- `web/bridge/thread_follow_test.go`: the test waits for `fx.store().Pending(rec.ID)` to clear, then sets
  `reg.sessions[...].Busy = true` under `reg.mu`. The registry clears `Busy` itself when a turn ends (`registry.go`,
  `registry_turn.go`), and nothing in the test waits for that.

## Contracts

No new declarations outside the two test files. Use each package's own `waitFor`.

## Task 1: Wait for what the tests mean

**Goal:** U1, U2 and U3 hold.

**Files:** `internal/tunnels/sshd_linux_test.go`, `web/bridge/thread_follow_test.go`.

**Steps**
1. Tunnel test: replace the two single `os.Stat` checks with a bounded `waitFor` for each path to be gone. Look in the same
   file for other single checks made straight after a master exits, and treat them the same way.
2. Thread test: before setting `Busy`, wait under `reg.mu` until the session's `Busy` is false and its first turn is
   recorded as ended. Find what the registry writes last at the end of a turn and wait for that; if `Busy` is not the last
   write, say in a comment which one is. Check the other tests in the file that set `Busy` by hand.
3. Prove U3 by hand and report it: with the removal in `tunnels.go` commented out the first test fails, and with the busy
   check in `threadFollowPass` commented out the second fails. Restore both.
4. Prove the race is gone: hold back the end of the turn, and the file removal, by a temporary 200 ms sleep in production
   code. Each old test fails and each new one passes. Remove the sleeps.

**Tests**
- `TestRealSSHDReconnectAndRemovalTearsDownWhatItOwned`, `TestThreadIsNotWokenDuringATurn`, both changed as above.

**Verify:** `go test -race ./internal/tunnels/ -run TestRealSSHD -count 20 && go test -race ./web/bridge/ -run TestThread -count 20 -cpu 1,4`

**Commit:** `Unreliable tests: the tunnel and thread tests wait for what they check` · `Plan-step: 1`

## Final verification

```bash
gofmt -l internal web && go vet ./... && go test ./internal/tunnels/... ./web/bridge/...
```

## Integration note

`git diff` holds two test files only.

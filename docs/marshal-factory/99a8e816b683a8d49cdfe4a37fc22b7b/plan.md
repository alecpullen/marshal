# Plan: the durable-restart tests stop the agents they start

**Goal:** when a `TestDurableDrain*` test ends, every process it started is gone and its folder is removed.

**Spec:** `docs/e2e-leftover-agents/feature-spec.md`

**Base commit:** `9e0074a05` (main)

**Non-goals:** any change outside `cmd/webbridge/drain_e2e_test.go`; the orphan rule; leftovers of earlier runs.

**Assumptions:** the file already uses `syscall.Mkfifo` and `syscall.Kill`-style signals, so it builds only where
process groups exist. The daemon writes one record per agent to `<state dir>/agents/<hash>.json`, with the process id
in `pid` (`agentRecord` in `web/bridge/socket.go`), and each agent leads its own process group.

## Contracts

All in `cmd/webbridge/drain_e2e_test.go`.

```go
// cleanup kills the daemon's process group, then the group of every agent the
// daemon recorded, and waits up to five seconds for each to be gone. An agent
// outlives its daemon by design, so nothing else would stop it. It fails the
// test for an agent that is still running, and is safe to call when no daemon
// runs: the agents of one that stop ended are still there.
func (d *e2eDrain) cleanup()

// agentPIDs is the process id in each agent record in the instance's state
// directory. A record that cannot be read, or that names no process above 1,
// is left out.
func (d *e2eDrain) agentPIDs() []int

// processGone reports whether pid has ended. A process that has exited and has
// not been reaped counts as ended: in a container without an init, nothing
// reaps it.
func processGone(pid int) bool
```

## Task 1: Stop the agents in the fixture's cleanup

**Goal:** the fixture leaves no process and no folder.

**Files:** `cmd/webbridge/drain_e2e_test.go`

**Steps**

1. In `(*e2eDrain).start`, set `cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}` before `cmd.Start()`. The
   commands the daemon runs then share its group, and cleanup can end them with it.
2. In `(*e2eDrain).serve`, move `t.Cleanup(d.cleanup)` to directly before `d.start()`. Cleanups run last first, so it
   still runs before the folder is removed, which `newE2EDrain` registers.
3. Add `processGone`. It runs `ps -o stat= -p <pid>` and answers true when the output is empty or starts with `Z`.
4. Add `agentPIDs`. It reads `agents/*.json` under `d.stateDir`.
5. Replace the body of `cleanup`. The order matters: a daemon that is still running would start an agent again.

   ```go
   if d.cmd != nil && d.cmd.Process != nil {
   	_ = syscall.Kill(-d.cmd.Process.Pid, syscall.SIGKILL)
   	_, _ = d.cmd.Process.Wait()
   	d.cmd = nil
   }
   pids := d.agentPIDs()
   for _, pid := range pids {
   	_ = syscall.Kill(-pid, syscall.SIGKILL)
   }
   ```

   Then, for each pid, poll `processGone` every 20 ms for at most five seconds. When the time runs out, call
   `d.t.Errorf` with the pid and go on to the next one.

**Tests**

- `TestE2EDrainCleanupStopsItsAgents`: start the fixture in a `t.Run` subtest with `serve(t, nil, "printf
  never-confirmed")` and one `d.spawnIdleAgent(d.projects[0], "idle")`. Inside the subtest, record `d.dir` and
  `d.agentPIDs()`, and fail if there are none. After the subtest returns, every recorded pid is `processGone`, and
  `os.Stat(d.dir)` answers `os.ErrNotExist`.

**Verify**

```bash
go test ./cmd/webbridge -run 'TestE2EDrainCleanupStopsItsAgents|TestDurableDrain' -count=1 -timeout 5m
pgrep -f '^/tmp/marshal-e2e-[0-9]+/' | wc -l
```

The tests pass, and the count is 0 when no other run of them is in progress. Before the change the new test fails on a
process that is still running.

## Final verification

```bash
gofmt -l cmd/webbridge
go vet ./cmd/webbridge
go test ./cmd/webbridge -count=1 -timeout 10m
```

`gofmt` prints nothing, and the others pass.

## Integration note

Test-only. No behaviour, wire or configuration change, and nothing to deploy.

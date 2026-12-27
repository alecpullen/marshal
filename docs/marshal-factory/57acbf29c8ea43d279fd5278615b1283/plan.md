# Programs a worker leaves running are stopped — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `worker-leftover-processes`
**Needs:** nothing.
**Base commit:** `main` at `73d244c32` (#877). Anchors were checked there.
**Skill:** `marshal-writing-plans`

## Goal

The daemon's worker sweep stops the programs an ended factory worker left running, and never touches any other (P1–P5).

## Non-goals

Containerized workers; programs in a person's project, a conversation's or thread's folder, or a project's agent worktree; how a
command's process group is made or killed; anything on a system without `/proc`.

## Assumptions (verified at the base)

- `workspaceDirFor(stateDir, agentID)` (`web/bridge/worktree.go`) is `<stateDir>/work/<agentID>`.
- `Fleet.startWorkerTmpSweep` (`web/bridge/worker_tmp.go`) runs `logWorkerTmpSweep` once at start-up and every
  `workerTmpSweepInterval` (one hour), once per daemon. `StartRecovery` in `fleet.go` starts it.
- `Fleet.workerTmpAgentLive` answers false for an ordinary agent with no runtime, so it is too wide for a rule that stops
  programs. This plan adds a narrower one.
- `Fleet.ws.Agent(id)` answers the record; `FactoryItemID` and `FactoryParked` are its fields; `Fleet.runtimes` is guarded by
  `Fleet.mu`.
- `worker_tmp_linux.go` and `worker_tmp_other.go` hold the system-specific half of the sweep, by build tag. `web/` is standard
  library only.
- Seen on a real host: a leftover's `/proc/<pid>/cwd` reads `<stateDir>/work/<agentID>/app (deleted)` once the checkout is gone;
  its parent is the user's systemd; its `/proc/<pid>/cgroup` is the daemon's, `0::/…/marshal-daemon.service`.
- The daemon runs git and a worker's checks in a parked worker's checkout. Those are its own descendants.

## Contracts

`web/bridge/worker_processes.go` (new, every system):

```go
// workerProcessMinAge is how long a program must have run before the sweep may
// stop it: one that has just started may belong to a checkout being made.
const workerProcessMinAge = 10 * time.Minute

// workerProcessGrace is how long a program asked to end is given before it is
// made to.
const workerProcessGrace = 2 * time.Second

// workerProcess is one running program as the sweep reads it.
type workerProcess struct {
	PID int
	// Started is when it started, in clock ticks since the system did: with PID
	// it names one program, whatever the number is used for later.
	Started uint64
	// Name is the program's short name, never its command line.
	Name string
	// Dir is its working folder, without the mark of a deleted one.
	Dir string
	Age time.Duration
	// Ours reports that it runs as this process's user, in this process's own
	// systemd service group.
	Ours bool
	// Under reports that this process is one of its parents, or that its
	// parents could not be followed to the end.
	Under bool
}

// workerProcessSweep stops the programs that workers which have ended left
// running in their checkouts (worker-leftover-processes P2).
type workerProcessSweep struct {
	// work is the folder that holds the checkouts: <stateDir>/work.
	work string
	// ended reports whether the worker is parked or its record is gone.
	ended func(agentID string) bool
	// list reads every program; one that cannot be read in full is left out.
	list func() []workerProcess
	// read reads one program again, and false when it is gone or unreadable.
	read func(pid int) (workerProcess, bool)
	// signal asks a program to end, or makes it with force.
	signal func(pid int, force bool) error
	grace  time.Duration
}

// workerOf names the worker whose checkout dir is in, or is, and "" when dir is
// not in a checkout.
func (s workerProcessSweep) workerOf(dir string) string

// leftover reports whether p may be stopped: every mark of P2 holds.
func (s workerProcessSweep) leftover(p workerProcess) bool

// run stops what it finds and answers the programs it signalled. Each one is
// read again before each signal, and is skipped unless it is still the same
// program and still a leftover.
func (s workerProcessSweep) run() []workerProcess

// workerEnded reports whether agentID's checkout belongs to no worker that can
// still run: its record is gone, or it is a parked factory worker with no
// runtime. An ordinary agent's record answers false, running or not.
func (f *Fleet) workerEnded(agentID string) bool

// stopWorkerLeftovers runs the sweep once and logs what it stopped: how many,
// and each one's name and worker (P5). It does nothing on a system it cannot
// read, or when this process is not in a systemd service.
func (f *Fleet) stopWorkerLeftovers()

// workerLeftoverWords names each stopped program for the log, "name (worker id)",
// ten at most. It says no folder and no command line.
func workerLeftoverWords(stopped []workerProcess, workerOf func(string) string) []string
```

`web/bridge/worker_processes_linux.go` (new), and the same three functions in `worker_processes_other.go` (`!linux`), where
`workerProcessReader` answers false and the other two are never reached:

```go
// workerProcessReader reads programs from proc, "/proc" in the daemon, as this
// process, self. It answers false when self is not in a systemd service group,
// or when proc cannot say.
func workerProcessReader(proc string, self int) (list func() []workerProcess, read func(int) (workerProcess, bool), ok bool)

// workerServiceGroup is the control group named in a /proc/<pid>/cgroup file,
// and false when it is not a service's: its last part must end in ".service".
func workerServiceGroup(cgroup string) (string, bool)

// signalWorkerProcess sends SIGTERM, or SIGKILL with force, to pid alone. A
// program that has already gone is no error.
func signalWorkerProcess(pid int, force bool) error
```

## Task 1: The rule and the sweep

**Goal:** the choice of what to stop, and the two signals, without reading the system.

**Files:** `web/bridge/worker_processes.go`, `web/bridge/worker_processes_test.go`.

**Steps:**
1. Declare the constants and types. `workerOf` cleans both paths, requires `work` plus a separator as a prefix, and answers the
   first path part after it. `work` itself is in no checkout.
2. `leftover` is true only when `Ours`, not `Under`, `Age >= workerProcessMinAge`, `workerOf` names a worker, and `ended` says that
   worker has ended.
3. `run` works in this order, because each signal must be sent only to a program read just before it:

```go
	for _, p := range s.list() { // ask
		again, ok := s.read(p.PID)
		if !ok || again.Started != p.Started || !s.leftover(again) {
			continue
		}
		if s.signal(p.PID, false) == nil {
			asked = append(asked, again)
		}
	}
	// wait s.grace once for all of them, and only when one was asked
	for _, p := range asked { // make
		again, ok := s.read(p.PID)
		if !ok || again.Started != p.Started || !s.leftover(again) {
			continue
		}
		_ = s.signal(p.PID, true)
	}
```

   A program that `leftover` refuses in the first loop is skipped without being read again.

**Tests** (`worker_processes_test.go`; a table of `workerProcess` values and a `signal` that records):
- `TestLeftoverNeedsEveryMark`: a program with every mark is stopped; one case for each mark taken away is not.
- `TestLeftoverOfADeletedCheckout`: a worker whose record is gone counts as ended.
- `TestWorkerOfReadsTheCheckout`: a folder inside a checkout, the checkout itself, `work` itself, `work-other/x`, and a path with
  `..` that leaves `work`.
- `TestASweepAsksThenMakes`: one that ends when asked gets one signal; one that stays gets the second.
- `TestASweepNeverSignalsAReusedNumber`: `read` answers another `Started` before the first signal, and before the second.
- `TestASweepStopsWhenTheWorkerComesBack`: `ended` turns false between the two signals, and the second is not sent.

**Verify:** `go test ./web/bridge/ -run 'Leftover|WorkerOf|ASweep' -count=1`

**Commit:** `worker-leftover-processes: task 1 — which programs are leftovers`, trailer `Plan-step: 1`

## Task 2: Reading programs on Linux

**Goal:** `list` and `read` answer what `/proc` says, and leave out what it does not.

**Files:** `web/bridge/worker_processes_linux.go`, `web/bridge/worker_processes_other.go`,
`web/bridge/worker_processes_linux_test.go`.

**Steps:**
1. `workerServiceGroup` reads the version 2 line, `0::<path>`; any other content answers false.
2. For each program read `stat`, `cwd`, `cgroup` and the owner of its folder in `proc`. An error in any of them leaves the program
   out. Take `stat`'s fields after its last `)`, since a name can hold spaces and brackets: the state is the first, the parent the
   second, the start time the twentieth. The name is between the first `(` and the last `)`. Leave out a program whose state is `Z`.
3. Remove one trailing ` (deleted)` from `cwd`.
4. `Age` is the first number of `<proc>/uptime` less `Started` divided by 100, the ticks in a second Linux gives programs.
5. `Under`: follow the parents from the program. Reaching `self` is true. Reaching 1 or 0 is false. A parent that cannot be read, or a
   chain longer than 256, is true, so a doubt leaves the program alone. The user's own systemd is an ordinary step on the way to 1.
6. `Ours`: the folder's owner is this process's user, and the group is the same as `self`'s.
7. `list` reads the parents of all programs once and shares them; `read` follows them afresh.
8. `worker_processes_other.go` declares the same functions, with `workerProcessReader` answering `nil, nil, false`.

**Tests** (a made-up `proc` folder in `t.TempDir()`, with files and links):
- `TestReaderReadsAnAdoptedLeftover`: a deleted folder's mark is removed, `Under` is false through the user's systemd, and the age is
  right.
- `TestReaderMarksTheDaemonsOwn`: a grandchild of `self` is `Under`.
- `TestReaderDoubtsABrokenChain`: a missing parent is `Under`.
- `TestReaderReadsANameWithBrackets`: the name `a) (b` and its start time.
- `TestReaderLeavesOutTheUnreadable`: no `cwd` link, no `stat`, and a program that has ended but was not collected.
- `TestReaderKeepsAnotherGroupApart`: another group is not `Ours`.
- `TestReaderNeedsAService`: `self` in `…/session-3.scope` answers false.

**Verify:** `go test ./web/bridge/ -run 'Reader' -count=1`, `GOOS=darwin CGO_ENABLED=0 go vet ./web/bridge/`

**Commit:** `worker-leftover-processes: task 2 — programs are read from /proc`, trailer `Plan-step: 2`

## Task 3: The daemon's sweep runs it

**Goal:** leftovers are stopped at start-up and every hour (P1, P5).

**Files:** `web/bridge/worker_processes.go`, `web/bridge/worker_tmp.go`, `web/bridge/worker_processes_test.go`,
`docs/dev-loop.md`.

**Steps:**
1. Add `workerEnded` and `stopWorkerLeftovers`. The second answers at once when `stateDir` is empty or the reader is not ok. It logs at
   info level, `webbridge: stopped programs ended workers left running`, with `count` and `programs`, a list of `name (worker id)`
   that is cut to the first ten. It logs no folder and no command line.
2. In `startWorkerTmpSweep` call it after both calls of `logWorkerTmpSweep`. Do not call it from `SweepWorkerTmpFor`, which runs for a
   worker that is about to try again.
3. In `docs/dev-loop.md`, after the paragraph on the hourly sweep in *Factory worker temp space*, say what is stopped, the marks it
   needs, and that nothing is stopped when the daemon is not a systemd service.

**Tests:**
- `TestWorkerEndedIsParkedOrGone`: no record and a parked factory worker are ended; a parked one with a runtime, a factory worker that
  is not parked, and an ordinary agent with no runtime are not. Use `parkedFixture`, as `TestParkingRemovesTheRootInBothPlaces` does.
- `TestStopWorkerLeftoversNamesNoCommandLine`: the logged words for a program hold its name and worker, and not its folder. It
  tests `workerLeftoverWords`.

**Verify:** `go test ./web/bridge/ -run 'WorkerEnded|StopWorkerLeftovers|WorkerTemp|Sweep' -count=1`

**Commit:** `worker-leftover-processes: task 3 — the worker sweep stops leftovers`, trailer `Plan-step: 3`

## Final verification

- `gofmt -l web` prints nothing; `go vet ./web/... ./cmd/webbridge`
- `go test ./web/... ./cmd/webbridge -count=1`
- `go test -race ./web/bridge/ -run 'Leftover|WorkerOf|ASweep|Reader|WorkerEnded' -count=1`
- No test signals a real program.

## Integration note

After the update, the daemon log says at start-up how many programs it stopped. Compare that with
`ps -eo pid,etimes,args | grep flutter_tester` before it. A leftover whose worker is still live stays until that worker is parked and
the next hourly sweep runs. Leftovers outside the daemon's service group, such as one from before the service existed, stay.

package bridge

// worker_processes.go decides which programs a worker that has ended left
// running in its checkout may be stopped (worker-leftover-processes).
//
// A command a factory worker runs can end and leave a program behind: a test
// runner's helper, a background server, a watcher. A command that times out
// has its process group stopped, but one that ends by itself does not, and
// nothing looks again. So the sweep the daemon already runs for worker temp
// space also stops the programs an ended worker left in its checkout (P1).
//
// The rule is deliberately narrow (P2): a program is stopped only when its
// working folder is a worker's checkout, that worker is not live, it runs as
// the daemon's user in the daemon's own systemd service group, it is not a
// descendant of the daemon, and it has run for long enough that it cannot
// belong to a checkout being made. Anything that cannot be read is left alone
// (P4).

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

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
func (s workerProcessSweep) workerOf(dir string) string {
	if s.work == "" || dir == "" {
		return ""
	}
	work := filepath.Clean(s.work)
	dir = filepath.Clean(dir)
	prefix := work + string(filepath.Separator)
	if !strings.HasPrefix(dir, prefix) {
		return ""
	}
	rest := dir[len(prefix):]
	if rest == "" {
		return ""
	}
	if i := strings.IndexByte(rest, filepath.Separator); i >= 0 {
		rest = rest[:i]
	}
	if rest == "" || rest == "." || rest == ".." {
		return ""
	}
	return rest
}

// leftover reports whether p may be stopped: every mark of P2 holds.
func (s workerProcessSweep) leftover(p workerProcess) bool {
	if !p.Ours || p.Under || p.Age < workerProcessMinAge {
		return false
	}
	id := s.workerOf(p.Dir)
	if id == "" {
		return false
	}
	return s.ended != nil && s.ended(id)
}

// run stops what it finds and answers the programs it signalled. Each one is
// read again before each signal, and is skipped unless it is still the same
// program and still a leftover.
func (s workerProcessSweep) run() []workerProcess {
	var asked []workerProcess
	for _, p := range s.list() { // ask
		if !s.leftover(p) {
			continue
		}
		again, ok := s.read(p.PID)
		if !ok || again.Started != p.Started || !s.leftover(again) {
			continue
		}
		if s.signal(p.PID, false) == nil {
			asked = append(asked, again)
		}
	}
	if len(asked) == 0 {
		return nil
	}
	// Wait once for all of them, and only when one was asked.
	if s.grace > 0 {
		time.Sleep(s.grace)
	}
	for _, p := range asked { // make
		again, ok := s.read(p.PID)
		if !ok || again.Started != p.Started || !s.leftover(again) {
			continue
		}
		_ = s.signal(p.PID, true)
	}
	return asked
}

// workerEnded reports whether agentID's checkout belongs to no worker that can
// still run: its record is gone, or it is a parked factory worker with no
// runtime. An ordinary agent's record answers false, running or not.
func (f *Fleet) workerEnded(agentID string) bool {
	if agentID == "" {
		return false
	}
	a, ok := f.ws.Agent(agentID)
	if !ok {
		return true
	}
	if a.FactoryItemID == "" || !a.FactoryParked {
		return false
	}
	f.mu.Lock()
	_, running := f.runtimes[agentID]
	f.mu.Unlock()
	return !running
}

// stopWorkerLeftovers runs the sweep once and logs what it stopped: how many,
// and each one's name and worker (P5). It does nothing on a system it cannot
// read, or when this process is not in a systemd service.
func (f *Fleet) stopWorkerLeftovers() {
	if f.stateDir == "" {
		return
	}
	list, read, ok := workerProcessReader("/proc", os.Getpid())
	if !ok {
		return
	}
	sweep := workerProcessSweep{
		work:   filepath.Join(f.stateDir, "work"),
		ended:  f.workerEnded,
		list:   list,
		read:   read,
		signal: signalWorkerProcess,
		grace:  workerProcessGrace,
	}
	stopped := sweep.run()
	if len(stopped) == 0 {
		return
	}
	slog.Default().Info("webbridge: stopped programs ended workers left running",
		"count", len(stopped), "programs", workerLeftoverWords(stopped, sweep.workerOf))
}

// workerLeftoverWords names each stopped program for the log, "name (worker id)",
// ten at most. It says no folder and no command line.
func workerLeftoverWords(stopped []workerProcess, workerOf func(string) string) []string {
	if len(stopped) > 10 {
		stopped = stopped[:10]
	}
	words := make([]string, 0, len(stopped))
	for _, p := range stopped {
		words = append(words, fmt.Sprintf("%s (%s)", p.Name, workerOf(p.Dir)))
	}
	return words
}

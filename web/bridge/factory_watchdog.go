package bridge

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/pprof"
	"sort"
	"time"
)

// factoryPassSlowStep is how long one step, or one item's visit, of a pass may
// take before the bridge logs it. A pass is a handful of forge reads each, and
// the loop's own poll delay is fifteen seconds by default: thirty seconds is
// where a step is worth a line in the log without being a stuck pass.
const factoryPassSlowStep = 30 * time.Second

// factoryPassRestartAfter is how long a pass may run before the bridge asks
// for a forced restart of the running build.
const factoryPassRestartAfter = 15 * time.Minute

// factoryPassRestartCap is how many times an hour the watchdog may restart the
// bridge.
const factoryPassRestartCap = 2

// factoryStuckDumpKeep is how many stuck-pass stack dumps are kept.
const factoryStuckDumpKeep = 10

// factorySchedulerStuck joins the scheduler vocabulary: a pass is stuck past
// the self-restart cap, so a person must look.
const factorySchedulerStuck = "stuck"

// factoryRestartLedger is restarts.json: the times the watchdog asked for a
// restart, newest last.
type factoryRestartLedger struct {
	At []time.Time `json:"at"`
}

func loadRestartLedger(path string) factoryRestartLedger {
	data, err := os.ReadFile(path)
	if err != nil {
		return factoryRestartLedger{}
	}
	var l factoryRestartLedger
	if err := json.Unmarshal(data, &l); err != nil {
		return factoryRestartLedger{}
	}
	return l
}

// within counts the restarts in the window ending at now.
func (l factoryRestartLedger) within(now time.Time, d time.Duration) int {
	n := 0
	for _, at := range l.At {
		if age := now.Sub(at); age >= 0 && age < d {
			n++
		}
	}
	return n
}

func saveRestartLedger(path string, l factoryRestartLedger) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SetSelfRestart installs how the controller asks for a forced restart of the
// running build. nil (the default) means the watchdog only dumps and reports.
func (c *FactoryController) SetSelfRestart(fn func(reason string)) {
	c.selfRestart = fn
}

// restartStuckPass asks for a forced restart once a pass has run for
// factoryPassRestartAfter, at most factoryPassRestartCap times an hour. Past
// the cap it reports scheduler: "stuck" so a person is told.
func (c *FactoryController) restartStuckPass(start time.Time) {
	now := c.now()
	if !factoryLockedRead(&c.healthMu, func() bool {
		// The pass the watcher was started for must still be the running one:
		// a stale watcher would otherwise restart a pass that already
		// returned, or mark the next pass as already restarted.
		return !c.health.restartAsked && c.health.passStartedAt.Equal(start)
	}) {
		return
	}
	if c.stuckDir == "" {
		return
	}
	ran := now.Sub(start)
	path := filepath.Join(c.stuckDir, "restarts.json")
	ledger := loadRestartLedger(path)
	if n := ledger.within(now, time.Hour); n >= factoryPassRestartCap {
		c.reportRestartCap(now, ran, n, start)
		return
	}
	persisted := ledger.within(now, time.Hour)
	ledger.At = append(ledger.At, now)
	if err := saveRestartLedger(path, ledger); err != nil {
		slog.Default().Warn("webbridge: could not record the stuck-pass restart", "err", err)
		// The failed write persisted nothing, so report only the restarts
		// the ledger held before the append.
		c.reportRestartCap(now, ran, persisted, start)
		return
	}
	// Writing the ledger touches the disk, which a pass that ran for 15
	// minutes may return during. Check the pass again under the lock, and
	// mark the restart asked only for the pass this watcher watched: a stale
	// watcher must not silence the next pass's watchdog.
	if !factoryLockedRead(&c.healthMu, func() bool {
		if !c.health.passStartedAt.Equal(start) {
			return false
		}
		c.health.restartAsked = true
		return true
	}) {
		return
	}
	if c.selfRestart != nil {
		c.selfRestart(fmt.Sprintf("the factory pass was stuck for %s", ran.Round(time.Minute)))
	}
}

// reportRestartCap marks the scheduler stuck and names the newest dump so a
// person knows what to look at. It does nothing when the pass that began at
// start has already returned, so a stale watcher does not report the new pass
// as stuck.
func (c *FactoryController) reportRestartCap(now time.Time, ran time.Duration, n int, start time.Time) {
	dump := factoryLockedRead(&c.healthMu, func() string { return c.health.stuckDump })
	message := fmt.Sprintf("the factory pass has been stuck for %s; it restarted itself %d times this hour, so a person must look: see %s", ran.Round(time.Minute), n, dump)
	reported := factoryLockedRead(&c.healthMu, func() bool {
		if !c.health.passStartedAt.Equal(start) {
			// Another pass began under the watchdog between the wake and the
			// read: that one's own watchdog speaks for it.
			return false
		}
		c.health.stuck = true
		c.health.lastError = message
		c.health.lastErrorAt = now
		c.health.restartAsked = true
		c.health.failures = max(c.health.failures, 1)
		return true
	})
	if !reported {
		return
	}
	slog.Default().Error("webbridge: the factory pass is stuck past the self-restart cap", "for", ran.Round(time.Minute).String(), "restarts", n, "dump", dump)
}

// writeStuckDump writes every goroutine's stack to dir/<start>.txt, prunes
// older dumps to factoryStuckDumpKeep, and returns the path written.
func writeStuckDump(dir string, start time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, start.UTC().Format("20060102T150405Z")+".txt")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	if err := pprof.Lookup("goroutine").WriteTo(f, 2); err != nil {
		f.Close()
		os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	entries, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil {
		return path, nil
	}
	sort.Strings(entries)
	for len(entries) > factoryStuckDumpKeep {
		os.Remove(entries[0])
		entries = entries[1:]
	}
	return path, nil
}

// passStep runs one named step of a pass: it names it for the watchdog, and
// logs it when it takes longer than factoryPassSlowStep.
func (c *FactoryController) passStep(name string, fn func() error) error {
	c.notePassWork("step " + name)
	return c.passTimed(name, fn)
}

// passTimed runs fn and logs it when it takes longer than
// factoryPassSlowStep.
func (c *FactoryController) passTimed(name string, fn func() error) error {
	start := c.now()
	err := fn()
	if d := c.now().Sub(start); d > factoryPassSlowStep {
		slog.Default().Info("webbridge: factory pass step was slow",
			"step", name, "for", d.Round(time.Second).String())
	}
	return err
}

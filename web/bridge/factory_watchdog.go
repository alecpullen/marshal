package bridge

import (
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

// factoryStuckDumpKeep is how many stuck-pass stack dumps are kept.
const factoryStuckDumpKeep = 10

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

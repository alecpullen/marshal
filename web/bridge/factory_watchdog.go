package bridge

import (
	"log/slog"
	"time"
)

// factoryPassSlowStep is how long one step, or one item's visit, of a pass may
// take before the bridge logs it. A pass is a handful of forge reads each, and
// the loop's own poll delay is fifteen seconds by default: thirty seconds is
// where a step is worth a line in the log without being a stuck pass.
const factoryPassSlowStep = 30 * time.Second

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

package bridge

import (
	"time"
)

// factorySchedulerHealth is what the Run loop remembers about its own passes:
// whether it is running, when a pass last succeeded, and the run of failures
// since. It is in memory on purpose — after a restart the factory starts over
// — and it is written only by Run, under healthMu.
//
// It is separate from factoryObserveState because the two answer different
// questions: this is the scheduler's own liveness, that is the forge's. They
// are read one after the other and never nested, so a health read can never
// take a lock the tick holds while it waits on the forge.
type factorySchedulerHealth struct {
	// running is set while Run is in its loop.
	running bool
	// stopped is set when Run has returned: nothing moves until the daemon
	// restarts or the process is replaced.
	stopped bool
	// lastPassAt is when a pass last completed without failing, or zero when
	// none has. It is the last good pass and not the last attempt, so a long
	// outage does not make a stale pass look current.
	lastPassAt time.Time
	// failures is the run of consecutive passes that failed, or 0 when the
	// last pass was good.
	failures int
	// lastError is what the most recent failed pass reported, or empty.
	lastError string
	// lastErrorAt is when that failure happened, or zero when none has.
	lastErrorAt time.Time
}

// The scheduler states a health read reports, in the closed vocabulary the
// contract promises.
const (
	factorySchedulerWaiting = "waiting"
	factorySchedulerRunning = "running"
	factorySchedulerStopped = "stopped"
	// factorySchedulerPaused is a person's halt of the host's factory. It is
	// more specific than running and less severe than stopped.
	factorySchedulerPaused = "paused"
)

// Health is how the factory's own machinery is doing (legibility spec D8): the
// scheduler's state and its last pass, the forge's pause, the model providers'
// pauses, the items that cannot be read, and nothing about any one item's work.
//
// It reads memory only. It takes healthMu and then obsMu, one after the other
// and never nested, so a health read can never hold a lock the running tick
// needs while it waits on the forge.
func (c *FactoryController) Health() FactoryHealth {
	if c == nil {
		return FactoryHealth{Scheduler: factorySchedulerStopped}
	}
	c.healthMu.Lock()
	h := c.health
	c.healthMu.Unlock()

	out := FactoryHealth{
		LastPassAt:  h.lastPassAt,
		Failures:    h.failures,
		LastError:   h.lastError,
		LastErrorAt: h.lastErrorAt,
	}
	switch {
	case h.stopped:
		out.Scheduler = factorySchedulerStopped
	case h.running:
		out.Scheduler = factorySchedulerRunning
	default:
		// Nothing has started it yet: start-up recovery has not admitted the
		// scheduler, which is short and is shown elsewhere.
		out.Scheduler = factorySchedulerWaiting
	}

	if hostPause := c.factoryPause(); hostPause != nil && out.Scheduler != factorySchedulerStopped {
		// A stopped scheduler is the more severe fact and keeps its word; a
		// paused one is a person's decision, which is what a client shows.
		out.Scheduler = factorySchedulerPaused
		out.Pause = hostPause
	}

	c.obsMu.Lock()
	pause := c.obs.pauseUntil
	failing := len(c.obs.failing)
	c.obsMu.Unlock()
	// A pause that has lifted is served as no pause at all: a client shows what
	// is true now, and a time in the past would read as a pause still on.
	if pause.After(c.now()) {
		out.ForgePausedTil = pause
	}
	out.FailingItems = failing
	if pauses := c.providerPauses(); len(pauses) > 0 {
		out.ProviderPauses = pauses
	}
	return out
}

// recordGoodPass notes a pass that completed without failing: the run of
// failures ends and the pass's own time is kept. A good pass and not a mere
// attempt, so a later failure leaves the last good time where it was.
func (c *FactoryController) recordGoodPass() {
	at := c.now()
	c.healthMu.Lock()
	c.health.lastPassAt = at
	c.health.failures = 0
	c.healthMu.Unlock()
}

// recordFailedPass notes a pass that failed: how many have failed in a row,
// what the pass reported and when. The error is the pass's own and not one of
// its items', so the health block says the scheduler is unwell without
// claiming which item is.
func (c *FactoryController) recordFailedPass(failures int, err error) {
	at := c.now()
	c.healthMu.Lock()
	c.health.failures = failures
	if err != nil {
		c.health.lastError = err.Error()
	}
	c.health.lastErrorAt = at
	c.healthMu.Unlock()
}

// factoryHealthReader is what the health route needs of the factory service. It
// is asked of the concrete API rather than added to FactoryAPI, so a transport
// that only serves the journal routes — and every fake that stands in for one —
// keeps implementing FactoryAPI unchanged, and the route answers 404 for it.
type factoryHealthReader interface {
	Health() FactoryHealth
}

// Health is how the factory's own machinery is doing, as the route serves it
// (legibility spec D8): the controller's health together with the daemon's own
// pending restart, which is the fleet's and not the scheduler's.
//
// It reads memory only. A service with no controller has no scheduler to show
// running, so it answers stopped rather than waiting: nothing will admit one.
func (a *factoryAPI) Health() FactoryHealth {
	if a == nil || a.controller == nil {
		return FactoryHealth{Scheduler: factorySchedulerStopped}
	}
	out := a.controller.Health()
	if a.fleet != nil {
		// The daemon's own restart is what a new build waiting to load is: the
		// route reports it beside the scheduler so a client can say both in one
		// read, and it stays nil when no build waits.
		out.Restart = a.fleet.ownRestart()
	}
	return out
}

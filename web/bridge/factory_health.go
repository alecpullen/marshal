package bridge

import (
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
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
	// passStartedAt is when the pass now running began, or zero when none is.
	// It is what separates a host that has not finished its first pass from
	// one whose pass has not returned: the first has no start and no good
	// pass, the second keeps a start that only grows (reliability finding 2).
	passStartedAt time.Time
	// passStep names the step that pass was in when it last said: a step of
	// the pass, or the loop the scheduler runs its items in. It is empty when
	// the pass has said nothing, and it is only read by the stuck-pass
	// warning.
	passStep string
	// passItems is the set of items the pass has in flight, by item id. The
	// concurrent schedule runs several at once (spec D3), so a stuck-pass
	// warning names the items as well as the step. It is guarded by healthMu,
	// and it is nil for a pass that said nothing.
	passItems map[string]bool
	// passWarnedAt is when the stuck-pass warning last fired for the running
	// pass, or zero when it has not. A pass that stays blocked repeats the
	// warning no more often than factoryPassStuckRepeat.
	passWarnedAt time.Time
	// stuckDump is the newest stack dump a stuck pass left, or empty. It is
	// kept across passes as the newest dump and is not cleared by beginPass.
	stuckDump string
	// stuck is set when the watchdog reached the self-restart cap for this
	// pass, so health reports scheduler: "stuck".
	stuck bool
	// restartAsked is set when this pass asked for a restart or reported the
	// cap, so the watchdog does not ask twice for the same pass.
	restartAsked bool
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

// factoryPassStuckAfter is how long one pass may run before the bridge says so.
// A pass is the assessment and then the tick over the host's items, a handful
// of forge reads each, and the loop's own poll delay is fifteen seconds by
// default: twenty of those delays is far past a pass that is making progress,
// and well inside the twenty minutes the pass of 14 December sat blocked before
// a person read the bridge's state by hand (reliability finding 2).
const factoryPassStuckAfter = 5 * time.Minute

// factoryPassStuckRepeat is how often that warning repeats while one pass stays
// blocked. A pass stuck overnight is still in the log at the end of it, and one
// that is merely slow for a few minutes does not fill the log while it moves.
const factoryPassStuckRepeat = 5 * time.Minute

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
	h := factoryLockedRead(&c.healthMu, func() factorySchedulerHealth { return c.health })

	out := FactoryHealth{
		LastPassAt:  h.lastPassAt,
		StuckDump:   h.stuckDump,
		Failures:    h.failures,
		LastError:   h.lastError,
		LastErrorAt: h.lastErrorAt,
	}
	// A pass that has not returned is served with the time it started, so a
	// client can tell a host that has not finished its first pass (no start, no
	// good pass) from one whose pass has been running for twenty minutes
	// (reliability finding 2). Absent when no pass is running, so an older
	// client reads the health block exactly as it did.
	if !h.passStartedAt.IsZero() {
		started := h.passStartedAt
		out.PassStartedAt = &started
		out.PassWork = h.passWorkText()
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
	// A stuck pass is blocking and takes precedence over running and paused.
	if h.stuck && !h.passStartedAt.IsZero() {
		out.Scheduler = factorySchedulerStuck
	}
	pause, failing := func() (time.Time, int) {
		c.obsMu.Lock()
		defer c.obsMu.Unlock()
		return c.obs.pauseUntil, len(c.obs.failing)
	}()
	// A pause that has lifted is served as no pause at all: a client shows what
	// is true now, and a time in the past would read as a pause still on.
	if pause.After(c.now()) {
		out.ForgePausedTil = pause
	}
	out.FailingItems = failing
	out.TokenRefusals = c.tokenRefusals()
	// The items the scheduler owes a step: in checking with their checks
	// finished on the head they pushed and nothing derived (design D6). The
	// journal is read here too — local state, never a forge call.
	out.IdleItems = c.countIdleItems()
	if pauses := c.providerPauses(); len(pauses) > 0 {
		out.ProviderPauses = pauses
	}
	// The providers a fresh reading holds the factory off are read after obsMu
	// is released: the holder is the fleet's, and it is never asked for under
	// this controller's observation lock.
	if holds := c.providerHolds(); len(holds) > 0 {
		out.ProviderHolds = holds
	}
	// The host's provider profiles as the factory is using them: caps,
	// reservations, requests in flight from the shared slot lease state, and
	// when a capacity wait lifts (factory provider pools design).
	if pools := c.providerPoolStatus(); len(pools) > 0 {
		out.ProviderPools = pools
	}
	// What each host pool would do with new work now, by priority: read after
	// obsMu is released, like the pool status above.
	if choices := c.poolChoices(); len(choices) > 0 {
		out.PoolChoices = choices
	}
	if c.store != nil {
		if _, host := c.factorySignalsAt(c.now()); len(host) > 0 {
			out.Signals = host
		}
	}
	return out
}

// countIdleItems counts the items that should be moving (design D6): an item
// in checking whose checks have finished on the head it pushed and whose
// derivation makes no step, waited on for longer than its ready poll interval.
// It reads the journal and the controller's own memory of the last observation
// only, so a health read makes no forge call.
func (c *FactoryController) countIdleItems() int {
	if c == nil || c.store == nil {
		return 0
	}
	items := c.store.List()
	q := c.queueContextFor(items)
	now := c.now()
	n := 0
	for _, i := range items {
		// The same reading the item's status takes: the worker is the one who
		// moves next and its checks have answered. An item the queue names a
		// reason for (a person's decision, an ask, a provider hold, a lane, a
		// slot, a disk floor) is not owed a step and is not counted.
		on, since := q.waitingOn(i, now)
		if on != contract.FactoryWaitingWorker {
			continue
		}
		if q.checksAnswered(i, since, now) {
			n++
		}
	}
	return n
}

// recordGoodPass notes a pass that completed without failing: the run of
// failures ends and the pass's own time is kept. A good pass and not a mere
// attempt, so a later failure leaves the last good time where it was.
func (c *FactoryController) recordGoodPass() {
	at := c.now()
	factoryLocked(&c.healthMu, func() {
		c.health.lastPassAt = at
		c.health.failures = 0
	})
}

// beginPass records that a pass has begun and starts the watchdog that says so
// if it does not return. The returned func records that the pass is over — the
// caller defers it, so a pass that fails and one that succeeds both clear the
// start (reliability finding 2).
//
// The record is the point: the running pass is the one thing that separates a
// host that has not finished its first pass from one whose pass will never
// return, and before this the two looked the same from outside.
func (c *FactoryController) beginPass() (end func()) {
	start := c.now()
	done := make(chan struct{})
	factoryLocked(&c.healthMu, func() {
		c.health.passStartedAt = start
		c.health.passStep = ""
		c.health.passItems = nil
		c.health.passWarnedAt = time.Time{}
		c.health.stuck = false
		c.health.restartAsked = false
	})
	go c.watchPass(start, done)
	var once sync.Once
	return func() {
		once.Do(func() {
			close(done)
			factoryLocked(&c.healthMu, func() {
				c.health.passStartedAt = time.Time{}
				c.health.passStep = ""
				c.health.passItems = nil
				c.health.passWarnedAt = time.Time{}
			})
		})
	}
}

// notePassWork names the step the pass now running is in, so the warning
// about a pass that does not return says where it stopped rather than only how
// long it has been. It does nothing when no pass is running, and it is the
// caller's job not to hold obsMu when it calls: a health read takes healthMu
// and then obsMu, never the other way round.
func (c *FactoryController) notePassWork(what string) {
	factoryLocked(&c.healthMu, func() {
		if !c.health.passStartedAt.IsZero() {
			c.health.passStep = what
		}
	})
}

// notePassItem marks one item as in flight in the pass now running, or out of
// flight when active is false. The concurrent schedule runs several items at
// once (spec D3), so the stuck-pass warning lists the items still running.
//
// It does nothing when no pass is running, and it is idempotent: a
// goroutine that recovers a panic and the defer that releases the item both
// mark it out of flight, and the second is a no-op.
func (c *FactoryController) notePassItem(id string, active bool) {
	if c == nil || id == "" {
		return
	}
	factoryLocked(&c.healthMu, func() {
		if c.health.passStartedAt.IsZero() {
			return
		}
		if !active {
			delete(c.health.passItems, id)
			return
		}
		if c.health.passItems == nil {
			c.health.passItems = map[string]bool{}
		}
		c.health.passItems[id] = true
	})
}

// factoryPassWorkItems is how many in-flight items a stuck-pass warning names
// (spec D3). A pass with more than this many stuck says how many of the first
// ones it lists, and the count is not cut off: the warning lists the sorted
// ids up to this many.
const factoryPassWorkItems = 10

// passWorkText is what the stuck-pass warning and health say the pass is
// doing: the step it is in, then the items it has in flight, sorted by id and
// capped at factoryPassWorkItems. A pass that said nothing answers empty.
func (h factorySchedulerHealth) passWorkText() string {
	items := make([]string, 0, len(h.passItems))
	for id := range h.passItems {
		items = append(items, id)
	}
	sort.Strings(items)
	more := 0
	if len(items) > factoryPassWorkItems {
		more = len(items) - factoryPassWorkItems
		items = items[:factoryPassWorkItems]
	}
	listed := strings.Join(items, ", ")
	if more > 0 {
		listed += fmt.Sprintf(" and %d more", more)
	}
	switch {
	case h.passStep == "" && len(items) == 0:
		return ""
	case len(items) == 0:
		return h.passStep
	case h.passStep == "":
		return "items " + listed
	default:
		return h.passStep + " (items " + listed + ")"
	}
}

// watchPass says in the log that the pass which began at start is still
// running, once it is older than a pass should be and again no more often than
// factoryPassStuckRepeat while it stays blocked. done is closed when the pass
// returns, which is the only other thing that ends it.
//
// The wait is the controller's own seam rather than the run loop's, so a test
// drives a five-minute threshold without sleeping and the loop's poll delay
// stays what the production loop waits on.
func (c *FactoryController) watchPass(start time.Time, done <-chan struct{}) {
	wait := factoryPassStuckAfter
	for {
		select {
		case <-done:
			return
		case <-c.passWatchAfter(wait):
		}
		select {
		case <-done:
			return
		default:
		}
		if c.noteStuckPass(start) {
			wait = factoryPassStuckRepeat
		}
		if c.now().Sub(start) >= factoryPassRestartAfter {
			c.restartStuckPass(start)
		}
	}
}

// factoryPassStuckError is the sentence health serves for a pass that has not
// returned: the log says the same thing, so a person reading the failure in
// the Studio is told the scheduler is in one pass rather than given a report
// that reads like a pass which failed for its own reasons.
func factoryPassStuckError(ran time.Duration) string {
	return "the factory pass has not returned after " + ran.Round(time.Second).String()
}

// noteStuckPass logs the pass that began at start if it is older than a pass
// should be and has not been reported inside the repeat interval. It reports
// whether it logged.
//
// A pass stuck past its bound is the scheduler's trouble and is reported as
// one in health too: the failures and the error time a failed pass sets, so a
// Studio reading the health block shows the scheduler is stuck rather than
// running (reliability finding 2, 17 December). The run loop's own run of
// failures is its own and is not touched here: this says the pass has not
// returned, and that pass's outcome, when it comes, is the loop's to count.
func (c *FactoryController) noteStuckPass(start time.Time) bool {
	now := c.now()
	ran := now.Sub(start)
	if ran < factoryPassStuckAfter {
		return false
	}
	work, reported, first := func() (string, bool, bool) {
		c.healthMu.Lock()
		defer c.healthMu.Unlock()
		if !c.health.passStartedAt.Equal(start) {
			// Another pass began under the watchdog between the wake and the
			// read: that one's own watchdog speaks for it.
			return "", false, false
		}
		if !c.health.passWarnedAt.IsZero() && now.Sub(c.health.passWarnedAt) < factoryPassStuckRepeat {
			return "", false, false
		}
		first := c.health.passWarnedAt.IsZero()
		c.health.passWarnedAt = now
		if c.health.failures < 1 {
			c.health.failures = 1
		}
		c.health.lastError = factoryPassStuckError(ran)
		c.health.lastErrorAt = now
		return c.health.passWorkText(), true, first
	}()
	if !reported {
		return false
	}

	attrs := []any{"for", ran.Round(time.Second).String()}
	if work != "" {
		attrs = append(attrs, "doing", work)
	}
	if first && c.stuckDir != "" {
		path, err := writeStuckDump(c.stuckDir, start)
		if err != nil {
			slog.Default().Warn("webbridge: could not write the stuck-pass dump", "err", err)
		} else {
			factoryLocked(&c.healthMu, func() { c.health.stuckDump = path })
			attrs = append(attrs, "dump", path)
		}
	}
	slog.Default().Warn("webbridge: factory pass is still running after a pass should have returned", attrs...)
	return true
}

// recordFailedPass notes a pass that failed: how many have failed in a row,
// what the pass reported and when. The error is the pass's own and not one of
// its items', so the health block says the scheduler is unwell without
// claiming which item is.
func (c *FactoryController) recordFailedPass(failures int, err error) {
	at := c.now()
	message := ""
	if err != nil {
		message = err.Error()
	}
	factoryLocked(&c.healthMu, func() {
		c.health.failures = failures
		if err != nil {
			c.health.lastError = message
		}
		c.health.lastErrorAt = at
	})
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

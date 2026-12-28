package bridge

import (
	"fmt"
	"time"

	"marshal/web/bridge/contract"
)

// factoryStalledKind is the decision an item asks when nothing is moving it and
// nothing explains the wait.
const factoryStalledKind = "stalled"

// factoryStalledAfter is how long an item goes without a step or a reason
// before it asks, on top of the item's own wait for checks.
// factoryStalledGap is the longest silence between two passes that still counts
// as one wait: after a pause of the factory or a restart the wait starts again.
const (
	factoryStalledAfter = 30 * time.Minute
	factoryStalledGap   = 10 * time.Minute
)

// factoryStall is the scheduler's memory of an item its last pass found nothing
// to do for: the version it saw, since when, and when it last looked.
type factoryStall struct {
	version  uint64
	since    time.Time
	lastSeen time.Time
}

// factoryStallPossible reports whether an item a clean pass derived nothing for
// may be stalled: it is running, holds no decision and no hold, is not ready,
// has no step in progress or prepared, and its observation carried no error.
func factoryStallPossible(i FactoryItem, obs FactoryObservation) bool {
	if obs.Error != "" || i.Decision != nil || factoryHeld(i) || i.State == "ready" || !factoryOwnsState(i.State) {
		return false
	}
	for _, e := range i.Effects {
		if e.Status != "completed" {
			return false
		}
	}
	return true
}

// factoryStallPatience is how long i may go without a step or a reason.
func factoryStallPatience(i FactoryItem) time.Duration {
	wait := factoryStalledAfter
	if n := len(i.Approvals); n > 0 {
		if secs := i.Approvals[n-1].Config.CIWaitSeconds; secs > 0 {
			wait += time.Duration(secs) * time.Second
		}
	}
	return wait
}

// factoryStallRoundWithoutHead reports whether the item's newest round has no
// pushed commit: no check can run on it, so awaiting checks explains nothing.
func factoryStallRoundWithoutHead(i FactoryItem) bool {
	return len(i.Rounds) > 0 && i.Rounds[len(i.Rounds)-1].HeadSHA == ""
}

// factoryStallReason words the decision: what the factory saw, and for how long.
func factoryStallReason(i FactoryItem, waited time.Duration) string {
	what := "Nothing is working on this item, and the factory found no next step for it."
	if factoryStallRoundWithoutHead(i) {
		r := i.Rounds[len(i.Rounds)-1]
		what = fmt.Sprintf("Round %d has no pushed commit, so no check can run on it, and nothing is working on it.", r.Number)
	}
	return fmt.Sprintf("%s It has been like this for %d minutes.", what, int(waited/time.Minute))
}

// forgetStall removes the item's stall memory.
func (c *FactoryController) forgetStall(id string) {
	if c == nil {
		return
	}
	factoryLocked(&c.obsMu, func() { delete(c.obs.stalls, id) })
}

// noteStall records that a clean pass found nothing to do for i, and raises the
// decision once that has lasted the patience and nothing explains it.
func (c *FactoryController) noteStall(i FactoryItem, obs FactoryObservation) error {
	if c == nil || c.store == nil {
		return nil
	}
	now := c.now()
	if !factoryStallPossible(i, obs) {
		c.forgetStall(i.ID)
		return nil
	}
	since := now
	c.obsMu.Lock()
	if c.obs.stalls == nil {
		c.obs.stalls = map[string]factoryStall{}
	}
	if prev, ok := c.obs.stalls[i.ID]; ok && prev.version == i.Version && now.Sub(prev.lastSeen) <= factoryStalledGap {
		since = prev.since
	}
	c.obs.stalls[i.ID] = factoryStall{version: i.Version, since: since, lastSeen: now}
	c.obsMu.Unlock()
	waited := now.Sub(since)
	if waited < factoryStallPatience(i) {
		return nil
	}
	q := c.newQueueContext()
	if reason, _ := q.waiting(i); reason != "" && reason != "ci" {
		c.forgetStall(i.ID)
		return nil
	}
	on, _ := q.waitingOn(i, now)
	explained := on != contract.FactoryWaitingWorker
	if on == contract.FactoryWaitingChecks && factoryStallRoundWithoutHead(i) {
		explained = false
	}
	if explained {
		c.forgetStall(i.ID)
		return nil
	}
	c.forgetStall(i.ID)
	_, err := c.internalUpdate(i, "stalled", func(dst *FactoryItem) error {
		factoryDecision(dst, factoryStalledKind, factoryStallReason(*dst, waited), now)
		return nil
	})
	return err
}

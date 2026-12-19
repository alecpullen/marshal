package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Multi-host factory design H7: a host that disappears costs only its
// unpublished work.

// factoryWaitUnreachable is the queue reason of an item placed on a host the
// home cannot reach (multi-host factory design H7, decision 1). Its placement
// is kept, no effect is sent to it, and the status names the host and since
// when.
const factoryWaitUnreachable = "unreachable"

// factoryHostLossNever is hostLossGrace's "never": the home records no host
// lost after a grace and waits for the host to answer again (design H7,
// decision 3).
const factoryHostLossNever = -1

// factoryHostReach is one host's reachability as the home last knew it
// (multi-host factory design H7, decision 1): a host is unreachable when its
// tunnel is down, or its capacity call has failed for two consecutive reads.
// It is the scheduler's memory, never the journal's.
type factoryHostReach struct {
	tunnelDown  bool
	tunnelSince time.Time
	failures    int
	failedAt    time.Time
	dialDown    bool
	dialSince   time.Time
}

// unreachable answers whether the host is unreachable now, and since when: the
// earliest of its tunnel's fall, the call that could not reach it at all, and
// the first of two consecutive capacity failures.
func (r factoryHostReach) unreachable() (time.Time, bool) {
	since := time.Time{}
	ok := false
	take := func(at time.Time) {
		if !ok || at.Before(since) {
			since, ok = at, true
		}
	}
	if r.tunnelDown {
		take(r.tunnelSince)
	}
	if r.dialDown {
		take(r.dialSince)
	}
	if r.failures >= 2 {
		take(r.failedAt)
	}
	return since, ok
}

// factoryHostPeer reports whether one host is a peer host the home reaches
// over its tunnels, and so one that can disappear (multi-host factory design
// H7). A host no tunnel report names keeps the single-host behaviour it had.
func (c *FactoryController) factoryHostPeer(hostID string) bool {
	if c == nil || hostID == "" || hostID == factoryHostLocal {
		return false
	}
	if c.hostTunnel == nil {
		return false
	}
	_, ok := c.hosts[hostID]
	return ok
}

// hostUnreachable answers whether one host is unreachable now, and since when.
// The local host is never unreachable: its items always keep their work.
func (c *FactoryController) hostUnreachable(hostID string) (time.Time, bool) {
	if c == nil || hostID == "" || hostID == factoryHostLocal {
		return time.Time{}, false
	}
	c.hostReachMu.Lock()
	defer c.hostReachMu.Unlock()
	return c.reach[hostID].unreachable()
}

// noteHostReach writes one host's reachability under its lock.
func (c *FactoryController) noteHostReach(hostID string, mutate func(*factoryHostReach)) {
	if c == nil || hostID == "" || hostID == factoryHostLocal {
		return
	}
	c.hostReachMu.Lock()
	defer c.hostReachMu.Unlock()
	if c.reach == nil {
		c.reach = map[string]factoryHostReach{}
	}
	r := c.reach[hostID]
	mutate(&r)
	c.reach[hostID] = r
}

// refreshHostReach reads each host's tunnel state from the tunnel helper's
// report, through the seam the bridge wires and a test states, and records
// whether the host is unreachable (design H7, decision 1).
func (c *FactoryController) refreshHostReach(now time.Time) {
	if c == nil || c.hostTunnel == nil {
		return
	}
	for _, hostID := range c.factoryHostNames() {
		if !c.factoryHostPeer(hostID) {
			continue
		}
		since, down := c.hostTunnel(hostID)
		if down && since.IsZero() {
			since = now
		}
		c.noteHostReach(hostID, func(r *factoryHostReach) {
			r.tunnelDown = down
			if down {
				r.tunnelSince = since
			} else {
				r.tunnelSince = time.Time{}
			}
		})
	}
}

// noteHostUnreachable records that no call could reach the host at all: a dial
// that never opened sent nothing (design H7, decision 1).
func (c *FactoryController) noteHostUnreachable(hostID string, now time.Time) {
	if !c.factoryHostPeer(hostID) {
		return
	}
	c.noteHostReach(hostID, func(r *factoryHostReach) {
		if !r.dialDown {
			r.dialDown, r.dialSince = true, now
		}
	})
}

// noteHostCapacityFailure counts one more capacity read that failed, and the
// host is unreachable on the second in a row (design H7, decision 1).
func (c *FactoryController) noteHostCapacityFailure(hostID string, now time.Time) {
	if !c.factoryHostPeer(hostID) {
		return
	}
	c.noteHostReach(hostID, func(r *factoryHostReach) {
		if r.failures == 0 {
			r.failedAt = now
		}
		r.failures++
	})
}

// noteHostCapacityAnswer records that the host answered its capacity call: its
// failures are cleared and a call that could not reach it is answered.
func (c *FactoryController) noteHostCapacityAnswer(hostID string) {
	c.noteHostReach(hostID, func(r *factoryHostReach) {
		r.failures, r.failedAt = 0, time.Time{}
		r.dialDown, r.dialSince = false, time.Time{}
	})
}

// SetHostTunnel installs the reader of each host's tunnel state: whether the
// tunnel is down, and since when, as the tunnel helper last reported it. It is
// wired from the daemon's report when the server is built; without one every
// host's tunnel reads as live.
func (c *FactoryController) SetHostTunnel(fn func(hostID string) (time.Time, bool)) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hostTunnel = fn
}

// factoryEffectHost is the host an effect runs on: the worker's host, else the
// item's host.
func factoryEffectHost(i FactoryItem, e FactoryEffect) string {
	if e.Worker != nil && e.Worker.Host != "" {
		return e.Worker.Host
	}
	return factoryItemHost(i)
}

// factoryHostLossGrace answers how long the home waits after a host becomes
// unreachable before recording the host's items lost, and whether it never
// records one (multi-host factory design H7, decision 3). The default is 30
// minutes; a stored -1 is "never".
func (c *FactoryController) factoryHostLossGrace() (time.Duration, bool) {
	settings := c.factoryHostSettingsNow()
	if settings.HostLossGrace == nil {
		return factoryHostLossGraceDefault, false
	}
	if *settings.HostLossGrace == factoryHostLossNever {
		return 0, true
	}
	if *settings.HostLossGrace < 0 {
		return factoryHostLossGraceDefault, false
	}
	return time.Duration(*settings.HostLossGrace) * time.Second, false
}

// factoryHostLossGraceDefault is how long the home waits after a host becomes
// unreachable before its items are recorded lost and placed again.
const factoryHostLossGraceDefault = 30 * time.Minute

// factoryHostLossKey is one host loss's durable key: the host, its instance
// identity and since when it was unreachable. The home keys the returning
// host's release by it (design H7, decision 4), so the release is one
// operation under its own key.
func factoryHostLossKey(hostID, instanceID string, since time.Time, revoked bool) string {
	since = since.UTC()
	if revoked {
		return fmt.Sprintf("revoked-%s-%s", hostID, instanceID)
	}
	return fmt.Sprintf("lost-%s-%s-%d", hostID, instanceID, since.UnixNano())
}

// factoryHostLossRecorded reports whether the item's journal already holds
// this host loss.
func factoryHostLossRecorded(item FactoryItem, key string) bool {
	for _, ev := range item.History {
		if ev.Kind == "host_lost" && ev.HostLoss != nil && ev.HostLoss.Key == key {
			return true
		}
	}
	return false
}

// factoryUnpublishedResult answers what a lost host produced and the home had
// not published: the newest effect outcome for it with a head other than the
// published head (multi-host factory design H7, decision 3). Nothing is
// answered when the head it produced is already the published one.
func factoryUnpublishedResult(item FactoryItem, hostID string) *FactoryUnpublished {
	// The published head is the newest round that reached one: a round this
	// host was still working on has not published its own yet.
	published := ""
	for n := len(item.Rounds) - 1; n >= 0; n-- {
		if item.Rounds[n].HeadSHA != "" {
			published = item.Rounds[n].HeadSHA
			break
		}
	}
	for n := len(item.Effects) - 1; n >= 0; n-- {
		e := item.Effects[n]
		if e.Outcome == nil || e.Outcome.HeadSHA == "" {
			continue
		}
		if factoryEffectHost(item, e) != hostID {
			continue
		}
		if e.Outcome.HeadSHA == published {
			return nil
		}
		var worker *FactoryWorker
		if e.Worker != nil {
			w := *e.Worker
			worker = &w
		}
		return &FactoryUnpublished{
			Worker: worker, HeadSHA: e.Outcome.HeadSHA,
			TreeSHA: e.Outcome.TreeSHA, Published: published,
		}
	}
	return nil
}

// settleUnreachableEffect returns an effect whose host could not be reached at
// all to the step the scheduler dispatches from: nothing was sent, so it stays
// prepared, its placement kept, and nothing is asked (multi-host factory
// design H7, decision 1).
func (c *FactoryController) settleUnreachableEffect(item FactoryItem, e FactoryEffect) error {
	_, err := c.internalUpdate(item, "host_unreachable", func(dst *FactoryItem) error {
		if len(dst.Effects) == 0 {
			return ErrFactoryConflict
		}
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "dispatched" {
			return ErrFactoryConflict
		}
		last.Status = "prepared"
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "host_unreachable", EffectID: last.ID,
			Message: "host " + factoryEffectHost(*dst, *last) + " could not be reached; nothing was sent, so the effect stays prepared"})
		return nil
	})
	if err == nil {
		c.Wake()
	}
	return err
}

// reconcileHosts repeats every effect for a host that answered again that was
// left uncertain from its receipt (multi-host factory design H7, decision 2).
// The effect keeps its own identity, so the host's receipt answers the outcome:
// an effect that ran is recorded as having run, once.
func (c *FactoryController) reconcileHosts(ctx context.Context) error {
	if c == nil || c.store == nil || c.effects == nil {
		return nil
	}
	for _, item := range c.store.List() {
		if len(item.Effects) == 0 {
			continue
		}
		e := item.Effects[len(item.Effects)-1]
		if e.Status != "uncertain" {
			continue
		}
		hostID := factoryEffectHost(item, e)
		if !c.factoryHostPeer(hostID) {
			continue
		}
		if _, unreachable := c.hostUnreachable(hostID); unreachable {
			continue
		}
		updated, err := c.internalUpdate(item, "reconcile", func(dst *FactoryItem) error {
			if len(dst.Effects) == 0 {
				return ErrFactoryConflict
			}
			last := &dst.Effects[len(dst.Effects)-1]
			if last.ID != e.ID || last.Status != "uncertain" {
				return ErrFactoryConflict
			}
			last.Status = "prepared"
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "effect_reconcile", EffectID: last.ID,
				Message: "host " + hostID + " answers again; the effect is repeated with its own key"})
			return nil
		})
		if err != nil {
			if errors.Is(err, ErrFactoryConflict) {
				continue
			}
			return err
		}
		eff := updated.Effects[len(updated.Effects)-1]
		if err := c.dispatch(ctx, updated, eff); err != nil {
			if errors.Is(err, ErrFactoryConflict) {
				continue
			}
			return err
		}
	}
	return nil
}

// advanceHostLosses records each host's items lost after hostLossGrace, places
// them again off the lost host, and raises a decision for an item pinned to it
// (multi-host factory design H7, decision 3). A host whose grant was revoked
// is a loss with no grace (decision 6).
func (c *FactoryController) advanceHostLosses(ctx context.Context, now time.Time) error {
	if c == nil || c.store == nil || c.effects == nil || !c.factoryMultiHost() {
		return nil
	}
	grace, never := c.factoryHostLossGrace()
	for _, hostID := range c.factoryHostNames() {
		if !c.factoryHostPeer(hostID) {
			continue
		}
		since, unreachable := c.hostUnreachable(hostID)
		if unreachable && (never || now.Sub(since) < grace) {
			unreachable = false
		}
		instanceID := ""
		if cap, ok := c.hostCapacityLast(hostID); ok {
			instanceID = cap.InstanceID
		}
		for _, item := range c.store.List() {
			if factoryPlacedHost(item) != hostID {
				continue
			}
			// A grant that no longer covers the item's project on the host was
			// revoked: that is a loss with no grace (multi-host factory
			// design H7, decision 6).
			revoked := !c.factoryHostGrantCovers(hostID, item.ProjectRoot)
			if !unreachable && !revoked {
				continue
			}
			key := factoryHostLossKey(hostID, instanceID, since, revoked)
			if factoryHostLossRecorded(item, key) {
				continue
			}
			if factoryPinnedHost(item) == hostID {
				// An item pinned to the lost host waits and raises a decision
				// for a person (design H7, decision 3).
				if item.Decision == nil && factoryOwnsState(item.State) {
					reason := fmt.Sprintf("host %s is unreachable since %s; the item is pinned to it, so it waits for a person to move or stop it", hostID, since.UTC().Format(time.RFC3339))
					if _, err := c.internalUpdate(item, "host_lost_pinned", func(dst *FactoryItem) error {
						if dst.Decision != nil || factoryPlacedHost(*dst) != hostID {
							return ErrFactoryConflict
						}
						factoryDecision(dst, "host_lost_pinned", reason, now)
						return nil
					}); err != nil && !errors.Is(err, ErrFactoryConflict) {
						return err
					}
				}
				continue
			}
			reason := "host " + hostID + " was unreachable since " + since.UTC().Format(time.RFC3339)
			if revoked {
				reason = "host " + hostID + " was revoked by grant; the host already stopped its workers"
			}
			if err := c.loseHostItem(ctx, item, hostID, instanceID, key, reason, now, revoked); err != nil {
				if errors.Is(err, ErrFactoryConflict) {
					continue
				}
				return err
			}
		}
	}
	return nil
}

// loseHostItem records one item's loss on one host, its workers lost with the
// reason and what was unpublished, and places the item again excluding the lost
// host (multi-host factory design H7, decision 3).
func (c *FactoryController) loseHostItem(ctx context.Context, item FactoryItem, hostID, instanceID, key, reason string, now time.Time, revoked bool) error {
	lost := []FactoryWorker{}
	for _, w := range item.Workers {
		if factoryWorkerHost(w) == hostID {
			lost = append(lost, w)
		}
	}
	unpublished := factoryUnpublishedResult(item, hostID)
	saved, err := c.internalUpdate(item, "host_lost", func(dst *FactoryItem) error {
		if factoryPlacedHost(*dst) != hostID {
			return ErrFactoryConflict
		}
		// The host's workers are recorded lost, with the reason, and are no
		// longer the item's live workers.
		kept := make([]FactoryWorker, 0, len(dst.Workers))
		for _, w := range dst.Workers {
			if factoryWorkerHost(w) != hostID {
				kept = append(kept, w)
			}
		}
		dst.Workers = kept
		// Work not yet published is lost: an effect in flight for the host did
		// not produce its outcome, and the round it was in is dropped.
		if n := len(dst.Effects); n > 0 {
			last := &dst.Effects[n-1]
			if last.Status != "completed" && factoryEffectHost(*dst, *last) == hostID {
				last.Status = "completed"
				last.Outcome = &FactoryOutcome{EffectID: last.ID, Confirmed: true,
					Error: "lost with host " + hostID + "; work not yet published is lost"}
				if last.Kind == "implement" {
					factoryDropFailedRound(dst)
				}
			}
		}
		// The journal holds the loss record before any replacement starts
		// (design H7, decision 5).
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: "host_lost", EffectID: key,
			Message: "host " + hostID + " is lost: " + reason,
			HostLoss: &FactoryHostLoss{
				Host: hostID, InstanceID: instanceID, Key: key, Reason: reason,
				Workers: lost, Unpublished: unpublished, Revoked: revoked,
			}})
		dst.Placement = nil
		dst.HostID = ""
		return nil
	})
	if err != nil {
		return err
	}
	c.clearHostWait(item.ID)
	c.clearLaneWant(item.ID)
	c.clearPartnerWait(item.ID)
	c.noteItem(saved)
	// The item is placed again, excluding the lost host: an unreachable host
	// lacks the placement, and a revoked grant does too. A revocation is a
	// loss with no grace, and the host already stopped its workers (design
	// H7, decision 6).
	if host, instance, _, ok := c.factoryPlaceHost(saved); ok {
		if _, err := c.placeItem(saved, host, instance, now); err != nil && !errors.Is(err, ErrFactoryConflict) {
			return err
		}
	}
	c.Wake()
	return nil
}

// releaseReturnedHosts sends release for every worker the home recorded lost
// on a host that now answers again, keyed by the loss (multi-host factory
// design H7, decision 4). A loss a revoked grant made needs no release: the
// host already stopped its workers.
func (c *FactoryController) releaseReturnedHosts(ctx context.Context, now time.Time) error {
	if c == nil || c.store == nil || c.effects == nil || !c.factoryMultiHost() {
		return nil
	}
	for _, item := range c.store.List() {
		released := map[string]bool{}
		for _, ev := range item.History {
			if ev.Kind == "host_returned" && ev.EffectID != "" {
				released[ev.EffectID] = true
			}
		}
		cur := item
		for _, ev := range item.History {
			if ev.Kind != "host_lost" || ev.HostLoss == nil || ev.HostLoss.Key == "" {
				continue
			}
			loss := *ev.HostLoss
			if loss.Revoked || released[loss.Key] {
				continue
			}
			if _, unreachable := c.hostUnreachable(loss.Host); unreachable {
				continue
			}
			host, err := c.hostFor(loss.Host)
			if err != nil {
				continue
			}
			rctx := withFactoryLoss(ctx, loss.Key)
			for _, w := range loss.Workers {
				if err := host.Release(rctx, cur, w); err != nil {
					slog.Default().Warn("webbridge: a lost host's worker could not be released",
						"item", cur.ID, "host", loss.Host, "worker", w.AgentID, "err", err)
				}
			}
			updated, err := c.internalUpdate(cur, "host_returned", func(dst *FactoryItem) error {
				for _, h := range dst.History {
					if h.Kind == "host_returned" && h.EffectID == loss.Key {
						return ErrFactoryConflict
					}
				}
				dst.History = append(dst.History, FactoryEvent{At: now, Kind: "host_returned", EffectID: loss.Key,
					Message: "host " + loss.Host + " answers again; its lost workers are released"})
				return nil
			})
			if err != nil {
				if errors.Is(err, ErrFactoryConflict) {
					continue
				}
				return err
			}
			cur = updated
			c.noteItem(updated)
		}
	}
	return nil
}

// factoryRefuseElsewhere refuses an effect for an item placed on another host,
// on the home's side: nothing is sent (multi-host factory design H7, decision
// 5).
func (c *FactoryController) refuseEffectElsewhere(item FactoryItem, e FactoryEffect, placed, hostID string) error {
	message := fmt.Sprintf("the item is placed on %s, so its effect for %s is refused on the home and never sent", placed, hostID)
	_, err := c.internalUpdate(item, "effect_refused", func(dst *FactoryItem) error {
		if len(dst.Effects) == 0 {
			return ErrFactoryConflict
		}
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "prepared" {
			return ErrFactoryConflict
		}
		last.Status = "completed"
		last.Outcome = &FactoryOutcome{EffectID: last.ID, Confirmed: true, Error: message}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "effect_refused", EffectID: last.ID, Message: message})
		return nil
	})
	if err != nil {
		return err
	}
	return nil
}

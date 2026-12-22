package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Retirement (multi-host factory design H8).
//
// A checkout belongs to the work item that made it, and it stops being useful
// when the item is over. Closed and discarded items used to keep theirs for
// ever: releaseAgent keeps a factory worker's tree while its item controls it,
// and once the item closed nothing controlled it, so Prune — which only removes
// trees no agent owns — never reached them either. On one busy host that was
// most of the state directory.
//
// So a finished item's workers are retired once the host's grace has passed:
// each is stopped if it is somehow still running, its checkout is removed
// through the ordinary path (releaseAgent, the same one an operator's discard
// takes), and its record is dropped. Their transcripts stay, because a
// transcript lives in the project's database rather than in the checkout
// (factory_worker_transcript.go reads it from there), and the journal keeps the
// worker that names its session.
//
// The grace is measured from the closure the journal already records, so an
// item that closed before this pass existed — or before the daemon restarted —
// is retired on its first pass once it is old enough, and nothing about the
// countdown has to be journalled.

// factoryRetireKind is the effect kind that reclaims one worker's checkout. It
// is not a lane effect: a finished item holds no lane, and reclaiming a tree is
// not work the factory rations.
const factoryRetireKind = "retire"

// factoryClosedAt answers when the item finished: the newest closure or discard
// the journal recorded, which is what the checkout grace is measured from. An
// item whose closure the journal does not date — every state that reaches a
// terminal one here writes one — falls back to its last write.
func factoryClosedAt(i FactoryItem) time.Time {
	for n := len(i.History) - 1; n >= 0; n-- {
		switch i.History[n].Kind {
		case "pr_closed", "discarded", "closed_by_person", "stopped":
			return i.History[n].At
		}
	}
	return i.UpdatedAt
}

// factoryRetirementOf answers the newest retire effect the item holds for one
// agent, and whether it holds one at all.
func factoryRetirementOf(i FactoryItem, agentID string) (FactoryEffect, bool) {
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.Kind == factoryRetireKind && e.Worker != nil && e.Worker.AgentID == agentID {
			return e, true
		}
	}
	return FactoryEffect{}, false
}

// factoryWorkerRetired reports whether the item's journal records the worker as
// retired: a retire effect that completed without an error. A retirement that
// failed did not reclaim anything, so the worker is not retired and is tried
// again after factoryRetireRetry.
func factoryWorkerRetired(i FactoryItem, agentID string) bool {
	e, ok := factoryRetirementOf(i, agentID)
	return ok && e.Status == "completed" && (e.Outcome == nil || e.Outcome.Error == "")
}

// factoryRetirementReady reports whether the worker's retirement may be
// attempted now: it has never been tried, or the last attempt failed long
// enough ago to try again. An attempt that is journalled but not settled is the
// pass that dispatched it to finish, so it is not this pass's.
func factoryRetirementReady(i FactoryItem, agentID string, now time.Time) bool {
	e, ok := factoryRetirementOf(i, agentID)
	if !ok {
		return true
	}
	if e.Status != "completed" {
		return false
	}
	return !now.Before(e.CreatedAt.Add(factoryRetireRetry))
}

// factoryRetirementDue reports whether the item has been finished long enough
// for its checkouts to be reclaimed.
func factoryRetirementDue(i FactoryItem, now time.Time, grace time.Duration) bool {
	return !now.Before(factoryClosedAt(i).Add(grace))
}

// factoryNextRetirement answers the next worker of a finished item whose
// checkout is still to be reclaimed: one the item recorded, which its journal
// does not already record as retired, and whose last attempt is not still
// running or backing off.
func factoryNextRetirement(i FactoryItem, now time.Time) (FactoryWorker, bool) {
	for _, w := range i.Workers {
		if w.AgentID == "" || factoryWorkerRetired(i, w.AgentID) {
			continue
		}
		if !factoryRetirementReady(i, w.AgentID, now) {
			continue
		}
		return w, true
	}
	return FactoryWorker{}, false
}

// retireFinishedCheckouts reclaims the checkouts of closed and discarded items
// whose grace has passed, one worker per item per pass so a host with a hundred
// finished items reclaims them steadily rather than in one stall.
//
// It runs for items the scheduler owns none of, so it is a pass of its own
// rather than a step AdvanceFactory could derive (which returns early for every
// state this handles).
func (c *FactoryController) retireFinishedCheckouts(ctx context.Context) error {
	if !c.isReady() {
		return nil
	}
	grace := c.factoryCheckoutGrace()
	now := c.now()
	var errs []error
	// Every ten minutes the sweep reads the whole journal rather than the hot
	// list, so an archived item that still holds a checkout is retired
	// eventually (spec D2): the hot list leaves out an item closed more than
	// a day ago.
	items := c.store.List()
	if now.Sub(c.retireSweptAt) >= 10*time.Minute {
		c.retireSweptAt = now
		items = c.store.ListAll()
	}
	for _, item := range items {
		if item.State != "closed" && item.State != "discarded" && item.State != "stopped" {
			continue
		}
		if factoryEffectInFlight(item) {
			// Something is reconciling an effect of this item's. A retirement
			// is idempotent, so the next pass picks it up again.
			continue
		}
		if last := factoryLastEffect(item); last != nil && last.Status == "prepared" {
			if last.Kind != factoryRetireKind {
				// Something else of this item's is journaled and not yet sent.
				// A second unsettled effect is refused by the journal, so this
				// pass waits for that one to settle.
				continue
			}
			// A dispatch that a drain refused: the intent is durable, so this
			// pass sends it rather than journalling a second one.
			if err := c.dispatch(ctx, item, *last); err != nil {
				if !errors.Is(err, ErrFactoryConflict) {
					errs = append(errs, fmt.Errorf("item %s: %w", item.ID, err))
				}
			}
			continue
		}
		if !factoryRetirementDue(item, now, grace) {
			continue
		}
		w, ok := factoryNextRetirement(item, now)
		if !ok {
			continue
		}
		next := factoryCopy(item)
		e := factoryNext(&next, factoryRetireKind, w.Role, 0, now)
		// The effect names the exact worker it reclaims, which park and resume
		// do too: a role can have several workers over an item's life, and the
		// role alone would name whichever came last.
		e.Worker = &w
		next.Effects[len(next.Effects)-1].Worker = &w
		next.History = append(next.History, FactoryEvent{At: now, Kind: "retirement_due", EffectID: e.ID, Message: w.AgentID})
		if err := validateFactoryItem(next); err != nil {
			errs = append(errs, fmt.Errorf("item %s: %w", item.ID, err))
			continue
		}
		saved, err := c.internalUpdate(item, "retire", func(dst *FactoryItem) error { *dst = next; dst.Version = item.Version; return nil })
		if err != nil {
			if !errors.Is(err, ErrFactoryConflict) {
				errs = append(errs, fmt.Errorf("item %s: %w", item.ID, err))
			}
			continue
		}
		if err := c.dispatch(ctx, saved, *factoryLastEffect(saved)); err != nil {
			if !errors.Is(err, ErrFactoryConflict) {
				errs = append(errs, fmt.Errorf("item %s: %w", item.ID, err))
			}
		}
	}
	return errors.Join(errs...)
}

// completeRetirement records a retirement on an item that is already over. It
// deliberately never sets a decision and never moves the item's state: a
// finished item is nobody's move, and a checkout that could not be removed is
// retried by the pass that journalled it rather than raised as a question.
//
// A successful retirement leaves the worker in the item's record. Its journal
// entry is what names the session the Studio reads the transcript from, and
// factoryWorker (below) ignores a worker whose checkout is gone, so nothing
// tries to drive it again.
func completeRetirement(i FactoryItem, e FactoryEffect, effectID string, outcome FactoryOutcome, now time.Time) (FactoryItem, error) {
	now = now.UTC()
	kind, message := "checkout_retired", "reclaimed the checkout"
	if outcome.Error != "" {
		kind, message = "checkout_retirement_failed", outcome.Error
	}
	if e.Worker != nil && e.Worker.AgentID != "" {
		message = e.Worker.AgentID + ": " + message
	}
	if i.State == "stopped" && outcome.Error == "" && e.Worker != nil && e.Worker.AgentID != "" {
		// A paused item's worker record is kept and marked retired, so a
		// resume prepares its checkout again from the item's branch (factory
		// pause and close D6). The item's state does not change.
		for n := range i.Workers {
			if i.Workers[n].AgentID == e.Worker.AgentID {
				i.Workers[n].Retired = true
			}
		}
	}
	i.History = append(i.History, FactoryEvent{At: now, Kind: kind, EffectID: effectID, Message: message})
	return i, nil
}

// RetireOriginFactoryWorker is RetireFactoryWorker for a worker another
// daemon's factory ran on this host (multi-host factory design H4, decisions
// 5 and 6). The worker's ownership is that home's grant, which was revoked,
// so this host's own factory controller does not own it and its ownership
// guard does not apply here. Everything else is the same: the runtime is
// stopped, the record removed, and the tree reclaimed through the ordinary
// path. An agent whose record is already gone is a success.
func (f *Fleet) RetireOriginFactoryWorker(ctx context.Context, item FactoryItem, w FactoryWorker) error {
	if w.AgentID == "" {
		return nil
	}
	a, ok := f.ws.Agent(w.AgentID)
	if !ok {
		f.removeRetiredCheckout(w.AgentID)
		return nil
	}
	if a.FactoryItemID != item.ID || a.FactoryOrigin == "" {
		return fmt.Errorf("%w: agent %s is not a peer origin's worker of item %s", ErrFactoryConflict, w.AgentID, item.ID)
	}
	release, err := f.beginLifecycle(ctx, a.ID)
	if err != nil {
		return err
	}
	defer release()
	f.dequeueRecovery(a.ID)
	f.setRecovery(a.ID, RecoveryNone)
	f.stopAgent(a.ID)
	if item.State == "stopped" {
		// A paused item's worker record is kept: a resume prepares the
		// checkout again from the item's branch (factory pause and close
		// D6). The checkout is reclaimed through the same ordinary path.
		f.removeRetiredCheckout(w.AgentID)
		return nil
	}
	if err := f.ws.RemoveAgent(a.ID); err != nil {
		return err
	}
	// The tree is the revoked grant's, not this daemon's own factory
	// controller's, so releaseAgent kept it: the origin's checkout is
	// reclaimed here through the ordinary path.
	f.removeRetiredCheckout(a.ID)
	return nil
}

// RetireFactoryWorker reclaims one finished item's worker: it stops the agent if
// it is somehow still running, removes its checkout through the ordinary path,
// and drops its record. An agent whose record is already gone is a success, so
// a retirement a restart interrupted finishes on the pass that finds it.
//
// It refuses an item that still controls the worker, which is the same rule
// releaseAgent applies: a live item's checkout is not this method's to take.
func (f *Fleet) RetireFactoryWorker(ctx context.Context, item FactoryItem, w FactoryWorker) error {
	if w.AgentID == "" {
		return nil
	}
	if factoryOwnsState(item.State) {
		return fmt.Errorf("%w: item %s is %s and still controls its worker %s", ErrFactoryConflict, item.ID, item.State, w.AgentID)
	}
	a, ok := f.ws.Agent(w.AgentID)
	if !ok {
		// The record is gone, so there is no runtime and nothing to stop. A
		// tree an interrupted retirement left behind is still removed, through
		// the same ordinary path.
		f.removeRetiredCheckout(w.AgentID)
		return nil
	}
	if a.FactoryItemID != item.ID {
		return fmt.Errorf("%w: agent %s is not item %s's worker", ErrFactoryConflict, w.AgentID, item.ID)
	}
	if f.factoryControlsAgent(a) {
		return fmt.Errorf("%w: item %s still controls worker %s", ErrFactoryConflict, item.ID, w.AgentID)
	}
	// A retirement serializes with the start-up recovery of the same agent, the
	// way an operator's discard does: the two must never drive one worker at
	// once.
	release, err := f.beginLifecycle(ctx, a.ID)
	if err != nil {
		return err
	}
	defer release()
	f.dequeueRecovery(a.ID)
	f.setRecovery(a.ID, RecoveryNone)
	if item.State == "closed" && f.git != nil && a.Project != "" {
		// A closed item's checkpointed WIP refs are released with its
		// checkout; a discarded item's stay readable.
		newFactoryGit(f).releaseWorkerWIPRefs(ctx, item, a.Project)
	}
	// stopAgent stops the child and removes the git-sourced tree. The item does
	// not control the agent any more, so the tree goes with it rather than being
	// kept for a resume (factoryControlsAgent above).
	f.stopAgent(a.ID)
	if err := f.ws.RemoveAgent(a.ID); err != nil {
		return err
	}
	f.invalidateDisk()
	return nil
}

// removeRetiredCheckout removes a retired worker's tree when its record is
// already gone. A path that is not there is not an error: the retirement this
// finishes already happened, and the tree is the only thing left to reclaim.
func (f *Fleet) removeRetiredCheckout(agentID string) {
	if f.git != nil {
		if err := f.git.RemoveTree(f.stateDir, agentID); err != nil {
			slog.Default().Warn("webbridge: remove a retired factory checkout failed",
				"agent", agentID, "err", err)
			return
		}
	}
	f.invalidateDisk()
}

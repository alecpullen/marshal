package bridge

// The restart drain's yield: pausing running Factory worker turns at a safe
// point so a restart does not wait for them (fast restart 5, R5).
//
// The operator asks for it — `marshal daemon restart --drain --yield`, or the
// Studio's *Pause running work now* — and nothing sets it on its own. Only
// Factory worker turns yield: an implement, review or continuation effect that a
// dispatch recorded a TurnID for. An interactive turn is never yielded, because
// its state belongs to a person.
//
// The sequence is the one decision 3 fixes:
//
//  1. the journal records the request on the effect, before anything is asked
//     of the agent, so a daemon that dies mid-pause still knows it was asked;
//  2. the bridge holds the session (session/hold), which pauses the agent before
//     its next tool or model call;
//  3. it waits until session/turn reports that turn held — a held turn is
//     between calls, so ending it there cuts no tool call short;
//  4. it cancels the turn, and Execute's `cancelled` ending becomes `yielded`
//     rather than a failure.
//
// The step keeps its round and the work in its checkout stays. The worker is
// parked with ResumeTo set to the same kind of step, and the resume sends that
// step again with a short continuation prompt.

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// factoryYieldHeldPoll is how often the yield asks a held session whether its
// turn has reached the boundary. A hold takes effect before the next call, so
// this is a few polls, not a wait; it is a var so a test can shorten it.
var factoryYieldHeldPoll = 50 * time.Millisecond

// factoryYieldHeldTimeout bounds the wait for a turn to report itself held. A
// turn that never reaches the boundary is left running and holds the drain, as
// it did before this existed, rather than being cut short.
var factoryYieldHeldTimeout = 2 * time.Minute

// factoryYieldEndTimeout bounds the wait for a cancelled turn to be reported as
// no longer running. It only has to cover the agent unwinding the turn it was
// just told to stop, so it is short: a turn that does not report its end is
// released anyway, because leaving the session held would wedge every later
// turn of that worker.
var factoryYieldEndTimeout = 30 * time.Second

// effectYieldRequested reports whether the journal recorded the operator's
// yield request on effectID of itemID. Execute reads it after its turn ends to
// tell a `cancelled` yield from a `cancelled` failure.
func (c *FactoryController) effectYieldRequested(itemID, effectID string) bool {
	if c == nil || c.store == nil || itemID == "" || effectID == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	item, err := c.store.Get(itemID)
	if err != nil {
		return false
	}
	for n := len(item.Effects) - 1; n >= 0; n-- {
		if item.Effects[n].ID == effectID {
			return item.Effects[n].YieldRequested
		}
	}
	return false
}

// markYieldRequested records the yield on a dispatched worker effect before the
// hold is sent, so the request is durable before anything is asked of the
// agent. A write that loses its race changes nothing: the step then ends as a
// failure, which is what a `cancelled` ending without the request already means.
func (c *FactoryController) markYieldRequested(itemID, effectID string) error {
	if c == nil || c.store == nil || itemID == "" || effectID == "" {
		return ErrFactoryConflict
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return nil
	}
	item, err := c.store.Get(itemID)
	if err != nil {
		return err
	}
	if len(item.Effects) == 0 {
		return ErrFactoryConflict
	}
	last := item.Effects[len(item.Effects)-1]
	if last.ID != effectID || last.Status != "dispatched" {
		return ErrFactoryConflict
	}
	_, err = c.internalUpdate(item, "yield_requested", func(dst *FactoryItem) error {
		e := &dst.Effects[len(dst.Effects)-1]
		if e.ID != effectID || e.Status != "dispatched" {
			return ErrFactoryConflict
		}
		e.YieldRequested = true
		return nil
	})
	return err
}

// settleYielded records a worker turn the operator asked to pause: the step is
// neither completed nor failed, its round and its checkout stay, and a parked
// worker resumes into the same kind of step. No decision is raised — nothing
// about the work is unknown, and the next build continues it.
//
// The caller holds c.mu.
func (c *FactoryController) settleYielded(item FactoryItem, e FactoryEffect) error {
	next := factoryCopy(item)
	if len(next.Effects) == 0 {
		return ErrFactoryConflict
	}
	last := &next.Effects[len(next.Effects)-1]
	if last.ID != e.ID || last.Status != "dispatched" {
		return ErrFactoryConflict
	}
	now := c.now()
	last.Status = "yielded"
	last.Outcome = &FactoryOutcome{EffectID: e.ID, StopReason: "cancelled"}
	// The park names the exact worker it gives back and the step the item
	// resumes into: the same kind of step, in the same round.
	park := factoryNext(&next, "park", e.WorkerRole, e.Round, now)
	park.Worker = e.Worker
	park.ResumeTo = e.Kind
	next.Effects = append(next.Effects, *park)
	// Completing the park is what marks the worker parked (CompleteFactoryEffect
	// owns that bookkeeping), so the resume reloads its saved session.
	next, err := CompleteFactoryEffect(next, park.ID, FactoryOutcome{EffectID: park.ID, Confirmed: true, Worker: e.Worker}, now)
	if err != nil {
		return err
	}
	next.History = append(next.History, FactoryEvent{
		At: now, Kind: "yielded", EffectID: e.ID,
		Message: e.Kind + " paused at a safe point for a daemon update",
	})
	_, err = c.internalUpdate(item, "yielded", func(dst *FactoryItem) error { *dst = next; dst.Version = item.Version; return nil })
	return err
}

// yieldRequested is Execute's read of the journal's yield request for its own
// effect. A bridge without a journal — a fixture — never yields.
func (w *factoryWorkers) yieldRequested(item FactoryItem, effect FactoryEffect) bool {
	if w == nil || w.fleet == nil || w.fleet.factory == nil {
		return false
	}
	return w.fleet.factory.effectYieldRequested(item.ID, effect.ID)
}

// yieldTurn pauses one running worker turn at a safe point and ends it there.
// It is the whole of decision 3 for one effect, and it never cuts a tool call
// short: the hold is what puts the turn between calls.
func (w *factoryWorkers) yieldTurn(ctx context.Context, item FactoryItem, effect FactoryEffect) error {
	if w == nil || w.fleet == nil || w.fleet.factory == nil {
		return fmt.Errorf("factory: no journal to record a yield against")
	}
	if effect.Worker == nil {
		return fmt.Errorf("factory: the effect has no worker to yield")
	}
	if effect.TurnID == "" {
		return fmt.Errorf("factory: the effect names no turn to yield")
	}
	worker := *effect.Worker
	rt, err := w.workerRuntime(item, worker)
	if err != nil {
		return err
	}
	// 1. The request is durable before the agent is asked anything.
	if err := w.fleet.factory.markYieldRequested(item.ID, effect.ID); err != nil {
		return err
	}
	// 2. Hold the session: the agent pauses before its next tool or model call.
	if _, err := rt.reg.Hold(ctx, worker.SessionID, true); err != nil {
		return err
	}
	// The hold is per-session state on the agent, and a resumed step prompts the
	// same live session — an agent process outlives the daemon's re-exec (plan 1)
	// and a worker session is reused across steps. So the hold must not outlive
	// this call on any path, or the resumed turn blocks at its first checkpoint
	// forever. Every branch below releases it; the successful one waits for the
	// turn to end first.
	defer w.releaseYieldHold(ctx, rt, worker.SessionID)

	// 3. Wait until session/turn reports the turn held.
	turnID, held, err := w.waitForTurnHeld(ctx, rt, item, effect)
	if err != nil || !held {
		// Nothing was ended: either the turn never reached a boundary, or no turn
		// was running to pause it. The step's own ending decides it, exactly as
		// in a drain that does not yield it.
		return err
	}
	// 4. End it at that boundary. The turn's `cancelled` ending is read as a
	// yield because the journal recorded the request first.
	if err := rt.reg.Cancel(ctx, worker.SessionID); err != nil {
		return err
	}
	// 5. Wait for the turn to end before releasing the hold. The release is what
	// lets a held turn run again, so it must not arrive while this one is still
	// unwinding: a turn that took the release as its cue could manage another
	// call before the cancel reached it.
	endCtx, cancelEnd := context.WithTimeout(ctx, factoryYieldEndTimeout)
	defer cancelEnd()
	if err := w.waitForTurnEnd(endCtx, rt, worker.SessionID, turnID); err != nil {
		slog.Default().Warn("webbridge: wait for a yielded turn to end", "session", worker.SessionID, "err", err)
	}
	return nil
}

// releaseYieldHold clears a hold this yield took. It never uses the caller's
// context, which a withdrawn drain or a closing daemon may already have
// cancelled: leaving the hold set would wedge the session it belongs to.
func (w *factoryWorkers) releaseYieldHold(ctx context.Context, rt *agentRuntime, sessionID string) {
	if _, err := rt.reg.Hold(context.WithoutCancel(ctx), sessionID, false); err != nil {
		slog.Default().Warn("webbridge: release a yield's hold", "session", sessionID, "err", err)
	}
}

// journalledTurn is the turn the journal currently names for effectID. The yield
// reads it before it cancels anything, because the journal is what tells a
// continuation's turn apart from an unrelated one.
func (w *factoryWorkers) journalledTurn(itemID, effectID string) (string, bool) {
	if w == nil || w.fleet == nil || w.fleet.factory == nil {
		return "", false
	}
	c := w.fleet.factory
	if c.store == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	item, err := c.store.Get(itemID)
	if err != nil {
		return "", false
	}
	for n := len(item.Effects) - 1; n >= 0; n-- {
		if item.Effects[n].ID == effectID {
			return item.Effects[n].TurnID, true
		}
	}
	return "", false
}

// waitForTurnHeld blocks until the turn the effect names reports itself held, or
// until no turn is running. It reports the turn that reached the boundary and
// whether it got there.
//
// The turn it ends is not always the one the journal named when the yield began:
// a delegated continuation admitted around the same moment records its own turn a
// moment later. The journal is re-read before any cancel rather than treating a
// different running turn as an ending, so a cancel never lands in a turn this
// yield did not name — which is what keeps decision 3's "no tool call is cut
// short" true.
func (w *factoryWorkers) waitForTurnHeld(ctx context.Context, rt *agentRuntime, item FactoryItem, effect FactoryEffect) (string, bool, error) {
	sessionID := effect.Worker.SessionID
	turnID := effect.TurnID
	deadline := time.Now().Add(factoryYieldHeldTimeout)
	tick := time.NewTicker(factoryYieldHeldPoll)
	defer tick.Stop()
	for {
		state, err := rt.reg.Turn(ctx, sessionID)
		if err != nil {
			return turnID, false, fmt.Errorf("factory: read the turn while yielding: %w", err)
		}
		switch {
		case state.Running == nil:
			// No turn is running, so there is no call to cut short: the turn
			// ended before the hold could pause it, and its own ending decides
			// the step.
			return turnID, false, nil
		case state.Running.TurnID == turnID:
			if state.Running.Held {
				return turnID, true, nil
			}
		default:
			// A different turn is running than the one the journal named. A
			// continuation admitted while this waited is the reachable case, and
			// its own turn id is written to the journal within the admission
			// timeout. Adopt it once the journal says so; until then, wait rather
			// than cancel a turn whose identity is unconfirmed.
			if next, ok := w.journalledTurn(item.ID, effect.ID); ok && next != "" && next != turnID {
				turnID = next
				continue
			}
		}
		if !time.Now().Before(deadline) {
			return turnID, false, fmt.Errorf("factory: the turn did not reach a safe point to yield")
		}
		select {
		case <-ctx.Done():
			return turnID, false, ctx.Err()
		case <-tick.C:
		}
	}
}

// factoryResumedFromYield reports whether a worker step continues one the
// operator paused.
//
// The journal a yield leaves is [yielded, park, resume, step]: the park un-parks
// the worker, the resume reloads its saved session, and only then is the step
// derived — so the resume, not the park, is the effect immediately before the
// step. The step is recognised by that whole chain, which the yield's own
// `yielded` status pins: an ordinary wait's park has no yielded effect behind it.
//
// The chain is accepted across a fresh resume too. A worker whose process was
// gone resumes in a new session, and that session is the one with no memory of
// the paused turn — exactly the reader the carry-on note exists for.
func factoryResumedFromYield(item FactoryItem, effect FactoryEffect) bool {
	n := len(item.Effects)
	if n < 4 || effect.Kind != "implement" && effect.Kind != "describe" && effect.Kind != "review" {
		return false
	}
	resume := item.Effects[n-2]
	park := item.Effects[n-3]
	yielded := item.Effects[n-4]
	if resume.Kind != "resume" || park.Kind != "park" || park.ResumeTo != effect.Kind {
		return false
	}
	return yielded.Kind == effect.Kind && yielded.Status == "yielded"
}

// yieldFactoryTurns pauses every running Factory worker turn at a safe point,
// because the operator asked the waiting drain to (R5). It is the bridge's whole
// side of decision 2: only a dispatched worker step that recorded a TurnID is
// yielded, and an interactive turn is never reached because nothing outside the
// Factory journal is listed.
//
// It returns nothing to fail: a turn that does not reach its boundary is logged
// and left running, so the drain waits for it exactly as it did before this
// existed. Nothing here waits for a reservation: once the yielded effect's
// outcome is recorded, dispatch's own release hands its reservation back, which
// is what lets activation proceed (decision 5).
func (f *Fleet) yieldFactoryTurns(ctx context.Context) {
	if f == nil || f.factory == nil || f.factory.store == nil {
		return
	}
	workers := newFactoryWorkers(f)
	for _, item := range f.factory.store.List() {
		if len(item.Effects) == 0 {
			continue
		}
		e := item.Effects[len(item.Effects)-1]
		if e.Status != "dispatched" || (e.Kind != "implement" && e.Kind != "describe" && e.Kind != "review") {
			continue
		}
		if e.TurnID == "" || e.YieldRequested || e.Worker == nil {
			// No turn to pause, already asked, or no worker: nothing yields.
			continue
		}
		if d := e.Delegated; d != nil && (d.State == factoryDelegatedWaiting || d.State == factoryDelegatedPrepared) {
			// The turn this effect dispatched has already ended and the work is
			// on the worker's child sessions. There is no turn in the worker's
			// own session to pause, and holding it would only stall the
			// continuation that follows — so it is left to its children, exactly
			// as a drain that does not yield it does.
			continue
		}
		if err := workers.yieldTurn(ctx, item, e); err != nil {
			slog.Default().Warn("webbridge: yield a factory worker turn",
				"item", item.ID, "effect", e.ID, "err", err)
		}
	}
}

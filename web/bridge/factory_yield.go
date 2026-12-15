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
	// 3. Wait until session/turn reports this turn held.
	if err := w.waitForTurnHeld(ctx, rt, worker.SessionID, effect.TurnID); err != nil {
		// The turn never reached the boundary, so nothing was ended: release the
		// hold and leave the step running, exactly as a drain that does not
		// yield it would.
		if _, rerr := rt.reg.Hold(context.WithoutCancel(ctx), worker.SessionID, false); rerr != nil {
			slog.Default().Warn("webbridge: release a yield's hold", "session", worker.SessionID, "err", rerr)
		}
		return err
	}
	// 4. End it at that boundary. The turn's `cancelled` ending is read as a
	// yield because the journal recorded the request first.
	return rt.reg.Cancel(ctx, worker.SessionID)
}

// waitForTurnHeld blocks until the turn named turnID reports itself held, or is
// no longer running. The agent records the hold before it parks, so this is a
// few polls of a fact that has already happened.
func (w *factoryWorkers) waitForTurnHeld(ctx context.Context, rt *agentRuntime, sessionID, turnID string) error {
	deadline := time.Now().Add(factoryYieldHeldTimeout)
	tick := time.NewTicker(factoryYieldHeldPoll)
	defer tick.Stop()
	for {
		state, err := rt.reg.Turn(ctx, sessionID)
		if err != nil {
			return fmt.Errorf("factory: read the turn while yielding: %w", err)
		}
		if state.Running == nil || state.Running.TurnID != turnID {
			// The turn ended before it could be held: there is nothing left to
			// pause, and its own ending decides the step.
			return nil
		}
		if state.Running.Held {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("factory: the turn did not reach a safe point to yield")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// factoryResumedFromYield reports whether a worker step continues one the
// operator paused: the effect immediately before it is the park a yield wrote,
// and the effect before that park is the yielded step of the same kind.
func factoryResumedFromYield(item FactoryItem, effect FactoryEffect) bool {
	n := len(item.Effects)
	if n < 3 {
		return false
	}
	park := item.Effects[n-2]
	yielded := item.Effects[n-3]
	if park.Kind != "park" || park.ResumeTo != effect.Kind {
		return false
	}
	if yielded.Kind != effect.Kind || yielded.Status != "yielded" {
		return false
	}
	if effect.Worker != nil && yielded.Worker != nil && effect.Worker.AgentID != yielded.Worker.AgentID {
		return false
	}
	return true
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
		if e.Status != "dispatched" || (e.Kind != "implement" && e.Kind != "review") {
			continue
		}
		if e.TurnID == "" || e.YieldRequested || e.Worker == nil {
			// No turn to pause, already asked, or no worker: nothing yields.
			continue
		}
		if err := workers.yieldTurn(ctx, item, e); err != nil {
			slog.Default().Warn("webbridge: yield a factory worker turn",
				"item", item.ID, "effect", e.ID, "err", err)
		}
	}
}

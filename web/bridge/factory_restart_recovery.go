package bridge

import (
	"context"
	"strings"
)

// The factory's own recovery of a restart's casualties (design D1). What each
// kind of step does when the proof of factory_restart_proof.go holds:
//
//   - a review changes nothing, so it is run again for the same head;
//   - an implementer's turn is not re-run blind: the factory records the worker
//     stopped, parks it, and lets its saved session continue in the same
//     checkout, at no allowance;
//   - a publish, push or merge only reads the forge, so it is reconciled once.

// factoryRestartForgeKinds are the effect kinds a restart casualty is settled
// by sending once more, because each one only reads the forge and settles what
// it finds there. A push that already landed is recognised rather than
// repeated, a pull request that exists is adopted rather than created again,
// and a target that was already merged is confirmed rather than merged twice.
//
// The kinds that rewrite the branch — seed, stack, restack, spawn, park — are
// not here. Re-running one is not a reconcile: it can rewrite work the journal
// already published, and none of them reads a forge to decide it is done.
var factoryRestartForgeKinds = map[string]bool{
	"publish":   true,
	"create_pr": true,
	"set_ready": true,
	"set_draft": true,
	"update":    true,
}

// recoverRestartCasualty settles an effect whose restart the factory can prove,
// the way its kind allows. It reports whether it recovered the effect; false
// leaves the caller to raise the recovery decision it always did.
func (c *FactoryController) recoverRestartCasualty(item FactoryItem, e FactoryEffect, boot string) (FactoryItem, bool, error) {
	switch {
	case e.Kind == "review":
		// A review changes nothing, so running it again is always safe.
		saved, err := c.reprepareRestartCasualty(item, e, boot,
			"the review runs again for the same head")
		return saved, true, err
	case e.Kind == "implement":
		saved, err := c.attestRestartCasualty(item, e, boot)
		return saved, true, err
	case e.Kind == "describe":
		saved, err := c.reprepareRestartCasualty(item, e, boot,
			"the description runs again for the same head")
		return saved, true, err
	case e.Kind == "park":
		saved, err := c.reprepareRestartCasualty(item, e, boot,
			"parking the worker is idempotent and runs again")
		return saved, true, err
	case factoryRestartForgeKinds[e.Kind]:
		// One reconcile, as a person's own does: the effect only reads the
		// forge, and settles from what it finds there.
		saved, err := c.reprepareRestartCasualty(item, e, boot,
			"it is reconciled from the forge once")
		return saved, true, err
	}
	return item, false, nil
}

// reprepareRestartCasualty sends a casualty again: the effect goes back to
// prepared, the recovery decision it raised is cleared, and the item returns to
// the state its step runs in. No round is used and no attestation is needed,
// because nothing about the step's own input changed — the process that was
// running it went away. The journal names the boot the restart happened in, so
// the timeline can say when it was.
func (c *FactoryController) reprepareRestartCasualty(item FactoryItem, e FactoryEffect, boot, why string) (FactoryItem, error) {
	return c.internalUpdate(item, "restart_recovered", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID {
			return ErrFactoryConflict
		}
		last.Status = "prepared"
		last.Outcome = nil
		// A re-run review starts a fresh turn with no continuation the
		// restart abandoned: the delegated turn is cleared with the effect.
		last.Delegated = nil
		if dst.Decision != nil && dst.Decision.Kind == "recovery" {
			dst.Decision = nil
		}
		if dst.State == "needs_input" || dst.State == "recovering" {
			dst.State = factoryStateAfterRecovery(*last)
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: factoryRestartRecoveryKind, EffectID: e.ID,
			Message: "a restart left the " + e.Kind + " in flight (boot " + boot + "); " + why})
		return nil
	})
}

// attestRestartCasualty records the factory's own attestation that an
// implementer's worker stopped, and hands the item back to its own derivation.
//
// It is the operator attestation's counterpart, with one difference that is the
// point of it: no `worker_failed` decision is raised. The person's attestation
// asks for the allowance a retry needs; the factory's charges none, because the
// round the restart cut off never produced a result to charge it for. So the
// failed round is dropped, the worker is recorded parked so the derivation
// resumes it in the same checkout, and the item carries on by itself.
//
// The attestation is journalled under its own kind, so the history says the
// factory decided this and not a person.
func (c *FactoryController) attestRestartCasualty(item FactoryItem, e FactoryEffect, boot string) (FactoryItem, error) {
	return c.internalUpdate(item, "factory_attested", func(dst *FactoryItem) error {
		now := c.now()
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID {
			return ErrFactoryConflict
		}
		worker := factoryEffectWorker(*dst, *last)
		if worker == nil || worker.AgentID == "" {
			return ErrFactoryConflict
		}
		attested := *worker
		last.Status = "completed"
		last.Worker = &attested
		last.Outcome = &FactoryOutcome{EffectID: e.ID, Confirmed: false,
			Error: factoryRestartAttestation + attested.AgentID + "; a daemon restart cut its turn off; boot " + boot}
		// No allowance is spent: the round the restart cut off produced no
		// result, so it is dropped rather than counted.
		factoryDropFailedRound(dst)
		// The step the resumption continues into, derived from the completed
		// effect exactly as a person's attestation derives it: the round is
		// already dropped, so the derivation sees the rounds the resume will
		// actually run with. It is derived before the worker is parked because
		// a parked implementer would make every step derive its own resume
		// first.
		derive := factoryCopy(*dst)
		derive.Decision = nil
		derive.State = "needs_input"
		last.ResumeTo = factoryResumeTo(derive, now)
		// Parked, so the derivation resumes this worker from its saved session
		// in the same checkout (the fresh resume a factory attestation starts),
		// and the lane it held is released to the factory.
		for n := range dst.Workers {
			if dst.Workers[n].AgentID == attested.AgentID {
				dst.Workers[n].Parked = true
			}
		}
		if dst.Decision != nil && dst.Decision.Kind == "recovery" {
			dst.Decision = nil
		}
		dst.State = factoryStateAfterRecovery(*last)
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryAttestationKind, EffectID: e.ID,
			Message: "the factory recorded worker " + attested.AgentID + " stopped after a daemon restart (boot " + boot + "); its saved session resumes in the same checkout, at no allowance"})
		return nil
	})
}

// factoryRestartCutOffWorker names the worker whose turn a daemon restart cut
// off, when effect is the implement turn that continues it.
//
// The factory's attestation completes the cut-off implement effect, and the
// derivation carries on from the parked worker's fresh resume into the same
// step. So the turn being built is the one that follows the attested effect,
// and the newest implement effect before it is the one the restart interrupted.
// Nothing else can satisfy that: a round that finished is not attested, and an
// earlier round's implement is behind a completed one.
func factoryRestartCutOffWorker(item FactoryItem, effect FactoryEffect) (string, bool) {
	if effect.Kind != "implement" {
		return "", false
	}
	// The step is the item's newest effect by the time its prompt is built, and
	// the search starts before it. A step that is not journalled yet is being
	// derived now, so everything the item holds is behind it.
	at := len(item.Effects)
	for n := len(item.Effects) - 1; n >= 0; n-- {
		if item.Effects[n].ID == effect.ID {
			at = n
			break
		}
	}
	for n := at - 1; n >= 0; n-- {
		prev := item.Effects[n]
		if prev.Kind != "implement" {
			continue
		}
		// Only the factory's own attestation means a restart cut the turn off.
		// A person's attestation settles a worker they confirmed stopped, in a
		// flow that may never have involved a restart at all, and that resume
		// reads as it always did: no restart section.
		if kind, ok := factoryAttestedEffect(prev); !ok || kind != factoryRestartAttestation {
			return "", false
		}
		if prev.Worker == nil || prev.Worker.AgentID == "" {
			return "", false
		}
		return prev.Worker.AgentID, true
	}
	return "", false
}

// factoryAttestedEffect reports which attestation settled e, and whether one
// did: a person's, or the factory's own after a restart. Both mean the same
// thing to the journal — the worker the step ran on stopped — and differ only in
// who decided it.
func factoryAttestedEffect(e FactoryEffect) (string, bool) {
	if e.Status != "completed" || e.Outcome == nil || e.Outcome.Confirmed {
		return "", false
	}
	switch {
	case strings.HasPrefix(e.Outcome.Error, factoryOperatorAttestation):
		return factoryOperatorAttestation, true
	case strings.HasPrefix(e.Outcome.Error, factoryRestartAttestation):
		return factoryRestartAttestation, true
	}
	return "", false
}

// factoryRestartCutOffSection tells an implementer its previous turn on this
// item was cut off by a daemon restart. Nothing it did was rejected, so it
// continues from the checkout as it finds it rather than diagnosing evidence of
// a failure that no review produced.
func factoryRestartCutOffSection(agentID string) string {
	return "Your previous turn on this item was cut off by a daemon restart: the factory recorded worker " + agentID +
		" stopped and resumed its saved session in the same checkout. Nothing you did was rejected, and no review of it happened. " +
		"Read the checkout as you find it and finish the turn you were on: what you had already written is there, and " +
		"what is missing is what you had not reached. Run the relevant tests before you report.\n"
}

// reconcileRestartCasualty is the recovery pass's entry to all of the above: it
// asks whether the restart can be proved, and if it can, recovers the effect the
// way its kind allows. An effect it does not recover falls through to the
// decision the pass raises for everything it cannot prove.
func (c *FactoryController) reconcileRestartCasualty(ctx context.Context, item FactoryItem, e FactoryEffect, obs FactoryObservation) (FactoryItem, bool, error) {
	boot, ok := c.factoryRestartCasualty(item, e, obs)
	if !ok {
		return item, false, nil
	}
	if c.executing(e.ID) {
		// Something in this process is running the effect after all, so the
		// journal's status is stale rather than the restart's casualty.
		return item, false, nil
	}
	return c.recoverRestartCasualty(item, e, boot)
}

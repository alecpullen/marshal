package bridge

// A daemon restart that does not drain leaves each effect it had in flight
// `uncertain`, and the recovery pass used to ask the person about every one of
// them. It does not have to: the person's answer was always the same, and it
// was the factory's own evidence that justified it. When the effect was
// dispatched by a process generation that is not the one running now, and the
// fleet holds no runtime for the worker it ran on, the restart is what left the
// effect in flight — and the factory recovers it itself (design D1).
//
// What is *not* recovered is as deliberate as what is. An effect with no
// recorded boot was journalled before this generation of the daemon could say
// which process sent it, so nothing proves a restart took it, and it stops for
// the person exactly as it did. So does an effect whose worker the fleet still
// holds a runtime for: that worker may be mid-turn, and no proof says
// otherwise.

// factoryRestartAttestation is what a factory attestation says the item's
// worker was: the counterpart of the person's attestation
// (factoryOperatorAttestation), and what tells a later fresh resume that the
// worker stopped without a person deciding it had.
const factoryRestartAttestation = "the factory attested previous worker stopped: "

// factoryOperatorAttestation is the person's counterpart, recorded when a
// person confirms the worker stopped.
const factoryOperatorAttestation = "operator attested previous worker stopped: "

// Journal kinds the factory's own recovery is written under. They are named
// apart from the person's `operator_attestation` so the history says who
// decided, which is the whole difference between the two.
const (
	// factoryAttestationKind records that the factory itself recorded a worker
	// stopped after a restart, and resumes it in the same checkout.
	factoryAttestationKind = "factory_attestation"
	// factoryRestartRecoveryKind records that a restart's casualty was sent
	// again — a review re-run, or a forge effect reconciled once.
	factoryRestartRecoveryKind = "factory_restart_recovered"
)

// factoryBootSource is the seam through which the controller learns the process
// generation it dispatches under. The bridge's own adapter reads it from the
// daemon's drain coordinator, which holds the boot id the activation journalled.
// A scripted adapter that has none leaves every effect bootless, which is the
// safe default: no boot means no proof, and no proof means the person decides.
type factoryBootSource interface {
	FactoryBootID() string
}

// bootID is the process generation this controller runs in, or "" when nothing
// can say. Callers treat "" as "no proof", never as a boot.
func (c *FactoryController) bootID() string {
	if c == nil || c.effects == nil {
		return ""
	}
	src, ok := c.effects.(factoryBootSource)
	if !ok {
		return ""
	}
	return src.FactoryBootID()
}

// factoryRestartCasualty reports whether the factory can prove effect e, left
// in flight, is a daemon restart's casualty rather than a step whose outcome is
// merely unread. It is one function because it is one decision, and both halves
// are required: the dispatching boot must differ from the running one, and the
// fleet must positively account for the worker with no runtime behind it.
//
// A worker that is merely not named — an observation that could not be read, or
// one whose absent list is empty — is not proof of absence. The bound is the
// last condition: an effect the factory has already recovered once, and that is
// uncertain again, is the person's, so a recovery that does not stick cannot
// loop.
func (c *FactoryController) factoryRestartCasualty(item FactoryItem, e FactoryEffect, obs FactoryObservation) (string, bool) {
	if e.Status != "dispatched" && e.Status != "uncertain" {
		return "", false
	}
	if e.Outcome != nil {
		return "", false
	}
	if e.Delegated != nil {
		// A turn that handed back delegated work is settled against the
		// continuation it journalled, never against the observation alone
		// (reconcileDelegated). The continuation runs on a worker of its own —
		// Delegated.WorkerID/SessionID, not the effect's own worker — and the
		// children the turn left may still be running, so recovering it here
		// would attest the wrong worker and leave the continuation unsettled.
		// That reconciliation runs after this pass, and raises as it always did
		// when it cannot prove the continuation's own outcome.
		return "", false
	}
	boot := c.bootID()
	if boot == "" || e.BootID == "" || e.BootID == boot {
		// Nothing recorded the boot, or the effect was dispatched by this very
		// process: either way no restart took it, and the person decides.
		return "", false
	}
	if obs.Error != "" {
		// The observation did not read: absence is unknown, not proven.
		return "", false
	}
	worker := factoryEffectWorker(item, e)
	if worker == nil || worker.AgentID == "" {
		return "", false
	}
	absent := false
	for _, id := range obs.AbsentWorkers {
		if id == worker.AgentID {
			absent = true
			break
		}
	}
	if !absent {
		return "", false
	}
	for _, h := range item.History {
		if h.EffectID == e.ID && (h.Kind == factoryAttestationKind || h.Kind == factoryRestartRecoveryKind) {
			// Recovered once already, and uncertain again: that is a new stop,
			// and it is the person's (design D1's bound).
			return "", false
		}
	}
	return boot, true
}

// factoryEffectWorker is the worker an effect ran on: the one it names, or — for
// an effect that names none, such as a publish the bridge runs itself — the
// item's newest worker, whose checkout and session the step used.
func factoryEffectWorker(item FactoryItem, e FactoryEffect) *FactoryWorker {
	if e.Worker != nil {
		return e.Worker
	}
	for n := len(item.Workers) - 1; n >= 0; n-- {
		w := item.Workers[n]
		return &w
	}
	return nil
}

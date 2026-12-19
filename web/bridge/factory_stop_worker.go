package bridge

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// The person's way out of a recovery decision whose worker is still running.
//
// An attestation is a person's word that the previous worker stopped, and the
// bridge refuses it while the fleet holds a runtime for any of the item's
// workers (factoryWorkerAttestationRefusal). The worker's own actions are the
// factory's, not the person's (checkFactoryActionContext), so a person who is
// told "a runtime is still live" has had nothing they could do about it, and a
// worker that sits idle after its turn ended — a provider limit, say — never
// goes away by itself. stop_worker is the factory doing that stop on the
// person's word, and then taking the attestation exactly as recover does.
//
// What is ended is the process. The agent record, the saved session and the
// retained checkout stay, and the worker is recorded parked, which is the one
// thing that keeps the fleet from starting it again (its supervisor restarts a
// process that is only signalled, and reattach restores one that is not
// parked). The implementer's checkout is what the factory resumes on, so it is
// never touched.
//
// A worker in the middle of a turn is not stopped. The item-wide stop ends a
// running turn by cancelling it, because that is what the person asked of the
// whole item; this action is asked of a worker whose outcome is unconfirmed,
// and ending a turn there could end work nobody has read. The refusal says so
// and names the item-wide stop.

// factoryRuntimeStopper is what the controller needs of an adapter to stop a
// worker's runtime on the person's word. An adapter that cannot (a fake, an
// older transport) refuses the command.
type factoryRuntimeStopper interface {
	// LiveWorkerRuntimes names the item's workers that have a runtime now and
	// reports why stopping them would be unsafe. It changes nothing.
	LiveWorkerRuntimes(context.Context, FactoryItem) ([]string, error)
	// StopWorkerRuntimes ends every live runtime of the item's workers and
	// names the workers it stopped.
	StopWorkerRuntimes(context.Context, FactoryItem) ([]string, error)
}

func (f *factoryEffects) LiveWorkerRuntimes(ctx context.Context, item FactoryItem) ([]string, error) {
	host, err := f.hostForItem(item)
	if err != nil {
		return nil, err
	}
	return host.LiveWorkerRuntimes(ctx, item)
}

func (f *factoryEffects) StopWorkerRuntimes(ctx context.Context, item FactoryItem) ([]string, error) {
	host, err := f.hostForItem(item)
	if err != nil {
		return nil, err
	}
	return host.Stop(ctx, item)
}

// factoryStopWorkerRefusal says why an item does not take stop_worker, or nil.
// It is the rule the journal's apply and the pre-check share, and it answers a
// decision that has moved on in the words retry uses, so a person who answered
// twice reads the same refusal either way.
func factoryStopWorkerRefusal(i FactoryItem, c FactoryCommand) error {
	if i.Decision == nil {
		return fmt.Errorf("%w: the decision was already answered; the item is %s and has no worker to stop", ErrFactoryConflict, i.State)
	}
	if i.Decision.ID != c.DecisionID {
		return fmt.Errorf("%w: the decision you answered was already answered; the item now asks a %s decision", ErrFactoryConflict, i.Decision.Kind)
	}
	if i.Decision.Kind != "recovery" {
		return fmt.Errorf("%w: stopping the worker answers a recovery decision, not %q", ErrFactoryConflict, i.Decision.Kind)
	}
	if factoryDecisionIsPublish(i) {
		return fmt.Errorf("%w: check the publication again to verify its outcome", ErrFactoryConflict)
	}
	if len(i.Workers) == 0 {
		return fmt.Errorf("%w: the item has no worker whose stop could be confirmed", ErrFactoryConflict)
	}
	return nil
}

// factoryStopWorkerReason is the reason the attestation that follows the stop
// records. It names the worker w, which is what the attestation demands, and
// says the factory ended the runtime itself. The worker is the one the
// attestation is about, which is not always the item's last
// (factory-polish R4).
func factoryStopWorkerReason(w FactoryWorker, stopped []string, said string) string {
	worker := w.AgentID
	reason := "The worker " + worker + " has stopped: the factory ended its runtime at the person's request"
	if len(stopped) > 0 {
		reason += " (" + strings.Join(stopped, ", ") + ")"
	}
	if said = strings.TrimSpace(said); said != "" {
		reason += "; " + said
	}
	return reason
}

// stopWorker runs one stop_worker command: it refuses what the item cannot
// take, journals the request, ends the live runtimes, and then settles the
// recovery decision through the attestation path.
//
// The checks that read the fleet run before anything is journalled, so a busy
// worker is refused without a trace and the same request id can be sent again
// once it is idle. A request already journalled replays and does nothing.
func (c *FactoryController) stopWorker(ctx context.Context, itemID string, cmd FactoryCommand, p *factoryPrincipal) (FactoryItem, error) {
	stopper, ok := c.effects.(factoryRuntimeStopper)
	if !ok {
		return FactoryItem{}, fmt.Errorf("%w: this factory cannot stop a worker's runtime", ErrFactoryUnavailable)
	}
	before, err := c.store.Get(itemID)
	if err != nil {
		return FactoryItem{}, err
	}
	if before.Version == cmd.ExpectedVersion {
		if err := factoryStopWorkerRefusal(before, cmd); err != nil {
			return FactoryItem{}, err
		}
		live, err := stopper.LiveWorkerRuntimes(ctx, before)
		if err != nil {
			return FactoryItem{}, fmt.Errorf("%w: the worker's runtime was not stopped: %v; stop the whole item instead, or wait for the turn to end", ErrFactoryConflict, err)
		}
		if len(live) == 0 {
			return FactoryItem{}, fmt.Errorf("%w: no runtime is live for the item's workers; confirm the worker stopped instead", ErrFactoryConflict)
		}
	}
	raw, err := factoryCommandJournal(cmd, p)
	if err != nil {
		return FactoryItem{}, err
	}
	saved, err := c.store.Update(itemID, cmd.RequestID, cmd.ExpectedVersion, raw, func(dst *FactoryItem) error {
		if err := factoryStopWorkerRefusal(*dst, cmd); err != nil {
			return err
		}
		dst.History = append(dst.History, p.event("stop_worker_requested", "the person asked the factory to stop the worker's runtime and confirm it stopped: "+strings.TrimSpace(cmd.Reason), cmd.DecisionID, c.now()))
		return nil
	}, c.now())
	if err == nil {
		c.noteItem(saved)
	}
	if err != nil || before.Version != cmd.ExpectedVersion {
		return saved, err
	}
	stopped, stopErr := stopper.StopWorkerRuntimes(ctx, saved)
	if stopErr != nil {
		note := "the worker's runtime was not stopped: " + stopErr.Error()
		if len(stopped) > 0 {
			note += " (already stopped: " + strings.Join(stopped, ", ") + ")"
		}
		latest, _ := c.internalUpdate(saved, "stop_worker_failed", func(dst *FactoryItem) error {
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "stop_worker_failed", Message: note})
			return nil
		})
		if latest.ID == "" {
			latest = saved
		}
		return latest, fmt.Errorf("%w: %s", ErrFactoryConflict, note)
	}
	saved, err = c.internalUpdate(saved, "worker_runtime_stopped", func(dst *FactoryItem) error {
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "worker_runtime_stopped", Message: "the factory stopped the runtime of " + strings.Join(stopped, ", ") + "; the agent record, the saved session and the retained checkout are kept"})
		return nil
	})
	if err != nil {
		return saved, err
	}
	// The attestation is about the worker whose effect is unconfirmed when the
	// last effect names one, and about the item's last worker otherwise — the
	// worker the settled path below attests (factory-polish R4).
	reason := factoryStopWorkerReason(factoryAttestationWorker(saved), stopped, cmd.Reason)
	var result FactoryItem
	// With every effect settled there is no effect for the reconcile pass to
	// attest on, and the worker the stop parked on the agent record would read
	// as settled there: the attestation is recorded here, as recover records it
	// for such an item (attestSettledWorker).
	if last := saved.Workers[len(saved.Workers)-1]; !last.Parked && factoryAttestable(saved, last) {
		result, err = c.attestSettledWorker(saved, last, reason)
	} else {
		result, err = c.reconcile(ctx, saved, true, reason)
	}
	if err != nil {
		return result, err
	}
	// The attestation and the reconcile pass park only the worker they settled
	// on, while StopFactoryWorkerRuntimes ended every live runtime of the
	// item. Every other row whose runtime this stop ended is parked here too,
	// so the item holds no lane for a worker the fleet already records parked
	// and no unparked stopped row drives a park the fleet refuses.
	unparked := false
	for _, w := range result.Workers {
		if !w.Parked && slices.Contains(stopped, w.AgentID) {
			unparked = true
		}
	}
	if unparked {
		result, err = c.internalUpdate(result, "worker_rows_parked", func(dst *FactoryItem) error {
			for n := range dst.Workers {
				if slices.Contains(stopped, dst.Workers[n].AgentID) {
					dst.Workers[n].Parked = true
				}
			}
			return nil
		})
		if err != nil {
			return result, err
		}
	}
	c.Wake()
	return result, nil
}

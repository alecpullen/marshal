package bridge

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// FactoryWorkerRestartedError is what a worker turn's dispatch answers when the
// worker named by the effect has no runtime because a daemon restart took its
// process, while its agent record, ownership tag and saved session are all
// intact. Nothing was sent: the turn never started, and the worker is idle, so
// this is neither a refusal a person must read nor an outcome to be unsure of.
// The controller settles it by parking the worker (its session is saved) and
// letting the derivation resume it, which is what every parked worker already
// gets.
//
// It carries the agent so the controller settles only the item's own worker: an
// unknown agent that is some other agent stays an ordinary refusal.
type FactoryWorkerRestartedError struct{ AgentID string }

func (e *FactoryWorkerRestartedError) Error() string {
	return fmt.Sprintf("factory worker %s lost its runtime to a daemon restart; its saved session is resumed", e.AgentID)
}

// factoryWorkerRestarted extracts the typed error from err's chain.
func factoryWorkerRestarted(err error) (*FactoryWorkerRestartedError, bool) {
	var lost *FactoryWorkerRestartedError
	if errors.As(err, &lost) {
		return lost, true
	}
	return nil, false
}

func isFactoryWorkerRestarted(err error) bool {
	_, ok := factoryWorkerRestarted(err)
	return ok
}

// factoryWorkerRestartLost reports whether the observation proved worker w, which
// the journal records as live, was taken by a restart and nothing in the item's
// journal is still unsettled around it: no effect is dispatched or uncertain, the
// last effect is not an operator's attestation (whose fresh resume owns the
// worker's session), and the last effect is settled or a step that has not been
// dispatched yet. Unlike factoryWorkerAbsent, a step that waits prepared does not
// count against it, because a prepared step is exactly what a restart leaves
// behind a worker that was idle when it came.
func factoryWorkerRestartLost(i FactoryItem, obs FactoryObservation, w FactoryWorker) bool {
	if w.Parked || len(i.Effects) == 0 || factoryEffectInFlight(i) || factoryLastAttested(i) {
		return false
	}
	switch last := i.Effects[len(i.Effects)-1]; {
	case last.Status == "completed":
	case last.Status == "prepared" && last.Kind != "park" && last.Kind != "resume":
	default:
		return false
	}
	for _, id := range obs.AbsentWorkers {
		if id == w.AgentID {
			return true
		}
	}
	return false
}

// factoryUnknownAgentText is the text the fleet's refusal names an agent with.
func factoryUnknownAgentText(agentID string) string {
	return fmt.Sprintf("%s: agent %s", ErrUnknownAgent.Error(), agentID)
}

// factoryRestartRefusedStep reports whether the item sits on the decision an
// earlier build raised for this restart: a worker step the bridge refused before
// dispatch because the item's own worker was "unknown" to the fleet. Both the
// decision and the completed step must name that worker, so an unknown agent
// that is some other agent is never matched.
func factoryRestartRefusedStep(i FactoryItem, w FactoryWorker) (FactoryEffect, bool) {
	last := factoryLastEffect(i)
	d := i.Decision
	if last == nil || d == nil || d.Kind != "worker_failed" || last.Status != "completed" || last.Outcome == nil {
		return FactoryEffect{}, false
	}
	if last.Kind != "implement" && last.Kind != "describe" && last.Kind != "review" || last.Worker == nil || last.Worker.AgentID != w.AgentID {
		return FactoryEffect{}, false
	}
	text := factoryUnknownAgentText(w.AgentID)
	if last.Outcome.Report != nil || !strings.Contains(last.Outcome.Error, text) || !strings.Contains(d.Reason, text) {
		return FactoryEffect{}, false
	}
	return *last, true
}

// factorySettleRestartedWorker rewrites dst so a worker step that never started
// because a restart took its worker is derived again after the worker resumes.
//
// The step is the item's newest effect (a dispatched or prepared turn, or one an
// earlier build completed with the refusal). It is closed as one that did not
// run, the round it opened is dropped, and the worker is parked by a prepared
// park effect that records the step as what the item resumes into. The park is
// the effect every waiting item gets, so the derivation that follows resumes the
// worker from its saved session (a step that runs on a parked worker derives its
// resume first) and then derives the same step again, with the same round
// number: no round is spent and no decision is raised.
func factorySettleRestartedWorker(dst *FactoryItem, step FactoryEffect, w FactoryWorker, now time.Time) error {
	if len(dst.Effects) == 0 {
		return ErrFactoryConflict
	}
	last := &dst.Effects[len(dst.Effects)-1]
	if last.ID != step.ID || last.Kind != step.Kind {
		return ErrFactoryConflict
	}
	for n := range dst.Workers {
		if dst.Workers[n].AgentID == w.AgentID && dst.Workers[n].Parked {
			return ErrFactoryConflict
		}
	}
	note := "the worker's runtime was lost to a daemon restart before the " + step.Kind + " turn was sent; nothing started, and the worker resumes from its saved session"
	switch last.Status {
	case "dispatched", "prepared":
		last.Status = "completed"
		last.Outcome = &FactoryOutcome{EffectID: last.ID, Confirmed: true, Error: note}
	case "completed":
		if last.Outcome == nil || last.Outcome.Error == "" {
			return ErrFactoryConflict
		}
	default:
		return ErrFactoryConflict
	}
	if step.Kind == "implement" {
		factoryDropFailedRound(dst)
	}
	if dst.Decision != nil && dst.Decision.Kind == "worker_failed" {
		dst.Decision = nil
	}
	parked := w
	e := factoryNext(dst, "park", w.Role, 0, now)
	park := &dst.Effects[len(dst.Effects)-1]
	park.Worker = &parked
	park.ResumeTo = step.Kind
	dst.State = factoryStateAfterRecovery(step)
	dst.History = append(dst.History, FactoryEvent{At: now, Kind: "worker_restarted", EffectID: e.ID, Message: note})
	return nil
}

// settleRestartedWorker is the controller's answer to a worker step refused
// because the worker's runtime did not survive a restart. It runs with the
// controller's lock held, in finishEffect.
func (c *FactoryController) settleRestartedWorker(item FactoryItem, e FactoryEffect) error {
	if e.Worker == nil {
		return ErrFactoryConflict
	}
	_, err := c.internalUpdate(item, "worker_restarted", func(dst *FactoryItem) error {
		return factorySettleRestartedWorker(dst, e, *e.Worker, c.now())
	})
	if err == nil {
		c.Wake()
	}
	return err
}

// factoryRestartRefusedParked is factoryRestartRefusedStep for an item whose
// controller already parked the worker on that decision (parkWaiting does, for
// any decision, once the runtime is gone): the journal then ends with the
// refused step and the park that followed it, and the park records the step the
// refused one would have continued into, which for a worker step is a publish and
// not the turn that never ran.
func factoryRestartRefusedParked(i FactoryItem, w FactoryWorker) (step FactoryEffect, ok bool) {
	n := len(i.Effects)
	d := i.Decision
	if !w.Parked || n < 2 || d == nil || d.Kind != "worker_failed" {
		return FactoryEffect{}, false
	}
	park, step := i.Effects[n-1], i.Effects[n-2]
	if park.Kind != "park" || park.Status != "completed" || park.Worker == nil || park.Worker.AgentID != w.AgentID || !factoryParkedWaiting(i, park) {
		return FactoryEffect{}, false
	}
	if step.Kind != "implement" && step.Kind != "describe" && step.Kind != "review" || step.Status != "completed" || step.Worker == nil || step.Worker.AgentID != w.AgentID || step.Outcome == nil || step.Outcome.Report != nil {
		return FactoryEffect{}, false
	}
	text := factoryUnknownAgentText(w.AgentID)
	if !strings.Contains(step.Outcome.Error, text) || !strings.Contains(d.Reason, text) {
		return FactoryEffect{}, false
	}
	return step, true
}

// factoryRepairParkedRestartRefusal points the park that followed a restart's
// refusal back at the step the refusal prevented, and gives the person's decision
// back: the worker is already parked, so the derivation resumes it into that step.
func factoryRepairParkedRestartRefusal(dst *FactoryItem, step FactoryEffect, now time.Time) error {
	n := len(dst.Effects)
	if n < 2 || dst.Effects[n-1].Kind != "park" || dst.Effects[n-2].ID != step.ID || dst.Decision == nil || dst.Decision.Kind != "worker_failed" {
		return ErrFactoryConflict
	}
	dst.Effects[n-1].ResumeTo = step.Kind
	if step.Kind == "implement" {
		factoryDropFailedRound(dst)
	}
	dst.Decision = nil
	dst.State = factoryStateAfterRecovery(step)
	note := "the " + step.Kind + " turn was refused because a daemon restart took the worker's runtime; the parked worker resumes into it from its saved session"
	dst.History = append(dst.History, FactoryEvent{At: now, Kind: "worker_restarted", EffectID: dst.Effects[n-1].ID, Message: note})
	return nil
}

// settleRestartRefusal settles an item that is stopped on the decision an earlier
// build raised when a worker step was refused for want of a runtime a restart
// took, when the observation proves the worker is the item's own and its saved
// session is there to resume. It reports whether it wrote the item.
func (c *FactoryController) settleRestartRefusal(item FactoryItem, obs FactoryObservation) (FactoryItem, bool, error) {
	if item.Decision == nil || item.Decision.Kind != "worker_failed" {
		return item, false, nil
	}
	for n := len(item.Workers) - 1; n >= 0; n-- {
		w := item.Workers[n]
		if factoryWorkerRestartLost(item, obs, w) {
			if step, ok := factoryRestartRefusedStep(item, w); ok {
				saved, err := c.internalUpdate(item, "worker_restarted", func(dst *FactoryItem) error {
					return factorySettleRestartedWorker(dst, step, w, c.now())
				})
				return saved, true, err
			}
			continue
		}
		if !w.Parked || !factoryObservedSession(obs, w) {
			continue
		}
		if step, ok := factoryRestartRefusedParked(item, w); ok {
			saved, err := c.internalUpdate(item, "worker_restarted", func(dst *FactoryItem) error {
				return factoryRepairParkedRestartRefusal(dst, step, c.now())
			})
			return saved, true, err
		}
	}
	return item, false, nil
}

// factoryObservedSession reports whether the observation found worker w's agent
// carrying the saved session the journal names, which is what a resume reloads.
func factoryObservedSession(obs FactoryObservation, w FactoryWorker) bool {
	for _, o := range obs.Workers {
		if o.AgentID == w.AgentID && o.SessionID != "" && o.SessionID == w.SessionID {
			return true
		}
	}
	return false
}

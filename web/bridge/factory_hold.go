package bridge

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// validateFactoryHold checks the durable hold record beside the item's other
// fields. A hold needs an id, a known state, an owner kind and a reason.
func validateFactoryHold(h *contract.FactoryItemHold) error {
	if h == nil {
		return nil
	}
	if strings.TrimSpace(h.ID) == "" {
		return fmt.Errorf("invalid hold id")
	}
	if h.State != contract.FactoryHoldTaking && h.State != contract.FactoryHoldInForce {
		return fmt.Errorf("invalid hold state")
	}
	switch h.Owner.Kind {
	case contract.ActorOwner, contract.ActorPerson, contract.ActorUnidentified,
		contract.ActorClient, contract.ActorAgent, contract.ActorFactory:
	default:
		return fmt.Errorf("invalid hold owner kind")
	}
	if strings.TrimSpace(h.Reason) == "" {
		return fmt.Errorf("invalid hold reason")
	}
	return nil
}

// factoryHeld reports whether an item has a hold in either state.
func factoryHeld(i FactoryItem) bool { return i.Hold != nil }

// factoryWorkPaused reports whether the factory must start no new work on an
// item: a plan revision paused its work, or a person or agent holds it.
func factoryWorkPaused(i FactoryItem) bool {
	return factoryRevisionWorkPaused(i) || factoryHeld(i)
}

// factoryPrincipalActor is the actor a request is attributed to for a hold: the
// actor the request already carries, or the client or session identity the
// principal names.
func factoryPrincipalActor(p *factoryPrincipal) contract.Actor {
	if p == nil {
		return contract.Actor{Kind: contract.ActorFactory}
	}
	if p.Actor.Kind != "" {
		return p.Actor
	}
	if p.ClientID != "" {
		return contract.Actor{Kind: contract.ActorClient, Name: p.ClientID}
	}
	if p.SessionID != "" {
		return contract.Actor{Kind: contract.ActorAgent, Name: p.SessionID}
	}
	if p.InstanceID != "" {
		return contract.Actor{Kind: contract.ActorAgent, Name: p.InstanceID}
	}
	return contract.Actor{Kind: contract.ActorUnidentified}
}

// factoryHoldOwnedBy reports whether a is the owner a hold names. An
// unidentified or nameless owner matches nobody, so everyone is asked to take
// over; the daemon's own owner actor matches itself.
func factoryHoldOwnedBy(h contract.FactoryItemHold, a contract.Actor) bool {
	if h.Owner.Kind != a.Kind {
		return false
	}
	if h.Owner.Kind == contract.ActorOwner {
		return true
	}
	if h.Owner.Kind == contract.ActorUnidentified || strings.TrimSpace(h.Owner.Name) == "" {
		return false
	}
	return h.Owner.Name == a.Name
}

func factoryActorLabel(a contract.Actor) string {
	switch a.Kind {
	case contract.ActorOwner:
		return "the owner"
	case contract.ActorFactory:
		return "the factory"
	case contract.ActorPerson, contract.ActorClient, contract.ActorAgent:
		if name := strings.TrimSpace(a.Name); name != "" {
			return name
		}
		return a.Kind
	default:
		if name := strings.TrimSpace(a.Name); name != "" {
			return name
		}
		return "unidentified"
	}
}

func factoryHoldHolder(h *contract.FactoryItemHold) string {
	if h == nil {
		return ""
	}
	label := factoryActorLabel(h.Owner)
	if h.Owner.Kind == contract.ActorAgent && strings.TrimSpace(h.For) != "" {
		label += " for " + strings.TrimSpace(h.For)
	}
	return label
}

// factoryHoldHead answers the commit the item's branch was at when a hold was
// taken: the last pull request's head, or else the last round's.
func factoryHoldHead(i FactoryItem) string {
	for n := len(i.PRs) - 1; n >= 0; n-- {
		if head := strings.TrimSpace(i.PRs[n].HeadSHA); head != "" {
			return head
		}
	}
	for n := len(i.Rounds) - 1; n >= 0; n-- {
		if head := strings.TrimSpace(i.Rounds[n].HeadSHA); head != "" {
			return head
		}
	}
	return ""
}

// factoryHoldCap bounds an end time a client or agent may ask for.
func factoryHoldCap(now time.Time) time.Time { return now.Add(24 * time.Hour) }

// scheduleHeldItem observes a held item and records what its pull request
// reports, without deriving any effect or raising a decision. A merged or
// closed pull request closes the item and removes the hold through the same
// closure the scheduler uses.
func (c *FactoryController) scheduleHeldItem(ctx context.Context, i FactoryItem) error {
	r := c.observeFor(ctx, i)
	if r.skipped {
		return nil
	}
	obs, err := r.obs, r.err
	if err != nil && obs.PR != nil && (obs.PR.State == "closed" || obs.PR.State == "merged") {
		next, _, advanceErr := AdvanceFactory(i, obs, c.now())
		if advanceErr != nil {
			return advanceErr
		}
		_, updateErr := c.internalUpdate(i, "closed_observe", func(dst *FactoryItem) error { *dst = next; dst.Version = i.Version; return nil })
		return updateErr
	}
	if err != nil {
		return nil
	}
	next, _, err := advanceFactoryGated(c.factoryNeedView(), i, obs, c.now(), func(string, string) bool { return false })
	if err != nil {
		return err
	}
	if reflect.DeepEqual(next, i) {
		return nil
	}
	_, err = c.internalUpdate(i, "hold_observe", func(dst *FactoryItem) error { *dst = next; dst.Version = i.Version; return nil })
	return err
}

// settleHoldTaking parks each unparked worker of a taking hold one at a time,
// through the path a stop uses to park, and then makes the hold in force.
// An item with no effect in flight is the only caller, so the running step has
// settled before the workers are parked.
func (c *FactoryController) settleHoldTaking(ctx context.Context, i FactoryItem) (bool, error) {
	if i.Hold == nil || i.Hold.State != contract.FactoryHoldTaking || factoryEffectInFlight(i) {
		return false, nil
	}
	for _, w := range i.Workers {
		if w.Parked {
			continue
		}
		workerItem := factoryCopy(i)
		workerItem.Workers = []FactoryWorker{w}
		o, err := c.effects.Observe(ctx, workerItem)
		if err != nil || (!factoryWorkerAbsent(i, o, w) && (!o.RuntimeKnown || !o.TurnIdle || !o.ActiveWorkKnown || !o.WorkIdle)) {
			return true, nil
		}
		next := factoryCopy(i)
		e := factoryNext(&next, "park", w.Role, 0, c.now())
		e.Worker = &w
		next.Effects[len(next.Effects)-1].Worker = &w
		saved, err := c.internalUpdate(i, "hold_park", func(dst *FactoryItem) error { *dst = next; dst.Version = i.Version; return nil })
		if err != nil {
			return true, err
		}
		return true, c.dispatch(ctx, saved, *e)
	}
	_, err := c.internalUpdate(i, "hold_in_force", func(dst *FactoryItem) error {
		if dst.Hold == nil || dst.Hold.State != contract.FactoryHoldTaking {
			return ErrFactoryConflict
		}
		dst.Hold.State = contract.FactoryHoldInForce
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "hold_in_force", Message: "the hold is in force; the item's workers are parked"})
		return nil
	})
	return true, err
}

// factoryHoldEndTime validates an end time a hold sets. A client or agent must
// name one at most 24 hours ahead, and one that names none gets 24 hours. A
// person may name none and may set any time in the future.
func factoryHoldEndTime(owner contract.Actor, until *time.Time, now time.Time) (*time.Time, error) {
	if until != nil && !until.IsZero() && !until.After(now) {
		return nil, fmt.Errorf("%w: an end time must be in the future", ErrFactoryConflict)
	}
	if until != nil && until.IsZero() {
		until = nil
	}
	if owner.Kind == contract.ActorClient || owner.Kind == contract.ActorAgent {
		cap := factoryHoldCap(now)
		if until == nil {
			return &cap, nil
		}
		if until.After(cap) {
			return nil, fmt.Errorf("%w: a %s hold must end within 24 hours", ErrFactoryConflict, owner.Kind)
		}
		return until, nil
	}
	return until, nil
}

// factoryApplyHold records a hold on an item. The item's state, decision,
// rounds and workers do not move: a hold sits beside them.
func factoryApplyHold(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error {
	if i.State == "closed" || i.State == "discarded" {
		return fmt.Errorf("%w: the item is %s and cannot be held", ErrFactoryConflict, i.State)
	}
	if i.Hold != nil {
		return fmt.Errorf("%w: %s already holds this item", ErrFactoryConflict, factoryHoldHolder(i.Hold))
	}
	reason := strings.TrimSpace(c.Reason)
	if reason == "" {
		return fmt.Errorf("%w: a hold needs a reason", ErrFactoryConflict)
	}
	owner := contract.Actor{Kind: contract.ActorUnidentified}
	forName := ""
	until := (*time.Time)(nil)
	if p != nil {
		owner = factoryPrincipalActor(p)
		if owner.Kind == contract.ActorAgent {
			forName = strings.TrimSpace(p.ActorFor)
		}
	}
	if c.Hold != nil {
		if c.Hold.Until != nil && !c.Hold.Until.IsZero() {
			u := c.Hold.Until.UTC()
			until = &u
		}
		// An agent's hold may name the person it acts for when the request
		// did not already know them: the receipt's authenticated person wins,
		// and the caller's `for` is the fallback.
		if owner.Kind == contract.ActorAgent && forName == "" {
			forName = strings.TrimSpace(c.Hold.For)
		}
		if owner.Kind != contract.ActorAgent {
			forName = strings.TrimSpace(c.Hold.For)
		}
	}
	if owner.Kind == "" {
		owner.Kind = contract.ActorUnidentified
	}
	end, err := factoryHoldEndTime(owner, until, now)
	if err != nil {
		return err
	}
	state := contract.FactoryHoldInForce
	if factoryEffectInFlight(*i) {
		state = contract.FactoryHoldTaking
	} else {
		for _, w := range i.Workers {
			if !w.Parked {
				state = contract.FactoryHoldTaking
				break
			}
		}
	}
	hold := &contract.FactoryItemHold{
		ID:     fmt.Sprintf("hold-%s-%d", i.ID, i.Version+1),
		State:  state,
		Owner:  owner,
		For:    forName,
		Reason: reason,
		Since:  now,
		Until:  end,
		Head:   factoryHoldHead(*i),
	}
	i.Hold = hold
	message := fmt.Sprintf("held by %s: %s", factoryHoldHolder(hold), reason)
	i.History = append(i.History, p.event("held", message, "", now))
	return nil
}

// factoryApplyTakeOver moves a hold to the caller. The previous owner is named
// in the history, and both owners keep it.
func factoryApplyTakeOver(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error {
	if i.Hold == nil {
		return fmt.Errorf("%w: the item is not held", ErrFactoryConflict)
	}
	if c.Hold == nil || strings.TrimSpace(c.Hold.HoldID) == "" {
		return fmt.Errorf("%w: take_over needs the hold id you read", ErrFactoryConflict)
	}
	if i.Hold.ID != c.Hold.HoldID {
		return fmt.Errorf("%w: the hold changed; read the item again and take over the hold that stands now", ErrFactoryConflict)
	}
	reason := strings.TrimSpace(c.Reason)
	if reason == "" {
		return fmt.Errorf("%w: take over needs a reason", ErrFactoryConflict)
	}
	previous := i.Hold.Owner
	owner := contract.Actor{Kind: contract.ActorFactory}
	if p != nil {
		owner = factoryPrincipalActor(p)
	}
	if owner.Kind == "" {
		owner.Kind = contract.ActorUnidentified
	}
	// Taking over an expired hold is not gated on the previous owner's end
	// time: an end time that passed asks the previous owner about it (H2),
	// and is never the taker's barrier.
	until := i.Hold.Until
	if c.Hold != nil && c.Hold.Until != nil && !c.Hold.Until.IsZero() {
		u := c.Hold.Until.UTC()
		until = &u
	}
	if until != nil && !until.After(now) {
		until = nil
	}
	end, err := factoryHoldEndTime(owner, until, now)
	if err != nil {
		return err
	}
	i.Hold.Owner = owner
	i.Hold.Until = end
	i.Hold.AskedAt = nil
	if owner.Kind == contract.ActorAgent {
		forName := ""
		if p != nil {
			forName = strings.TrimSpace(p.ActorFor)
		}
		if forName == "" && c.Hold != nil {
			forName = strings.TrimSpace(c.Hold.For)
		}
		if forName != "" {
			i.Hold.For = forName
		}
	} else if c.Hold != nil && c.Hold.For != "" {
		i.Hold.For = strings.TrimSpace(c.Hold.For)
	}
	message := fmt.Sprintf("hold taken over from %s by %s: %s", factoryActorLabel(previous), factoryActorLabel(owner), reason)
	i.History = append(i.History, p.event("hold_taken_over", message, "", now))
	return nil
}

// factoryApplyExtendHold sets a hold's end time. Only its owner may extend it.
func factoryApplyExtendHold(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error {
	if i.Hold == nil {
		return fmt.Errorf("%w: the item is not held", ErrFactoryConflict)
	}
	if c.Hold == nil || strings.TrimSpace(c.Hold.HoldID) == "" {
		return fmt.Errorf("%w: extend_hold needs the hold id you read", ErrFactoryConflict)
	}
	if i.Hold.ID != c.Hold.HoldID {
		return fmt.Errorf("%w: the hold changed; read the item again", ErrFactoryConflict)
	}
	if c.Hold.Until == nil || c.Hold.Until.IsZero() {
		return fmt.Errorf("%w: extend_hold needs an end time", ErrFactoryConflict)
	}
	end, err := factoryHoldEndTime(i.Hold.Owner, c.Hold.Until, now)
	if err != nil {
		return err
	}
	if end == nil {
		return fmt.Errorf("%w: extend_hold needs an end time", ErrFactoryConflict)
	}
	i.Hold.Until = end
	i.Hold.AskedAt = nil
	message := "extended the hold until " + end.UTC().Format(time.RFC3339)
	i.History = append(i.History, p.event("hold_extended", message, "", now))
	return nil
}

// factoryHoldAdmits is the one gate a held item's commands pass. It answers nil
// when the item is not held, or for commands that are open to everyone;
// otherwise only the owner may act, and a command that would start the factory
// asks the owner to release the hold first.
func factoryHoldAdmits(i FactoryItem, cmd FactoryCommand, p *factoryPrincipal) error {
	if i.Hold == nil {
		return nil
	}
	switch cmd.Kind {
	case "set_priority", "rank", "take_over", "link_pr", "refresh_pr_evidence", "assess_completion":
		return nil
	}
	if p == nil {
		return fmt.Errorf("%w: authenticated principal required", ErrFactoryConflict)
	}
	if factoryHoldOwnedBy(*i.Hold, factoryPrincipalActor(p)) {
		switch cmd.Kind {
		case "retry", "recover", "approve", "accept", "soft_start":
			return fmt.Errorf("%w: Release the hold first: this would start the factory on the item", ErrFactoryConflict)
		}
		return nil
	}
	return fmt.Errorf("%w: %s holds this item: %s. Take it over to act on it", ErrFactoryConflict, factoryHoldHolder(i.Hold), i.Hold.Reason)
}

package bridge

import (
	"context"
	"errors"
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

// factoryHoldOwnerUnnamed reports whether a hold's owner cannot be told apart
// from anyone else: it is unidentified or has no name. The daemon's own owner
// is named by its kind, so it is never unnamed.
func factoryHoldOwnerUnnamed(h contract.FactoryItemHold) bool {
	switch h.Owner.Kind {
	case contract.ActorUnidentified:
		return true
	case contract.ActorOwner, contract.ActorFactory:
		return false
	}
	return strings.TrimSpace(h.Owner.Name) == ""
}

// factoryHoldUnnamedPair reports whether neither the hold's owner nor the
// caller can be told apart from anyone else: the owner is unidentified or has
// no name, and the caller is unidentified. The daemon's own owner is named by
// its kind, so it is never unnamed.
func factoryHoldUnnamedPair(h contract.FactoryItemHold, a contract.Actor) bool {
	return a.Kind == contract.ActorUnidentified && factoryHoldOwnerUnnamed(h)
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

// factoryHoldHandover answers what a hold's owner needs to work on the branch:
// the branch, its head and base, the pull request, and one line on how to check
// it out. While the hold is taking, the running step is named as the wait and
// the owner is told not to push yet (design D4).
func factoryHoldHandover(i FactoryItem) *contract.FactoryHoldHandover {
	if i.Hold == nil {
		return nil
	}
	h := &contract.FactoryHoldHandover{
		Ready:  true,
		Branch: i.Branch,
		Head:   strings.TrimSpace(i.Hold.Head),
		Base:   i.BaseSHA,
	}
	if len(i.PRs) > 0 {
		pr := i.PRs[len(i.PRs)-1]
		h.PRNumber = pr.Number
		h.PRURL = pr.URL
		if strings.TrimSpace(pr.HeadSHA) != "" {
			h.Head = pr.HeadSHA
		}
		if strings.TrimSpace(pr.BaseSHA) != "" {
			h.Base = pr.BaseSHA
		}
	}
	if len(i.Rounds) > 0 {
		r := i.Rounds[len(i.Rounds)-1]
		if strings.TrimSpace(r.BaseSHA) != "" {
			h.Base = r.BaseSHA
		}
		if h.Head == "" && strings.TrimSpace(r.HeadSHA) != "" {
			h.Head = r.HeadSHA
		}
	}
	if h.Branch != "" {
		h.Checkout = fmt.Sprintf("git fetch origin %s && git checkout -B %s origin/%s", h.Branch, h.Branch, h.Branch)
	}
	if i.Hold.State == contract.FactoryHoldTaking {
		h.Ready = false
		h.Wait = "Wait for the running step to end before you push"
	}
	return h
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

// factoryHoldOverdue reports whether the hold's owner must be asked about its
// end time now: Until has passed, or a person's hold with no Until three days
// after the later of Since and the last push the branch made under it. The
// question is asked once: AskedAt is set, and only an extend or a take over
// clears it (design D13, D14).
func factoryHoldOverdue(i FactoryItem, now time.Time) bool {
	h := i.Hold
	if h == nil || h.AskedAt != nil {
		return false
	}
	if h.Until != nil && !h.Until.IsZero() {
		return !now.Before(*h.Until)
	}
	switch h.Owner.Kind {
	case contract.ActorPerson, contract.ActorUnidentified, contract.ActorOwner:
	default:
		return false
	}
	anchor := h.Since
	if h.PushedAt != nil && h.PushedAt.After(anchor) {
		anchor = *h.PushedAt
	}
	return !now.Before(anchor.Add(72 * time.Hour))
}

// factoryHoldAddressee names who a hold's overdue question is addressed to:
// the person an agent's hold acts for, the named owner, or everyone (empty).
func factoryHoldAddressee(h *contract.FactoryItemHold) string {
	if h == nil {
		return ""
	}
	if h.Owner.Kind == contract.ActorAgent {
		// An agent's hold is addressed to the person it acts for, or else to
		// everyone; never to the agent itself (design D14, plan task 3).
		return strings.TrimSpace(h.For)
	}
	if h.Owner.Kind == contract.ActorPerson || h.Owner.Kind == contract.ActorClient {
		return strings.TrimSpace(h.Owner.Name)
	}
	return ""
}

// factoryHoldOverdueWords is the overdue question in words that name the item,
// the people and the reason.
func factoryHoldOverdueWords(item FactoryItem, h *contract.FactoryItemHold) string {
	who := factoryHoldAddressee(h)
	title := strings.TrimSpace(item.Title)
	if title == "" {
		title = "this item"
	}
	prefix := ""
	if who != "" {
		prefix = who + ": "
	}
	return fmt.Sprintf("%s%s is held by %s: %s. Extend the hold, release it, or let it go.",
		prefix, title, factoryHoldHolder(h), h.Reason)
}

// scheduleHeldItem observes a held item and records what its pull request
// reports, without deriving any effect or raising a decision. A merged or
// closed pull request closes the item and removes the hold through the same
// closure the scheduler uses.
func (c *FactoryController) scheduleHeldItem(ctx context.Context, i FactoryItem) error {
	now := c.now()
	if factoryHoldOverdue(i, now) {
		// The end time passed (or a quiet hold has gone three days without a
		// push): the owner is asked once, and the hold stays in force.
		at := now
		updated, err := c.internalUpdate(i, "hold_overdue", func(dst *FactoryItem) error {
			if !factoryHoldOverdue(*dst, now) {
				return ErrFactoryConflict
			}
			dst.Hold.AskedAt = &at
			dst.History = append(dst.History, FactoryEvent{At: now, Kind: "hold_overdue",
				Message: factoryHoldOverdueWords(*dst, dst.Hold)})
			return nil
		})
		if err != nil && !errors.Is(err, ErrFactoryConflict) {
			return err
		}
		if err == nil {
			i = updated
		}
	}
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
	next, _, err := advanceFactoryGated(c.factoryNeedView(), i, obs, c.now(), func(string, string) bool { return false }, nil)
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
		if owner.Kind == contract.ActorAgent || owner.Kind == contract.ActorClient {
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
			if named := strings.TrimSpace(c.Hold.For); named != "" {
				forName = named
			}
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
func factoryHoldAdmits(i FactoryItem, cmd FactoryCommand, p *factoryPrincipal, now time.Time) error {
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
	if cmd.Kind == "release_hold" && i.Hold.AskedAt != nil && now.Sub(*i.Hold.AskedAt) > 24*time.Hour {
		// A forgotten hold: a day after its owner was asked about the end time
		// that passed, anyone may release it without taking it over (design
		// D13).
		return nil
	}
	if factoryHoldOwnedBy(*i.Hold, factoryPrincipalActor(p)) {
		switch cmd.Kind {
		case "retry", "recover", "approve", "accept", "soft_start":
			return fmt.Errorf("%w: Release the hold first: this would start the factory on the item", ErrFactoryConflict)
		}
		return nil
	}
	if factoryHoldUnnamedPair(*i.Hold, factoryPrincipalActor(p)) {
		// Neither the owner nor the caller can be told apart from anyone else,
		// so the caller may let the hold go or extend it; every other kind is
		// refused until the hold is released (design D1, D2).
		switch cmd.Kind {
		case "release_hold", "extend_hold":
			return nil
		}
	}
	return fmt.Errorf("%w: %s holds this item: %s. Take it over to act on it", ErrFactoryConflict, factoryHoldHolder(i.Hold), i.Hold.Reason)
}

// factoryHoldReleaseEvidence is what a release_hold command read from the forge
// and the remote branch before the journal's mutation: the pull request, the
// branch's head as the remote has it now, whether the branch is gone, and git's
// proof of what the branch did since the hold was taken.
type factoryHoldReleaseEvidence struct {
	PR         *FactoryPR
	RemoteHead string
	// Gone is true when the remote has no such branch.
	Gone bool
	// Proof says whether the hold's head is an ancestor of the remote head.
	Proof factoryBaseProof
	// Commits are the subject lines of the commits the branch added since the
	// hold's head, at most 20.
	Commits []string
	// CommitCount is how many commits the branch added since the hold's head.
	CommitCount int
	// SettledEffectID is an effect StopStep left uncertain that the release
	// settles because its worker is proved idle: it completes as not finished,
	// and its work is judged from the branch.
	SettledEffectID string
}

// factoryHoldReleaseRead reads the pull request and the remote branch for a
// release_hold command. A value that cannot answer it has no seam to read the
// branch through.
type factoryHoldReleaseReader interface {
	holdReleaseRead(ctx context.Context, item FactoryItem) (*factoryHoldReleaseEvidence, error)
}

// factoryHoldReleaseEvidenceRead is the pre-read a release_hold command makes
// before its apply: the branch is read outside the journal's atomic mutation,
// exactly as an adoption reads its pull request there.
func (c *FactoryController) holdReleaseEvidenceRead(ctx context.Context, item FactoryItem) (*factoryCompletionEvidence, error) {
	reader, ok := c.effects.(factoryHoldReleaseReader)
	if !ok {
		return nil, fmt.Errorf("%w: the branch could not be read, so the hold stays", ErrFactoryConflict)
	}
	ev, err := reader.holdReleaseRead(ctx, item)
	if err != nil {
		return nil, err
	}
	return &factoryCompletionEvidence{HoldRelease: ev}, nil
}

// holdReleaseRead is the production reader of what release_hold needs: the pull
// request from the forge, the remote branch's head, and what the branch did
// since the hold's head. Anything it cannot read keeps the hold: a release on a
// branch nobody read is never applied.
func (f *factoryEffects) holdReleaseRead(ctx context.Context, item FactoryItem) (*factoryHoldReleaseEvidence, error) {
	if f == nil || f.fleet == nil {
		return nil, fmt.Errorf("%w: the branch could not be read, so the hold stays", ErrFactoryConflict)
	}
	ev := &factoryHoldReleaseEvidence{}
	if len(item.PRs) > 0 && item.PRs[len(item.PRs)-1].Number > 0 {
		repo, _, forge, cred, err := f.forge(ctx, item)
		if err != nil || forge == nil {
			return nil, fmt.Errorf("%w: the branch could not be read, so the hold stays", ErrFactoryConflict)
		}
		pr, err := forge.GetFactoryPR(ctx, repo, item.PRs[len(item.PRs)-1].Number, cred)
		if err != nil {
			return nil, fmt.Errorf("%w: the branch could not be read, so the hold stays", ErrFactoryConflict)
		}
		ev.PR = &pr
	}
	if strings.TrimSpace(item.Branch) != "" && f.fleet.git != nil {
		gitRepo, ok := f.fleet.ws.Repo(item.RepoID)
		if !ok {
			return nil, fmt.Errorf("%w: the branch could not be read, so the hold stays", ErrFactoryConflict)
		}
		cred, err := f.fleet.creds.Resolve(ctx, DefaultOwnerID, gitRepo.CredRef)
		if err != nil {
			return nil, fmt.Errorf("%w: the branch could not be read, so the hold stays", ErrFactoryConflict)
		}
		raw, err := f.fleet.git.runCtx(ctx, "", cred, "ls-remote", gitRepo.URL, "refs/heads/"+item.Branch)
		if err != nil {
			return nil, fmt.Errorf("%w: the branch could not be read, so the hold stays", ErrFactoryConflict)
		}
		fields := strings.Fields(string(raw))
		if len(fields) == 2 && fields[1] == "refs/heads/"+item.Branch {
			ev.RemoteHead = fields[0]
		} else {
			ev.Gone = true
		}
	}
	// The branch's move since the hold was taken: only a proof of ancestry is
	// forward, and everything else (a rewritten head, a branch that is gone, and
	// a git that could not answer) is the conflict question's.
	if item.Hold != nil && strings.TrimSpace(item.Hold.Head) != "" && ev.RemoteHead != "" && ev.RemoteHead != item.Hold.Head {
		ev.Proof = f.git.HeadDescent(ctx, item, item.Hold.Head, ev.RemoteHead)
		if ev.Proof == factoryBaseDescends {
			ev.CommitCount, ev.Commits = f.git.holdCommits(ctx, item, item.Hold.Head, ev.RemoteHead)
		}
	}
	// An effect StopStep left uncertain is settled first: once the worker is
	// proved idle it completes as not finished, and its work is judged from the
	// branch (design D10, H1 stop step).
	for _, e := range item.Effects {
		if e.Status != "uncertain" {
			continue
		}
		obs, err := f.ObserveWorkers(ctx, item)
		if err != nil || !obs.RuntimeKnown || !obs.TurnIdle || !obs.ActiveWorkKnown || !obs.WorkIdle {
			return nil, fmt.Errorf("%w: the worker is still running, so the hold stays", ErrFactoryConflict)
		}
		ev.SettledEffectID = e.ID
		break
	}
	return ev, nil
}

// factoryApplyReleaseHold ends a hold on the item, by the mode the owner gave
// and by what the branch did since the hold was taken (design D10, D11).
//
// The branch was read before this mutation, so nothing here reaches the
// network: a branch that moved forward is adopted, a branch that was rewritten
// or is gone raises the conflict question and is never overwritten, and a branch
// that did not move (or had none when the hold was taken) removes the hold and
// leaves the item to go on from its state.
func factoryApplyReleaseHold(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, evidence *factoryCompletionEvidence, now time.Time) error {
	if i.Hold == nil {
		return fmt.Errorf("%w: the item is not held", ErrFactoryConflict)
	}
	if c.Hold == nil || strings.TrimSpace(c.Hold.HoldID) == "" {
		return fmt.Errorf("%w: release_hold needs the hold id you read", ErrFactoryConflict)
	}
	if i.Hold.ID != c.Hold.HoldID {
		return fmt.Errorf("%w: the hold changed; read the item again and release the hold that stands now", ErrFactoryConflict)
	}
	mode := c.Hold.Mode
	if mode != contract.FactoryReleaseContinue && mode != contract.FactoryReleaseFinished {
		return fmt.Errorf("%w: release_hold needs a mode: continue or finished", ErrFactoryConflict)
	}
	if mode == contract.FactoryReleaseFinished && len(i.Rounds) == 0 {
		return fmt.Errorf("%w: the item has no published round to finish; release it as continue to hand it back", ErrFactoryConflict)
	}
	if evidence == nil || evidence.HoldRelease == nil {
		return fmt.Errorf("%w: the branch could not be read, so the hold stays", ErrFactoryConflict)
	}
	ev := evidence.HoldRelease
	hold := *i.Hold
	owner := factoryActorLabel(hold.Owner)
	for n := range i.Effects {
		if i.Effects[n].ID == ev.SettledEffectID && i.Effects[n].Status == "uncertain" {
			// The worker StopStep cancelled is proved idle: the effect completes
			// as not finished, and what is on the branch is judged from here.
			i.Effects[n].Status = "completed"
			i.Effects[n].Outcome = &FactoryOutcome{EffectID: ev.SettledEffectID, Error: "stopped by the hold", Confirmed: false}
			i.History = append(i.History, FactoryEvent{At: now, Kind: "stop_observed_idle", EffectID: ev.SettledEffectID,
				Message: "the worker stopped and was proved idle; the turn is not finished, and its work is judged from the branch"})
			i.State = "checking"
		}
	}
	unchanged := strings.TrimSpace(hold.Head) == "" || (!ev.Gone && strings.TrimSpace(ev.RemoteHead) != "" && ev.RemoteHead == hold.Head)
	forward := !unchanged && !ev.Gone && ev.Proof == factoryBaseDescends
	if !unchanged && !forward && !ev.Gone && ev.Proof == factoryBaseUnknown {
		// Git could not say whether the branch moved forward: nothing is
		// changed and the hold stays until the branch can be read.
		return fmt.Errorf("%w: the branch could not be read, so the hold stays", ErrFactoryConflict)
	}
	if forward {
		commits := ev.CommitCount
		if len(i.PRs) == 0 {
			// No pull request has been opened yet, so there is no pull request
			// head to adopt: the round takes the pushed head and the item goes
			// on from its state to open its pull request.
			factoryRoundAdoptsHead(i, ev.RemoteHead)
		} else {
			observed := i.PRs[len(i.PRs)-1]
			if ev.PR != nil && factoryPRMatches(*i, *ev.PR) && ev.PR.State == "open" {
				observed = *ev.PR
			}
			observed.HeadSHA = ev.RemoteHead
			factoryAdoptForwardHead(i, observed, now)
		}
		i.History = append(i.History, FactoryEvent{At: now, Kind: "hold_head_adopted",
			Message: fmt.Sprintf("%s pushed %d commits while holding the item: adopted head %s, replacing %s",
				owner, commits, factorySeedShortSHA(ev.RemoteHead), factorySeedShortSHA(hold.Head))})
		i.Hold = nil
		factoryHoldReleaseRecorded(i, hold, owner, ev, p, now)
		if mode == contract.FactoryReleaseFinished {
			return factoryFinishHeldWork(i, owner, now)
		}
		return nil
	}
	if !unchanged {
		// The branch was rewritten or is gone: ask a person, name both heads,
		// and write nothing to the branch.
		newHead := ev.RemoteHead
		text := fmt.Sprintf("The branch was rewritten while %s held it: %s is not in %s.", owner, factorySeedShortSHA(hold.Head), factorySeedShortSHA(newHead))
		if ev.Gone || strings.TrimSpace(newHead) == "" {
			text = fmt.Sprintf("The branch was rewritten while %s held it: %s is not in a branch that is still there.", owner, factorySeedShortSHA(hold.Head))
		}
		i.Hold = nil
		factoryHoldReleaseRecorded(i, hold, owner, ev, p, now)
		factoryDecision(i, "conflict", text, now)
		return nil
	}
	i.Hold = nil
	factoryHoldReleaseRecorded(i, hold, owner, ev, p, now)
	if mode == contract.FactoryReleaseFinished {
		return factoryFinishHeldWork(i, owner, now)
	}
	return nil
}

// factoryHoldEventID names one hold event for the occurrence ledger, so two
// releases of one item are two announcements.
func factoryHoldEventID(itemID string, ev FactoryEvent) string {
	return fmt.Sprintf("%s:%s:%d", itemID, ev.Kind, ev.At.UnixNano())
}

// factoryHoldReleaseRecorded journals the release of a hold, with the owner, the
// reason and the commits the owner added for the prompt that follows.
func factoryHoldReleaseRecorded(i *FactoryItem, hold contract.FactoryItemHold, owner string, ev *factoryHoldReleaseEvidence, p *factoryPrincipal, now time.Time) {
	message := fmt.Sprintf("released the hold held by %s: %s", owner, hold.Reason)
	caller := contract.Actor{Kind: contract.ActorUnidentified}
	if p != nil && p.Actor.Kind != "" {
		caller = factoryPrincipalActor(p)
	}
	// An unnamed owner's hold let go by an unnamed caller cannot be told apart
	// from the owner's own release, so it is worded as the owner's.
	bothUnidentified := factoryHoldUnnamedPair(hold, caller)
	if p != nil && p.Actor.Kind != "" && !bothUnidentified && !factoryHoldOwnedBy(hold, caller) {
		// The release was someone else's rather than the owner's: the words
		// name them too, so the previous owner can read who let it go.
		message = fmt.Sprintf("%s released the hold held by %s: %s", factoryActorLabel(caller), owner, hold.Reason)
	}
	if len(ev.Commits) > 0 {
		message += "\n\ncommits added while held:\n```\n" + strings.Join(ev.Commits, "\n") + "\n```"
	}
	if p != nil {
		i.History = append(i.History, p.event("hold_released", message, "", now))
		return
	}
	i.History = append(i.History, FactoryEvent{At: now, Kind: "hold_released", Message: message})
}

// factoryFinishHeldWork hands the item to the factory as finished work: it goes
// to checks and a review even when the head did not move, and no implementer
// runs again to continue plan work the owner said was done (design D10).
func factoryFinishHeldWork(i *FactoryItem, owner string, now time.Time) error {
	i.Decision = nil
	i.State = "checking"
	if len(i.Rounds) > 0 {
		r := &i.Rounds[len(i.Rounds)-1]
		r.CI = nil
		r.Review = nil
		r.CarriedReviewFrom = ""
		if r.Implementation != nil && r.Implementation.Outcome == "partial" {
			// The owner says the work is finished: the hand-back has nothing
			// left to continue.
			r.Implementation.Outcome = "complete"
			r.Implementation.Remaining = nil
		}
		if !factoryCauseNamed(r.Causes, contract.FactoryRoundCauseHeldWork) {
			r.Causes = factoryCausesInOrder(append(r.Causes, contract.FactoryRoundCauseHeldWork))
		}
	}
	i.History = append(i.History, FactoryEvent{At: now, Kind: "held_work_finished",
		Message: fmt.Sprintf("%s handed the work in as finished; the item waits on its checks and a review", owner)})
	factoryChecksStarted(i, now, "the owner handed the held work in as finished; the item waits on its checks")
	return nil
}

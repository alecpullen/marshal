package bridge

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// The delivery choice: what a run does once its delivery pull request merged
// while it was going (contract.FactoryDeliveryChoice).
//
// A merge the person's own Complete and merge did not make leaves the run their
// to decide about (factoryClosureModeOf): the closure pass records the merge and
// asks what the run does next, and this command is the answer: the run ends here
// (finish), continues on a new branch off the target's head in a new pull
// request (new_pr), or hands its work over to a new draft and ends (hand_over).
// Until it is answered the item stops exactly as any other question stops it;
// once it is answered the closure pass has nothing left to ask
// (factoryClosureRecorded). A merge the person's own Complete and merge made
// raises no question at all: it finishes the run where the merge left it
// (factoryBeginClosure).

// factoryDeliveryChoices are the choices a delivery_choice makes, in the order
// a client offers them.
var factoryDeliveryChoices = []string{"finish", "new_pr", "hand_over"}

// factoryDeliveryChoiceKnown reports whether choice is one of them.
func factoryDeliveryChoiceKnown(choice string) bool {
	for _, known := range factoryDeliveryChoices {
		if known == choice {
			return true
		}
	}
	return false
}

// factoryDeliveryBranch is the branch a new_pr choice moves the work to: the
// item's own branch shape with the round it starts appended. The merged branch
// cannot be reused — create_pr looks a pull request up by the item's branch and
// refuses one that is not a draft — and the shape is what every ownership check
// reads (factoryBranchOwned).
func factoryDeliveryBranch(itemID string, round int) string {
	return "marshal/factory/" + itemID + "-r" + strconv.Itoa(round)
}

// factoryPROnBranch reports whether the item's newest pull request is the one
// on its current branch: the delivery pull request a step derives from. A merged
// pull request a continued run left behind on its old branch is not one, so the
// new branch is seeded and gets a pull request of its own exactly as a first
// run does. For an item that never changed branch this is the answer
// len(i.PRs) > 0 always gave, because the factory records no pull request as the
// item's own except the one it opened on the item's branch.
func factoryPROnBranch(i FactoryItem) bool {
	if len(i.PRs) == 0 {
		return false
	}
	return i.PRs[len(i.PRs)-1].HeadRef == i.Branch
}

// factoryDeliveryRoundAwaited reports whether the item's newest round is one a
// new_pr choice started that no implement has run in yet. The first implement
// after the fresh worker takes that round instead of opening another
// (advanceFactory, factoryNextBased). Only a new_pr item is asked: a round
// journalled before the choice existed carries no such marker.
func factoryDeliveryRoundAwaited(i FactoryItem) bool {
	if i.Delivery == nil || i.Delivery.Choice != "new_pr" || len(i.Rounds) == 0 {
		return false
	}
	return i.Rounds[len(i.Rounds)-1].ImplementEffectID == ""
}

// factoryDeliveryBaseReader reads the head of an item's target branch from the
// remote: the base a `new_pr` delivery choice's new round stands on. The
// production effects answer it the way a queued item's base is read; a
// controller whose effects cannot answer it would start a round on a base it
// did not read, so the choice is refused rather than guessed at.
type factoryDeliveryBaseReader interface {
	targetBranchHead(ctx context.Context, item FactoryItem) (string, error)
}

// The production effects must answer it, or every new_pr choice would be
// refused for want of a base.
var _ factoryDeliveryBaseReader = (*factoryEffects)(nil)

// targetBranchHead reads the item's target branch head from the remote,
// exactly as a queued item's base is read.
func (f *factoryEffects) targetBranchHead(ctx context.Context, item FactoryItem) (string, error) {
	repo, cred, err := f.repoCred(ctx, item)
	if err != nil {
		return "", err
	}
	return f.targetHead(ctx, item, repo, cred)
}

// deliveryChoiceEvidence reads the target branch's head a new_pr choice starts
// its new round on, before the journal's mutation and outside its lock, the way
// adopt_head reads a pull request's head: nothing on the network belongs inside
// that boundary. The apply refuses a choice whose base could not be read rather
// than guessing at it. The other two choices need nothing from the forge.
func (c *FactoryController) deliveryChoiceEvidence(ctx context.Context, item FactoryItem, cmd FactoryCommand) (*factoryCompletionEvidence, error) {
	if cmd.Delivery == nil || cmd.Delivery.Choice != "new_pr" {
		return nil, nil
	}
	reader, has := c.effects.(factoryDeliveryBaseReader)
	if !has {
		return nil, fmt.Errorf("%w: the target branch's head cannot be read, so the new round has no base to stand on", ErrFactoryConflict)
	}
	head, err := reader.targetBranchHead(ctx, item)
	if err != nil {
		return nil, fmt.Errorf("%w: the target branch's head could not be read: %w", ErrFactoryConflict, err)
	}
	if strings.TrimSpace(head) == "" {
		return nil, fmt.Errorf("%w: the target branch %s has no head for the new round to stand on", ErrFactoryConflict, factoryTargetBranch(item))
	}
	return &factoryCompletionEvidence{RepoID: factoryConfiguredRepoID(item), TargetHead: head}, nil
}

// factoryApplyDeliveryChoice records the person's answer to the delivery
// decision a continued run stopped on, and does what the answer says.
//
// finish ends the run where the merged pull request left it, with the closing
// steps a closure takes (factorySettleClosedRun). hand_over ends it the same
// way and starts a new draft from its work: the draft is created by the
// controller in a second journal append after this one (createHandOverDraft),
// because a journal record holds one item, and the event this append writes
// names the draft's id so a repeat of the command lands that draft and no other.
//
// new_pr moves the work to a new branch off the target's head, starts the round
// it runs in, and makes a fresh worker the next step. The retained implementer
// is parked on the merged branch and is never driven again: the spawn names no
// worker, because the only implementer the journal holds is that one and
// factoryWorker would otherwise name it for the spawn. It stays in the journal
// as a worker of an earlier round — the way the factory keeps a worker a route
// change leaves behind — and its checkout is reclaimed by the ordinary
// retirement pass once the item closes.
func factoryApplyDeliveryChoice(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, evidence *factoryCompletionEvidence, now time.Time) error {
	// The delivery choice is a run control, so a client may take it through
	// factory_act under `operate` and no other capability (factory-manager design
	// D4, decision 2).
	if p.authorized() && p.Action != factoryCapabilityOperate {
		return fmt.Errorf("%w: %s is not an action an %s client may take", ErrFactoryConflict, c.Kind, p.Action)
	}
	if i.Decision == nil || i.Decision.ID != c.DecisionID {
		return fmt.Errorf("%w: the delivery choice answers a decision this item is no longer stopped on", ErrFactoryConflict)
	}
	if i.Decision.Kind != "delivery_decision" {
		return fmt.Errorf("%w: a delivery choice answers a delivery decision, not %q", ErrFactoryConflict, i.Decision.Kind)
	}
	if c.Delivery == nil {
		return fmt.Errorf("%w: the command names no choice; choose finish, new_pr or hand_over", ErrFactoryConflict)
	}
	choice := strings.TrimSpace(c.Delivery.Choice)
	if !factoryDeliveryChoiceKnown(choice) {
		return fmt.Errorf("%w: %q is not a delivery choice; choose finish, new_pr or hand_over", ErrFactoryConflict, choice)
	}
	brief := strings.TrimSpace(c.Delivery.Brief)
	decisionID := i.Decision.ID
	record := &FactoryDeliveryRecord{Choice: choice, Brief: brief, At: now}
	i.Decision = nil
	i.Delivery = record
	if choice == "new_pr" {
		if evidence == nil || strings.TrimSpace(evidence.TargetHead) == "" {
			return fmt.Errorf("%w: the target branch's head could not be read, so the new round has no base to stand on", ErrFactoryConflict)
		}
		target := evidence.TargetHead
		previous := i.Branch
		round := len(i.Rounds) + 1
		record.Branch = factoryDeliveryBranch(i.ID, round)
		// The item's base is where its current work stands: the fresh worker's
		// checkout is cut from it (SpawnFactoryWorker falls back to it when the
		// newest round has no head), the seed requires the checkout on it and
		// creates the new branch there, and the round records it as its base.
		i.Branch = record.Branch
		i.BaseSHA = target
		var revision uint64
		if len(i.Approvals) > 0 {
			revision = i.Approvals[len(i.Approvals)-1].Revision
		}
		// The round carries no causes (design D1). It is not one the factory
		// derived from the journal: the person's own delivery choice opened it,
		// and none of the vocabulary's seven names it — it is neither the first
		// implementation nor a repair of anything, though the implement that
		// takes it (factoryDeliveryRoundAwaited) runs it as an ordinary round.
		// It therefore records nothing, which is how a round journalled before
		// causes existed reads: it spends the allowance as rounds always did.
		i.Rounds = append(i.Rounds, FactoryRound{Number: round, ApprovalRevision: revision, BaseSHA: target, StartedAt: now})
		e := factoryNextBased(i, "spawn", "implementer", 0, target, now)
		e.Worker = nil
		i.Effects[len(i.Effects)-1].Worker = nil
		message := fmt.Sprintf("the run continues on %s off %s in a new pull request, on a fresh worker; the implementer on %s is released", record.Branch, factorySeedShortSHA(target), previous)
		if brief != "" {
			message += ": " + brief
		}
		event := p.event("delivery_continued_new_pr", message, decisionID, now)
		// The event names the spawn the choice prepared: it is where the round
		// the choice started begins, which is what the prompt's brief section
		// reads (factoryDeliveryBriefSection).
		event.EffectID = e.ID
		i.History = append(i.History, event)
		return nil
	}
	factorySettleClosedRun(i, "finished before dispatch", now)
	kind, message := "delivery_finished", "the run ends here"
	if choice == "hand_over" {
		kind = "delivery_handed_over"
		message = "the run ends here and its work moves to draft " + factoryHandOverID(c.RequestID)
	}
	if brief != "" {
		message += ": " + brief
	}
	i.History = append(i.History, p.event(kind, message, decisionID, now))
	return nil
}

// factorySettleClosedRun is the closing a run takes once its delivery pull
// request is merged and nothing more will run on it: the item closes, any
// decision it held is gone, a step prepared but never sent is completed as
// preparedError says, and an effect still in flight or a worker not parked
// makes the item stopping instead, so the stop pass parks the workers and
// settles it closed. factoryBeginClosure closes an externally closed pull
// request with it, and finishes the run the person's own Complete and merge
// ended; the finish and hand_over choices close a run the person ended with it.
func factorySettleClosedRun(i *FactoryItem, preparedError string, now time.Time) {
	i.State = "closed"
	i.Decision = nil
	// A manual close ends the hold as a forge merge does: a terminal item is
	// not held, and a dependent is not left waiting for an owner of an item
	// that has ended.
	i.Hold = nil
	for n := range i.Effects {
		e := &i.Effects[n]
		if e.Status == "prepared" {
			e.Status = "completed"
			e.Outcome = &FactoryOutcome{EffectID: e.ID, Confirmed: true, Error: preparedError}
		}
		if e.Status == "dispatched" || e.Status == "uncertain" {
			i.State = "stopping"
		}
	}
	for _, w := range i.Workers {
		if !w.Parked {
			i.State = "stopping"
		}
	}
	if i.State == "stopping" {
		// Every stop says who asked for it and why (design D4): this one is the
		// factory's own, with no command behind it, so the entry's provenance
		// names actor factory and its message names the closure that made it.
		cause := preparedError
		if factoryClosedByPerson(i) {
			// The close was the person's (factory pause and close D3), so the
			// words name them and not the factory alone.
			cause = "the person closed it"
		}
		i.History = append(i.History, factoryEventByFactory("stop_requested", "the factory paused the item: "+cause, now))
	}
}

// factoryClosedByPerson reports whether the item's newest closure is a
// person's close (factory pause and close D3): the close command journals
// `closed_by_person` and settles the run, and while an effect is in flight or
// a worker is live that leaves the item stopping, for the stop pass to finish.
// A `stopped`, `pr_closed`, `closed` or `discarded` event after it means
// something else is what settles the item now, so this reads the newest one.
func factoryClosedByPerson(i *FactoryItem) bool {
	closed := false
	for n := range i.History {
		switch i.History[n].Kind {
		case "closed_by_person":
			closed = true
		case "stopped", "pr_closed", "closed", "discarded":
			closed = false
		}
	}
	return closed
}

// factoryEventByFactory is one journaled entry the factory wrote with no caller
// behind it (design D4): its provenance names actor factory and carries no
// client, session or action, and its message says what it did and why.
func factoryEventByFactory(kind, message string, now time.Time) FactoryEvent {
	return FactoryEvent{At: now, Kind: kind, Message: message,
		Provenance: &FactoryProvenance{Actor: &Actor{Kind: ActorFactory}}}
}

// factoryHandOverID is the id of the draft a hand_over choice creates, derived
// from the command's request id: the close names it in the event it writes, so
// the create that follows must land exactly that item. It has the store's own
// shape (factory_store.go create: 16 bytes of hex).
func factoryHandOverID(requestID string) string {
	return factoryDigest([]byte("delivery-hand-over\x00" + requestID))[:32]
}

// factoryHandOverRequestID is the journal identity of the create that lands a
// hand_over draft. It is distinct from the close's own, so the two appends
// replay independently and a repeat of the command creates no second draft.
func factoryHandOverRequestID(requestID string) string {
	return "delivery-hand-over:" + requestID
}

// factoryFirstLine answers the first non-empty line of text, or empty.
func factoryFirstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// factoryHandOverCandidate is the draft a hand_over choice starts from one
// item's work. The brief is its plan and, when it has a first line, its title;
// the last approval's specification and configuration are carried over, as is
// the repository the work lives in. Without a brief the draft is titled after
// the run it follows and carries a plan that says the person will fill it in
// before approving.
func factoryHandOverCandidate(item FactoryItem) FactoryCreate {
	brief := ""
	if item.Delivery != nil {
		brief = item.Delivery.Brief
	}
	title := factoryFirstLine(brief)
	if title == "" {
		title = "Follow-up to " + item.Title
	}
	plan := brief
	if plan == "" {
		plan = fmt.Sprintf("The person will fill this plan in before approving it.\n\nThis draft was handed over from %q, whose delivery pull request merged.", item.Title)
	}
	req := FactoryCreate{Title: title, Plan: plan, Spec: item.Draft.Spec, Config: item.Draft.Config}
	if n := len(item.Approvals); n > 0 {
		req.Spec = item.Approvals[n-1].Spec
		req.Config = item.Approvals[n-1].Config
	}
	// The repository the work lives in is the item's own record, which is what
	// the scheduler and the ownership checks read.
	req.Config.ProjectRoot = item.ProjectRoot
	req.Config.RepoID = item.RepoID
	// The host preference is the last approval's, not the legacy item field:
	// an approval with hostId "any" keeps letting placement choose, and an
	// empty preference normalises to "any" as a new draft does.
	req.Config.HostID = factoryItemConfig(item).HostID
	return req
}

// createHandOverDraft creates the draft a hand_over choice starts, in a second
// journal append after the close. The draft's id and the request it is created
// under are derived from the command's request id, so the event the close wrote
// names the draft before it exists, and a repeat of the command after a failure
// between the two appends lands that draft and no other. The draft is created
// through the store's own create path, so it is shaped as any create shapes one.
func (c *FactoryController) createHandOverDraft(item FactoryItem, cmd FactoryCommand, p *factoryPrincipal, now time.Time) (FactoryItem, error) {
	if c.beforeHandOverCreate != nil {
		if err := c.beforeHandOverCreate(); err != nil {
			return item, err
		}
	}
	req := factoryHandOverCandidate(item)
	requestID := factoryHandOverRequestID(cmd.RequestID)
	created, err := c.store.CreateHandOver(req, factoryHandOverID(cmd.RequestID), requestID, p, now)
	if err != nil {
		return item, err
	}
	c.noteItem(created)
	return item, nil
}

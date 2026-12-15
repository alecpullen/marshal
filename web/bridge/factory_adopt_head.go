package bridge

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// adoptHeadEvidence re-observes the item's latest pull request, so an adopt_head
// command is answered from the forge rather than from the record a person is
// trying to replace. The observation stays outside the journal's atomic
// mutation for the same reason link_pr's does: nothing on the network belongs
// inside that boundary.
func (c *FactoryController) adoptHeadEvidence(ctx context.Context, item FactoryItem) (*factoryCompletionEvidence, error) {
	if len(item.PRs) == 0 {
		return nil, fmt.Errorf("%w: the work item has no pull request whose head could be adopted", ErrFactoryConflict)
	}
	number := item.PRs[len(item.PRs)-1].Number
	repo, forge, cred, err := c.completionForge(ctx, item)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errFactoryConfig, err)
	}
	pr, err := forge.GetFactoryPR(ctx, repo, number, cred)
	if err != nil {
		return nil, factoryEvidenceError(fmt.Sprintf("#%d", number), err)
	}
	return &factoryCompletionEvidence{RepoID: factoryConfiguredRepoID(item), Link: pr}, nil
}

// factoryApplyAdoptHead records that a head the factory did not push is the
// item's own work, rebased by hand.
//
// The ownership check refuses a pull request whose head is not the one the
// journal recorded, and for a foreign push that is right: nothing tells a
// person's conflict resolution from somebody else's change. A person who
// resolved the conflict themselves can say so, and this is the only place that
// says it. Everything that identifies the pull request — its number, its node,
// the branch and the base the factory opened it on — is re-read from the forge
// and must still match, so an adoption can neither rename the pull request,
// retarget it, nor revive a closed one. Only the head moves, and only to the
// head the forge reports.
func factoryApplyAdoptHead(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, ev *factoryCompletionEvidence, now time.Time) error {
	// An adoption is a run control, so a client may take it through factory_act
	// under `operate` and no other capability (factory-manager design D4,
	// decision 2). The principal names the capability that admitted the call,
	// so anything else — an approval grant, an edit, a client asserting its own
	// authority — is refused here rather than at the journal.
	if p.authorized() && p.Action != factoryCapabilityOperate {
		return fmt.Errorf("%w: %s is not an action an %s client may take", ErrFactoryConflict, c.Kind, p.Action)
	}
	if i.Decision == nil || i.Decision.ID != c.DecisionID {
		return fmt.Errorf("%w: the adoption answers a decision this item is no longer stopped on", ErrFactoryConflict)
	}
	if i.Decision.Kind != "conflict" {
		return fmt.Errorf("%w: an adoption answers a conflict, not %q", ErrFactoryConflict, i.Decision.Kind)
	}
	reason := strings.TrimSpace(c.Reason)
	if reason == "" {
		return fmt.Errorf("%w: an adoption needs the person's reason", ErrFactoryConflict)
	}
	if ev == nil || strings.TrimSpace(ev.Link.HeadSHA) == "" {
		return fmt.Errorf("%w: the pull request's head could not be observed, so there is nothing to adopt", ErrFactoryConflict)
	}
	if len(i.PRs) == 0 {
		return fmt.Errorf("%w: the work item has no pull request whose head could be adopted", ErrFactoryConflict)
	}
	if !factoryPRMatches(*i, ev.Link) {
		return fmt.Errorf("%w: pull request #%d is not the one this item opened on %s", ErrFactoryConflict, ev.Link.Number, i.Branch)
	}
	if ev.Link.State != "open" {
		return fmt.Errorf("%w: pull request #%d is %s, so it has no head to adopt", ErrFactoryConflict, ev.Link.Number, ev.Link.State)
	}
	recorded := &i.PRs[len(i.PRs)-1]
	// A caller that named a head adopted that head and no other. The forge is
	// read outside this mutation, so the head can move between the person's
	// confirmation and the write; refusing is what keeps the confirmation
	// binding on the head it named rather than on whatever the forge says now.
	if named := strings.TrimSpace(c.Head); named != "" && named != ev.Link.HeadSHA {
		return fmt.Errorf("%w: pull request #%d now stands on head %s, not the head %s this call named",
			ErrFactoryConflict, ev.Link.Number, factorySeedShortSHA(ev.Link.HeadSHA), factorySeedShortSHA(named))
	}
	if ev.Link.HeadSHA == recorded.HeadSHA {
		return fmt.Errorf("%w: pull request #%d already stands on the head the factory recorded", ErrFactoryConflict, ev.Link.Number)
	}
	previous := recorded.HeadSHA
	i.History = append(i.History, p.event("pr_head_adopted",
		fmt.Sprintf("adopted head %s for pull request #%d, replacing %s: %s",
			factorySeedShortSHA(ev.Link.HeadSHA), ev.Link.Number, factorySeedShortSHA(previous), reason),
		i.Decision.ID, now))
	factoryHeadAdopted(i, ev.Link.HeadSHA, ev.Link.BaseSHA, now)
	return nil
}

// factoryHeadAdopted moves the item onto a head the journal adopted, whether a
// person's command or the factory's own observation made the adoption (design
// D2). The pull request's head becomes that head, and the base is recorded too
// when the forge reports one.
//
// The adopted head becomes the round's own. That is what makes the rest of the
// run follow it: the checks the item waits on are the adopted head's, a review of
// the head the adoption replaced reads as a review of an older head and runs
// again, and the ready step compares the pull request with the adopted head
// rather than with the one it replaced. Without it the ready step stopped the
// item a second time, as "PR revision changed after review": the eight stops that
// followed a head a person had just adopted in the week to 15 December.
//
// The adopted head has not been checked, so the item stands where CI and the
// review are read, and the ready step derives itself once they pass.
func factoryHeadAdopted(i *FactoryItem, head, base string, now time.Time) {
	recorded := &i.PRs[len(i.PRs)-1]
	recorded.HeadSHA = head
	if strings.TrimSpace(base) != "" {
		recorded.BaseSHA = base
	}
	if len(i.Rounds) > 0 {
		r := &i.Rounds[len(i.Rounds)-1]
		factoryRoundMovesTo(r, head)
		// A carried review belongs to a restack or update that replayed the
		// reviewed patches onto a new base. An adopted head was pushed outside
		// the factory and its patches are not the ones that review read, so the
		// exemption goes with the head it was carried to: the adopted head needs
		// a review of its own (design D2).
		r.CarriedReviewFrom = ""
	}
	i.Decision = nil
	// The head the item now waits on was pushed outside the factory, so no
	// publish completion dates this wait either: the adoption does.
	factoryChecksStarted(i, now, "the adopted head waits on its checks")
}

// factoryAdoptForwardHead records the head a push moved the item's delivery pull
// request onto, as the factory's own adoption of it (design D2). A head that
// descends from the head the journal recorded is a push on the top of the
// factory's own work, so the factory takes it rather than stopping a person for
// it, and the adopted head's checks and a review of it follow exactly as a
// person's adoption's do.
//
// Nothing else about the pull request has moved: its identity, its branch, its
// base and the remote branch's head are the ones the journal recorded, because
// that is what factoryPRHeadAdvanced proved before this was called. A head that
// does not descend from the recorded one — a force-push or a reset — never reaches
// this function: it stays the person's to adopt.
func factoryAdoptForwardHead(i *FactoryItem, observed FactoryPR, now time.Time) {
	previous := i.PRs[len(i.PRs)-1].HeadSHA
	i.History = append(i.History, FactoryEvent{At: now, Kind: "pr_head_adopted",
		Message: fmt.Sprintf("the factory adopted head %s for pull request #%d, replacing %s: it descends from the head the factory recorded, so it is the item's own work",
			factorySeedShortSHA(observed.HeadSHA), observed.Number, factorySeedShortSHA(previous))})
	factoryHeadAdopted(i, observed.HeadSHA, observed.BaseSHA, now)
}

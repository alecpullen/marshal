package bridge

import (
	"strings"
	"testing"
	"time"
)

// adoptableItem is an item stopped on the ownership conflict: a stacked pull
// request whose recorded head is the one the factory pushed.
func adoptableItem(t *testing.T) (FactoryItem, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	i := FactoryItem{
		ID:      "item-1",
		Title:   "Factory legibility 4",
		State:   "needs_input",
		Version: 12,
		Branch:  "marshal/factory/item-1",
		Approvals: []FactoryApproval{{
			Revision:   1,
			Plan:       "plan",
			Spec:       "spec",
			ApprovedAt: now,
		}},
		PRs: []FactoryPR{{
			Number:  276,
			NodeID:  "PR_node_276",
			HeadRef: "marshal/factory/item-1",
			BaseRef: "main",
			HeadSHA: "recorded-head",
			State:   "open",
		}},
		Stack:     &FactoryStack{BaseBranch: "main", Kind: "target", State: "stacked"},
		CreatedAt: now,
		UpdatedAt: now,
	}
	factoryDecision(&i, "conflict", "PR identity, branch, base, or remote head changed outside factory ownership", now)
	return i, now
}

// observedPR is what the forge reports for the item's pull request.
func observedPR(head string) *factoryCompletionEvidence {
	return &factoryCompletionEvidence{Link: FactoryPR{
		Number:  276,
		NodeID:  "PR_node_276",
		HeadRef: "marshal/factory/item-1",
		BaseRef: "main",
		HeadSHA: head,
		State:   "open",
	}}
}

func adoptCommand(decisionID, reason string) FactoryCommand {
	return FactoryCommand{RequestID: "a1", Kind: "adopt_head", DecisionID: decisionID, Reason: reason}
}

// A head the person rebased by hand is the item's own work once they say so:
// the record moves to the head the forge reports and the conflict clears.
func TestAdoptingAHandRebasedHeadClearsTheOwnershipConflict(t *testing.T) {
	i, now := adoptableItem(t)
	cmd := adoptCommand(i.Decision.ID, "rebased onto main by hand")
	if err := factoryApplyAdoptHead(&i, cmd, nil, observedPR("rebased-head"), now); err != nil {
		t.Fatalf("the adoption was refused: %v", err)
	}
	if got := i.PRs[len(i.PRs)-1].HeadSHA; got != "rebased-head" {
		t.Fatalf("recorded head %q, want the adopted head", got)
	}
	if i.Decision != nil {
		t.Fatalf("decision kept: %+v", i.Decision)
	}
	if i.State != "checking" {
		t.Fatalf("state %q, want checking so the adopted head is read afresh", i.State)
	}
	adopted := -1
	for n, ev := range i.History {
		if ev.Kind == "pr_head_adopted" {
			adopted = n
		}
	}
	if adopted < 0 {
		t.Fatalf("history %+v, want the adoption journalled", i.History)
	}
	if msg := i.History[adopted].Message; !strings.Contains(msg, "rebased onto main by hand") {
		t.Fatalf("the entry does not carry the person's reason: %q", msg)
	}
	// The adopted head begins a wait on checks no publish dates, so the adoption
	// records when that wait began (floor attention spec D7).
	if !factoryHistoryHas(i, factoryEventChecksStarted) {
		t.Fatalf("history %+v, want the checks wait the adoption began", i.History)
	}
}

// An adoption may not become a way to point the item at a different pull
// request: the identity the factory opened is the only one it adopts for.
func TestAnAdoptionRefusesAnotherPullRequest(t *testing.T) {
	i, now := adoptableItem(t)
	cmd := adoptCommand(i.Decision.ID, "rebased by hand")
	ev := observedPR("rebased-head")
	ev.Link.NodeID = "PR_somebody_else"
	err := factoryApplyAdoptHead(&i, cmd, nil, ev, now)
	if err == nil || !strings.Contains(err.Error(), "not the one this item opened") {
		t.Fatalf("err = %v, want the identity refusal", err)
	}
	if i.PRs[0].HeadSHA != "recorded-head" {
		t.Fatalf("a refused adoption moved the head to %q", i.PRs[0].HeadSHA)
	}
}

// A pull request that closed has no head to adopt: the closure is the answer.
func TestAnAdoptionRefusesAClosedPullRequest(t *testing.T) {
	i, now := adoptableItem(t)
	cmd := adoptCommand(i.Decision.ID, "rebased by hand")
	ev := observedPR("rebased-head")
	ev.Link.State = "closed"
	err := factoryApplyAdoptHead(&i, cmd, nil, ev, now)
	if err == nil || !strings.Contains(err.Error(), "no head to adopt") {
		t.Fatalf("err = %v, want the closed refusal", err)
	}
}

// Adopting the head the record already holds says nothing new.
func TestAnAdoptionRefusesTheHeadTheFactoryRecorded(t *testing.T) {
	i, now := adoptableItem(t)
	cmd := adoptCommand(i.Decision.ID, "rebased by hand")
	err := factoryApplyAdoptHead(&i, cmd, nil, observedPR("recorded-head"), now)
	if err == nil || !strings.Contains(err.Error(), "already stands on the head") {
		t.Fatalf("err = %v, want the refusal naming the recorded head", err)
	}
}

// The reason is the person's own words: without one there is no vouching.
func TestAnAdoptionNeedsThePersonsReason(t *testing.T) {
	i, now := adoptableItem(t)
	cmd := adoptCommand(i.Decision.ID, "   ")
	err := factoryApplyAdoptHead(&i, cmd, nil, observedPR("rebased-head"), now)
	if err == nil || !strings.Contains(err.Error(), "needs the person's reason") {
		t.Fatalf("err = %v, want the reason refusal", err)
	}
}

// An adoption is a run control: a client may take it through factory_act under
// operate, and no other capability stands in for that (factory-manager design
// D4, decision 2). The Studio's own surface passes no principal at all.
func TestAnAdoptionNeedsTheOperateCapability(t *testing.T) {
	i, now := adoptableItem(t)
	cmd := adoptCommand(i.Decision.ID, "rebased by hand")
	// A principal acting under any other capability is refused.
	other := &factoryPrincipal{ClientID: "mcp-client", Action: factoryCapabilityApproveAndQueue}
	err := factoryApplyAdoptHead(&i, cmd, other, observedPR("rebased-head"), now)
	if err == nil || !strings.Contains(err.Error(), "is not an action an") {
		t.Fatalf("err = %v, want the capability refusal", err)
	}
	if got := i.PRs[len(i.PRs)-1].HeadSHA; got != "recorded-head" {
		t.Fatalf("a refused adoption moved the head to %q", got)
	}
	// The run controls' own capability is what admits it.
	operating := &factoryPrincipal{ClientID: "mcp-client", Action: factoryCapabilityOperate}
	if err := factoryApplyAdoptHead(&i, cmd, operating, observedPR("rebased-head"), now); err != nil {
		t.Fatalf("an operate principal was refused an adoption: %v", err)
	}
	if got := i.PRs[len(i.PRs)-1].HeadSHA; got != "rebased-head" {
		t.Fatalf("recorded head %q, want the adopted head", got)
	}
}

// A caller that names the head it is adopting gets that head or a refusal: the
// forge is read outside the mutation, so the head can move between the person's
// confirmation and the write (factory-manager design D5).
func TestAnAdoptionBindsTheHeadItNames(t *testing.T) {
	i, now := adoptableItem(t)
	cmd := adoptCommand(i.Decision.ID, "rebased by hand")
	cmd.Head = "the-head-the-person-saw"
	err := factoryApplyAdoptHead(&i, cmd, nil, observedPR("a-different-head"), now)
	if err == nil || !strings.Contains(err.Error(), "not the head") {
		t.Fatalf("err = %v, want the refusal naming the head that moved", err)
	}
	if got := i.PRs[len(i.PRs)-1].HeadSHA; got != "recorded-head" {
		t.Fatalf("a refused adoption moved the head to %q", got)
	}
	// The head the person confirmed is the one it adopts.
	if err := factoryApplyAdoptHead(&i, cmd, nil, observedPR("the-head-the-person-saw"), now); err != nil {
		t.Fatalf("the named head was refused: %v", err)
	}
	if got := i.PRs[len(i.PRs)-1].HeadSHA; got != "the-head-the-person-saw" {
		t.Fatalf("recorded head %q, want the head the call named", got)
	}
}

// A decision that is not the ownership conflict is not what an adoption
// answers, however much the head moved.
func TestAnAdoptionRefusesAnotherDecision(t *testing.T) {
	i, now := adoptableItem(t)
	factoryDecision(&i, "recovery", "implement outcome or worker ownership unconfirmed", now)
	cmd := adoptCommand(i.Decision.ID, "rebased by hand")
	err := factoryApplyAdoptHead(&i, cmd, nil, observedPR("rebased-head"), now)
	if err == nil || !strings.Contains(err.Error(), "answers a conflict") {
		t.Fatalf("err = %v, want the decision-kind refusal", err)
	}
}

// The decision an adoption names must still be the one the item is stopped on.
func TestAnAdoptionRefusesAStaleDecision(t *testing.T) {
	i, now := adoptableItem(t)
	cmd := adoptCommand("decision-somebody-else-answered", "rebased by hand")
	err := factoryApplyAdoptHead(&i, cmd, nil, observedPR("rebased-head"), now)
	if err == nil || !strings.Contains(err.Error(), "no longer stopped on") {
		t.Fatalf("err = %v, want the stale-decision refusal", err)
	}
}

// An unobserved head is not evidence of anything.
func TestAnAdoptionRefusesWithoutAnObservedHead(t *testing.T) {
	i, now := adoptableItem(t)
	cmd := adoptCommand(i.Decision.ID, "rebased by hand")
	err := factoryApplyAdoptHead(&i, cmd, nil, nil, now)
	if err == nil || !strings.Contains(err.Error(), "could not be observed") {
		t.Fatalf("err = %v, want the observation refusal", err)
	}
}

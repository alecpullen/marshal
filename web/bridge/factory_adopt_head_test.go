package bridge

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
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

// adoptedRoundItem is item 564511's shape: the delivery pull request is a draft
// on the head the journal recorded, the round stands on the same commit (which
// the factory never pushed, so the forge reports another), and the item is
// stopped on the ownership conflict.
func adoptedRoundItem(t *testing.T) (FactoryItem, time.Time) {
	t.Helper()
	i, published := parkedDeliveryItem(60)
	now := published.Add(time.Hour)
	i.State = "needs_input"
	i.Rounds[0].Acceptance = &contract.FactoryAcceptance{HeadSHA: "head"}
	i.Rounds[0].CI = &FactoryCI{HeadSHA: "head", Complete: true}
	factoryDecision(&i, "conflict", "PR identity, branch, base, or remote head changed outside factory ownership", now)
	return i, now
}

func adoptedRoundEvidence(i FactoryItem, head string) *factoryCompletionEvidence {
	pr := i.PRs[len(i.PRs)-1]
	pr.HeadSHA = head
	return &factoryCompletionEvidence{Link: pr}
}

// The adopted head is the item's candidate: the round the checks, the reviewer
// and the ready step read stands on it too, not on the commit the factory
// recorded and never pushed, and the adoption opens no round of its own.
func TestAdoptingAHeadMovesTheLatestRoundOntoIt(t *testing.T) {
	i, now := adoptedRoundItem(t)
	rounds, repairs := len(i.Rounds), factoryRepairRounds(i)
	causes := append([]string(nil), i.Rounds[0].Causes...)
	cmd := adoptCommand(i.Decision.ID, "replayed onto the seed commit by hand")
	if err := factoryApplyAdoptHead(&i, cmd, nil, adoptedRoundEvidence(i, "adopted-head"), now); err != nil {
		t.Fatalf("the adoption was refused: %v", err)
	}
	r := i.Rounds[len(i.Rounds)-1]
	if r.HeadSHA != "adopted-head" || i.PRs[0].HeadSHA != "adopted-head" {
		t.Fatalf("round head %q, pull request head %q, want both on the adopted head", r.HeadSHA, i.PRs[0].HeadSHA)
	}
	if r.TreeSHA != "" || r.CI != nil || r.Acceptance != nil {
		t.Fatalf("round kept evidence of the head it left: tree=%q ci=%+v acceptance=%+v", r.TreeSHA, r.CI, r.Acceptance)
	}
	if len(i.Rounds) != rounds || len(r.Causes) != len(causes) {
		t.Fatalf("the adoption opened or re-caused a round: %d rounds, causes %v", len(i.Rounds), r.Causes)
	}
	if got := factoryRepairRounds(i); got != repairs {
		t.Fatalf("the adoption spent allowance: %d repair rounds, was %d", got, repairs)
	}
}

// The live failure: after the adoption the checks pass on the adopted head and
// the factory must go on to review that head. With the round left on the old
// head the checks matched nothing and the item waited forever.
func TestAfterAdoptionTheReviewerIsDerivedOnTheAdoptedHead(t *testing.T) {
	i, now := adoptedRoundItem(t)
	cmd := adoptCommand(i.Decision.ID, "replayed by hand")
	if err := factoryApplyAdoptHead(&i, cmd, nil, adoptedRoundEvidence(i, "adopted-head"), now); err != nil {
		t.Fatal(err)
	}
	obs := readyConflictObservation(i, "clean", "target")
	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v (decision %+v, state %s) err=%v, want the reviewer's spawn", e, got.Decision, got.State, err)
	}
	if got.Rounds[len(got.Rounds)-1].HeadSHA != "adopted-head" {
		t.Fatalf("round head %q, want the adopted head", got.Rounds[len(got.Rounds)-1].HeadSHA)
	}
}

// An item adopted before the adoption moved the round is mended by the next
// pass: the round follows the head the adoption named, once, with a record.
func TestAnItemAdoptedBeforeTheFixHasItsRoundRealigned(t *testing.T) {
	i, now := adoptedRoundItem(t)
	cmd := adoptCommand(i.Decision.ID, "replayed by hand")
	if err := factoryApplyAdoptHead(&i, cmd, nil, adoptedRoundEvidence(i, "adopted-head"), now); err != nil {
		t.Fatal(err)
	}
	// Put the round back where the old code left it.
	i.Rounds[0].HeadSHA = "head"
	obs := readyConflictObservation(i, "clean", "target")
	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v (decision %+v, state %s) err=%v, want the reviewer's spawn", e, got.Decision, got.State, err)
	}
	if got.Rounds[0].HeadSHA != "adopted-head" || !factoryHistoryHas(got, "round_head_realigned") {
		t.Fatalf("round head %q, history %+v, want the round realigned and said so", got.Rounds[0].HeadSHA, got.History)
	}
	// A round that merely disagrees with the pull request, with no adoption
	// naming that head, is somebody else's problem and is left alone.
	j, _ := adoptedRoundItem(t)
	j.Decision = nil
	j.State = "checking"
	j.PRs[0].HeadSHA = "other-head"
	if factoryRealignAdoptedRound(&j, now) || j.Rounds[0].HeadSHA != "head" {
		t.Fatalf("a round was realigned with no adoption behind it: %+v", j.Rounds[0])
	}
}

// The reviewer of an adopted item starts on the adopted head, the commit the
// item's branch carries, and not on the round's old head, which the branch
// never had (item 564511: the work was replayed onto the seed commit and
// pushed as another commit, which was then adopted).
func TestAfterAdoptionAReviewerSpawnsOnTheAdoptedHead(t *testing.T) {
	bare := newBareRepoFixture(t)
	base := gitText(t, bare, "rev-parse", "main")
	work := filepath.Join(t.TempDir(), "work")
	gitText(t, "", "clone", bare, work)
	gitText(t, work, "config", "user.email", "test@example.com")
	gitText(t, work, "config", "user.name", "Test")
	gitText(t, work, "checkout", "-b", "marshal/factory/item-1")
	if err := os.WriteFile(filepath.Join(work, "adopted.txt"), []byte("adopted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, work, "add", "adopted.txt")
	gitText(t, work, "commit", "-m", "adopted work")
	adopted := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "push", "origin", "marshal/factory/item-1")
	unpushed := strings.Repeat("7", 40)

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	item := FactoryItem{
		ID: "item-1", RepoID: "repo-1", BaseSHA: base, Branch: "marshal/factory/item-1", State: "needs_input", Version: 3,
		Approvals: []FactoryApproval{{Revision: 1, Plan: "plan", Spec: "spec", PlanHash: FactoryPlanHash("plan", "spec"), Config: FactoryConfig{
			RepoID: "repo-1", ProjectRoot: t.TempDir(), TargetBranch: "main", Native: true, NoRequiredCIAcknowledged: true, MaxRounds: 5,
		}}},
		PRs:    []FactoryPR{{Number: 9, NodeID: "node", HeadRef: "marshal/factory/item-1", BaseRef: "main", State: "open", Draft: true, HeadSHA: unpushed, BaseSHA: base}},
		Rounds: []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: base, HeadSHA: unpushed}},
	}
	factoryDecision(&item, "conflict", "PR identity, branch, base, or remote head changed outside factory ownership", now)
	ev := adoptedRoundEvidence(item, adopted)
	if err := factoryApplyAdoptHead(&item, adoptCommand(item.Decision.ID, "replayed onto the seed commit"), nil, ev, now); err != nil {
		t.Fatal(err)
	}

	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	if err := ws.PutRepo(Repo{ID: "repo-1", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: &captureTransport{}}, nil }
	t.Cleanup(f.Close)
	worker, err := f.SpawnFactoryWorker(context.Background(), item, "reviewer", "spawn-1")
	if err != nil {
		t.Fatalf("the reviewer of an adopted item did not start: %v", err)
	}
	a, ok := ws.Agent(worker.AgentID)
	if !ok || a.TargetBranch != adopted {
		t.Fatalf("reviewer agent %+v, want it started on the adopted head %s", a, adopted)
	}
}

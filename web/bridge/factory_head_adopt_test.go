package bridge

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// forwardHead is what the factory reads of a delivery PR whose branch had a
// commit pushed on top of the head the journal recorded: the forge reports the
// new head, the remote branch stands on it, and the bridge's git proved it
// descends from the recorded head.
func forwardHead(d *repairDriver, head string) FactoryObservation {
	d.pushed = head
	obs := d.observe("clean", "base", "")
	obs.CI = passedCI(head)
	obs.HeadAdvance = &FactoryBaseAdvance{From: d.i.PRs[len(d.i.PRs)-1].HeadSHA, To: head}
	return obs
}

// TestFactoryForwardPushedHeadIsAdopted is the ownership conflict that needed no
// judgement (design D2): a head that descends from the head the factory recorded
// is a push on top of the item's own work, so the factory adopts it as a person's
// adopt_head would, rather than stopping for a person. The adopted head's checks
// and a review of it follow.
func TestFactoryForwardPushedHeadIsAdopted(t *testing.T) {
	d := newRepairDriver(t)
	recorded := d.i.PRs[len(d.i.PRs)-1].HeadSHA
	obs := forwardHead(d, "forward-head")

	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("a head that moved forward raised %+v", got.Decision)
	}
	if head := got.PRs[len(got.PRs)-1].HeadSHA; head != "forward-head" {
		t.Fatalf("recorded head %q, want the adopted head", head)
	}
	// The adopted head is the round's own, which is what the checks and the review
	// the item waits on are read against (design D2): the round stands where the
	// pull request does, not on the head the adoption replaced.
	if head := got.Rounds[len(got.Rounds)-1].HeadSHA; head != "forward-head" {
		t.Fatalf("round head %q, want the adopted head", head)
	}
	adopted := -1
	for n, ev := range got.History {
		if ev.Kind == "pr_head_adopted" {
			adopted = n
		}
	}
	if adopted < 0 {
		t.Fatalf("history %+v, want the adoption journalled", got.History)
	}
	ev := got.History[adopted]
	if !strings.Contains(ev.Message, "the factory adopted") {
		t.Fatalf("the entry does not attribute the adoption to the factory: %q", ev.Message)
	}
	if !strings.Contains(ev.Message, factorySeedShortSHA(recorded)) || !strings.Contains(ev.Message, factorySeedShortSHA("forward-head")) {
		t.Fatalf("the entry does not name both heads: %q", ev.Message)
	}
	if ev.Provenance != nil {
		t.Fatalf("a factory adoption carries a client's provenance: %+v", ev.Provenance)
	}
	if !factoryHistoryHas(got, factoryEventChecksStarted) {
		t.Fatalf("history %+v, want the checks wait the adoption began", got.History)
	}
	// Checks start, then a review of the new head: the round's review is of the head
	// the adoption replaced, so the reviewer is asked for the adopted head rather
	// than the item being marked ready on the old one.
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("the item did not carry on into a review: effect=%+v state=%s", e, got.State)
	}
	if e.ExpectedHead != "forward-head" {
		t.Fatalf("the reviewer is started on %q, want the adopted head", e.ExpectedHead)
	}
}

// TestFactoryRewrittenHeadStillStopsForAPerson is the other half of D2: a head
// that does not descend from the recorded one — a force-push or a reset — is not
// the factory's to adopt, and the ownership conflict stands.
func TestFactoryRewrittenHeadStillStopsForAPerson(t *testing.T) {
	d := newRepairDriver(t)
	obs := forwardHead(d, "rewritten-head")
	// The bridge's git proved nothing about this head: it does not descend from the
	// recorded one.
	obs.HeadAdvance = nil

	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil || e != nil {
		t.Fatalf("a rewritten head derived %+v, err=%v", e, err)
	}
	if got.Decision == nil || got.Decision.Kind != "conflict" {
		t.Fatalf("decision = %+v, want the ownership conflict", got.Decision)
	}
	if !strings.Contains(got.Decision.Reason, "changed outside factory ownership") {
		t.Fatalf("the decision does not say what changed: %q", got.Decision.Reason)
	}
	if got.PRs[len(got.PRs)-1].HeadSHA != "head" {
		t.Fatalf("a refused adoption moved the head to %q", got.PRs[len(got.PRs)-1].HeadSHA)
	}
	if factoryHistoryHas(got, "pr_head_adopted") {
		t.Fatalf("history %+v, want no adoption", got.History)
	}
}

// TestFactoryHeadAdvanceCandidateAsksOnlyAboutAForwardMove proves the rule that
// decides when the ancestry question is worth asking: the same pull request on
// the same branch and base, still open, standing on the head the remote has, and
// on a head other than the recorded one. Anything else is somebody else's change,
// which the ownership check stops for.
func TestFactoryHeadAdvanceCandidateAsksOnlyAboutAForwardMove(t *testing.T) {
	d := newRepairDriver(t)
	recorded := d.i.PRs[len(d.i.PRs)-1].HeadSHA
	pr := d.i.PRs[len(d.i.PRs)-1]
	pr.HeadSHA = "forward-head"
	if from, ok := factoryHeadAdvanceCandidate(d.i, pr, "forward-head"); !ok || from != recorded {
		t.Fatalf("a forward head is not a candidate: from=%q ok=%v", from, ok)
	}
	for name, mutate := range map[string]func(*FactoryPR, *string){
		"the remote has another head": func(p *FactoryPR, remote *string) { *remote = "somebody-elses-head" },
		"the recorded head":           func(p *FactoryPR, remote *string) { *remote = recorded; p.HeadSHA = recorded },
		"a closed pull request":       func(p *FactoryPR, remote *string) { p.State = "closed" },
		"another base":                func(p *FactoryPR, remote *string) { p.BaseRef = "some-other-branch" },
		"another branch":              func(p *FactoryPR, remote *string) { p.HeadRef = "some-other-branch" },
		"another pull request id":     func(p *FactoryPR, remote *string) { p.NodeID = "PR_somebody_else" },
	} {
		p, remote := pr, "forward-head"
		mutate(&p, &remote)
		if _, ok := factoryHeadAdvanceCandidate(d.i, p, remote); ok {
			t.Fatalf("%s: offered as a forward head", name)
		}
	}
}

// TestFactoryGitHeadDescentSeparatesDisprovedFromUnknown is what keeps a head the
// bridge could not fetch from being read as a rewritten one: git answers
// "diverged" only when it had both commits and the older one is not an ancestor.
// A commit the mirror does not have, or a mirror that could not be refreshed,
// proves nothing — and no proof is the person's, so the item stops as it did
// before this change rather than being adopted on a maybe (design D2).
func TestFactoryGitHeadDescentSeparatesDisprovedFromUnknown(t *testing.T) {
	bare := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "work")
	gitText(t, "", "clone", bare, work)
	gitText(t, work, "config", "user.email", "fixture@example.com")
	gitText(t, work, "config", "user.name", "Fixture")
	old := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "commit", "--allow-empty", "-m", "the item's work")
	gitText(t, work, "push", "origin", "HEAD:refs/heads/marshal/factory/item")
	recorded := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "commit", "--allow-empty", "-m", "a push on top of it")
	gitText(t, work, "push", "origin", "HEAD:refs/heads/marshal/factory/item")
	forward := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "checkout", "--orphan", "other")
	gitText(t, work, "commit", "--allow-empty", "-m", "a rewritten line")
	gitText(t, work, "push", "origin", "HEAD:refs/heads/other")
	rewritten := gitText(t, work, "rev-parse", "HEAD")
	_ = old

	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if err := ws.PutRepo(Repo{ID: "repo", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	fleet := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(func() { fleet.Close() })
	g := newFactoryGit(fleet)
	item := FactoryItem{ID: "item", RepoID: "repo", Branch: "marshal/factory/item"}
	ctx := context.Background()

	for name, tc := range map[string]struct {
		old, new string
		want     factoryBaseProof
	}{
		"a push on top":            {recorded, forward, factoryBaseDescends},
		"a rewritten head":         {recorded, rewritten, factoryBaseDiverged},
		"the same head":            {recorded, recorded, factoryBaseDiverged},
		"a head nobody has":        {recorded, "0123456789abcdef0123456789abcdef01234567", factoryBaseUnknown},
		"an older head nobody has": {"0123456789abcdef0123456789abcdef01234567", forward, factoryBaseUnknown},
	} {
		if got := g.HeadDescent(ctx, item, tc.old, tc.new); got != tc.want {
			t.Fatalf("%s: proof = %d, want %d", name, got, tc.want)
		}
	}
	// The remote goes away: the mirror cannot be refreshed, which proves nothing.
	if err := os.RemoveAll(bare); err != nil {
		t.Fatal(err)
	}
	if got := g.HeadDescent(ctx, item, recorded, forward); got != factoryBaseUnknown {
		t.Fatalf("a mirror that could not be refreshed: proof = %d, want unknown", got)
	}
}

// TestFactoryObserveAncestryGatesAskOnlyWhereTheAnswerCanBeUsed pins the three
// gates around the Observe-side ancestry questions: the mirror refresh is paid
// only where its answer can be used (the bridge has git, the item is stopped on
// nothing, no step is in flight, the pull request is a candidate), and only a
// proof is answered — a head that does not descend from the recorded one, and
// one git could not settle, leave the observation with no advance, which is what
// keeps D2's "a rewritten head is the person's" true end to end.
func TestFactoryObserveAncestryGatesAskOnlyWhereTheAnswerCanBeUsed(t *testing.T) {
	bare := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "work")
	gitText(t, "", "clone", bare, work)
	gitText(t, work, "config", "user.email", "fixture@example.com")
	gitText(t, work, "config", "user.name", "Fixture")
	baseOld := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "commit", "--allow-empty", "-m", "main moves")
	gitText(t, work, "push", "origin", "HEAD:main")
	baseNew := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "commit", "--allow-empty", "-m", "the item's work")
	gitText(t, work, "push", "origin", "HEAD:refs/heads/marshal/factory/item")
	recorded := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "commit", "--allow-empty", "-m", "a push on top of it")
	gitText(t, work, "push", "origin", "HEAD:refs/heads/marshal/factory/item")
	forward := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "checkout", "--orphan", "rewritten")
	gitText(t, work, "commit", "--allow-empty", "-m", "a rewritten head")
	gitText(t, work, "push", "origin", "HEAD:refs/heads/rewritten")
	rewritten := gitText(t, work, "rev-parse", "HEAD")
	unknown := "0123456789abcdef0123456789abcdef01234567"

	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if err := ws.PutRepo(Repo{ID: "repo", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	fleet := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(func() { fleet.Close() })
	f := &factoryEffects{fleet: fleet, git: newFactoryGit(fleet)}
	ctx := context.Background()

	item := FactoryItem{
		ID: "item", RepoID: "repo", Branch: "marshal/factory/item",
		Approvals: []FactoryApproval{{Revision: 1, Config: FactoryConfig{TargetBranch: "main"}}},
		PRs:       []FactoryPR{{Number: 1, NodeID: "node", HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", HeadSHA: recorded, BaseSHA: baseOld}},
	}
	// The candidate for a forward head: the same pull request on its branch and
	// base, open, and the remote branch standing on the observed head.
	headPR := item.PRs[0]
	headPR.HeadSHA = forward
	if got := f.headAdvance(ctx, item, headPR, forward); got == nil || got.From != recorded || got.To != forward {
		t.Fatalf("a proven forward head derived %+v, want %s -> %s", got, recorded, forward)
	}
	// The gates: no git, a decision held, and a step in flight each leave the
	// question unasked, even with the proof available.
	if got := (&factoryEffects{}).headAdvance(ctx, item, headPR, forward); got != nil {
		t.Fatalf("a bridge with no git answered %+v", got)
	}
	held := item
	held.Decision = &FactoryDecision{ID: "d1", Kind: "conflict", Reason: "ownership"}
	if got := f.headAdvance(ctx, held, headPR, forward); got != nil {
		t.Fatalf("a stopped item answered %+v", got)
	}
	inflight := item
	inflight.Effects = []FactoryEffect{{ID: "e1", Kind: "implement", Status: "dispatched"}}
	if got := f.headAdvance(ctx, inflight, headPR, forward); got != nil {
		t.Fatalf("an item with a step in flight answered %+v", got)
	}
	// A completed step is the state the question belongs to.
	done := item
	done.Effects = []FactoryEffect{{ID: "e1", Kind: "implement", Status: "completed"}}
	if got := f.headAdvance(ctx, done, headPR, forward); got == nil || got.To != forward {
		t.Fatalf("an item with no step in flight derived %+v, want the proof", got)
	}
	// Only a proof is answered: a head that does not descend, one git could not
	// settle, and a remote that does not stand on the observed head all leave
	// the observation with no advance, so the item stops for the person as D2
	// says.
	for name, tc := range map[string]struct {
		pr     FactoryPR
		remote string
	}{
		"a rewritten head":         {pr: FactoryPR{Number: 1, NodeID: "node", HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", HeadSHA: rewritten, BaseSHA: baseOld}, remote: rewritten},
		"a head nobody has":        {pr: FactoryPR{Number: 1, NodeID: "node", HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", HeadSHA: unknown, BaseSHA: baseOld}, remote: unknown},
		"a remote on another head": {pr: headPR, remote: recorded},
	} {
		if got := f.headAdvance(ctx, item, tc.pr, tc.remote); got != nil {
			t.Fatalf("%s: answered %+v, want no advance", name, got)
		}
	}

	// The same gates for the base's question: a base the target moved forward
	// is recorded, one git could not settle is reported unproven (not a stop),
	// and one that does not descend is neither.
	basePR := item.PRs[0]
	basePR.BaseSHA = baseNew
	adv, unproven := f.baseAdvance(ctx, item, basePR, recorded)
	if adv == nil || adv.From != baseOld || adv.To != baseNew || unproven {
		t.Fatalf("a base the target advanced to derived %+v unproven=%v", adv, unproven)
	}
	if adv, unproven := (&factoryEffects{}).baseAdvance(ctx, item, basePR, recorded); adv != nil || unproven {
		t.Fatalf("a bridge with no git answered %+v unproven=%v", adv, unproven)
	}
	if adv, unproven := f.baseAdvance(ctx, held, basePR, recorded); adv != nil || unproven {
		t.Fatalf("a stopped item answered %+v unproven=%v", adv, unproven)
	}
	if adv, unproven := f.baseAdvance(ctx, inflight, basePR, recorded); adv != nil || unproven {
		t.Fatalf("an item with a step in flight answered %+v unproven=%v", adv, unproven)
	}
	unknownBase := item.PRs[0]
	unknownBase.BaseSHA = unknown
	if adv, unproven := f.baseAdvance(ctx, item, unknownBase, recorded); adv != nil || !unproven {
		t.Fatalf("a base nobody has answered %+v unproven=%v, want waiting", adv, unproven)
	}
	rewrittenBase := item.PRs[0]
	rewrittenBase.BaseSHA = rewritten
	if adv, unproven := f.baseAdvance(ctx, item, rewrittenBase, recorded); adv != nil || unproven {
		t.Fatalf("a rewritten base answered %+v unproven=%v, want neither", adv, unproven)
	}
}

// TestAdoptedHeadReviewSpawnsFreshReviewer: a forward head adoption moves the
// round onto a head the existing reviewer's checkout does not stand on. Its
// spawn effect recorded the pre-adoption head, so the head the round now stands
// on is reviewed by a fresh reviewer spawned at it rather than by a review or
// resume of the reviewer that read the replaced head (D9, R20).
func TestAdoptedHeadReviewSpawnsFreshReviewer(t *testing.T) {
	d := adoptReadyDriver(t)
	d.i.Workers = append(d.i.Workers, FactoryWorker{AgentID: "reviewer-agent", SessionID: "reviewer-session", Role: "reviewer", SpawnEffectID: "spawn-reviewer", Parked: true})
	d.i.Effects = append(d.i.Effects, FactoryEffect{ID: "spawn-reviewer", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", ExpectedHead: "head", CreatedAt: d.now})

	obs := forwardHead(d, "forward-head")
	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("adopting a forward head over a parked reviewer raised %+v", got.Decision)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" || e.ExpectedHead != "forward-head" {
		t.Fatalf("the adopted head derived %+v, want a fresh reviewer spawned at the adopted head", e)
	}
}

// TestReviewOfAHeadTheReviewerStandsOnResumes: the same-head control. A parked
// reviewer whose spawn effect recorded the round's own head is still the one
// that reviews it, resumed through the join rather than a fresh spawn (D9).
func TestReviewOfAHeadTheReviewerStandsOnResumes(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	// Only the spawn head and the round head have to agree for the control:
	// both are newhead. The round's report describes the older head it left
	// before the reviewer was spawned at newhead and parked, which is what
	// makes the derivation resume that same reviewer for the new head.
	i.Workers = append(i.Workers, FactoryWorker{AgentID: "reviewer-agent", SessionID: "reviewer-session", Role: "reviewer", SpawnEffectID: "spawn-reviewer", Parked: true})
	i.Effects = append(i.Effects, FactoryEffect{ID: "spawn-reviewer", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", ExpectedHead: "newhead", CreatedAt: published})
	r := &i.Rounds[len(i.Rounds)-1]
	r.Review = &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: r.BaseSHA, HeadSHA: "oldhead", Findings: []ReviewFinding{}}
	r.CarriedReviewFrom = ""
	r.HeadSHA = "newhead"
	r.CI = nil
	i.PRs[len(i.PRs)-1].HeadSHA = "newhead"

	passing := waitingObservation(i, "clean", "")
	passing.CI = &FactoryCI{HeadSHA: "newhead", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "newhead", Status: "completed", Conclusion: "success"}}}

	got, e, err := AdvanceFactory(i, passing, published.Add(time.Minute))
	if err != nil || e == nil || got.Decision != nil {
		t.Fatalf("a review of the head the reviewer stands on: effect=%+v decision=%+v err=%v", e, got.Decision, err)
	}
	if e.Kind == "spawn" {
		t.Fatalf("a reviewer standing on the round's head was spawned afresh: %+v", e)
	}
	if e.Kind != "review" && !(e.Kind == "resume" && e.WorkerRole == "reviewer") {
		t.Fatalf("a review of the head the reviewer stands on derived %+v, want the review resumed", e)
	}
}

// TestReviewerWithoutSpawnEvidenceKeepsTheReview: missing evidence about the
// head the reviewer's checkout was cut at keeps today's behaviour (D9). A spawn
// effect the journal does not hold, a worker naming no spawn effect, and a
// spawn effect that recorded no head all leave the parked reviewer resumed
// through the join, never spawned afresh.
func TestReviewerWithoutSpawnEvidenceKeepsTheReview(t *testing.T) {
	for name, tc := range map[string]struct {
		worker FactoryWorker
		effect *FactoryEffect
	}{
		"a spawn effect the journal does not hold": {
			worker: FactoryWorker{AgentID: "reviewer-agent", SessionID: "reviewer-session", Role: "reviewer", SpawnEffectID: "spawn-absent", Parked: true},
		},
		"a worker naming no spawn effect": {
			worker: FactoryWorker{AgentID: "reviewer-agent", SessionID: "reviewer-session", Role: "reviewer", Parked: true},
		},
		"a spawn effect that recorded no head": {
			worker: FactoryWorker{AgentID: "reviewer-agent", SessionID: "reviewer-session", Role: "reviewer", SpawnEffectID: "spawn-reviewer", Parked: true},
			effect: &FactoryEffect{ID: "spawn-reviewer", Kind: "spawn", Status: "completed", WorkerRole: "reviewer"},
		},
	} {
		i, published := parkedDeliveryItem(60)
		reviewParked(t, &i, published)
		i.Workers = append(i.Workers, tc.worker)
		if tc.effect != nil {
			ev := *tc.effect
			ev.CreatedAt = published
			i.Effects = append(i.Effects, ev)
		}
		r := &i.Rounds[len(i.Rounds)-1]
		r.Review = &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: r.BaseSHA, HeadSHA: "oldhead", Findings: []ReviewFinding{}}
		r.CarriedReviewFrom = ""
		r.HeadSHA = "newhead"
		r.CI = nil
		i.PRs[len(i.PRs)-1].HeadSHA = "newhead"

		passing := waitingObservation(i, "clean", "")
		passing.CI = &FactoryCI{HeadSHA: "newhead", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "newhead", Status: "completed", Conclusion: "success"}}}

		got, e, err := AdvanceFactory(i, passing, published.Add(time.Minute))
		if err != nil || e == nil || got.Decision != nil {
			t.Fatalf("%s: effect=%+v decision=%+v err=%v", name, e, got.Decision, err)
		}
		if e.Kind == "spawn" {
			t.Fatalf("%s: a reviewer with no spawn-head evidence was spawned afresh: %+v", name, e)
		}
		if e.Kind != "review" && !(e.Kind == "resume" && e.WorkerRole == "reviewer") {
			t.Fatalf("%s: derived %+v, want the review kept", name, e)
		}
	}
}

// TestLiveReviewerOnAnOlderCheckoutKeepsTheReview: a reviewer that is not
// parked with a checkout on an older head keeps today's behaviour instead of
// being replaced by a fresh spawn. A completed spawn only appends a row, so
// spawning a fresh reviewer over a live one would leave the live worker
// holding its lane for good; the review is derived on that live reviewer, as it
// was before D9, and the checkout refusal stays the recovery guard.
func TestLiveReviewerOnAnOlderCheckoutKeepsTheReview(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	i.Workers = append(i.Workers, FactoryWorker{AgentID: "reviewer-agent", SessionID: "reviewer-session", Role: "reviewer", SpawnEffectID: "spawn-reviewer", Parked: false})
	i.Effects = append(i.Effects, FactoryEffect{ID: "spawn-reviewer", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", ExpectedHead: "oldhead", CreatedAt: published})
	r := &i.Rounds[len(i.Rounds)-1]
	r.Review = &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: r.BaseSHA, HeadSHA: "oldhead", Findings: []ReviewFinding{}}
	r.CarriedReviewFrom = ""
	r.HeadSHA = "newhead"
	r.CI = nil
	i.PRs[len(i.PRs)-1].HeadSHA = "newhead"

	passing := waitingObservation(i, "clean", "")
	passing.CI = &FactoryCI{HeadSHA: "newhead", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "newhead", Status: "completed", Conclusion: "success"}}}

	got, e, err := AdvanceFactory(i, passing, published.Add(time.Minute))
	if err != nil || e == nil || got.Decision != nil {
		t.Fatalf("a live reviewer on an older checkout: effect=%+v decision=%+v err=%v", e, got.Decision, err)
	}
	if e.Kind == "spawn" {
		t.Fatalf("a live reviewer on an older checkout was replaced by a fresh spawn: %+v", e)
	}
	if e.Kind != "review" && !(e.Kind == "resume" && e.WorkerRole == "reviewer") {
		t.Fatalf("a live reviewer on an older checkout derived %+v, want today's review", e)
	}
}

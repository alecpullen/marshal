package bridge

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// advancedObservation is what the factory reads of an unstacked delivery PR
// after a publish of its own head once the target branch moved: GitHub reports
// base.sha as the target's tip at that synchronisation, and the bridge's git
// proved the recorded base is an ancestor of it.
func advancedObservation(d *repairDriver, forgeBase string) FactoryObservation {
	obs := d.observe("clean", forgeBase, "")
	obs.BaseAdvance = &FactoryBaseAdvance{From: d.i.PRs[len(d.i.PRs)-1].BaseSHA, To: forgeBase}
	return obs
}

func passedCI(head string) *FactoryCI {
	return &FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: head, Status: "completed", Conclusion: "success"}}}
}

func failedCI(head string) *FactoryCI {
	return &FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: head, Status: "completed", Conclusion: "failure"}}}
}

// TestFactoryBaseAdvancedAlongTheTargetIsRecorded is item 70E19F on strix
// (PR #363): the implementer did not merge the target, the factory published
// its own head, and GitHub now reports main's tip as the PR's base. The target
// moved forward under the pull request, which is not a change outside factory
// ownership: the base is recorded, journalled, and the item carries on.
func TestFactoryBaseAdvancedAlongTheTargetIsRecorded(t *testing.T) {
	d := newRepairDriver(t)
	obs := advancedObservation(d, "main-tip")

	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("a base the target advanced to raised %+v", got.Decision)
	}
	if got.PRs[0].BaseSHA != "main-tip" {
		t.Fatalf("the PR's recorded base = %q, want the advanced target main-tip", got.PRs[0].BaseSHA)
	}
	if !factoryHistoryHas(got, "pr_base_advanced") {
		t.Fatalf("history lacks pr_base_advanced: %+v", got.History)
	}
	if got.BaseSHA != "base" || got.Rounds[0].BaseSHA != "base" {
		t.Fatalf("the item's base %q and round base %q moved; only the PR's base may", got.BaseSHA, got.Rounds[0].BaseSHA)
	}
	// The item carries on: the recorded base is kept, and the round's reviewer
	// starts on the head the item published, beside the checks rather than after
	// them (design C3, decision 1).
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("the item did not carry on into a review of its head: effect=%+v state=%s", e, got.State)
	}
	if e.ExpectedHead != "head" {
		t.Fatalf("the reviewer was started on %q, want the head the round published", e.ExpectedHead)
	}

	// The next read reports the same base, which is now the record: nothing is
	// recorded twice, and nothing stops.
	obs.BaseAdvance = nil
	again, _, err := AdvanceFactory(got, obs, d.now)
	if err != nil || again.Decision != nil {
		t.Fatalf("the recorded base read again: decision=%+v err=%v", again.Decision, err)
	}
	n := 0
	for _, ev := range again.History {
		if ev.Kind == "pr_base_advanced" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("pr_base_advanced journalled %d times, want once", n)
	}
}

// mergedTargetRound walks an unstacked item to the publish of a repair round
// in which the implementer merged the target branch into its branch itself:
// round 1's checks failed because the target broke them, the reviewer read it,
// and the implementer's round 2 merged origin/main and was published. The forge
// has not been read since.
func mergedTargetRound(t *testing.T) *repairDriver {
	d := newRepairDriver(t)

	// Round 1's checks fail (the target broke them): the reviewer reads it,
	// and the implementer is resumed into round 2.
	failed := d.observe("clean", "base", "")
	failed.CI = failedCI("head")
	e := d.step("spawn", failed)
	d.finish(e, func(o *FactoryOutcome) {
		o.Worker = &FactoryWorker{AgentID: "reviewer", SessionID: "reviewer", Role: "reviewer", SpawnEffectID: e.ID}
	})
	e = d.step("review", failed)
	d.finish(e, func(o *FactoryOutcome) {
		o.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "fine", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{}}
	})
	e = d.step("park", failed)
	d.finish(e, nil)
	e = d.step("resume", failed)
	d.finish(e, nil)
	e = d.step("implement", failed)
	d.head = "merged-main-head"
	d.finish(e, func(o *FactoryOutcome) {
		o.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "merged origin/main to fix CI"}
	})
	e = d.step("publish", failed)
	d.finish(e, nil)
	d.pushed = "merged-main-head"
	if got := d.i.PRs[0].BaseSHA; got != "base" {
		d.t.Fatalf("a publish that moved no round recorded base %q", got)
	}
	return d
}

// TestFactoryImplementerMergedTargetRoundReachesReady is items E2B3AB (#354),
// 73B4A8 (#339) and AFF674 (#352) on strix: in a repair round the implementer
// merged the target into its branch on its own initiative, to fix checks the
// target broke, and the factory published that head. The forge reports the
// target's tip as the PR's base. The item records it and goes on through CI,
// review and the ready step without another stop: the round keeps its own
// base for the review, and the ready step reads the PR's recorded base.
func TestFactoryImplementerMergedTargetRoundReachesReady(t *testing.T) {
	d := mergedTargetRound(t)

	// GitHub now reports main's tip as the base, on exactly the published head.
	obs := advancedObservation(d, "main-tip")
	e := d.step("park", obs)
	d.noDecision()
	if d.i.PRs[0].BaseSHA != "main-tip" || !factoryHistoryHas(d.i, "pr_base_advanced") {
		t.Fatalf("the advanced base was not recorded: %+v", d.i.PRs[0])
	}
	d.finish(e, nil)

	passed := d.observe("clean", "main-tip", "")
	passed.CI = passedCI("merged-main-head")
	e = d.step("spawn", passed)
	d.noDecision()
	d.finish(e, func(o *FactoryOutcome) {
		o.Worker = &FactoryWorker{AgentID: "reviewer-2", SessionID: "reviewer-2", Role: "reviewer", SpawnEffectID: e.ID}
	})
	e = d.step("review", passed)
	if e.ExpectedBase != "base" || e.ExpectedHead != "merged-main-head" {
		t.Fatalf("the reviewer is asked to review %s..%s, want the round's base..merged-main-head", e.ExpectedBase, e.ExpectedHead)
	}
	d.finish(e, func(o *FactoryOutcome) {
		o.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "fine", InputsAccessible: true, BaseSHA: "base", HeadSHA: "merged-main-head", Findings: []ReviewFinding{}}
	})
	e = d.step("park", passed)
	d.finish(e, nil)

	e = d.step("set_ready", passed)
	d.noDecision()
	if e.ExpectedBase != "main-tip" || e.ExpectedHead != "merged-main-head" {
		t.Fatalf("set_ready expects PR %s..%s, want main-tip..merged-main-head", e.ExpectedBase, e.ExpectedHead)
	}
	d.finish(e, func(o *FactoryOutcome) {
		ready := *passed.PR
		ready.Draft = false
		o.PR = &ready
	})
	if d.i.State != "ready" {
		t.Fatalf("state = %s, want ready", d.i.State)
	}
	readyObs := passed
	pr := *passed.PR
	pr.Draft = false
	readyObs.PR = &pr
	got, e, err := AdvanceFactory(d.i, readyObs, d.now)
	if err != nil || e != nil || got.Decision != nil || got.State != "ready" {
		t.Fatalf("ready item observed again: effect=%+v decision=%+v state=%s err=%v", e, got.Decision, got.State, err)
	}
}

// TestFactoryRetryRecoversAnItemStoppedOnAnAdvancedBase is the recovery of the
// four strix items: each stopped on the conflict decision right after its
// publish, and the controller parked its implementer while it waited. A retry
// that grants no rounds clears the decision, and with this fix the next
// observation records the advanced base and the item goes on to its checks and
// review instead of stopping again.
func TestFactoryRetryRecoversAnItemStoppedOnAnAdvancedBase(t *testing.T) {
	d := mergedTargetRound(t)
	// What the deployed bridge did: the observation carried no proof, so the
	// moved base stopped the item.
	stale := d.observe("clean", "main-tip", "")
	got, e, err := AdvanceFactory(d.i, stale, d.now)
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "conflict" {
		t.Fatalf("the unproved base did not stop the item: effect=%+v decision=%+v err=%v", e, got.Decision, err)
	}
	d.i = got
	// parkWaiting: the implementer is parked while the item waits on the person,
	// naming the step it resumes into.
	var worker *FactoryWorker
	for n := range d.i.Workers {
		if d.i.Workers[n].Role == "implementer" && !d.i.Workers[n].Parked {
			w := d.i.Workers[n]
			worker = &w
		}
	}
	if worker == nil {
		t.Fatal("no running implementer to park")
	}
	resumeTo := factoryResumeTo(d.i, d.now)
	park := factoryNext(&d.i, "park", "implementer", 0, d.now)
	last := &d.i.Effects[len(d.i.Effects)-1]
	last.Worker, last.ResumeTo = worker, resumeTo
	if resumeTo != "park" {
		t.Fatalf("the waiting park resumes into %q, want the post-publish park", resumeTo)
	}
	d.i.History = append(d.i.History, FactoryEvent{At: d.now, Kind: "parked_waiting", EffectID: park.ID, Message: resumeTo})
	d.i.Effects[len(d.i.Effects)-1].Status = "dispatched"
	d.finish(park, nil)

	if factoryRetryNeedsRounds(d.i, factoryResumeTo(d.i, d.now)) {
		t.Fatal("the retry of a stopped publish asks for rounds")
	}
	if err := factoryApplyCommand(&d.i, FactoryCommand{RequestID: "retry-base", Kind: "retry", DecisionID: d.i.Decision.ID, Reason: "the target only moved forward"}, d.now); err != nil {
		t.Fatal(err)
	}

	got, e, err = AdvanceFactory(d.i, advancedObservation(d, "main-tip"), d.now)
	if err != nil || got.Decision != nil {
		t.Fatalf("the retried item stopped again: decision=%+v err=%v", got.Decision, err)
	}
	if got.PRs[0].BaseSHA != "main-tip" || !factoryHistoryHas(got, "pr_base_advanced") {
		t.Fatalf("the advanced base was not recorded after the retry: %+v", got.PRs[0])
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("the retried item did not carry on into a review of its head: effect=%+v state=%s", e, got.State)
	}
	if e.ExpectedHead != "merged-main-head" {
		t.Fatalf("the reviewer was started on %q, want the head the retry published", e.ExpectedHead)
	}
	// The reviewer is already reading that head when the checks pass: the item
	// waits for the review, and nothing stops it (design C3, decision 2).
	d.i = got
	passed := d.observe("clean", "main-tip", "")
	passed.CI = passedCI("merged-main-head")
	again, next, err := AdvanceFactory(d.i, passed, d.now)
	if err != nil || next != nil || again.Decision != nil {
		t.Fatalf("the checks passing beside the review: effect=%+v decision=%+v err=%v", next, again.Decision, err)
	}
	d.i = again
	d.noDecision()
}

// TestFactoryBaseAdvanceKeepsForeignChangesAConflict keeps the guard: a base
// is recorded only when git proved it descends from the recorded one and the
// pull request is otherwise exactly as the factory left it. A foreign push, a
// retarget, a remote head that differs, a base git could not prove descends,
// and a proof about another pair of commits all still stop the item.
func TestFactoryBaseAdvanceKeepsForeignChangesAConflict(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*FactoryObservation)
	}{
		{"a foreign head push", func(o *FactoryObservation) {
			o.PR.HeadSHA, o.RemoteHead, o.HeadSHA = "someone-elses-head", "someone-elses-head", "someone-elses-head"
		}},
		{"a retarget", func(o *FactoryObservation) { o.PR.BaseRef = "release" }},
		{"a remote head that differs", func(o *FactoryObservation) { o.RemoteHead = "someone-elses-head" }},
		{"a base that is not a descendant", func(o *FactoryObservation) { o.BaseAdvance = nil }},
		{"a proof about another base", func(o *FactoryObservation) { o.BaseAdvance.To = "older-tip" }},
		{"a proof from another recorded base", func(o *FactoryObservation) { o.BaseAdvance.From = "elsewhere" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newRepairDriver(t)
			obs := advancedObservation(d, "main-tip")
			tc.mutate(&obs)
			item := d.i
			if tc.name == "a remote head that differs" {
				item = pastForgePatience(item, d.now)
			}
			got, e, err := AdvanceFactory(item, obs, d.now)
			if err != nil {
				t.Fatal(err)
			}
			if e != nil || got.Decision == nil || got.Decision.Kind != "conflict" {
				t.Fatalf("derived %+v (decision %+v), want a conflict decision", e, got.Decision)
			}
			if factoryHistoryHas(got, "pr_base_advanced") || got.PRs[0].BaseSHA != "base" {
				t.Fatalf("the base was recorded: %+v", got.PRs[0])
			}
		})
	}

	// A ready item is never recorded past a foreign push either: it returns to
	// draft as before.
	d := newRepairDriver(t)
	d.i.State = "ready"
	obs := advancedObservation(d, "main-tip")
	obs.PR.HeadSHA, obs.RemoteHead = "someone-elses-head", "someone-elses-head"
	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil || e == nil || e.Kind != "set_draft" || factoryHistoryHas(got, "pr_base_advanced") {
		t.Fatalf("ready item with a foreign head: effect=%+v history=%+v err=%v", e, got.History, err)
	}
}

// TestFactoryBaseAdvanceCandidateSkipsAStack keeps an item stacked on a branch
// its needs move on its own rules: its base is a branch the journal moves,
// which the stack explains. An item stacked on the target is an unstacked
// item's equal, because its base is the target and the target moves.
func TestFactoryBaseAdvanceCandidateSkipsAStack(t *testing.T) {
	d := newRepairDriver(t)
	obs := advancedObservation(d, "main-tip")
	if _, ok := factoryBaseAdvanceCandidate(d.i, *obs.PR, obs.RemoteHead); !ok {
		t.Fatal("an unstacked pull request moved only in its base is not a candidate")
	}
	d.i.Stack = &FactoryStack{Kind: factoryStackTarget, BaseBranch: "main"}
	if _, ok := factoryBaseAdvanceCandidate(d.i, *obs.PR, obs.RemoteHead); !ok {
		t.Fatal("an item stacked on the target was refused the target-advance rule")
	}
	for _, kind := range []string{factoryStackNeed, factoryStackIntegration} {
		d.i.Stack = &FactoryStack{Kind: kind, BaseBranch: "marshal/factory/need"}
		if _, ok := factoryBaseAdvanceCandidate(d.i, *obs.PR, obs.RemoteHead); ok {
			t.Fatalf("an item stacked on a %s branch was offered the target-advance rule", kind)
		}
	}
}

// TestFactoryGitBaseAdvancedReadsTheRemote proves the ancestry question is
// answered from the remote, through the repository's mirror: a target that
// moved forward descends from the recorded base; a commit on another line, the
// reverse order, a commit the remote does not have and a name that is not a
// full commit do not.
func TestFactoryGitBaseAdvancedReadsTheRemote(t *testing.T) {
	bare := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "work")
	gitText(t, "", "clone", bare, work)
	gitText(t, work, "config", "user.email", "fixture@example.com")
	gitText(t, work, "config", "user.name", "Fixture")
	old := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "commit", "--allow-empty", "-m", "main moves")
	gitText(t, work, "commit", "--allow-empty", "-m", "main moves again")
	gitText(t, work, "push", "origin", "HEAD:main")
	moved := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "checkout", "--orphan", "other")
	gitText(t, work, "commit", "--allow-empty", "-m", "an unrelated line")
	gitText(t, work, "push", "origin", "HEAD:refs/heads/other")
	unrelated := gitText(t, work, "rev-parse", "HEAD")

	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if err := ws.PutRepo(Repo{ID: "repo", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	fleet := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(func() { fleet.Close() })
	g := newFactoryGit(fleet)
	item := FactoryItem{ID: "item", RepoID: "repo", Branch: "marshal/factory/item"}
	ctx := context.Background()

	if !g.BaseAdvanced(ctx, item, old, moved) {
		t.Fatal("a target that moved forward was not read as descending from the recorded base")
	}
	for name, pair := range map[string][2]string{
		"another line":             {old, unrelated},
		"the reverse order":        {moved, old},
		"the same commit":          {old, old},
		"a commit nobody has":      {old, "0123456789abcdef0123456789abcdef01234567"},
		"a name that is no commit": {old, "main"},
		"an option":                {"--all", moved},
	} {
		if g.BaseAdvanced(ctx, item, pair[0], pair[1]) {
			t.Fatalf("%s: read as an advance", name)
		}
	}
	if g.BaseAdvanced(ctx, FactoryItem{ID: "item", RepoID: "missing"}, old, moved) {
		t.Fatal("an unknown repository answered an advance")
	}
}

// TestFactoryObserveProvesABaseThatAdvanced proves the observation carries the
// proof the controller records a base on: the forge reports the target's new
// tip as the PR's base, on exactly the head the factory recorded, and the
// observation names both commits. A base on another line carries no proof, and
// neither does an item stopped on a decision, which nothing would read it for.
func TestFactoryObserveProvesABaseThatAdvanced(t *testing.T) {
	h := newDeliveryHarness(t)
	h.created = true
	i, err := h.store.Get(h.id)
	if err != nil {
		t.Fatal(err)
	}
	old := h.base
	work := filepath.Join(t.TempDir(), "main")
	gitText(t, "", "clone", h.bare, work)
	gitText(t, work, "config", "user.email", "fixture@example.com")
	gitText(t, work, "config", "user.name", "Fixture")
	gitText(t, work, "commit", "--allow-empty", "-m", "the item's work")
	gitText(t, work, "push", "origin", "HEAD:refs/heads/"+i.Branch)
	head := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "reset", "--hard", old)
	gitText(t, work, "commit", "--allow-empty", "-m", "main moves")
	gitText(t, work, "push", "origin", "HEAD:main")
	moved := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "checkout", "--orphan", "other")
	gitText(t, work, "commit", "--allow-empty", "-m", "an unrelated line")
	gitText(t, work, "push", "origin", "HEAD:refs/heads/other")
	unrelated := gitText(t, work, "rev-parse", "HEAD")
	i.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: head, BaseSHA: old}}

	h.base = moved
	o, err := h.effects.Observe(context.Background(), i)
	if err != nil {
		t.Fatal(err)
	}
	if o.BaseAdvance == nil || o.BaseAdvance.From != old || o.BaseAdvance.To != moved {
		t.Fatalf("base advance = %+v, want %s -> %s", o.BaseAdvance, old, moved)
	}

	h.base = unrelated
	if o, err = h.effects.Observe(context.Background(), i); err != nil || o.BaseAdvance != nil || o.BaseUnproven {
		t.Fatalf("a base on another line: advance=%+v unproven=%v err=%v", o.BaseAdvance, o.BaseUnproven, err)
	}

	// A base the mirror does not have even after a refresh is not disproved:
	// the observation says it could not tell, and the controller waits.
	h.base = "0123456789abcdef0123456789abcdef01234567"
	if o, err = h.effects.Observe(context.Background(), i); err != nil || o.BaseAdvance != nil || !o.BaseUnproven {
		t.Fatalf("a base the mirror lacks: advance=%+v unproven=%v err=%v", o.BaseAdvance, o.BaseUnproven, err)
	}

	h.base = moved
	stopped := factoryCopy(i)
	factoryDecision(&stopped, "conflict", "stopped", time.Now())
	if o, err = h.effects.Observe(context.Background(), stopped); err != nil || o.BaseAdvance != nil {
		t.Fatalf("a stopped item: advance=%+v err=%v", o.BaseAdvance, err)
	}
}

// TestFactoryGitBaseDescentSeparatesDisprovedFromUnknown is what keeps a
// momentary failure from stopping an item: git answers "diverged" only when it
// had both commits and the older one is not an ancestor. A refresh of the mirror
// that failed, or a commit the mirror does not have even after a refresh, is
// "unknown", and the controller waits on it.
func TestFactoryGitBaseDescentSeparatesDisprovedFromUnknown(t *testing.T) {
	bare := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "work")
	gitText(t, "", "clone", bare, work)
	gitText(t, work, "config", "user.email", "fixture@example.com")
	gitText(t, work, "config", "user.name", "Fixture")
	old := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "commit", "--allow-empty", "-m", "main moves")
	gitText(t, work, "push", "origin", "HEAD:main")
	moved := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "checkout", "--orphan", "other")
	gitText(t, work, "commit", "--allow-empty", "-m", "an unrelated line")
	gitText(t, work, "push", "origin", "HEAD:refs/heads/other")
	unrelated := gitText(t, work, "rev-parse", "HEAD")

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
		"descends":                 {old, moved, factoryBaseDescends},
		"another line":             {old, unrelated, factoryBaseDiverged},
		"the reverse order":        {moved, old, factoryBaseDiverged},
		"the same commit":          {old, old, factoryBaseDiverged},
		"a name, not a commit":     {old, "main", factoryBaseDiverged},
		"a commit nobody has":      {old, "0123456789abcdef0123456789abcdef01234567", factoryBaseUnknown},
		"an older base nobody has": {"0123456789abcdef0123456789abcdef01234567", moved, factoryBaseUnknown},
	} {
		if got := g.BaseDescent(ctx, item, tc.old, tc.new); got != tc.want {
			t.Fatalf("%s: proof = %d, want %d", name, got, tc.want)
		}
	}

	// The remote goes away: the mirror cannot be refreshed, which proves nothing.
	if err := os.RemoveAll(bare); err != nil {
		t.Fatal(err)
	}
	if got := g.BaseDescent(ctx, item, old, moved); got != factoryBaseUnknown {
		t.Fatalf("a mirror that could not be refreshed: proof = %d, want unknown", got)
	}
}

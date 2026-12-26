package bridge

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func pictureReviewTestCheck(head string, build int, status, conclusion, logTail string, at time.Time) FactoryCheck {
	c := FactoryCheck{
		Key:        FactoryCheckKey{Kind: factoryPictureCheckKind, Name: factoryPictureCheckName},
		ID:         "picture-review-" + pictureItoa(build),
		SHA:        head,
		Status:     status,
		Conclusion: conclusion,
		URL:        "https://app.argos-ci.com/team/site/builds/" + pictureItoa(build),
		LogTail:    logTail,
		ObservedAt: at,
	}
	if status == "completed" {
		c.CompletedAt = &at
	}
	return c
}

func pictureFaultLog() string {
	return factoryPictureRunLog(factoryPictureRun{
		Build:   5,
		HeadSHA: "head",
		State:   "failed",
		Looked:  1,
		Changed: 1,
		Faults: []factoryPictureFault{{
			Stories: []string{"pages-invite--email"},
			Problem: "the Save button is cut off",
			After:   "https://argos.example.com/p/after.png",
			Before:  "https://argos.example.com/p/before.png",
		}},
	})
}

func awaitedPictureArgosCheck(head string, at time.Time) FactoryCheck {
	return FactoryCheck{
		Key:       FactoryCheckKey{Kind: "commit_status", Name: "Argos / approval"},
		SHA:       head,
		Status:    "pending",
		Awaits:    "328 added — waiting for your decision",
		URL:       "https://app.argos-ci.com/team/site/builds/5",
		StartedAt: &at,
	}
}

func TestPictureFaultOpensARepair(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := ciObservation(i, "passed")
	obs.CI.Checks = append(obs.CI.Checks, pictureReviewTestCheck("head", 5, "completed", "failure", pictureFaultLog(), published.Add(time.Minute)))

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("effect = %+v, want the implementer sent back", e)
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none", got.Decision)
	}
	// The resume wakes the parked implementer; the next step is the repair
	// round, whose cause is the failed check.
	done := FactoryEffect{ID: e.ID, Kind: e.Kind, Status: "dispatched", WorkerRole: e.WorkerRole, Round: e.Round, ApprovalRevision: e.ApprovalRevision, Worker: e.Worker}
	got.Effects = append(got.Effects[:len(got.Effects)-1], done)
	woken, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, published.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("complete resume: %v", err)
	}
	next, e2, err := AdvanceFactory(woken, obs, published.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("advance after resume: %v", err)
	}
	if e2 == nil || e2.Kind != "implement" || e2.WorkerRole != "implementer" {
		t.Fatalf("next effect = %+v, want an implement repair", e2)
	}
	foundCause := false
	for _, c := range factoryRoundCauseNames(next, len(next.Rounds), len(next.Effects)) {
		if c == contract.FactoryRoundCauseCI {
			foundCause = true
		}
	}
	if !foundCause {
		t.Fatalf("round causes = %v, want cause ci", factoryRoundCauseNames(next, len(next.Rounds), len(next.Effects)))
	}
	prompt, err := BuildFactoryPrompt(next, *e2)
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	for _, want := range []string{"CI failure Picture review", "pages-invite--email", "the Save button is cut off"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("repair prompt misses %q:\n%s", want, prompt)
		}
	}
}

func TestPictureFaultAsksForNoFreshRun(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := ciObservation(i, "passed")
	obs.CheckReRunnable = true
	obs.CheckFreshRunnable = true
	obs.CI.Checks = append(obs.CI.Checks, pictureReviewTestCheck("head", 5, "completed", "failure", pictureFaultLog(), published.Add(time.Minute)))

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("effect = %+v, want the implementer sent back", e)
	}
	for _, eff := range got.Effects {
		if eff.ID == e.ID {
			continue
		}
		if eff.Kind == "rerun" || eff.Kind == "freshrun" {
			t.Fatalf("derived a %s for a picture review: %+v", eff.Kind, eff)
		}
	}
	if r := got.Rounds[len(got.Rounds)-1]; len(r.Reruns) != 0 {
		t.Fatalf("recorded reruns = %+v, want none", r.Reruns)
	}
}

// A round whose failures are a picture review and a forge check keeps the
// forge's confirmation handling: the picture check is not a forge run, but it
// must not short-circuit the re-run or fresh-run the forge check is owed.
func TestPictureFaultBesideAForgeFailureKeepsConfirmation(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := ciObservation(i, "failed")
	obs.CheckReRunnable = true
	obs.CheckFreshRunnable = true
	obs.CI.Checks = append(obs.CI.Checks, pictureReviewTestCheck("head", 5, "completed", "failure", pictureFaultLog(), published.Add(time.Minute)))

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if e == nil || e.Kind != "freshrun" {
		t.Fatalf("effect = %+v, want a freshrun the forge check is owed", e)
	}
	for _, eff := range got.Effects {
		if eff.Kind == "resume" {
			t.Fatalf("derived a resume while the forge check owed confirmation: %+v", eff)
		}
	}
}

// A forge failure the target branch also has still parks on the target when a
// picture review failed alongside it.
func TestPictureFaultBesideATargetFailureWaitsOnTheTarget(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := ciObservation(i, "failed")
	obs.TargetCheckHead = "target-head"
	obs.TargetFailed = []FactoryCheckKey{conflictCheck}
	obs.CI.Checks = append(obs.CI.Checks, pictureReviewTestCheck("head", 5, "completed", "failure", pictureFaultLog(), published.Add(time.Minute)))

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if e != nil {
		t.Fatalf("effect = %+v, want the item waiting on the target", e)
	}
	if r := got.Rounds[len(got.Rounds)-1]; r.TargetWait == nil {
		t.Fatal("no target wait recorded for the shared forge failure")
	}
}

func TestRunningPictureReviewComesBeforeThePerson(t *testing.T) {
	x := newWaitingFixture(t)
	started := x.fixed.Add(-5 * time.Second)
	checks := []FactoryCheck{
		{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success"},
		awaitedPictureArgosCheck("head", started),
		pictureReviewTestCheck("head", 5, "in_progress", "", "looking at the changed screens", started),
	}
	i := awaitedCheckingItem(t, x.store, "picture-running", checks, started)
	on, _ := x.waitingOf(t, i.ID)
	if on != contract.FactoryWaitingChecks {
		t.Fatalf("waitingOn = %q, want %q while the picture review runs", on, contract.FactoryWaitingChecks)
	}
}

func TestPassedPictureReviewWaitsForThePerson(t *testing.T) {
	x := newWaitingFixture(t)
	started := x.fixed.Add(-5 * time.Second)
	checks := []FactoryCheck{
		{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success"},
		awaitedPictureArgosCheck("head", started),
		pictureReviewTestCheck("head", 5, "completed", "success", "Picture review looked at 1 of 1 changed screens and found 0 clear faults.", started),
	}
	i := awaitedCheckingItem(t, x.store, "picture-passed", checks, started)
	on, _ := x.waitingOf(t, i.ID)
	if on != contract.FactoryWaitingPerson {
		t.Fatalf("waitingOn = %q, want %q once the picture review passed and Argos waits", on, contract.FactoryWaitingPerson)
	}
	// The item waits on the person with no round spent.
	got, e, err := AdvanceFactory(i, FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
		HeadSHA: "head", RemoteHead: "head",
		CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: checks},
	}, started.Add(time.Minute))
	if err != nil || e != nil {
		t.Fatalf("effect = %+v, err = %v, want the item waiting in checking", e, err)
	}
	if len(got.Rounds) != 1 {
		t.Fatalf("rounds = %d, want one", len(got.Rounds))
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none", got.Decision)
	}
}

func TestNeutralPictureReviewDoesNotBlock(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := ciObservation(i, "passed")
	obs.CI.Checks = append(obs.CI.Checks, pictureReviewTestCheck("head", 5, "completed", "neutral", "Argos refused the token or does not know this project", published.Add(time.Minute)))

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if e == nil || e.Kind != "set_ready" || got.Decision != nil {
		t.Fatalf("effect = %+v, decision = %+v, err = %v, want set_ready", e, got.Decision, err)
	}
}

// pictureObserveForge answers one fixed CI observation.
type pictureObserveForge struct {
	*factoryForgeCore
	ci FactoryCI
}

func (f *pictureObserveForge) ObserveFactoryCI(context.Context, Repo, string, Credential) (FactoryCI, error) {
	return f.ci, nil
}

func pictureObserveEffects(t *testing.T, ci FactoryCI) (*factoryEffects, *Fleet) {
	t.Helper()
	fleet := NewFleet(NewWorkspace(filepath.Join(t.TempDir(), "fleet.json")), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	forge := &pictureObserveForge{
		factoryForgeCore: &factoryForgeCore{pr: FactoryPR{Number: 1, NodeID: "node", HeadRef: "branch", BaseRef: "main", State: "open", HeadSHA: "old"}},
		ci:               ci,
	}
	fx := NewFactoryEffects(fleet).(*factoryEffects)
	fx.openForge = openForgeWith(forge, forge)
	return fx, fleet
}

func pictureObserveItem() FactoryItem {
	return FactoryItem{
		ID:          "item-1",
		ProjectRoot: "/proj",
		PRs:         []FactoryPR{{Number: 1, NodeID: "node", HeadRef: "branch", BaseRef: "main", State: "open", HeadSHA: "old"}},
		Rounds:      []FactoryRound{{Number: 1, HeadSHA: "old"}},
	}
}

func TestObserveAddsThePictureCheck(t *testing.T) {
	ci := FactoryCI{HeadSHA: "old", Complete: true, Checks: []FactoryCheck{{
		Key:    FactoryCheckKey{Kind: "commit_status", Name: "argos"},
		ID:     "1",
		SHA:    "old",
		Status: "pending",
		URL:    "https://app.argos-ci.com/team/site/builds/5",
	}}}
	fx, _ := pictureObserveEffects(t, ci)
	// A finished passing run answers the check without asking Argos.
	p := newFactoryPictureReviews(nil, t.TempDir(), func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) })
	p.settings = func(root string) (*PictureReview, bool) {
		return &PictureReview{
			Enabled:    true,
			ProjectURL: "https://app.argos-ci.com/team/site",
			TokenRef:   "vault:argos/team-site",
			Model:      "test/vision",
		}, true
	}
	if err := p.putRun("item-1", factoryPictureRun{
		Build: 5, HeadSHA: "old", State: "passed", StartedAt: time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC),
	}, false); err != nil {
		t.Fatal(err)
	}
	fx.pictures = p

	o, err := fx.Observe(context.Background(), pictureObserveItem())
	if err != nil {
		t.Fatal(err)
	}
	if o.CI == nil {
		t.Fatal("no CI observation")
	}
	found := false
	for _, c := range o.CI.Checks {
		if factoryPictureCheck(c.Key) {
			found = true
			if c.Status != "completed" || c.Conclusion != "success" {
				t.Fatalf("picture check = %+v, want completed success", c)
			}
		}
	}
	if !found || len(o.CI.Checks) != 2 {
		t.Fatalf("CI checks = %+v, want the argos check and the picture check", o.CI.Checks)
	}
}

func TestObserveWithoutPictureReview(t *testing.T) {
	ci := FactoryCI{HeadSHA: "old", Complete: true, Checks: []FactoryCheck{{
		Key:    FactoryCheckKey{Kind: "commit_status", Name: "argos"},
		ID:     "1",
		SHA:    "old",
		Status: "pending",
		URL:    "https://app.argos-ci.com/team/site/builds/5",
	}}}
	fx, _ := pictureObserveEffects(t, ci)
	o, err := fx.Observe(context.Background(), pictureObserveItem())
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(ci)
	b, _ := json.Marshal(o.CI)
	if string(a) != string(b) {
		t.Fatalf("evidence changed without a picture review:\n got %s\nwant %s", b, a)
	}
}

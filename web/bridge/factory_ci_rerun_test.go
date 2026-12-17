package bridge

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// rerunObservation is a failed check on the item's head with an identity and a
// failed run link, and says the forge offers re-runs (design D6). The check's
// run merged the target branch as it is now, so the failed check is not stale
// and is re-run in place (design D6, fresh-ci-run).
func rerunObservation(i FactoryItem, checkID, checkURL string) FactoryObservation {
	obs := ciObservation(i, "failed")
	obs.CheckReRunnable = true
	obs.TargetCheckHead = "target-tip"
	if len(obs.CI.Checks) == 1 {
		obs.CI.Checks[0].ID = checkID
		obs.CI.Checks[0].URL = checkURL
		obs.CI.Checks[0].RunBase = "target-tip"
	}
	return obs
}

// completeRerun settles the re-run effect the controller derived, recording the
// check it re-ran the way the effects adapter does.
func completeRerun(t *testing.T, i FactoryItem, e *FactoryEffect, failed FactoryCheck, now time.Time) FactoryItem {
	t.Helper()
	next, err := CompleteFactoryEffect(i, e.ID, FactoryOutcome{
		EffectID:  e.ID,
		Confirmed: true,
		Reruns: []FactoryCheckRerun{{
			Key:       failed.Key,
			FailedID:  failed.ID,
			FailedURL: failed.URL,
		}},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return next
}

// TestFactoryFailedCheckIsRerunOnceBeforeSentBack proves the first half of
// design D6: a failed check on a round's head is re-run through the forge before
// the item is sent back for it, and while the re-run has not reported the item
// waits rather than starting a repair round.
func TestFactoryFailedCheckIsRerunOnceBeforeSentBack(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := rerunObservation(i, "7", "https://ci.example/failed/7")

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("a failed check raised a decision before its re-run: %+v", got.Decision)
	}
	if e == nil || e.Kind != "rerun" {
		t.Fatalf("a failed check derived %+v, want the check re-run", e)
	}
	failed := obs.CI.Checks[0]
	next := completeRerun(t, got, e, failed, published.Add(time.Minute))
	if r := next.Rounds[len(next.Rounds)-1]; len(r.Reruns) != 1 || r.Reruns[0].Key != failed.Key || r.Reruns[0].FailedID != "7" || r.Reruns[0].FailedURL != failed.URL {
		t.Fatalf("the round did not record the re-run: %+v", r.Reruns)
	}

	// The forge still reports the failed run the re-run replaced: the item waits
	// for the re-run's own result rather than sending itself back.
	waiting, e, err := AdvanceFactory(next, obs, published.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e != nil || waiting.Decision != nil || waiting.State != "checking" {
		t.Fatalf("while the re-run is pending: effect=%+v decision=%+v state=%s err=%v, want the item waiting in checking", e, waiting.Decision, waiting.State, err)
	}

	// A second failure, reported as a new run of the same check, is the re-run's
	// own result: the item is sent back as today and the check is not re-run
	// again.
	second := rerunObservation(waiting, "8", "https://ci.example/failed/8")
	sent, e, err := AdvanceFactory(waiting, second, published.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if sent.Decision != nil {
		t.Fatalf("a second failure raised a decision: %+v", sent.Decision)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("a second failure derived %+v, want the implementer sent back as today", e)
	}
	if len(sent.Rounds[len(sent.Rounds)-1].Reruns) != 1 {
		t.Fatalf("the check that was itself a re-run was recorded for another re-run: %+v", sent.Rounds[len(sent.Rounds)-1].Reruns)
	}
}

// TestFactoryRerunPassRecordsTheFlakeWithItsLink proves the other half of design
// D6: a pass on the re-run clears the failure, and the round records the check
// as flaky with the failed run's link.
func TestFactoryRerunPassRecordsTheFlakeWithItsLink(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := rerunObservation(i, "7", "https://ci.example/failed/7")

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "rerun" {
		t.Fatalf("derived %+v err=%v, want the check re-run", e, err)
	}
	failed := obs.CI.Checks[0]
	next := completeRerun(t, got, e, failed, published.Add(time.Minute))

	passed := ciObservation(next, "passed")
	passed.CheckReRunnable = true
	passed.CI.Checks[0].ID = "8"
	passed.CI.Checks[0].URL = "https://ci.example/passed/8"
	ready, e, err := AdvanceFactory(next, passed, published.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if ready.Decision != nil || e == nil || e.Kind != "set_ready" {
		t.Fatalf("a passing re-run derived %+v decision=%+v err=%v, want the ready step", e, ready.Decision, err)
	}
	r := ready.Rounds[len(ready.Rounds)-1]
	if len(r.Flaky) != 1 || r.Flaky[0].Key != failed.Key || r.Flaky[0].FailedURL != failed.URL {
		t.Fatalf("the round did not record the check as flaky with the failed run's link: %+v", r.Flaky)
	}
}

// TestFactoryRerunSkippedWhenTheForgeDoesNotOfferIt proves a forge without
// re-runs skips the step: the item is sent back as today.
func TestFactoryRerunSkippedWhenTheForgeDoesNotOfferIt(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := rerunObservation(i, "7", "https://ci.example/failed/7")
	obs.CheckReRunnable = false

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("a forge without re-runs derived %+v, want the implementer sent back as today", e)
	}
	if len(got.Rounds[len(got.Rounds)-1].Reruns) != 0 {
		t.Fatalf("a forge without re-runs recorded a re-run: %+v", got.Rounds[len(got.Rounds)-1].Reruns)
	}
}

// rerunForge is a forge double that records re-run requests, so the rerun effect
// can be held to calling the forge once per failed check.
type rerunForge struct {
	*factoryForgeCore
	calls []CheckInfo
	err   error
}

func (f *rerunForge) ReRunFactoryCheck(_ context.Context, _ Repo, check CheckInfo, _ Credential) error {
	f.calls = append(f.calls, check)
	return f.err
}

func rerunTestItem() FactoryItem {
	i := loopItem()
	i.Rounds = []FactoryRound{{
		Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head",
		CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
			Key: conflictCheck, ID: "7", SHA: "head", Status: "completed",
			Conclusion: "failure", URL: "https://ci.example/failed/7", LogTail: "boom",
		}}},
	}}
	return i
}

func TestFactoryRerunEffectCallsTheForgeOnce(t *testing.T) {
	f := &rerunForge{factoryForgeCore: &factoryForgeCore{}}
	effects := &factoryEffects{openForge: openForgeWith(f, f)}
	e := FactoryEffect{ID: "rerun-1", Kind: "rerun", Status: "dispatched", ExpectedHead: "head"}
	out, err := effects.Execute(context.Background(), rerunTestItem(), e)
	if err != nil {
		t.Fatalf("re-run the failed check: %v", err)
	}
	if len(f.calls) != 1 || f.calls[0].URL != "https://ci.example/failed/7" || f.calls[0].Name != conflictCheck.Name {
		t.Fatalf("forge re-run calls = %+v, want one for the failed check", f.calls)
	}
	if len(out.Reruns) != 1 || out.Reruns[0].Key != conflictCheck || out.Reruns[0].FailedID != "7" || out.Reruns[0].FailedURL != "https://ci.example/failed/7" || out.Reruns[0].Skipped {
		t.Fatalf("re-run outcome = %+v, want the failed check recorded", out.Reruns)
	}
}

// TestFactoryRerunEffectSkipsACheckTheForgeCannotRerun proves a check the forge
// has no re-run for is recorded as skipped, so the item goes back as today and
// is not asked to re-run the same check again.
func TestFactoryRerunEffectSkipsACheckTheForgeCannotRerun(t *testing.T) {
	f := &rerunForge{factoryForgeCore: &factoryForgeCore{}, err: ErrFactoryCheckReRunUnsupported}
	effects := &factoryEffects{openForge: openForgeWith(f, f)}
	e := FactoryEffect{ID: "rerun-1", Kind: "rerun", Status: "dispatched", ExpectedHead: "head"}
	out, err := effects.Execute(context.Background(), rerunTestItem(), e)
	if err != nil {
		t.Fatalf("an unsupported re-run failed the effect: %v", err)
	}
	if len(out.Reruns) != 1 || !out.Reruns[0].Skipped {
		t.Fatalf("re-run outcome = %+v, want the check recorded as skipped", out.Reruns)
	}
}

// TestFactoryRerunPromptDoesNotCarryAConfirmedFlake proves a flaky check cleared
// by the re-run is not named as a repair cause on the following round, and the
// failed run's link is kept on the round that recorded it.
func TestFactoryRerunPromptDoesNotCarryAConfirmedFlake(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	i := loopItem()
	i.State = "repairing"
	i.Rounds = []FactoryRound{{
		Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree",
		CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
			Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success",
		}}},
		Reruns: []FactoryCheckRerun{{Key: conflictCheck, FailedID: "7", FailedURL: "https://ci.example/failed/7"}},
		Flaky:  []FactoryFlakyCheck{{Key: conflictCheck, FailedURL: "https://ci.example/failed/7"}},
		Review: &FactoryReport{Outcome: "complete", HeadSHA: "head", Findings: []ReviewFinding{{Title: "rename it", Severity: "should-fix"}}},
	}}
	i.Effects = []FactoryEffect{{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}
	e := factoryNext(&i, "implement", "implementer", 2, now)
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt, "CI failure build") {
		t.Fatalf("the repair prompt names a flake the re-run cleared:\n%s", prompt)
	}
	if i.Rounds[0].Flaky[0].FailedURL != "https://ci.example/failed/7" {
		t.Fatalf("the flaky record lost the failed run's link: %+v", i.Rounds[0].Flaky)
	}
}

// TestFactoryRerunSecondFailureWithSameCheckIDSendsBack proves a forge that
// re-runs a check in place ends the wait when its completed failure finishes
// after the re-run was requested, rather than keeping the item in checking
// forever (design D6).
func TestFactoryRerunSecondFailureWithSameCheckIDSendsBack(t *testing.T) {
	i, published := parkedDeliveryItem(1800)
	reviewParked(t, &i, published)
	failedAt := published.Add(-time.Minute)
	obs := rerunObservation(i, "7", "https://ci.example/failed/7")
	obs.CI.Checks[0].CompletedAt = &failedAt

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "rerun" {
		t.Fatalf("derived %+v err=%v, want the check re-run", e, err)
	}
	failed := obs.CI.Checks[0]
	next := completeRerun(t, got, e, failed, published.Add(time.Minute))
	r := next.Rounds[len(next.Rounds)-1]
	if len(r.Reruns) != 1 || r.Reruns[0].RequestedAt == nil || !r.Reruns[0].RequestedAt.Equal(published.Add(time.Minute)) {
		t.Fatalf("the round did not record when the re-run was requested: %+v", r.Reruns)
	}

	// The old failed report still shows: the item keeps waiting.
	waiting, e, err := AdvanceFactory(next, obs, published.Add(2*time.Minute))
	if err != nil || e != nil || waiting.Decision != nil || waiting.State != "checking" {
		t.Fatalf("while the old report still shows: effect=%+v decision=%+v state=%s err=%v, want the item waiting in checking", e, waiting.Decision, waiting.State, err)
	}

	// Same check id, completed after the re-run was requested: the re-run's own
	// second failure sends the item back as today, and is not re-run again.
	completed := published.Add(2*time.Minute + 30*time.Second)
	second := rerunObservation(waiting, "7", "https://ci.example/failed/7")
	second.CI.Checks[0].CompletedAt = &completed
	sent, e, err := AdvanceFactory(waiting, second, published.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if sent.Decision != nil {
		t.Fatalf("a same-id second failure raised a decision: %+v", sent.Decision)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("a same-id second failure derived %+v, want the implementer sent back as today", e)
	}
	if len(sent.Rounds[len(sent.Rounds)-1].Reruns) != 1 {
		t.Fatalf("the check that was itself a re-run was recorded for another re-run: %+v", sent.Rounds[len(sent.Rounds)-1].Reruns)
	}
}

// TestFactoryRerunWaitEndsAfterTheChecksWaitBudget proves a same-id re-run whose
// forge never reports a new completion cannot hold the item forever: past the
// checks-wait budget the wait ends and the item is sent back as today (design
// D6).
func TestFactoryRerunWaitEndsAfterTheChecksWaitBudget(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := rerunObservation(i, "7", "https://ci.example/failed/7")

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "rerun" {
		t.Fatalf("derived %+v err=%v, want the check re-run", e, err)
	}
	next := completeRerun(t, got, e, obs.CI.Checks[0], published.Add(time.Minute))

	// Within the budget, the old report still showing keeps the wait.
	waiting, e, err := AdvanceFactory(next, obs, published.Add(2*time.Minute))
	if err != nil || e != nil || waiting.Decision != nil || waiting.State != "checking" {
		t.Fatalf("inside the budget: effect=%+v decision=%+v state=%s err=%v, want the item waiting", e, waiting.Decision, waiting.State, err)
	}
	// Past it, the wait ends and the item goes back as today.
	sent, e, err := AdvanceFactory(waiting, obs, published.Add(2*time.Minute+time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if sent.Decision != nil {
		t.Fatalf("an expired re-run wait raised a decision: %+v", sent.Decision)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("past the wait budget derived %+v, want the implementer sent back as today", e)
	}
	if len(sent.Rounds[len(sent.Rounds)-1].Reruns) != 1 {
		t.Fatalf("the expired check was recorded for another re-run: %+v", sent.Rounds[len(sent.Rounds)-1].Reruns)
	}
}

// TestFactoryRerunJournalledWithoutRequestedAtEndsWait proves a re-run journalled
// before RequestedAt existed cannot hold the item in checking forever on a
// same-id forge: the untimed wait ends and the item is sent back as today.
func TestFactoryRerunJournalledWithoutRequestedAtEndsWait(t *testing.T) {
	i, published := parkedDeliveryItem(1800)
	reviewParked(t, &i, published)
	obs := rerunObservation(i, "7", "https://ci.example/failed/7")

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "rerun" {
		t.Fatalf("derived %+v err=%v, want the check re-run", e, err)
	}
	next := completeRerun(t, got, e, obs.CI.Checks[0], published.Add(time.Minute))
	// A record replayed from a journal written before RequestedAt existed.
	next.Rounds[len(next.Rounds)-1].Reruns[0].RequestedAt = nil

	sent, e, err := AdvanceFactory(next, obs, published.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if sent.Decision != nil {
		t.Fatalf("an untimed re-run wait raised a decision: %+v", sent.Decision)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("an untimed re-run wait derived %+v, want the implementer sent back as today", e)
	}
	if len(sent.Rounds[len(sent.Rounds)-1].Reruns) != 1 {
		t.Fatalf("the untimed check was recorded for another re-run: %+v", sent.Rounds[len(sent.Rounds)-1].Reruns)
	}
}

// TestFactoryRerunCheckUnsupportedIsNotRetried proves a skipped re-run is not
// attempted again: the controller sees the recorded skip and sends the item back.
func TestFactoryRerunCheckUnsupportedIsNotRetried(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := rerunObservation(i, "7", "https://ci.example/failed/7")
	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "rerun" {
		t.Fatalf("derived %+v err=%v, want the check re-run", e, err)
	}
	failed := obs.CI.Checks[0]
	next, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Reruns: []FactoryCheckRerun{{
		Key: failed.Key, FailedID: failed.ID, FailedURL: failed.URL, Skipped: true,
	}}}, published.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	sent, e, err := AdvanceFactory(next, obs, published.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("a skipped re-run derived %+v, want the implementer sent back as today", e)
	}
	if len(sent.Rounds[len(sent.Rounds)-1].Reruns) != 1 {
		t.Fatalf("the skipped re-run was queued again: %+v", sent.Rounds[len(sent.Rounds)-1].Reruns)
	}
}

var _ = errors.Is
var _ = contract.FactoryRound{}

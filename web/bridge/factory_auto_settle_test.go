package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// autoSettleEffects observes the fixed observation and counts every observe and
// execute call, so a test can prove the pass neither repeats a check nor
// dispatches anything.
type autoSettleEffects struct {
	mu          sync.Mutex
	observation FactoryObservation
	observeErr  error
	observes    int
	executes    int
}

func (f *autoSettleEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.observes++
	return f.observation, f.observeErr
}

func (f *autoSettleEffects) Execute(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.executes++
	return FactoryOutcome{}, errors.New("auto settle must not dispatch an effect")
}

func (f *autoSettleEffects) observed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.observes
}

func (f *autoSettleEffects) executed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.executes
}

// autoSettleFixture is one item parked on a recovery decision with an
// uncertain publish effect, under a controller whose clock a test moves.
type autoSettleFixture struct {
	t     *testing.T
	store *FactoryStore
	ctl   *FactoryController
	fx    *autoSettleEffects
	item  FactoryItem
	now   time.Time
}

func newAutoSettleFixture(t *testing.T, reason string, obs FactoryObservation) *autoSettleFixture {
	t.Helper()
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	req := factoryReq()
	req.Config.TargetBranch = "main"
	created, err := store.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.Update(created.ID, "recovery", created.Version, json.RawMessage(`{"recovery":true}`), func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Effects = []FactoryEffect{{
			ID: "publish-1", Kind: "publish", Status: "uncertain",
			ExpectedHead: "old", CreatedAt: now,
		}}
		factoryDecision(dst, "recovery", reason, now)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	fx := &autoSettleEffects{observation: obs}
	f := &autoSettleFixture{t: t, store: store, fx: fx, item: item, now: now}
	f.ctl = NewFactoryController(store, fx, func() time.Time { return f.now })
	return f
}

func (f *autoSettleFixture) current() FactoryItem {
	f.t.Helper()
	i, err := f.store.Get(f.item.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return i
}

func (f *autoSettleFixture) settle(at time.Time) error {
	f.now = at
	return f.ctl.autoSettleRecoveries(context.Background())
}

// reconcilablePublish is the observation that proves an uncertain publish
// landed: a clean checkout at the pushed head whose remote branch holds it.
func reconcilablePublish() FactoryObservation {
	return FactoryObservation{HeadSHA: "new", TreeSHA: "tree", RemoteHead: "new"}
}

// TestAutoSettleReconcilesOnceAfterDelay: a recovery decision is not touched
// at 10 seconds, and at 31 seconds the factory reconciles it itself, clears the
// decision and journals one automatic attempt.
func TestAutoSettleReconcilesOnceAfterDelay(t *testing.T) {
	f := newAutoSettleFixture(t, "publish outcome or worker ownership unconfirmed", reconcilablePublish())

	if err := f.settle(f.now.Add(10 * time.Second)); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	early := f.current()
	if early.Decision == nil {
		t.Fatal("the decision cleared before the 30 second delay")
	}
	if entries := recommendationHistory(early, factoryAutoReconcileKind); len(entries) != 0 {
		t.Fatalf("the factory checked again after only 10s: %+v", entries)
	}
	if f.fx.observed() != 0 {
		t.Fatalf("the effects were observed before the delay: %d calls", f.fx.observed())
	}

	if err := f.settle(f.now.Add(31 * time.Second)); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	settled := f.current()
	if settled.Decision != nil {
		t.Fatalf("the decision did not clear: %+v", settled.Decision)
	}
	if settled.State != "checking" {
		t.Fatalf("state = %s, want checking, the state a confirmed publish leaves", settled.State)
	}
	if settled.Effects[0].Status != "completed" || settled.Effects[0].Outcome == nil || settled.Effects[0].Outcome.Error != "" {
		t.Fatalf("the publish did not settle: %+v", settled.Effects[0])
	}
	entries := recommendationHistory(settled, factoryAutoReconcileKind)
	if len(entries) != 1 {
		t.Fatalf("automatic checks = %d, want 1: %+v", len(entries), settled.History)
	}
	if !entries[0].Auto {
		t.Fatalf("the automatic check is not marked auto: %+v", entries[0])
	}
	if entries[0].EffectID != "publish-1" {
		t.Fatalf("the automatic check does not name the effect: %+v", entries[0])
	}
	if f.fx.executed() != 0 {
		t.Fatalf("the pass dispatched an effect: %d calls", f.fx.executed())
	}
}

// TestAutoSettleUnprovableKeepsDecisionWithNote: when the observation cannot
// prove the outcome, the recovery decision stays and its reason says the factory
// checked again automatically at the time it did.
func TestAutoSettleUnprovableKeepsDecisionWithNote(t *testing.T) {
	f := newAutoSettleFixture(t, "publish outcome or worker ownership unconfirmed", FactoryObservation{Error: "boom"})
	at := f.now.Add(31 * time.Second)

	if err := f.settle(at); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	got := f.current()
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("decision = %+v, want the recovery decision to stand", got.Decision)
	}
	prefix := "Checked again automatically at " + at.Format(time.RFC3339) + ": "
	if !strings.HasPrefix(got.Decision.Reason, prefix) {
		t.Fatalf("decision reason = %q, want it to start %q", got.Decision.Reason, prefix)
	}
	if !strings.Contains(got.Decision.Reason, "boom") {
		t.Fatalf("decision reason = %q, want it to keep the cause", got.Decision.Reason)
	}
	if got.Effects[0].Status != "uncertain" {
		t.Fatalf("the unproved effect was settled: %+v", got.Effects[0])
	}
	entries := recommendationHistory(got, factoryAutoReconcileKind)
	if len(entries) != 1 || !entries[0].Auto {
		t.Fatalf("automatic checks = %+v, want one marked auto", entries)
	}
}

// TestAutoSettleNeverRepeatsForSameEffect: the automatic check runs once per
// effect, across later ticks and across a controller restart over the same store.
func TestAutoSettleNeverRepeatsForSameEffect(t *testing.T) {
	f := newAutoSettleFixture(t, "publish outcome or worker ownership unconfirmed", FactoryObservation{Error: "boom"})

	if err := f.settle(f.now.Add(31 * time.Second)); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	if entries := recommendationHistory(f.current(), factoryAutoReconcileKind); len(entries) != 1 {
		t.Fatalf("automatic checks after the first pass = %d, want 1", len(entries))
	}
	observed := f.fx.observed()
	for _, elapsed := range []time.Duration{40 * time.Second, 50 * time.Second} {
		if err := f.settle(f.now.Add(elapsed)); err != nil {
			t.Fatalf("the pass failed: %v", err)
		}
		if entries := recommendationHistory(f.current(), factoryAutoReconcileKind); len(entries) != 1 {
			t.Fatalf("automatic checks after a further tick = %d, want 1", len(entries))
		}
		if got := f.fx.observed(); got != observed {
			t.Fatalf("a later tick reconciled the same effect again: %d observes, want %d", got, observed)
		}
	}

	// A new controller over the same store must not repeat the check either.
	restarted := NewFactoryController(f.store, f.fx, func() time.Time { return f.now })
	f.now = f.now.Add(time.Minute)
	if err := restarted.autoSettleRecoveries(context.Background()); err != nil {
		t.Fatalf("the restarted pass failed: %v", err)
	}
	if entries := recommendationHistory(f.current(), factoryAutoReconcileKind); len(entries) != 1 {
		t.Fatalf("automatic checks after a restart = %d, want 1", len(entries))
	}
	if got := f.fx.observed(); got != observed {
		t.Fatalf("a restart reconciled the same effect again: %d observes, want %d", got, observed)
	}
}

// TestAutoSettleSkipsShutdown: the shutdown path's recovery decision is settled
// by the restart recovery after the next start and is never checked here.
func TestAutoSettleSkipsShutdown(t *testing.T) {
	f := newAutoSettleFixture(t, "factory effect outcome uncertain: "+factoryShutdownUnconfirmed, reconcilablePublish())
	before := f.current().Decision

	if err := f.settle(f.now.Add(time.Hour)); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	after := f.current()
	if after.Decision == nil || after.Decision.ID != before.ID {
		t.Fatalf("the shutdown decision was touched: %+v", after.Decision)
	}
	if entries := recommendationHistory(after, factoryAutoReconcileKind); len(entries) != 0 {
		t.Fatalf("the factory checked a shutdown decision again: %+v", entries)
	}
	if f.fx.observed() != 0 {
		t.Fatalf("the effects were observed for a shutdown decision: %d calls", f.fx.observed())
	}
}

// TestAutoSettleOffBySetting: a project that turns the setting off keeps its
// recovery decisions waiting for a person.
func TestAutoSettleOffBySetting(t *testing.T) {
	f := newAutoSettleFixture(t, "publish outcome or worker ownership unconfirmed", reconcilablePublish())
	off := false
	f.ctl.projectSettings = func(string) (ProjectSettings, bool) {
		return ProjectSettings{FactoryDefaults: &FactoryDefaults{AutoSettle: &off}}, true
	}
	before := f.current().Decision

	if err := f.settle(f.now.Add(31 * time.Second)); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	after := f.current()
	if after.Decision == nil || after.Decision.ID != before.ID {
		t.Fatalf("the decision changed with the setting off: %+v", after.Decision)
	}
	if entries := recommendationHistory(after, factoryAutoReconcileKind); len(entries) != 0 {
		t.Fatalf("the factory checked again with the setting off: %+v", entries)
	}
	if f.fx.observed() != 0 {
		t.Fatalf("the effects were observed with the setting off: %d calls", f.fx.observed())
	}
}

// newOldLimitFixture journals an item an older build left in recovering on a
// recovery decision whose reason is the forge error's own sentence, with no
// effect at all.
func newOldLimitFixture(t *testing.T, reason string, observeErr error) *autoSettleFixture {
	t.Helper()
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	req := factoryReq()
	req.Config.TargetBranch = "main"
	created, err := store.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.Update(created.ID, "old-recovery", created.Version, json.RawMessage(`{"old":true}`), func(dst *FactoryItem) error {
		factoryDecision(dst, "recovery", reason, now)
		dst.State = "recovering"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	fx := &autoSettleEffects{observeErr: observeErr}
	f := &autoSettleFixture{t: t, store: store, fx: fx, item: item, now: now}
	f.ctl = NewFactoryController(store, fx, func() time.Time { return f.now })
	return f
}

// TestAnOldRateLimitRecoveryClearsItself: a recovery decision an older build
// raised for a rate limit or outage clears itself once the forge answers.
func TestAnOldRateLimitRecoveryClearsItself(t *testing.T) {
	reasons := []string{
		"forge API returned 403: API rate limit exceeded for user ID 1.",
		"forge API returned 403: You have exceeded a secondary Rate Limit.",
		"forge API returned 429: Too Many Requests",
		"forge API returned 500: Internal Server Error",
		"forge API returned 503: Service Unavailable",
	}
	for _, reason := range reasons {
		t.Run(reason, func(t *testing.T) {
			f := newOldLimitFixture(t, reason, nil)
			if err := f.settle(f.now.Add(time.Second)); err != nil {
				t.Fatalf("the pass failed: %v", err)
			}
			got := f.current()
			if got.Decision != nil {
				t.Fatalf("the old rate-limit decision did not clear: %+v", got.Decision)
			}
			if got.State != "queued" {
				t.Fatalf("state = %q, want queued", got.State)
			}
			entries := recommendationHistory(got, factoryAutoReconcileKind)
			if len(entries) != 1 || !entries[0].Auto {
				t.Fatalf("automatic checks = %+v, want one marked auto", entries)
			}
		})
	}
}

// TestItIsNotCheckedWhilePaused: an old rate-limit recovery is not checked
// against the forge while a pause is in force.
func TestItIsNotCheckedWhilePaused(t *testing.T) {
	f := newOldLimitFixture(t, "forge API returned 403: API rate limit exceeded", nil)
	pause := f.now.Add(10 * time.Minute)
	f.ctl.obsMu.Lock()
	f.ctl.obs.pauseUntil = pause
	f.ctl.obsMu.Unlock()

	if err := f.settle(f.now.Add(time.Minute)); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	got := f.current()
	if got.Decision == nil {
		t.Fatal("the decision was checked while the forge was paused")
	}
	if entries := recommendationHistory(got, factoryAutoReconcileKind); len(entries) != 0 {
		t.Fatalf("automatic checks while paused: %+v", entries)
	}
	if f.fx.observed() != 0 {
		t.Fatalf("the forge was observed while paused: %d calls", f.fx.observed())
	}
}

// TestItIsCheckedAtMostOnceInFiveMinutes: an old rate-limit recovery is checked
// again, at most once in five minutes for one item.
func TestItIsCheckedAtMostOnceInFiveMinutes(t *testing.T) {
	f := newOldLimitFixture(t, "forge API returned 429: Too Many Requests", &forgeAPIError{statusCode: 429, message: "rate limit"})
	if err := f.settle(f.now.Add(time.Second)); err != nil {
		t.Fatalf("first pass failed: %v", err)
	}
	if entries := recommendationHistory(f.current(), factoryAutoReconcileKind); len(entries) != 1 {
		t.Fatalf("automatic checks after the first pass = %d, want 1", len(entries))
	}
	observed := f.fx.observed()
	if err := f.settle(f.now.Add(2 * time.Minute)); err != nil {
		t.Fatalf("second pass failed: %v", err)
	}
	if entries := recommendationHistory(f.current(), factoryAutoReconcileKind); len(entries) != 1 {
		t.Fatalf("automatic checks after two minutes = %d, want 1", len(entries))
	}
	if got := f.fx.observed(); got != observed {
		t.Fatalf("the item was checked again within five minutes: %d observes, want %d", got, observed)
	}
	if err := f.settle(f.now.Add(5*time.Minute + 2*time.Second)); err != nil {
		t.Fatalf("third pass failed: %v", err)
	}
	if entries := recommendationHistory(f.current(), factoryAutoReconcileKind); len(entries) != 2 {
		t.Fatalf("automatic checks after five minutes = %d, want 2", len(entries))
	}
	if got := f.fx.observed(); got != observed+1 {
		t.Fatalf("the item was not checked again after five minutes: %d observes, want %d", got, observed+1)
	}
	got := f.current()
	if got.Decision == nil || !strings.HasPrefix(got.Decision.Reason, "forge API returned 429: ") {
		t.Fatalf("the old decision's reason changed: %+v", got.Decision)
	}
}

// TestAnOrdinary403IsLeftForAPerson: a 403 that is not a rate limit, and any
// other reason, is left for a person exactly as before.
func TestAnOrdinary403IsLeftForAPerson(t *testing.T) {
	f := newOldLimitFixture(t, "forge API returned 403: Resource not accessible by integration", nil)
	if err := f.settle(f.now.Add(time.Minute)); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	got := f.current()
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("an ordinary 403 was not left for a person: %+v", got.Decision)
	}
	if entries := recommendationHistory(got, factoryAutoReconcileKind); len(entries) != 0 {
		t.Fatalf("automatic checks on an ordinary 403: %+v", entries)
	}
	if f.fx.observed() != 0 {
		t.Fatalf("the forge was observed for an ordinary 403: %d calls", f.fx.observed())
	}
}

// TestStallRetryEventIsAuto: a provider stall re-dispatches the same step and
// journals the retry for a person's sake, so its history event is marked auto.
func TestStallRetryEventIsAuto(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	created, err := store.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.Update(created.ID, "stall", created.Version, json.RawMessage(`{"stall":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Effects = []FactoryEffect{{
			ID: "implement-1", Kind: "implement", Status: "dispatched",
			WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, CreatedAt: now,
		}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(store, nil, func() time.Time { return now })
	if err := c.settleStreamStalled(item, item.Effects[0], "the provider stream stalled", ""); err != nil {
		t.Fatalf("the stall did not settle: %v", err)
	}
	got, err := store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range got.History {
		if ev.Kind != "stall_retry" {
			continue
		}
		found = true
		if !ev.Auto {
			t.Fatalf("stall_retry is not marked auto: %+v", ev)
		}
	}
	if !found {
		t.Fatalf("no stall_retry event was journalled: %+v", got.History)
	}
}

// TestNeedConflictResolvedEventIsAuto: once every need merged, the factory
// withdraws the need_conflict question itself and marks the event auto.
func TestNeedConflictResolvedEventIsAuto(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	dependent := f.queue("dependent", first.ID, second.ID)
	first = f.ready(first, f.branch(first, "docs/notes.md", "the first need\n"))
	second = f.ready(second, f.branch(second, "docs/notes.md", "the second need\n"))
	asked := f.schedule(dependent)
	if asked.Decision == nil || asked.Decision.Kind != "need_conflict" {
		t.Fatalf("conflicting needs raised no need_conflict decision: %+v", asked.Decision)
	}
	first = f.merged(first, first.PRs[0].HeadSHA)
	second = f.merged(second, second.PRs[0].HeadSHA)
	resolved := f.schedule(asked)
	found := false
	for _, ev := range resolved.History {
		if ev.Kind != "need_conflict_resolved" {
			continue
		}
		found = true
		if !ev.Auto {
			t.Fatalf("need_conflict_resolved is not marked auto: %+v", ev)
		}
	}
	if !found {
		t.Fatalf("no need_conflict_resolved event was journalled: %+v", resolved.History)
	}
}

// TestSelfResolvingStopEventsAreAuto: waiting on a need the factory still owns
// and retrying the stack when it merges are actions the factory takes in place
// of a person, so both history events are marked auto.
func TestSelfResolvingStopEventsAreAuto(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	firstHead := f.branch(first, "docs/first.md", "the first need\n")
	secondHead := f.branch(second, "docs/second.md", "the second need\n")
	first = f.ready(first, firstHead)
	second = f.ready(second, secondHead)
	first = needConflictWaitState(t, f, first, "implementing")
	second = needConflictWaitState(t, f, second, "reviewing")
	dependent := f.queue("dependent", first.ID, second.ID)
	dependent = needConflictWaitItem(t, f, dependent, []FactoryItem{first, second}, []string{firstHead, secondHead})

	waited, err := completeFactoryEffectWithView(dependent, "stack-2", FactoryOutcome{
		EffectID: "stack-2", Confirmed: true, Error: "conflict", StackConflict: []string{firstHead, secondHead},
	}, f.now, needConflictWaitView(f))
	if err != nil {
		t.Fatal(err)
	}
	assertAuto := func(item FactoryItem, kind string) {
		t.Helper()
		for _, ev := range item.History {
			if ev.Kind != kind {
				continue
			}
			if !ev.Auto {
				t.Fatalf("%s is not marked auto: %+v", kind, ev)
			}
			return
		}
		t.Fatalf("no %s event was journalled: %+v", kind, item.History)
	}
	assertAuto(waited, "need_conflict_waiting")

	saved, err := f.store.Update(waited.ID, "save-wait", waited.Version, json.RawMessage(`{"saved":true}`), func(dst *FactoryItem) error {
		*dst = waited
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	first = f.merged(first, firstHead)
	second = f.merged(second, secondHead)
	stacked := f.schedule(saved)
	assertAuto(stacked, "need_conflict_retry")
}

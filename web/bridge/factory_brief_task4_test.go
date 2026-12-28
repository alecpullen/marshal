package bridge

import (
	"strings"
	"testing"
	"time"
)

func briefPendingDecision(id, question, oldAnswer, newAnswer string, at time.Time) FactoryBriefDecision {
	return FactoryBriefDecision{
		ID: id, Question: question, Answer: oldAnswer,
		Change: &FactoryBriefChange{Answer: newAnswer, At: at},
	}
}

func (fx *threadFollowFixture) seedBriefItem(t *testing.T, threadID, title string, decisions []FactoryBriefDecision, at time.Time) FactoryItem {
	t.Helper()
	return fx.seedFollowItem(t, threadID, title, "draft", nil, at, func(i *FactoryItem) {
		i.Draft.Brief = &FactoryBrief{Problem: "the plan rests on a changed answer", Decisions: decisions}
	})
}

func TestAssumptionChangeWakesItsThread(t *testing.T) {
	fx := newThreadFollowFixture(t)
	ctx := ctlContext(t)
	rec := fx.makeThread(t)
	at := fx.now.Add(-2 * time.Minute)
	fx.seedBriefItem(t, rec.ID, "Plan 1 item",
		[]FactoryBriefDecision{briefPendingDecision("layout", "How should it look?", "Compact", "Roomier", at)}, at)

	fx.srv.threadFollowPass(ctx, fx.now)
	calls := fx.waitPrompts(t, rec, 1)
	text := promptText(t, calls[0])
	for _, want := range []string{
		"How should it look?", "Roomier", "Compact",
		"A kind of assumption_changed is different", "Do not call thread_answer for it",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("prompt text lacks %q:\n%s", want, text)
		}
	}
}

func TestAssumptionChangesGatherIntoOneTurn(t *testing.T) {
	fx := newThreadFollowFixture(t)
	ctx := ctlContext(t)
	rec := fx.makeThread(t)
	first := fx.now.Add(-40 * time.Second)
	second := fx.now.Add(-10 * time.Second)
	fx.seedBriefItem(t, rec.ID, "Plan 1 item", []FactoryBriefDecision{
		briefPendingDecision("layout", "How should it look?", "Compact", "Roomier", first),
		briefPendingDecision("save", "Should it remember?", "No", "Yes", second),
	}, fx.now.Add(-2*time.Minute))

	// The newest change is still inside the gather window, so the pass waits.
	fx.srv.threadFollowPass(ctx, fx.now)
	fx.noMorePrompts(t, rec, 0)

	fx.advanceNow(25 * time.Second)
	fx.srv.threadFollowPass(ctx, fx.now)
	calls := fx.waitPrompts(t, rec, 1)
	text := promptText(t, calls[0])
	for _, want := range []string{"How should it look?", "Roomier", "Should it remember?", "Yes"} {
		if !strings.Contains(text, want) {
			t.Errorf("prompt text lacks %q:\n%s", want, text)
		}
	}
	fx.noMorePrompts(t, rec, 1)
}

func TestAssumptionChangeWakesOnce(t *testing.T) {
	fx := newThreadFollowFixture(t)
	ctx := ctlContext(t)
	rec := fx.makeThread(t)
	at := fx.now.Add(-2 * time.Minute)
	item := fx.seedBriefItem(t, rec.ID, "Plan 1 item",
		[]FactoryBriefDecision{briefPendingDecision("layout", "How should it look?", "Compact", "Roomier", at)}, at)

	fx.srv.threadFollowPass(ctx, fx.now)
	fx.waitPrompts(t, rec, 1)
	waitFor(t, 5*time.Second, "the update to clear", func() bool {
		_, ok, _ := fx.store().Pending(rec.ID)
		return !ok
	})
	fx.advanceNow(5 * time.Minute)
	fx.srv.threadFollowPass(ctx, fx.now)
	fx.noMorePrompts(t, rec, 1)

	// A different new answer is a different change, so it wakes the thread again.
	later := fx.now.Add(-2 * time.Minute)
	if _, err := fx.factoryStore.Update(item.ID, "brief-change-2", item.Version, []byte(`{"kind":"change_decision"}`), func(i *FactoryItem) error {
		i.Draft.Brief.Decisions[0].Change = &FactoryBriefChange{Answer: "Wider", At: later}
		return nil
	}, fx.now); err != nil {
		t.Fatal(err)
	}
	fx.advanceNow(2 * time.Minute)
	fx.srv.threadFollowPass(ctx, fx.now)
	fx.waitPrompts(t, rec, 2)
}

func TestAssumptionChangeIsNotHandedBack(t *testing.T) {
	fx := newThreadFollowFixture(t)
	rec := fx.makeThread(t)
	if _, err := fx.store().Update(rec.ID, func(r *threadRecord) bool {
		r.Closed = true
		return true
	}); err != nil {
		t.Fatal(err)
	}
	at := fx.now.Add(-2 * time.Minute)
	item := fx.seedBriefItem(t, rec.ID, "Plan 1 item",
		[]FactoryBriefDecision{briefPendingDecision("layout", "How should it look?", "Compact", "Roomier", at)}, at)
	if item.Decision != nil {
		t.Fatalf("seeded item carries a decision: %+v", item.Decision)
	}
	if handed := fx.srv.threadHandBacks(); len(handed) != 0 {
		t.Fatalf("assumption change handed back: %+v", handed)
	}
}

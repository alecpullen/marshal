package bridge

import (
	"context"
	"testing"
	"time"
)

// TestFactoryCIWaitIsCountedFromTheHeadJustPushed reproduces the live items
// that were asked about at once: a restack published a rebased head and the
// implementer parked, but the wait was counted from the publish of a round hours
// earlier, so the allowance was already spent when the checks of the new head
// had not started.
func TestFactoryCIWaitIsCountedFromTheHeadJustPushed(t *testing.T) {
	i, published := parkedDeliveryItem(1800)
	restacked := published.Add(3 * time.Hour)
	i.Effects = append(i.Effects[:2:2],
		FactoryEffect{ID: "restack", Kind: "restack", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, CreatedAt: restacked, Outcome: &FactoryOutcome{EffectID: "restack", Confirmed: true, HeadSHA: "head", TreeSHA: "tree", BaseSHA: "base"}},
		i.Effects[2],
	)
	got, e, err := AdvanceFactory(i, waitingObservation(i, "clean", ""), restacked.Add(10*time.Second))
	if err != nil || e != nil || got.Decision != nil || factoryHistoryHas(got, factoryEventCIWait) {
		t.Fatalf("seconds after a restack: effect=%+v decision=%+v history=%+v err=%v, want the wait to have only begun", e, got.Decision, got.History, err)
	}
}

// TestFactoryCIWaitIsNotAQuestionAndEndsByItself proves a long wait for checks
// is the factory's own: it is said once in the journal, no decision asks a
// person, and the checks finishing — green or red — moves the item on without
// anyone pressing anything.
func TestFactoryCIWaitIsNotAQuestionAndEndsByItself(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	now := published.Add(time.Hour)
	pending := waitingObservation(i, "clean", "")
	pending.CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "head", Status: "in_progress"}}}

	got, e, err := AdvanceFactory(i, pending, now)
	if err != nil || e != nil || got.Decision != nil || got.State != "checking" {
		t.Fatalf("a long wait: effect=%+v decision=%+v state=%s err=%v", e, got.Decision, got.State, err)
	}
	waits := 0
	for _, ev := range got.History {
		if ev.Kind == factoryEventCIWait {
			waits++
		}
	}
	if waits != 1 {
		t.Fatalf("the long wait was journalled %d times, want once", waits)
	}
	again, _, _ := AdvanceFactory(got, pending, now.Add(time.Minute))
	for _, ev := range again.History {
		if ev.Kind == factoryEventCIWait {
			waits--
		}
	}
	if waits != 0 {
		t.Fatalf("a wait that goes on was journalled again")
	}

	for name, conclusion := range map[string]string{"green": "success", "red": "failure"} {
		t.Run(name, func(t *testing.T) {
			done := pending
			done.CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: conclusion}}}
			next, e, err := AdvanceFactory(got, done, now.Add(2*time.Minute))
			if err != nil || e == nil || next.Decision != nil {
				t.Fatalf("checks finished %s: effect=%+v decision=%+v err=%v", name, e, next.Decision, err)
			}
			if e.Kind != "spawn" || e.WorkerRole != "reviewer" {
				t.Fatalf("checks finished %s and the item derived %+v, want the review the round goes to next", name, e)
			}
			if name == "red" {
				// The review of a round whose checks failed carries them into the
				// repair round, exactly as any failing round's does.
				ci := next.Rounds[len(next.Rounds)-1].CI
				if ci == nil || ci.Checks[0].Conclusion != "failure" {
					t.Fatalf("the round does not hold the failing checks: %+v", ci)
				}
			}
		})
	}
}

// TestFactoryStandingCIWaitDecisionResumesWhenTheForgeAnswers reproduces the two
// live items that stood at a ci_wait decision for an hour while GitHub finished
// their checks: a journal that holds the decision is resumed by the scheduler's
// own read of the forge, not by a person, and goes where the finished checks
// lead.
func TestFactoryStandingCIWaitDecisionResumesWhenTheForgeAnswers(t *testing.T) {
	now := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	for name, conclusion := range map[string]string{"green": "success", "red": "failure"} {
		t.Run(name, func(t *testing.T) {
			s, base := batchJournal(t, now)
			parked, published := parkedDeliveryItem(60)
			item, err := s.Update(base.ID, "ci-wait", base.Version, []byte(`{"seed":true}`), func(dst *FactoryItem) error {
				dst.Branch = parked.Branch
				dst.PRs = parked.PRs
				dst.Rounds, dst.Workers = parked.Rounds, parked.Workers
				dst.Effects = parked.Effects
				for n := range dst.Effects {
					dst.Effects[n].ID = dst.ID + "-seed-" + dst.Effects[n].ID
					if dst.Effects[n].Worker != nil {
						w := *dst.Effects[n].Worker
						dst.Effects[n].Worker = &w
					}
				}
				dst.Grants = parked.Grants
				dst.Rounds[0].CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "head", Status: "in_progress"}}}
				factoryDecision(dst, "ci_wait", "required checks are still pending", published)
				return nil
			}, now)
			if err != nil {
				t.Fatal(err)
			}
			obs := waitingObservation(item, "clean", "")
			obs.CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: conclusion}}}
			f := &loopEffects{store: s, observation: obs}
			c := NewFactoryController(s, f, func() time.Time { return now })
			c.admitAfterRecovery()
			if err := c.tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			saved := currentItem(t, s, item.ID)
			if saved.Decision != nil || saved.State == "needs_input" {
				t.Fatalf("the ci_wait decision still stands after the forge answered: state=%s decision=%+v", saved.State, saved.Decision)
			}
			if !factoryHistoryHas(saved, "ci_wait_cleared") {
				t.Fatalf("the resume is not in the journal: %+v", saved.History)
			}
			last := factoryLastEffect(saved)
			if last == nil || last.Kind != "spawn" || last.WorkerRole != "reviewer" {
				t.Fatalf("checks finished %s and the item holds %+v, want the review", name, last)
			}
			if got := saved.Rounds[len(saved.Rounds)-1].CI; got == nil || got.Checks[0].Conclusion != conclusion {
				t.Fatalf("the round still holds the snapshot that was pending: %+v", got)
			}
		})
	}
}

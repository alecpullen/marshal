package bridge

import (
	"fmt"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// factoryApplySetReview records a person's choice whether the review is
// skipped when the plan was followed and the checks pass. Only a person may
// make the choice: a client or a session is an agent, and an agent may only
// suggest it in its plan.
func factoryApplySetReview(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error {
	if c.Review == nil {
		return fmt.Errorf("%w: a set_review command needs a review choice", ErrFactoryConflict)
	}
	if p.authorized() {
		return fmt.Errorf("%w: only a person may choose whether the review is skipped", ErrFactoryConflict)
	}
	switch i.State {
	case "ready", "merged", "closed", "discarded":
		return fmt.Errorf("%w: the item is %s, so its review choice cannot change", ErrFactoryConflict, i.State)
	}
	want := c.Review.SkipIfClean
	if i.ReviewChoice != nil && i.ReviewChoice.SkipIfClean == want {
		return nil
	}
	choice := &FactoryReviewChoice{SkipIfClean: want, By: p.journalledActor(), At: now}
	i.ReviewChoice = choice
	if !want && len(i.Rounds) > 0 {
		// Turning the choice off clears the skip the newest round records, so
		// a round it already skipped is judged again if it is still there.
		i.Rounds[len(i.Rounds)-1].ReviewSkip = nil
	}
	message := "skip the review if everything passes"
	if !want {
		message = "review every round"
	}
	i.History = append(i.History, p.event("review_choice", message, "", now))
	return nil
}

// factoryRoundHasPassedCheck reports whether the round's CI evidence for its own
// head holds at least one passed check.
func factoryRoundHasPassedCheck(r FactoryRound) bool {
	if r.CI == nil || r.CI.HeadSHA == "" || r.CI.HeadSHA != r.HeadSHA {
		return false
	}
	for _, c := range r.CI.Checks {
		if c.SHA != "" && c.SHA != r.HeadSHA {
			continue
		}
		if c.Status == "completed" && c.Conclusion == "success" {
			return true
		}
	}
	return false
}

// factoryReviewSkipBlocked answers why the review must run anyway, in plain
// words, or "" when every condition the choice asks for holds on this head. It
// reads the plan in force, the steps, the plan evidence taken at this head, what
// every round under the current approval says about following the plan, what is
// left for a person, and whether the factory saw a check pass on this head. A
// check still waiting is not yet a reason.
func factoryReviewSkipBlocked(i FactoryItem, r FactoryRound) string {
	if !factoryRevisionCurrent(i, r.ApprovalRevision) {
		// A round whose approval is no longer current is judged and made ready
		// only under a current one: its evidence and plan match were taken
		// against the plan that stood before.
		return "the approval changed"
	}
	for _, rr := range i.Rounds {
		if rr.Review != nil || rr.CarriedReviewFrom != "" {
			return "an earlier round was reviewed"
		}
	}
	plan, _ := factoryItemPlan(i)
	steps := factoryPlanSteps(plan)
	if len(steps) == 0 {
		return "the plan has no numbered steps"
	}
	states := factoryStepStates(i, steps, nil)
	for n, st := range states {
		if st.State != contract.FactoryOverviewStepDone {
			return fmt.Sprintf("step %d is %s", steps[n].Number, st.State)
		}
	}
	if len(i.LeftForPerson) > 0 {
		return "something is left for a person: " + i.LeftForPerson[0]
	}
	for _, rr := range i.Rounds {
		if !factoryRevisionCurrent(i, rr.ApprovalRevision) || rr.Implementation == nil {
			continue
		}
		if rr.Implementation.PlanMatch == nil {
			return "the builder did not say whether it followed the plan"
		}
		if len(rr.Implementation.PlanMatch.Differences) > 0 {
			return "the builder differed from the plan: " + rr.Implementation.PlanMatch.Differences[0]
		}
	}
	ev := r.PlanEvidence
	if ev == nil || ev.HeadSHA == "" || ev.HeadSHA != r.HeadSHA {
		return "the factory has not seen this head against the plan"
	}
	if len(ev.Unplanned) > 0 {
		return "`" + ev.Unplanned[0] + "` is not named in the plan"
	}
	if ev.UnplannedCount > 0 {
		return "a changed file is not named in the plan"
	}
	ciState := factoryRoundCIState(i, r)
	if ciState == "waiting" {
		return ""
	}
	if factoryRoundHasPassedCheck(r) || ev.Checked {
		return ""
	}
	return "no check passed on this head"
}

// factoryNoteReviewSkipped appends one review_skipped history entry per head:
// the same head derived again does not repeat it.
func factoryNoteReviewSkipped(i *FactoryItem, head string, now time.Time) {
	if head == "" {
		return
	}
	for _, ev := range i.History {
		if ev.Kind == "review_skipped" && strings.Contains(ev.Message, head) {
			return
		}
	}
	i.History = append(i.History, FactoryEvent{At: now, Kind: "review_skipped",
		Message: "not reviewed at " + head + ", by your choice: every step done, only planned files changed, and the checks passed"})
}

// factoryNoteReviewNotSkipped appends one review_not_skipped history entry per
// head, in the daemon's words: the same head derived again does not repeat it.
func factoryNoteReviewNotSkipped(i *FactoryItem, head, reason string, now time.Time) {
	if head == "" {
		return
	}
	for _, ev := range i.History {
		if ev.Kind == "review_not_skipped" && strings.Contains(ev.Message, head) {
			return
		}
	}
	i.History = append(i.History, FactoryEvent{At: now, Kind: "review_not_skipped",
		Message: "review not skipped at " + head + ": " + reason})
}

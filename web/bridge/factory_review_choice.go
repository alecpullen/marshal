package bridge

import (
	"fmt"
	"time"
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
	message := "skip the review if everything passes"
	if !want {
		message = "review every round"
	}
	i.History = append(i.History, p.event("review_choice", message, "", now))
	return nil
}

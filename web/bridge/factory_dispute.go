package bridge

import (
	"fmt"
	"strings"
	"time"
)

// The finding dispute decision (factory finding dialogue D3): after both sides
// disagree about one finding for factoryDisputeCycles consecutive complete
// reviews of the current approval, the person chooses which side is right.
const factoryDisputeKind = "finding_dispute"
const factoryDisputeCycles = 2

// The three choices a finding_dispute decision offers.
const (
	factoryDisputeSideImplementer = "Side with the implementer"
	factoryDisputeSideReviewer    = "Side with the reviewer"
	factoryDisputeStop            = "Stop"
)

// factoryDisputeReasonMaxBytes bounds the reason the person reads.
const factoryDisputeReasonMaxBytes = 1200

// factoryFindingResponseFor is the implementer's newest response for an earlier
// finding, taken from the implementation reports journalled before the review
// effect, newest round first. It returns false when no report answers the id.
func factoryFindingResponseFor(item FactoryItem, effect FactoryEffect, id string) (FindingResponse, bool) {
	for n := len(item.Rounds) - 1; n >= 0; n-- {
		r := item.Rounds[n]
		if effect.Round > 0 && r.Number > effect.Round {
			continue
		}
		if response, ok := factoryFindingResponseIn(r, id); ok {
			return response, true
		}
	}
	return FindingResponse{}, false
}

// factoryFindingResponse is the implementer's newest response for a finding,
// across the item's implementation reports, newest round first.
func factoryFindingResponse(item FactoryItem, id string) (FindingResponse, bool) {
	for n := len(item.Rounds) - 1; n >= 0; n-- {
		if response, ok := factoryFindingResponseIn(item.Rounds[n], id); ok {
			return response, true
		}
	}
	return FindingResponse{}, false
}

// factoryVerdictUnanswered is the verdict of an earlier finding the review did
// not mention: neither fixed nor said to be unfixed. It mirrors
// acpwire.SynthesizeVerdictUnanswered.
const factoryVerdictUnanswered = "unanswered"

// factoryReviewOwesAnswersOnly reports whether the round's review would clear
// but for earlier findings it did not mention: it is complete, no finding of its
// own sends the item back, and every unresolved required finding is answered
// unanswered. A review with an answer of not fixed is never one.
func factoryReviewOwesAnswersOnly(i FactoryItem, r FactoryRound) bool {
	if r.Review == nil || r.Review.Outcome != "complete" {
		return false
	}
	repeat := factoryRoundReviewRepeat(i, r)
	for _, f := range r.Review.Findings {
		if factoryFindingSendsBack(f, repeat) {
			return false
		}
	}
	unanswered := 0
	for _, earlier := range factoryRoundRequiredAnswers(i, r) {
		if factoryFindingAnswerResolved(i, r, earlier.ID) {
			continue
		}
		answer, ok := factoryNewestFindingAnswer(r.Review.FindingAnswers, earlier.ID)
		if !ok || answer.Verdict != factoryVerdictUnanswered || answer.Fixed {
			return false
		}
		unanswered++
	}
	return unanswered > 0
}

// factoryReviewAskedAgain reports whether the review effect at index at follows
// a completed review of the same round, head and approval revision, so an
// unanswered finding is asked about once and never in a loop.
func factoryReviewAskedAgain(i FactoryItem, at int) bool {
	if at <= 0 || at >= len(i.Effects) {
		return false
	}
	current := i.Effects[at]
	if current.Kind != "review" || current.Status != "completed" {
		return false
	}
	for n := at - 1; n >= 0; n-- {
		prev := i.Effects[n]
		if prev.Kind != "review" || prev.Status != "completed" {
			continue
		}
		return prev.Round == current.Round && prev.ApprovalRevision == current.ApprovalRevision && prev.ExpectedHead == current.ExpectedHead
	}
	return false
}

// factoryFindingResponseIn is the implementer's newest response for a finding in
// one round's implementation report.
func factoryFindingResponseIn(r FactoryRound, id string) (FindingResponse, bool) {
	if r.Implementation == nil {
		return FindingResponse{}, false
	}
	responses := r.Implementation.FindingResponses
	for n := len(responses) - 1; n >= 0; n-- {
		if responses[n].ID == id {
			return responses[n], true
		}
	}
	return FindingResponse{}, false
}

// factoryNewestFindingAnswer is the newest answer about a finding in one
// review's answers: the last entry naming the id.
func factoryNewestFindingAnswer(answers []FindingAnswer, id string) (FindingAnswer, bool) {
	for n := len(answers) - 1; n >= 0; n-- {
		if answers[n].ID == id {
			return answers[n], true
		}
	}
	return FindingAnswer{}, false
}

// factoryFindingIDParts splits a finding id "<round>/<index>" into its parts.
func factoryFindingIDParts(id string) (round, index int, ok bool) {
	if n, err := fmt.Sscanf(strings.TrimSpace(id), "%d/%d", &round, &index); err != nil || n != 2 {
		return 0, 0, false
	}
	return round, index, true
}

// factoryWaivedFindings are the finding ids the person waived for the current
// approval: every finding_waived history event naming an id whose round stands
// under the approval the item stands on.
func factoryWaivedFindings(i FactoryItem) map[string]bool {
	out := map[string]bool{}
	for _, ev := range i.History {
		if ev.Kind != "finding_waived" {
			continue
		}
		id := strings.TrimSpace(ev.Message)
		if id == "" {
			continue
		}
		round, _, ok := factoryFindingIDParts(id)
		if !ok {
			continue
		}
		for _, r := range i.Rounds {
			if r.Number != round {
				continue
			}
			if factoryRevisionCurrent(i, r.ApprovalRevision) {
				out[id] = true
			}
			break
		}
	}
	return out
}

// factoryFindingAnswerResolved reports whether the review's answers resolve an
// earlier finding: the newest answer says fixed true, or the reviewer accepted
// the implementer's dispute or deferral, or the person waived it. A missing or
// rejected answer leaves it unresolved, so the round is sent back.
func factoryFindingAnswerResolved(i FactoryItem, r FactoryRound, id string) bool {
	if r.Review == nil {
		return false
	}
	if factoryWaivedFindings(i)[id] {
		return true
	}
	if factoryFindingAnswerFixed(r.Review.FindingAnswers, id) {
		return true
	}
	answer, ok := factoryNewestFindingAnswer(r.Review.FindingAnswers, id)
	if !ok || answer.Verdict != "accepted" {
		return false
	}
	response, ok := factoryFindingResponse(i, id)
	if !ok {
		return false
	}
	switch response.Status {
	case "disputed", "deferred":
		return true
	}
	return false
}

// factoryFindingDeferralAccepted reports whether the newest answer about an
// earlier finding accepted the implementer's deferral: the reviewer's verdict is
// accepted and the implementer's response was deferred.
func factoryFindingDeferralAccepted(i FactoryItem, id string) bool {
	response, ok := factoryFindingResponse(i, id)
	if !ok || response.Status != "deferred" {
		return false
	}
	for n := len(i.Rounds) - 1; n >= 0; n-- {
		r := i.Rounds[n]
		if r.Review == nil || r.Review.Outcome != "complete" {
			continue
		}
		if answer, found := factoryNewestFindingAnswer(r.Review.FindingAnswers, id); found {
			return answer.Verdict == "accepted"
		}
	}
	return false
}

// factoryFindingByID is the finding an id names: the round that reported it,
// and its index in that review.
func factoryFindingByID(i FactoryItem, id string) (ReviewFinding, bool) {
	round, index, ok := factoryFindingIDParts(id)
	if !ok {
		return ReviewFinding{}, false
	}
	for _, r := range i.Rounds {
		if r.Number != round || r.Review == nil {
			continue
		}
		if index < 0 || index >= len(r.Review.Findings) {
			return ReviewFinding{}, false
		}
		return r.Review.Findings[index], true
	}
	return ReviewFinding{}, false
}

// factoryDisputedFinding finds a finding the implementer disputes and the
// reviewer rejects in factoryDisputeCycles consecutive complete reviews of the
// current approval. It walks the reviews newest first and returns the finding
// id, the finding, and both sides' latest reasons.
func factoryDisputedFinding(i FactoryItem) (id string, f ReviewFinding, implReason, reviewReason string, ok bool) {
	reviews := factoryApprovalReviews(i)
	if len(reviews) < factoryDisputeCycles {
		return "", ReviewFinding{}, "", "", false
	}
	tail := reviews[len(reviews)-factoryDisputeCycles:]
	newest := tail[len(tail)-1].Round
	if newest.Review == nil {
		return "", ReviewFinding{}, "", "", false
	}
	answers := newest.Review.FindingAnswers
	for n := len(answers) - 1; n >= 0; n-- {
		candidate := strings.TrimSpace(answers[n].ID)
		if candidate == "" {
			continue
		}
		response, has := factoryFindingResponse(i, candidate)
		if !has || response.Status != "disputed" {
			continue
		}
		rejected := true
		reason := ""
		for m := len(tail) - 1; m >= 0; m-- {
			round := tail[m].Round
			if round.Review == nil {
				rejected = false
				break
			}
			answer, found := factoryNewestFindingAnswer(round.Review.FindingAnswers, candidate)
			if !found || answer.Verdict != "rejected" {
				rejected = false
				break
			}
			if reason == "" {
				reason = strings.TrimSpace(answer.Reason)
			}
		}
		if !rejected {
			continue
		}
		finding, found := factoryFindingByID(i, candidate)
		if !found {
			continue
		}
		return candidate, finding, strings.TrimSpace(response.Reason), reason, true
	}
	return "", ReviewFinding{}, "", "", false
}

// factoryDisputeReason words the finding_dispute decision for the person: the
// finding, both sides' latest reasons, shortened to factoryDisputeReasonMaxBytes.
func factoryDisputeReason(f ReviewFinding, implReason, reviewReason string) string {
	reason := fmt.Sprintf("%s (%s): the implementer disputes it — %s; the reviewer keeps it — %s", f.Title, f.Path, implReason, reviewReason)
	return factoryClipUTF8(reason, factoryDisputeReasonMaxBytes)
}

// factoryDisputeLabels are the three choices a finding_dispute decision offers,
// in the order the card shows them.
func factoryDisputeLabels() []FactoryChoice {
	return []FactoryChoice{
		{Label: factoryDisputeSideImplementer},
		{Label: factoryDisputeSideReviewer},
		{Label: factoryDisputeStop},
	}
}

// factoryDisputeChoice reports whether the answer is one of the three labels a
// finding_dispute decision offers, and which stored label it is.
func factoryDisputeChoice(answer string) (string, bool) {
	answer = strings.TrimSpace(answer)
	for _, label := range []string{factoryDisputeSideImplementer, factoryDisputeSideReviewer, factoryDisputeStop} {
		if answer == label {
			return label, true
		}
	}
	return "", false
}

// factoryApplyDispute answers a finding_dispute decision. Siding with the
// implementer waives the finding for this approval and the item returns to
// review; siding with the reviewer grants one more round carrying the reviewer's
// reason; stopping applies the stop command's body.
func factoryApplyDispute(i *FactoryItem, decisionID, answer, kind string, p *factoryPrincipal, now time.Time, requestID ...string) error {
	label, ok := factoryDisputeChoice(answer)
	if !ok {
		return fmt.Errorf("%w: a finding_dispute decision takes one of its three labels", ErrFactoryConflict)
	}
	id, f, implReason, reviewReason, found := factoryDisputedFinding(*i)
	if !found {
		return fmt.Errorf("%w: the disputed finding is not in the journal", ErrFactoryConflict)
	}
	_ = kind
	_ = implReason
	switch label {
	case factoryDisputeSideImplementer:
		waived := p.event("finding_waived", id, decisionID, now)
		i.History = append(i.History, waived)
		i.Decision = nil
		i.State = "repairing"
		return nil
	case factoryDisputeSideReviewer:
		reason := fmt.Sprintf("The person sided with the reviewer on %s: %s. Fix it as the reviewer describes.", f.Title, reviewReason)
		grantID := decisionID
		if len(requestID) > 0 && strings.TrimSpace(requestID[0]) != "" {
			grantID = requestID[0]
		}
		i.Grants = append(i.Grants, FactoryGrant{ID: grantID, Reason: reason, AdditionalRounds: 1, At: now})
		i.Decision = nil
		i.State = "repairing"
		return nil
	default:
		return factoryApplyStopCommand(i, now)
	}
}

// factoryApplyStopCommand applies the stop command's body: an item that has
// something running stops, a prepared step is settled as stopped before it was
// dispatched, and the decision it was answering is cleared.
func factoryApplyStopCommand(i *FactoryItem, now time.Time) error {
	if i.State == "draft" || i.State == "closed" || i.State == "discarded" {
		return fmt.Errorf("%w: the item is %s and has nothing running to stop", ErrFactoryConflict, i.State)
	}
	if len(i.Effects) > 0 && i.Effects[len(i.Effects)-1].Status == "prepared" {
		e := &i.Effects[len(i.Effects)-1]
		e.Status = "completed"
		e.Outcome = &FactoryOutcome{EffectID: e.ID, Error: "stopped before dispatch", Confirmed: true}
	}
	i.State = "stopping"
	// A stop is two-phase: the action sets `stopping` and clears the
	// decision it was answering (factory-polish D2), so the item stops
	// asking a question the person has ended and admits no answer to it.
	i.Decision = nil
	return nil
}

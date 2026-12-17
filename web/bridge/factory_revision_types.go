package bridge

import (
	"encoding/json"

	"marshal/web/bridge/contract"
)

// The plan-revision types are contract types (F6 decision 1); the bridge
// aliases them here so its code and the journal's bytes are unchanged.
type (
	// FactoryRevisionAssessment is contract.FactoryRevisionAssessment.
	FactoryRevisionAssessment = contract.FactoryRevisionAssessment
	// FactoryRevisionDelivery is contract.FactoryRevisionDelivery.
	FactoryRevisionDelivery = contract.FactoryRevisionDelivery
	// FactoryRevisionProposal is contract.FactoryRevisionProposal.
	FactoryRevisionProposal = contract.FactoryRevisionProposal
	// FactoryRevisionCommand is contract.FactoryRevisionCommand.
	FactoryRevisionCommand = contract.FactoryRevisionCommand
)

// factoryRevisionProposalStates are the proposal lifecycle states.
var factoryRevisionProposalStates = map[string]bool{
	"proposed": true, "awaiting_authorization": true, "authorized": true,
	"activated": true, "rejected": true, "superseded": true,
	"follow_up_pending": true, "followed_up": true,
}

// factoryRevisionAssessmentStates are the assessment lifecycle states. A
// state records what was observed: "pending" is an intent, not proof that a
// request was dispatched.
var factoryRevisionAssessmentStates = map[string]bool{
	"not_requested": true, "pending": true, "assessing": true, "assessed": true,
	"unavailable": true, "uncertain": true, "failed": true,
}

// factoryRevisionClassifications are the assessment classifications.
var factoryRevisionClassifications = map[string]bool{
	"routine_clarification": true, "scope_change": true, "needs_user": true,
}

// factoryRevisionRoutings are the routing choices a proposal may carry, and
// the recommendation an assessment may make.
var factoryRevisionRoutings = map[string]bool{"amend": true, "follow_up": true}

// factoryRevisionStrategies are the delivery strategies.
var factoryRevisionStrategies = map[string]bool{"wait_safe": true, "interrupt": true, "hold": true}

// factoryRevisionDeliveryStates are the delivery evidence states.
var factoryRevisionDeliveryStates = map[string]bool{
	"pending": true, "dispatching": true, "accepted": true, "interrupting": true,
	"waiting_safe_boundary": true, "waiting_for_resume": true, "delivered": true,
	"undelivered": true, "uncertain": true,
}

// factoryRevisionPauseStates are the recorded pause states.
var factoryRevisionPauseStates = map[string]bool{
	"requested": true, "stopping": true, "paused": true, "uncertain": true,
}

// factoryRevisionUnresolved reports whether a proposal still awaits a decision.
// Only one may exist per item, so a replacement has to supersede it.
func factoryRevisionUnresolved(status string) bool {
	switch status {
	case "proposed", "awaiting_authorization", "authorized", "follow_up_pending":
		return true
	}
	return false
}

// factoryRevisionAwaitingPerson finds the plan change waiting for the person:
// the proposal the journal holds as proposed or awaiting_authorization whose
// assessment has settled, so what is being asked is known.
//
// An assessment that is still pending or running is not the person's yet: it
// is the planner's judgement that says what the change touches, so offering it
// first would ask the person to answer half a question (plan change review
// plan, task 1). A proposal the person already answered — authorized,
// activated, rejected, superseded, or a follow-up that is pending or linked —
// is not their move either, so it is skipped rather than reported.
func factoryRevisionAwaitingPerson(i FactoryItem) (FactoryRevisionProposal, bool) {
	for n := len(i.Proposals) - 1; n >= 0; n-- {
		p := i.Proposals[n]
		if p.Status != "proposed" && p.Status != "awaiting_authorization" {
			continue
		}
		switch p.AssessmentState {
		case "pending", "assessing":
			continue
		}
		return p, true
	}
	return FactoryRevisionProposal{}, false
}

// factoryPendingPlanChange is the status view of the one plan change waiting
// for the person, or nil when none is.
func factoryPendingPlanChange(i FactoryItem) *FactoryPendingPlanChange {
	p, ok := factoryRevisionAwaitingPerson(i)
	if !ok {
		return nil
	}
	return &FactoryPendingPlanChange{
		ID: p.ID, Version: p.Version,
		BaseRevision: p.BaseRevision, BaseHash: p.BaseHash,
		CandidateHash: p.CandidateHash,
		CreatedBy:     p.CreatedBy, CreatedAt: p.CreatedAt,
		Status: p.Status, AssessmentState: p.AssessmentState,
	}
}

// factoryRevisionProposalID is the identity a proposal is journalled under. It
// is derived from the item and the request that created it, so a replayed
// request names the same proposal and a different request names a new one.
func factoryRevisionProposalID(itemID, requestID string) string {
	return "rev-" + factoryDigest([]byte(itemID+"\x00"+requestID))
}

// factoryRevisionAssessmentAttemptID is the deterministic identity of a
// proposal's first assessment attempt: the proposal and the attempt are one
// intent, so a client retrying sees the same intent rather than a second one.
func factoryRevisionAssessmentAttemptID(proposalID string) string {
	return proposalID + ":assessment:1"
}

// factoryCriteriaInputEqual reports whether two input criteria lists are the
// same list in the same order. It is what an authorization and a revision
// comparison check so a criteria change is never mistaken for the same one.
func factoryCriteriaInputEqual(a, b []FactoryAcceptanceCriterion) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	rawA, _ := json.Marshal(a)
	rawB, _ := json.Marshal(b)
	return string(rawA) == string(rawB)
}

// factoryCriteriaResolvedEqual reports whether two resolved criteria lists are
// the same list, including each profile descriptor digest.
func factoryCriteriaResolvedEqual(a, b []FactoryResolvedAcceptanceCriterion) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	rawA, _ := json.Marshal(a)
	rawB, _ := json.Marshal(b)
	return string(rawA) == string(rawB)
}

// factoryCriteriaChanged reports whether a proposal and the approval it would
// replace differ in their acceptance criteria: the comparison a revision
// surface shows and the authority a criteria change needs.
func factoryCriteriaChanged(active []FactoryResolvedAcceptanceCriterion, proposal []FactoryResolvedAcceptanceCriterion) bool {
	return !factoryCriteriaResolvedEqual(active, proposal)
}

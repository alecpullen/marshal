package bridge

// thread_revise.go lets a thread propose new text for a plan that has already
// started. The text is the document's latest saved version and the thread's
// latest spec; the person decides on the card, and nothing about the work item
// changes until they approve (G1, G4, G5, G7).

import (
	"context"
	"fmt"
	"strings"

	"marshal/web/bridge/contract"
)

const (
	threadToolRevise     = "thread_revise_plan"
	threadRevisionAction = "revisePlan"
)

// threadReviseArgs is what the agent sends. The text is never an argument: it
// is the document's latest saved version, which is what the person can read.
type threadReviseArgs struct {
	Document string `json:"document"` // a plan of this thread that became an item
	Reason   string `json:"reason"`
}

func threadReviseRefusal(code, message string) error {
	return threadFailure{failure: factoryToolFailure{Code: code, Message: message}}
}

// threadRevise proposes the document's latest text, with the thread's latest
// spec, for the item it became, as the thread's own principal. It answers the
// proposal's ID.
func (s *Server) threadRevise(ctx context.Context, rec threadRecord, args threadReviseArgs) (string, error) {
	if rec.Closed {
		return "", errThreadClosed
	}
	svc, err := s.threadAvailable()
	if err != nil {
		return "", err
	}
	// The document, the item and the proposal are read and written under the
	// thread's lock, as thread_ready is, so a press that lands while a change
	// is being proposed is seen by the state checks below.
	release := svc.lockThread(rec.ID)
	defer release()
	if s.factory == nil {
		return "", ErrFactoryUnavailable
	}

	doc, plan, err := svc.store.Document(rec.ID, strings.TrimSpace(args.Document), 0)
	if err != nil {
		return "", err
	}
	if doc.Kind != contract.ThreadPlan {
		return "", fmt.Errorf("%w: %s is not a plan", errThreadDocument, doc.ID)
	}
	if strings.TrimSpace(doc.ItemID) == "" {
		return "", threadReviseRefusal(factoryCodeConflict,
			"This plan has not started. Change it and show the card again.")
	}
	item, err := s.factory.Get(doc.ItemID)
	if err != nil || !threadItemOwnedBy(item, rec.ID) {
		return "", errThreadItemNotFound
	}
	if item.State == "draft" {
		return "", threadReviseRefusal(factoryCodeConflict,
			"This work item is still a draft. Its text can be changed on the Work page.")
	}
	if err := factoryRevisionSavable(item); err != nil || len(item.Approvals) == 0 {
		return "", threadReviseRefusal(factoryCodeConflict,
			"This work item can no longer be changed.")
	}
	active := item.Approvals[len(item.Approvals)-1]

	specText := ""
	specVersion := 0
	docs, derr := svc.store.Documents(rec.ID)
	if derr != nil {
		return "", derr
	}
	for _, d := range docs {
		if d.Kind != contract.ThreadSpec {
			continue
		}
		specDoc, text, terr := svc.store.Document(rec.ID, d.ID, 0)
		if terr != nil {
			return "", terr
		}
		specText = text
		specVersion = specDoc.Version
		break
	}
	if plan == active.Plan && specText == active.Spec {
		return "", threadReviseRefusal(factoryCodeConflict,
			"The saved text is the same as the approved plan.")
	}

	projectID := ""
	if len(item.History) > 0 && item.History[0].Provenance != nil {
		projectID = item.History[0].Provenance.ProjectID
	}
	principal := factoryPrincipal{
		ClientID:  "thread:" + rec.ID,
		ProjectID: projectID,
		Action:    threadRevisionAction,
		ThreadID:  rec.ID,
	}

	reason := factoryRevisionReason(args.Reason)
	self := "thread:" + rec.ID
	withdrawn := false
	for n := range item.Proposals {
		existing := item.Proposals[n]
		if !factoryRevisionUnresolved(existing.Status) {
			continue
		}
		if existing.CreatedBy != self {
			return "", threadReviseRefusal(factoryCodeConflict,
				"Another change to this work item is waiting for an answer.")
		}
		// The same thread asking for the same change again is a repeat, not a
		// new proposal: the one already waiting answers it. A base a route
		// change only moved on from still stands for the approved work, as it
		// does on the propose path.
		if factoryRevisionsAlike(item, existing.BaseRevision, active.Revision) &&
			existing.BaseHash == active.PlanHash &&
			existing.Plan == plan && existing.Spec == specText && existing.Reason == reason {
			return existing.ID, nil
		}
		supersede := FactoryCommand{
			RequestID:       fmt.Sprintf("%s:%s:supersede:%d", rec.ID, existing.ID, existing.Version),
			Kind:            "revision_supersede",
			ExpectedVersion: item.Version,
			Revision: &FactoryRevisionCommand{
				ProposalID:      existing.ID,
				ProposalVersion: existing.Version,
			},
		}
		updated, serr := s.factory.CommandAuthorized(ctx, item.ID, supersede, principal)
		if serr != nil {
			return "", threadReviseRefusal(factoryCodeConflict,
				"The earlier change could not be withdrawn: "+threadReviseFailureText(serr))
		}
		item = updated
		withdrawn = true
		break
	}

	// The request identity names the thread, the document's version, the
	// spec's version, the active revision and how many proposals on the item
	// are already settled. A repeat while a change still waits answers that
	// proposal above; a proposal made again after one was declined, superseded
	// or activated is a new request rather than a replay of a settled one.
	requestID := fmt.Sprintf("thread-revise:%s:%s:%d:%d:%d:%d",
		rec.ID, doc.ID, doc.Version, specVersion, active.Revision,
		factoryRevisionSettled(item.Proposals))
	proposalID := factoryRevisionProposalID(item.ID,
		factoryScopedRequestID(principal.ClientID, requestID))

	propose := FactoryCommand{
		RequestID:       requestID,
		Kind:            "revision_propose",
		ExpectedVersion: item.Version,
		Revision: &FactoryRevisionCommand{
			BaseRevision:  active.Revision,
			BaseHash:      active.PlanHash,
			Plan:          plan,
			Spec:          specText,
			CandidateHash: FactoryPlanHash(plan, specText),
			Reason:        args.Reason,
		},
	}
	saved, perr := s.factory.CommandAuthorized(ctx, item.ID, propose, principal)
	if perr != nil {
		message := threadReviseFailureText(perr)
		if withdrawn {
			return "", threadReviseRefusal(factoryCodeConflict,
				"The earlier change was withdrawn, but the new one failed: "+message)
		}
		return "", threadReviseRefusal(factoryCodeConflict,
			"The change could not be proposed: "+message)
	}
	if n, ok := factoryRevisionProposalByID(saved, proposalID); ok {
		return saved.Proposals[n].ID, nil
	}
	return proposalID, nil
}

// factoryRevisionSettled counts the proposals on an item that no longer wait
// for a decision, so a proposal made after a decision gets a request identity
// of its own instead of replaying the settled one.
func factoryRevisionSettled(proposals []FactoryRevisionProposal) int {
	n := 0
	for _, proposal := range proposals {
		if !factoryRevisionUnresolved(proposal.Status) {
			n++
		}
	}
	return n
}

// threadReviseFailureText is a command failure in the words a thread can pass
// on to the person.
func threadReviseFailureText(err error) string {
	return factoryFailureOf(err).Message
}

// threadReviseToolDefinition is the thread_revise_plan tool's definition.
func threadReviseToolDefinition() map[string]any {
	return map[string]any{
		"name": threadToolRevise,
		"description": "Propose a change to a plan that has already started. Save the new text first. " +
			"The person sees a card and decides; nothing changes until they approve. " +
			"Give the reason in one or two plain sentences.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"document": map[string]any{"type": "string", "description": "A plan document's id that became a work item"},
				"reason":   map[string]any{"type": "string", "description": "Why the change is proposed, in one or two plain sentences"},
			},
			"required":             []string{"document"},
			"additionalProperties": false,
		},
	}
}

package bridge

import (
	"context"
	"strings"

	"marshal/web/bridge/contract"
)

// The completion types are contract types (F6 decision 1); the bridge aliases
// them here so its code and the journal's bytes are unchanged.
type (
	// FactoryPRLink is contract.FactoryPRLink.
	FactoryPRLink = contract.FactoryPRLink
	// FactoryAssessment is contract.FactoryAssessment.
	FactoryAssessment = contract.FactoryAssessment
	// FactoryCompletionRecord is contract.FactoryCompletionRecord.
	FactoryCompletionRecord = contract.FactoryCompletionRecord
	// FactoryMergeStep is contract.FactoryMergeStep.
	FactoryMergeStep = contract.FactoryMergeStep
	// FactoryMergeBatch is contract.FactoryMergeBatch.
	FactoryMergeBatch = contract.FactoryMergeBatch
	// FactoryCompletion is contract.FactoryCompletion.
	FactoryCompletion = contract.FactoryCompletion
)

type FactoryPRMergeRequest struct {
	Number int
	// NodeID and ForgeID name the reviewed pull request: ForgeID is the
	// forge's own identity, which is what a merge is guarded by, and NodeID is
	// carried for the forge calls that are asked for one. GitHub fills both,
	// and a journal written before ForgeID existed carries only NodeID
	// (factoryMergeStepID reads it as the forge id).
	NodeID   string
	ForgeID  string
	HeadSHA  string
	BaseRef  string
	Strategy string
}

// MergeRequestID is the reviewed identity a merge request names.
func (r FactoryPRMergeRequest) MergeRequestID() string {
	if id := strings.TrimSpace(r.ForgeID); id != "" {
		return id
	}
	return strings.TrimSpace(r.NodeID)
}

type FactoryPRMerger interface {
	MergeFactoryPR(context.Context, Repo, FactoryPRMergeRequest, Credential) error
}
type FactoryCompletionAssessor interface {
	AssessFactoryCompletion(context.Context, FactoryItem, []FactoryPRLink) (FactoryAssessment, error)
}

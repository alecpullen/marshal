package bridge

import "strings"

// The factory keys a pull request by the forge's own stable id, never by a
// field only one forge has. GitHub's node id and a Gitea-like forge's numeric
// pull request id are the same identity in that sense, and each forge fills
// ForgeID with its own (contract.FactoryPR.ForgeID).
//
// NodeID is still carried beside it for two reasons: GitHub's own GraphQL calls
// are asked for a node id, and a journal written before ForgeID existed has
// only NodeID. Such a journal can hold no pull request but a GitHub one — GitHub
// was the only factory forge — so its NodeID is that pull request's forge id,
// and the helpers below read it as one. That is why a reader never has to
// special-case an old record: factoryNormalizeForgeIDs fills it on read, and
// the identity functions fall back to it for a value built in memory.

// factoryForgeID is the identity the factory keys a pull request by.
func factoryForgeID(pr FactoryPR) string {
	if id := strings.TrimSpace(pr.ForgeID); id != "" {
		return id
	}
	return strings.TrimSpace(pr.NodeID)
}

// factoryCompletionPRID is the identity a reviewed merge names. A command from
// a client built before ForgeID existed names only the node id, which is the
// forge id of the pull request it reviewed.
func factoryCompletionPRID(pr FactoryCompletionPR) string {
	if id := strings.TrimSpace(pr.ForgeID); id != "" {
		return id
	}
	return strings.TrimSpace(pr.NodeID)
}

// factoryMergeStepID is the reviewed identity a journalled merge step carries.
func factoryMergeStepID(step FactoryMergeStep) string {
	if id := strings.TrimSpace(step.ForgeID); id != "" {
		return id
	}
	return strings.TrimSpace(step.NodeID)
}

// factoryNormalizeForgeIDs fills each pull request's forge identity from the
// node id a journal written before ForgeID carries, in place.
//
// It runs on read, after a record's bytes have been checked against their
// checksum and their canonical re-marshalling, so replaying an old journal
// yields items every other reader can key on the forge id without a special
// case. A record written after this change carries both, and nothing is filled.
func factoryNormalizeForgeIDs(i *FactoryItem) {
	fill := func(pr *FactoryPR) {
		if strings.TrimSpace(pr.ForgeID) == "" {
			pr.ForgeID = strings.TrimSpace(pr.NodeID)
		}
	}
	step := func(s *FactoryMergeStep) {
		if strings.TrimSpace(s.ForgeID) == "" {
			s.ForgeID = strings.TrimSpace(s.NodeID)
		}
	}
	for n := range i.PRs {
		fill(&i.PRs[n])
	}
	if i.Completion == nil {
		return
	}
	for n := range i.Completion.Links {
		fill(&i.Completion.Links[n].PR)
	}
	for n := range i.Completion.Records {
		for l := range i.Completion.Records[n].Links {
			fill(&i.Completion.Records[n].Links[l].PR)
		}
	}
	if batch := i.Completion.Batch; batch != nil {
		for n := range batch.Steps {
			step(&batch.Steps[n])
		}
	}
}

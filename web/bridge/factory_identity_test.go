package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// reviewedPRWithForge is one reviewed pull request whose forge id and node id
// can differ, which is what a forge other than GitHub reports.
func reviewedPRWithForge(number int, forgeID, nodeID string) FactoryPR {
	pr := reviewedPR(number)
	pr.ForgeID = forgeID
	pr.NodeID = nodeID
	return pr
}

// TestCompletionBatchDeduplicatesOnForgeID: the identity a reviewed batch
// requires and de-duplicates on is the forge's own id. Two entries naming the
// same pull request through different node ids are the same review twice, so
// the batch is refused rather than merging one pull request two times.
func TestCompletionBatchDeduplicatesOnForgeID(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	req := factoryReq()
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	pr := reviewedPRWithForge(12, "forge-12", "node-12")
	item, err := s.Update(created.ID, "approve-forge", created.Version, json.RawMessage(`{"kind":"approve"}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.State = "checking"
		dst.BaseSHA = "base"
		completion := factoryCompletionOf(*dst)
		completion.Links = append(completion.Links, FactoryPRLink{RepoID: "repo", PR: pr, Origin: "user", ObservedAt: now, Fresh: true})
		dst.Completion = &completion
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}

	// One review naming the forge id and one naming the node id still describe
	// the same pull request, because the forge id is what the batch keys on.
	for _, tc := range []struct {
		name string
		prs  []FactoryCompletionPR
	}{
		{
			name: "forge id twice",
			prs: []FactoryCompletionPR{
				{RepoID: "repo", Number: pr.Number, ForgeID: "forge-12", HeadSHA: pr.HeadSHA, BaseRef: pr.BaseRef},
				{RepoID: "repo", Number: pr.Number, ForgeID: "forge-12", HeadSHA: pr.HeadSHA, BaseRef: pr.BaseRef},
			},
		},
		{
			name: "one identity in two fields",
			prs: []FactoryCompletionPR{
				// A client built before ForgeID existed names the identity in
				// nodeId; one built after names it in forgeId. Both name the
				// same pull request, so the second is a reviewed twice.
				{RepoID: "repo", Number: pr.Number, NodeID: "forge-12", HeadSHA: pr.HeadSHA, BaseRef: pr.BaseRef},
				{RepoID: "repo", Number: pr.Number, ForgeID: "forge-12", HeadSHA: pr.HeadSHA, BaseRef: pr.BaseRef},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := batchController(s, &batchForge{prs: map[int]FactoryPR{pr.Number: pr}}, &batchForge{prs: map[int]FactoryPR{pr.Number: pr}}, func() time.Time { return now })
			_, err := c.Command(context.Background(), item.ID, FactoryCommand{
				RequestID:       "dedupe-" + tc.name,
				Kind:            "merge_and_complete",
				ExpectedVersion: item.Version,
				Completion:      &FactoryCompletionCommand{PRs: tc.prs, Strategy: "squash", CompleteAfter: true},
			})
			if !errors.Is(err, errFactoryInput) {
				t.Fatalf("two reviews of one pull request = %v, want a refused input", err)
			}
			if after := currentItem(t, s, item.ID); after.Completion.Batch != nil {
				t.Fatalf("a refused batch was journalled: %+v", after.Completion.Batch)
			}
		})
	}

	// The forge id is also what a single review is matched by: a command the
	// Studio built after the change names forgeId and no node id at all.
	c := batchController(s, &batchForge{prs: map[int]FactoryPR{pr.Number: pr}}, &batchForge{prs: map[int]FactoryPR{pr.Number: pr}}, func() time.Time { return now })
	authorized, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID:       "forge-only",
		Kind:            "merge_and_complete",
		ExpectedVersion: item.Version,
		Completion: &FactoryCompletionCommand{PRs: []FactoryCompletionPR{
			{RepoID: "repo", Number: pr.Number, ForgeID: "forge-12", HeadSHA: pr.HeadSHA, BaseRef: pr.BaseRef},
		}, Strategy: "squash", CompleteAfter: true},
	})
	if err != nil {
		t.Fatalf("a review naming only the forge id was refused: %v", err)
	}
	steps := authorized.Completion.Batch.Steps
	if len(steps) != 1 || steps[0].ForgeID != "forge-12" || factoryMergeStepID(steps[0]) != "forge-12" {
		t.Fatalf("step: %+v", steps)
	}
}

// TestOldJournalNodeIDReadsAsForgeID: a journal written before ForgeID existed
// carries only the node id, which is the pull request's forge id on the only
// forge the factory had. Reading it fills the forge id, so every reader keys
// the same pull request the same way whether it was written before or after.
func TestOldJournalNodeIDReadsAsForgeID(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	req := factoryReq()
	req.Config.TargetBranch = "main"
	old := reviewedPR(12)
	old.ForgeID = ""
	old.NodeID = "node-12"
	item := FactoryItem{
		ID: "old-identity", Title: req.Title, State: "checking", Version: 1, RepoID: req.Config.RepoID,
		Branch: "marshal/factory/old-identity", BaseSHA: "base", Draft: req,
		Approvals: []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}},
		PRs:       []FactoryPR{old},
		Completion: &FactoryCompletion{Status: "open",
			Links:   []FactoryPRLink{{RepoID: "repo", PR: old, Origin: "user", ObservedAt: now, Fresh: true}},
			Records: []FactoryCompletionRecord{{ID: "rec-1", At: now, Actor: "user", Goal: "g", Criteria: "c", Links: []FactoryPRLink{{RepoID: "repo", PR: old, Origin: "user", ObservedAt: now, Fresh: true}}}},
			Batch: &FactoryMergeBatch{ID: "batch-1", RequestID: "req-1", State: "active", Steps: []FactoryMergeStep{
				{RepoID: "repo", Number: old.Number, NodeID: "node-12", HeadSHA: old.HeadSHA, BaseRef: old.BaseRef, Strategy: "squash", State: "unattempted"},
			}},
		},
		CreatedAt: now, UpdatedAt: now,
	}
	// Written the way the journal wrote it before ForgeID existed: no forgeId
	// anywhere in the record.
	payload, err := json.Marshal(factoryPayload{Format: 1, Sequence: 1, RequestID: "old-identity", ItemID: item.ID, CommandHash: "old", Item: item})
	if err != nil {
		t.Fatal(err)
	}
	line, err := json.Marshal(factoryRecord{Payload: payload, Checksum: factoryDigest(payload)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "journal.jsonl"), append(line, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("a journal written before ForgeID did not replay: %v", err)
	}
	defer s.Close()
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.PRs) != 1 || got.PRs[0].ForgeID != "node-12" || got.PRs[0].NodeID != "node-12" {
		t.Fatalf("delivery pull request: %+v", got.PRs)
	}
	if got.Completion == nil || len(got.Completion.Links) != 1 || got.Completion.Links[0].PR.ForgeID != "node-12" {
		t.Fatalf("link: %+v", got.Completion)
	}
	if len(got.Completion.Records) != 1 || got.Completion.Records[0].Links[0].PR.ForgeID != "node-12" {
		t.Fatalf("record link: %+v", got.Completion.Records)
	}
	if gotStep := got.Completion.Batch.Steps[0]; gotStep.ForgeID != "node-12" || factoryMergeStepID(gotStep) != "node-12" {
		t.Fatalf("step: %+v", gotStep)
	}
	// The forge id the read filled is what a batch is matched by, so a merge
	// authorized before this change still names the right identity.
	oldStep := FactoryMergeStep{RepoID: "repo", Number: 12, NodeID: "node-12", HeadSHA: old.HeadSHA, BaseRef: old.BaseRef, Strategy: "squash", State: "dispatched"}
	merged := FactoryPR{Number: 12, NodeID: "node-12", ForgeID: "node-12", HeadSHA: old.HeadSHA, BaseRef: old.BaseRef, State: "merged"}
	if !factoryMergeStepMerged(merged, oldStep) {
		t.Fatal("a merged old-identity pull request does not prove its step")
	}
}

// forgeIDJournal opens a temporary journal holding one approved item whose
// single review link is pr. It is how a repository on a forge other than
// GitHub is delivered: the forge's own id, and no node id at all.
func forgeIDJournal(t *testing.T, now time.Time, pr FactoryPR) (*FactoryStore, FactoryItem) {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	req := factoryReq()
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.Update(created.ID, "forge-id-approve", created.Version, json.RawMessage(`{"kind":"approve"}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.State = "checking"
		dst.BaseSHA = "base"
		completion := factoryCompletionOf(*dst)
		completion.Links = append(completion.Links, FactoryPRLink{RepoID: "repo", PR: pr, Origin: "user", ObservedAt: now, Fresh: true})
		dst.Completion = &completion
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return s, item
}

// TestCompletionBatchRunsAForgeIDStep: a review that names only the forge's
// own id, on a forge that reports no GitHub node id at all, is the review the
// batch runs — not one that stops as "no longer matches its reviewed
// identity". The read-back pull request is matched by the forge id, and the
// link the step confirms, or marks conflicting, is found by it too.
func TestCompletionBatchRunsAForgeIDStep(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	forgeOnly := func() FactoryPR { return reviewedPRWithForge(12, "forge-12", "") }
	authorize := func(t *testing.T, c *FactoryController, item FactoryItem, requestID, kind string) FactoryItem {
		t.Helper()
		pr := forgeOnly()
		i, err := c.Command(context.Background(), item.ID, FactoryCommand{
			RequestID:       requestID,
			Kind:            kind,
			ExpectedVersion: item.Version,
			Completion: &FactoryCompletionCommand{
				PRs:           []FactoryCompletionPR{{RepoID: "repo", Number: pr.Number, ForgeID: "forge-12", HeadSHA: pr.HeadSHA, BaseRef: pr.BaseRef}},
				Strategy:      "squash",
				CompleteAfter: kind == "merge_and_complete",
			},
		})
		if err != nil {
			t.Fatalf("%s %s: %v", kind, requestID, err)
		}
		return i
	}

	t.Run("confirmed", func(t *testing.T) {
		s, item := forgeIDJournal(t, now, forgeOnly())
		forge := &batchForge{prs: map[int]FactoryPR{12: forgeOnly()}}
		c := batchController(s, forge, forge, func() time.Time { return now })
		authorize(t, c, item, "forge-id-confirm", "merge_and_complete")

		advanceBatches(t, c)
		if len(forge.merges) != 1 {
			t.Fatalf("a review naming the forge id alone sent no merge: %v", forge.merges)
		}
		if sent := forge.merges[0]; sent.ForgeID != "forge-12" || sent.HeadSHA != "head-12" {
			t.Fatalf("merged identity: %+v", sent)
		}
		done := currentItem(t, s, item.ID)
		step := done.Completion.Batch.Steps[0]
		if step.State != "confirmed" || done.Completion.Batch.State != "complete" {
			t.Fatalf("step after its merge: %+v", done.Completion.Batch)
		}
		// The link the batch confirmed is the reviewed one, found by the forge
		// id rather than an empty node id, and it renders the merge.
		if len(done.Completion.Links) != 1 || done.Completion.Links[0].PR.State != "merged" || !done.Completion.Links[0].Fresh {
			t.Fatalf("link after its merge: %+v", done.Completion.Links)
		}
	})

	t.Run("conflict", func(t *testing.T) {
		s, item := forgeIDJournal(t, now, forgeOnly())
		forge := &batchForge{
			prs:      map[int]FactoryPR{12: forgeOnly()},
			mergeErr: fmt.Errorf("%w: %w", ErrFactoryMergeRejected, &forgeAPIError{statusCode: 409, message: "merge conflict"}),
		}
		c := batchController(s, forge, forge, func() time.Time { return now })
		authorize(t, c, item, "forge-id-conflict", "merge_and_complete")

		advanceBatches(t, c)
		stopped := currentItem(t, s, item.ID)
		if stopped.Completion.Batch.State != "stopped" || stopped.Completion.Batch.Steps[0].State != "failed" {
			t.Fatalf("a conflicted merge: %+v", stopped.Completion.Batch)
		}
		// The link marked conflicting is the reviewed one too, so a person who
		// reviews a forge without node ids still sees why the merge stopped.
		if len(stopped.Completion.Links) != 1 || stopped.Completion.Links[0].PR.Mergeable != "conflicting" {
			t.Fatalf("link after a conflicted merge: %+v", stopped.Completion.Links)
		}
	})
}

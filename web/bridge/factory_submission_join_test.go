package bridge

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// moveDraft moves one draft between submissions through the store's replacement
// path — the one factory_update_draft and the replace route both take — with the
// submission the move names: nil leaves it alone, "" takes it out, an id joins.
func moveDraft(t *testing.T, s *FactoryStore, id, requestID string, submission *string, now time.Time) (FactoryItem, error) {
	t.Helper()
	current, err := s.Get(id)
	if err != nil {
		t.Fatalf("read item %s: %v", id, err)
	}
	req := current.Draft
	req.RequestID = requestID
	// The id is a request option on a replacement, never part of the candidate.
	req.SubmissionID = ""
	p := factoryPrincipal{ClientID: "client-1", ProjectID: "project-1", Action: factoryCapabilityEditDraft, RequestID: requestID}
	return s.ReplaceDraft(id, requestID, current.Version, req, req, submission, p, now)
}

// joinableDraft creates one draft that belongs to no submission, so a test can
// move it in.
func joinableDraft(t *testing.T, s *FactoryStore, requestID string, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = requestID
	req.Title = requestID
	draft, err := s.Create(req, now)
	if err != nil {
		t.Fatalf("create %s: %v", requestID, err)
	}
	if draft.Submission != nil {
		t.Fatalf("a plain create joined a submission: %+v", draft.Submission)
	}
	return draft
}

// TestCreateJoinsASubmission proves a create that names a submission joins it as
// its last member, instead of standing beside it as separate work (spec 4 D5).
func TestCreateJoinsASubmission(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(
		submittedPlan("alpha", "repo", nil, nil),
		submittedPlan("beta", "repo", nil, nil),
	)
	if _, err := s.Submit(sub, now); err != nil {
		t.Fatalf("submit: %v", err)
	}

	req := factoryReq()
	req.RequestID = "joins-1"
	req.Title = "gamma"
	req.SubmissionID = sub.ID
	joined, err := s.Create(req, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("create joining a submission: %v", err)
	}
	ref := joined.Submission
	if ref == nil || ref.ID != sub.ID || ref.Position != 3 || ref.Size != 3 || ref.Title != sub.Title {
		t.Fatalf("the draft carries %+v, want the submission at position 3 of 3", ref)
	}
	// The request's field is not journalled beside the ref, so a draft can never
	// read with two submissions at once.
	if joined.Draft.SubmissionID != "" {
		t.Fatalf("the stored draft carries submission %q", joined.Draft.SubmissionID)
	}
	if got := factorySubmissionSizes(s.List())[sub.ID]; got != 3 {
		t.Fatalf("the submission counts %d members, want 3", got)
	}
}

// TestUpdateMovesADraftIn proves an update moves a draft into a submission: the
// draft joins it at its next position, under the submission's own title
// (spec 4 D5).
func TestUpdateMovesADraftIn(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(submittedPlan("alpha", "repo", nil, nil))
	first, err := s.Submit(sub, now)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	draft := joinableDraft(t, s, "moves-in", now)

	submissionID := sub.ID
	moved, err := moveDraft(t, s, draft.ID, "move-in-1", &submissionID, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("move the draft in: %v", err)
	}
	ref := moved.Submission
	if ref == nil || ref.ID != sub.ID || ref.Position != 2 || ref.Size != 2 {
		t.Fatalf("the draft carries %+v, want the submission at position 2 of 2", ref)
	}
	if ref.Title != sub.Title {
		t.Fatalf("the draft carries title %q, want the submission's %q", ref.Title, sub.Title)
	}
	// The draft's own content is untouched: moving it is not an edit.
	if moved.Draft.Plan != draft.Draft.Plan || moved.Title != draft.Title {
		t.Fatalf("moving the draft changed its content: %+v", moved)
	}
	// The member it followed is where it was.
	if current, err := s.Get(first[0].ID); err != nil || current.Submission.Position != 1 {
		t.Fatalf("the first member moved: %+v (%v)", current.Submission, err)
	}
}

// TestUpdateMovesADraftOut proves an empty submission id takes a draft out of its
// submission, leaving it as work of its own (spec 4 D5).
func TestUpdateMovesADraftOut(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(submittedPlan("alpha", "repo", nil, nil))
	members, err := s.Submit(sub, now)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}

	leaving := ""
	moved, err := moveDraft(t, s, members[0].ID, "move-out-1", &leaving, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("move the draft out: %v", err)
	}
	if moved.Submission != nil {
		t.Fatalf("the draft still carries %+v", moved.Submission)
	}
	// The submission is gone with its last member, so a reader counts none.
	if _, ok := factorySubmissionSizes(s.List())[sub.ID]; ok {
		t.Fatal("an emptied submission still has a size")
	}
}

// TestUpdateWithoutSubmissionIdLeavesItAlone proves an absent field is not an
// instruction: an update that names no submission leaves the ref exactly where it
// was, position and all (decision 4).
func TestUpdateWithoutSubmissionIdLeavesItAlone(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(
		submittedPlan("alpha", "repo", nil, nil),
		submittedPlan("beta", "repo", nil, nil),
	)
	members, err := s.Submit(sub, now)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}

	moved, err := moveDraft(t, s, members[0].ID, "edit-1", nil, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("edit without a submission id: %v", err)
	}
	ref := moved.Submission
	if ref == nil || ref.ID != sub.ID || ref.Position != 1 {
		t.Fatalf("the edit moved the draft: %+v, want the submission at position 1", ref)
	}
}

// TestMCPCreateJoinsTheSubmission proves the create tool passes a submission id
// through to the store: one create, not a submission call, joins an existing
// submission as its last member (spec 4 D5).
func TestMCPCreateJoinsTheSubmission(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	config := f.submitConfig()

	first := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, f.submitArgs("feature-set",
		f.submittedPlan("api", map[string]any{"config": config}),
	))
	submissionID, _ := first["submissionId"].(string)
	if submissionID == "" {
		t.Fatalf("the submission call answered no submission: %v", first)
	}

	args := f.proposal("joins-the-submission")
	args["submissionId"] = submissionID
	result := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, args)
	itemID, _ := result["itemId"].(string)
	item, err := f.store.Get(itemID)
	if err != nil {
		t.Fatalf("read the joined draft: %v", err)
	}
	ref := item.Submission
	if ref == nil || ref.ID != submissionID || ref.Position != 2 || ref.Size != 2 {
		t.Fatalf("the created draft carries %+v, want the submission at position 2 of 2", ref)
	}
	if ref.Title != "The feature" {
		t.Fatalf("the joined draft carries title %q, want the submission's", ref.Title)
	}
	// The draft keeps the title its own call gave it: joining is not renaming.
	if item.Title != "Add the thing" {
		t.Fatalf("the joined draft was titled %q, want its own", item.Title)
	}
}

// TestAQueuedItemCannotMove proves only a draft moves between submissions: an
// approved item stays where it was approved, and the refusal says so
// (decision 4).
func TestAQueuedItemCannotMove(t *testing.T) {
	s, c, now := discardFixture(t)
	if _, err := s.Submit(submissionOf(submittedPlan("alpha", "repo", nil, nil)), now); err != nil {
		t.Fatalf("submit: %v", err)
	}
	submissionID := "sub-1"

	queued := queueItem(t, c, s, "approved", now)
	if queued.State == "draft" {
		t.Fatalf("the fixture left the item a %s", queued.State)
	}
	_, err := moveDraft(t, s, queued.ID, "move-approved-1", &submissionID, now.Add(time.Minute))
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("an approved item was moved into a submission: %v", err)
	}
	if !strings.Contains(err.Error(), "only a draft can move between submissions") {
		t.Fatalf("the refusal does not say only a draft moves: %v", err)
	}
	after, err := s.Get(queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Submission != nil {
		t.Fatalf("the refused move left the item carrying %+v", after.Submission)
	}
}

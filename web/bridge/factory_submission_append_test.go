package bridge

import (
	"errors"
	"os"
	"testing"
	"time"
)

// appendSubmissionOf is an append call on an existing submission: the plans join
// it after its last member, under the request identity the service derives for
// an append (factorySubmissionAppendRequest). The store is asked directly here,
// so the test states the identity the service would hand it.
func appendSubmissionOf(sub factorySubmission, requestID string, plans ...factorySubmissionPlan) factorySubmission {
	return factorySubmission{
		ID:        sub.ID,
		RequestID: factorySubmissionAppendRequest(sub.ID, requestID),
		Title:     sub.Title,
		Plans:     plans,
		Append:    true,
	}
}

// submittedPlanIn is a plan of a submission that belongs to root, so a test can
// put one call's plans in another project than the submission's.
func submittedPlanIn(root, key, repoID string, needs, notAlongside []string) factorySubmissionPlan {
	plan := submittedPlan(key, repoID, needs, notAlongside)
	plan.Create.Config.ProjectRoot = root
	plan.Resolved.Config.ProjectRoot = root
	return plan
}

// TestAppendContinuesPositions proves an append continues the submission's order
// instead of restarting it: the plans that join it take the positions after the
// last member, so the whole set reads in one order (spec 4 D5).
func TestAppendContinuesPositions(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(
		submittedPlan("alpha", "repo", nil, nil),
		submittedPlan("beta", "repo", []string{"key:alpha"}, nil),
	)
	first, err := s.Submit(sub, now)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}

	appended, err := s.Submit(appendSubmissionOf(sub, "req-2",
		submittedPlan("gamma", "repo", nil, nil),
		submittedPlan("delta", "repo", nil, nil),
	), now.Add(time.Minute))
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if len(appended) != 2 {
		t.Fatalf("the append answered %d items, want 2", len(appended))
	}
	for at, item := range appended {
		if item.Submission == nil {
			t.Fatalf("appended plan %d carries no submission", at)
		}
		if want := 3 + at; item.Submission.Position != want {
			t.Fatalf("appended plan %d sits at position %d, want %d", at, item.Submission.Position, want)
		}
		if item.Submission.ID != sub.ID {
			t.Fatalf("appended plan %d belongs to submission %s, want %s", at, item.Submission.ID, sub.ID)
		}
	}
	// The members the first call wrote keep the positions they were given.
	for at, item := range first {
		if item.Submission.Position != at+1 {
			t.Fatalf("original plan %d moved to position %d", at, item.Submission.Position)
		}
	}
}

// TestAppendKeepsTheSubmissionsTitle proves an append's own title is ignored: the
// submission keeps the title the call that made it gave, and every member it
// grows by carries that one (spec 4 D5).
func TestAppendKeepsTheSubmissionsTitle(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(submittedPlan("alpha", "repo", nil, nil))
	first, err := s.Submit(sub, now)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}

	appended := appendSubmissionOf(sub, "req-2", submittedPlan("beta", "repo", nil, nil))
	appended.Title = "a different feature entirely"
	items, err := s.Submit(appended, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if got := items[0].Submission.Title; got != sub.Title {
		t.Fatalf("the append stored title %q, want the submission's %q", got, sub.Title)
	}
	if got := first[0].Submission.Title; got != sub.Title {
		t.Fatalf("the original member's title moved to %q", got)
	}
}

// TestAppendResolvesKeysAndMemberIds proves an append's edges reach both ways it
// must: an earlier plan of the same call as key:<key>, and an existing member by
// its item id (spec 4 D5, decision 3).
func TestAppendResolvesKeysAndMemberIds(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(submittedPlan("alpha", "repo", nil, nil))
	first, err := s.Submit(sub, now)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}

	items, err := s.Submit(appendSubmissionOf(sub, "req-2",
		submittedPlan("beta", "repo", []string{first[0].ID}, nil),
		submittedPlan("gamma", "repo", []string{"key:beta"}, []string{first[0].ID}),
	), now.Add(time.Minute))
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	for _, edge := range []struct {
		name string
		got  []string
		want []string
	}{
		{"the appended plan's need on an existing member", items[0].Needs, []string{first[0].ID}},
		{"the appended plan's need on its own earlier plan", items[1].Needs, []string{items[0].ID}},
		{"the appended plan's not-alongside on an existing member", items[1].NotAlongside, []string{first[0].ID}},
	} {
		if !factorySameEdges(edge.got, edge.want) {
			t.Fatalf("%s is %v, not %v", edge.name, edge.got, edge.want)
		}
	}
	for _, item := range items {
		for _, edge := range append(append([]string(nil), item.Needs...), item.NotAlongside...) {
			if len(edge) > len(factorySubmissionKeyPrefix) && edge[:len(factorySubmissionKeyPrefix)] == factorySubmissionKeyPrefix {
				t.Fatalf("appended item %s kept the key %q as an edge", item.ID, edge)
			}
		}
	}
	// The member the append named is untouched by it.
	if current, err := s.Get(first[0].ID); err != nil || len(current.NotAlongside) != 0 {
		t.Fatalf("the named member gained an edge: %+v (%v)", current.NotAlongside, err)
	}
}

// TestAppendToAnUnknownSubmissionIsNotFound proves a submission id this journal
// does not hold is refused as not found, and that nothing is written (spec 4 D5).
func TestAppendToAnUnknownSubmissionIsNotFound(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()

	sub := factorySubmission{ID: "sub-absent", RequestID: "req-2", Title: "a feature", Append: true}
	_, err := s.Submit(appendSubmissionOf(sub, "req-2", submittedPlan("alpha", "repo", nil, nil)), now)
	if !errors.Is(err, ErrFactoryNotFound) {
		t.Fatalf("an append to an unknown submission answered %v, want not found", err)
	}
	if all := s.List(); len(all) != 0 {
		t.Fatalf("a refused append wrote %d items", len(all))
	}
}

// TestAppendToAnotherProjectsSubmissionIsNotFound proves the lookup is by
// submission and project together: another project's submission id is answered
// exactly as an id that names nothing, so an id can never be used to learn what
// another project holds (spec 4 D5).
func TestAppendToAnotherProjectsSubmissionIsNotFound(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(submittedPlanIn("/project-a", "alpha", "repo", nil, nil))
	sub.RequestID = "req-1"
	if _, err := s.Submit(sub, now); err != nil {
		t.Fatalf("submit: %v", err)
	}

	foreign := factorySubmission{ID: sub.ID, RequestID: "req-2", Title: sub.Title, Append: true}
	foreign.Plans = []factorySubmissionPlan{submittedPlanIn("/project-b", "beta", "repo", nil, nil)}
	foreign.RequestID = factorySubmissionAppendRequest(foreign.ID, "req-2")
	if _, err := s.Submit(foreign, now.Add(time.Minute)); !errors.Is(err, ErrFactoryNotFound) {
		t.Fatalf("an append from another project answered %v, want not found", err)
	}
	if all := s.List(); len(all) != 1 {
		t.Fatalf("the refused append wrote %d items, want the one member", len(all)-1)
	}
}

// TestAppendReplays proves an append is replayed by its own request id: the same
// call twice answers the drafts the first attempt made and writes nothing
// (spec 4 D5, D3).
func TestAppendReplays(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(submittedPlan("alpha", "repo", nil, nil))
	if _, err := s.Submit(sub, now); err != nil {
		t.Fatalf("submit: %v", err)
	}

	call := func() []FactoryItem {
		items, err := s.Submit(appendSubmissionOf(sub, "req-2",
			submittedPlan("beta", "repo", nil, nil),
			submittedPlan("gamma", "repo", []string{"key:beta"}, nil),
		), now.Add(time.Minute))
		if err != nil {
			t.Fatalf("append: %v", err)
		}
		return items
	}
	first := call()
	before := len(s.List())
	again := call()
	if after := len(s.List()); after != before {
		t.Fatalf("the repeated append wrote %d items", after-before)
	}
	for at := range first {
		if again[at].ID != first[at].ID {
			t.Fatalf("plan %d replayed as %s, want %s", at, again[at].ID, first[at].ID)
		}
		if !again[at].CreatedAt.Equal(first[at].CreatedAt) {
			t.Fatalf("plan %d was rewritten by its repeat", at)
		}
	}
}

// TestAppendFinishesAPartialWrite proves a repeat of an append finishes it: the
// plans the interrupted attempt wrote are taken as written — where they were put,
// at that attempt's start — and the rest are written (spec 4 D5, D3).
func TestAppendFinishesAPartialWrite(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("open factory store: %v", err)
	}
	now := time.Now().UTC()
	sub := submissionOf(submittedPlan("alpha", "repo", nil, nil))
	if _, err := s.Submit(sub, now); err != nil {
		t.Fatalf("submit: %v", err)
	}

	appended := appendSubmissionOf(sub, "req-2",
		submittedPlan("beta", "repo", nil, nil),
		submittedPlan("gamma", "repo", []string{"key:beta"}, nil),
		submittedPlan("delta", "repo", []string{"key:gamma"}, nil),
	)
	// The writer fails the second record, which is the prefix a crash between
	// two appends of one call leaves.
	appends := 0
	write := s.write
	s.write = func(b []byte) (int, error) {
		appends++
		if appends >= 2 {
			return 0, os.ErrPermission
		}
		return write(b)
	}
	if _, err := s.Submit(appended, now.Add(time.Minute)); !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatalf("an interrupted append answered %v", err)
	}
	written, ok := s.ItemForRequest(factorySubmissionPlanRequest(appended.RequestID, "beta"))
	if !ok {
		t.Fatal("the first plan of the interrupted append was not journalled")
	}
	if written.Submission.Position != 2 {
		t.Fatalf("the interrupted append put its first plan at %d, want 2", written.Submission.Position)
	}
	s.Close()

	// The same call again, on the journal the crash left.
	if s, err = OpenFactoryStore(dir); err != nil {
		t.Fatalf("reopen factory store: %v", err)
	}
	defer s.Close()
	items, err := s.Submit(appended, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("a repeat of an interrupted append was refused: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("the repeat answered %d items for 3 plans", len(items))
	}
	if items[0].ID != written.ID {
		t.Fatalf("the repeat rewrote the draft the first attempt made: %s, not %s", items[0].ID, written.ID)
	}
	for at, item := range items {
		if item.Submission.Position != 2+at {
			t.Fatalf("plan %d was put at position %d, want %d", at, item.Submission.Position, 2+at)
		}
		if item.Submission.Size != 4 {
			t.Fatalf("plan %d was written with size %d, want 4", at, item.Submission.Size)
		}
	}
}

// TestOriginalSubmissionStillReplaysAfterAnAppend proves growing a submission
// does not disturb the call that made it: the original call still replays its own
// plans, because the stored field compares the call's plans and not the grown set
// (spec 4 D6).
func TestOriginalSubmissionStillReplaysAfterAnAppend(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(
		submittedPlan("alpha", "repo", nil, nil),
		submittedPlan("beta", "repo", []string{"key:alpha"}, nil),
	)
	first, err := s.Submit(sub, now)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if _, err := s.Submit(appendSubmissionOf(sub, "req-2",
		submittedPlan("gamma", "repo", nil, nil),
	), now.Add(time.Minute)); err != nil {
		t.Fatalf("append: %v", err)
	}

	again, err := s.Submit(sub, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("the original call no longer replays after an append: %v", err)
	}
	if len(again) != len(first) {
		t.Fatalf("the original call answered %d items, want its own %d", len(again), len(first))
	}
	for at := range first {
		if again[at].ID != first[at].ID {
			t.Fatalf("the original call replayed plan %d as %s, want %s", at, again[at].ID, first[at].ID)
		}
	}
}

// TestMCPAppendJoinsTheSubmission proves the tool grows a submission when the
// call names one: the plans follow the members it already has, the call's title
// is ignored, and the answer names the same submission the first call did
// (spec 4 D5).
func TestMCPAppendJoinsTheSubmission(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	config := f.submitConfig()

	first := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, f.submitArgs("feature-set",
		f.submittedPlan("api", map[string]any{"config": config}),
		f.submittedPlan("ui", map[string]any{"config": config}),
	))
	submissionID, _ := first["submissionId"].(string)
	if submissionID == "" {
		t.Fatalf("the first call answered no submission: %v", first)
	}

	args := f.submitArgs("feature-more",
		f.submittedPlan("docs", map[string]any{"config": config}),
	)
	args["submissionId"] = submissionID
	args["title"] = "a different feature entirely"
	// An existing member is named by its item id: a key names a plan of the
	// call, and the plans the submission already holds are not in this call
	// (decision 3).
	apiID := ""
	for _, plan := range submittedPlans(t, first) {
		if plan["key"] == "api" {
			apiID, _ = plan["itemId"].(string)
		}
	}
	if apiID == "" {
		t.Fatalf("the first call answered no plan named api: %v", first)
	}
	args["plans"] = []map[string]any{
		f.submittedPlan("docs", map[string]any{"config": config, "needs": []string{apiID}}),
	}
	appended := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args)

	if got := appended["submissionId"]; got != submissionID {
		t.Fatalf("the append answered submission %v, want %s", got, submissionID)
	}
	plans := submittedPlans(t, appended)
	if len(plans) != 1 {
		t.Fatalf("the append answered %d plans, want 1", len(plans))
	}
	item, err := f.store.Get(plans[0]["itemId"].(string))
	if err != nil {
		t.Fatal(err)
	}
	ref := item.Submission
	if ref == nil || ref.ID != submissionID || ref.Position != 3 || ref.Size != 3 {
		t.Fatalf("the appended plan carries %+v, want the submission at position 3 of 3", ref)
	}
	if ref.Title != "The feature" {
		t.Fatalf("the append stored title %q, want the submission's %q", ref.Title, "The feature")
	}
	// The edge the append named is the existing member, exactly as sent.
	if len(item.Needs) != 1 || item.Needs[0] != apiID {
		t.Fatalf("the appended plan needs %v, want [%s]", item.Needs, apiID)
	}
}

// TestCountedSizeIncludesAppendedPlans proves the size every reader sees counts
// the plans an append added: the stored field is the size at write time, and the
// counted value is the submission as it stands now (spec 4 D6).
func TestCountedSizeIncludesAppendedPlans(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(
		submittedPlan("alpha", "repo", nil, nil),
		submittedPlan("beta", "repo", nil, nil),
	)
	if _, err := s.Submit(sub, now); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if _, err := s.Submit(appendSubmissionOf(sub, "req-2",
		submittedPlan("gamma", "repo", nil, nil),
		submittedPlan("delta", "repo", nil, nil),
	), now.Add(time.Minute)); err != nil {
		t.Fatalf("append: %v", err)
	}

	sizes := factorySubmissionSizes(s.List())
	if got := sizes[sub.ID]; got != 4 {
		t.Fatalf("the submission counts %d live members, want 4", got)
	}
	for _, item := range s.List() {
		sized := factorySizedItem(item, sizes)
		if sized.Submission.Size != 4 {
			t.Fatalf("item %s reads size %d, want 4", item.ID, sized.Submission.Size)
		}
	}
}

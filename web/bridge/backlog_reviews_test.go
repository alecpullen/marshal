package bridge

import (
	"errors"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

// reviewedItem is an item with one reviewed round whose review carries the
// findings a test names. It is repairing, which is where a reviewed round that
// still has work to do leaves it.
func reviewedItem(findings ...ReviewFinding) FactoryItem {
	item := FactoryItem{ID: "item-1", ProjectRoot: backlogTestRoot, Title: "Reliable session recovery", State: "repairing"}
	item.Rounds = []FactoryRound{{Number: 1, HeadSHA: "head-1", Review: &FactoryReport{Outcome: "needs_input", Findings: findings}}}
	return item
}

// filedEntries is the project's backlog, in rank order.
func filedEntries(t *testing.T, env *backlogReconcileEnv) []BacklogEntry {
	t.Helper()
	entries, err := env.store.List(backlogTestRoot)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return entries
}

func TestBacklogReviewsFilesTheNitsOfAReview(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(
		ReviewFinding{Severity: "blocking", Title: "the retry loop", Path: "internal/x.go", Line: 42, Body: "It never ends."},
		ReviewFinding{Severity: "nit", Title: "name it plainly", Path: "internal/x.go", Line: 42, Body: "call it done"},
		ReviewFinding{Severity: "nit", Title: "tidy the note", Path: "docs/note.md", ReportedSeverity: "should-fix"},
	)
	env.item(item)

	env.follow.Observe(item)

	entries := filedEntries(t, env)
	if len(entries) != 2 {
		t.Fatalf("filed %d entries, want the two nits and not the blocker: %+v", len(entries), entries)
	}
	first := entries[0]
	if first.Title != "name it plainly" || first.State != backlogOpen || first.Source != (BacklogSource{Kind: backlogSourceFactory}) {
		t.Fatalf("first entry = %+v", first)
	}
	if got, want := strings.Join(first.Tags, ","), "review,nit"; got != want {
		t.Fatalf("tags = %q, want %q", got, want)
	}
	wantLinks := []BacklogLink{
		{Kind: "finding", Ref: "item-1/1/1", Title: "name it plainly"},
		{Kind: "item", Ref: "item-1", Title: "Reliable session recovery"},
	}
	if len(first.Links) != 2 || first.Links[0] != wantLinks[0] || first.Links[1] != wantLinks[1] {
		t.Fatalf("links = %+v, want %+v", first.Links, wantLinks)
	}
	wantNotes := "call it done\n\n- Where: internal/x.go:42\n- Severity: nit\n- Item: Reliable session recovery (item-1)\n- Round: 1, head head-1"
	if first.Notes != wantNotes {
		t.Fatalf("notes = %q, want %q", first.Notes, wantNotes)
	}
	second := entries[1]
	if second.Title != "tidy the note" {
		t.Fatalf("second entry = %+v", second)
	}
	// A capped should-fix is a nit whose notes keep the severity the reviewer stated.
	wantNotes = "- Where: docs/note.md\n- Severity: nit (reported as should-fix)\n- Item: Reliable session recovery (item-1)\n- Round: 1, head head-1"
	if second.Notes != wantNotes {
		t.Fatalf("capped nit notes = %q, want %q", second.Notes, wantNotes)
	}
}

func TestBacklogReviewsFilesAcceptedFindingsOnce(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(
		ReviewFinding{Severity: "blocking", Title: "the retry loop", Body: "It never ends."},
		ReviewFinding{Severity: "should-fix", Title: "log the retry"},
		ReviewFinding{Severity: "nit", Title: "name it plainly"},
	)
	item.Rounds[0].Acceptance = &contract.FactoryAcceptance{
		DecisionID: "decision-1", HeadSHA: "head-1", Reason: "read it, it can ship",
		Findings: item.Rounds[0].Review.Findings,
	}
	env.item(item)

	env.follow.Observe(item)

	entries := filedEntries(t, env)
	if len(entries) != 3 {
		t.Fatalf("filed %d entries, want the nit and the two accepted findings: %+v", len(entries), entries)
	}
	byTitle := map[string]BacklogEntry{}
	for _, e := range entries {
		byTitle[e.Title] = e
	}
	if got, want := strings.Join(byTitle["name it plainly"].Tags, ","), "review,nit"; got != want {
		t.Fatalf("nit tags = %q, want %q", got, want)
	}
	accepted := byTitle["the retry loop"]
	if got, want := strings.Join(accepted.Tags, ","), "review,accepted"; got != want {
		t.Fatalf("accepted tags = %q, want %q", got, want)
	}
	wantNotes := "It never ends.\n\n- Severity: blocking\n- Item: Reliable session recovery (item-1)\n- Round: 1, head head-1\n- Accepted: read it, it can ship"
	if accepted.Notes != wantNotes {
		t.Fatalf("accepted notes = %q, want %q", accepted.Notes, wantNotes)
	}
	if _, ok := byTitle["log the retry"]; !ok {
		t.Fatal("the accepted should-fix finding was not filed")
	}
}

func TestBacklogReviewsObserveTwiceFilesNothing(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"})
	env.item(item)

	env.follow.Observe(item)
	before := filedEntries(t, env)
	env.follow.Observe(item)
	after := filedEntries(t, env)

	if len(before) != 1 || len(after) != 1 || after[0].ID != before[0].ID {
		t.Fatalf("a second pass filed again: before %+v after %+v", before, after)
	}
}

func TestBacklogReviewsLeavesAFindingTheStudioAdded(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(
		ReviewFinding{Severity: "nit", Title: "name it plainly"},
		ReviewFinding{Severity: "nit", Title: "tidy the note"},
	)
	env.item(item)
	// The checks tab's "Add to backlog": the person's entry, linked to the first finding.
	_, err := env.store.Create(BacklogEntryCreate{
		RequestID: "studio-1", ProjectRoot: backlogTestRoot, Title: "name it plainly",
		Links: []BacklogLink{{Kind: backlogLinkFinding, Ref: "item-1/1/0", Title: "name it plainly"}, {Kind: backlogLinkItem, Ref: "item-1"}},
	}, backlogTestPerson)
	if err != nil {
		t.Fatal(err)
	}

	env.follow.Observe(item)

	entries := filedEntries(t, env)
	if len(entries) != 2 || entries[1].Title != "tidy the note" || entries[1].Source.Kind != backlogSourceFactory {
		t.Fatalf("entries = %+v, want the person's and one filed for the second nit", entries)
	}
}

func TestBacklogReviewsFilesAReReportOnce(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: "Tidy the comment"})
	item.Rounds = append(item.Rounds, FactoryRound{Number: 2, HeadSHA: "head-2", Review: &FactoryReport{
		Outcome: "needs_input",
		Findings: []ReviewFinding{
			{Severity: "nit", Title: "tidy the comment  "},
			{Severity: "nit", Title: "name it plainly"},
		},
	}})
	env.item(item)

	env.follow.Observe(item)

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 2 || got[0] != "Tidy the comment" || got[1] != "name it plainly" {
		t.Fatalf("titles = %v, want the re-report filed once", got)
	}
}

func TestBacklogReviewsSkipsATitleAnEntryFromTheItemCarries(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	// A restack carried the review onto round 2 and the item no longer holds
	// round 1; the entry round 1's pass filed still names the item.
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"})
	item.Rounds[0].Number = 2
	env.item(item)
	_, err := env.store.Create(BacklogEntryCreate{
		RequestID: "review-finding:item-1:1:0", ProjectRoot: backlogTestRoot, Title: "name it plainly",
		Links: []BacklogLink{{Kind: backlogLinkFinding, Ref: "item-1/1/0"}},
	}, BacklogSource{Kind: backlogSourceFactory})
	if err != nil {
		t.Fatal(err)
	}

	env.follow.Observe(item)

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 1 {
		t.Fatalf("titles = %v, want the carried review's nit filed once", got)
	}
}

func TestBacklogReviewsSkipsANamelessFinding(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: "  "}, ReviewFinding{Severity: "nit", Title: "name it plainly"})
	env.item(item)

	env.follow.Observe(item)

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 1 || got[0] != "name it plainly" {
		t.Fatalf("titles = %v, want only the named nit", got)
	}
}

func TestBacklogReviewsReconcileFilesUnobservedItems(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	env.item(reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"}))

	if err := env.follow.Reconcile(); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 1 || got[0] != "name it plainly" {
		t.Fatalf("titles = %v, want the start-up pass to file the nit", got)
	}
}

func TestBacklogReviewsFailsWhenTheStoreIsClosed(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"})
	env.item(item)
	if err := env.store.Close(); err != nil {
		t.Fatal(err)
	}

	err := env.follow.fileReviews(item)

	if !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatalf("fileReviews on a closed store = %v, want ErrFactoryUnavailable", err)
	}
}

func TestBacklogReviewsKeepsADeletedEntryDeleted(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"})
	env.item(item)
	env.follow.Observe(item)
	entries := filedEntries(t, env)
	if len(entries) != 1 {
		t.Fatalf("filed %d entries, want one", len(entries))
	}
	if _, err := env.store.Delete(entries[0].ID, "delete-1", entries[0].Version); err != nil {
		t.Fatal(err)
	}

	env.follow.Observe(item)

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 0 {
		t.Fatalf("titles = %v, want the deleted entry to stay deleted", got)
	}
}

func TestBacklogReviewsSkipsAnItemThatEnded(t *testing.T) {
	stopped := reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"})
	stopped.State = "stopped"
	discarded := reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"})
	discarded.State = "discarded"
	exhausted := reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"})
	exhausted.State = "needs_input"
	exhausted.Decision = &FactoryDecision{ID: "decision-1", Kind: "exhausted", Reason: "implementation round allowance exhausted"}
	// A person's stop is two-phase: the action sets "stopping" and clears the
	// decision, and only the next advance settles the item. Filing in that
	// window would leave the stopped item's findings in the backlog for good.
	stopping := reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"})
	stopping.State = "stopping"

	for _, tc := range []struct {
		name string
		item FactoryItem
	}{
		{"stopped", stopped},
		{"stopping", stopping},
		{"discarded", discarded},
		{"exhausted on its round allowance", exhausted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newBacklogReconcileEnv(t)
			env.item(tc.item)

			env.follow.Observe(tc.item)

			if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 0 {
				t.Fatalf("titles = %v, want an item that ended to file nothing", got)
			}
			if err := env.follow.Reconcile(); err != nil {
				t.Fatalf("reconcile: %v", err)
			}
			if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 0 {
				t.Fatalf("titles = %v, want the start-up pass to file nothing either", got)
			}
		})
	}
}

func TestBacklogReviewsFilesAClosedItem(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	// A closed item delivered its work: its nits are exactly the ones that
	// would otherwise be lost with it.
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"})
	item.State = "closed"
	env.item(item)

	env.follow.Observe(item)

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 1 || got[0] != "name it plainly" {
		t.Fatalf("titles = %v, want the closed item's nit filed", got)
	}
}

func TestBacklogReviewsFilesOnceTheDecisionIsAnswered(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	// An item parked on its round allowance files nothing while it waits; an
	// acceptance answers that decision, clears it, and files what it accepted.
	item := reviewedItem(
		ReviewFinding{Severity: "nit", Title: "name it plainly"},
		ReviewFinding{Severity: "blocking", Title: "the retry loop"},
	)
	item.State = "needs_input"
	item.Decision = &FactoryDecision{ID: "decision-1", Kind: "exhausted", Reason: "implementation round allowance exhausted"}
	env.item(item)
	env.follow.Observe(item)
	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 0 {
		t.Fatalf("titles = %v, want nothing filed while the decision waits", got)
	}

	item.Decision = nil
	item.State = "checking"
	item.Rounds[0].Acceptance = &contract.FactoryAcceptance{
		DecisionID: "decision-1", HeadSHA: "head-1", Reason: "read it, it can ship",
		Findings: item.Rounds[0].Review.Findings,
	}
	env.item(item)
	env.follow.Observe(item)

	byTitle := map[string]BacklogEntry{}
	for _, e := range filedEntries(t, env) {
		byTitle[e.Title] = e
	}
	if _, ok := byTitle["name it plainly"]; !ok {
		t.Fatal("the answered item's nit was not filed")
	}
	if _, ok := byTitle["the retry loop"]; !ok {
		t.Fatal("the accepted finding of the answered item was not filed")
	}
}

// clearedRepairItem is an item whose second round is a repeat review that
// clears: round 1 reported a blocking finding, round 2 answered it fixed and
// carries the given findings.
func clearedRepairItem(findings ...ReviewFinding) FactoryItem {
	item := reviewedItem()
	item.State = "reviewing"
	item.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, HeadSHA: "head-1", Review: &FactoryReport{
			Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-1",
			Findings: []ReviewFinding{{Severity: "blocking", Title: "the earlier defect", Path: "web/repair.go"}},
		}},
		{Number: 2, ApprovalRevision: 1, HeadSHA: "head-2", Review: &FactoryReport{
			Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-2",
			Findings: findings, FindingAnswers: []FindingAnswer{{ID: "1/0", Fixed: true}},
		}},
	}
	return item
}

// TestBacklogReviewsFilesShouldFixOutsideTheRepairWhenTheReviewClears pins design
// D5 at the backlog: a should-fix finding outside the repair becomes one entry
// in the item's project, naming the item, the file and the finding, once the
// review clears.
func TestBacklogReviewsFilesShouldFixOutsideTheRepairWhenTheReviewClears(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := clearedRepairItem(ReviewFinding{
		Severity: "should-fix", Title: "narrow the API", Path: "web/other.go", Line: 12,
		Body: "the other file needs narrowing", OutsideRepair: true,
	})
	env.item(item)

	env.follow.Observe(item)

	entries := filedEntries(t, env)
	if len(entries) != 1 {
		t.Fatalf("filed %d entries, want one for the outside-repair should-fix: %+v", len(entries), entries)
	}
	entry := entries[0]
	if entry.Title != "narrow the API" || entry.State != backlogOpen || entry.Source != (BacklogSource{Kind: backlogSourceFactory}) {
		t.Fatalf("entry = %+v", entry)
	}
	if got, want := strings.Join(entry.Tags, ","), "review,should-fix"; got != want {
		t.Fatalf("tags = %q, want %q", got, want)
	}
	wantLinks := []BacklogLink{
		{Kind: "finding", Ref: "item-1/2/0", Title: "narrow the API"},
		{Kind: "item", Ref: "item-1", Title: "Reliable session recovery"},
	}
	if len(entry.Links) != 2 || entry.Links[0] != wantLinks[0] || entry.Links[1] != wantLinks[1] {
		t.Fatalf("links = %+v, want %+v", entry.Links, wantLinks)
	}
	wantNotes := "the other file needs narrowing\n\n- Where: web/other.go:12\n- Severity: should-fix\n- Item: Reliable session recovery (item-1)\n- Round: 2, head head-2"
	if entry.Notes != wantNotes {
		t.Fatalf("notes = %q, want %q", entry.Notes, wantNotes)
	}
}

// TestBacklogReviewsHoldsOutsideRepairUntilTheReviewClears proves the filing
// waits for the review that clears: while the round's review still carries a
// blocking finding, its outside-repair should-fix finding is not filed yet.
func TestBacklogReviewsHoldsOutsideRepairUntilTheReviewClears(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := clearedRepairItem(
		ReviewFinding{Severity: "blocking", Title: "still broken", Path: "web/repair.go"},
		ReviewFinding{Severity: "should-fix", Title: "narrow the API", Path: "web/other.go", OutsideRepair: true},
	)
	env.item(item)

	env.follow.Observe(item)

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 0 {
		t.Fatalf("titles = %v, want nothing filed while the review does not clear", got)
	}
}

// TestBacklogReviewsFilesAnOutsideRepairReReportOnce proves a later review that
// raises the same finding again does not add a second entry.
func TestBacklogReviewsFilesAnOutsideRepairReReportOnce(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := clearedRepairItem(ReviewFinding{
		Severity: "should-fix", Title: "Narrow the API", Path: "web/other.go", OutsideRepair: true,
	})
	item.Rounds = append(item.Rounds, FactoryRound{
		Number: 3, ApprovalRevision: 1, HeadSHA: "head-3",
		Review: &FactoryReport{
			Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-3",
			Findings: []ReviewFinding{{
				Severity: "should-fix", Title: "  narrow the api ", Path: "web/other.go", OutsideRepair: true,
			}},
		},
	})
	env.item(item)

	env.follow.Observe(item)

	got := backlogTestTitles(t, env.store, backlogTestRoot)
	if len(got) != 1 || got[0] != "Narrow the API" {
		t.Fatalf("titles = %v, want the same finding filed once under the first review's title", got)
	}
}

// openReviewNote stores one open review note about a file, as an earlier
// review's filing would have left it.
func openReviewNote(t *testing.T, env *backlogReconcileEnv, requestID, title, path string) BacklogEntry {
	t.Helper()
	entry, err := env.store.Create(BacklogEntryCreate{
		RequestID: requestID, ProjectRoot: backlogTestRoot, Title: title,
		Notes: backlogNoteBody("", path+":10", "nit"),
	}, BacklogSource{Kind: backlogSourceFactory})
	if err != nil {
		t.Fatalf("create review note: %v", err)
	}
	return entry
}

// itemWithNit is an item whose review carries one nit about a file.
func itemWithNit(id, title, path string) FactoryItem {
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: title, Path: path})
	item.ID = id
	return item
}

func TestReviewFilingSkipsWhatAnOpenNoteSays(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	openReviewNote(t, env, "open-note", "The retry loop never ends", "internal/x.go")

	// A later finding that says the same about the same file is not filed.
	item := itemWithNit("item-2", "Retry loop never ends on cancel", "internal/x.go")
	env.item(item)
	env.follow.Observe(item)

	got := backlogTestTitles(t, env.store, backlogTestRoot)
	if len(got) != 1 || got[0] != "The retry loop never ends" {
		t.Fatalf("titles = %v, want the open note to keep the only entry", got)
	}

	// What one call files counts for the next finding of the same call too.
	pair := reviewedItem(
		ReviewFinding{Severity: "nit", Title: "The retry loop never ends", Path: "internal/z.go"},
		ReviewFinding{Severity: "nit", Title: "Retry loop never ends on cancel", Path: "internal/z.go"},
	)
	pair.ID = "item-3"
	env.item(pair)
	env.follow.Observe(pair)

	got = backlogTestTitles(t, env.store, backlogTestRoot)
	if len(got) != 2 {
		t.Fatalf("titles = %v, want the two findings about z.go filed once", got)
	}
}

func TestReviewFilingSkipsWhatWasNotWorthDoing(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	note := openReviewNote(t, env, "open-note", "The retry loop never ends", "internal/x.go")
	reason := backlogClosedNotWorth + " — the loop is fine"
	if _, err := env.store.Update(note.ID, BacklogEntryUpdate{
		RequestID: "close-note", ExpectedVersion: note.Version, State: backlogDropped, Note: &reason,
	}); err != nil {
		t.Fatalf("drop the note: %v", err)
	}

	item := itemWithNit("item-2", "Retry loop never ends on cancel", "internal/x.go")
	env.item(item)
	env.follow.Observe(item)

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 1 {
		t.Fatalf("titles = %v, want the not-worth-doing note to keep the finding out", got)
	}
}

func TestReviewFilingFilesAgainAfterAFix(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	note := openReviewNote(t, env, "open-note", "The retry loop never ends", "internal/x.go")
	reason := "Superseded by another change"
	if _, err := env.store.Update(note.ID, BacklogEntryUpdate{
		RequestID: "close-note", ExpectedVersion: note.Version, State: backlogDropped, Note: &reason,
	}); err != nil {
		t.Fatalf("drop the note: %v", err)
	}

	item := itemWithNit("item-2", "Retry loop never ends on cancel", "internal/x.go")
	env.item(item)
	env.follow.Observe(item)

	got := backlogTestTitles(t, env.store, backlogTestRoot)
	if len(got) != 2 || got[1] != "Retry loop never ends on cancel" {
		t.Fatalf("titles = %v, want the finding filed again after a drop for another reason", got)
	}
}

func TestReviewFilingAlwaysFilesShouldFix(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	openReviewNote(t, env, "open-note", "The retry loop never ends", "internal/x.go")

	// An accepted should-fix is filed even though an open nit says the same.
	accepted := reviewedItem(ReviewFinding{
		Severity: "should-fix", Title: "Retry loop never ends on cancel", Path: "internal/x.go",
	})
	accepted.ID = "item-accepted"
	accepted.Rounds[0].Acceptance = &contract.FactoryAcceptance{
		DecisionID: "decision-1", HeadSHA: "head-1", Reason: "accepted",
		Findings: accepted.Rounds[0].Review.Findings,
	}
	env.item(accepted)
	env.follow.Observe(accepted)

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 2 {
		t.Fatalf("titles = %v, want the accepted should-fix filed beside the open note", got)
	}

	// A deferred should-fix is filed too.
	deferred := reviewedItem(ReviewFinding{
		Severity: "should-fix", Title: "Retry loop never ends on cancel", Path: "internal/x.go",
	})
	deferred.ID = "item-deferred"
	deferred.Rounds[0].Review.Outcome = "complete"
	deferred.Rounds[0].Review.FindingAnswers = []FindingAnswer{{ID: "1/0", Verdict: "accepted"}}
	deferred.Rounds[0].Implementation = &FactoryReport{
		Outcome: "complete", FindingResponses: []FindingResponse{{ID: "1/0", Status: "deferred"}},
	}
	env.item(deferred)
	env.follow.Observe(deferred)

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 3 {
		t.Fatalf("titles = %v, want the deferred should-fix filed too", got)
	}
}

func TestReviewFilingComparesWithinOneFile(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	openReviewNote(t, env, "open-note", "The retry loop never ends", "internal/x.go")

	// The same words about another file are a different note.
	item := itemWithNit("item-2", "The retry loop never ends", "internal/y.go")
	env.item(item)
	env.follow.Observe(item)

	got := backlogTestTitles(t, env.store, backlogTestRoot)
	if len(got) != 2 || got[1] != "The retry loop never ends" {
		t.Fatalf("titles = %v, want the finding about another file filed", got)
	}
}

// A title is cut to the store's limit exactly, with no ellipsis to carry it
// over (truncateRunes would add one and the store would refuse the entry).
func TestBacklogCutRunesStaysWithinTheTitleLimit(t *testing.T) {
	exact := strings.Repeat("a", backlogTitleRunes)
	if got := backlogCutRunes(exact, backlogTitleRunes); got != exact {
		t.Fatalf("a title of exactly the limit was cut to %d runes", len(got))
	}
	long := strings.Repeat("é", backlogTitleRunes+40)
	got := backlogCutRunes(long, backlogTitleRunes)
	if n := len([]rune(got)); n != backlogTitleRunes {
		t.Fatalf("cut title is %d runes, want %d", n, backlogTitleRunes)
	}
}

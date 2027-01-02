package bridge

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// listAPI stands in for the factory service behind the items route: it serves
// the items a test holds, by the two reads the route makes.
type listAPI struct {
	FactoryAPI
	items []FactoryItem
}

func (a *listAPI) List() []FactoryItem {
	out := []FactoryItem{}
	for _, item := range a.items {
		if item.State != "discarded" {
			out = append(out, item)
		}
	}
	return out
}

func (a *listAPI) Get(id string) (FactoryItem, error) {
	for _, item := range a.items {
		if item.ID == id {
			return item, nil
		}
	}
	return FactoryItem{}, ErrFactoryNotFound
}

// summaryTestItem is a long-lived item: rounds with narration, check logs and
// findings, effects with reports, a journal, and a plan with tasks.
func summaryTestItem(id, state string, rounds int, updated time.Time) FactoryItem {
	big := strings.Repeat("a long account of what the engineer did and why. ", 60)
	item := FactoryItem{
		ID: id, Title: "Item " + id, State: state, Stage: "implement",
		RepoID: "repo-1", ProjectRoot: "/home/u/alpha", Version: uint64(10 + rounds),
		Draft: contract.FactoryCreate{
			Title: "Item " + id,
			Plan:  "# Plan\n\nBuild the thing carefully.\n\n## Task 1\nA\n\n## Task 2\nB\n" + big,
			Spec:  big,
			Config: contract.FactoryConfig{
				RepoID: "repo-1", TargetBranch: "main", MaxRounds: 3, ReviewerInstructions: big,
			},
		},
		Grants: []contract.FactoryGrant{}, Workers: []contract.FactoryWorker{}, PRs: []contract.FactoryPR{},
		CreatedAt: updated.Add(-time.Hour), ApprovedAt: updated.Add(-time.Hour), UpdatedAt: updated,
	}
	item.Approvals = []FactoryApproval{{
		Revision: 1, Plan: item.Draft.Plan, Spec: big, Config: item.Draft.Config,
	}}
	item.Workers = []FactoryWorker{{AgentID: "w-1", Role: "implementer", SpawnEffectID: "e-1"}}
	for n := 1; n <= rounds; n++ {
		item.Rounds = append(item.Rounds, FactoryRound{
			Number: n, ApprovalRevision: 1, HeadSHA: fmt.Sprintf("head-%d", n),
			CI: &contract.FactoryCI{HeadSHA: fmt.Sprintf("head-%d", n), Complete: true, Checks: []contract.FactoryCheck{
				{Key: contract.FactoryCheckKey{Kind: "check_run", Name: "build"}, Status: "completed", Conclusion: "success", LogTail: big},
			}},
			Implementation: &contract.FactoryReport{Outcome: "complete", Summary: "done", Narration: &contract.FactoryNarration{Issue: big, Approach: big}},
			Review: &contract.FactoryReport{Outcome: "complete", Summary: "one finding", InputsAccessible: true,
				Findings:  []contract.ReviewFinding{{Severity: "should-fix", Title: "tidy", Body: big}},
				Narration: &contract.FactoryNarration{Issue: big}},
		})
		item.Effects = append(item.Effects, FactoryEffect{
			ID: fmt.Sprintf("e-%d", n), Kind: "implement", Status: "completed", Round: n,
			Outcome: &contract.FactoryOutcome{StopReason: "end_turn", Report: &contract.FactoryReport{Outcome: "complete", Summary: big}, ChangedPaths: []string{"a.go"}},
		})
		item.History = append(item.History, FactoryEvent{Sequence: uint64(n), Kind: "effect_completed", Message: "implement"})
	}
	return item
}

func summaryRoute(t *testing.T, api FactoryAPI) *Server {
	t.Helper()
	srv := healthTestServer(t, api)
	// The fixture's items belong to /home/u/alpha, and a listed project's
	// finished work is listed (remove-project R4).
	if err := srv.fleet.ws.AddProject("/home/u/alpha"); err != nil {
		t.Fatal(err)
	}
	return srv
}

func getSummaries(t *testing.T, srv *Server, query string) FactoryItemPage {
	t.Helper()
	rec := doReq(t, srv, http.MethodGet, "/api/factory/items"+query, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET items%s: %d %s", query, rec.Code, rec.Body.String())
	}
	var page FactoryItemPage
	decodeBody(t, rec, &page)
	return page
}

func TestSummarySizeDoesNotGrowWithRounds(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	size := func(rounds int) (int, FactoryItemSummary) {
		s := factorySummarize(summaryTestItem("a", "implementing", rounds, at))
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return len(b), s
	}
	// Past the journal tail's floor a summary has reached its size: only the
	// round count's digits and the latest round's head differ.
	small, _ := size(30)
	large, sum := size(60)
	if large-small > 16 {
		t.Fatalf("a summary of 60 rounds is %d bytes, of 30 rounds %d: it grows with rounds", large, small)
	}
	if few, _ := size(3); large > few+30*400 {
		t.Fatalf("a summary of 60 rounds is %d bytes, of 3 rounds %d", large, few)
	}
	whole, _ := json.Marshal(summaryTestItem("a", "implementing", 60, at))
	if large*20 > len(whole) {
		t.Fatalf("a summary is %d bytes beside a %d byte record", large, len(whole))
	}
	if sum.RoundCount != 60 || len(sum.Rounds) != 1 || sum.Rounds[0].Number != 60 {
		t.Fatalf("the summary holds rounds %v of %d", sum.Rounds, sum.RoundCount)
	}
	body, _ := json.Marshal(sum)
	for _, banned := range []string{"engineer did and why", "narration", "logTail\":\"a"} {
		if strings.Contains(string(body), banned) {
			t.Fatalf("the summary carries a body: found %q", banned)
		}
	}
	if sum.PlanHead != "Build the thing carefully." || len(sum.PlanTasks) != 2 || sum.PlanTasks[1] != 2 {
		t.Fatalf("the plan reads as head %q tasks %v", sum.PlanHead, sum.PlanTasks)
	}
	if sum.Draft.Plan != "" || sum.Approvals[0].Plan != "" || sum.Approvals[0].Spec != "" {
		t.Fatal("the summary carries plan or spec text")
	}
	if got := summaryReview(sum); got != "one finding" {
		t.Fatalf("the latest round's review verdict reads %q", got)
	}
}

// summaryReview is the latest round's review summary.
func summaryReview(s FactoryItemSummary) string { return s.Rounds[0].Review.Summary }

// The Floor's rows, the work item's asks and the approve-together sheet read an
// item's own priority tier beside the status the bridge derives, because a list
// read can arrive before any status has (factory queue priority D2, D8): the
// summary carries it, so an urgent or high item is never drawn as normal.
func TestSummaryCarriesTheItemsOwnPriorityTier(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	item := summaryTestItem("a", "implementing", 2, at)
	item.Priority = contract.FactoryPriorityUrgent

	sum := factorySummarize(item)
	if sum.Priority != contract.FactoryPriorityUrgent {
		t.Fatalf("the summary's priority is %q, want %q", sum.Priority, contract.FactoryPriorityUrgent)
	}
	body, err := json.Marshal(sum)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"priority":"urgent"`) {
		t.Fatalf("the summary carries no priority on the wire: %s", body)
	}

	// The route's own answer carries it, not only the reduced struct.
	srv := summaryRoute(t, &listAPI{items: []FactoryItem{item}})
	page := getSummaries(t, srv, "?view=summary")
	if len(page.Items) != 1 || page.Items[0].Priority != contract.FactoryPriorityUrgent {
		t.Fatalf("the list holds %+v, want one urgent item", page.Items)
	}

	// An item authored before priorities existed stores "", which is normal,
	// and its summary says so rather than inventing a tier.
	item.Priority = ""
	if got := factorySummarize(item).Priority; got != "" {
		t.Fatalf("a summary of an unprioritized item says %q", got)
	}
}

// TestSummaryCountsRoundCauses proves the summary a list reads carries the
// counts the Studio's round line draws (design D7): the repairs that spend the
// allowance, the conflict merges, the questions and the resumes. An item whose
// rounds record no causes carries none, so an older item reads as it always did.
func TestSummaryCountsRoundCauses(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	item := summaryTestItem("a", "implementing", 6, at)
	causes := [][]string{
		{contract.FactoryRoundCauseFirst},
		{contract.FactoryRoundCauseConflict},
		{contract.FactoryRoundCauseReview, contract.FactoryRoundCauseConflict},
		{contract.FactoryRoundCauseQuestion},
		{contract.FactoryRoundCauseResume},
		{contract.FactoryRoundCauseCI},
	}
	for n := range item.Rounds {
		item.Rounds[n].Causes = causes[n]
	}
	sum := factorySummarize(item)
	got := sum.RoundCauses
	if got == nil {
		t.Fatal("the summary of an item with causes carries none")
	}
	if got.Repairs != 3 || got.Merges != 2 || got.Questions != 1 || got.Resumes != 1 {
		t.Fatalf("the summary counts %+v, want 3 repairs, 2 merges, 1 question, 1 resume", *got)
	}
	body, err := json.Marshal(sum)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"roundCauses":{"repairs":3,"merges":2,"questions":1,"resumes":1}`) {
		t.Fatalf("the summary carries no counts on the wire: %s", body)
	}

	// An item whose rounds record no causes carries none: the Studio reads it
	// as it always did.
	old := factorySummarize(summaryTestItem("b", "implementing", 4, at))
	if old.RoundCauses != nil {
		t.Fatalf("a summary of an old item carries %+v", *old.RoundCauses)
	}
	oldBody, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(oldBody), "roundCauses") {
		t.Fatalf("the summary of an old item carries a count on the wire: %s", oldBody)
	}

	// A round journalled before causes existed counts as a repair, as it spends
	// the allowance (design D1).
	half := summaryTestItem("c", "implementing", 3, at)
	half.Rounds[2].Causes = []string{contract.FactoryRoundCauseReview}
	if got := factorySummarize(half).RoundCauses; got == nil || got.Repairs != 3 {
		t.Fatalf("the summary counts %+v, want 3 repairs", got)
	}

	// The route's own answer carries them, not only the reduced struct.
	srv := summaryRoute(t, &listAPI{items: []FactoryItem{item}})
	page := getSummaries(t, srv, "?view=summary")
	if len(page.Items) != 1 || page.Items[0].RoundCauses == nil || page.Items[0].RoundCauses.Repairs != 3 {
		t.Fatalf("the list holds %+v, want one item with 3 repairs", page.Items)
	}
}

func TestSummaryListLeavesOutClosedAndDiscardedByDefault(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	live := summaryTestItem("live", "implementing", 2, at)
	live.Needs = []string{"done-need"}
	items := []FactoryItem{
		live,
		summaryTestItem("done-need", "closed", 4, at),
		summaryTestItem("done-other", "closed", 4, at),
		summaryTestItem("thrown", "discarded", 0, at),
		summaryTestItem("stopped", "stopped", 1, at),
	}
	srv := summaryRoute(t, &listAPI{items: items})
	page := getSummaries(t, srv, "?view=summary")
	var ids []string
	for _, s := range page.Items {
		ids = append(ids, s.ID)
	}
	if strings.Join(ids, ",") != "live,done-need,stopped" {
		t.Fatalf("the default summary list holds %v, want the live items and the closed need only", ids)
	}
	// The closed item left out still names its worker, so a client that lists
	// agents beside the work knows the agent is the factory's.
	if strings.Join(page.ClosedWorkerIDs, ",") != "w-1" {
		t.Fatalf("the closed workers are %v, want w-1 once", page.ClosedWorkerIDs)
	}
}

func TestSummaryListHoldsWhatClosedWithinADay(t *testing.T) {
	now := time.Now()
	item := summaryTestItem("just-done", "closed", 2, now.Add(-time.Hour))
	item.Workers[0].AgentID = "w-today"
	srv := summaryRoute(t, &listAPI{items: []FactoryItem{item}})
	page := getSummaries(t, srv, "?view=summary")
	if len(page.Items) != 1 || page.Items[0].ID != "just-done" {
		t.Fatalf("the default list holds %+v, want the item closed an hour ago", page.Items)
	}
	if len(page.ClosedWorkerIDs) != 0 {
		t.Fatalf("the closed workers are %v, want none for an item still listed", page.ClosedWorkerIDs)
	}
}

func TestSummaryListLeavesOutWhatClosedBeforeThat(t *testing.T) {
	now := time.Now()
	item := summaryTestItem("long-done", "closed", 2, now.Add(-25*time.Hour))
	item.Workers[0].AgentID = "w-old"
	srv := summaryRoute(t, &listAPI{items: []FactoryItem{item}})
	page := getSummaries(t, srv, "?view=summary")
	if len(page.Items) != 0 {
		t.Fatalf("the default list holds %+v, want the item closed 25 hours ago left out", page.Items)
	}
	if strings.Join(page.ClosedWorkerIDs, ",") != "w-old" {
		t.Fatalf("the closed workers are %v, want w-old", page.ClosedWorkerIDs)
	}
}

func TestClosedItemsComePagedNewestFirst(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	var items []FactoryItem
	for i := 0; i < 5; i++ {
		items = append(items, summaryTestItem(fmt.Sprintf("c%d", i), "closed", 1, at.Add(time.Duration(i)*time.Minute)))
	}
	items = append(items, summaryTestItem("live", "implementing", 1, at))
	srv := summaryRoute(t, &listAPI{items: items})

	first := getSummaries(t, srv, "?view=summary&state=closed&limit=2")
	if len(first.Items) != 2 || first.Items[0].ID != "c4" || first.Items[1].ID != "c3" || first.Total != 5 || first.NextBefore == "" {
		t.Fatalf("first page = %+v", first)
	}
	second := getSummaries(t, srv, "?view=summary&state=closed&limit=2&before="+first.NextBefore)
	if len(second.Items) != 2 || second.Items[0].ID != "c2" || second.Items[1].ID != "c1" || second.NextBefore == "" {
		t.Fatalf("second page = %+v", second)
	}
	last := getSummaries(t, srv, "?view=summary&state=closed&limit=2&before="+second.NextBefore)
	if len(last.Items) != 1 || last.Items[0].ID != "c0" || last.NextBefore != "" {
		t.Fatalf("last page = %+v", last)
	}
	for _, query := range []string{"?view=summary&state=open", "?view=summary&limit=0", "?view=summary&state=closed&before=garbage", "?view=whole", "?state=closed"} {
		if rec := doReq(t, srv, http.MethodGet, "/api/factory/items"+query, nil, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("%s answered %d, want 400", query, rec.Code)
		}
	}
}

func TestFullListAndItemByIDAreUnchanged(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	item := summaryTestItem("a", "implementing", 6, at)
	closed := summaryTestItem("b", "closed", 2, at)
	srv := summaryRoute(t, &listAPI{items: []FactoryItem{item, closed}})

	rec := doReq(t, srv, http.MethodGet, "/api/factory/items", nil, nil)
	var list struct {
		Items []FactoryItem `json:"items"`
	}
	decodeBody(t, rec, &list)
	if len(list.Items) != 2 || len(list.Items[0].Rounds) != 6 || len(list.Items[0].Effects) != 6 || list.Items[0].Draft.Plan != item.Draft.Plan {
		t.Fatalf("the list without a view is not the whole records: %d items", len(list.Items))
	}

	rec = doReq(t, srv, http.MethodGet, "/api/factory/items/a", nil, nil)
	var one struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, rec, &one)
	want, _ := json.Marshal(item)
	got, _ := json.Marshal(one.Item)
	if !bytes.Equal(want, got) {
		t.Fatal("the item by id differs from the record")
	}
}

func TestItemsListAnswers304WhenUnchanged(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	api := &listAPI{items: []FactoryItem{summaryTestItem("a", "implementing", 3, at)}}
	srv := summaryRoute(t, api)

	for _, query := range []string{"?view=summary", ""} {
		rec := doReq(t, srv, http.MethodGet, "/api/factory/items"+query, nil, nil)
		etag := rec.Header().Get("ETag")
		if rec.Code != http.StatusOK || etag == "" {
			t.Fatalf("%q: first read = %d etag %q", query, rec.Code, etag)
		}
		again := doReq(t, srv, http.MethodGet, "/api/factory/items"+query, nil, map[string]string{"If-None-Match": etag})
		if again.Code != http.StatusNotModified || again.Body.Len() != 0 || again.Header().Get("ETag") != etag {
			t.Fatalf("%q: unchanged read = %d, %d body bytes, etag %q", query, again.Code, again.Body.Len(), again.Header().Get("ETag"))
		}
		list := doReq(t, srv, http.MethodGet, "/api/factory/items"+query, nil, map[string]string{"If-None-Match": `"other", ` + etag})
		if list.Code != http.StatusNotModified {
			t.Fatalf("%q: a validator in a list answered %d", query, list.Code)
		}
		stale := doReq(t, srv, http.MethodGet, "/api/factory/items"+query, nil, map[string]string{"If-None-Match": `"stale"`})
		if stale.Code != http.StatusOK || stale.Body.Len() == 0 {
			t.Fatalf("%q: a stale validator answered %d", query, stale.Code)
		}
	}

	// A change in the content moves the validator.
	rec := doReq(t, srv, http.MethodGet, "/api/factory/items?view=summary", nil, nil)
	etag := rec.Header().Get("ETag")
	api.items[0].Version++
	api.items[0].Title = "Renamed"
	moved := doReq(t, srv, http.MethodGet, "/api/factory/items?view=summary", nil, map[string]string{"If-None-Match": etag})
	if moved.Code != http.StatusOK || moved.Header().Get("ETag") == etag {
		t.Fatalf("a changed list answered %d with the same validator", moved.Code)
	}
}

// The web listener gzips the answer and weakens the validator; a client that
// echoes what it was sent must still get its 304, and the 304 names the same
// weak validator the full answer did.
func TestItemsListRevalidatesThroughTheGzipWrapper(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	srv := summaryRoute(t, &listAPI{items: []FactoryItem{summaryTestItem("a", "implementing", 3, at)}})
	gz := map[string]string{"Accept-Encoding": "gzip"}

	rec := doReq(t, srv, http.MethodGet, "/api/factory/items?view=summary", nil, gz)
	etag := rec.Header().Get("ETag")
	if rec.Header().Get("Content-Encoding") != "gzip" || !strings.HasPrefix(etag, "W/\"") {
		t.Fatalf("the gzipped answer carries encoding %q and etag %q, want a weak validator", rec.Header().Get("Content-Encoding"), etag)
	}
	if zr, err := gzip.NewReader(rec.Body); err != nil {
		t.Fatal(err)
	} else if _, err := io.ReadAll(zr); err != nil {
		t.Fatal(err)
	}

	for _, sent := range []string{etag, strings.TrimPrefix(etag, "W/")} {
		headers := map[string]string{"Accept-Encoding": "gzip", "If-None-Match": sent}
		again := doReq(t, srv, http.MethodGet, "/api/factory/items?view=summary", nil, headers)
		if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
			t.Fatalf("revalidating with %q answered %d with %d body bytes", sent, again.Code, again.Body.Len())
		}
		if again.Header().Get("ETag") != etag {
			t.Fatalf("the 304 names %q, the full answer named %q", again.Header().Get("ETag"), etag)
		}
		if again.Header().Get("Content-Encoding") != "" {
			t.Fatal("a 304 carries a content encoding")
		}
	}
}

func TestEtagMatchesIsWeakAndListAware(t *testing.T) {
	for _, tc := range []struct {
		header []string
		want   bool
	}{
		{[]string{`"x"`}, true},
		{[]string{`W/"x"`}, true},
		{[]string{`"y", W/"x"`}, true},
		{[]string{`"y"`, `"x"`}, true},
		{[]string{`*`}, true},
		{[]string{`"xx"`}, false},
		{nil, false},
	} {
		if got := etagMatches(tc.header, `"x"`); got != tc.want {
			t.Errorf("etagMatches(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
}

func TestFactorySummaryKeepsReviewChoiceAndDropsPlanEvidence(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	item := summaryTestItem("a", "implementing", 1, at)
	item.ReviewChoice = &FactoryReviewChoice{SkipIfClean: true, At: at}
	item.Rounds[0].PlanEvidence = &FactoryPlanEvidence{BaseSHA: "b", HeadSHA: "h", Checked: true}
	sum := factorySummarize(item)
	if sum.ReviewChoice == nil || !sum.ReviewChoice.SkipIfClean {
		t.Fatalf("summary review choice = %+v, want the person's choice kept", sum.ReviewChoice)
	}
	if len(sum.Rounds) > 0 && sum.Rounds[0].PlanEvidence != nil {
		t.Fatalf("summary round plan evidence = %+v, want it dropped", sum.Rounds[0].PlanEvidence)
	}
}

// TestSummaryListSizeBeforeAndAfter measures the list a phone polls, on a
// generated factory of about a hundred items with many rounds. The two numbers
// are the ones the change's commit message records.
func TestSummaryListSizeBeforeAndAfter(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	var items []FactoryItem
	for i := 0; i < 118; i++ {
		state := "implementing"
		if i%2 == 0 {
			state = "closed"
		}
		items = append(items, summaryTestItem(fmt.Sprintf("item-%03d", i), state, 4+i%12, at.Add(time.Duration(i)*time.Minute)))
	}
	srv := summaryRoute(t, &listAPI{items: items})
	read := func(query string) (plain, wire int) {
		rec := doReq(t, srv, http.MethodGet, "/api/factory/items"+query, nil, map[string]string{"Accept-Encoding": "gzip"})
		wire = rec.Body.Len()
		zr, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(zr)
		if err != nil {
			t.Fatal(err)
		}
		return len(b), wire
	}
	fullPlain, fullWire := read("")
	sumPlain, sumWire := read("?view=summary")
	t.Logf("118 items, rounds 4 to 15: full list %d bytes (%d gzipped), summary list %d bytes (%d gzipped)", fullPlain, fullWire, sumPlain, sumWire)
	if sumPlain*10 > fullPlain {
		t.Fatalf("the summary list is %d bytes beside %d for the full list", sumPlain, fullPlain)
	}
}

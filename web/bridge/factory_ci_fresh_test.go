package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// instantFreshContext returns a context whose wait between fresh-run reads
// returns at once, so a test of a late head takes no time.
func instantFreshContext() context.Context {
	return context.WithValue(context.Background(), factoryFreshWaitKey{}, func(context.Context, time.Duration) error { return nil })
}

// TestFactoryGitHubFreshRunWaitsForTheNewHead proves GitHub's acceptance of the
// update is followed by reads of the pull request until its head moves: the old
// head twice and then the merge.
func TestFactoryGitHubFreshRunWaitsForTheNewHead(t *testing.T) {
	gets := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/update-branch") {
			fmt.Fprint(w, `{"message":"Updating pull request branch."}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/pulls/472") {
			gets++
			sha := "head"
			if gets >= 3 {
				sha = "merged-head"
			}
			fmt.Fprintf(w, `{"number":472,"html_url":"https://github.com/o/r/pull/472","node_id":"node","state":"open","draft":true,"head":{"ref":"marshal/factory/item","sha":%q},"base":{"ref":"main","sha":"main-now"}}`, sha)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	pr := FactoryPR{Number: 472, HeadSHA: "head", HeadRef: "marshal/factory/item", BaseRef: "main"}
	run, err := (&githubForge{client: srv.Client()}).FreshFactoryCheck(instantFreshContext(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, pr, CheckInfo{Name: "build"}, Credential{})
	if err != nil {
		t.Fatal(err)
	}
	if gets != 3 {
		t.Fatalf("read the pull request %d times, want it polled until the head moved on the third", gets)
	}
	if run.HeadSHA != "merged-head" || run.BaseSHA != "main-now" || run.Pending {
		t.Fatalf("fresh run = %+v, want the late merge head on the target as it is now", run)
	}
}

// TestFactoryGitHubFreshRunAnswersPendingWhenTheHeadIsLate proves a pull request
// that still shows the old head after the wait is a pending fresh run, and a
// read that fails while the head is on its way is pending too: the request was
// accepted.
func TestFactoryGitHubFreshRunAnswersPendingWhenTheHeadIsLate(t *testing.T) {
	gets := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/update-branch") {
			fmt.Fprint(w, `{"message":"Updating pull request branch."}`)
			return
		}
		gets++
		fmt.Fprintf(w, `{"number":472,"html_url":"https://github.com/o/r/pull/472","node_id":"node","state":"open","draft":true,"head":{"ref":"marshal/factory/item","sha":"head"},"base":{"ref":"main","sha":"main-now"}}`)
	}))
	defer srv.Close()
	pr := FactoryPR{Number: 472, HeadSHA: "head", HeadRef: "marshal/factory/item", BaseRef: "main"}
	run, err := (&githubForge{client: srv.Client()}).FreshFactoryCheck(instantFreshContext(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, pr, CheckInfo{Name: "build"}, Credential{})
	if err != nil {
		t.Fatal(err)
	}
	if !run.Pending || run.HeadSHA != "" {
		t.Fatalf("a head that never arrived: run=%+v, want a pending fresh run", run)
	}
	if gets < 2 {
		t.Fatalf("read the pull request %d time(s), want the head polled", gets)
	}

	// A read that fails while the head is on its way is pending too.
	failed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/update-branch") {
			fmt.Fprint(w, `{"message":"Updating pull request branch."}`)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"message":"boom"}`)
	}))
	defer failed.Close()
	run, err = (&githubForge{client: failed.Client()}).FreshFactoryCheck(instantFreshContext(), Repo{URL: "https://github.com/o/r", APIBase: failed.URL}, pr, CheckInfo{Name: "build"}, Credential{})
	if err != nil || !run.Pending || run.HeadSHA != "" {
		t.Fatalf("a failed read during the wait: run=%+v err=%v, want a pending fresh run", run, err)
	}
}

// The stale failure of Native apps 5: a failed check whose run merged the
// item's head with an older target ("old-main"), the target now passing the
// check at its head ("main-now").
func staleFailureObservation(i FactoryItem, runBase, target, checkID, checkURL string) FactoryObservation {
	obs := ciObservation(i, "failed")
	obs.CheckReRunnable = true
	obs.CheckFreshRunnable = true
	obs.TargetChecked = true
	obs.TargetCheckHead = target
	if len(obs.CI.Checks) == 1 {
		obs.CI.Checks[0].ID = checkID
		obs.CI.Checks[0].URL = checkURL
		obs.CI.Checks[0].RunBase = runBase
	}
	return obs
}

// TestFactoryGitHubCheckRecordsTheRunsBase is design D6's first rule of
// fresh-ci-run at the wire: a failed check whose run is a pull_request run
// records the base the run merged the item's head with, and a forge that cannot
// say — a push run, or a commit status — leaves it empty, which is the stale
// case.
func TestFactoryGitHubCheckRecordsTheRunsBase(t *testing.T) {
	for _, tc := range []struct {
		name      string
		checkRuns string
		statuses  string
		runBase   string
	}{
		{
			name:      "a pull_request run",
			checkRuns: `{"total_count":1,"check_runs":[{"id":7,"name":"build","head_sha":"head","status":"completed","conclusion":"failure","app":{"id":1},"pull_requests":[{"number":472,"base":{"ref":"main","sha":"old-main"}}]}]}`,
			statuses:  `[]`,
			runBase:   "old-main",
		},
		{
			name:      "a push run cannot say",
			checkRuns: `{"total_count":1,"check_runs":[{"id":7,"name":"build","head_sha":"head","status":"completed","conclusion":"failure","app":{"id":1}}]}`,
			statuses:  `[]`,
			runBase:   "",
		},
		{
			name:      "a commit status cannot say",
			checkRuns: `{"total_count":0,"check_runs":[]}`,
			statuses:  `[{"id":8,"context":"build","state":"failure","created_at":"2026-12-15T09:00:00Z"}]`,
			runBase:   "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "/check-runs/") {
					fmt.Fprint(w, `{"output":{"text":"boom"}}`)
					return
				}
				if strings.HasSuffix(r.URL.Path, "/check-runs") {
					fmt.Fprint(w, tc.checkRuns)
					return
				}
				fmt.Fprint(w, tc.statuses)
			}))
			defer srv.Close()
			ci, err := (&githubForge{srv.Client()}).ObserveFactoryCI(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, "head", Credential{})
			if err != nil || !ci.Complete || len(ci.Checks) != 1 {
				t.Fatalf("ci=%+v err=%v", ci, err)
			}
			if got := ci.Checks[0].RunBase; got != tc.runBase {
				t.Fatalf("run base = %q, want %q", got, tc.runBase)
			}
		})
	}
}

// TestFactoryGitHubFreshRunUpdatesTheBranchWithTheTarget holds the fresh run's
// means at the wire: GitHub's pull request branch update, which merges the
// target into the head when it merges cleanly, and the head it reports after
// it. A branch GitHub will not update, and one it updates to the same head,
// asks for no fresh run.
func TestFactoryGitHubFreshRunUpdatesTheBranchWithTheTarget(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/update-branch") {
			path = r.URL.Path
			fmt.Fprint(w, `{"message":"Updating pull request branch."}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/pulls/472") {
			fmt.Fprintf(w, `{"number":472,"html_url":"https://github.com/o/r/pull/472","node_id":"node","state":"open","draft":true,"head":{"ref":"marshal/factory/item","sha":"merged-head"},"base":{"ref":"main","sha":"main-now"}}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	g := &githubForge{client: srv.Client()}
	pr := FactoryPR{Number: 472, HeadSHA: "head", HeadRef: "marshal/factory/item", BaseRef: "main"}
	run, err := g.FreshFactoryCheck(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, pr, CheckInfo{Name: "build"}, Credential{})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/repos/o/r/pulls/472/update-branch" {
		t.Fatalf("fresh run asked %q, want the pull request branch update", path)
	}
	if run.HeadSHA != "merged-head" || run.BaseSHA != "main-now" {
		t.Fatalf("fresh run = %+v, want the merged head on the target as it is now", run)
	}

	// GitHub accepted the request and has not pushed the merge yet: the head
	// is still the old one, so the fresh run is pending, not skipped.
	same := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/update-branch") {
			fmt.Fprint(w, `{"message":"Updating pull request branch."}`)
			return
		}
		fmt.Fprintf(w, `{"number":472,"html_url":"https://github.com/o/r/pull/472","node_id":"node","state":"open","draft":true,"head":{"ref":"marshal/factory/item","sha":"head"},"base":{"ref":"main","sha":"main-now"}}`)
	}))
	defer same.Close()
	run, err = (&githubForge{client: same.Client()}).FreshFactoryCheck(instantFreshContext(), Repo{URL: "https://github.com/o/r", APIBase: same.URL}, pr, CheckInfo{Name: "build"}, Credential{})
	if err != nil || run.HeadSHA != "" || !run.Pending {
		t.Fatalf("a head that has not arrived yet: run=%+v err=%v, want a pending fresh run", run, err)
	}

	// GitHub will not update the branch: it conflicts with its target, which the
	// factory repairs itself, so nothing fresh was asked for.
	refused := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		fmt.Fprint(w, `{"message":"This branch cannot be updated because it is not behind the base branch"}`)
	}))
	defer refused.Close()
	_, err = (&githubForge{client: refused.Client()}).FreshFactoryCheck(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: refused.URL}, pr, CheckInfo{Name: "build"}, Credential{})
	if !errors.Is(err, ErrFactoryCheckFreshUnsupported) {
		t.Fatalf("a branch GitHub will not update answered %v, want a fresh run not asked for", err)
	}

	// Another update of the branch is in progress: that is transient, so the
	// check is not recorded skipped and the next pass asks again.
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, `{"message":"Updating pull request branch is in progress"}`)
	}))
	defer busy.Close()
	_, err = (&githubForge{client: busy.Client()}).FreshFactoryCheck(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: busy.URL}, pr, CheckInfo{Name: "build"}, Credential{})
	if err == nil || errors.Is(err, ErrFactoryCheckFreshUnsupported) {
		t.Fatalf("an update in progress answered %v, want a transient failure and not a fresh run skipped", err)
	}
}

// TestFactoryStaleFailureGetsAFreshRun replays Native apps 5 (design D6,
// fresh-ci-run): a failed check whose run merged the item's head with an older
// target, the target now passing the check. The factory asks for a fresh run,
// not a re-run of the old merge, and the new head's failure is re-run in place
// as today.
func TestFactoryStaleFailureGetsAFreshRun(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := staleFailureObservation(i, "old-main", "main-now", "7", "https://ci.example/failed/7")

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("a stale failure raised a decision: %+v", got.Decision)
	}
	if e == nil || e.Kind != "freshrun" {
		t.Fatalf("a stale failure derived %+v, want a fresh run, not a re-run", e)
	}
	if e.WorkerRole != "" {
		t.Fatalf("a fresh run asked a %s worker, want none: the forge runs it", e.WorkerRole)
	}
	if len(got.Rounds) != 1 {
		t.Fatalf("a stale failure opened a round: %+v", got.Rounds)
	}
	if r := got.Rounds[0]; r.TargetHead != "main-now" {
		t.Fatalf("the round's target head = %q, want the target the pass read", r.TargetHead)
	}

	// The fresh run merged the target into the head and pushed it: the item
	// waits on the new head's checks, and the round stands on it.
	merged, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "merged-head", TreeSHA: "merged-tree", BaseSHA: "main-now"}, published.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	r := merged.Rounds[0]
	if r.HeadSHA != "merged-head" || r.TreeSHA != "merged-tree" || r.BaseSHA != "main-now" || merged.State != "checking" {
		t.Fatalf("after the fresh run: round=%+v state=%s, want the item waiting on the merged head's checks", r, merged.State)
	}
	if len(r.Reruns) != 0 || r.CI != nil || merged.PRs[0].HeadSHA != "merged-head" {
		t.Fatalf("the fresh run kept the old head's evidence: reruns=%+v ci=%+v pr=%+v", r.Reruns, r.CI, merged.PRs[0])
	}
	if !factoryHistoryHas(merged, factoryEventChecksStarted) {
		t.Fatalf("the journal does not say the fresh run pushed a head: %+v", merged.History)
	}

	// A failure of the new head, whose run merged the target as it is now, is
	// re-run in place as today.
	next := staleFailureObservation(merged, "main-10", "main-10", "8", "https://ci.example/failed/8")
	_, e, err = AdvanceFactory(merged, next, published.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "rerun" {
		t.Fatalf("a failure on the target as it is now derived %+v, want a re-run", e)
	}
}

// TestFactoryCurrentRunIsStillRerunInPlace proves a failed check whose run
// merged the target branch as it is now is re-run in place, as it always was.
func TestFactoryCurrentRunIsStillRerunInPlace(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := staleFailureObservation(i, "main-now", "main-now", "7", "https://ci.example/failed/7")

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil || e == nil || e.Kind != "rerun" {
		t.Fatalf("a run on the target as it is now derived %+v decision=%+v, want a re-run", e, got.Decision)
	}
}

// TestFactoryStaleFailureWithoutAFreshRunGoesBack proves a forge that cannot
// ask for a fresh run goes back as today, and one that cannot after it began
// records the check as skipped so it is not asked for again.
func TestFactoryStaleFailureWithoutAFreshRunGoesBack(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := staleFailureObservation(i, "old-main", "main-now", "7", "https://ci.example/failed/7")
	obs.CheckFreshRunnable = false

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("a forge without fresh runs derived %+v, want the implementer sent back", e)
	}
	if rec := got.Rounds[0]; rec.TargetHead != "main-now" {
		t.Fatalf("the round's target head = %q, want the target the pass read", rec.TargetHead)
	}

	// A forge that offers one, and cannot ask for it: the check is recorded
	// skipped, and the item goes back as it always did.
	i, published = parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs = staleFailureObservation(i, "old-main", "main-now", "7", "https://ci.example/failed/7")
	got, e, err = AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "freshrun" {
		t.Fatalf("a stale failure derived %+v err=%v, want a fresh run", e, err)
	}
	next, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Reruns: []FactoryCheckRerun{{
		Key: conflictCheck, FailedID: "7", FailedURL: "https://ci.example/failed/7", Skipped: true,
	}}}, published.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if r := next.Rounds[0]; len(r.Reruns) != 1 || !r.Reruns[0].Skipped {
		t.Fatalf("the round did not record the fresh run skipped: %+v", r.Reruns)
	}
	_, e, err = AdvanceFactory(next, obs, published.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("after a skipped fresh run derived %+v, want the implementer sent back", e)
	}
}

// freshForge is a forge double that records a fresh-run request and a re-run,
// so the fresh-run effect can be held to asking the forge for a fresh run of
// the item's head and never for a re-run of the failed report.
type freshForge struct {
	*factoryForgeCore
	fresh   []CheckInfo
	reruns  []CheckInfo
	run     FactoryFreshRun
	rerunTo error
}

func (f *freshForge) FreshFactoryCheck(_ context.Context, _ Repo, _ FactoryPR, check CheckInfo, _ Credential) (FactoryFreshRun, error) {
	f.fresh = append(f.fresh, check)
	return f.run, f.rerunTo
}

func (f *freshForge) ReRunFactoryCheck(_ context.Context, _ Repo, check CheckInfo, _ Credential) error {
	f.reruns = append(f.reruns, check)
	return nil
}

func freshTestItem() FactoryItem {
	i := rerunTestItem()
	i.PRs = []FactoryPR{{Number: 472, NodeID: "node", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "old-main"}}
	i.Rounds[0].TargetHead = "main-now"
	i.Rounds[0].CI.Checks[0].RunBase = "old-main"
	return i
}

func testFreshRunReview(t *testing.T, proven, faults bool, kind, role string) {
	t.Helper()
	i, at := parkedDeliveryItem(60)
	reviewParked(t, &i, at)
	if faults {
		i.Rounds[0].Review.Findings = []ReviewFinding{{Severity: "should-fix", Title: "Handle empty input"}}
	}
	i, e, err := AdvanceFactory(i, staleFailureObservation(i, "old-main", "main-now", "7", "https://ci.example/failed/7"), at.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "freshrun" {
		t.Fatalf("effect=%+v err=%v, want a fresh run", e, err)
	}
	f := &freshForge{factoryForgeCore: &factoryForgeCore{}, run: FactoryFreshRun{HeadSHA: "merged-head", BaseSHA: "main-now"}}
	effects := &factoryEffects{
		openForge: openForgeWith(f, f),
		freshTree: func(context.Context, FactoryItem, string) (string, error) { return "merged-tree", nil },
		mergedTarget: func(_ context.Context, _ FactoryItem, old, newHead string) bool {
			if old != "head" || newHead != "merged-head" {
				t.Fatalf("unexpected merge proof heads: %q, %q", old, newHead)
			}
			return proven
		},
	}
	out, err := effects.Execute(context.Background(), i, *e)
	if err != nil || (out.Report != nil) != proven {
		t.Fatalf("report=%+v err=%v, proven=%v", out.Report, err, proven)
	}
	i, err = CompleteFactoryEffect(i, e.ID, out, at.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if factoryRoundReviewed(i, i.Rounds[0]) != (proven && !faults) {
		t.Fatal("unexpected readiness of review after fresh run")
	}
	_, e, err = AdvanceFactory(i, ciObservation(i, "passed"), at.Add(3*time.Minute))
	if err != nil || e == nil || e.Kind != kind || e.WorkerRole != role {
		t.Fatalf("effect=%+v err=%v, want %s/%s", e, err, kind, role)
	}
}

func TestFactoryFreshRunCarriesTheReview(t *testing.T) {
	testFreshRunReview(t, true, false, "set_ready", "")
}
func TestFactoryFreshRunWithFaultsGoesToTheImplementer(t *testing.T) {
	testFreshRunReview(t, true, true, "resume", "implementer")
}
func TestFactoryFreshRunNotProvenIsReviewed(t *testing.T) {
	testFreshRunReview(t, false, false, "review", "reviewer")
}

// TestFactoryFreshRunEffectAsksForAFreshRunNotAReRun proves the fresh-run
// effect asks the forge for a fresh run of the item's head and never for a
// re-run of the failed report, and journals the head the means pushed.
func TestFactoryFreshRunEffectAsksForAFreshRunNotAReRun(t *testing.T) {
	f := &freshForge{factoryForgeCore: &factoryForgeCore{}, run: FactoryFreshRun{HeadSHA: "merged-head", BaseSHA: "main-now"}}
	effects := &factoryEffects{
		openForge: openForgeWith(f, f),
		freshTree: func(context.Context, FactoryItem, string) (string, error) {
			return "merged-tree", nil
		},
	}
	e := FactoryEffect{ID: "freshrun-1", Kind: "freshrun", Status: "dispatched", ExpectedHead: "head"}
	out, err := effects.Execute(context.Background(), freshTestItem(), e)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.fresh) != 1 || len(f.reruns) != 0 {
		t.Fatalf("fresh=%d rerun=%d, want one fresh run asked and no re-run", len(f.fresh), len(f.reruns))
	}
	if out.HeadSHA != "merged-head" || out.TreeSHA != "merged-tree" || out.BaseSHA != "main-now" || !out.Confirmed {
		t.Fatalf("fresh run outcome = %+v, want the head the means pushed, journalled like any push", out)
	}
	if len(out.Reruns) != 0 {
		t.Fatalf("a fresh run that moved the head recorded re-runs: %+v", out.Reruns)
	}

	// A forge that cannot ask for a fresh run records the check skipped.
	f = &freshForge{factoryForgeCore: &factoryForgeCore{}, rerunTo: ErrFactoryCheckFreshUnsupported}
	effects = &factoryEffects{openForge: openForgeWith(f, f)}
	out, err = effects.Execute(context.Background(), freshTestItem(), e)
	if err != nil {
		t.Fatalf("an unsupported fresh run failed the effect: %v", err)
	}
	if !out.Confirmed || len(out.Reruns) != 1 || !out.Reruns[0].Skipped || out.HeadSHA != "" {
		t.Fatalf("fresh run outcome = %+v, want the check recorded skipped", out)
	}

	// The branch already had the target in it: the means pushed nothing and
	// reported no head. The check is recorded skipped, so the next pass does
	// not ask for the same fresh run again, and the item goes back for repair.
	f = &freshForge{factoryForgeCore: &factoryForgeCore{}}
	effects = &factoryEffects{openForge: openForgeWith(f, f)}
	out, err = effects.Execute(context.Background(), freshTestItem(), e)
	if err != nil {
		t.Fatalf("a no-move fresh run failed the effect: %v", err)
	}
	if !out.Confirmed || len(out.Reruns) != 1 || !out.Reruns[0].Skipped || out.HeadSHA != "" {
		t.Fatalf("fresh run outcome = %+v, want the check recorded skipped", out)
	}
	pending := freshTestItem()
	pending.Effects = []FactoryEffect{e}
	next, err := CompleteFactoryEffect(pending, e.ID, out, time.Date(2026, 12, 17, 9, 1, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if r := next.Rounds[0]; len(r.Reruns) != 1 || !r.Reruns[0].Skipped {
		t.Fatalf("the round did not record the no-move fresh run skipped: %+v", r.Reruns)
	}
	// The next pass does not ask for the same fresh run again: the item goes
	// back for repair as a forge that cannot ask for one does.
	obs := staleFailureObservation(next, "old-main", "main-now", "7", "https://ci.example/failed/7")
	after, e2, err := AdvanceFactory(next, obs, time.Date(2026, 12, 17, 9, 2, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if e2 == nil || e2.Kind != "resume" || e2.WorkerRole != "implementer" {
		t.Fatalf("after a no-move fresh run derived %+v, want the implementer sent back and no fresh run asked again (item=%+v)", e2, after.State)
	}

	// A head that moved with no tree the bridge could read leaves the effect
	// uncertain: the moved head is not dropped with nothing recorded.
	f = &freshForge{factoryForgeCore: &factoryForgeCore{}, run: FactoryFreshRun{HeadSHA: "merged-head", BaseSHA: "main-now"}}
	effects = &factoryEffects{
		openForge: openForgeWith(f, f),
		freshTree: func(context.Context, FactoryItem, string) (string, error) {
			return "", nil
		},
	}
	_, err = effects.Execute(context.Background(), freshTestItem(), e)
	if !errors.Is(err, ErrFactoryUncertain) {
		t.Fatalf("a moved head with no tree answered %v, want an uncertain outcome", err)
	}
}

// TestFactoryStackedFailureIsRerunInPlace proves a stacked item's failed check
// whose run merged the current head of its stack's base branch is re-run in
// place, not treated as a stale run on an older base (design D1, D6).
func TestFactoryStackedFailureIsRerunInPlace(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	i.Stack = &FactoryStack{BaseBranch: "stack-base", Kind: factoryStackNeed, State: factoryStackWaiting}
	i.PRs[0].BaseRef = "stack-base"
	obs := staleFailureObservation(i, "stack-head", "stack-head", "7", "https://ci.example/failed/7")

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("a stacked item's current failure raised a decision: %+v", got.Decision)
	}
	if e == nil || e.Kind != "rerun" {
		t.Fatalf("a stacked failure on the stack base's head derived %+v, want a re-run in place", e)
	}
}

// TestFactoryStackedRepairIsNotAConflict proves a stacked item's repair round
// for a failure on the current head of its stack base is a repair cause, not a
// conflict merge (design D1, D6).
func TestFactoryStackedRepairIsNotAConflict(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	i := loopItem()
	i.Stack = &FactoryStack{BaseBranch: "stack-base", Kind: factoryStackNeed, State: factoryStackWaiting}
	i.State = "repairing"
	i.Rounds = []FactoryRound{{
		Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree",
		TargetHead: "stack-head",
		CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
			Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "failure", RunBase: "stack-head", LogTail: "the suite failed",
		}}},
	}}
	i.Effects = []FactoryEffect{{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}

	_ = factoryNext(&i, "implement", "implementer", 2, now)
	causes := i.Rounds[1].Causes
	if !factoryCausesContain(causes, contract.FactoryRoundCauseCI) || factoryCausesContain(causes, contract.FactoryRoundCauseConflict) {
		t.Fatalf("causes = %v, want a ci repair and no conflict", causes)
	}
}

// TestFactoryRepairPromptNamesTheStackBase proves a stacked item's repair prompt
// names the branch its work builds on, not the target branch, for the fetch and
// merge it tells the implementer to run (design D4).
func TestFactoryRepairPromptNamesTheStackBase(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	i := stalePromptItem("old-stack")
	i.Stack = &FactoryStack{BaseBranch: "stack-base", Kind: factoryStackNeed, State: factoryStackWaiting}
	i.Rounds[0].TargetHead = "stack-now"
	e := factoryNext(&i, "implement", "implementer", 2, now)
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "git fetch origin stack-base") {
		t.Fatalf("the prompt does not tell the implementer to fetch the stack base branch:\n%s", prompt)
	}
	if strings.Contains(prompt, "git fetch origin main") {
		t.Fatalf("a stacked item's prompt told the implementer to fetch main:\n%s", prompt)
	}
	if !strings.Contains(prompt, "the branch this work builds on") {
		t.Fatalf("the prompt does not name the branch the work builds on:\n%s", prompt)
	}
}

// TestFactoryRepairPromptNamesTheBaseTheRunTested proves design D6's
// fresh-ci-run prompt rule: a repair sent for a failed check names the base the
// failing run merged with, and when that is not the target branch's head it
// tells the implementer to merge the target and reproduce on the merge before
// changing code.
func TestFactoryRepairPromptNamesTheBaseTheRunTested(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)

	t.Run("a run on the target as it is now", func(t *testing.T) {
		i := stalePromptItem("main-now")
		e := factoryNext(&i, "implement", "implementer", 2, now)
		prompt, err := BuildFactoryPrompt(i, *e)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(prompt, "That check ran on your head merged with the target commit main-now.") {
			t.Fatalf("the prompt does not name the base the failing run merged with:\n%s", prompt)
		}
		if strings.Contains(prompt, "git merge main") {
			t.Fatalf("a run on the target as it is now told the implementer to merge it:\n%s", prompt)
		}
	})

	t.Run("a run on an older target", func(t *testing.T) {
		i := stalePromptItem("old-main")
		e := factoryNext(&i, "implement", "implementer", 2, now)
		prompt, err := BuildFactoryPrompt(i, *e)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"merged with the target commit old-main",
			"older target",
			"main-now",
			"reproduce the failure on the merge before you change any code",
			"git fetch origin main, then git merge main-now",
		} {
			if !strings.Contains(prompt, want) {
				t.Errorf("the prompt lacks %q:\n%s", want, prompt)
			}
		}
	})
}

// stalePromptItem is an item whose newest round's failed check ran against the
// target as it is now ("main-now") on the surface and older, in the failure,
// when the round recorded the target head the factory read (design D6,
// fresh-ci-run).
func stalePromptItem(runBase string) FactoryItem {
	i := loopItem()
	i.State = "repairing"
	i.Rounds = []FactoryRound{{
		Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree",
		TargetHead: "main-now",
		CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
			Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "failure", RunBase: runBase, LogTail: "the suite failed",
		}}},
	}}
	i.Effects = []FactoryEffect{{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}
	return i
}

// TestFactoryStaleFailureRoundCostsNoRoundAndNoNoProgress proves design D4
// and D6's no-round-on-an-old-merge rule: a round whose only failing checks
// ran against an older target costs no repair allowance — its cause is a merge
// of the target, which is free — and a no_progress stop does not follow from
// it. A round whose checks are on the target as it is now costs as today.
func TestFactoryStaleFailureRoundCostsNoRoundAndNoNoProgress(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)

	staleRound := func(runBase string) FactoryItem {
		i := loopItem()
		i.State = "repairing"
		i.Rounds = []FactoryRound{{
			Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree",
			TargetHead: "main-now",
			CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
				Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "failure", RunBase: runBase, LogTail: "the suite failed",
			}}},
		}}
		i.Effects = []FactoryEffect{{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}
		return i
	}

	for _, tc := range []struct {
		name    string
		runBase string
		stale   bool
	}{
		{"an older target", "old-main", true},
		{"the target as it is now", "main-now", false},
		// A check the forge could not place: decision 4 costs no allowance
		// only for a round whose checks ran against an older target, and an
		// unknown base does not say that, so it costs as today.
		{"a run the forge could not place", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := staleRound(tc.runBase)
			_ = factoryNext(&i, "implement", "implementer", 2, now)
			causes := i.Rounds[1].Causes
			if tc.stale {
				if !factoryCausesContain(causes, contract.FactoryRoundCauseConflict) || factoryCausesContain(causes, contract.FactoryRoundCauseCI) {
					t.Fatalf("causes = %v, want a merge of the target and no ci repair", causes)
				}
			} else if !factoryCausesContain(causes, contract.FactoryRoundCauseCI) {
				t.Fatalf("causes = %v, want the failed check as a repair", causes)
			}
			if got := factoryRoundSpends(causes); got != !tc.stale {
				t.Fatalf("factoryRoundSpends(%v) = %v, want the allowance spent only for a check on the target as it is now", causes, got)
			}
			if got := factoryRepairRounds(i); got != map[bool]int{true: 1, false: 2}[tc.stale] {
				t.Fatalf("repair rounds = %d, want 1 for the round the work itself opened and none for an old merge", got)
			}
		})
	}

	// A repair round that left the tracked tree unchanged after a round whose
	// only failing checks ran against an older target is not a no_progress stop:
	// the round before it never called for the repair.
	unchanged := func(runBase string) FactoryItem {
		i := loopItem()
		i.State = "repairing"
		i.Grants[0].At = now.Add(-2 * time.Hour)
		i.Rounds = []FactoryRound{
			{
				Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree",
				TargetHead: "main-now",
				CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
					Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "failure", RunBase: runBase, LogTail: "the suite failed",
				}}},
				FinishedAt: now.Add(-time.Hour),
			},
			{
				Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree",
				Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, HeadSHA: "head", BaseSHA: "base", Findings: []ReviewFinding{{
					Title: "the gate is broken", Severity: "blocking", Path: "web/bridge/factory_gate.go", Line: 7,
				}}},
				FinishedAt: now.Add(-30 * time.Minute),
			},
		}
		i.Effects = []FactoryEffect{
			{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1},
			{ID: "implement-2", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 2, ApprovalRevision: 1},
		}
		return i
	}
	if factoryNoProgressRepair(unchanged("old-main")) {
		t.Fatal("a rewrite of a round whose failing checks ran against an older target raised a no_progress stop")
	}
	if !factoryNoProgressRepair(unchanged("main-now")) {
		t.Fatal("a repair that changed nothing after a check on the target as it is now raised no no_progress stop")
	}
}

// freshRunOnMerged drives the first stale failure of a delivery item through
// its fresh run and returns the item on the merged head, the time it completed
// and the target the fresh run merged.
func freshRunOnMerged(t *testing.T, runBase, target, checkID, checkURL, mergedHead string, at time.Time) (FactoryItem, time.Time) {
	t.Helper()
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := staleFailureObservation(i, runBase, target, checkID, checkURL)
	got, e, err := AdvanceFactory(i, obs, at)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "freshrun" {
		t.Fatalf("a stale failure derived %+v, want a fresh run", e)
	}
	merged, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{
		EffectID: e.ID, Confirmed: true, HeadSHA: mergedHead, TreeSHA: mergedHead + "-tree", BaseSHA: target,
	}, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !factoryRoundHadFreshRun(merged.Rounds[0], conflictCheck) {
		t.Fatalf("the fresh run did not record its check on the round: %+v", merged.Rounds[0].FreshRuns)
	}
	// The review that ran beside the old head's checks describes the head the
	// fresh run made, as a review of the merged head does.
	if r := &merged.Rounds[0]; r.Review != nil {
		r.Review.HeadSHA = mergedHead
		r.Review.BaseSHA = target
	}
	return merged, at.Add(time.Minute)
}

func freshRunOutcomes(got FactoryItem) int {
	n := 0
	for _, e := range got.Effects {
		if e.Kind == "freshrun" {
			n++
		}
	}
	return n
}

func freshRunRepair(got FactoryItem, e *FactoryEffect) bool {
	if e == nil {
		return false
	}
	return (e.Kind == "resume" && e.WorkerRole == "implementer") ||
		(e.Kind == "implement" && e.WorkerRole == "implementer")
}

// TestFactoryFreshRunIsAskedOncePerCheck is spec N1 to N3: a check that failed
// on an older target gets one fresh run, and when it fails again while the
// target has moved once more, the next step is a re-run in place and then a
// repair — never a second fresh run.
func TestFactoryFreshRunIsAskedOncePerCheck(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	merged, at := freshRunOnMerged(t, "old-main", "main-now", "7", "https://ci.example/failed/7", "merged-head", at)
	if freshRunOutcomes(merged) != 1 {
		t.Fatalf("the fresh run was derived %d times, want once", freshRunOutcomes(merged))
	}

	// The check fails again on the merged head while the target has moved once
	// more: the run merged main-now, which is no longer the target's head.
	next := staleFailureObservation(merged, "main-now", "main-10", "8", "https://ci.example/failed/8")
	got, e, err := AdvanceFactory(merged, next, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "rerun" {
		t.Fatalf("a check failing again after its fresh run derived %+v, want a re-run in place and no second fresh run", e)
	}
	if freshRunOutcomes(got) != 1 {
		t.Fatalf("a second fresh run was derived: %+v", got.Effects)
	}

	// The re-run failed too: the next step is a repair, still with no fresh run.
	requested := at.Add(2 * time.Minute)
	rerun, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{
		EffectID: e.ID, Confirmed: true,
		Reruns: []FactoryCheckRerun{{Key: conflictCheck, FailedID: "8", FailedURL: "https://ci.example/failed/8", RequestedAt: &requested}},
	}, requested)
	if err != nil {
		t.Fatal(err)
	}
	again := staleFailureObservation(rerun, "main-10", "main-10", "9", "https://ci.example/failed/9")
	repaired, e2, err := AdvanceFactory(rerun, again, requested.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !freshRunRepair(repaired, e2) {
		t.Fatalf("a check that failed again after its fresh run and re-run derived %+v, want a repair", e2)
	}
	if e2.Kind == "freshrun" || freshRunOutcomes(repaired) != 1 {
		t.Fatalf("a second fresh run was derived after the re-run: %+v", repaired.Effects)
	}
	// The journal says once that the fresh run did not help.
	noted := 0
	for _, ev := range repaired.History {
		if ev.Kind == "ci_fresh_failed" {
			noted++
			if !strings.Contains(ev.Message, "the check build failed again after a fresh run on") ||
				!strings.Contains(ev.Message, "; it is repaired") {
				t.Fatalf("the ci_fresh_failed entry reads %q", ev.Message)
			}
		}
	}
	if noted != 1 {
		t.Fatalf("the fresh-run failure was journalled %d times, want once", noted)
	}
}

// TestFactoryFreshRunFailureWithoutAReRunIsRepaired is spec N2 for a forge with
// no in-place re-run: the check that failed after its fresh run is repaired
// directly, on the target's head as it is now.
func TestFactoryFreshRunFailureWithoutAReRunIsRepaired(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	merged, at := freshRunOnMerged(t, "old-main", "main-now", "7", "https://ci.example/failed/7", "merged-head", at)

	next := staleFailureObservation(merged, "main-now", "main-10", "8", "https://ci.example/failed/8")
	next.CheckReRunnable = false
	got, e, err := AdvanceFactory(merged, next, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !freshRunRepair(got, e) {
		t.Fatalf("a fresh-run failure on a forge with no re-run derived %+v, want a repair", e)
	}
	if freshRunOutcomes(got) != 1 {
		t.Fatalf("a second fresh run was derived: %+v", got.Effects)
	}
}

// TestFactoryRepairAfterAFreshRunIsACIRepair is spec N3: the repair is a ci
// repair, not a merge of the target, and it spends the allowance.
func TestFactoryRepairAfterAFreshRunIsACIRepair(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	i := loopItem()
	i.State = "repairing"
	i.Rounds = []FactoryRound{{
		Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree",
		TargetHead: "main-now",
		FreshRuns:  []FactoryCheckKey{conflictCheck},
		CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
			Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "failure", RunBase: "old-main", LogTail: "the suite failed",
		}}},
	}}
	i.Effects = []FactoryEffect{{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}

	if factoryRoundChecksStale(i.Rounds[0]) {
		t.Fatal("a check that had its fresh run still reads as an old-target merge")
	}
	_ = factoryNext(&i, "implement", "implementer", 2, now)
	causes := i.Rounds[1].Causes
	if !factoryCausesContain(causes, contract.FactoryRoundCauseCI) || factoryCausesContain(causes, contract.FactoryRoundCauseConflict) {
		t.Fatalf("causes = %v, want a ci repair and no conflict", causes)
	}
	if !factoryRoundSpends(causes) {
		t.Fatalf("causes = %v, want the repair to spend the allowance", causes)
	}
}

// TestFactoryFreshRunFailureTheTargetSharesStillWaits is spec N2's first rule:
// a failure the target's head also has waits on the target, even when the check
// already had its fresh run.
func TestFactoryFreshRunFailureTheTargetSharesStillWaits(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	merged, at := freshRunOnMerged(t, "old-main", "main-now", "7", "https://ci.example/failed/7", "merged-head", at)

	next := staleFailureObservation(merged, "main-now", "main-10", "8", "https://ci.example/failed/8")
	next.TargetFailed = []FactoryCheckKey{conflictCheck}
	got, e, err := AdvanceFactory(merged, next, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if wait, ok := factoryRoundTargetWait(got); e != nil || !ok || wait.TargetHead != "main-10" || got.State != "checking" {
		t.Fatalf("a failure the target shares derived effect=%+v decision=%+v wait=%+v ok=%v, want a wait on the target", e, got.Decision, wait, ok)
	}
	if factoryHistoryHas(got, "ci_fresh_failed") {
		t.Fatalf("a wait on the target journalled the failure as repaired: %+v", got.History)
	}
}

// TestFactoryAnotherCheckMayAskForItsOwnFreshRun is spec N4: a different check
// failing for the first time may still ask for a fresh run.
func TestFactoryAnotherCheckMayAskForItsOwnFreshRun(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	merged, at := freshRunOnMerged(t, "old-main", "main-now", "7", "https://ci.example/failed/7", "merged-head", at)

	next := staleFailureObservation(merged, "main-now", "main-10", "8", "https://ci.example/failed/8")
	next.CI.Checks[0].Key = FactoryCheckKey{Kind: "check_run", Name: "test", AppID: 1}
	_, e, err := AdvanceFactory(merged, next, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "freshrun" {
		t.Fatalf("a different check failing for the first time derived %+v, want its own fresh run", e)
	}
}

// TestFactoryNewRoundMayAskForAFreshRunAgain is spec N5: a new round starts
// with no fresh runs recorded, so the same check may ask again.
func TestFactoryNewRoundMayAskForAFreshRunAgain(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	merged, at := freshRunOnMerged(t, "old-main", "main-now", "7", "https://ci.example/failed/7", "merged-head", at)

	// The factory opens a new round for the repair: it has no fresh runs.
	next := merged.Rounds[0]
	next.Number = 2
	next.FreshRuns = nil
	next.Review = nil
	next.HeadSHA, next.TreeSHA, next.BaseSHA = "repaired-head", "repaired-tree", "main-now"
	next.CI = &FactoryCI{HeadSHA: "repaired-head", Complete: true, Checks: []FactoryCheck{{
		Key: conflictCheck, ID: "9", SHA: "repaired-head", Status: "completed", Conclusion: "failure",
		RunBase: "old-main", URL: "https://ci.example/failed/9", LogTail: "boom",
	}}}
	merged.Rounds = append(merged.Rounds, next)
	if len(next.FreshRuns) != 0 {
		t.Fatalf("a new round inherited fresh runs: %+v", next.FreshRuns)
	}
	merged.PRs[0].HeadSHA = "repaired-head"
	merged.State = "checking"
	obs := staleFailureObservation(merged, "old-main", "main-now", "9", "https://ci.example/failed/9")
	_, e, err := AdvanceFactory(merged, obs, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "freshrun" {
		t.Fatalf("a new round's stale failure derived %+v, want a fresh run", e)
	}
}

// TestFactoryForeignHeadForgetsFreshRuns is spec N5: a head the factory did not
// make starts again.
func TestFactoryForeignHeadForgetsFreshRuns(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	merged, at := freshRunOnMerged(t, "old-main", "main-now", "7", "https://ci.example/failed/7", "merged-head", at)

	factoryHeadAdopted(&merged, "foreign-head", "main-now", at.Add(time.Minute))
	r := merged.Rounds[0]
	if len(r.FreshRuns) != 0 {
		t.Fatalf("a foreign head kept the fresh runs of the head it replaced: %+v", r.FreshRuns)
	}
	obs := staleFailureObservation(merged, "old-main", "main-20", "9", "https://ci.example/failed/9")
	got, e, err := AdvanceFactory(merged, obs, at.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "freshrun" {
		t.Fatalf("a foreign head's stale failure derived %+v, want a fresh run", e)
	}
	if freshRunOutcomes(got) == 0 {
		t.Fatalf("no fresh run was derived for the foreign head: %+v", got.Effects)
	}
}

// TestFactoryFreshRunsSurviveAnUpdateAndAReopenedStore is spec N1 and step 5:
// fresh runs survive a head the factory moves itself by an update, and a round
// read back from the journal.
func TestFactoryFreshRunsSurviveAnUpdateAndAReopenedStore(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	merged, at := freshRunOnMerged(t, "old-main", "main-now", "7", "https://ci.example/failed/7", "merged-head", at)

	merged.Effects = append(merged.Effects, FactoryEffect{ID: "update-1", Kind: "update", Status: "prepared", WorkerRole: "implementer", ApprovalRevision: 1})
	updated, err := CompleteFactoryEffect(merged, "update-1", FactoryOutcome{
		EffectID: "update-1", Confirmed: true, HeadSHA: "updated-head", TreeSHA: "updated-tree", BaseSHA: "main-10",
	}, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	r := updated.Rounds[0]
	if r.HeadSHA != "updated-head" || !factoryRoundHadFreshRun(r, conflictCheck) {
		t.Fatalf("an update forgot the round's fresh runs: head=%s freshRuns=%+v", r.HeadSHA, r.FreshRuns)
	}
	reopened := factoryCopy(updated)
	if !factoryRoundHadFreshRun(reopened.Rounds[0], conflictCheck) {
		t.Fatalf("a reopened round lost its fresh runs: %+v", reopened.Rounds[0].FreshRuns)
	}
}

// TestFactoryTargetMovingEveryRunStillReachesARepair is the live loop: the
// target moves before each pass, and the factory still asks for one fresh run
// in all and reaches a repair.
func TestFactoryTargetMovingEveryRunStillReachesARepair(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	runBase, target := "old-main", "main-1"
	merged := 0
	repaired := false
	for pass := 0; pass < 5; pass++ {
		obs := staleFailureObservation(i, runBase, target, fmt.Sprintf("%d", 7+pass), fmt.Sprintf("https://ci.example/failed/%d", 7+pass))
		got, e, err := AdvanceFactory(i, obs, at.Add(time.Duration(pass)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if e == nil {
			if _, ok := factoryRoundTargetWait(got); ok {
				t.Fatalf("pass %d: the item waited on the target unexpectedly", pass)
			}
			continue
		}
		switch e.Kind {
		case "freshrun":
			merged++
			runBase = target
			target = fmt.Sprintf("main-%d", pass+2)
			completed, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{
				EffectID: e.ID, Confirmed: true,
				HeadSHA: fmt.Sprintf("merged-%d", pass+1), TreeSHA: fmt.Sprintf("merged-tree-%d", pass+1), BaseSHA: runBase,
			}, at.Add(time.Duration(pass)*time.Minute+30*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			if r := &completed.Rounds[len(completed.Rounds)-1]; r.Review != nil {
				r.Review.HeadSHA = r.HeadSHA
				r.Review.BaseSHA = r.BaseSHA
			}
			i = completed
		case "rerun":
			requested := at.Add(time.Duration(pass)*time.Minute + 30*time.Second)
			completed, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{
				EffectID: e.ID, Confirmed: true,
				Reruns: []FactoryCheckRerun{{Key: conflictCheck, FailedID: obs.CI.Checks[0].ID, FailedURL: obs.CI.Checks[0].URL, RequestedAt: &requested}},
			}, requested)
			if err != nil {
				t.Fatal(err)
			}
			i = completed
		default:
			if freshRunRepair(got, e) {
				repaired = true
			}
		}
		if repaired {
			break
		}
	}
	if merged != 1 {
		t.Fatalf("the factory asked for %d fresh runs while the target kept moving, want 1", merged)
	}
	if !repaired {
		t.Fatalf("the item never reached a repair within five passes: %+v", i.Effects)
	}
}

// pendingFreshOn drives the first stale failure of a delivery item through a
// fresh run the forge accepted and has not shown the head of yet. It returns the
// item waiting on that head and the time the effect completed.
func pendingFreshOn(t *testing.T, at time.Time) (FactoryItem, time.Time) {
	t.Helper()
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := staleFailureObservation(i, "old-main", "main-now", "7", "https://ci.example/failed/7")
	got, e, err := AdvanceFactory(i, obs, at)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "freshrun" {
		t.Fatalf("a stale failure derived %+v, want a fresh run", e)
	}
	completed := at.Add(30 * time.Second)
	pending, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, FreshRunPending: true}, completed)
	if err != nil {
		t.Fatal(err)
	}
	r := pending.Rounds[0]
	if r.FreshRunFrom != "head" || !factoryRoundHadFreshRun(r, conflictCheck) {
		t.Fatalf("a pending fresh run was not recorded on the round: freshRunFrom=%q freshRuns=%+v", r.FreshRunFrom, r.FreshRuns)
	}
	return pending, completed
}

// TestFactoryPendingFreshRunIsNotSkipped is spec N6: an accepted fresh run whose
// head has not appeared is a fresh run that was asked for, not one recorded as
// skipped.
func TestFactoryPendingFreshRunIsNotSkipped(t *testing.T) {
	f := &freshForge{factoryForgeCore: &factoryForgeCore{}, run: FactoryFreshRun{Pending: true}}
	effects := &factoryEffects{openForge: openForgeWith(f, f)}
	e := FactoryEffect{ID: "freshrun-1", Kind: "freshrun", Status: "dispatched", ExpectedHead: "head"}
	out, err := effects.Execute(context.Background(), freshTestItem(), e)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Confirmed || !out.FreshRunPending || out.HeadSHA != "" || len(out.Reruns) != 0 {
		t.Fatalf("pending fresh run outcome = %+v, want confirmed pending with no skipped re-runs", out)
	}
	item := freshTestItem()
	item.Effects = []FactoryEffect{e}
	next, err := CompleteFactoryEffect(item, e.ID, out, time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	r := next.Rounds[0]
	if r.FreshRunFrom != "head" || !factoryRoundHadFreshRun(r, conflictCheck) || len(r.Reruns) != 0 {
		t.Fatalf("the round after a pending fresh run: freshRunFrom=%q freshRuns=%+v reruns=%+v", r.FreshRunFrom, r.FreshRuns, r.Reruns)
	}
}

// TestFactoryLateFreshHeadKeepsItsMemory is spec N7: the head the late fresh run
// makes is adopted with the round's memory of its fresh runs kept, so the same
// check failing again on a target that moved once more derives no second fresh
// run.
func TestFactoryLateFreshHeadKeepsItsMemory(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	pending, completed := pendingFreshOn(t, at)

	// The merge GitHub pushed arrives late and the factory adopts it.
	obs := staleFailureObservation(pending, "main-now", "main-10", "8", "https://ci.example/failed/8")
	obs.PR.HeadSHA, obs.RemoteHead = "merged-head", "merged-head"
	obs.HeadAdvance = &FactoryBaseAdvance{From: "head", To: "merged-head"}
	obs.CI.HeadSHA = "merged-head"
	obs.CI.Checks[0].SHA = "merged-head"

	got, e, err := AdvanceFactory(pending, obs, completed.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if freshRunOutcomes(got) != 1 {
		t.Fatalf("a second fresh run was derived: %+v", got.Effects)
	}
	if e == nil || e.Kind != "rerun" {
		t.Fatalf("a check failing again after its late fresh head derived %+v, want a re-run and no second fresh run", e)
	}
	r := got.Rounds[0]
	if r.HeadSHA != "merged-head" || r.FreshRunFrom != "" || !factoryRoundHadFreshRun(r, conflictCheck) {
		t.Fatalf("the adopted fresh head did not keep its memory: head=%s freshRunFrom=%q freshRuns=%+v", r.HeadSHA, r.FreshRunFrom, r.FreshRuns)
	}
}

// TestFactoryLateFreshHeadFiveTargets replays pull request 796 through the real
// adoption: the target moves before every pass, each fresh run is accepted
// pending and its head arrives late. One fresh run is asked for, then a repair.
func TestFactoryLateFreshHeadFiveTargets(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	runBase, target, head := "old-main", "main-1", "head"
	pending := ""
	merged := 0
	repaired := false
	for pass := 0; pass < 8 && !repaired; pass++ {
		now := at.Add(time.Duration(pass) * time.Minute)
		obs := staleFailureObservation(i, runBase, target, fmt.Sprintf("%d", 7+pass), fmt.Sprintf("https://ci.example/failed/%d", 7+pass))
		if pending != "" {
			// The merge GitHub pushed late has appeared on the pull request.
			obs.PR.HeadSHA, obs.RemoteHead = pending, pending
			obs.HeadAdvance = &FactoryBaseAdvance{From: head, To: pending}
			obs.CI.HeadSHA = pending
			obs.CI.Checks[0].SHA = pending
			head, pending = pending, ""
		}
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil {
			t.Fatal(err)
		}
		if e == nil {
			i = got
			target = fmt.Sprintf("main-%d", pass+2)
			continue
		}
		switch e.Kind {
		case "freshrun":
			merged++
			name := fmt.Sprintf("merged-%d", merged)
			completed, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, FreshRunPending: true}, now.Add(30*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			pending = name
			runBase = target
			target = fmt.Sprintf("main-%d", pass+2)
			i = completed
		case "rerun":
			if r := &got.Rounds[0]; r.Review != nil {
				r.Review.HeadSHA = r.HeadSHA
				r.Review.BaseSHA = r.BaseSHA
			}
			requested := now.Add(30 * time.Second)
			completed, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{
				EffectID: e.ID, Confirmed: true,
				Reruns: []FactoryCheckRerun{{Key: conflictCheck, FailedID: obs.CI.Checks[0].ID, FailedURL: obs.CI.Checks[0].URL, RequestedAt: &requested}},
			}, requested)
			if err != nil {
				t.Fatal(err)
			}
			i = completed
			target = fmt.Sprintf("main-%d", pass+2)
		default:
			if freshRunRepair(got, e) {
				repaired = true
			}
			i = got
		}
	}
	if merged != 1 {
		t.Fatalf("the factory asked for %d fresh runs while the target kept moving, want 1", merged)
	}
	if !repaired {
		t.Fatalf("the item never reached a repair: %+v", i.Effects)
	}
}

// TestFactoryPushAfterAFreshHeadStartsAgain is spec N7: only the head the fresh
// run makes uses the round's memory; a later push starts again.
func TestFactoryPushAfterAFreshHeadStartsAgain(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	pending, completed := pendingFreshOn(t, at)

	factoryHeadAdopted(&pending, "merged-head", "main-now", completed.Add(time.Minute))
	if r := pending.Rounds[0]; r.FreshRunFrom != "" || !factoryRoundHadFreshRun(r, conflictCheck) {
		t.Fatalf("the fresh run's head lost its memory: %+v", r)
	}
	factoryHeadAdopted(&pending, "second-head", "main-10", completed.Add(2*time.Minute))
	r := pending.Rounds[0]
	if len(r.FreshRuns) != 0 || r.FreshRunFrom != "" {
		t.Fatalf("a later push inherited the fresh runs of the head before it: %+v", r)
	}
	obs := staleFailureObservation(pending, "old-main", "main-20", "9", "https://ci.example/failed/9")
	_, e, err := AdvanceFactory(pending, obs, completed.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "freshrun" {
		t.Fatalf("a failure on the later head derived %+v, want its own fresh run", e)
	}
}

// TestFactoryPendingFreshRunSurvivesARestart is spec N7 across a restart: the
// pending fresh run's memory and the head it was asked from are in the journal,
// and the head adopted after the reopen keeps FreshRuns.
func TestFactoryPendingFreshRunSurvivesARestart(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	pending, completed := pendingFreshOn(t, at)

	dir := t.TempDir()
	store, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.Create(factoryReq(), at)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := store.Update(created.ID, "pending", created.Version, json.RawMessage(`{"pending":true}`), func(dst *FactoryItem) error {
		id, version := dst.ID, dst.Version
		*dst = pending
		dst.ID = id
		dst.Version = version
		return nil
	}, completed)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("journal did not replay: %v", err)
	}
	defer reopened.Close()
	item, err := reopened.Get(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r := item.Rounds[0]; r.FreshRunFrom != "head" || !factoryRoundHadFreshRun(r, conflictCheck) {
		t.Fatalf("a reopened journal lost the pending fresh run: freshRunFrom=%q freshRuns=%+v", r.FreshRunFrom, r.FreshRuns)
	}

	obs := staleFailureObservation(item, "main-now", "main-10", "8", "https://ci.example/failed/8")
	obs.PR.HeadSHA, obs.RemoteHead = "merged-head", "merged-head"
	obs.HeadAdvance = &FactoryBaseAdvance{From: "head", To: "merged-head"}
	obs.CI.HeadSHA = "merged-head"
	obs.CI.Checks[0].SHA = "merged-head"
	got, e, err := AdvanceFactory(item, obs, completed.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if freshRunOutcomes(got) != 1 || e == nil || e.Kind != "rerun" {
		t.Fatalf("after a restart the adopted late head derived %+v, want a re-run and no second fresh run", e)
	}
}

// TestFactoryPendingFreshRunThatNeverComesIsRepaired is spec N6's bounded wait:
// the item waits while the head has not moved, and past the checks-wait time it
// clears the wait and goes on as a failure that had its fresh run.
func TestFactoryPendingFreshRunThatNeverComesIsRepaired(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	pending, completed := pendingFreshOn(t, at)
	obs := staleFailureObservation(pending, "old-main", "main-now", "8", "https://ci.example/failed/8")
	obs.CheckReRunnable = false

	// Within the checks-wait time the item waits and derives nothing.
	waiting, e, err := AdvanceFactory(pending, obs, completed.Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if e != nil || waiting.Decision != nil || waiting.State != "checking" {
		t.Fatalf("while the late head is awaited: effect=%+v decision=%+v state=%s, want a wait", e, waiting.Decision, waiting.State)
	}
	if r := waiting.Rounds[0]; r.FreshRunFrom != "head" {
		t.Fatalf("the wait cleared FreshRunFrom early: %q", r.FreshRunFrom)
	}

	// Past it the wait ends and the failure is repaired as one that had its
	// fresh run.
	got, e, err := AdvanceFactory(pending, obs, completed.Add(61*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if !freshRunRepair(got, e) {
		t.Fatalf("a pending fresh run that never came derived %+v, want a repair", e)
	}
	if r := got.Rounds[0]; r.FreshRunFrom != "" {
		t.Fatalf("the failure that had its fresh run kept FreshRunFrom: %q", r.FreshRunFrom)
	}
	if freshRunOutcomes(got) != 1 {
		t.Fatalf("a second fresh run was derived: %+v", got.Effects)
	}
}

// unchangedCIRepairParkedItem is a parked-reviewer item whose newest round is a
// repair of the round before it that left the tree unchanged while the same
// check still fails. The failed check ran against no known base, as a Gitea or
// Forgejo check does.
func unchangedCIRepairParkedItem(t *testing.T, at time.Time) FactoryItem {
	t.Helper()
	i, _ := parkedDeliveryItem(60)
	failed := func() *FactoryCI {
		return &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
			Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "failure", LogTail: "the suite failed",
		}}}
	}
	i.Rounds[0].CI = failed()
	i.Rounds = append(i.Rounds, FactoryRound{
		Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree",
		CI: failed(),
	})
	reviewParked(t, &i, at)
	return i
}

// freshCommitObservation is the observation of an unchanged repair whose failed
// check the forge can neither re-run nor ask for a fresh run of, but whose
// branch the factory can push an empty commit to.
func freshCommitObservation(i FactoryItem) FactoryObservation {
	obs := ciObservation(i, "failed")
	obs.CheckReRunnable = false
	obs.CheckFreshRunnable = false
	obs.CheckFreshCommit = true
	return obs
}

func TestFactoryUnchangedRepairAsksForAFreshCommit(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	i := unchangedCIRepairParkedItem(t, at)
	obs := freshCommitObservation(i)

	got, e, err := AdvanceFactory(i, obs, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none", got.Decision)
	}
	if e == nil || e.Kind != "freshrun" {
		t.Fatalf("an unchanged repair with no fresh-run API derived %+v, want freshrun", e)
	}
}

func TestFactoryFreshCommitDoesNotWaitForOtherChecks(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	i := unchangedCIRepairParkedItem(t, at)
	obs := freshCommitObservation(i)
	obs.CI.Checks = append(obs.CI.Checks, FactoryCheck{
		Key: FactoryCheckKey{Kind: "check_run", Name: "other", AppID: 2}, SHA: "head", Status: "in_progress",
	})

	got, e, err := AdvanceFactory(i, obs, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none", got.Decision)
	}
	if e == nil || e.Kind != "freshrun" {
		t.Fatalf("a pending sibling check blocked the fresh commit: derived %+v, want freshrun", e)
	}
}

func TestFactoryFirstCIFailureAsksForNoFreshCommit(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	i.Rounds[0].CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
		Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "failure", LogTail: "the suite failed",
	}}}
	reviewParked(t, &i, published)
	obs := freshCommitObservation(i)

	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none", got.Decision)
	}
	if e == nil || !freshRunRepair(got, e) {
		t.Fatalf("the first failure of a check derived %+v, want the implementer sent back", e)
	}
	if freshRunOutcomes(got) != 0 {
		t.Fatalf("the first failure of a check derived a fresh run: %+v", got.Effects)
	}
}

// pushFreshCommit executes the freshrun effect with a seam that pushes an empty
// commit holding the round's tree, and completes it. It returns the completed
// item and the pushed head.
func pushFreshCommit(t *testing.T, got FactoryItem, e *FactoryEffect, at time.Time) (FactoryItem, string) {
	t.Helper()
	for n := range got.Effects {
		if got.Effects[n].ID == e.ID {
			got.Effects[n].Status = "dispatched"
		}
	}
	f := &factoryForgeCore{}
	pushed := 0
	effects := &factoryEffects{
		openForge: openForgeWith(f, f),
		freshCommit: func(_ context.Context, item FactoryItem, head, effectID string) (string, string, error) {
			pushed++
			if effectID != e.ID {
				t.Errorf("fresh commit for effect %q, want %q", effectID, e.ID)
			}
			if len(item.Rounds) == 0 {
				t.Fatalf("fresh commit without a round")
			}
			r := item.Rounds[len(item.Rounds)-1]
			if head != r.HeadSHA {
				t.Errorf("fresh commit on %q, want the round's head %q", head, r.HeadSHA)
			}
			return "empty-head", r.TreeSHA, nil
		},
	}
	out, err := effects.Execute(context.Background(), got, *e)
	if err != nil {
		t.Fatal(err)
	}
	if pushed != 1 {
		t.Fatalf("the fresh commit seam ran %d times, want once", pushed)
	}
	if out.HeadSHA != "empty-head" || out.TreeSHA != "tree" || out.BaseSHA != "base" || !out.Confirmed {
		t.Fatalf("fresh commit outcome = %+v, want the empty commit's head, tree and base", out)
	}
	completed, err := CompleteFactoryEffect(got, e.ID, out, at)
	if err != nil {
		t.Fatal(err)
	}
	return completed, "empty-head"
}

func TestFactoryFreshCommitCarriesTheReview(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	i := unchangedCIRepairParkedItem(t, at)
	got, e, err := AdvanceFactory(i, freshCommitObservation(i), at.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "freshrun" {
		t.Fatalf("effect = %+v err=%v, want freshrun", e, err)
	}
	completed, head := pushFreshCommit(t, got, e, at.Add(2*time.Minute))
	r := completed.Rounds[len(completed.Rounds)-1]
	if r.HeadSHA != head {
		t.Fatalf("round head = %q, want %q", r.HeadSHA, head)
	}
	if !factoryRoundHadFreshRun(r, conflictCheck) {
		t.Fatalf("the round lost its fresh run: %+v", r.FreshRuns)
	}
	if !factoryRoundReviewed(completed, r) {
		t.Fatalf("the review no longer covers the round after the empty commit: carriedFrom=%q reviewHead=%q", r.CarriedReviewFrom, r.Review.HeadSHA)
	}
	message := ""
	for _, ev := range completed.History {
		if ev.Kind == factoryEventChecksStarted {
			message = ev.Message
		}
	}
	if message != "the factory pushed an empty commit to run the checks again; the item waits on its checks" {
		t.Fatalf("checks_started message = %q, want the empty commit's", message)
	}

	passing := ciObservation(completed, "passed")
	passing.CheckReRunnable = false
	passing.CheckFreshRunnable = false
	passing.CheckFreshCommit = true
	next, e2, err := AdvanceFactory(completed, passing, at.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision != nil || e2 == nil || e2.Kind != "set_ready" {
		t.Fatalf("passing checks with a carried review derived effect=%+v decision=%+v, want set_ready", e2, next.Decision)
	}
}

func TestFactoryFreshCommitFailingAgainStops(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	i := unchangedCIRepairParkedItem(t, at)
	got, e, err := AdvanceFactory(i, freshCommitObservation(i), at.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "freshrun" {
		t.Fatalf("effect = %+v err=%v, want freshrun", e, err)
	}
	completed, _ := pushFreshCommit(t, got, e, at.Add(2*time.Minute))

	failing := ciObservation(completed, "failed")
	failing.CheckReRunnable = false
	failing.CheckFreshRunnable = false
	failing.CheckFreshCommit = true
	next, e2, err := AdvanceFactory(completed, failing, at.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e2 == nil || e2.Kind == "freshrun" {
		t.Fatalf("a check failing after its empty commit derived %+v, want no second fresh run", e2)
	}
	if freshRunOutcomes(next) != 1 {
		t.Fatalf("a second fresh run was derived: %+v", next.Effects)
	}
	if e2.Kind != "resume" || e2.WorkerRole != "implementer" {
		t.Fatalf("a check failing after its empty commit derived %+v, want the implementer resumed", e2)
	}

	// The resumed implementer has run and left the tree unchanged; the next
	// pass stops with no_progress rather than opening a third round.
	afterResume, err := CompleteFactoryEffect(next, e2.ID, FactoryOutcome{EffectID: e2.ID, Confirmed: true}, at.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	stopped, e3, err := AdvanceFactory(afterResume, failing, at.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e3 != nil || stopped.Decision == nil || stopped.Decision.Kind != "no_progress" {
		t.Fatalf("effect = %+v decision = %+v, want no_progress", e3, stopped.Decision)
	}
	if len(stopped.Rounds) != 2 {
		t.Fatalf("the item opened a third round: %d rounds", len(stopped.Rounds))
	}
}

// TestFactoryFreshCommitAsksOncePerRound is spec R4: a check failing for the
// first time on the empty commit's head goes back to the implementer, and the
// round does not push a second empty commit for it.
func TestFactoryFreshCommitAsksOncePerRound(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	i := unchangedCIRepairParkedItem(t, at)
	got, e, err := AdvanceFactory(i, freshCommitObservation(i), at.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "freshrun" {
		t.Fatalf("effect = %+v err=%v, want freshrun", e, err)
	}
	completed, head := pushFreshCommit(t, got, e, at.Add(2*time.Minute))

	failing := ciObservation(completed, "failed")
	failing.CheckReRunnable = false
	failing.CheckFreshRunnable = false
	failing.CheckFreshCommit = true
	failing.CI.Checks = append(failing.CI.Checks, FactoryCheck{
		Key: FactoryCheckKey{Kind: "check_run", Name: "other", AppID: 2},
		SHA: head, Status: "completed", Conclusion: "failure", LogTail: "the suite failed",
	})
	next, e2, err := AdvanceFactory(completed, failing, at.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e2 == nil || e2.Kind == "freshrun" {
		t.Fatalf("a new check failing on the empty commit's head derived %+v, want no second empty commit", e2)
	}
	if freshRunOutcomes(next) != 1 {
		t.Fatalf("a second fresh run was derived in the same round: %+v", next.Effects)
	}
	if e2.Kind != "resume" || e2.WorkerRole != "implementer" {
		t.Fatalf("a new check failing on the empty commit's head derived %+v, want the implementer resumed", e2)
	}
}

func TestFactoryFreshCommitWithoutAReviewIsReviewed(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	i := unchangedCIRepairParkedItem(t, at)
	i.Rounds[1].Review = nil
	got, e, err := AdvanceFactory(i, freshCommitObservation(i), at.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "freshrun" {
		t.Fatalf("effect = %+v err=%v, want freshrun", e, err)
	}
	completed, head := pushFreshCommit(t, got, e, at.Add(2*time.Minute))
	if r := completed.Rounds[len(completed.Rounds)-1]; r.CarriedReviewFrom != "" || r.Review != nil {
		t.Fatalf("a round without a review carried one: carriedFrom=%q review=%+v", r.CarriedReviewFrom, r.Review)
	}
	passing := ciObservation(completed, "passed")
	passing.CheckReRunnable = false
	passing.CheckFreshRunnable = false
	passing.CheckFreshCommit = true
	next, e2, err := AdvanceFactory(completed, passing, at.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e2 == nil {
		t.Fatalf("passing checks with no review derived no step (decision %+v)", next.Decision)
	}
	if e2.Kind != "review" && !(e2.Kind == "spawn" && e2.WorkerRole == "reviewer") && !(e2.Kind == "resume" && e2.WorkerRole == "reviewer") {
		t.Fatalf("passing checks on the empty commit without a review derived %+v, want a reviewer on head %q", e2, head)
	}
}

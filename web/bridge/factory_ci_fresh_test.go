package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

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

	// The branch already had the target in it: the update pushed nothing, and
	// the head stays where it was.
	same := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/update-branch") {
			fmt.Fprint(w, `{"message":"Updating pull request branch."}`)
			return
		}
		fmt.Fprintf(w, `{"number":472,"html_url":"https://github.com/o/r/pull/472","node_id":"node","state":"open","draft":true,"head":{"ref":"marshal/factory/item","sha":"head"},"base":{"ref":"main","sha":"main-now"}}`)
	}))
	defer same.Close()
	run, err = (&githubForge{client: same.Client()}).FreshFactoryCheck(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: same.URL}, pr, CheckInfo{Name: "build"}, Credential{})
	if err != nil || run.HeadSHA != "" {
		t.Fatalf("a branch already on the target: run=%+v err=%v, want no head moved", run, err)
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

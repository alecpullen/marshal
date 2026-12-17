package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// The checks of one Actions workflow whose jobs depend on each other: the
// acceptance job needs the Go tests job, and is skipped by the forge when that
// job fails. These are the three required checks of the live failures.
var (
	raceGoKey     = FactoryCheckKey{Kind: "check_run", Name: "Go tests and vet", AppID: 15368}
	raceAppKey    = FactoryCheckKey{Kind: "check_run", Name: "App tests and Studio build", AppID: 15368}
	raceRemoteKey = FactoryCheckKey{Kind: "check_run", Name: "Remote operator acceptance (plan 7)", AppID: 15368}
)

const raceRunURL = "https://github.com/o/r/actions/runs/77/job/"

func raceCheck(key FactoryCheckKey, id, status, conclusion string) FactoryCheck {
	return FactoryCheck{Key: key, ID: id, SHA: "head", Status: status, Conclusion: conclusion, URL: raceRunURL + id}
}

// raceItem is a reviewed, parked delivery item whose round has re-run the App
// tests check at the given time, under a three-check required set.
func raceItem(t *testing.T, ciWait int, rerunAt *time.Time) (FactoryItem, time.Time) {
	t.Helper()
	i, published := parkedDeliveryItem(ciWait)
	i.Approvals[0].Config.ExpectedChecks = []FactoryCheckKey{raceGoKey, raceAppKey, raceRemoteKey}
	reviewParked(t, &i, published)
	if rerunAt != nil {
		at := *rerunAt
		i.Rounds[0].Reruns = []FactoryCheckRerun{{Key: raceAppKey, FailedID: "2", FailedURL: raceRunURL + "2", RequestedAt: &at}}
	}
	return i, published
}

func raceObservation(i FactoryItem, observedAt time.Time, checks ...FactoryCheck) FactoryObservation {
	obs := waitingObservation(i, "clean", "")
	obs.CheckReRunnable = true
	obs.TargetCheckHead = "target-tip"
	for n := range checks {
		if checks[n].RunBase == "" {
			// The runs these checks belong to merged the target branch as it
			// is now (design D6, fresh-ci-run).
			checks[n].RunBase = "target-tip"
		}
	}
	obs.CI = &FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: observedAt, Checks: checks}
	return obs
}

// TestFactoryRerunInProgressDoesNotBlockOnTheFirstAttemptsSkip reproduces the
// first live failure: the App tests re-run is in progress while the acceptance
// job that needs it still shows the skip the first attempt left, and the item
// stopped with ci_unavailable. It waits for the re-run's result instead, and a
// check that is genuinely blocked still stops it.
func TestFactoryRerunInProgressDoesNotBlockOnTheFirstAttemptsSkip(t *testing.T) {
	requested := time.Date(2026, 12, 3, 13, 56, 0, 0, time.UTC)
	i, published := raceItem(t, 1800, &requested)
	now := published.Add(3 * time.Minute)
	obs := raceObservation(i, now,
		raceCheck(raceGoKey, "1", "completed", "success"),
		raceCheck(raceAppKey, "5", "in_progress", ""),
		raceCheck(raceRemoteKey, "3", "completed", "skipped"))

	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil || e != nil || got.State != "checking" {
		t.Fatalf("a re-run in progress beside a stale skip: decision=%+v effect=%+v state=%s, want the item waiting in checking", got.Decision, e, got.State)
	}

	// The evidence was observed before the re-run was requested: it is the
	// first attempt's, whatever it says.
	stale := raceObservation(i, requested.Add(-time.Second),
		raceCheck(raceGoKey, "1", "completed", "success"),
		raceCheck(raceAppKey, "2", "completed", "cancelled"),
		raceCheck(raceRemoteKey, "3", "completed", "skipped"))
	got, e, err = AdvanceFactory(i, stale, now)
	if err != nil || got.Decision != nil || e != nil || got.State != "checking" {
		t.Fatalf("evidence older than the re-run: decision=%+v effect=%+v state=%s err=%v, want the item waiting", got.Decision, e, got.State, err)
	}

	// With no re-run pending, the same evidence is a genuine block.
	plain, _ := raceItem(t, 1800, nil)
	got, _, err = AdvanceFactory(plain, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision == nil || got.Decision.Kind != "ci_unavailable" {
		t.Fatalf("no re-run pending: decision=%+v, want ci_unavailable for the blocked check", got.Decision)
	}

	// A re-run that never reports does not hold the item past the wait budget.
	late := requested.Add(1801 * time.Second)
	expired := raceObservation(i, late,
		raceCheck(raceGoKey, "1", "completed", "success"),
		raceCheck(raceAppKey, "5", "in_progress", ""),
		raceCheck(raceRemoteKey, "3", "completed", "skipped"))
	got, _, err = AdvanceFactory(i, expired, late)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision == nil || got.Decision.Kind != "ci_unavailable" {
		t.Fatalf("a re-run past the wait budget: decision=%+v, want ci_unavailable", got.Decision)
	}
}

// TestFactoryFailedCheckIsRerunOnceTheWorkflowHasFinished holds the factory off
// a failed check's re-run while other jobs of the run are still running (GitHub
// refuses a run-level re-run until the run finishes), and derives it once they
// have. A forge that keeps deferring is not asked forever.
func TestFactoryFailedCheckIsRerunOnceTheWorkflowHasFinished(t *testing.T) {
	i, published := raceItem(t, 1800, nil)
	now := published.Add(3 * time.Minute)
	running := raceObservation(i, now,
		raceCheck(raceGoKey, "1", "in_progress", ""),
		raceCheck(raceAppKey, "2", "completed", "failure"),
		raceCheck(raceRemoteKey, "3", "queued", ""))
	got, e, err := AdvanceFactory(i, running, now)
	if err != nil || got.Decision != nil || e != nil || got.State != "checking" {
		t.Fatalf("a failure while the run is running: decision=%+v effect=%+v state=%s err=%v, want the item waiting", got.Decision, e, got.State, err)
	}

	finished := raceObservation(i, now.Add(time.Minute),
		raceCheck(raceGoKey, "1", "completed", "success"),
		raceCheck(raceAppKey, "2", "completed", "failure"),
		raceCheck(raceRemoteKey, "3", "completed", "skipped"))
	got, e, err = AdvanceFactory(i, finished, now.Add(time.Minute))
	if err != nil || got.Decision != nil || e == nil || e.Kind != "rerun" {
		t.Fatalf("a failure once the run finished: decision=%+v effect=%+v err=%v, want the re-run", got.Decision, e, err)
	}

	// The forge deferred the request: the outcome records nothing, the item asks
	// again on the next pass, and stops asking after the last few deferrals.
	cur := got
	for n := 0; n < factoryRerunAttemptsWithoutRecord; n++ {
		out, err := CompleteFactoryEffect(cur, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		at := now.Add(time.Duration(n+2) * time.Minute)
		cur, e, err = AdvanceFactory(out, raceObservation(out, at,
			raceCheck(raceGoKey, "1", "completed", "success"),
			raceCheck(raceAppKey, "2", "completed", "failure"),
			raceCheck(raceRemoteKey, "3", "completed", "skipped")), at)
		if err != nil || cur.Decision != nil {
			t.Fatalf("deferral %d: decision=%+v err=%v", n+1, cur.Decision, err)
		}
		if n < factoryRerunAttemptsWithoutRecord-1 {
			if e == nil || e.Kind != "rerun" {
				t.Fatalf("after deferral %d derived %+v, want the re-run asked for again", n+1, e)
			}
		} else if e == nil || e.Kind != "resume" {
			t.Fatalf("after %d deferrals derived %+v, want the item sent back as today", n+1, e)
		}
	}
}

// TestFactoryGitHubRerunAlreadyRunningIsDeferred reproduces the second live
// failure at the wire: GitHub answers a re-run request with 403 "This workflow
// is already running".
func TestFactoryGitHubRerunAlreadyRunningIsDeferred(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"This workflow is already running"}`)
	}))
	defer srv.Close()
	g := &githubForge{srv.Client()}
	err := g.ReRunFactoryCheck(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL},
		CheckInfo{Name: "x", URL: raceRunURL + "2"}, Credential{Kind: "pat"})
	if !errors.Is(err, ErrFactoryCheckReRunDeferred) {
		t.Fatalf("403 already running answered %v, want a deferral", err)
	}

	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"Resource not accessible by integration"}`)
	}))
	defer forbidden.Close()
	g = &githubForge{forbidden.Client()}
	err = g.ReRunFactoryCheck(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: forbidden.URL},
		CheckInfo{Name: "x", URL: raceRunURL + "2"}, Credential{Kind: "pat"})
	if err == nil || errors.Is(err, ErrFactoryCheckReRunDeferred) {
		t.Fatalf("another 403 answered %v, want a plain error", err)
	}
}

// TestFactoryRerunEffectDefersWhileTheWorkflowIsRunning proves the effect turns
// the forge's "already running" into no outcome at all: it neither goes
// uncertain nor records a re-run that was not requested, and checks of one run
// are re-run by one request.
func TestFactoryRerunEffectDefersWhileTheWorkflowIsRunning(t *testing.T) {
	var calls atomic.Int32
	deferring := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if deferring {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"message":"This workflow is already running"}`)
			return
		}
		fmt.Fprint(w, `{}`)
	}))
	defer srv.Close()
	g := &githubForge{srv.Client()}
	effects := &factoryEffects{openForge: func(context.Context, FactoryItem) (Repo, Forge, FactoryForge, Credential, error) {
		return Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, g, g, Credential{Kind: "pat"}, nil
	}}
	item := loopItem()
	item.Rounds = []FactoryRound{{
		Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head",
		CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
			raceCheck(raceAppKey, "2", "completed", "failure"),
			raceCheck(raceGoKey, "4", "completed", "failure"),
		}},
	}}
	e := FactoryEffect{ID: "rerun-1", Kind: "rerun", Status: "dispatched", ExpectedHead: "head"}

	out, err := effects.Execute(context.Background(), item, e)
	if err != nil {
		t.Fatalf("a deferred re-run failed the effect: %v", err)
	}
	if !out.Confirmed || len(out.Reruns) != 0 {
		t.Fatalf("a deferred re-run: confirmed=%v reruns=%+v, want confirmed with nothing recorded", out.Confirmed, out.Reruns)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("a deferred run was asked %d times, want once", n)
	}

	deferring = false
	calls.Store(0)
	out, err = effects.Execute(context.Background(), item, e)
	if err != nil {
		t.Fatal(err)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("two failed checks of one run made %d requests, want one", n)
	}
	if len(out.Reruns) != 2 {
		t.Fatalf("re-run outcome = %+v, want both checks recorded", out.Reruns)
	}
}

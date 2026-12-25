package bridge

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"marshal/web/bridge/contract"
)

func TestStatusAwaitsAPerson(t *testing.T) {
	const decision = "328 added — waiting for your decision"
	cases := []struct {
		name        string
		state       string
		description string
		want        string
	}{
		{"decision", "failure", decision, decision},
		{"decision upper case", "FAILURE", strings.ToUpper(decision), strings.ToUpper(decision)},
		{"awaiting approval", "pending", "Awaiting approval", "Awaiting approval"},
		{"success never waits", "success", decision, ""},
		{"rejected", "failure", "3 changes rejected", ""},
		{"empty description", "failure", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := factoryStatusAwaits(tc.state, tc.description); got != tc.want {
				t.Fatalf("factoryStatusAwaits(%q, %q) = %q, want %q", tc.state, tc.description, got, tc.want)
			}
		})
	}
}

func TestStatusAwaitsIsCut(t *testing.T) {
	// The phrase puts the cut in the middle of a two-byte rune, so a cut that
	// did not respect rune boundaries would leave invalid UTF-8.
	description := "waiting for approval " + strings.Repeat("é", 300)
	got := factoryStatusAwaits("failure", description)
	if len(got) > 512 {
		t.Fatalf("cut to %d bytes, want at most 512", len(got))
	}
	if len(got) != 511 {
		t.Fatalf("cut to %d bytes, want 511 on the rune boundary", len(got))
	}
	if !utf8.ValidString(got) {
		t.Fatalf("cut description is not valid UTF-8: %q", got)
	}
	if !strings.HasPrefix(got, "waiting for approval") {
		t.Fatalf("cut description lost its words: %q", got)
	}
}

// awaitedObservation is the waiting observation of a clean parked item whose
// expected check passed and whose optional check awaits a person. concluded is
// "waiting", "passed" or "failed": when it is not "waiting" the awaited check
// has concluded and carries no words.
func awaitedObservation(i FactoryItem, concluded string, started time.Time) FactoryObservation {
	obs := waitingObservation(i, "clean", "")
	r := i.Rounds[len(i.Rounds)-1]
	expected := FactoryCheck{Key: conflictCheck, SHA: r.HeadSHA, Status: "completed", Conclusion: "success"}
	awaited := FactoryCheck{
		Key:       FactoryCheckKey{Kind: "commit_status", Name: "Argos / approval (pull_request)"},
		SHA:       r.HeadSHA,
		Status:    "pending",
		Awaits:    "328 added — waiting for your decision",
		URL:       "https://argos.example.com/approval/1",
		StartedAt: &started,
	}
	switch concluded {
	case "passed":
		awaited.Status, awaited.Conclusion, awaited.Awaits = "completed", "success", ""
	case "failed":
		awaited.Status, awaited.Conclusion, awaited.Awaits = "completed", "failure", ""
		awaited.LogTail = "the suite failed"
	}
	obs.CI = &FactoryCI{HeadSHA: r.HeadSHA, Complete: true, Checks: []FactoryCheck{expected, awaited}}
	return obs
}

func TestAwaitedCheckOpensNoRound(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := awaitedObservation(i, "waiting", published)

	got, e, err := AdvanceFactory(i, obs, published.Add(10*time.Second))
	if err != nil || e != nil || got.Decision != nil || got.State != "checking" {
		t.Fatalf("a check that awaits a person: effect=%+v decision=%+v state=%s err=%v, want the item waiting in checking", e, got.Decision, got.State, err)
	}
	if len(got.Rounds) != 1 {
		t.Fatalf("rounded up to %d rounds, want one", len(got.Rounds))
	}
}

func TestAwaitedCheckPassingMakesTheItemReady(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	waiting := awaitedObservation(i, "waiting", published)
	got, e, err := AdvanceFactory(i, waiting, published.Add(10*time.Second))
	if err != nil || e != nil {
		t.Fatalf("while the check awaits: effect=%+v err=%v", e, err)
	}

	next, e, err := AdvanceFactory(got, awaitedObservation(got, "passed", published), published.Add(20*time.Second))
	if err != nil || e == nil || e.Kind != "set_ready" || next.Decision != nil {
		t.Fatalf("after the person approved: effect=%+v decision=%+v err=%v, want set_ready", e, next.Decision, err)
	}
}

func TestRejectedCheckOpensARepair(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)

	got, e, err := AdvanceFactory(i, awaitedObservation(i, "failed", published), published.Add(10*time.Second))
	if err != nil || e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" || got.Decision != nil {
		t.Fatalf("a rejected check: effect=%+v decision=%+v err=%v, want one implementer repair", e, got.Decision, err)
	}
}

func TestAwaitedCheckClearsATargetWait(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	i.Rounds[len(i.Rounds)-1].TargetWait = &FactoryTargetWait{
		Checks: []FactoryCheckKey{conflictCheck}, TargetHead: "target", Since: published,
	}

	got, e, err := AdvanceFactory(i, awaitedObservation(i, "waiting", published), published.Add(10*time.Second))
	if err != nil || e != nil {
		t.Fatalf("with an awaited check: effect=%+v err=%v", e, err)
	}
	if got.Rounds[len(got.Rounds)-1].TargetWait != nil {
		t.Fatalf("targetWait = %+v, want it cleared on the next pass", got.Rounds[len(got.Rounds)-1].TargetWait)
	}
}

// awaitedCheckingItem stores one item in checking whose expected check passed
// and whose passed checks are checks, with the round carrying the given
// evidence.
func awaitedCheckingItem(t *testing.T, store *FactoryStore, request string, checks []FactoryCheck, started time.Time) FactoryItem {
	t.Helper()
	return statusItem(t, store, request, func(dst *FactoryItem) error {
		cfg := dst.Draft.Config
		cfg.ExpectedChecks = []FactoryCheckKey{conflictCheck}
		cfg.NoRequiredCIAcknowledged = false
		dst.Approvals = []FactoryApproval{{
			Revision:   1,
			Plan:       dst.Draft.Plan,
			Spec:       dst.Draft.Spec,
			PlanHash:   FactoryPlanHash(dst.Draft.Plan, dst.Draft.Spec),
			Config:     cfg,
			ApprovedAt: started.Add(-time.Hour),
		}}
		dst.State = "checking"
		dst.ApprovedAt = started
		dst.Rounds = []FactoryRound{{
			Number: 1, ApprovalRevision: 1, HeadSHA: "head", BaseSHA: "base",
			CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: checks, ObservedAt: started},
		}}
		return nil
	})
}

func awaitedPersonCheck(started time.Time) FactoryCheck {
	return FactoryCheck{
		Key:       FactoryCheckKey{Kind: "commit_status", Name: "Argos / approval (pull_request)"},
		SHA:       "head",
		Status:    "pending",
		Awaits:    "328 added — waiting for your decision",
		URL:       "https://argos.example.com/approval/1",
		StartedAt: &started,
	}
}

func TestWaitingOnPersonForAnAwaitedCheck(t *testing.T) {
	x := newWaitingFixture(t)
	started := time.Date(2026, 12, 12, 8, 50, 0, 0, time.UTC)
	checks := []FactoryCheck{
		{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success"},
		awaitedPersonCheck(started),
	}
	i := awaitedCheckingItem(t, x.store, "awaited", checks, started)
	on, since := x.waitingOf(t, i.ID)
	if on != contract.FactoryWaitingPerson {
		t.Fatalf("waitingOn = %q, want %q", on, contract.FactoryWaitingPerson)
	}
	if !since.Equal(started) {
		t.Fatalf("waitingSince = %s, want the awaited check's %s", since, started)
	}
}

func TestRunningCheckComesBeforeAnAwaitedOne(t *testing.T) {
	x := newWaitingFixture(t)
	started := x.fixed.Add(-5 * time.Second)
	checks := []FactoryCheck{
		{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success"},
		awaitedPersonCheck(started),
		{Key: FactoryCheckKey{Kind: "check_run", Name: "lint", AppID: 2}, SHA: "head", Status: "in_progress"},
	}
	i := awaitedCheckingItem(t, x.store, "running", checks, started)
	on, _ := x.waitingOf(t, i.ID)
	if on != contract.FactoryWaitingChecks {
		t.Fatalf("waitingOn = %q, want %q while another check is running", on, contract.FactoryWaitingChecks)
	}
	if _, ok := x.c.newQueueContext().awaitedCheck(i); ok {
		t.Fatal("the item named an awaited check while another check is running")
	}
}

func TestStatusCarriesTheAwaitedCheck(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	fixed := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	ctl := NewFactoryController(store, nil, func() time.Time { return fixed })
	fleet.SetFactoryController(ctl)
	srv := NewServer(fleet)
	srv.factoryRoutes(NewFactoryAPI(store, ctl, fleet))

	started := fixed.Add(-10 * time.Minute)
	checks := []FactoryCheck{
		{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success"},
		awaitedPersonCheck(started),
	}
	item := awaitedCheckingItem(t, store, "awaited-status", checks, started)
	resp := doReq(t, srv, http.MethodGet, "/api/factory/statuses", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("statuses answered %d %s", resp.Code, resp.Body.String())
	}
	var all FactoryStatuses
	if err := json.Unmarshal(resp.Body.Bytes(), &all); err != nil {
		t.Fatalf("decode statuses: %v\n%s", err, resp.Body.String())
	}
	st := all.Statuses[item.ID]
	if st.WaitingOn != contract.FactoryWaitingPerson {
		t.Fatalf("waitingOn = %q, want person", st.WaitingOn)
	}
	if st.AwaitedCheck == nil {
		t.Fatalf("status names no awaited check: %+v", st)
	}
	if st.AwaitedCheck.Name != "Argos / approval (pull_request)" ||
		st.AwaitedCheck.Detail != "328 added — waiting for your decision" ||
		st.AwaitedCheck.URL != "https://argos.example.com/approval/1" {
		t.Fatalf("awaitedCheck = %+v, want the check's name, words and URL", st.AwaitedCheck)
	}
}

// TestAwaitedCheckIsNotNamedWhileAWorkerAsks proves the status names the
// awaited check only when it is the sole wait: a live worker parked on a
// question is the thing the person answers, and st.Asks carries it.
func TestAwaitedCheckIsNotNamedWhileAWorkerAsks(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	fixed := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	ctl := NewFactoryController(store, nil, func() time.Time { return fixed })
	fleet.SetFactoryController(ctl)
	srv := NewServer(fleet)
	srv.factoryRoutes(NewFactoryAPI(store, ctl, fleet))

	started := fixed.Add(-10 * time.Minute)
	checks := []FactoryCheck{
		{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success"},
		awaitedPersonCheck(started),
	}
	item := awaitedCheckingItem(t, store, "awaited-ask", checks, started)
	if _, err := store.Update(item.ID, "awaited-ask-worker", item.Version, json.RawMessage(`{"fixture":true}`), func(dst *FactoryItem) error {
		dst.Workers = []FactoryWorker{{AgentID: "agent-reviewer", Role: "reviewer"}}
		return nil
	}, fixed); err != nil {
		t.Fatal(err)
	}
	ctl.SetWorkerAsk(func(agentID string) (FactoryWorkerAsk, bool) {
		if agentID != "agent-reviewer" {
			return FactoryWorkerAsk{}, false
		}
		return FactoryWorkerAsk{Kind: contract.PendingApproval, RequestID: "req-1", Text: "Approve?", Since: started}, true
	})

	resp := doReq(t, srv, http.MethodGet, "/api/factory/statuses", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("statuses answered %d %s", resp.Code, resp.Body.String())
	}
	var all FactoryStatuses
	if err := json.Unmarshal(resp.Body.Bytes(), &all); err != nil {
		t.Fatalf("decode statuses: %v\n%s", err, resp.Body.String())
	}
	st := all.Statuses[item.ID]
	if len(st.Asks) == 0 {
		t.Fatalf("status carries no worker ask: %+v", st)
	}
	if st.AwaitedCheck != nil {
		t.Fatalf("awaitedCheck = %+v, want nil while a worker asks the person", st.AwaitedCheck)
	}
}

package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func reportRouteStrings(t *testing.T, routes []json.RawMessage) []string {
	t.Helper()
	out := make([]string, 0, len(routes))
	for _, route := range routes {
		out = append(out, string(route))
	}
	return out
}

// TestReportRoutesFollowThePoolThenTheReviewer: the implementer's approved
// pool routes come first, in order, then the reviewer's and the follow-up
// reviewer's.
func TestReportRoutesFollowThePoolThenTheReviewer(t *testing.T) {
	approval := FactoryApproval{
		ImplementerPoolRoutes: []FactoryProviderPoolRoute{
			{Model: "test/alpha", Thinking: "high"},
			{Model: "test/beta"},
		},
		Config: FactoryConfig{
			ReviewerRouting:         json.RawMessage(`{"model":"test/reviewer"}`),
			FollowUpReviewerRouting: json.RawMessage(`{"model":"test/followup"}`),
		},
	}
	got := reportRouteStrings(t, factoryReportRoutes(approval))
	want := []string{
		`{"model":"test/alpha","thinking":"high","role":"implementer"}`,
		`{"model":"test/beta","role":"implementer"}`,
		`{"model":"test/reviewer","role":"reviewer"}`,
		`{"model":"test/followup","role":"reviewer"}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("routes =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestReportRoutesLeaveOutAgentsAndRepeats: an external agent route is passed
// over, and a model named twice is kept once at its first place.
func TestReportRoutesLeaveOutAgentsAndRepeats(t *testing.T) {
	approval := FactoryApproval{
		ImplementerPoolRoutes: []FactoryProviderPoolRoute{
			{Model: "agent:claude/haiku", Thinking: "low"},
			{Model: "test/alpha", Thinking: "high"},
			{Model: "test/alpha", Thinking: "low"},
			{Model: "test/beta"},
		},
		Config: FactoryConfig{
			ImplementerRouting:      json.RawMessage(`{"agent":"claude"}`),
			ReviewerRouting:         json.RawMessage(`{"model":"test/alpha"}`),
			FollowUpReviewerRouting: json.RawMessage(`{"model":"test/beta"}`),
		},
	}
	got := reportRouteStrings(t, factoryReportRoutes(approval))
	want := []string{
		`{"model":"test/alpha","thinking":"high","role":"implementer"}`,
		`{"model":"test/beta","role":"implementer"}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("routes =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestReportRoutesWithoutAPool: with no pool the implementer's pinned route
// comes first, then the reviewer's and the follow-up reviewer's.
func TestReportRoutesWithoutAPool(t *testing.T) {
	approval := FactoryApproval{Config: FactoryConfig{
		ImplementerRouting:      json.RawMessage(`{"model":"test/implementer"}`),
		ReviewerRouting:         json.RawMessage(`{"model":"test/reviewer"}`),
		FollowUpReviewerRouting: json.RawMessage(`{"model":"test/followup"}`),
	}}
	got := reportRouteStrings(t, factoryReportRoutes(approval))
	want := []string{
		`{"model":"test/implementer","role":"implementer"}`,
		`{"model":"test/reviewer","role":"reviewer"}`,
		`{"model":"test/followup","role":"reviewer"}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("routes =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(factoryReportRoutes(FactoryApproval{})) != 0 {
		t.Fatal("an approval naming no Marshal model produced report routes")
	}
}

func reportRouteModel(t *testing.T, req factorySynthRequest) string {
	t.Helper()
	var read factoryRouteRead
	if len(req.Routing) > 0 {
		if err := json.Unmarshal(req.Routing, &read); err != nil {
			t.Fatalf("routing is not an object: %v", err)
		}
	}
	return read.Model
}

func reportTurnFixture(t *testing.T, implementer, reviewer string) (*synthFixture, json.RawMessage) {
	t.Helper()
	fx := newSynthFixture(t, "s1")
	base, _, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	approval := fx.dw.item.Approvals[0]
	approval.Config.ImplementerRouting = json.RawMessage(`{"model":"` + implementer + `"}`)
	if reviewer != "" {
		approval.Config.ReviewerRouting = json.RawMessage(`{"model":"` + reviewer + `"}`)
	}
	fx.dw.item.Approvals[0] = approval
	stack := synthTurnsStack(t,
		synthTurnStack(t, "turn:1", "do the work", nil, ""),
		synthTurnStack(t, "turn:2", "do the work", nil, "Implemented the change."))
	return fx, stack
}

func limitedReportError(provider string) error {
	return errors.New(`jsonrpc error -32000: server error: report synthesis: report synthesis: provider "` + provider + `" returned HTTP 429: no usage left`)
}

// TestAFullProviderMovesToTheNextModelAtOnce: a provider limit moves to the
// next approved model without retrying the full one and without waiting.
func TestAFullProviderMovesToTheNextModelAtOnce(t *testing.T) {
	fx, stack := reportTurnFixture(t, "test/full", "test/open")
	fx.workers.reportBackoff = func(int) time.Duration {
		t.Fatal("a provider limit waited before moving to the next model")
		return 0
	}
	fx.answer = func(req factorySynthRequest) (factorySynthResponse, error) {
		if reportRouteModel(t, req) == "test/full" {
			return factorySynthResponse{}, limitedReportError("ollama-cloud")
		}
		return factorySynthResponse{
			Outcome: "complete", Summary: "implemented", Model: reportRouteModel(t, req),
			Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach"},
		}, nil
	}
	resolved, err := fx.workers.resolveTurnReport(context.Background(), fx.dw.item,
		FactoryEffect{ID: "op1", Kind: "implement"}, fx.dw.workers[0], stack, "final:turn:1")
	if err != nil {
		t.Fatalf("resolveTurnReport: %v", err)
	}
	if resolved.Route != "test/open" {
		t.Fatalf("route = %q, want the second model", resolved.Route)
	}
	if len(fx.requests) != 2 {
		t.Fatalf("requests = %d, want one on the full model and one on the open model", len(fx.requests))
	}
	if got := reportRouteModel(t, fx.requests[0]); got != "test/full" {
		t.Fatalf("first request model = %q, want test/full", got)
	}
	if got := reportRouteModel(t, fx.requests[1]); got != "test/open" {
		t.Fatalf("second request model = %q, want test/open", got)
	}
}

// TestADroppedConnectionIsAskedAgainFirst: another uncertain failure is asked
// again twice on the first model before any later model is tried.
func TestADroppedConnectionIsAskedAgainFirst(t *testing.T) {
	fx, stack := reportTurnFixture(t, "test/first", "test/second")
	transport := errors.New("control call: connection reset by peer")
	calls := 0
	fx.answer = func(req factorySynthRequest) (factorySynthResponse, error) {
		calls++
		if calls < 3 {
			return factorySynthResponse{}, transport
		}
		return factorySynthResponse{
			Outcome: "complete", Summary: "implemented", Model: reportRouteModel(t, req),
			Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach"},
		}, nil
	}
	resolved, err := fx.workers.resolveTurnReport(context.Background(), fx.dw.item,
		FactoryEffect{ID: "op1", Kind: "implement"}, fx.dw.workers[0], stack, "final:turn:1")
	if err != nil {
		t.Fatalf("resolveTurnReport: %v", err)
	}
	if resolved.Route != "test/first" {
		t.Fatalf("route = %q, want the first model", resolved.Route)
	}
	if len(fx.requests) != 3 {
		t.Fatalf("requests = %d, want three on the first model", len(fx.requests))
	}
	for i, req := range fx.requests {
		if got := reportRouteModel(t, req); got != "test/first" {
			t.Fatalf("request %d model = %q, want test/first", i+1, got)
		}
	}
}

// TestAnUnusableReportIsNotAskedElsewhere: a semantic rejection stops at the
// model that answered it.
func TestAnUnusableReportIsNotAskedElsewhere(t *testing.T) {
	fx, stack := reportTurnFixture(t, "test/first", "test/second")
	fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{Outcome: "incomplete", Reason: "cut off"}, nil
	}
	_, err := fx.workers.resolveTurnReport(context.Background(), fx.dw.item,
		FactoryEffect{ID: "op1", Kind: "implement"}, fx.dw.workers[0], stack, "final:turn:1")
	if !errors.Is(err, ErrFactoryInvalidResult) {
		t.Fatalf("err = %v, want ErrFactoryInvalidResult", err)
	}
	if len(fx.requests) != 1 {
		t.Fatalf("requests = %d, want the unusable answer not asked elsewhere", len(fx.requests))
	}
}

// TestARouteChangeReachesAWaitingReport: a route-only approval after the
// effect's revision is the one whose routes the waiting report uses.
func TestARouteChangeReachesAWaitingReport(t *testing.T) {
	fx, stack := reportTurnFixture(t, "test/old", "test/reviewer")
	old := fx.dw.item.Approvals[0]
	old.Revision = 1
	moved := old
	moved.Revision = 2
	moved.RouteOnly = true
	moved.Config.ImplementerRouting = json.RawMessage(`{"model":"test/new"}`)
	fx.dw.item.Approvals = []FactoryApproval{old, moved}
	fx.answer = func(req factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{
			Outcome: "complete", Summary: "implemented", Model: reportRouteModel(t, req),
			Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach"},
		}, nil
	}
	resolved, err := fx.workers.resolveTurnReport(context.Background(), fx.dw.item,
		FactoryEffect{ID: "op1", Kind: "implement", ApprovalRevision: 1}, fx.dw.workers[0], stack, "final:turn:1")
	if err != nil {
		t.Fatalf("resolveTurnReport: %v", err)
	}
	if got := reportRouteModel(t, fx.requests[0]); got != "test/new" {
		t.Fatalf("routing model = %q, want the route-only revision's model", got)
	}
	if resolved.Route != "test/new" {
		t.Fatalf("route = %q, want test/new", resolved.Route)
	}
}

// TestAnotherApprovalDoesNot: an approval that changed more than the routes
// leaves the waiting report on its own revision.
func TestAnotherApprovalDoesNot(t *testing.T) {
	fx, stack := reportTurnFixture(t, "test/old", "test/reviewer")
	old := fx.dw.item.Approvals[0]
	old.Revision = 1
	next := old
	next.Revision = 2
	next.Plan = "a different plan"
	next.Config.ImplementerRouting = json.RawMessage(`{"model":"test/new"}`)
	fx.dw.item.Approvals = []FactoryApproval{old, next}
	fx.answer = func(req factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{
			Outcome: "complete", Summary: "implemented", Model: reportRouteModel(t, req),
			Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach"},
		}, nil
	}
	if _, err := fx.workers.resolveTurnReport(context.Background(), fx.dw.item,
		FactoryEffect{ID: "op1", Kind: "implement", ApprovalRevision: 1}, fx.dw.workers[0], stack, "final:turn:1"); err != nil {
		t.Fatalf("resolveTurnReport: %v", err)
	}
	if got := reportRouteModel(t, fx.requests[0]); got != "test/old" {
		t.Fatalf("routing model = %q, want the approval the turn ran under", got)
	}
}

// TestARecoveredTurnAsksTheNextModel: a recovered continuation's report walks
// the same approved routes.
func TestARecoveredTurnAsksTheNextModel(t *testing.T) {
	fx, _ := reportTurnFixture(t, "test/full", "test/open")
	fx.answer = func(req factorySynthRequest) (factorySynthResponse, error) {
		if reportRouteModel(t, req) == "test/full" {
			return factorySynthResponse{}, limitedReportError("ollama-cloud")
		}
		return factorySynthResponse{
			Outcome: "complete", Summary: "implemented", Model: reportRouteModel(t, req),
			Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach"},
		}, nil
	}
	report, _, err := fx.workers.synthesizeRecoveredReport(context.Background(), fx.dw.item,
		FactoryEffect{ID: "op1", Kind: "implement", ApprovalRevision: 1}, fx.dw.workers[0], "Implemented the change.")
	if err != nil {
		t.Fatalf("synthesizeRecoveredReport: %v", err)
	}
	if report.Outcome != "complete" {
		t.Fatalf("report = %+v, want complete", report)
	}
	if len(fx.requests) != 2 {
		t.Fatalf("requests = %d, want the full model then the open one", len(fx.requests))
	}
	if got := reportRouteModel(t, fx.requests[1]); got != "test/open" {
		t.Fatalf("second request model = %q, want test/open", got)
	}
}

// TestReportLimitedReadsTheHostsError pins the exact failure text the host
// sends for a limited report synthesis.
func TestReportLimitedReadsTheHostsError(t *testing.T) {
	exact := `jsonrpc error -32000: server error: report synthesis: report synthesis: provider "ollama-cloud" returned HTTP 429: BODY`
	provider, limited := factoryReportLimited(errors.New(exact))
	if !limited || provider != "ollama-cloud" {
		t.Fatalf("factoryReportLimited = %q, %v; want ollama-cloud, true", provider, limited)
	}
	wrapped := errors.Join(ErrFactoryUncertain, errors.New(exact))
	if provider, limited = factoryReportLimited(wrapped); !limited || provider != "ollama-cloud" {
		t.Fatalf("wrapped factoryReportLimited = %q, %v; want ollama-cloud, true", provider, limited)
	}
	for _, tc := range []struct {
		name string
		err  string
		want bool
	}{
		{"500 capacity", `provider "p" returned HTTP 500: at capacity`, true},
		{"400 quota", `provider "p" returned HTTP 400: quota exceeded`, true},
		{"400 invalid", `provider "p" returned HTTP 400: invalid request`, false},
		{"500 internal", `provider "p" returned HTTP 500: internal error`, false},
		{"stream overloaded", `provider "p" returned stream error (code "x", type "y"): overloaded`, true},
		{"stream other", `provider "p" returned stream error (code "x", type "y"): bad schema`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, got := factoryReportLimited(errors.New(tc.err)); got != tc.want {
				t.Fatalf("factoryReportLimited(%q) limited = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// TestAWorkerTurnsLimitIsUnchanged: the report classification does not loosen
// the worker turn's limit, which still reads only "turn failed" messages.
func TestAWorkerTurnsLimitIsUnchanged(t *testing.T) {
	report := &rpcError{Code: -32000, Message: `server error: report synthesis: report synthesis: provider "ollama-cloud" returned HTTP 429: body`}
	if got := factoryProviderLimitOf(report); got != nil {
		t.Fatalf("factoryProviderLimitOf(%v) = %+v, want nil for a report error", report, got)
	}
	turn := &rpcError{Code: -32000, Message: `server error: turn failed: provider "ollama-cloud" returned HTTP 429: body`}
	got := factoryProviderLimitOf(turn)
	if got == nil || got.Provider != "ollama-cloud" {
		t.Fatalf("factoryProviderLimitOf(turn) = %+v, want ollama-cloud limited", got)
	}
}

// TestNoModelLeftSaysSoPlainly: the sentence names the step, not a provider
// body, and the stop explains it and offers Check again then Change the model.
func TestNoModelLeftSaysSoPlainly(t *testing.T) {
	err := &factoryReportUnreadError{
		Role: "reviewer",
		Tried: []factoryReportTry{
			{Model: "test/full", Limited: true},
			{Model: "test/open"},
		},
	}
	want := "The review finished, but no model could write its report. test/full has no usage left; test/open did not answer."
	if got := err.Error(); got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
	build := &factoryReportUnreadError{Role: "implementer", Tried: []factoryReportTry{{Model: "test/full", Limited: true}}}
	if got := build.Error(); !strings.HasPrefix(got, "The build finished, but no model could write its report.") {
		t.Fatalf("implementer Error() = %q", got)
	}

	item := FactoryItem{
		Decision: &FactoryDecision{Kind: "recovery", Reason: want},
		Effects: []FactoryEffect{{
			ID: "op1", Kind: "implement", Status: "uncertain",
			FailureCode: factoryFailureReportUnwritable,
		}},
	}
	explain := factoryExplain(item, []string{"reconcile", "set_route", "stop", "close"}, nil)
	if explain == nil {
		t.Fatal("no explain for the stopped item")
	}
	if explain.What != "The step finished; its report could not be written" {
		t.Fatalf("explain.What = %q", explain.What)
	}
	if explain.Recommend == nil || explain.Recommend.Label != "Check again" {
		t.Fatalf("explain.Recommend = %+v, want Check again", explain.Recommend)
	}
	if len(explain.Alternatives) == 0 || explain.Alternatives[0].Label != "Change the model" {
		t.Fatalf("explain.Alternatives = %+v, want Change the model second", explain.Alternatives)
	}
}

// TestTheReasonHoldsNoProviderBody: the decision reason and the retry event
// carry the plain sentence, never the provider's body.
func TestTheReasonHoldsNoProviderBody(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 20, 8, 16, 0, 0, time.UTC)
	cause := &factoryReportUnreadError{
		Role:  "implementer",
		Tried: []factoryReportTry{{Model: "ollama-cloud/glm-5.4", Limited: true}},
		Err:   errors.New(`jsonrpc error -32000: server error: report synthesis: report synthesis: provider "ollama-cloud" returned HTTP 429: account secret body`),
	}
	fx := &transientReportEffects{
		failure: cause,
		obs:     FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
	}
	c := NewFactoryController(s, fx, func() time.Time { return now })
	defer c.Quiesce()
	item := transientReportItem(t, s, "report-unread", factoryTransientReportRetries, now)
	c.admitAfterRecovery()
	step := item.Effects[len(item.Effects)-1]
	if err := c.dispatch(context.Background(), item, step); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the unread report to stop", func() bool {
		cur := getItem(t, s, item.ID)
		return cur.Decision != nil
	})
	got := getItem(t, s, item.ID)
	reason := got.Decision.Reason
	if !strings.Contains(reason, "The build finished, but no model could write its report.") {
		t.Fatalf("decision reason = %q, want the plain sentence", reason)
	}
	if strings.Contains(reason, "secret body") || strings.Contains(reason, "HTTP 429") {
		t.Fatalf("decision reason holds the provider body: %q", reason)
	}
	if last := got.Effects[len(got.Effects)-1]; last.FailureCode != factoryFailureReportUnwritable {
		t.Fatalf("failure code = %q, want %q", last.FailureCode, factoryFailureReportUnwritable)
	}
}

// reportRecheckFixture journals a finished turn whose report no model could
// write and which now waits on the recovery decision, with the live worker's
// session holding the turn the journal named.
func reportRecheckFixture(t *testing.T, answer func(factorySynthRequest) (factorySynthResponse, error)) (*turnFixture, *FactoryController, FactoryItem, *[]factorySynthRequest) {
	t.Helper()
	fx := newTurnFixture(t, "report-recheck")
	var requests []factorySynthRequest
	w := newFactoryWorkers(fx.fleet)
	w.reportBackoff = func(int) time.Duration { return 0 }
	w.synthesize = func(_ context.Context, req factorySynthRequest) (factorySynthResponse, error) {
		requests = append(requests, req)
		return answer(req)
	}
	effect := fx.collectEffect(t, "turn-1")
	effect.Status = "uncertain"
	effect.FailureCode = factoryFailureReportUnwritable
	updated, err := fx.store.Update(fx.item.ID, fx.item.ID+"-report-recheck-shape", fx.item.Version, json.RawMessage(`{"recheck":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		cfg := dst.Draft.Config
		cfg.ImplementerRouting = json.RawMessage(`{"model":"test/full"}`)
		cfg.ReviewerRouting = json.RawMessage(`{"model":"test/open"}`)
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: "plan", Spec: "spec", PlanHash: FactoryPlanHash("plan", "spec"), Config: cfg, ApprovedAt: time.Now()}}
		dst.Effects[len(dst.Effects)-1] = effect
		reason := (&factoryReportUnreadError{Role: "implementer", Tried: []factoryReportTry{{Model: "test/full", Limited: true}, {Model: "test/open"}}}).Error()
		dst.Decision = &FactoryDecision{ID: "decision-recheck", Kind: "recovery", Reason: reason, EffectID: "op1", CreatedAt: time.Now()}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fx.tr.results["session/turn"] = json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`)
	fx.tr.stackResult = turnStack(t, "turn-1", "the report")
	c := NewFactoryController(fx.store, &factoryEffects{fleet: fx.fleet, workers: w}, time.Now)
	fx.fleet.SetFactoryController(c)
	return fx, c, updated, &requests
}

func reportRecheckAnswer(req factorySynthRequest) (factorySynthResponse, error) {
	model := reportRouteModelShort(req)
	if model == "test/full" {
		return factorySynthResponse{}, limitedReportError("ollama-cloud")
	}
	return factorySynthResponse{
		Outcome: "complete", Summary: "implemented", Model: model,
		Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach"},
	}, nil
}

func reportRouteModelShort(req factorySynthRequest) string {
	var read factoryRouteRead
	_ = json.Unmarshal(req.Routing, &read)
	return read.Model
}

// TestCheckAgainAsksEveryModelAgain: Check again collects the same finished
// turn and walks the approved models again, without running the step again.
func TestCheckAgainAsksEveryModelAgain(t *testing.T) {
	fx, c, item, requests := reportRecheckFixture(t, reportRecheckAnswer)
	if _, err := c.reconcile(context.Background(), item, false, ""); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	waitFor(t, 5*time.Second, "Check again to complete the report", func() bool {
		cur := getItem(t, fx.store, item.ID)
		last := cur.Effects[len(cur.Effects)-1]
		return last.ID == "op1" && last.Status == "completed"
	})
	got := getItem(t, fx.store, item.ID)
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want it cleared by the collected report", got.Decision)
	}
	if len(*requests) != 2 {
		t.Fatalf("synthesis requests = %d, want the full model then the open one", len(*requests))
	}
	if first, second := reportRouteModelShort((*requests)[0]), reportRouteModelShort((*requests)[1]); first != "test/full" || second != "test/open" {
		t.Fatalf("models asked = %q then %q, want test/full then test/open", first, second)
	}
}

// TestCheckAgainDoesNotRunTheTurnAgain: Check again only re-reads the finished
// turn and asks the models for its report; no new effect and no prompt is sent.
func TestCheckAgainDoesNotRunTheTurnAgain(t *testing.T) {
	fx, c, item, _ := reportRecheckFixture(t, reportRecheckAnswer)
	effectsBefore := len(item.Effects)
	if _, err := c.reconcile(context.Background(), item, false, ""); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	waitFor(t, 5*time.Second, "Check again to complete the report", func() bool {
		cur := getItem(t, fx.store, item.ID)
		last := cur.Effects[len(cur.Effects)-1]
		return last.ID == "op1" && last.Status == "completed"
	})
	got := getItem(t, fx.store, item.ID)
	if len(got.Effects) != effectsBefore {
		t.Fatalf("effects = %d, want the same %d: Check again runs no new step", len(got.Effects), effectsBefore)
	}
	fx.tr.mu.Lock()
	prompts := 0
	for _, frame := range fx.tr.seen {
		if frame.method == "session/prompt" {
			prompts++
		}
	}
	fx.tr.mu.Unlock()
	if prompts != 0 {
		t.Fatalf("Check again sent %d worker prompt(s), want none", prompts)
	}
}

// TestTheHistoryNamesTheSecondModel: a report written by a later approved
// model says which model wrote it and why the first choice gave none.
func TestTheHistoryNamesTheSecondModel(t *testing.T) {
	fx, c, item, _ := reportRecheckFixture(t, reportRecheckAnswer)
	if _, err := c.reconcile(context.Background(), item, false, ""); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	waitFor(t, 5*time.Second, "Check again to complete the report", func() bool {
		cur := getItem(t, fx.store, item.ID)
		last := cur.Effects[len(cur.Effects)-1]
		return last.ID == "op1" && last.Status == "completed"
	})
	got := getItem(t, fx.store, item.ID)
	msg, ok := factoryEventMessage(got, "report_model")
	if !ok {
		t.Fatalf("no report_model event: %+v", got.History)
	}
	want := "test/open wrote this report: test/full has no usage left"
	if msg != want {
		t.Fatalf("report_model = %q, want %q", msg, want)
	}
}

// TestTheFirstModelAddsNoEvent: when the first approved model writes the
// report, no report_model event is journalled.
func TestTheFirstModelAddsNoEvent(t *testing.T) {
	fx, c, item, _ := reportRecheckFixture(t, func(req factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{
			Outcome: "complete", Summary: "implemented", Model: reportRouteModelShort(req),
			Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach"},
		}, nil
	})
	if _, err := c.reconcile(context.Background(), item, false, ""); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	waitFor(t, 5*time.Second, "Check again to complete the report", func() bool {
		cur := getItem(t, fx.store, item.ID)
		last := cur.Effects[len(cur.Effects)-1]
		return last.ID == "op1" && last.Status == "completed"
	})
	got := getItem(t, fx.store, item.ID)
	if _, ok := factoryEventMessage(got, "report_model"); ok {
		t.Fatalf("first model added a report_model event: %+v", got.History)
	}
}

// TestAnOlderUnconfirmedStopKeepsItsWords: a journal without the report
// failure code keeps the unconfirmed wording.
func TestAnOlderUnconfirmedStopKeepsItsWords(t *testing.T) {
	for _, code := range []string{"", factoryFailureOutcomeUnconfirmed} {
		item := FactoryItem{
			Decision: &FactoryDecision{Kind: "recovery", Reason: "implement outcome or worker ownership unconfirmed"},
			Effects: []FactoryEffect{{
				ID: "op1", Kind: "implement", Status: "uncertain", FailureCode: code,
			}},
		}
		if got := factoryStopCause(item); got != factoryCauseOutcomeUnconfirmed {
			t.Fatalf("code %q: stop cause = %q, want %q", code, got, factoryCauseOutcomeUnconfirmed)
		}
		explain := factoryExplain(item, []string{"reconcile", "set_route", "stop"}, nil)
		if explain == nil || explain.What != factoryExplainWhat("recovery") {
			t.Fatalf("code %q: explain = %+v, want the unconfirmed words", code, explain)
		}
		if explain.Recommend == nil || explain.Recommend.Label != "Check again" {
			t.Fatalf("code %q: recommendation = %+v, want Check again", code, explain.Recommend)
		}
	}
}

// TestTheSecondModelWritesAReviewersReport replays the failure that started
// this change: a pool approval whose first provider is full, a finished
// reviewer turn, and the second model writing its report with no stop raised.
func TestTheSecondModelWritesAReviewersReport(t *testing.T) {
	fx, stack := reportTurnFixture(t, "", "")
	approval := fx.dw.item.Approvals[0]
	approval.ImplementerPoolRoutes = []FactoryProviderPoolRoute{
		{Model: "test/full"},
		{Model: "test/open"},
	}
	fx.dw.item.Approvals[0] = approval
	accessible := true
	fx.answer = func(req factorySynthRequest) (factorySynthResponse, error) {
		if reportRouteModel(t, req) == "test/full" {
			return factorySynthResponse{}, limitedReportError("ollama-cloud")
		}
		return factorySynthResponse{
			Outcome: "complete", Summary: "the change is sound",
			InputsAccessible: &accessible, Model: reportRouteModel(t, req),
		}, nil
	}
	reviewer := fx.dw.workers[0]
	reviewer.Role = "reviewer"
	resolved, err := fx.workers.resolveTurnReport(context.Background(), fx.dw.item,
		FactoryEffect{ID: "op1", Kind: "review", WorkerRole: "reviewer", ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head"},
		reviewer, stack, "final:turn:1")
	if err != nil {
		t.Fatalf("resolveTurnReport: %v", err)
	}
	if resolved.Route != "test/open" || len(fx.requests) != 2 {
		t.Fatalf("route = %q after %d requests, want test/open after two", resolved.Route, len(fx.requests))
	}
	if got := reportRouteModel(t, fx.requests[0]); got != "test/full" {
		t.Fatalf("first request model = %q, want test/full", got)
	}
	if !strings.Contains(resolved.ReportEvent, "test/open wrote this report") {
		t.Fatalf("report event = %q, want the second model named", resolved.ReportEvent)
	}
}

// TestReportUnreadLogsTheLastProviderError: the person reads only the plain
// sentence, and the provider's own refusal — which may name an account —
// reaches the daemon's log alone.
func TestReportUnreadLogsTheLastProviderError(t *testing.T) {
	sink := &syncBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(sink, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	fx, stack := reportTurnFixture(t, "test/full", "test/open")
	fx.answer = func(req factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{}, limitedReportError("ollama-cloud")
	}
	_, err := fx.workers.resolveTurnReport(context.Background(), fx.dw.item,
		FactoryEffect{ID: "op1", Kind: "implement"}, fx.dw.workers[0], stack, "final:turn:1")
	if !errors.Is(err, ErrFactoryUncertain) {
		t.Fatalf("err = %v, want ErrFactoryUncertain", err)
	}
	if strings.Contains(err.Error(), "ollama-cloud") || strings.Contains(err.Error(), "HTTP 429") {
		t.Fatalf("the sentence a person reads holds the provider's body: %v", err)
	}
	logged := sink.String()
	if !strings.Contains(logged, "ollama-cloud") || !strings.Contains(logged, "HTTP 429") {
		t.Fatalf("the daemon log did not record the provider's refusal: %q", logged)
	}
}

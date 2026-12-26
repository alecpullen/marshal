package bridge

import (
	"context"
	"encoding/json"
	"errors"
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
	report, err := fx.workers.synthesizeRecoveredReport(context.Background(), fx.dw.item,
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

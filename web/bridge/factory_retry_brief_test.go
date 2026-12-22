package bridge

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// retryBriefItem builds one item stopped on the given decision, its current
// approval carrying the given rounds.
func retryBriefItem(kind string, rounds ...FactoryRound) FactoryItem {
	i := loopItem()
	i.State = "needs_input"
	i.Rounds = rounds
	i.Decision = &FactoryDecision{ID: "decision-item", Kind: kind, Reason: "the reviews keep finding the same things"}
	return i
}

// reviewRound is one completed review under the item's first approval, holding
// the given findings and answers.
func reviewRound(number int, findings []ReviewFinding, answers []FindingAnswer) FactoryRound {
	finished := time.Date(2026, 12, 1, 12, number, 0, 0, time.UTC)
	return FactoryRound{
		Number:           number,
		ApprovalRevision: 1,
		BaseSHA:          "base",
		HeadSHA:          "head-" + string(rune('0'+number)),
		TreeSHA:          "tree-" + string(rune('0'+number)),
		StartedAt:        finished.Add(-time.Minute),
		FinishedAt:       finished,
		Review:           &FactoryReport{OperationID: "review", Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: findings, FindingAnswers: answers},
	}
}

// TestFactoryRetryBrief proves the brief a retry of each decision carries:
// nothing for an absent decision or a recovery, the open findings for a
// not-converging decision (with the re-raised note when a later review marked
// one fixed and the newest raised it again), and the stop reason and last
// summary for a stopped one.
func TestFactoryRetryBrief(t *testing.T) {
	if got := factoryRetryBrief(loopItem()); got != "" {
		t.Fatalf("an item with no decision carried a brief: %q", got)
	}
	if got := factoryRetryBrief(retryBriefItem("recovery")); got != "" {
		t.Fatalf("a recovery carried a brief: %q", got)
	}

	converging := retryBriefItem("not_converging", reviewRound(1, []ReviewFinding{
		{Severity: "blocking", Title: "nil map dereference", Path: "web/bridge/a.go", Line: 42, Body: "dereference without a nil check"},
	}, nil))
	if got := factoryRetryBrief(converging); !strings.Contains(got, "nil map dereference") || !strings.Contains(got, "web/bridge/a.go") {
		t.Fatalf("the not-converging brief does not name the finding: %q", got)
	}

	raised := ReviewFinding{Severity: "blocking", Title: "same title", Path: "web/bridge/b.go", Line: 7, Body: "still broken"}
	reraised := retryBriefItem("not_converging",
		reviewRound(1, []ReviewFinding{raised}, nil),
		reviewRound(2, []ReviewFinding{{Severity: "should-fix", Title: "another", Path: "web/bridge/c.go", Line: 9}}, []FindingAnswer{{ID: "1/0", Fixed: true}}),
		reviewRound(3, []ReviewFinding{raised}, []FindingAnswer{{ID: "1/0", Fixed: true}}),
	)
	if got := factoryRetryBrief(reraised); !strings.Contains(got, "Marked fixed in round 1, raised again in round 3") {
		t.Fatalf("the re-raised finding is not named as re-raised: %q", got)
	}

	stopped := retryBriefItem("worker_failed")
	stopped.Decision.Reason = "the report was rejected"
	stopped.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, Implementation: &FactoryReport{Outcome: "complete", Summary: "rewrote the parser"}}}
	if got := factoryRetryBrief(stopped); !strings.Contains(got, "the report was rejected") || !strings.Contains(got, "rewrote the parser") {
		t.Fatalf("the stopped brief does not carry the reason and the summary: %q", got)
	}

	long := retryBriefItem("worker_failed")
	long.Decision.Reason = strings.Repeat("a", factoryRetryBriefMax+500)
	got := factoryRetryBrief(long)
	if len(got) > factoryRetryBriefMax {
		t.Fatalf("brief = %d bytes, want at most %d", len(got), factoryRetryBriefMax)
	}
	if strings.ContainsRune(got, '\uFFFD') {
		t.Fatalf("brief was cut inside a rune: %q", got)
	}
}

// TestFactoryRetryPlaceholder proves each bare placeholder is reported as one,
// and a real sentence is not.
func TestFactoryRetryPlaceholder(t *testing.T) {
	for _, reason := range []string{"", "  ", "Continue", "continue.", "retry!", " GO ", "ok", "go on", "Retry from the Studio"} {
		if !factoryRetryPlaceholder(reason) {
			t.Errorf("%q is a placeholder, want true", reason)
		}
	}
	for _, reason := range []string{"fix the nil dereference in the parser", "continue after fixing the failing test"} {
		if factoryRetryPlaceholder(reason) {
			t.Errorf("%q is a real sentence, want false", reason)
		}
	}
}

// TestStatusServesRetryBrief proves the status route carries the bridge's
// suggested retry instruction: a not-converging item serves the finding it
// still sends back, and an item with no brief serves none.
func TestStatusServesRetryBrief(t *testing.T) {
	srv, store := newStatusRouteServer(t)
	item := statusItem(t, store, "not-converging", func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: dst.Draft.Plan, Spec: dst.Draft.Spec, PlanHash: FactoryPlanHash(dst.Draft.Plan, dst.Draft.Spec), Config: dst.Draft.Config}}
		dst.Rounds = []FactoryRound{reviewRound(1, []ReviewFinding{
			{Severity: "blocking", Title: "nil map dereference", Path: "web/bridge/a.go", Line: 42, Body: "dereference without a nil check"},
		}, nil)}
		dst.Decision = &FactoryDecision{ID: "decision-1", Kind: "not_converging", Reason: "should-fix and blocking per review: 1"}
		return nil
	})
	queued := statusItem(t, store, "no-decision", func(dst *FactoryItem) error {
		dst.State = "queued"
		return nil
	})

	resp := doReq(t, srv, http.MethodGet, "/api/factory/statuses", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("statuses answered %d %s", resp.Code, resp.Body.String())
	}
	var got FactoryStatuses
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode statuses: %v\n%s", err, resp.Body.String())
	}
	st := got.Statuses[item.ID]
	if !strings.Contains(st.RetryBrief, "nil map dereference") || !strings.Contains(st.RetryBrief, "web/bridge/a.go") {
		t.Fatalf("retryBrief = %q, want the finding it keeps sending back", st.RetryBrief)
	}
	if other := got.Statuses[queued.ID]; other.RetryBrief != "" {
		t.Fatalf("an item with no decision served retryBrief %q", other.RetryBrief)
	}
}

// TestPlaceholderRetryJournalsBrief proves a retry sent with a bare
// placeholder reason journals the suggested instruction after the person's own
// words, and records that it did.
func TestPlaceholderRetryJournalsBrief(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	i := retryBriefItem("not_converging", reviewRound(1, []ReviewFinding{
		{Severity: "blocking", Title: "nil map dereference", Path: "web/bridge/a.go", Line: 42, Body: "dereference without a nil check"},
	}, nil))
	cmd := FactoryCommand{RequestID: "retry-1", Kind: "retry", DecisionID: "decision-item", Reason: "Continue"}
	if err := factoryApplyCommand(&i, cmd, now); err != nil {
		t.Fatalf("a placeholder retry was refused: %v", err)
	}
	grant := i.Grants[len(i.Grants)-1]
	if !strings.HasPrefix(grant.Reason, "Continue\n\n") || !strings.Contains(grant.Reason, "nil map dereference") {
		t.Fatalf("journalled reason = %q, want the person's words followed by the brief", grant.Reason)
	}
	found := false
	for _, e := range i.History {
		if e.Kind == "retry_brief_added" && e.At.Equal(now) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no retry_brief_added event was journalled: %+v", i.History)
	}
}

// TestRealRetryReasonUnchanged proves a retry with a real sentence journals
// exactly those words, with no brief appended and no event.
func TestRealRetryReasonUnchanged(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	i := retryBriefItem("not_converging", reviewRound(1, []ReviewFinding{
		{Severity: "blocking", Title: "nil map dereference", Path: "web/bridge/a.go", Line: 42, Body: "dereference without a nil check"},
	}, nil))
	reason := "address the nil map dereference in web/bridge/a.go"
	cmd := FactoryCommand{RequestID: "retry-1", Kind: "retry", DecisionID: "decision-item", Reason: reason}
	if err := factoryApplyCommand(&i, cmd, now); err != nil {
		t.Fatalf("a real retry was refused: %v", err)
	}
	if got := i.Grants[len(i.Grants)-1].Reason; got != reason {
		t.Fatalf("journalled reason = %q, want exactly %q", got, reason)
	}
	for _, e := range i.History {
		if e.Kind == "retry_brief_added" {
			t.Fatalf("a real retry journalled a retry_brief_added event: %+v", e)
		}
	}
}

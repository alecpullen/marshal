package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// synthTurnStack is a session/stack snapshot naming one turn: its user prompt,
// the assistant messages it wrote, and its final message.
func synthTurnStack(t *testing.T, turn, user string, assistant []string, final string) json.RawMessage {
	t.Helper()
	nodes := []any{map[string]any{"id": turn, "kind": "turn"}}
	if user != "" {
		nodes = append(nodes, map[string]any{
			"id": turn + ":user", "kind": "message", "parent": turn,
			"message": map[string]any{"role": "user", "content": user},
		})
	}
	for i, body := range assistant {
		nodes = append(nodes, map[string]any{
			"id": fmt.Sprintf("%s:assistant:%d", turn, i), "kind": "message", "parent": turn,
			"message": map[string]any{"role": "assistant", "content": body},
		})
	}
	if final != "" {
		nodes = append(nodes, map[string]any{
			"id": "final:" + turn, "kind": "final", "parent": turn,
			"message": map[string]any{"content": final},
		})
	}
	raw, err := json.Marshal(map[string]any{"roots": []string{turn}, "nodes": nodes})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// synthTurnsStack is synthTurnStack for several turns in one transcript, in the
// order given.
func synthTurnsStack(t *testing.T, turns ...json.RawMessage) json.RawMessage {
	t.Helper()
	roots := make([]string, 0, len(turns))
	var nodes []any
	for _, raw := range turns {
		var tree struct {
			Roots []string `json:"roots"`
			Nodes []any    `json:"nodes"`
		}
		if err := json.Unmarshal(raw, &tree); err != nil {
			t.Fatal(err)
		}
		roots = append(roots, tree.Roots...)
		nodes = append(nodes, tree.Nodes...)
	}
	out, err := json.Marshal(map[string]any{"roots": roots, "nodes": nodes})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// synthFixture is one worker turn whose report is synthesized: the worker
// session a delegated fixture provides, and the synthesizer requests the bridge
// actually sent.
type synthFixture struct {
	dw      *delegatedWorkers
	workers *factoryWorkers
	// requests is every synthesis request the bridge sent, in order.
	requests []factorySynthRequest
	// answer is what the synthesizer answers next. Nil answers a completed
	// implementer report whose narration is the fixture's own.
	answer func(factorySynthRequest) (factorySynthResponse, error)
}

func newSynthFixture(t *testing.T, sessions ...string) *synthFixture {
	t.Helper()
	fx := &synthFixture{dw: newDelegatedWorkers(t, "i1", sessions...)}
	fx.workers = newFactoryWorkers(fx.dw.fleet)
	// A retry after a transient failure is proved without waiting its own
	// backoff out: the wait is the factory's, not the retry's subject.
	fx.workers.reportBackoff = func(int) time.Duration { return 0 }
	fx.workers.synthesize = func(_ context.Context, req factorySynthRequest) (factorySynthResponse, error) {
		fx.requests = append(fx.requests, req)
		if fx.answer != nil {
			return fx.answer(req)
		}
		return factorySynthResponse{
			Outcome: "complete", Summary: "implemented",
			Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach"},
		}, nil
	}
	return fx
}

// lastRequest is the synthesis request the bridge sent most recently.
func (f *synthFixture) lastRequest(t *testing.T) factorySynthRequest {
	t.Helper()
	if len(f.requests) == 0 {
		t.Fatal("no synthesis request was sent")
	}
	return f.requests[len(f.requests)-1]
}

// routing reads one request's routing object.
func (f *synthFixture) routing(t *testing.T, req factorySynthRequest) map[string]any {
	t.Helper()
	var out map[string]any
	if len(req.Routing) > 0 {
		if err := json.Unmarshal(req.Routing, &out); err != nil {
			t.Fatalf("routing is not an object: %v", err)
		}
	}
	return out
}

// TestFactorySynthesizeImplementerTurn pins the implementer half of Mode A: a
// turn that reported in plain markdown is turned into the canonical report by
// the host synthesizer, which is told the approved plan, the item's implementer
// routing and the round's committed changes — and the identifiers the model
// never sees are stamped by the bridge.
func TestFactorySynthesizeImplementerTurn(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, _, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	fx.dw.item.Title = "ship the thing"
	fx.dw.item.Approvals[0].Plan = "the plan"
	fx.dw.item.Approvals[0].Config.ImplementerRouting = json.RawMessage(`{"model":"test/frontier"}`)

	plain := "I implemented the approved scope, and the tests pass."
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "do the work", nil, ""),
		synthTurnStack(t, "turn:2", "do the work", nil, plain),
		nil)
	effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &fx.dw.workers[0], ExpectedBase: base}
	out, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
	if err != nil {
		t.Fatalf("a completed implementer turn was refused: %v", err)
	}
	if out.Report == nil || !out.Confirmed || out.Report.Outcome != "complete" {
		t.Fatalf("the synthesized report was not accepted: %+v", out)
	}
	// The operation is the bridge's to stamp; the model never sees it.
	if out.Report.OperationID != "op1" {
		t.Fatalf("operationId = %q, want the effect's own", out.Report.OperationID)
	}
	if out.Report.Narration == nil || out.Report.Narration.Issue != "the issue" || out.Report.Narration.Approach != "the approach" {
		t.Fatalf("the narration was dropped: %+v", out.Report.Narration)
	}

	req := fx.lastRequest(t)
	if req.Role != "implementer" {
		t.Fatalf("role = %q, want implementer", req.Role)
	}
	if req.TaskTitle != "ship the thing" || req.Plan != "the plan" {
		t.Fatalf("grounding = %q / %q", req.TaskTitle, req.Plan)
	}
	if req.FinalMessage != plain {
		t.Fatalf("finalMessage = %q, want the turn's own message", req.FinalMessage)
	}
	if req.ReviewContext != nil {
		t.Fatalf("an implementer was told a review context: %+v", req.ReviewContext)
	}
	// The round's committed changes ground the narration, so a summary cannot
	// invent work the branch does not hold.
	if req.GitContext == nil || req.GitContext.Commits == "" || req.GitContext.DiffStat == "" {
		t.Fatalf("git context = %+v, want the round's commits and diffstat", req.GitContext)
	}
	if !strings.Contains(req.GitContext.Commits, "head") {
		t.Fatalf("git commits = %q, want the round's commit", req.GitContext.Commits)
	}
	routing := fx.routing(t, req)
	if routing["model"] != "test/frontier" || routing["role"] != "implementer" {
		t.Fatalf("routing = %v, want the item's implementer route with the role named", routing)
	}
}

// TestFactorySynthesizeNeedsInputCarriesChoices pins decisions C1 and C3 on the
// path production takes — the host synthesizer, not a report built by hand: the
// ways forward a worker offered in plain markdown reach the question report the
// bridge stores, cleaned by exactly the rules a parsed report's choices are, so
// the Studio can draw them and the worker's next prompt can name the one taken.
func TestFactorySynthesizeNeedsInputCarriesChoices(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, _, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{
			Outcome:  "needs_input",
			Question: "Which branch should the change target?",
			Reason:   "The plan names two branches.",
			Choices: []FactoryChoice{
				{Label: " target the release branch ", Detail: " It is already cut. ", Recommended: true},
				{Label: "target the main branch"},
				// A repeated label and a second recommendation are the
				// cleaner's to drop, not the report's to keep.
				{Label: "TARGET the release branch", Recommended: true},
			},
		}, nil
	}
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "do the work", nil, ""),
		synthTurnStack(t, "turn:2", "do the work", nil, "Which branch should I target? The release branch or main."),
		nil)
	effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &fx.dw.workers[0], ExpectedBase: base}
	out, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
	if err != nil {
		t.Fatalf("a question was refused: %v", err)
	}
	if out.Report == nil || out.Report.Outcome != "needs_input" {
		t.Fatalf("the synthesized question was not accepted: %+v", out.Report)
	}
	want := []FactoryChoice{
		{Label: "target the release branch", Detail: "It is already cut.", Recommended: true},
		{Label: "target the main branch"},
	}
	if len(out.Report.Choices) != len(want) {
		t.Fatalf("choices = %+v, want %+v", out.Report.Choices, want)
	}
	for n := range want {
		if out.Report.Choices[n] != want[n] {
			t.Fatalf("choice %d = %+v, want %+v", n, out.Report.Choices[n], want[n])
		}
	}
}

// TestFactorySynthesizeNeedsInputCarriesPersonOnly pins factory reliability
// finding 9 on the synthesis path, which is the path production takes: the
// synthesizer transcribes the worker's own sentence about who can decide into
// the report's flag, and the flag is kept only beside a choice list it could
// qualify.
func TestFactorySynthesizeNeedsInputCarriesPersonOnly(t *testing.T) {
	flag := func(v bool) *bool { return &v }
	for _, tc := range []struct {
		name       string
		personOnly *bool
		choices    []FactoryChoice
		want       bool
	}{
		{
			name:    "an in-scope recommendation needs nobody",
			choices: []FactoryChoice{{Label: "Leave the batch path alone", Recommended: true}, {Label: "Cover it too"}},
			want:    false,
		},
		{
			name:       "a question only a person can decide stays a person's",
			personOnly: flag(true),
			choices:    []FactoryChoice{{Label: "Leave the batch path alone", Recommended: true}, {Label: "Cover it too"}},
			want:       true,
		},
		{
			name:       "a flag with no choices is dropped",
			personOnly: flag(true),
			want:       false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newSynthFixture(t, "s1")
			base, _, _ := delegatedRepo(t, fx.dw)
			fx.dw.item.BaseSHA = base
			fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
				return factorySynthResponse{
					Outcome:    "needs_input",
					Question:   "Should the guard also cover the batch path?",
					Reason:     "The plan is silent on the batch path.",
					Choices:    tc.choices,
					PersonOnly: tc.personOnly,
				}, nil
			}
			fx.dw.script(t, 0,
				synthTurnStack(t, "turn:1", "do the work", nil, ""),
				synthTurnStack(t, "turn:2", "do the work", nil, "Should the guard also cover the batch path?"),
				nil)
			effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &fx.dw.workers[0], ExpectedBase: base}
			out, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
			if err != nil {
				t.Fatalf("a question was refused: %v", err)
			}
			if out.Report == nil || out.Report.Outcome != "needs_input" {
				t.Fatalf("the synthesized question was not accepted: %+v", out.Report)
			}
			if out.Report.PersonOnly != tc.want {
				t.Fatalf("personOnly = %v, want %v", out.Report.PersonOnly, tc.want)
			}
		})
	}
}

// TestFactorySynthesizedCompleteTurnDropsChoices pins the other side: a
// completed turn never carries a question's choices, whatever the synthesizer
// volunteered.
func TestFactorySynthesizedCompleteTurnDropsChoices(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, _, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{
			Outcome: "complete", Summary: "added the guard",
			Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach"},
			Choices:   []FactoryChoice{{Label: "target the release branch"}, {Label: "target the main branch"}},
		}, nil
	}
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "do the work", nil, ""),
		synthTurnStack(t, "turn:2", "do the work", nil, "I added the guard and ran the tests."),
		nil)
	effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &fx.dw.workers[0], ExpectedBase: base}
	out, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
	if err != nil {
		t.Fatalf("a completed turn was refused: %v", err)
	}
	if out.Report == nil || out.Report.Outcome != "complete" {
		t.Fatalf("the report was not accepted: %+v", out.Report)
	}
	if len(out.Report.Choices) != 0 {
		t.Fatalf("a completed turn carried choices: %+v", out.Report.Choices)
	}
}

// TestFactorySynthesizeReviewerTurn pins decision D2 and the reviewer half of
// Mode A: a review reported in plain markdown is synthesized on the item's
// *implementer* route, told the range under review and the findings earlier
// rounds of the approval reported, and the base and head are stamped by the
// bridge rather than copied from the model.
func TestFactorySynthesizeReviewerTurn(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, head, _ := delegatedRepo(t, fx.dw)
	fx.dw.asReviewer(t, 0)
	fx.dw.item.BaseSHA = base
	fx.dw.item.Approvals[0].Revision = 1
	fx.dw.item.Approvals[0].Config.ImplementerRouting = json.RawMessage(`{"model":"test/frontier"}`)
	fx.dw.item.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"model":"test/cheap-review"}`)
	fx.dw.item.Rounds = []FactoryRound{{
		Number: 1, ApprovalRevision: 1, HeadSHA: base,
		Review: &FactoryReport{
			OperationID: "review-0", Outcome: "complete", Summary: "reviewed", InputsAccessible: true, BaseSHA: base, HeadSHA: base,
			Findings: []ReviewFinding{{Severity: "should-fix", Title: "tidy up", Path: "app.go"}},
		},
	}}
	accessible := true
	fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{
			Outcome: "complete", Summary: "reviewed", InputsAccessible: &accessible,
			Findings:       []factorySynthFinding{{Severity: "should-fix", Title: "tidy up", Path: "app.go"}},
			FindingAnswers: []FindingAnswer{{ID: "1/0", Fixed: true}},
		}, nil
	}
	plain := "The repair answers the earlier finding; I found nothing new."
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "review it", nil, ""),
		synthTurnStack(t, "turn:2", "review it", nil, plain),
		nil)
	effect := FactoryEffect{ID: "op1", Kind: "review", Round: 2, ApprovalRevision: 1, Worker: &fx.dw.workers[0], ExpectedBase: base, ExpectedHead: head}
	out, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
	if err != nil {
		t.Fatalf("a completed review was refused: %v", err)
	}
	if out.Report == nil || !out.Confirmed || out.Report.Outcome != "complete" {
		t.Fatalf("the synthesized review was not accepted: %+v", out)
	}
	// The range is stamped from the effect, not read from the model's words.
	if out.Report.BaseSHA != base || out.Report.HeadSHA != head {
		t.Fatalf("base/head = %q/%q, want the effect's %q/%q", out.Report.BaseSHA, out.Report.HeadSHA, base, head)
	}
	if len(out.Report.Findings) != 1 || out.Report.Findings[0].Title != "tidy up" || out.Report.Findings[0].Severity != "should-fix" {
		t.Fatalf("the review's findings were dropped or reworded: %+v", out.Report.Findings)
	}
	if len(out.Report.FindingAnswers) != 1 || out.Report.FindingAnswers[0] != (FindingAnswer{ID: "1/0", Fixed: true}) {
		t.Fatalf("the review's answers about earlier findings were dropped: %+v", out.Report.FindingAnswers)
	}

	req := fx.lastRequest(t)
	if req.Role != "reviewer" {
		t.Fatalf("role = %q, want reviewer", req.Role)
	}
	// Decision D2: synthesis always runs on the implementer model, even for a
	// review, so a review is never transcribed on a different tier.
	routing := fx.routing(t, req)
	if routing["model"] != "test/frontier" || routing["role"] != "implementer" {
		t.Fatalf("routing = %v, want the item's implementer route", routing)
	}
	if req.GitContext != nil {
		t.Fatalf("a reviewer was given implementer git context: %+v", req.GitContext)
	}
	if req.ReviewContext == nil || req.ReviewContext.BaseSHA != base || req.ReviewContext.HeadSHA != head {
		t.Fatalf("review context = %+v, want the range under review", req.ReviewContext)
	}
	if len(req.ReviewContext.EarlierFindings) != 1 || req.ReviewContext.EarlierFindings[0] != "round 1 [should-fix] tidy up (app.go) [id 1/0]" {
		t.Fatalf("earlier findings = %v, want the earlier round's own line with its id", req.ReviewContext.EarlierFindings)
	}
	if len(req.ReviewContext.RequiredAnswers) != 1 || req.ReviewContext.RequiredAnswers[0] != "1/0" {
		t.Fatalf("required answers = %v, want the earlier finding's id", req.ReviewContext.RequiredAnswers)
	}
}

// TestFactorySynthesizeReviewInputsInaccessible pins the preserved safety rule:
// a synthesized review that says it could not read an input is the question it
// is, not a completed review.
func TestFactorySynthesizeReviewInputsInaccessible(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, head, _ := delegatedRepo(t, fx.dw)
	fx.dw.asReviewer(t, 0)
	fx.dw.item.BaseSHA = base
	accessible := false
	fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{
			Outcome: "complete", Summary: "reviewed what I could", InputsAccessible: &accessible,
			Reason: "docs/design.md is missing",
		}, nil
	}
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "review it", nil, ""),
		synthTurnStack(t, "turn:2", "review it", nil, "I could not read the design document."),
		nil)
	effect := FactoryEffect{ID: "op1", Kind: "review", Round: 1, ApprovalRevision: 1, Worker: &fx.dw.workers[0], ExpectedBase: base, ExpectedHead: head}
	out, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
	if err != nil {
		t.Fatalf("an unreadable input failed the turn instead of asking: %v", err)
	}
	if out.Report == nil || out.Report.Outcome != "needs_input" || !out.Confirmed {
		t.Fatalf("the review completed with inputsAccessible false: %+v", out.Report)
	}
	if out.Report.Reason != "docs/design.md is missing" {
		t.Fatalf("reason = %q, want the reviewer's own", out.Report.Reason)
	}
	if !strings.Contains(out.Report.Question, "could not read an input") {
		t.Fatalf("question = %q, want the standard prompt", out.Report.Question)
	}
}

// TestFactorySynthesizeIncompleteIsNeverCompleted pins decision D7: an
// incomplete answer is a refusal, never a completion.
func TestFactorySynthesizeIncompleteIsNeverCompleted(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, _, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{Outcome: "incomplete", Reason: "the turn was cut off"}, nil
	}
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "do the work", nil, ""),
		synthTurnStack(t, "turn:2", "do the work", nil, "I started editing files."),
		nil)
	effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &fx.dw.workers[0], ExpectedBase: base}
	out, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
	if err == nil {
		t.Fatalf("an incomplete turn was completed: %+v", out)
	}
	if !errors.Is(err, ErrFactoryInvalidResult) {
		t.Fatalf("err = %v, want an invalid result", err)
	}
	if !strings.Contains(err.Error(), "the turn was cut off") {
		t.Fatalf("err = %v, want the synthesizer's reason", err)
	}
	if out.Report != nil {
		t.Fatalf("an incomplete turn produced a report: %+v", out.Report)
	}
}

// A hand-back is a finished turn of a kind the factory can act on: the effect
// completes with the report, its range read from the bridge's own evidence, and
// nothing published. It is not the invalid result an incomplete turn is.
func TestPartialSynthesisCompletesTheImplementEffect(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, _, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{
			Outcome:   "partial",
			Summary:   "Task 1 landed; tasks 2 and 3 remain.",
			Remaining: []string{" Task 2: the bridge's reading ", "   ", "Task 3: continuing"},
		}, nil
	}
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "do the work", nil, ""),
		synthTurnStack(t, "turn:2", "do the work", nil, "Task 1 of 3 committed; tasks 2 and 3 remain."),
		nil)
	effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &fx.dw.workers[0], ExpectedBase: base, Round: 1}
	out, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
	if err != nil {
		t.Fatalf("a partial turn failed the effect: %v", err)
	}
	if out.Report == nil || out.Report.Outcome != "partial" {
		t.Fatalf("report = %+v, want a partial outcome", out.Report)
	}
	if got, want := strings.Join(out.Report.Remaining, "|"), "Task 2: the bridge's reading|Task 3: continuing"; got != want {
		t.Fatalf("Remaining = %q, want %q", got, want)
	}
	if out.Report.OperationID != effect.ID {
		t.Fatalf("OperationID = %q, want %q", out.Report.OperationID, effect.ID)
	}
	// The range is the bridge's: the round's base, and never a head the model
	// wrote. The end head is stamped when the effect completes, from the
	// checkout the turn left, which is not this layer's to read yet.
	if out.Report.BaseSHA != base || out.Report.HeadSHA != effect.ExpectedHead {
		t.Fatalf("range = %q..%q, want %q..%q", out.Report.BaseSHA, out.Report.HeadSHA, base, effect.ExpectedHead)
	}
	if out.Report.Narration != nil {
		t.Fatalf("a hand-back carries a narration: %+v", out.Report.Narration)
	}
	if !out.Confirmed {
		t.Fatal("the hand-back was not confirmed")
	}
}

// A worker's own final block may report a hand-back too: an older control agent
// falls back to the parsed report, and it has to read the same fourth outcome.
func TestParsedPartialReportIsAccepted(t *testing.T) {
	text := "Committed task 1 and ran its tests.\n\n```json\n" +
		`{"operationId":"op1","outcome":"partial","summary":"Task 1 landed.","remaining":["  Task 2: the bridge  ","Task 3: continuing"]}` +
		"\n```\n"
	report, err := ParseFactoryReport(text, "op1", "implementer", "base1", "head1")
	if err != nil {
		t.Fatalf("a parsed hand-back was refused: %v", err)
	}
	if report.Outcome != "partial" || report.Summary != "Task 1 landed." {
		t.Fatalf("report = %+v", report)
	}
	if got, want := strings.Join(report.Remaining, "|"), "Task 2: the bridge|Task 3: continuing"; got != want {
		t.Fatalf("Remaining = %q, want %q", got, want)
	}
	if report.BaseSHA != "base1" || report.HeadSHA != "head1" {
		t.Fatalf("range = %q..%q, want the caller's", report.BaseSHA, report.HeadSHA)
	}
}

// A hand-back with nothing left to do is not a hand-back: resuming a worker on
// an empty list would be a round that cannot know what to change.
func TestPartialWithoutRemainingIsInvalid(t *testing.T) {
	effect := FactoryEffect{ID: "op1", Kind: "implement", ExpectedBase: "base1"}
	if _, err := factoryReportFromSynthesis(factorySynthResponse{Outcome: "partial", Summary: "did some"}, effect, "implementer", ""); err == nil || !strings.Contains(err.Error(), "remaining") {
		t.Fatalf("err = %v, want the missing remaining list to be refused", err)
	}
	if _, err := factoryReportFromSynthesis(factorySynthResponse{Outcome: "partial", Summary: "did some", Remaining: []string{"  "}}, effect, "implementer", ""); err == nil || !strings.Contains(err.Error(), "remaining") {
		t.Fatalf("err = %v, want a blank remaining list to be refused", err)
	}
	// A review is never partial, whatever list it volunteers.
	if _, err := factoryReportFromSynthesis(factorySynthResponse{Outcome: "partial", Summary: "read half", Remaining: []string{"the rest"}}, effect, "reviewer", ""); err == nil || !strings.Contains(err.Error(), "never partial") {
		t.Fatalf("err = %v, want a partial review to be refused", err)
	}

	text := "```json\n" + `{"operationId":"op1","outcome":"partial","summary":"did some","remaining":[]}` + "\n```\n"
	if _, err := ParseFactoryReport(text, "op1", "implementer", "base1", "head1"); err == nil || !strings.Contains(err.Error(), "remaining") {
		t.Fatalf("err = %v, want a parsed hand-back without a list to be refused", err)
	}
}

// The fourth outcome is additive: an incomplete turn is still a refusal, so a
// turn that was cut off still stops for a person rather than resuming anything.
func TestIncompleteStillStopsForAPerson(t *testing.T) {
	effect := FactoryEffect{ID: "op1", Kind: "implement", ExpectedBase: "base1"}
	report, err := factoryReportFromSynthesis(factorySynthResponse{Outcome: "incomplete", Reason: "the turn was cut off mid-edit"}, effect, "implementer", "")
	if err == nil {
		t.Fatalf("an incomplete turn completed the effect: %+v", report)
	}
	if !strings.Contains(err.Error(), "the turn was cut off mid-edit") {
		t.Fatalf("err = %v, want the synthesizer's reason", err)
	}
	if report.Outcome != "" || report.Remaining != nil {
		t.Fatalf("an incomplete turn produced a report: %+v", report)
	}
}

// TestFactorySynthesizeShortFinalTakesTheTurnTail pins the short-final fallback:
// a worker that wrote its analysis in earlier assistant messages and ended with
// "Done." is synthesized from those messages — and only from its own turn.
func TestFactorySynthesizeShortFinalTakesTheTurnTail(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, _, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "do the work", []string{"an earlier turn's analysis"}, ""),
		synthTurnsStack(t,
			synthTurnStack(t, "turn:1", "do the work", []string{"an earlier turn's analysis"}, ""),
			synthTurnStack(t, "turn:2", "do the work", []string{"first analysis", "second analysis"}, "Done.")),
		nil)
	effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &fx.dw.workers[0], ExpectedBase: base}
	if _, err := fx.workers.Execute(context.Background(), fx.dw.item, effect); err != nil {
		t.Fatalf("a short final message failed the turn: %v", err)
	}
	req := fx.lastRequest(t)
	if len(req.RecentAssistantMessages) != 2 {
		t.Fatalf("recentAssistantMessages = %v, want the turn's two messages", req.RecentAssistantMessages)
	}
	if req.RecentAssistantMessages[0] != "first analysis" || req.RecentAssistantMessages[1] != "second analysis" {
		t.Fatalf("recentAssistantMessages = %v, want the turn's own messages in order", req.RecentAssistantMessages)
	}
	for _, body := range req.RecentAssistantMessages {
		if strings.Contains(body, "earlier turn") {
			t.Fatalf("another turn's message leaked into the request: %v", req.RecentAssistantMessages)
		}
	}
}

// TestFactorySynthesizeRejectsAnUnchangedFinal pins the turn's own boundary: a
// stack that still ends on the pre-turn final proves this turn wrote none, so
// the turn is refused rather than described — and stamped — with an earlier
// round's words. Repair rounds reuse the worker session, so a stack holding
// more than one final message is the normal case.
func TestFactorySynthesizeRejectsAnUnchangedFinal(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, _, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	stack := synthTurnsStack(t,
		synthTurnStack(t, "turn:1", "do the work", nil, "the first round's report"),
		synthTurnStack(t, "turn:2", "keep going", nil, "the second round's report"))
	// The turn ended without writing a final message: the post-turn stack is
	// the pre-turn one.
	fx.dw.script(t, 0, stack, stack, nil)
	effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &fx.dw.workers[0], ExpectedBase: base}
	out, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
	if err == nil {
		t.Fatalf("a turn that wrote no final message produced a report: %+v", out)
	}
	if !errors.Is(err, ErrFactoryInvalidResult) || !strings.Contains(err.Error(), "no new final report") {
		t.Fatalf("err = %v, want the turn refused for having no new final", err)
	}
	if out.Report != nil {
		t.Fatalf("an earlier round's final message became this turn's report: %+v", out.Report)
	}
	if len(fx.requests) != 0 {
		t.Fatalf("an earlier round's final message was synthesized: %+v", fx.requests)
	}
}

// TestFactorySynthesizeUnsupportedFallsBackToTheReport pins the downgrade: a
// control agent that does not serve host/synthesize_report — an older marshal
// binary — leaves the bridge on the legacy JSON report, and only there is the
// continuation identity still read from the report.
func TestFactorySynthesizeUnsupportedFallsBackToTheReport(t *testing.T) {
	unsupported := func(factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{}, ErrUnsupported{Feature: "synthesize_report"}
	}
	t.Run("an implementer turn takes the legacy report", func(t *testing.T) {
		fx := newSynthFixture(t, "s1")
		fx.answer = unsupported
		fx.dw.script(t, 0,
			delegatedTurnStack(t, "turn:1", nil, ""),
			delegatedTurnStack(t, "turn:2", nil, delegatedReport("op1")),
			nil)
		out, err := fx.workers.Execute(context.Background(), fx.dw.item, fx.dw.effect(0, "op1"))
		if err != nil {
			t.Fatalf("a legacy report was refused after an unsupported synthesis: %v", err)
		}
		if out.Report == nil || out.Report.Outcome != "needs_input" || !out.Confirmed {
			t.Fatalf("the legacy report was not read: %+v", out)
		}
	})
	t.Run("a continuation still checks the identity it names", func(t *testing.T) {
		fx := newSynthFixture(t, "s1")
		fx.answer = unsupported
		worker := fx.dw.workers[0]
		d := &FactoryDelegatedTurn{
			EffectID: "op1", WorkerID: worker.AgentID, SessionID: worker.SessionID,
			ParentTurnID: "turn:1", ContinuationID: "cont-1", State: factoryDelegatedDispatched,
		}
		fx.dw.item.Effects = []FactoryEffect{{ID: "op1", Kind: "implement", Status: "dispatched", Worker: &worker, Delegated: d}}
		fx.dw.script(t, 0,
			synthTurnStack(t, "turn:1", "do the work", nil, ""),
			synthTurnStack(t, "turn:2", "Continuation ID: cont-1", nil, continuationReport("cont-other", "which way?")),
			delegatedStatus(t, true))
		effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &worker, Delegated: d}
		_, err := fx.workers.Continue(context.Background(), fx.dw.item, effect)
		if err == nil {
			t.Fatal("a legacy continuation report naming another iteration was accepted")
		}
		if !errors.Is(err, ErrFactoryInvalidResult) || !strings.Contains(err.Error(), "cont-other") {
			t.Fatalf("err = %v, want the named continuation rejected", err)
		}
	})
}

// TestFactorySynthesizeContinuationStampsTheIteration pins the live continuation
// under Mode A: a reply in plain markdown carries no continuationId, and the
// bridge binds the result to the iteration it dispatched.
func TestFactorySynthesizeContinuationStampsTheIteration(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	worker := fx.dw.workers[0]
	d := &FactoryDelegatedTurn{
		EffectID: "op1", WorkerID: worker.AgentID, SessionID: worker.SessionID,
		ParentTurnID: "turn:1", ContinuationID: "cont-1", State: factoryDelegatedDispatched,
	}
	fx.dw.item.Effects = []FactoryEffect{{ID: "op1", Kind: "implement", Status: "dispatched", Worker: &worker, Delegated: d}}
	fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{Outcome: "needs_input", Question: "which way?", Reason: "ambiguous"}, nil
	}
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "do the work", nil, ""),
		synthTurnStack(t, "turn:2", "Continuation ID: cont-1", nil, "The children finished; which approach do you want?"),
		delegatedStatus(t, true))
	effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &worker, Delegated: d}
	out, err := fx.workers.Continue(context.Background(), fx.dw.item, effect)
	if err != nil {
		t.Fatalf("a plain-markdown continuation reply was refused: %v", err)
	}
	if out.Report == nil || out.Report.Outcome != "needs_input" || !out.Confirmed {
		t.Fatalf("the continuation result is not the report: %+v", out)
	}
	if out.Continuation != "cont-1" {
		t.Fatalf("continuation = %q, want the iteration that was dispatched", out.Continuation)
	}
	if got := fx.lastRequest(t); got.Role != "implementer" {
		t.Fatalf("role = %q, want the worker's own", got.Role)
	}
}

// TestFactoryContinuationEvidenceBindsThePromptStructurally pins decision D9:
// crash recovery identifies the continuation turn by the bridge's own
// "Continuation ID:" line in that turn's user message, so a plain-markdown
// reply is provable — while a final message from an earlier turn never is, and
// a legacy JSON report keeps answering for a turn dispatched before the upgrade.
func TestFactoryContinuationEvidenceBindsThePromptStructurally(t *testing.T) {
	plain := "The children finished and the work is done."
	legacy := continuationReport("cont-1", "the fresh report")
	for _, tc := range []struct {
		name     string
		stack    json.RawMessage
		accepted bool
		// dispatched is whether the transcript shows a turn after the
		// delegated parent turn at all, which is a weaker fact than acceptance.
		dispatched bool
		report     string
	}{
		{
			name: "a plain reply to this continuation's own prompt",
			stack: synthTurnsStack(t,
				synthTurnStack(t, "turn:1", "do the work", nil, "the early report"),
				synthTurnStack(t, "turn:2", "Continuation ID: cont-1\nTask: the thing", nil, plain)),
			accepted: true, dispatched: true, report: plain,
		},
		{
			name: "a legacy JSON reply binding itself",
			stack: synthTurnsStack(t,
				synthTurnStack(t, "turn:1", "do the work", nil, "the early report"),
				synthTurnStack(t, "turn:2", "keep going", nil, legacy)),
			accepted: true, dispatched: true, report: legacy,
		},
		{
			name: "a plain reply to another iteration's prompt",
			stack: synthTurnsStack(t,
				synthTurnStack(t, "turn:1", "do the work", nil, "the early report"),
				synthTurnStack(t, "turn:2", "Continuation ID: cont-2", nil, plain)),
			dispatched: true,
		},
		{
			// The parent turn is where the delegation was recorded, so a final
			// message there is the early report itself: it proves neither a
			// dispatch nor an answer.
			name:  "a final message from the delegated parent turn",
			stack: synthTurnsStack(t, synthTurnStack(t, "turn:1", "Continuation ID: cont-1", nil, plain)),
		},
		{
			name: "a plain reply with no continuation prompt at all",
			stack: synthTurnsStack(t,
				synthTurnStack(t, "turn:1", "do the work", nil, "the early report"),
				synthTurnStack(t, "turn:2", "something else entirely", nil, plain)),
			dispatched: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dw := newDelegatedWorkers(t, "i1", "s1")
			worker := dw.workers[0]
			d := &FactoryDelegatedTurn{
				EffectID: "op1", WorkerID: worker.AgentID, SessionID: worker.SessionID,
				ParentTurnID: "turn:1", ContinuationID: "cont-1", State: factoryDelegatedDispatched,
			}
			dw.item.Effects = []FactoryEffect{{ID: "op1", Kind: "implement", Status: "dispatched", Worker: &worker, Delegated: d}}
			dw.transports[0].stackResult = tc.stack
			effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &worker, Delegated: d}
			ev, err := newFactoryWorkers(dw.fleet).continuationEvidence(context.Background(), dw.item, effect)
			if err != nil {
				t.Fatalf("continuationEvidence: %v", err)
			}
			if !ev.Known {
				t.Fatalf("evidence = %+v, want a known transcript", ev)
			}
			if ev.Dispatched != tc.dispatched {
				t.Fatalf("dispatched = %v, want %v (%+v)", ev.Dispatched, tc.dispatched, ev)
			}
			if ev.Accepted != tc.accepted {
				t.Fatalf("accepted = %v, want %v (%+v)", ev.Accepted, tc.accepted, ev)
			}
			if tc.accepted && (ev.Report != tc.report || ev.Turn != "turn:2") {
				t.Fatalf("evidence = %+v, want turn:2 with the final message", ev)
			}
		})
	}
}

// TestFactoryRecoverySynthesizesARecoveredContinuation pins the crash-recovery
// half of Mode A: a recovered turn that reported in plain markdown is
// synthesized through the same seam a live turn uses, and an adapter that cannot
// synthesize leaves the effect uncertain rather than guessing.
func TestFactoryRecoverySynthesizesARecoveredContinuation(t *testing.T) {
	dw := newDelegatedWorkers(t, "i1", "s1")
	worker := dw.workers[0]
	d := &FactoryDelegatedTurn{
		EffectID: "op1", WorkerID: worker.AgentID, SessionID: worker.SessionID,
		ParentTurnID: "turn:1", ChildIDs: []int64{7}, ContinuationID: "cont-1", State: factoryDelegatedDispatched,
	}
	item := dw.item
	item.Effects = []FactoryEffect{{ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, Delegated: d}}
	proof := factoryContinuationEvidence{Known: true, Dispatched: true, Accepted: true, Report: "The children finished; which way?", Turn: "turn:2"}
	obs := FactoryObservation{
		Workers:  []FactoryWorker{worker},
		Children: []FactoryChildSession{{SessionID: worker.SessionID, Known: true, Children: []FactoryChild{{SessionID: worker.SessionID, ID: 7, Status: "done", Terminal: true}}}},
	}

	t.Run("a plain-markdown recovery is synthesized and accepted", func(t *testing.T) {
		fx := newSynthFixture(t, "s1")
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			return factorySynthResponse{Outcome: "needs_input", Question: "which way?", Reason: "ambiguous"}, nil
		}
		effects := &factoryEffects{fleet: fx.dw.fleet, workers: fx.workers}
		c := NewFactoryController(nil, effects, nil)
		out, ok := c.recoveryOutcome(context.Background(), item, item.Effects[0], obs, proof)
		if !ok {
			t.Fatal("a plain-markdown recovered continuation was not accepted")
		}
		if out.Report == nil || out.Report.Outcome != "needs_input" || out.Continuation != "cont-1" {
			t.Fatalf("recovered outcome = %+v", out)
		}
		req := fx.lastRequest(t)
		if req.FinalMessage != proof.Report || req.Role != "implementer" {
			t.Fatalf("synthesis request = %+v, want the recovered text as the implementer's", req)
		}
	})

	t.Run("an adapter that cannot synthesize stays uncertain", func(t *testing.T) {
		// continuationRecoveryEffects is a scripted adapter with no synthesis
		// seam: a report it cannot parse is simply not accepted.
		fx := &continuationRecoveryEffects{observation: obs}
		c := NewFactoryController(nil, fx, nil)
		if out, ok := c.recoveryOutcome(context.Background(), item, item.Effects[0], obs, proof); ok {
			t.Fatalf("an unverifiable recovered report was accepted: %+v", out)
		}
	})
}

// TestFactorySynthesizeUsesTheApprovalTheTurnRanUnder pins the request's scope:
// an effect carries the approval revision it was dispatched under, so a turn
// that finishes after a re-approval is transcribed against the plan and the
// implementer route it actually ran with, not the newer approval's.
func TestFactorySynthesizeUsesTheApprovalTheTurnRanUnder(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, _, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	ran := fx.dw.item.Approvals[0]
	ran.Revision = 1
	ran.Plan = "the plan the worker ran under"
	ran.Config.ImplementerRouting = json.RawMessage(`{"model":"test/ran"}`)
	reapproved := ran
	reapproved.Revision = 2
	reapproved.Plan = "the re-approved plan"
	reapproved.Config.ImplementerRouting = json.RawMessage(`{"model":"test/reapproved"}`)
	fx.dw.item.Approvals = []FactoryApproval{ran, reapproved}
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "do the work", nil, ""),
		synthTurnStack(t, "turn:2", "do the work", nil, "I implemented the approved scope."),
		nil)
	effect := FactoryEffect{ID: "op1", Kind: "implement", Round: 1, ApprovalRevision: 1, Worker: &fx.dw.workers[0], ExpectedBase: base}
	if _, err := fx.workers.Execute(context.Background(), fx.dw.item, effect); err != nil {
		t.Fatalf("a completed turn was refused: %v", err)
	}
	req := fx.lastRequest(t)
	if req.Plan != "the plan the worker ran under" {
		t.Fatalf("plan = %q, want the approval the turn ran under", req.Plan)
	}
	if routing := fx.routing(t, req); routing["model"] != "test/ran" {
		t.Fatalf("routing = %v, want the approval the turn ran under", routing)
	}
}

// synthControlFleet is the production synthesis path over a fake control agent:
// a fleet whose control child answers from the test rather than from a marshal
// binary, so the call itself — the guard, the method, the params and the
// downgrade — is covered without a model.
func synthControlFleet(t *testing.T) (*Fleet, *fakeAgent) {
	t.Helper()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatalf("load workspace: %v", err)
	}
	f := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	ctl := newFakeAgent()
	f.newControl = func() (*Child, error) { return &Child{Transport: ctl}, nil }
	t.Cleanup(f.Close)
	return f, ctl
}

// TestFactorySynthesizeReportCallDowngrades pins the production call's downgrade
// semantics: an older control agent answers the method with -32601, and that
// becomes ErrUnsupported so the caller keeps the legacy report path.
func TestFactorySynthesizeReportCallDowngrades(t *testing.T) {
	f, ctl := synthControlFleet(t)
	ctl.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == factorySynthesizeMethod {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}
	_, err := f.synthesizeFactoryReport(context.Background(), factorySynthRequest{Role: "implementer", FinalMessage: "I did the work."})
	var unsupported ErrUnsupported
	if !errors.As(err, &unsupported) || unsupported.Feature != "synthesize_report" {
		t.Fatalf("err = %v, want ErrUnsupported for synthesize_report", err)
	}
}

// TestFactorySynthesizeReportCallSendsTheRequest pins what the production call
// puts on the wire: the request in the host's own shape, with no session id (it
// is a host-level method), and the answer decoded from the host's result.
func TestFactorySynthesizeReportCallSendsTheRequest(t *testing.T) {
	f, ctl := synthControlFleet(t)
	ctl.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method != factorySynthesizeMethod {
			return nil, nil, false
		}
		return map[string]any{
			"outcome": "complete", "summary": "implemented",
			"narration": map[string]any{"issue": "the issue", "approach": "the approach"},
			"model":     "test/frontier", "attempts": 1,
		}, nil, true
	}
	res, err := f.synthesizeFactoryReport(context.Background(), factorySynthRequest{
		Role: "implementer", TaskTitle: "ship it", Plan: "the plan",
		FinalMessage:            "I did the work.",
		RecentAssistantMessages: []string{"the analysis"},
		Routing:                 json.RawMessage(`{"model":"test/frontier","role":"implementer"}`),
	})
	if err != nil {
		t.Fatalf("a synthesis that answered was refused: %v", err)
	}
	if res.Outcome != "complete" || res.Summary != "implemented" || res.Narration == nil || res.Narration.Issue != "the issue" {
		t.Fatalf("decoded result = %+v", res)
	}
	calls := ctl.calls(factorySynthesizeMethod)
	if len(calls) != 1 {
		t.Fatalf("the control agent saw %d synthesis calls, want 1", len(calls))
	}
	var params map[string]any
	if err := json.Unmarshal([]byte(calls[0]), &params); err != nil {
		t.Fatalf("params are not an object: %v", err)
	}
	if params["role"] != "implementer" || params["taskTitle"] != "ship it" || params["plan"] != "the plan" || params["finalMessage"] != "I did the work." {
		t.Fatalf("params = %v, want the request's own fields", params)
	}
	if _, ok := params["sessionId"]; ok {
		t.Fatalf("a host-level method was sent a session id: %v", params)
	}
	routing, _ := params["routing"].(map[string]any)
	if routing["model"] != "test/frontier" || routing["role"] != "implementer" {
		t.Fatalf("routing = %v, want the request's own", routing)
	}
}

// TestFactoryPlainMarkdownLifecycle drives one work item end to end through the
// wired synthesizer with no worker emitting JSON: a plain-markdown implementer,
// a plain-markdown reviewer that reports a should-fix, a plain-markdown repair,
// and a plain-markdown clean review. Every report is synthesized from the prose
// the worker wrote, and every worker prompt asks for an engineering report
// rather than a JSON block — so Mode A holds across a whole approval, not just
// one turn.
func TestFactoryPlainMarkdownLifecycle(t *testing.T) {
	fx := newSynthFixture(t, "s1", "s2")
	base, head, _ := delegatedRepo(t, fx.dw)
	fx.dw.asReviewer(t, 1)
	fx.dw.item.BaseSHA = base
	fx.dw.item.Approvals[0].Revision = 1
	implementer, reviewer := fx.dw.workers[0], fx.dw.workers[1]

	accessible := true
	implementCalls, reviewCalls := 0, 0
	fx.answer = func(req factorySynthRequest) (factorySynthResponse, error) {
		switch req.Role {
		case "reviewer":
			reviewCalls++
			res := factorySynthResponse{Outcome: "complete", Summary: "reviewed", InputsAccessible: &accessible, Findings: []factorySynthFinding{}}
			if reviewCalls == 1 {
				res.Findings = []factorySynthFinding{{
					Severity: "should-fix", Title: "the plan's second step is missing",
					Path: "web/bridge/x.go", Line: 4, Body: "the repair has to add it",
				}}
			}
			if req.ReviewContext != nil {
				for _, id := range req.ReviewContext.RequiredAnswers {
					res.FindingAnswers = append(res.FindingAnswers, FindingAnswer{ID: id, Fixed: true})
				}
			}
			return res, nil
		default:
			implementCalls++
			res := factorySynthResponse{
				Outcome: "complete", Summary: "implemented",
				Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach", Verification: "go test ./web/bridge/..."},
			}
			if implementCalls > 1 {
				res.RoundNote = "fixed the earlier finding"
			}
			return res, nil
		}
	}

	// Every prompt this lifecycle sends asks for prose and never for a JSON
	// block, whichever round and whichever role.
	requirePlainPrompt := func(t *testing.T, session int) string {
		t.Helper()
		prompt := fx.dw.sentPrompt(t, session)
		for _, unwanted := range []string{"fenced JSON", "```json", "operationId", "continuationId", "narration is a JSON"} {
			if strings.Contains(prompt, unwanted) {
				t.Fatalf("the worker was asked for %q:\n%s", unwanted, prompt)
			}
		}
		if !strings.Contains(prompt, "no JSON block is required") {
			t.Fatalf("the worker was not told the report is plain markdown:\n%s", prompt)
		}
		return prompt
	}

	// Round 1: a plain-markdown implementation.
	fx.dw.script(t, 0,
		synthTurnStack(t, "impl:1", "do the work", nil, ""),
		synthTurnStack(t, "impl:1", "do the work", nil, "I implemented the approved scope and ran the tests; they pass."),
		nil)
	implement1 := FactoryEffect{ID: "impl-1", Kind: "implement", Round: 1, ApprovalRevision: 1, Worker: &implementer, ExpectedBase: base}
	implOut, err := fx.workers.Execute(context.Background(), fx.dw.item, implement1)
	if err != nil {
		t.Fatalf("the plain-markdown implementation was refused: %v", err)
	}
	if implOut.Report == nil || !implOut.Confirmed || implOut.Report.Outcome != "complete" || implOut.Report.Narration == nil {
		t.Fatalf("the implementation's report = %+v", implOut)
	}
	if implOut.Report.OperationID != "impl-1" {
		t.Fatalf("operationId = %q, want the bridge's own", implOut.Report.OperationID)
	}
	requirePlainPrompt(t, 0)
	fx.dw.item.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: base, HeadSHA: head, Implementation: implOut.Report}}

	// Round 1 review: a plain-markdown should-fix.
	fx.dw.script(t, 1,
		synthTurnStack(t, "rev:1", "review it", nil, ""),
		synthTurnStack(t, "rev:1", "review it", nil, "One should-fix: the plan's second step is missing from web/bridge/x.go line 4."),
		nil)
	review1 := FactoryEffect{ID: "review-1", Kind: "review", Round: 1, ApprovalRevision: 1, Worker: &reviewer, ExpectedBase: base, ExpectedHead: head}
	review1Out, err := fx.workers.Execute(context.Background(), fx.dw.item, review1)
	if err != nil {
		t.Fatalf("the plain-markdown review was refused: %v", err)
	}
	if review1Out.Report == nil || review1Out.Report.Outcome != "complete" || len(review1Out.Report.Findings) != 1 {
		t.Fatalf("the review's report = %+v", review1Out.Report)
	}
	if got := review1Out.Report.Findings[0]; got.Severity != "should-fix" || got.Title != "the plan's second step is missing" {
		t.Fatalf("the finding was dropped or downgraded: %+v", got)
	}
	if review1Out.Report.BaseSHA != base || review1Out.Report.HeadSHA != head {
		t.Fatalf("the review range was not stamped: %+v", review1Out.Report)
	}
	requirePlainPrompt(t, 1)
	fx.dw.item.Rounds[0].Review = review1Out.Report

	// Round 2: a plain-markdown repair answering that finding.
	fx.dw.script(t, 0,
		synthTurnStack(t, "impl:1", "do the work", nil, "I implemented the approved scope and ran the tests; they pass."),
		synthTurnsStack(t,
			synthTurnStack(t, "impl:1", "do the work", nil, "I implemented the approved scope and ran the tests; they pass."),
			synthTurnStack(t, "impl:2", "repair it", nil, "I added the plan's second step and re-ran the tests.")),
		nil)
	implement2 := FactoryEffect{ID: "impl-2", Kind: "implement", Round: 2, ApprovalRevision: 1, Worker: &implementer, ExpectedBase: base}
	repairOut, err := fx.workers.Execute(context.Background(), fx.dw.item, implement2)
	if err != nil {
		t.Fatalf("the plain-markdown repair was refused: %v", err)
	}
	if repairOut.Report == nil || repairOut.Report.Outcome != "complete" {
		t.Fatalf("the repair's report = %+v", repairOut.Report)
	}
	if prompt := requirePlainPrompt(t, 0); !strings.Contains(prompt, "the plan's second step is missing") {
		t.Fatalf("the repair was not told the earlier finding:\n%s", prompt)
	}
	fx.dw.item.Rounds = append(fx.dw.item.Rounds, FactoryRound{Number: 2, ApprovalRevision: 1, BaseSHA: base, HeadSHA: head, Implementation: repairOut.Report})

	// Round 2 review: a plain-markdown clean review.
	fx.dw.script(t, 1,
		synthTurnStack(t, "rev:1", "review it", nil, "One should-fix: the plan's second step is missing from web/bridge/x.go line 4."),
		synthTurnsStack(t,
			synthTurnStack(t, "rev:1", "review it", nil, "One should-fix: the plan's second step is missing from web/bridge/x.go line 4."),
			synthTurnStack(t, "rev:2", "review the repair", nil, "The repair answers the earlier finding. No findings.")),
		nil)
	review2 := FactoryEffect{ID: "review-2", Kind: "review", Round: 2, ApprovalRevision: 1, Worker: &reviewer, ExpectedBase: base, ExpectedHead: head}
	review2Out, err := fx.workers.Execute(context.Background(), fx.dw.item, review2)
	if err != nil {
		t.Fatalf("the plain-markdown clean review was refused: %v", err)
	}
	if review2Out.Report == nil || review2Out.Report.Outcome != "complete" {
		t.Fatalf("the clean review's report = %+v", review2Out.Report)
	}
	if len(review2Out.Report.Findings) != 0 {
		t.Fatalf("a clean review carried findings: %+v", review2Out.Report.Findings)
	}
	requirePlainPrompt(t, 1)

	// Every turn went through synthesis, in role order, so no worker's prose was
	// read as a JSON report anywhere in the lifecycle.
	if implementCalls != 2 || reviewCalls != 2 {
		t.Fatalf("synthesis calls implementer=%d reviewer=%d, want 2 each", implementCalls, reviewCalls)
	}
	if len(fx.requests) != 4 {
		t.Fatalf("the bridge sent %d synthesis requests, want one per turn", len(fx.requests))
	}
	for n, want := range []string{"implementer", "reviewer", "implementer", "reviewer"} {
		if got := fx.requests[n].Role; got != want {
			t.Fatalf("request %d role = %q, want %q", n, got, want)
		}
	}
}

// TestFactorySynthesizeNeverTrustsTheModelForIdentity pins decision D6: the
// range and the operation are the bridge's own facts, stamped over whatever the
// synthesizer answered, and the review is then checked against the checkout.
func TestFactorySynthesizeNeverTrustsTheModelForIdentity(t *testing.T) {
	// A synthesizer that answers a complete review must not be able to name the
	// range: the bridge stamps the effect's own base and head over whatever the
	// answer carried, and the review is then checked against the checkout.
	fx := newSynthFixture(t, "s1")
	base, head, _ := delegatedRepo(t, fx.dw)
	fx.dw.asReviewer(t, 0)
	fx.dw.item.BaseSHA = base
	accessible := true
	fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{Outcome: "complete", Summary: "reviewed", InputsAccessible: &accessible}, nil
	}
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "review it", nil, ""),
		synthTurnStack(t, "turn:2", "review it", nil, "Reviewed the diff; nothing to report."),
		nil)
	effect := FactoryEffect{ID: "op1", Kind: "review", Round: 1, ApprovalRevision: 1, Worker: &fx.dw.workers[0], ExpectedBase: base, ExpectedHead: head}
	out, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
	if err != nil {
		t.Fatalf("the review was refused: %v", err)
	}
	if out.Report.BaseSHA != base || out.Report.HeadSHA != head {
		t.Fatalf("base/head = %q/%q, want the effect's %q/%q", out.Report.BaseSHA, out.Report.HeadSHA, base, head)
	}
	if out.Report.OperationID != "op1" {
		t.Fatalf("operationId = %q, want the effect's", out.Report.OperationID)
	}
}

// synthTurnStackWithNotice is synthTurnStack with the agent loop's mid-turn
// recovery notice added to the turn, as the loop writes it to the transcript
// when it salvages a stalled stream.
func synthTurnStackWithNotice(t *testing.T, turn, final, notice string) json.RawMessage {
	t.Helper()
	base := synthTurnStack(t, turn, "do the work", nil, final)
	var tree struct {
		Roots []string `json:"roots"`
		Nodes []any    `json:"nodes"`
	}
	if err := json.Unmarshal(base, &tree); err != nil {
		t.Fatal(err)
	}
	tree.Nodes = append(tree.Nodes, map[string]any{
		"id": turn + ":system:0", "kind": "message", "parent": turn,
		"message": map[string]any{"role": "system", "content": notice},
	})
	raw, err := json.Marshal(map[string]any{"roots": tree.Roots, "nodes": tree.Nodes})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// The synthesis request carries the worker turn's error, read from the turn
// evidence — the system recovery notice the loop wrote mid-turn — so an
// incomplete answer can name the transport cause even while Execute still holds
// the dispatched effect (its settlement fields are not written yet). The bridge
// refuses an incomplete answer that names no reason instead of substituting
// one, and the refusal names the worker's turn error too.
func TestFactorySynthRequestCarriesTurnError(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, _, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	fx.answer = func(req factorySynthRequest) (factorySynthResponse, error) {
		if req.TurnError == "" {
			t.Error("the synthesis request carries no worker turn error")
		}
		return factorySynthResponse{
			Outcome: "incomplete",
			Reason:  "the turn was cut off mid-edit",
		}, nil
	}
	stall := "no stream activity from deepseek/deepseek-v4.1-flash for 5m0s; reconnect budget of 2m0s exhausted"
	notice := "Recovered from a provider stream error mid-turn (" + stall + "); continuing with the response received so far."
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "do the work", nil, ""),
		synthTurnStackWithNotice(t, "turn:2", "I started editing files.", notice),
		nil)
	// The effect is the dispatched record: it carries no settlement error
	// while Execute runs, so the turn's error must come from the evidence.
	effect := FactoryEffect{ID: "op1", Kind: "implement", Worker: &fx.dw.workers[0], ExpectedBase: base}
	_, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
	if err == nil {
		t.Fatal("an incomplete turn was completed")
	}
	if !strings.Contains(err.Error(), "the worker's turn ended: "+stall) {
		t.Fatalf("err = %v, want the worker's turn error named beside the synthesizer's reason", err)
	}
	if req := fx.lastRequest(t); req.TurnError != stall {
		t.Fatalf("synthesis request turnError = %q, want %q", req.TurnError, stall)
	}
	// The empty-reason refusal names the worker's turn error too.
	_, err = factoryReportFromSynthesis(factorySynthResponse{Outcome: "incomplete"}, effect, "implementer", stall)
	if err == nil || !strings.Contains(err.Error(), "reason") || !strings.Contains(err.Error(), stall) {
		t.Fatalf("err = %v, want the missing reason refused with the worker's turn error", err)
	}
	// A turn that ended cleanly carries no turn error.
	clean := synthTurnStack(t, "turn:3", "do the work", nil, "I implemented the change and the tests pass.")
	turn := factoryTurnEvidence(synthTurnsStack(t, synthTurnStack(t, "turn:1", "do the work", nil, ""), clean), "final:turn:1")
	if turn.TurnError != "" {
		t.Fatalf("a clean turn's evidence named a turn error %q", turn.TurnError)
	}
	if got := factoryTurnErrorFor(turn, FactoryEffect{}); got != "" {
		t.Fatalf("factoryTurnErrorFor(clean) = %q, want none", got)
	}
	// A retry's dispatched effect still carries the previous attempt's stall
	// cause, written when it prepared the retry: a clean retry turn must not
	// inherit it as its own turn error.
	stale := FactoryEffect{ID: "op1", Kind: "implement", StallRetries: 1, StallCause: stall}
	if got := factoryTurnErrorFor(turn, stale); got != "" {
		t.Fatalf("factoryTurnErrorFor(clean retry on a stale effect) = %q, want none", got)
	}
	_, err = factoryReportFromSynthesis(factorySynthResponse{Outcome: "incomplete", Reason: "the retry was cut off"}, stale, "implementer", factoryTurnErrorFor(turn, stale))
	if err == nil || !strings.Contains(err.Error(), "the retry was cut off") || strings.Contains(err.Error(), stall) {
		t.Fatalf("err = %v, want the clean retry's incomplete refusal to carry no stale stall cause", err)
	}
	_, err = factoryReportFromSynthesis(factorySynthResponse{Outcome: "incomplete"}, stale, "implementer", factoryTurnErrorFor(turn, stale))
	if err == nil || !strings.Contains(err.Error(), "reason") || strings.Contains(err.Error(), stall) {
		t.Fatalf("err = %v, want the clean retry's empty-reason refusal to carry no stale stall cause", err)
	}
	// Without turn evidence — a crash-recovered report — the effect's settlement
	// error is still all there is to name.
	if got := factoryTurnErrorFor(factoryTurnOutput{}, stale); got != stall {
		t.Fatalf("factoryTurnErrorFor(no evidence) = %q, want the effect's settlement error", got)
	}
}

// synthStepNarrationStack is synthTurnStack in the shape a real turn projects
// its intermediate assistant text: step nodes carrying step.narration, never
// assistant message nodes. withFinal adds the turn's final node (an empty final
// message included).
func synthStepNarrationStack(t *testing.T, turn string, steps [][]string, final string, withFinal bool) json.RawMessage {
	t.Helper()
	nodes := []any{map[string]any{"id": turn, "kind": "turn"}}
	nodes = append(nodes, map[string]any{
		"id": turn + ":user", "kind": "message", "parent": turn,
		"message": map[string]any{"role": "user", "content": "do the work"},
	})
	for i, list := range steps {
		nodes = append(nodes, map[string]any{
			"id": fmt.Sprintf("%s:step:%d", turn, i), "kind": "step", "parent": turn,
			"step": map[string]any{"narration": list},
		})
	}
	if withFinal {
		nodes = append(nodes, map[string]any{
			"id": "final:" + turn, "kind": "final", "parent": turn,
			"message": map[string]any{"content": final},
		})
	}
	raw, err := json.Marshal(map[string]any{"roots": []string{turn}, "nodes": nodes})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestFactoryTurnEvidenceReadsStepNarration pins that a real turn's
// intermediate assistant text — projected as kind "step" with
// step.narration, never as kind "message" — reaches the synthesis request in
// chronological order, whether the final message is a short stub or empty.
func TestFactoryTurnEvidenceReadsStepNarration(t *testing.T) {
	before := synthTurnStack(t, "turn:1", "do the work", nil, "")
	t.Run("a short final message keeps the step narrations in order", func(t *testing.T) {
		after := synthTurnsStack(t, before,
			synthStepNarrationStack(t, "turn:2", [][]string{{"added the guard", "ran the tests"}}, "Done.", true))
		turn := factoryTurnEvidence(after, "final:turn:1")
		want := []string{"added the guard", "ran the tests"}
		if len(turn.Recent) != len(want) {
			t.Fatalf("RecentAssistantMessages = %+v, want %+v", turn.Recent, want)
		}
		for n := range want {
			if turn.Recent[n] != want[n] {
				t.Fatalf("RecentAssistantMessages = %+v, want chronological %+v", turn.Recent, want)
			}
		}
	})
	t.Run("an empty final message keeps the step narrations", func(t *testing.T) {
		after := synthTurnsStack(t, before,
			synthStepNarrationStack(t, "turn:2", [][]string{{"checked the file and made the edit"}}, "", true))
		turn := factoryTurnEvidence(after, "final:turn:1")
		if len(turn.Recent) != 1 || turn.Recent[0] != "checked the file and made the edit" {
			t.Fatalf("RecentAssistantMessages = %+v, want the step narration", turn.Recent)
		}
	})
	t.Run("step narrations and assistant messages interleave chronologically", func(t *testing.T) {
		raw, err := json.Marshal(map[string]any{
			"roots": []string{"turn:2"},
			"nodes": []any{
				map[string]any{"id": "turn:2", "kind": "turn"},
				map[string]any{
					"id": "turn:2:step:0", "kind": "step", "parent": "turn:2",
					"step": map[string]any{"narration": []string{"first"}},
				},
				map[string]any{
					"id": "turn:2:assistant:0", "kind": "message", "parent": "turn:2",
					"message": map[string]any{"role": "assistant", "content": "second"},
				},
				map[string]any{
					"id": "turn:2:step:1", "kind": "step", "parent": "turn:2",
					"step": map[string]any{"narration": []string{"third"}},
				},
				map[string]any{
					"id": "final:turn:2", "kind": "final", "parent": "turn:2",
					"message": map[string]any{"content": "Done."},
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		turn := factoryTurnEvidence(synthTurnsStack(t, before, raw), "final:turn:1")
		want := []string{"second", "third"}
		if len(turn.Recent) != len(want) {
			t.Fatalf("RecentAssistantMessages = %+v, want the newest two %+v", turn.Recent, want)
		}
		for n := range want {
			if turn.Recent[n] != want[n] {
				t.Fatalf("RecentAssistantMessages = %+v, want chronological %+v", turn.Recent, want)
			}
		}
	})
}

// TestFactorySynthRequestBoundsAnOversizedFinalMessage pins that an
// overlong final message is bounded with its head and tail kept and an
// explicit omission notice, so the JSON-RPC frame stays below the host's line
// limit and the turn's conclusion survives.
func TestFactorySynthRequestBoundsAnOversizedFinalMessage(t *testing.T) {
	w := &factoryWorkers{}
	head := strings.Repeat("h", 40_000)
	tail := strings.Repeat("t", 40_000)
	final := head + strings.Repeat("m", 10_000) + tail
	req := w.factorySynthRequest(context.Background(),
		FactoryItem{Title: "ship"},
		FactoryEffect{ID: "op1", Kind: "implement"},
		FactoryWorker{Role: "implementer"},
		factoryTurnOutput{FinalMessage: final, Recorded: true})
	if got := len([]rune(req.FinalMessage)); got > factorySynthFinalMaxRunes+200 {
		t.Fatalf("finalMessage is %d runes, want it bounded near %d", got, factorySynthFinalMaxRunes)
	}
	if !strings.HasPrefix(req.FinalMessage, strings.Repeat("h", 100)) {
		t.Fatal("the bounded finalMessage lost its head")
	}
	if !strings.HasSuffix(req.FinalMessage, strings.Repeat("t", 100)) {
		t.Fatal("the bounded finalMessage lost its tail")
	}
	if !strings.Contains(req.FinalMessage, "omitted here") {
		t.Fatal("the bounded finalMessage carries no omission notice")
	}
}

// TestFactoryReportFromSynthesisNormalizesFindingAnswers pins that padded
// finding ids pass completeness, and that conflicting duplicate answers are
// rejected rather than guessed.
func TestFactoryReportFromSynthesisNormalizesFindingAnswers(t *testing.T) {
	ok := true
	effect := FactoryEffect{ID: "review-1", Kind: "review", ExpectedBase: "base", ExpectedHead: "head"}
	report, err := factoryReportFromSynthesis(factorySynthResponse{
		Outcome:          "complete",
		Summary:          "Fixed.",
		InputsAccessible: &ok,
		FindingAnswers:   []FindingAnswer{{ID: " 1/0 ", Fixed: true}},
	}, effect, "reviewer", "", "1/0")
	if err != nil {
		t.Fatalf("a padded finding id was refused: %v", err)
	}
	if len(report.FindingAnswers) != 1 || report.FindingAnswers[0].ID != "1/0" || !report.FindingAnswers[0].Fixed {
		t.Fatalf("findingAnswers = %+v, want the trimmed answer", report.FindingAnswers)
	}

	_, err = factoryReportFromSynthesis(factorySynthResponse{
		Outcome:          "complete",
		Summary:          "Fixed.",
		InputsAccessible: &ok,
		FindingAnswers: []FindingAnswer{
			{ID: "1/0", Fixed: true},
			{ID: " 1/0 ", Fixed: false},
		},
	}, effect, "reviewer", "", "1/0")
	if err == nil || !strings.Contains(err.Error(), "conflicting") {
		t.Fatalf("err = %v, want conflicting duplicate answers rejected", err)
	}
}

// TestFactoryReportKeepsAnUnansweredFinding pins D2 at the bridge: the
// synthesized verdict "unanswered" reaches the report's findingAnswers with
// fixed false, so silence is never turned into "not fixed".
func TestFactoryReportKeepsAnUnansweredFinding(t *testing.T) {
	ok := true
	effect := FactoryEffect{ID: "review-1", Kind: "review", ExpectedBase: "base", ExpectedHead: "head"}
	report, err := factoryReportFromSynthesis(factorySynthResponse{
		Outcome:          "complete",
		Summary:          "Reviewed.",
		InputsAccessible: &ok,
		FindingAnswers:   []FindingAnswer{{ID: "1/0", Fixed: false, Verdict: factoryVerdictUnanswered}},
	}, effect, "reviewer", "", "1/0")
	if err != nil {
		t.Fatalf("an unanswered finding was refused: %v", err)
	}
	if len(report.FindingAnswers) != 1 {
		t.Fatalf("findingAnswers = %+v, want one", report.FindingAnswers)
	}
	if got := report.FindingAnswers[0]; got.ID != "1/0" || got.Fixed || got.Verdict != factoryVerdictUnanswered {
		t.Fatalf("unanswered answer = %+v, want id 1/0, fixed false, verdict unanswered", got)
	}
	if _, err := factoryReportFromSynthesis(factorySynthResponse{
		Outcome:          "complete",
		Summary:          "Reviewed.",
		InputsAccessible: &ok,
		FindingAnswers:   []FindingAnswer{{ID: "1/0", Fixed: true, Verdict: factoryVerdictUnanswered}},
	}, effect, "reviewer", "", "1/0"); err == nil || !strings.Contains(err.Error(), "fixed and unanswered") {
		t.Fatalf("err = %v, want a fixed-and-unanswered answer refused", err)
	}
}

// TestResolveTurnReportPreservesCancellationAndUncertainty pins that a
// cancelled turn context is never misclassified as an invalid result, and that
// a transport or timeout failure of the control call is uncertain rather than
// permanently failing a completed worker turn.
func TestResolveTurnReportPreservesCancellationAndUncertainty(t *testing.T) {
	newTurn := func(t *testing.T) (*synthFixture, json.RawMessage) {
		t.Helper()
		fx := newSynthFixture(t, "s1")
		base, _, _ := delegatedRepo(t, fx.dw)
		fx.dw.item.BaseSHA = base
		stack := synthTurnsStack(t,
			synthTurnStack(t, "turn:1", "do the work", nil, ""),
			synthTurnStack(t, "turn:2", "do the work", nil, "Implemented the change."))
		return fx, stack
	}

	t.Run("a cancelled context is returned as context.Canceled", func(t *testing.T) {
		fx, stack := newTurn(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := fx.workers.resolveTurnReport(ctx, fx.dw.item, FactoryEffect{ID: "op1", Kind: "implement"}, fx.dw.workers[0], stack, "final:turn:1")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if errors.Is(err, ErrFactoryInvalidResult) {
			t.Fatal("a cancelled turn was misclassified as an invalid result")
		}
	})

	t.Run("a transport failure is uncertain, not an invalid result", func(t *testing.T) {
		fx, stack := newTurn(t)
		transport := errors.New("control call: connection reset by peer")
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			return factorySynthResponse{}, transport
		}
		_, err := fx.workers.resolveTurnReport(context.Background(), fx.dw.item, FactoryEffect{ID: "op1", Kind: "implement"}, fx.dw.workers[0], stack, "final:turn:1")
		if !errors.Is(err, ErrFactoryUncertain) {
			t.Fatalf("err = %v, want ErrFactoryUncertain", err)
		}
		if errors.Is(err, ErrFactoryInvalidResult) {
			t.Fatal("a transport failure was misclassified as an invalid result")
		}
		if !errors.Is(err, transport) {
			t.Fatalf("err = %v, want the transport error chain preserved", err)
		}
	})

	t.Run("a timeout is uncertain, not an invalid result", func(t *testing.T) {
		fx, stack := newTurn(t)
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			return factorySynthResponse{}, context.DeadlineExceeded
		}
		_, err := fx.workers.resolveTurnReport(context.Background(), fx.dw.item, FactoryEffect{ID: "op1", Kind: "implement"}, fx.dw.workers[0], stack, "final:turn:1")
		if !errors.Is(err, ErrFactoryUncertain) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want an uncertain timeout with its cause preserved", err)
		}
		if errors.Is(err, ErrFactoryInvalidResult) {
			t.Fatal("a timeout was misclassified as an invalid result")
		}
	})

	t.Run("a semantic report failure stays an invalid result", func(t *testing.T) {
		fx, stack := newTurn(t)
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			return factorySynthResponse{Outcome: "incomplete", Reason: "cut off"}, nil
		}
		_, err := fx.workers.resolveTurnReport(context.Background(), fx.dw.item, FactoryEffect{ID: "op1", Kind: "implement"}, fx.dw.workers[0], stack, "final:turn:1")
		if !errors.Is(err, ErrFactoryInvalidResult) {
			t.Fatalf("err = %v, want ErrFactoryInvalidResult", err)
		}
		if errors.Is(err, ErrFactoryUncertain) {
			t.Fatal("a semantic report failure was misclassified as uncertain")
		}
	})
}

// TestFactoryResolveOCRDispositionsSanitizesRunID pins that a model-written
// run id is clipped to the OCR bound and made single-line before it is stored
// on a disposition.
func TestFactoryResolveOCRDispositionsSanitizesRunID(t *testing.T) {
	ocr := &factorySynthOCRContext{RunID: "run-1", EvidenceIDs: []string{"f1", "f2"}}
	long := strings.Repeat("r", 300)
	dispositions := []FactoryOCRDisposition{
		{RunID: "run-1\n" + long, EvidenceID: "f1", Status: "dismissed", Reason: "not a defect"},
		{RunID: "run\x01id", EvidenceID: "f2", Status: "dismissed", Reason: "not a defect"},
	}
	out := factoryResolveOCRDispositions(dispositions, ocr, nil, nil)
	if len(out) != 2 {
		t.Fatalf("dispositions = %+v, want both supplied ids", out)
	}
	byID := map[string]FactoryOCRDisposition{}
	for _, d := range out {
		byID[d.EvidenceID] = d
	}
	for _, id := range []string{"f1", "f2"} {
		runID := byID[id].RunID
		if len(runID) > factoryOCRMaxRunIDBytes {
			t.Fatalf("%s runId is %d bytes, want at most %d", id, len(runID), factoryOCRMaxRunIDBytes)
		}
		if strings.ContainsAny(runID, "\n\t\r") || strings.ContainsRune(runID, 0x01) {
			t.Fatalf("%s runId = %q, want it sanitized to one line", id, runID)
		}
	}
}

// TestResolveTurnReportRetriesTransientSynthesis pins Task 3: a finished
// turn's report is asked for again after a transient synthesis failure on the
// same evidence, and one last time on the item's reviewer route when that
// route names a different model. The work is already done — only the read of
// its report was lost — so another route's model, never another turn, is the
// answer.
func TestResolveTurnReportRetriesTransientSynthesis(t *testing.T) {
	newTurn := func(t *testing.T, implementer, reviewer string) (*synthFixture, json.RawMessage) {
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
	resolve := func(t *testing.T, fx *synthFixture, stack json.RawMessage) (factoryResolvedReport, error) {
		t.Helper()
		return fx.workers.resolveTurnReport(context.Background(), fx.dw.item, FactoryEffect{ID: "op1", Kind: "implement"}, fx.dw.workers[0], stack, "final:turn:1")
	}
	transport := errors.New("control call: connection reset by peer")
	routeModel := func(t *testing.T, req factorySynthRequest) string {
		t.Helper()
		var routing factoryRouteRead
		if len(req.Routing) > 0 {
			if err := json.Unmarshal(req.Routing, &routing); err != nil {
				t.Fatalf("routing is not an object: %v", err)
			}
		}
		return routing.Model
	}

	t.Run("a transport failure then success returns the report", func(t *testing.T) {
		fx, stack := newTurn(t, "test/implementer", "")
		calls := 0
		fx.answer = func(req factorySynthRequest) (factorySynthResponse, error) {
			calls++
			if calls == 1 {
				return factorySynthResponse{}, transport
			}
			return factorySynthResponse{
				Outcome: "complete", Summary: "implemented", Model: routeModel(t, req),
				Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach"},
			}, nil
		}
		resolved, err := resolve(t, fx, stack)
		if err != nil {
			t.Fatalf("resolveTurnReport: %v", err)
		}
		if resolved.Report.Outcome != "complete" || !resolved.Synthesized {
			t.Fatalf("the report was not the synthesized one: %+v", resolved)
		}
		if calls != 2 {
			t.Fatalf("calls = %d, want the turn asked twice on the same route", calls)
		}
		if resolved.Route != "test/implementer" {
			t.Fatalf("route = %q, want the implementer route that answered", resolved.Route)
		}
		for _, req := range fx.requests {
			if got := routeModel(t, req); got != "test/implementer" {
				t.Fatalf("retry routing = %q, want the same turn evidence on the same route", got)
			}
		}
	})

	t.Run("one failing route then the reviewer route answers", func(t *testing.T) {
		fx, stack := newTurn(t, "test/implementer", "test/reviewer")
		fx.answer = func(req factorySynthRequest) (factorySynthResponse, error) {
			if routeModel(t, req) != "test/reviewer" {
				return factorySynthResponse{}, transport
			}
			return factorySynthResponse{
				Outcome: "complete", Summary: "implemented", Model: routeModel(t, req),
				Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach"},
			}, nil
		}
		resolved, err := resolve(t, fx, stack)
		if err != nil {
			t.Fatalf("resolveTurnReport: %v", err)
		}
		if resolved.Report.Outcome != "complete" {
			t.Fatalf("the report was not accepted: %+v", resolved)
		}
		if resolved.Route != "test/reviewer" {
			t.Fatalf("route = %q, want the reviewer route recorded as what answered", resolved.Route)
		}
		if len(fx.requests) != factoryResolveReportRetries+2 {
			t.Fatalf("requests = %d, want %d on the implementer route and one on the reviewer route", len(fx.requests), factoryResolveReportRetries+1)
		}
		if got := routeModel(t, fx.lastRequest(t)); got != "test/reviewer" {
			t.Fatalf("last routing = %q, want the reviewer route", got)
		}
		if role := fx.routing(t, fx.lastRequest(t))["role"]; role != "reviewer" {
			t.Fatalf("last routing role = %v, want the route's own role named", role)
		}
	})

	t.Run("the same model on both routes is asked three times", func(t *testing.T) {
		fx, stack := newTurn(t, "test/same", "test/same")
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			return factorySynthResponse{}, transport
		}
		_, err := resolve(t, fx, stack)
		if !errors.Is(err, ErrFactoryUncertain) {
			t.Fatalf("err = %v, want ErrFactoryUncertain", err)
		}
		if len(fx.requests) != factoryResolveReportRetries+1 {
			t.Fatalf("requests = %d, want %d: the same model on both routes is no second route", len(fx.requests), factoryResolveReportRetries+1)
		}
	})

	t.Run("a semantic rejection is not retried", func(t *testing.T) {
		fx, stack := newTurn(t, "test/implementer", "test/reviewer")
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			return factorySynthResponse{Outcome: "incomplete", Reason: "cut off"}, nil
		}
		_, err := resolve(t, fx, stack)
		if !errors.Is(err, ErrFactoryInvalidResult) {
			t.Fatalf("err = %v, want ErrFactoryInvalidResult", err)
		}
		if len(fx.requests) != 1 {
			t.Fatalf("requests = %d, want a semantic rejection asked once", len(fx.requests))
		}
	})

	t.Run("a cancelled wait stops the retry at once", func(t *testing.T) {
		fx, stack := newTurn(t, "test/implementer", "test/reviewer")
		fx.workers.reportBackoff = func(int) time.Duration { return 30 * time.Second }
		ctx, cancel := context.WithCancel(context.Background())
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			cancel()
			return factorySynthResponse{}, transport
		}
		started := time.Now()
		_, err := fx.workers.resolveTurnReport(ctx, fx.dw.item, FactoryEffect{ID: "op1", Kind: "implement"}, fx.dw.workers[0], stack, "final:turn:1")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if len(fx.requests) != 1 {
			t.Fatalf("requests = %d, want the cancelled turn asked once", len(fx.requests))
		}
		if waited := time.Since(started); waited > 5*time.Second {
			t.Fatalf("resolveTurnReport waited %s, want the backoff ended by the cancelled context", waited)
		}
	})
}

func TestFactorySynthRequestCarriesPlanSteps(t *testing.T) {
	w := &factoryWorkers{}
	item := FactoryItem{
		Title: "ship",
		Approvals: []FactoryApproval{{
			Revision: 1,
			Plan:     "**Goal.** Do it.\n\n## Task 1: One\n\n## Task 2: Two\n",
		}},
	}
	req := w.factorySynthRequest(context.Background(), item, FactoryEffect{ID: "op1", Kind: "implement", ApprovalRevision: 1}, FactoryWorker{Role: "implementer"}, factoryTurnOutput{})
	if len(req.PlanSteps) != 2 || req.PlanSteps[0].Number != 1 || req.PlanSteps[1].Title != "Two" {
		t.Fatalf("planSteps = %+v", req.PlanSteps)
	}
}

func TestFactorySynthRequestPlanStepsFollowTheEffectRevision(t *testing.T) {
	w := &factoryWorkers{}
	item := FactoryItem{
		Title: "ship",
		Approvals: []FactoryApproval{
			{Revision: 1, Plan: "**Goal.** Do it.\n\n## Task 1: One\n\n## Task 2: Two\n"},
			{Revision: 2, Plan: "**Goal.** Do it.\n\n## Task 1: One\n\n## Task 2: Two\n\n## Task 3: Three\n"},
		},
	}
	req := w.factorySynthRequest(context.Background(), item, FactoryEffect{ID: "op1", Kind: "implement", ApprovalRevision: 1}, FactoryWorker{Role: "implementer"}, factoryTurnOutput{})
	if len(req.PlanSteps) != 2 || req.PlanSteps[1].Number != 2 {
		t.Fatalf("planSteps = %+v, want the two steps of revision 1", req.PlanSteps)
	}
}

func TestFactoryReportFromAnOlderHostHasNoSteps(t *testing.T) {
	report, err := factoryReportFromSynthesis(factorySynthResponse{
		Outcome: "complete", Summary: "did it",
		Narration: &factorySynthNarration{Issue: "i", Approach: "a"},
	}, FactoryEffect{ID: "op1", Kind: "implement"}, "implementer", "")
	if err != nil {
		t.Fatal(err)
	}
	if report.PlainSummary != "" || len(report.Steps) != 0 {
		t.Fatalf("older host report = %+v", report)
	}
}

func TestFactoryReportPlanMatchFromDifferences(t *testing.T) {
	report, err := factoryReportFromSynthesis(factorySynthResponse{
		Outcome: "complete", Summary: "did it",
		Narration:       &factorySynthNarration{Issue: "i", Approach: "a"},
		PlanDifferences: []string{"  skipped the last step ", "", "  "},
	}, FactoryEffect{ID: "op1", Kind: "implement"}, "implementer", "")
	if err != nil {
		t.Fatal(err)
	}
	if report.PlanMatch == nil {
		t.Fatal("PlanMatch = nil, want the reported differences")
	}
	if len(report.PlanMatch.Differences) != 1 || report.PlanMatch.Differences[0] != "skipped the last step" {
		t.Fatalf("differences = %#v, want the trimmed entry", report.PlanMatch.Differences)
	}
}

func TestFactoryReportPlanMatchNilWhenNotSaid(t *testing.T) {
	report, err := factoryReportFromSynthesis(factorySynthResponse{
		Outcome: "complete", Summary: "did it",
		Narration: &factorySynthNarration{Issue: "i", Approach: "a"},
	}, FactoryEffect{ID: "op1", Kind: "implement"}, "implementer", "")
	if err != nil {
		t.Fatal(err)
	}
	if report.PlanMatch != nil {
		t.Fatalf("PlanMatch = %+v, want nil when the report did not say", report.PlanMatch)
	}
}

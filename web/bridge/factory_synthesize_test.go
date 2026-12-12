package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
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
			Findings: []factorySynthFinding{{Severity: "should-fix", Title: "tidy up", Path: "app.go"}},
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
	if len(req.ReviewContext.EarlierFindings) != 1 || req.ReviewContext.EarlierFindings[0] != "round 1 [should-fix] tidy up (app.go)" {
		t.Fatalf("earlier findings = %v, want the earlier round's own line", req.ReviewContext.EarlierFindings)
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

// TestFactorySynthesizeLegacyReportStillParses proves the fallback costs nothing
// when the control agent is older only in the sense that it has no synthesizer:
// a turn that wrote a JSON report is read exactly as it was before.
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

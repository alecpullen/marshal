package bridge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// retryReasonItem is loopItem() after a person's retry: the item stopped on a
// decision, the retry refused as retryableStop would be, and the reason the
// person gave journalled on the grant beside the initial approval.
func retryReasonItem(t *testing.T, reason string) FactoryItem {
	t.Helper()
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	i := retryableStop("worker_failed", "the worker failed twice")
	if err := factoryApplyCommand(&i, FactoryCommand{RequestID: "retry-1", Kind: "retry", DecisionID: "decision-item-1", Reason: reason}, now); err != nil {
		t.Fatalf("applying the retry: %v", err)
	}
	return i
}

// retryReasonStep is the implement effect a retry that carries a reason
// continues into: the first one dispatched after it. It carries the round the
// stop interrupted, which is the round a retry re-sends.
func retryReasonStep(i FactoryItem) FactoryEffect {
	return FactoryEffect{ID: "implement-2", Kind: "implement", WorkerRole: "implementer", Round: 1, CreatedAt: i.Grants[len(i.Grants)-1].At.Add(time.Minute)}
}

// TestRetryReasonReachesTheStepItContinuesInto pins the second half of this
// plan: the reason a person gave for a retry is journalled on the grant and, as
// a person's answer to a question is, reaches the step the retry continues into
// — under a heading that says it is the person's instruction for this step, not
// a stray note (design D4, self-resolving stops 6).
func TestRetryReasonReachesTheStepItContinuesInto(t *testing.T) {
	reason := "The daemon restarted mid-turn and the worker is gone. Recover the same checkout."
	i := retryReasonItem(t, reason)
	effect := retryReasonStep(i)
	if got := i.Grants[len(i.Grants)-1].Reason; got != reason {
		t.Fatalf("the retry's grant carries %q, want the person's reason", got)
	}
	section := factoryRetryReasonSection(i, effect)
	if !strings.Contains(section, reason) {
		t.Fatalf("the step the retry continues into is not shown the reason: %q", section)
	}
	if !strings.Contains(section, "person") || !strings.Contains(section, "instruction") {
		t.Fatalf("the reason is not headed as the person's instruction: %q", section)
	}

	// The whole prompt carries it, and it is the per-item text at the end: the
	// fixed rules the prompt already carried are untouched above it.
	i.Effects = append(i.Effects, effect)
	prompt, err := BuildFactoryPrompt(i, effect)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, reason) {
		t.Fatalf("the prompt does not carry the reason:\n%s", prompt)
	}
	if !strings.Contains(prompt, factoryImplementerStopsPrompt) {
		t.Fatalf("the reason displaced the prompt's fixed rules:\n%s", prompt)
	}
}

// TestRetryReasonIsShownAgainToASecondDispatch pins that a re-dispatched step
// is the same step: a retry of the retry sends the same effect again, and it
// reads the same reason. It is the journal, not a once-only mark, that decides.
func TestRetryReasonIsShownAgainToASecondDispatch(t *testing.T) {
	i := retryReasonItem(t, "Retry with the checkout the factory recovered.")
	effect := retryReasonStep(i)
	i.Effects = append(i.Effects, effect)

	first := factoryRetryReasonSection(i, effect)
	if first == "" {
		t.Fatal("the first dispatch was not shown the reason")
	}
	// A second dispatch of the same effect: the journal is unchanged, so the
	// section is built again from the same grant.
	if second := factoryRetryReasonSection(i, effect); second != first {
		t.Fatalf("the second dispatch reads %q, want %q", second, first)
	}
}

// TestRetryReasonIsNotShownToALaterRound pins the other bound: the reason
// belongs to the step the retry continued into. A later round is a different
// piece of work and is not shown the person's words again.
func TestRetryReasonIsNotShownToALaterRound(t *testing.T) {
	i := retryReasonItem(t, "Retry with the checkout the factory recovered.")
	first := retryReasonStep(i)
	later := FactoryEffect{ID: "implement-3", Kind: "implement", WorkerRole: "implementer", Round: 3, CreatedAt: first.CreatedAt.Add(time.Hour)}
	i.Effects = append(i.Effects, first, later)

	if got := factoryRetryReasonSection(i, first); got == "" {
		t.Fatal("the step the retry continued into is not shown the reason")
	}
	if got := factoryRetryReasonSection(i, later); got != "" {
		t.Fatalf("a later round was shown the retry's reason: %q", got)
	}
}

// TestRepairRequestReasonIsNotHeadedAsARetry pins the wording of the heading
// against the grant's provenance. RequestRepair journals a grant with the
// person's reason too, when the round allowance is spent, and that reason
// reaches the step it unblocks the same way; telling that step "the person
// retried this" would name a command the person did not send.
func TestRepairRequestReasonIsNotHeadedAsARetry(t *testing.T) {
	reason := "The last round broke the build on main; carry on from its commits."
	i := retryReasonItem(t, reason)
	at := i.Grants[len(i.Grants)-1].At.Add(time.Minute)
	i.Grants = append(i.Grants, FactoryGrant{ID: "request-repair-1", Reason: reason, AdditionalRounds: 1, At: at})
	i.History = append(i.History, FactoryEvent{At: at, Kind: "requested_repair", Message: reason})
	effect := FactoryEffect{ID: "implement-3", Kind: "implement", WorkerRole: "implementer", Round: 2, CreatedAt: at.Add(time.Minute)}

	section := factoryRetryReasonSection(i, effect)
	if !strings.Contains(section, reason) {
		t.Fatalf("the step the repair request continues into is not shown the reason: %q", section)
	}
	if strings.Contains(section, "retried") {
		t.Fatalf("a repair request's reason is headed as a retry: %q", section)
	}
	if !strings.Contains(section, "instruction") {
		t.Fatalf("the reason is not headed as the person's instruction: %q", section)
	}

	// The retry path keeps its own wording: the newest grant is the repair
	// request's, and dropping it leaves the retry's.
	only := retryReasonItem(t, reason)
	effect = retryReasonStep(only)
	if got := factoryRetryReasonSection(only, effect); !strings.Contains(got, "retried") {
		t.Fatalf("a retry's reason is not headed as a retry: %q", got)
	}
}

// TestRequestRepairStampsItsGrantAndEventAtOneInstant drives the repair request
// through the controller's own path with a clock that advances on every reading,
// as the wall clock does between two calls. RequestRepair journals the grant
// and its "requested_repair" event; factoryGrantIsRepairRequest tells them
// apart from a retry by that event sharing the grant's instant and reason, so
// the two stamps have to be one reading, not two.
func TestRequestRepairStampsItsGrantAndEventAtOneInstant(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// The allowance is spent: one round allowed, one round run. RequestRepair
	// buys the round and journals a grant that carries the person's reason.
	req := factoryReq()
	req.RequestID, req.Config.TargetBranch = "repair", "main"
	created, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatalf("create the item: %v", err)
	}
	spent, err := s.Update(created.ID, "repair-spent", created.Version, json.RawMessage(`{"spent":true}`), func(dst *FactoryItem) error {
		a := FactoryApproval{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}
		w := FactoryWorker{AgentID: "implementer", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn"}
		dst.Approvals = []FactoryApproval{a}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 1}}
		dst.State = "needs_input"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-1", BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{
			{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "spawn", Confirmed: true, Worker: &w}},
			{ID: "seed", Kind: "seed", Status: "completed", WorkerRole: "implementer"},
			{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &w,
				Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true, Error: "factory: report refused"}},
		}
		dst.Decision = &FactoryDecision{ID: "decision-1", Kind: "exhausted", Reason: "allowance spent"}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatalf("shaping the spent item: %v", err)
	}
	tick := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { tick = tick.Add(time.Second); return tick }
	c := NewFactoryController(s, nil, clock)

	reason := "The last round broke the build on main; carry on from its commits."
	saved, granted, err := c.RequestRepair(spent.ID, "request-repair-1", reason)
	if err != nil {
		t.Fatalf("RequestRepair: %v", err)
	}
	if !granted {
		t.Fatal("RequestRepair did not grant the spent round")
	}
	grant, ok := factoryLatestPersonGrant(saved)
	if !ok || grant.ID != "request-repair-1" || grant.Reason != reason {
		t.Fatalf("the repair's grant = %+v, want the person's reason", grant)
	}
	if !factoryGrantIsRepairRequest(saved, grant) {
		t.Fatalf("the repair request's grant reads as a retry: grant %+v, history %+v", grant, saved.History)
	}
	effect := FactoryEffect{ID: "implement-2", Kind: "implement", WorkerRole: "implementer", Round: 2, CreatedAt: grant.At.Add(time.Minute)}
	if section := factoryRetryReasonSection(saved, effect); !strings.Contains(section, "asked for this repair") {
		t.Fatalf("the repair request's reason is headed as a retry: %q", section)
	}
}

// TestMarshalsRetryReasonIsANote pins design D1: a retry reason a built-in
// Marshal session wrote is shown to the worker as that agent's note, never as
// the person's instruction.
func TestMarshalsRetryReasonIsANote(t *testing.T) {
	reason := "PR #917 finished review and is clean; the stop is only that its checks could not be confirmed."
	i := retryReasonItem(t, reason)
	id := marshalScopedRequestID("instance-1", "project-1", "session-1", "worker-1", "retry-1")
	i.Grants[len(i.Grants)-1].ID = id
	effect := retryReasonStep(i)

	section := factoryRetryReasonSection(i, effect)
	if !strings.Contains(section, reason) {
		t.Fatalf("the step is not shown Marshal's reason: %q", section)
	}
	if strings.Contains(section, "their instruction") {
		t.Fatalf("Marshal's note is headed as the person's instruction: %q", section)
	}
	if strings.Contains(section, "Follow it") {
		t.Fatalf("Marshal's note is given the weight of a person's order: %q", section)
	}
	if !strings.Contains(section, "Marshal, the factory's own agent") {
		t.Fatalf("Marshal's reason is not shown as that agent's note: %q", section)
	}
}

// TestMarshalsNoteKeepsTheFindings pins design D2: the note says what outranks
// it, and a repair round after such a retry still lists the review's finding.
func TestMarshalsNoteKeepsTheFindings(t *testing.T) {
	reason := "PR #917 finished review and is clean; the stop is only that its checks could not be confirmed."
	i := loopItem()
	at := time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)
	i.Grants = append(i.Grants, FactoryGrant{
		ID:     marshalScopedRequestID("instance-1", "project-1", "session-1", "worker-1", "retry-1"),
		Reason: reason,
		At:     at,
	})
	i.Rounds = []FactoryRound{{
		Number:  1,
		HeadSHA: "head",
		Review: &FactoryReport{
			Outcome:  "complete",
			Findings: []ReviewFinding{{Title: "broken API", Severity: "should-fix", Path: "web/bridge/a.go", Line: 4, Body: "the API is broken"}},
		},
	}}
	effect := FactoryEffect{ID: "implement-2", Kind: "implement", WorkerRole: "implementer", Round: 2, CreatedAt: at.Add(time.Minute)}
	prompt, err := BuildFactoryPrompt(i, effect)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Marshal, the factory's own agent") {
		t.Fatalf("the repair prompt does not carry Marshal's note:\n%s", prompt)
	}
	if !strings.Contains(prompt, "broken API") {
		t.Fatalf("Marshal's note displaced the review's should-fix finding:\n%s", prompt)
	}
}

// TestAPersonsRetryAfterMarshalsIsAnInstruction pins design D3: a person's own
// retry reason keeps its heading and weight even when Marshal retried before it.
func TestAPersonsRetryAfterMarshalsIsAnInstruction(t *testing.T) {
	i := retryReasonItem(t, "Marshal's own reason.")
	at := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	i.Grants = []FactoryGrant{
		i.Grants[0],
		{ID: marshalScopedRequestID("instance-1", "project-1", "session-1", "worker-1", "retry-1"), Reason: "Marshal's own reason.", At: at},
		{ID: "person-retry-1", Reason: "Please fix the failing check instead of retrying it.", At: at.Add(time.Minute)},
	}
	effect := FactoryEffect{ID: "implement-2", Kind: "implement", WorkerRole: "implementer", Round: 1, CreatedAt: at.Add(2 * time.Minute)}

	section := factoryRetryReasonSection(i, effect)
	if !strings.Contains(section, "The person retried this step, and their instruction for this step is:") {
		t.Fatalf("the person's retry is not headed as their instruction: %q", section)
	}
	if !strings.Contains(section, "Please fix the failing check instead of retrying it.") {
		t.Fatalf("the person's instruction is not shown: %q", section)
	}
	if strings.Contains(section, "Marshal's own reason.") {
		t.Fatalf("Marshal's older note is shown instead of the person's instruction: %q", section)
	}
}

// TestPromptIsUnchangedWithoutARetryReason pins the cache-stable side of it: an
// item with no retry reason produces byte for byte the prompt it always did,
// and the step before the retry is never shown a reason.
func TestPromptIsUnchangedWithoutARetryReason(t *testing.T) {
	reason := "The daemon restarted mid-turn and the worker is gone."
	plain := retryableStop("worker_failed", "the worker failed twice")
	retried := retryReasonItem(t, reason)

	// The step the retry answered: journalled before the retry, so the reason is
	// not its own.
	before := FactoryEffect{ID: "item-1", Kind: "implement", WorkerRole: "implementer", Round: 1, CreatedAt: plain.Grants[0].At}
	if got := factoryRetryReasonSection(retried, before); got != "" {
		t.Fatalf("the step the retry answered was shown the reason: %q", got)
	}
	with, err := BuildFactoryPrompt(retried, before)
	if err != nil {
		t.Fatal(err)
	}
	without, err := BuildFactoryPrompt(plain, before)
	if err != nil {
		t.Fatal(err)
	}
	if with != without {
		t.Fatalf("a prompt with no retry reason changed:\n--- before\n%s\n--- after\n%s", without, with)
	}
	if strings.Contains(with, reason) {
		t.Fatalf("the prompt carries a reason it was not given:\n%s", with)
	}
	// An item whose only grant is the initial approval has no retry reason at
	// all.
	if got := factoryRetryReasonSection(plain, retryReasonStep(plain)); got != "" {
		t.Fatalf("an item with no retry was shown a reason: %q", got)
	}
}

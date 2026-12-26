package bridge

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestFactoryRepeatReviewUnfixedEarlierFinding is the repeat review that
// returns no direct findings and answers an earlier finding fixed false: it still
// sends the item back, names the review cause, renders the unfixed earlier
// finding to the implementer, carries its id to the next review and counts
// toward the convergence stop.
func TestFactoryRepeatReviewUnfixedEarlierFinding(t *testing.T) {
	now := time.Now().UTC()
	earlier := []ReviewFinding{{Severity: "should-fix", Path: "web/repair.go", Line: 4, Title: "earlier defect", Body: "still broken"}}
	i := completeFactoryReviewWithAnswers(t, repairReviewItem(earlier), nil, []FindingAnswer{{ID: "1/0", Fixed: false}})

	if factoryRoundReviewClears(i, i.Rounds[1]) {
		t.Fatal("a repeat review that left the earlier finding unfixed cleared")
	}
	if got := factoryRoundReviewSendBackCount(i, i.Rounds[1]); got != 1 {
		t.Fatalf("send back count = %d, want 1", got)
	}
	if unfixed := factoryUnfixedEarlierFindings(i, i.Rounds[1]); len(unfixed) != 1 || unfixed[0].ID != "1/0" {
		t.Fatalf("unfixed earlier = %+v, want 1/0", unfixed)
	}

	causes := factoryRoundCausesOf(i, 3, len(i.Effects))
	if causes.Findings == nil || len(causes.UnfixedEarlier) != 1 || causes.UnfixedEarlier[0].ID != "1/0" {
		t.Fatalf("round 3 causes = %+v, want the unfixed earlier 1/0", causes)
	}
	names := factoryRoundCauseNames(i, 3, len(i.Effects))
	if !factoryCausesContain(names, contract.FactoryRoundCauseReview) {
		t.Fatalf("round 3 cause names = %v, want review", names)
	}
	if factoryRoundRepairsNothing(i, 3) {
		t.Fatal("round 3 says nothing to repair despite the unfixed earlier finding")
	}

	e := factoryNext(&i, "implement", "implementer", 3, now)
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Earlier review finding [should-fix] earlier defect (id 1/0) web/repair.go:4: still broken"; !strings.Contains(prompt, want) {
		t.Fatalf("round 3 prompt lacks %q:\n%s", want, prompt)
	}
	required := factoryRoundRequiredAnswers(i, i.Rounds[2])
	found := false
	for _, r := range required {
		if r.ID == "1/0" {
			found = true
		}
	}
	if !found {
		t.Fatalf("round 3 required answers = %+v, want 1/0", required)
	}
	reviews := []factoryReviewed{{Round: i.Rounds[1], Count: factoryRoundReviewSendBackCount(i, i.Rounds[1]), Repeat: true}}
	if reason := factoryNotConvergingReason(i, reviews); !strings.Contains(reason, "still open: earlier defect") {
		t.Fatalf("not converging reason = %q, want the unfixed finding named", reason)
	}
}

// TestFactoryFindingAnswerFixedFailsSafeOnDuplicates pins the duplicate ids:
// any matching answer that says fixed false makes the finding unfixed.
func TestFactoryFindingAnswerFixedFailsSafeOnDuplicates(t *testing.T) {
	cases := []struct {
		name    string
		answers []FindingAnswer
		want    bool
	}{
		{"true then false", []FindingAnswer{{ID: "1/0", Fixed: true}, {ID: "1/0", Fixed: false}}, false},
		{"false then true", []FindingAnswer{{ID: "1/0", Fixed: false}, {ID: "1/0", Fixed: true}}, false},
		{"true then true", []FindingAnswer{{ID: "1/0", Fixed: true}, {ID: "1/0", Fixed: true}}, true},
		{"missing", []FindingAnswer{{ID: "1/1", Fixed: true}}, false},
	}
	for _, tc := range cases {
		if got := factoryFindingAnswerFixed(tc.answers, "1/0"); got != tc.want {
			t.Fatalf("%s: fixed = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestFactoryClearingReviewDoesNotStampReviewCause pins that a repeat review
// that clears (only nits, or a should-fix outside the repair) is not a review
// cause on the next merge round: it stays free of the allowance and outside
// repair should-fix findings never become required repairs.
func TestFactoryClearingReviewDoesNotStampReviewCause(t *testing.T) {
	now := time.Now().UTC()
	earlier := []ReviewFinding{{Severity: "should-fix", Path: "web/repair.go", Line: 4, Title: "earlier defect"}}
	cases := []struct {
		name     string
		findings []ReviewFinding
	}{
		{"only nits", []ReviewFinding{{Severity: "nit", Path: "web/other.go", Title: "tidy"}}},
		{"should-fix outside the repair", []ReviewFinding{{Severity: "should-fix", Path: "web/other.go", Title: "narrow the API", OutsideRepair: true}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			i := completeFactoryReviewWithAnswers(t, repairReviewItem(earlier), tc.findings, []FindingAnswer{{ID: "1/0", Fixed: true}})
			if !factoryRoundReviewClears(i, i.Rounds[1]) {
				t.Fatal("the clearing review did not clear")
			}
			i.History = append(i.History, FactoryEvent{At: now, Kind: "pr_conflicting", TargetSHA: "0123abcd", Message: "delivery PR #1 conflicts with main"})

			causes := factoryRoundCausesOf(i, 3, len(i.Effects))
			if causes.Findings != nil || len(causes.UnfixedEarlier) != 0 {
				t.Fatalf("the clearing review stamped a cause: %+v", causes)
			}
			if causes.Conflict != "0123abcd" {
				t.Fatalf("the conflict cause = %q, want the target", causes.Conflict)
			}
			names := factoryRoundCauseNames(i, 3, len(i.Effects))
			if len(names) != 1 || names[0] != contract.FactoryRoundCauseConflict {
				t.Fatalf("cause names = %v, want only conflict", names)
			}
			if factoryRoundSpends(names) {
				t.Fatal("the conflict merge round charges the repair allowance")
			}
			if factoryRoundOpensRepair(i, 3, len(i.Effects)) {
				t.Fatal("the merge round opens a repair")
			}
			required := factoryRoundRequiredAnswers(i, FactoryRound{Number: 3, ApprovalRevision: 1})
			for _, r := range required {
				if r.Finding.OutsideRepair || r.Finding.Title == "narrow the API" || r.Finding.Title == "tidy" {
					t.Fatalf("the clearing review put %q in the required repairs", r.Finding.Title)
				}
			}
			if len(required) != 0 {
				t.Fatalf("required answers = %+v, want none", required)
			}
			causes.Findings = i.Rounds[1].Review
			causes.FindingsRepeat = true
			section := factoryRepairFindingsSection(causes, nil)
			if tc.name == "should-fix outside the repair" && strings.Contains(section, "narrow the API") {
				t.Fatalf("an outside-repair should-fix was rendered as a required repair:\n%s", section)
			}
			if tc.name == "only nits" && !strings.Contains(section, "These nits are optional") {
				t.Fatalf("a nit was not rendered as optional:\n%s", section)
			}
		})
	}
}

// TestFactoryStaleCIAndConflictNameOneConflictCause pins the deduplication: a
// stale CI failure and an owed conflict name the conflict cause once.
func TestFactoryStaleCIAndConflictNameOneConflictCause(t *testing.T) {
	now := time.Now().UTC()
	i := stalePromptItem("old-main")
	i.History = append(i.History, FactoryEvent{At: now, Kind: "pr_conflicting", TargetSHA: "0123abcd", Message: "delivery PR #1 conflicts with main"})

	causes := factoryRoundCausesOf(i, 2, len(i.Effects))
	if causes.Conflict != "0123abcd" || len(causes.Checks) == 0 {
		t.Fatalf("causes = %+v, want the conflict and the stale checks", causes)
	}
	names := factoryRoundCauseNames(i, 2, len(i.Effects))
	n := 0
	for _, name := range names {
		if name == contract.FactoryRoundCauseConflict {
			n++
		}
		if name == contract.FactoryRoundCauseCI {
			t.Fatalf("a stale check was named as a ci repair: %v", names)
		}
	}
	if n != 1 {
		t.Fatalf("cause names = %v, want conflict once", names)
	}
}

// prepushParkedItem is an item parked on a pre-push failure: the publish
// carried StopReason prepush_failed, the implementer was parked with its resume
// into implement, and the retry is what the derivation sees next.
func prepushParkedItem(t *testing.T, round int) FactoryItem {
	t.Helper()
	i := prepushItem(&FactoryPrePushCheck{Command: []string{"check.sh"}})
	now := time.Now().UTC()
	i.State = "repairing"
	i.Workers[0].Parked = true
	prePush := &FactoryPrePush{Command: []string{"check.sh"}, Passed: false, Failures: 1}
	fail := &FactoryOutcome{StopReason: factoryPrePushFailed, Output: "FAIL: TestThing", Confirmed: true, PrePush: prePush}
	if round == 1 {
		i.Rounds[0].PrePush = prePush
		i.Effects[0].Status = "completed"
		fail.EffectID = "publish-1"
		i.Effects[0].Outcome = fail
	} else {
		i.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-1", BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree-1"},
			{Number: 2, ApprovalRevision: 1, ImplementEffectID: "implement-2", BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "tree-2", PrePush: prePush},
		}
		fail.EffectID = "publish-2"
		i.Effects = []FactoryEffect{
			{ID: "publish-1", Kind: "publish", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "publish-1", Confirmed: true, HeadSHA: "head-1", TreeSHA: "tree-1"}},
			{ID: "publish-2", Kind: "publish", Status: "completed", WorkerRole: "implementer", Round: 2, ApprovalRevision: 1, Outcome: fail},
		}
	}
	park := FactoryEffect{ID: fmt.Sprintf("park-%d", round), Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, ResumeTo: "implement", Worker: &i.Workers[0]}
	i.Effects = append(i.Effects, park)
	i.History = append(i.History, FactoryEvent{At: now, Kind: "parked_waiting", EffectID: park.ID, Message: "implement"})
	return i
}

// TestFactoryPrePushRetryAfterParkResumesSameRound pins that a retry after a
// park on a pre-push failure resumes into the same round (no nothing_to_repair,
// no extra round spent) and names the failure in the implementer's prompt.
func TestFactoryPrePushRetryAfterParkResumesSameRound(t *testing.T) {
	now := time.Now().UTC()
	obs := FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, HeadSHA: "head", TreeSHA: "tree", BaseSHA: "base", ObservedAt: now}
	for _, round := range []int{1, 2} {
		t.Run(fmt.Sprintf("round %d", round), func(t *testing.T) {
			i := prepushParkedItem(t, round)
			next, resume, err := AdvanceFactory(i, obs, now)
			if err != nil {
				t.Fatal(err)
			}
			if resume == nil || resume.Kind != "resume" {
				t.Fatalf("the parked retry derived %+v (decision %+v), want a resume", resume, next.Decision)
			}
			next, err = CompleteFactoryEffect(next, resume.ID, FactoryOutcome{EffectID: resume.ID, Confirmed: true}, now.Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			n, e, err := AdvanceFactory(next, obs, now.Add(2*time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			if e == nil || e.Kind != "implement" {
				t.Fatalf("the resumed retry derived %+v (decision %+v), want implement", e, n.Decision)
			}
			if e.Round != round {
				t.Fatalf("the retry stands on round %d, want %d", e.Round, round)
			}
			if len(n.Rounds) != round {
				t.Fatalf("rounds = %d, want no new round", len(n.Rounds))
			}
			if n.Decision != nil && n.Decision.Kind == "nothing_to_repair" {
				t.Fatalf("the pre-push retry deadlocked: %+v", n.Decision)
			}
			prompt, err := BuildFactoryPrompt(n, *e)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"Pre-push check failure check.sh", "FAIL: TestThing", "nothing was pushed"} {
				if !strings.Contains(prompt, want) {
					t.Fatalf("the implementer prompt lacks %q:\n%s", want, prompt)
				}
			}
		})
	}
}

// TestFactoryDelegatedIntegrationRetryNamesUnintegrated pins that a Round 1
// retry continuing its unpublished round still names the unintegrated subagent.
func TestFactoryDelegatedIntegrationRetryNamesUnintegrated(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	i.State = "implementing"
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-1", BaseSHA: "base"}}
	i.Effects = []FactoryEffect{{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true, Error: "factory: report refused until every subagent is integrated"}}}
	e := factoryNext(&i, "implement", "implementer", 1, now)
	if _, continues := factoryRoundContinuesAt(i, 1, factoryEffectAt(i, e.ID)); !continues {
		t.Fatal("the Round 1 retry does not continue the round")
	}
	children := []FactoryRepairChild{{Child: FactoryChild{ID: 7, Label: "task 3", TaskKey: "task 3", Mode: "isolated", Integration: "conflict", Candidate: "c0ffee"}, State: "conflict"}}
	prompt, err := BuildFactoryRepairPrompt(i, *e, children)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Unintegrated subagent 7 (task 3): conflict", "agent.integrate", "agent.discard"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the continuing Round 1 retry prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// TestFactoryRequestRepairCarriesReasonWithoutGrantingRound pins that
// RequestRepair with the allowance unspent records a 0-round grant carrying the
// person's instruction and that the next implement step is shown it.
func TestFactoryRequestRepairCarriesReasonWithoutGrantingRound(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	created, err := store.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.Update(created.ID, "shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "repairing"
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(store, nil, func() time.Time { return now })
	reason := "keep the public API unchanged."
	saved, granted, err := c.RequestRepair(item.ID, "request-repair-1", reason)
	if err != nil {
		t.Fatal(err)
	}
	if granted {
		t.Fatalf("RequestRepair granted a round the allowance already covered: %+v", saved.Grants)
	}
	if len(saved.Grants) != 2 {
		t.Fatalf("grants = %d, want the initial and the 0-round reason grant", len(saved.Grants))
	}
	if g := saved.Grants[1]; g.ID != "request-repair-1" || g.AdditionalRounds != 0 || g.Reason != reason {
		t.Fatalf("the reason grant = %+v, want a 0-round grant with the instruction", g)
	}
	effect := FactoryEffect{ID: "implement-2", Kind: "implement", WorkerRole: "implementer", Round: 1, CreatedAt: now.Add(time.Minute)}
	section := factoryRetryReasonSection(saved, effect)
	if !strings.Contains(section, "asked for this repair") || !strings.Contains(section, reason) {
		t.Fatalf("the implementer is not shown the repair instruction: %q", section)
	}
}

// TestFactoryDescribeNeedsInputContinuesDescribe pins that a describe turn
// that stopped needs_input continues describe once answered instead of parking.
func TestFactoryDescribeNeedsInputContinuesDescribe(t *testing.T) {
	now := time.Now().UTC()
	i := describeReadyItem([]FactoryRound{describeRound(1, "original issue", ""), describeRound(2, "repair issue", "")})
	i.Effects = []FactoryEffect{
		{ID: "spawn-impl", Kind: "spawn", Status: "completed", WorkerRole: "implementer"},
		{ID: "review-park", Kind: "park", Status: "completed", WorkerRole: "reviewer"},
		{ID: "describe-1", Kind: "describe", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "describe-1", Confirmed: true, Report: &FactoryReport{OperationID: "describe-1", Outcome: "needs_input", Question: "which scope?", Reason: "scope"}}},
	}
	i.History = []FactoryEvent{{At: now, Kind: factoryAnswerKind, EffectID: "describe-1", Message: "the approved plan alone"}}
	n, e, err := AdvanceFactory(i, readyObservation(i), now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "describe" || e.WorkerRole != "implementer" || e.Round != 0 {
		t.Fatalf("effect = %+v err = %v, want describe", e, err)
	}
	if len(n.Rounds) != len(i.Rounds) {
		t.Fatalf("describe changed rounds: %d want %d", len(n.Rounds), len(i.Rounds))
	}
	prompt, err := BuildFactoryPrompt(n, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"You asked: which scope?", "The person answered: the approved plan alone"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the describe prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// TestFactoryQuestionKindScopesDescribe pins that only an asker of the same
// step kind continues the turn: an earlier implement Q&A never leaks into a
// describe.
func TestFactoryQuestionKindScopesDescribe(t *testing.T) {
	old := loopItem()
	old.Effects = []FactoryEffect{{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true, Report: &FactoryReport{OperationID: "implement-1", Outcome: "needs_input", Question: "old question", Reason: "scope"}}}}
	old.History = []FactoryEvent{{Kind: factoryAnswerKind, EffectID: "implement-1", Message: "old answer"}}
	describe := FactoryEffect{ID: "describe-2", Kind: "describe", WorkerRole: "implementer"}
	if _, ok := factoryQuestionAt(old, len(old.Effects), "describe"); ok {
		t.Fatal("an implement Q&A was attached to describe")
	}
	if got := factoryAnsweredQuestionSection(old, describe); got != "" {
		t.Fatalf("an implement Q&A leaked into describe: %q", got)
	}
	desc := old
	desc.Effects = []FactoryEffect{{ID: "describe-1", Kind: "describe", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "describe-1", Confirmed: true, Report: &FactoryReport{OperationID: "describe-1", Outcome: "needs_input", Question: "which scope?", Reason: "scope"}}}}
	desc.History = []FactoryEvent{{Kind: factoryAnswerKind, EffectID: "describe-1", Message: "the plan alone"}}
	if got := factoryAnsweredQuestionSection(desc, describe); !strings.Contains(got, "which scope?") || !strings.Contains(got, "the plan alone") {
		t.Fatalf("a describe question was not shown its answer: %q", got)
	}
}

// TestParseFactoryReportRefusesPartialForDescribeAndReviewer pins that only
// implementer implement turns may hand work back as partial.
func TestParseFactoryReportRefusesPartialForDescribeAndReviewer(t *testing.T) {
	text := "```json\n{\"operationId\":\"op-1\",\"outcome\":\"partial\",\"summary\":\"half\",\"remaining\":[\"the rest\"],\"narration\":{\"issue\":\"i\",\"approach\":\"a\"}}\n```"
	for _, tc := range []struct {
		name string
		role string
		kind string
	}{
		{"describe", "implementer", "describe"},
		{"reviewer", "reviewer", "review"},
	} {
		if _, err := parseFactoryReport(text, "op-1", tc.role, tc.kind, "base", "head", nil); err == nil || !strings.Contains(err.Error(), "never partial") {
			t.Fatalf("%s accepted partial: %v", tc.name, err)
		}
	}
	if _, err := parseFactoryReport(text, "op-1", "implementer", "implement", "base", "head", nil); err != nil {
		t.Fatalf("an implementer implement partial was refused: %v", err)
	}
}

// TestFactoryRetryReasonUnjournalledEffects pins the section's bounds: never
// for describe, shown for an unjournalled step after the grant, hidden when
// another step comes at or after the grant, and hidden for a step journalled
// before the grant.
func TestFactoryRetryReasonUnjournalledEffects(t *testing.T) {
	reason := "Recover the checkout."
	i := retryReasonItem(t, reason)
	grant := i.Grants[len(i.Grants)-1]
	after := grant.At.Add(time.Minute)
	if got := factoryRetryReasonSection(i, FactoryEffect{ID: "describe-2", Kind: "describe", WorkerRole: "implementer", Round: 1, CreatedAt: after}); got != "" {
		t.Fatalf("a describe turn was shown the retry reason: %q", got)
	}
	un := FactoryEffect{ID: "implement-99", Kind: "implement", WorkerRole: "implementer", Round: 1, CreatedAt: after}
	if got := factoryRetryReasonSection(i, un); got == "" {
		t.Fatal("an unjournalled step after the grant was not shown the reason")
	}
	other := i
	other.Effects = append(other.Effects, FactoryEffect{ID: "implement-2", Kind: "implement", WorkerRole: "implementer", Round: 1, CreatedAt: after})
	if got := factoryRetryReasonSection(other, FactoryEffect{ID: "implement-3", Kind: "implement", WorkerRole: "implementer", Round: 1, CreatedAt: after.Add(time.Minute)}); got != "" {
		t.Fatalf("a later unjournalled step was shown the reason: %q", got)
	}
	before := i
	before.Effects = append(before.Effects, FactoryEffect{ID: "implement-4", Kind: "implement", WorkerRole: "implementer", Round: 1, CreatedAt: grant.At.Add(-time.Minute)})
	if got := factoryRetryReasonSection(before, FactoryEffect{ID: "implement-4", Kind: "implement", WorkerRole: "implementer", Round: 1, CreatedAt: grant.At.Add(-time.Minute)}); got != "" {
		t.Fatalf("a step journalled before the grant was shown the reason: %q", got)
	}
}

// TestFactoryAnsweredQuestionReachesUnjournalledEffect pins that the answer is
// found for an effect not yet journalled, since factoryEffectAt returns the
// position it would take.
func TestFactoryAnsweredQuestionReachesUnjournalledEffect(t *testing.T) {
	i := loopItem()
	asker := FactoryEffect{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true, Report: &FactoryReport{OperationID: "implement-1", Outcome: "needs_input", Question: "which branch?", Reason: "scope"}}}
	i.Effects = []FactoryEffect{asker}
	i.History = []FactoryEvent{{Kind: factoryAnswerKind, EffectID: "implement-1", Message: "the main branch"}}
	next := FactoryEffect{ID: "implement-2", Kind: "implement", WorkerRole: "implementer", Round: 1}
	got := factoryAnsweredQuestionSection(i, next)
	if !strings.Contains(got, "which branch?") || !strings.Contains(got, "The person answered: the main branch") {
		t.Fatalf("an unjournalled effect was not shown the answer: %q", got)
	}
}

// TestFactoryReportBlockFencesAndEscapedControls pins the CommonMark fence
// scanner and the escaped-backslash control rule.
func TestFactoryReportBlockFencesAndEscapedControls(t *testing.T) {
	t.Run("four-backtick fence keeps embedded triple backticks", func(t *testing.T) {
		text := "````json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"a\n```\nb\",\"narration\":{\"issue\":\"i\",\"approach\":\"a\"}}\n````"
		report, err := ParseFactoryReport(text, "op-1", "implementer", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if report.Summary != "a\n```\nb" {
			t.Fatalf("summary = %q, want the embedded fence kept", report.Summary)
		}
	})
	t.Run("bare four-backtick fence", func(t *testing.T) {
		text := "````\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"bare\",\"narration\":{\"issue\":\"i\",\"approach\":\"a\"}}\n````"
		report, err := ParseFactoryReport(text, "op-1", "implementer", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if report.Summary != "bare" {
			t.Fatalf("summary = %q, want bare", report.Summary)
		}
	})
	t.Run("backslash before raw control stays valid JSON", func(t *testing.T) {
		input := "{\"summary\":\"a\\\x01b\"}"
		got := factoryEscapeControlsInStrings(input)
		var out struct {
			Summary string `json:"summary"`
		}
		if err := json.Unmarshal([]byte(got), &out); err != nil {
			t.Fatalf("escaped controls are not valid JSON: %v (%q)", err, got)
		}
		if out.Summary != "a\\\x01b" {
			t.Fatalf("summary = %q, want a backslash and the control", out.Summary)
		}
	})
}

// TestParseFactoryReportConvertsAndClearsForeignFields pins the validation
// order and the clearing of fields that do not belong to the role or outcome.
func TestParseFactoryReportConvertsAndClearsForeignFields(t *testing.T) {
	text := "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"baseSha\":\"base\",\"headSha\":\"head\",\"inputsAccessible\":false,\"reason\":\"docs/design.md is missing\",\"findings\":[]}\n```"
	report, err := ParseFactoryReport(text, "op-1", "reviewer", "base", "head")
	if err != nil {
		t.Fatalf("inputsAccessible false without a summary was refused: %v", err)
	}
	if report.Outcome != "needs_input" || report.Question == "" || report.Reason != "docs/design.md is missing" {
		t.Fatalf("converted report = %+v, want needs_input with the question and reason", report)
	}
	if len(report.Findings) != 0 {
		t.Fatalf("converted report kept findings: %+v", report.Findings)
	}

	text = "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"reviewed\",\"baseSha\":\"base\",\"headSha\":\"head\",\"inputsAccessible\":true,\"findings\":[{\"severity\":\"nit\",\"title\":\"tidy\"}],\"narration\":{\"issue\":\"i\",\"approach\":\"a\"},\"roundNote\":\"note\"}\n```"
	report, err = ParseFactoryReport(text, "op-1", "reviewer", "base", "head")
	if err != nil {
		t.Fatal(err)
	}
	if report.Narration != nil || report.RoundNote != "" {
		t.Fatalf("a reviewer report kept narration or round note: %+v %q", report.Narration, report.RoundNote)
	}
	if len(report.Findings) != 1 {
		t.Fatalf("review findings = %+v, want the finding kept", report.Findings)
	}

	text = "```json\n{\"operationId\":\"op-1\",\"outcome\":\"needs_input\",\"question\":\"which branch?\",\"reason\":\"scope\",\"findings\":[{\"severity\":\"nit\",\"title\":\"tidy\"}],\"findingAnswers\":[{\"id\":\"1/0\",\"fixed\":false}]}\n```"
	report, err = parseFactoryReport(text, "op-1", "reviewer", "review", "base", "head", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Findings) != 0 || len(report.FindingAnswers) != 0 {
		t.Fatalf("a needs_input report kept findings or answers: %+v %+v", report.Findings, report.FindingAnswers)
	}
}

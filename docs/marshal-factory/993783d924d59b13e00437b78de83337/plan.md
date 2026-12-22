# Factory finding dialogue — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-finding-dialogue`
**Needs** `factory-retry-guidance`. **Not alongside** `factory-stop-escalation`.
**Authored against** `main` at `816af761b`. Re-find the anchors on your base.
**Skill:** `marshal-writing-plans`

## Goal

The implementer answers each finding it was sent (fixed, disputed or deferred,
with a reason). The next reviewer accepts or rejects each answer. A finding
still disputed after two rounds reaches the person as a three-way decision,
`finding_dispute`.

## Non-goals

- Changing severity rules, OCR adjudication or the backlog flow, except that a
  deferral the reviewer accepts goes to the backlog the way an outside-repair
  should-fix does today.
- Changing the bytes of journalled reports: every new field is optional and
  appended last.

## Assumptions

- `contract.FactoryReport` (`web/bridge/contract/factory.go`) holds the reports.
  `FindingAnswer{ID string; Fixed bool}` holds a reviewer's answers to earlier
  findings, with IDs of the form `"<round>/<index>"`.
- The synthesizer's schema is `factorySynthResponse` in
  `web/bridge/factory_synthesize.go`. It has a `FindingAnswers []FindingAnswer`
  field next to `RoundNote`.
- The parsed report path is in `web/bridge/factory_prompts.go`, at the `wire`
  struct and the `if role == "reviewer"` evidence block.
- The repair prompt's finding list is `factoryRepairFindingsSection(c factoryRoundCauses)`
  (`factory_prompts.go`). Its earlier unfixed findings come from
  `c.UnfixedEarlier []factoryEarlierFinding`, with IDs.
- The repair reviewer's rules and earlier findings are in
  `factoryRepairReviewSection(item, effect)` (`factory_prompts.go`). It prints
  "For each blocking or should-fix finding of the review before … fixed true
  when it did, false when it did not", then one `- round N [sev] title (path)`
  line per earlier finding.
- Non-convergence is decided at
  `factoryReviewsNotConverging(reviews) && !factoryGrantIsAfter(...)` in
  `factory_controller.go`, followed by
  `factoryDecision(&i, "not_converging", …)`.
- The `answer` command is applied by `factoryAnswerQuestion`
  (`factory_controller.go`), which accepts only `Decision.Kind == "question"`.
- The Studio renders asks in `app/lib/src/ui/factory/item_asks.dart`, with
  `AskCard` from the kit.

## Contracts

```go
// web/bridge/contract/factory.go

// FindingResponse is an implementer's answer to one finding it was sent.
type FindingResponse struct {
	ID     string `json:"id"`              // "<round>/<index>", as listed in the repair prompt
	Status string `json:"status"`          // "fixed" | "disputed" | "deferred" | "unanswered"
	Where  string `json:"where,omitempty"` // fixed: commit or path:line
	Reason string `json:"reason,omitempty"`
}

// Appended last to FactoryReport:
FindingResponses []FindingResponse `json:"findingResponses,omitempty"`

// Appended to FindingAnswer:
Verdict string `json:"verdict,omitempty"` // "accepted" | "rejected"; empty on old answers
Reason  string `json:"reason,omitempty"`

// web/bridge/factory_dispute.go (new)
const factoryDisputeKind = "finding_dispute"
const factoryDisputeCycles = 2

// Choice labels for the finding_dispute decision:
const (
	factoryDisputeSideImplementer = "Side with the implementer"
	factoryDisputeSideReviewer    = "Side with the reviewer"
	factoryDisputeStop            = "Stop"
)

// factoryDisputedFinding finds a finding disputed by the implementer and
// rejected by the reviewer in factoryDisputeCycles consecutive rounds.
func factoryDisputedFinding(i FactoryItem) (id string, f ReviewFinding, implReason, reviewReason string, ok bool)

// factoryWaivedFindings are finding IDs the person waived for the current approval.
func factoryWaivedFindings(i FactoryItem) map[string]bool
```

## Task 1: implementer responses

**Goal:** a repair report carries one `FindingResponse` per required finding.

**Files:**
- `web/bridge/contract/factory.go`
- `web/bridge/factory_prompts.go`
- `web/bridge/factory_synthesize.go`
- `web/bridge/factory_dispute_test.go` (new)

**Steps:**
1. Add `FindingResponse` and `FactoryReport.FindingResponses` exactly as in
   Contracts.
2. In `factoryRepairFindingsSection`, print each required finding with its id.
   - Current findings use the id `"<prev round>/<index>"`, taken from
     `c.Findings`, the previous review's report.
   - `UnfixedEarlier` findings already have `earlier.ID`.
   - After the list, append:
     "For each finding above, say in your report whether you fixed it (where), dispute it (why it is not a defect), or defer it (should-fix only; why it belongs in a later change)."
3. `factorySynthResponse`: add `FindingResponses []FindingResponse json:"findingResponses"`.
   Add one sentence to the synthesizer's instruction that lists the implementer
   fields: "findingResponses: one entry per finding id the repair prompt
   listed, with status fixed, disputed or deferred, and where or reason as the
   worker wrote it; use unanswered for an id the report does not mention." Find
   the instruction text by searching `factory_synthesize.go` for `roundNote`.
4. Where the synthesized report becomes a `FactoryReport` (the same place
   `RoundNote` is copied), copy `FindingResponses`. Drop entries whose status is
   not one of the four, and set `unanswered` for every required id that has no
   entry. The required ids are the list from step 2. Compute them with a helper
   `factoryRepairRequiredIDs(item, effect) []string` that walks the same
   `factoryRoundCauses` the prompt does.

**Tests:**
- `TestRepairPromptListsFindingIDsAndAsksForResponses`;
- `TestSynthesizedImplementerReportKeepsFindingResponses`;
- `TestMissingResponseBecomesUnanswered`;
- `TestOldReportWithoutResponsesParsesUnchanged`: a journalled JSON fixture with
  no `findingResponses` round-trips byte for byte.

**Verify:** `go test ./web/bridge -run 'FindingResponse|RepairPromptListsFindingIDs|MissingResponse|OldReportWithoutResponses' -count=1`
passes.

## Task 2: reviewer verdicts

**Goal:** the repair reviewer sees each response and answers it with a verdict.
An accepted dispute or deferral no longer sends the change back.

**Files:**
- `web/bridge/contract/factory.go`
- `web/bridge/factory_prompts.go`
- `web/bridge/factory_synthesize.go`
- `web/bridge/factory_dispute_test.go`

**Steps:**
1. Add `Verdict` and `Reason` to `FindingAnswer`, appended after `Fixed`.
2. In `factoryRepairReviewSection`:
   - after each `- round N [sev] title (path)` line, when the previous round's
     implementation report has a response for that finding's id, print
     `"  implementer: <status> — <where or reason>"`;
   - change the rule line to: "For each blocking or should-fix finding of the
     review before, answer it: fixed true when the repair fixed it, false when
     it did not; and when the implementer disputed or deferred it, give a
     verdict, accepted or rejected, with your reason."
3. Reviewer parse: in the `findingAnswers` decode loop, read the optional
   `verdict` and `reason`. A verdict other than `""`, `accepted` or `rejected`
   is malformed, with the existing malformed-report error wording. The
   synthesizer schema reuses `FindingAnswer`, so it gets the fields for free.
   Add one sentence to its instruction.
4. Sending back: in the function that collects findings that send the change
   back (`factoryFindingSendsBack`, and its callers that decide whether a round
   repairs), treat an earlier finding as resolved when its newest answer has
   `Verdict == "accepted"` and the implementer's response was `disputed` or
   `deferred`. An accepted `deferred` should-fix is written to the backlog
   through the same path outside-repair should-fixes take,
   `web/bridge/backlog_reviews.go`, which is where `OutsideRepair` findings
   become backlog entries. Reuse its entry function rather than writing a
   second one.

**Tests:**
- `TestRepairReviewShowsImplementerResponses`;
- `TestReviewerVerdictParsed` and `TestBadVerdictIsMalformed`;
- `TestAcceptedDisputeDoesNotSendBack`;
- `TestAcceptedDeferralGoesToBacklog`.

**Verify:** `go test ./web/bridge -run 'ImplementerResponses|Verdict|AcceptedDispute|AcceptedDeferral' -count=1`
passes.

## Task 3: the finding_dispute decision

**Goal:** after two dispute-and-reject cycles on one finding, the person
chooses.

**Files:**
- `web/bridge/factory_dispute.go` (new)
- `web/bridge/factory_controller.go`
- `web/bridge/factory_actions.go`
- `web/bridge/factory_dispute_test.go`

**Steps:**
1. `factoryDisputedFinding`: walk `factoryApprovalReviews(i)` newest first.
   Look for a finding id whose implementer response is `disputed` and whose
   reviewer verdict is `rejected` in `factoryDisputeCycles` consecutive rounds.
   Return the implementer's and the reviewer's latest reasons.
2. In the controller, immediately before the `factoryReviewsNotConverging`
   check: if `factoryDisputedFinding(i)` matches, raise
   `factoryDecision(&i, factoryDisputeKind, reason, now)`. The reason is
   `"<title> (<path>): the implementer disputes it — <implReason>; the reviewer keeps it — <reviewReason>"`,
   shortened to 1200 bytes. Set `i.Decision.Choices` to the three labels.
3. Answering: extend `factoryAnswerQuestion` to also accept
   `Decision.Kind == factoryDisputeKind` when the answer is one of the three
   labels.
   - **Side with the implementer:** journal a history event
     `finding_waived` whose message is the finding id. `factoryWaivedFindings`
     reads these events for the current approval, and the sending-back logic
     from Task 2 treats waived ids as resolved. Then continue as an accepted
     dispute: the item returns to review (the next state the answer path
     already uses).
   - **Side with the reviewer:** grant one round with reason
     `"The person sided with the reviewer on <title>: <reviewReason>. Fix it as the reviewer describes."`,
     using the same grant shape the retry command journals.
   - **Stop:** apply the stop command's body.
4. `factory_actions.go`: make sure `answer` is offered for this kind. The probe
   `factoryActionProbe` must name a valid label for it, so use
   `factoryDisputeSideReviewer`.

**Tests:**
- `TestTwoRejectedDisputesRaiseFindingDispute`;
- `TestOneRejectedDisputeStillRepairs`;
- `TestSideWithImplementerWaivesFinding`;
- `TestSideWithReviewerGrantsRoundWithReason`;
- `TestDisputeStopStops`;
- `TestDisputeTakesPrecedenceOverNotConverging`.

**Verify:** `go test ./web/bridge -run 'Dispute' -count=1` passes.

## Task 4: Studio card and Dart contract

**Goal:** the person sees the dispute as an `AskCard` with three actions.

**Files:**
- `app/lib/src/client/contract.g.dart` (regenerated)
- `app/lib/src/ui/factory/item_asks.dart`
- `app/test/support/screens.dart`
- a widget test under `app/test/factory/`

**Steps:**
1. Regenerate the Dart contract:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. In `item_asks.dart`, render a `finding_dispute` decision through `AskCard`:
   - title: the finding title, taken from the reason before the first `:`;
   - body: the two sides;
   - actions: the three choice labels;
   - "Side with the reviewer" is primary.

   Each action sends the `answer` command with the label, using the same store
   call a question's choice uses.
3. Register a fixture state with a `finding_dispute` decision in
   `app/test/support/screens.dart`.

**Tests:** `finding dispute card shows both sides and three actions`.

**Verify:**
- `go test ./web/bridge/contract/dartgen -count=1` passes;
- the app's widget tests under `test/factory/` pass, along with
  `test/design_rules_test.dart`, `test/states_test.dart` and
  `test/tooltips_test.dart`.

## Final verification

- `gofmt -l web/` prints nothing.
- `go vet ./web/...` passes.
- `go test ./web/bridge/... -count=1` passes.
- In `app/`: the analyzer is clean and the widget test suite passes.

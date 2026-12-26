# A review report never loses its findings — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `factory-review-findings-counted`
**Needs:** nothing. `factory-report-next-model` (#870) changes the bridge's side of the same step and no file named here.
**Base commit:** `main` at `0f3580e48` (#867). Anchors were checked there.
**Skill:** `marshal-writing-plans`

## Goal

A reviewer's report that left findings out is repaired or refused, never accepted as clean (C1–C6).

## Non-goals

Any change under `web/`, a wire field, the implementer's schema, and reading the reviewer's message without a model beyond
the one doubt check in Task 2.

## Assumptions (verified at the base)

- `internal/agent/report_synth.go`: `synthesizeReviewerSchema` is the reviewer's strict schema, where every property is
  required. `synthesizeParse` validates an answer. An error from it costs the one repair turn (`synthesizeMaxAttempts` is
  2), through `synthesizeRepairPrompt`. A second error fails the call.
- `synthesizeNormalizeReview` checks a completed review. It drops a nameless nit, so counts are compared with the list as
  the model gave it, before that.
- `acpwire.SynthesizeReportResult` is what `synthesizeParse` decodes into and what the host answers with.
- A failed call reaches the bridge as an uncertain outcome (`synthesizeReportOn`), so the review is not settled as clean.
- Trial on nine real reviews with the count placed directly after `outcome` in the schema: the model that had returned 0 of
  14 returned 14 of 14 at the first attempt. A rule demanding equality wrongly refused another model twice, for counting 7
  nits and listing 9.

## Contracts

`internal/agent/report_findings.go` (new):

```go
// synthesizeFindingCounts is how many standing findings the model counted in
// the reviewer's message before it listed them. It is read from the answer
// and never leaves the host.
type synthesizeFindingCounts struct {
	Blocking  int `json:"blocking"`
	ShouldFix int `json:"shouldFix"`
	Nit       int `json:"nit"`
}

// synthesizeReviewCheck is what the answer says about its own completeness.
type synthesizeReviewCheck struct {
	// FindingCounts is nil when a provider that ignores the schema left it out.
	FindingCounts *synthesizeFindingCounts `json:"findingCounts"`
	// NoFindingsReason is why nothing stands, when the list is empty.
	NoFindingsReason string `json:"noFindingsReason"`
}

// synthesizeCheckFindings says what a completed review's list left out, or
// nil. last is true for the final attempt, when a list short only of nits is
// accepted. turn is the reviewer's own text.
func synthesizeCheckFindings(check synthesizeReviewCheck, findings []acpwire.SynthesizeFinding, summary, turn string, last bool) error
```

## Task 1: Count, then list

**Goal:** C1 to C4 hold.

**Files:** `internal/agent/report_findings.go`, `report_findings_test.go` (new), `internal/agent/report_synth.go`,
`report_synth_test.go`.

**Steps**
1. Add `findingCounts` to `synthesizeReviewerSchema`, directly after `outcome` and before `summary`, in both `required` and
   `properties`. The order matters: a model that writes in schema order commits to the count before the list. Say so in the
   schema's comment.
2. Add the rule to the reviewer's prompt, before the rule about titles: "First count the findings that still stand in the
   turn, by severity, into findingCounts; then list every one of them in findings. A finding that stands from an earlier
   round counts. One the turn says is fixed does not, nor does an OCR item apart from the finding made of it. When none
   stands, every count is 0."
3. `synthesizeParse` takes whether this is the last attempt, decodes the check from the same bytes, and calls
   `synthesizeCheckFindings` for a complete, accessible review before `synthesizeNormalizeReview`.
4. Refuse when blocking or should-fix in the list is lower than its count, or the list is empty and any count is above
   zero. Refuse a list lower only in nits when it is not the last attempt. Never refuse a longer list. Compare
   blocking and should-fix together as well: a finding listed under the more serious of the two is not missing.
5. The message names both numbers: "findingCounts says 5 should-fix, but findings lists 0: list every finding the review
   reports as standing". An answer with no counts skips this check.
6. A repair answer that is shorter than the first one's list does not replace it: when the last attempt fails only this
   check and the first attempt passed all others with more findings, fail as today. Do not merge the two lists.

**Tests**
- `TestAReviewThatLosesItsFindingsIsAskedAgain` (the real shape: a summary with "five should-fix findings", counts 0/5/9,
  an empty list), `TestAReviewThatLosesThemTwiceIsRefused`, `TestAListShortOfNitsIsAcceptedTheSecondTime`,
  `TestALongerListThanTheCountIsAccepted`, `TestAShouldFixListedAsBlockingIsNotMissing`,
  `TestCountsMissingFromAnAnswerAreNotAnError`, `TestTheCountComesBeforeTheListInTheSchema`,
  `TestAnInaccessibleReviewNeedsNoCounts`, `TestTheCountsNeverLeaveTheHost`.
- Existing reviewer tests get counts in their scripted answers only where the schema test needs them.

**Verify:** `go test -race ./internal/agent/ -run 'Synth|Review|Finding'`

**Commit:** `Review findings 1: a review's report counts before it lists` · `Plan-step: 1`

## Task 2: Doubt an empty list

**Goal:** C5 holds: a count of zero is not simply believed when the review speaks of findings.

**Files:** as Task 1, and `internal/acp/synthesize_test.go`, `docs/ARCHITECTURE.md` (the sentence on report synthesis).

**Steps**
1. Add `noFindingsReason` to the reviewer's schema after `findings`, a string, empty unless the list is empty.
2. When a complete review has an empty list, a count of zero and no `noFindingsReason`, look for the words "blocking",
   "should-fix", "should fix" and "nit" or "nits" as whole words in the summary and the reviewer's text. Skip a match whose
   sentence or table row also says none, no, without, fixed, resolved, closed or dismissed. With any match left, ask again,
   quoting at most five of the matching lines, each cut to 200 characters: "The turn names findings, but findings is empty.
   List each one that still stands, or set noFindingsReason to why none does".
3. After that question, a non-empty list or a non-empty reason is accepted. Neither is refused. The word match alone never
   refuses a report, because a clean review may list old findings.
4. Test through `SynthesizeReport` in `internal/acp` that a refused report is an error, not a result with an empty list.

**Tests**
- `TestAnEmptyListIsDoubtedWhenTheReviewNamesFindings`, `TestAReasonForNoFindingsIsAccepted`,
  `TestNoBlockingFindingsIsNotDoubted`, `TestAllFixedIsNotDoubted`, `TestTheDoubtQuotesFewShortLines`,
  `TestACleanReviewCostsOneRequest`, `TestSynthesizeReportRefusesALostList`.

**Verify:** `go vet ./... && go test ./internal/agent/... ./internal/acp/...`

**Commit:** `Review findings 2: an empty list is doubted when the review names findings` · `Plan-step: 2`

## Final verification

```bash
gofmt -l internal && go vet ./... && scripts/test.sh
```

## Integration note

Standing reports are not read again. The Studio and the bridge need no change: the counts and the reason stay inside the
host. Reports cost a few more tokens, and one more request only when something is missing.

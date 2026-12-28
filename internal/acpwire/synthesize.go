package acpwire

// MethodHostSynthesizeReport is the stateless host-level method that turns a
// factory worker's plain-markdown turn output into the canonical
// FactoryReport shape: a coding or reviewing model is asked to serialize one
// small report, never to run the work and serialize at once.
//
// It is served on the supervising bridge's connection only: a viewer and a
// containerized agent are refused it, and it is deliberately absent from
// contract.ContainerViewerMethods.
const MethodHostSynthesizeReport = "host/synthesize_report"

// The roles a synthesis request may name.
const (
	SynthesizeRoleImplementer = "implementer"
	SynthesizeRoleReviewer    = "reviewer"
)

// The outcomes a synthesized report may carry. Incomplete is the honest answer
// for a turn that was cut off or abandoned: a caller rejects it rather than
// treating a guess as a finished round.
//
// Partial is the honest answer for a turn that handed work back on purpose: it
// committed what it finished, said what remains, and stopped. It is not
// incomplete — the turn reached a state it chose and can be resumed from — and
// it is not complete, so a caller never treats its work as a finished round.
// Only an implementer may answer partial; a review is never partly given.
const (
	SynthesizeOutcomeComplete   = "complete"
	SynthesizeOutcomeNeedsInput = "needs_input"
	SynthesizeOutcomeIncomplete = "incomplete"
	SynthesizeOutcomePartial    = "partial"
)

// The severities a reviewer finding carries. They are the bridge's own, so a
// synthesized finding needs no translation.
const (
	FindingBlocking  = "blocking"
	FindingShouldFix = "should-fix"
	FindingNit       = "nit"
)

// SynthesizeReportParams is host/synthesize_report's params: everything the
// synthesizer knows about the finished turn.
//
// The machine-owned identifiers a report carries (operationId,
// continuationId, baseSha, headSha) are deliberately absent: the caller stamps
// them, so the model can neither invent nor copy them from an earlier round.
type SynthesizeReportParams struct {
	// Role is SynthesizeRoleImplementer or SynthesizeRoleReviewer and selects
	// the schema, the prompt and the shape of the answer.
	Role string `json:"role"`
	// TaskTitle is the work item's title, for grounding only.
	TaskTitle string `json:"taskTitle,omitempty"`
	// Plan is the round's plan excerpt, already truncated by the caller.
	Plan string `json:"plan,omitempty"`
	// PlanSteps is the plan's steps, for an implementer's report. The plan text
	// beside it is cut short, so this is the only full list.
	PlanSteps []SynthesizePlanStep `json:"planSteps,omitempty"`
	// FinalMessage is the worker's turn-final message. Empty is allowed when
	// RecentAssistantMessages carries the turn instead.
	FinalMessage string `json:"finalMessage"`
	// TurnError is why the worker's turn ended other than cleanly — its last
	// stream or turn error — so an incomplete answer can name the transport
	// cause rather than a generic sentence. It is omitted when the turn ended
	// cleanly, so an older host's request keeps its bytes.
	TurnError string `json:"turnError,omitempty"`
	// RecentAssistantMessages are the turn's last assistant messages, used
	// when the final message is short ("Done.").
	RecentAssistantMessages []string `json:"recentAssistantMessages,omitempty"`
	// GitContext grounds an implementer's narration in what was actually
	// committed. Populated for implementers only.
	GitContext *SynthesizeGitContext `json:"gitContext,omitempty"`
	// ReviewContext tells a reviewer synthesis which earlier findings must
	// keep their exact titles. Populated for reviewers only.
	ReviewContext *SynthesizeReviewContext `json:"reviewContext,omitempty"`
	// Routing names the model to synthesize on. May be omitted or empty, in
	// which case the host resolves its configured implementer slot.
	Routing *SynthesizeRouting `json:"routing,omitempty"`
	// Driver is the trusted Factory dispatch attribution for this synthesis
	// call: the item, approval, effect and the synthesis phase.
	Driver *UsageDriver `json:"driver,omitempty"`
	// OCRContext supplies the OCR evidence ids an assisted review may
	// adjudicate (factory OCR D5): the run id and the evidence ids the
	// reviewer prompt quoted. The synthesizer may name only these ids, and the
	// field is absent on every other review.
	OCRContext *SynthesizeOCRContext `json:"ocrContext,omitempty"`
}

// SynthesizePlanStep is one step of the plan an implementer's report accounts
// for: the N of the plan's `## Task N` heading and its title.
type SynthesizePlanStep struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
}

// SynthesizeStepReport is what an implementer's report says of one plan step.
type SynthesizeStepReport struct {
	Number int    `json:"number"`
	State  string `json:"state"`
}

// SynthesizeOCRContext is what an assisted reviewer synthesis is told about
// the supplied OCR evidence: the run it came from and the evidence ids it may
// adjudicate. The synthesizer may name only these ids.
type SynthesizeOCRContext struct {
	RunID       string   `json:"runId"`
	EvidenceIDs []string `json:"evidenceIds,omitempty"`
}

// SynthesizeOCRDisposition is the reviewer's adjudication of one supplied OCR
// evidence id (factory OCR D5): the run and evidence id, the status
// (confirmed, duplicate, dismissed or unverified), the reviewer's reason, and
// for a confirmed or duplicate id the optional 1-based reference to the final
// report finding it maps to. OCR severity stays separate and is never copied
// onto the finding.
type SynthesizeOCRDisposition struct {
	RunID      string `json:"runId,omitempty"`
	EvidenceID string `json:"evidenceId"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	Finding    int    `json:"finding,omitempty"`
}

// SynthesizeGitContext is the round's committed changes, between the round's
// base and its head.
type SynthesizeGitContext struct {
	BaseSHA  string `json:"baseSha,omitempty"`
	HeadSHA  string `json:"headSha,omitempty"`
	Commits  string `json:"commits,omitempty"`
	DiffStat string `json:"diffStat,omitempty"`
}

// SynthesizeReviewContext is the round under review plus the findings earlier
// rounds reported, so a re-reported finding keeps its title. RequiredAnswers
// names the earlier findings the repeat review must answer, by id (design D5).
type SynthesizeReviewContext struct {
	BaseSHA         string   `json:"baseSha,omitempty"`
	HeadSHA         string   `json:"headSha,omitempty"`
	EarlierFindings []string `json:"earlierFindings,omitempty"`
	RequiredAnswers []string `json:"requiredAnswers,omitempty"`
}

// SynthesizeRouting is the caller's model preference: the work item's
// implementer routing, as the caller resolved it.
type SynthesizeRouting struct {
	Model    string `json:"model,omitempty"`
	Thinking string `json:"thinking,omitempty"`
	Role     string `json:"role,omitempty"`
}

// SynthesizeReportResult is host/synthesize_report's result: the canonical
// report fields, without the identifiers the caller stamps.
//
// Which optional fields are present follows the role and the outcome:
// Findings and InputsAccessible belong to a reviewer, Narration to a completed
// implementer, Question and Reason to the outcomes that need one.
type SynthesizeReportResult struct {
	Outcome string `json:"outcome"`
	Summary string `json:"summary,omitempty"`
	// Question is what the worker needs answered on needs_input.
	Question string `json:"question,omitempty"`
	// Reason explains a needs_input or incomplete outcome.
	Reason string `json:"reason,omitempty"`
	// Remaining is what a partial implementer turn says is left of the plan,
	// one entry per piece of work, in the turn's own words. It is present only
	// on a partial outcome, and a partial outcome requires it.
	Remaining []string `json:"remaining,omitempty"`
	// LeftForPerson is what the turn could not do and left for a person: a
	// step it has no access for, or one whose machine or service it does not
	// have. Each entry is the step and what it needs, in the turn's own words.
	// It rides on a finished turn and never makes one a question (design D4).
	LeftForPerson []string `json:"leftForPerson,omitempty"`
	// Choices are the ways forward a needs_input turn offered the person, in
	// the order the worker gave them. A completed turn carries none: choices
	// describe a question nobody was asked (factory-question-choices C1).
	Choices []SynthesizeChoice `json:"choices,omitempty"`
	// PersonOnly says that only a person can decide the question a needs_input
	// turn asked. The synthesizer sets it when the turn said so in its own
	// words — product intent, a change to the approved scope, a conflict
	// between plan and spec, access the worker does not have, or an edit to
	// another feature's files. Absent means the turn left a question it could
	// have settled itself, which is what lets the factory take the
	// recommendation and carry on (factory reliability finding 9).
	PersonOnly *bool `json:"personOnly,omitempty"`
	// InputsAccessible is a reviewer's report of whether it could read every
	// input it needed. Nil for every other role.
	InputsAccessible *bool `json:"inputsAccessible,omitempty"`
	// Findings is a reviewer's findings, an empty slice when the review
	// genuinely found nothing. It carries no omitempty: encoding/json drops an
	// empty slice, which would make "reviewed, found nothing" indistinguishable
	// on the wire from "there was no review at all". A non-reviewer result
	// leaves it nil, which encodes as null — the shape a caller already reads
	// as "no findings reported".
	Findings []SynthesizeFinding `json:"findings"`
	// FindingAnswers is a repeat review's answer about each blocking or
	// should-fix finding of the review before: whether the repair fixed it
	// (design D5). Empty on a first review.
	FindingAnswers []SynthesizeFindingAnswer `json:"findingAnswers,omitempty"`
	// FindingResponses is an implementer's answer to each finding its repair
	// report was sent: fixed, disputed or deferred, or unanswered when the
	// report did not mention the id. Empty on every other implementer report.
	FindingResponses []SynthesizeFindingResponse `json:"findingResponses,omitempty"`
	// OCRDispositions is a reviewer's adjudication of the OCR evidence
	// supplied in assisted mode (factory OCR D5). It is empty on every other
	// review, and omitted when empty.
	OCRDispositions []SynthesizeOCRDisposition `json:"ocrDispositions,omitempty"`
	// Narration is a completed implementer's account of the change.
	Narration *SynthesizeNarration `json:"narration,omitempty"`
	// RoundNote is what this round did and why, a sentence or two the worker
	// wrote beside the whole-change narration of a later round. It is omitted
	// when the turn wrote none (round 1, a review, a partial or a question).
	RoundNote string `json:"roundNote,omitempty"`
	// PlainSummary is what changed and what is left, in two plain sentences.
	PlainSummary string `json:"plainSummary,omitempty"`
	// Steps is what the report says of each plan step, by number, each once.
	Steps []SynthesizeStepReport `json:"steps,omitempty"`
	// PlanDifferences is what an implementer's report says it left out, added
	// or did differently from the plan. It carries no omitempty: an empty list
	// means "followed exactly" and null means "not said".
	PlanDifferences []string `json:"planDifferences"`
	// Model and Attempts are diagnostics: which model answered, and how many
	// attempts the bounded repair retry took.
	Model    string `json:"model,omitempty"`
	Attempts int    `json:"attempts,omitempty"`
	// Usage is what this synthesis call spent, measured at the provider send
	// boundary. It is absent from an older host, which is reported as a gap
	// rather than a zero cost.
	Usage *SynthesizeUsage `json:"usage,omitempty"`
}

// SynthesizeUsage is the provider usage measured for one synthesis call.
//
// Requests is the number of provider requests observed at the send/retry
// boundary; UsageGaps counts observed requests that ended without a provider
// usage report, so partial token totals stay distinguishable from a known
// zero. Priced says the model has a known price, so an estimate of zero for an
// unpriced model is never mistaken for free. UsageID is the durable identity of
// this call's usage row, so a replayed report counts once.
type SynthesizeUsage struct {
	UsageID          string `json:"usageId,omitempty"`
	Requests         int    `json:"requests"`
	RequestsKnown    bool   `json:"requestsKnown,omitempty"`
	UsageGaps        int    `json:"usageGaps,omitempty"`
	PromptTokens     int    `json:"promptTokens,omitempty"`
	CompletionTokens int    `json:"completionTokens,omitempty"`
	ReasoningTokens  int    `json:"reasoningTokens,omitempty"`
	CacheReadTokens  int    `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int    `json:"cacheWriteTokens,omitempty"`
	CostMicroUSD     int64  `json:"costMicroUsd,omitempty"`
	Priced           bool   `json:"priced,omitempty"`
}

// SynthesizeChoice is one way forward a worker offered with its question: a
// label the person taps, an optional one-sentence detail, and whether it is the
// worker's own pick.
type SynthesizeChoice struct {
	Label       string `json:"label"`
	Detail      string `json:"detail,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

// SynthesizeFinding is one reviewer finding, preserving the severity the
// reviewer reported.
type SynthesizeFinding struct {
	Severity      string `json:"severity"`
	Title         string `json:"title,omitempty"`
	Path          string `json:"path,omitempty"`
	Line          int    `json:"line,omitempty"`
	Body          string `json:"body,omitempty"`
	OutsideRepair bool   `json:"outsideRepair,omitempty"`
}

// SynthesizeVerdictUnanswered is the verdict of an earlier finding the
// reviewer's words do not mention. Fixed is false with it.
const SynthesizeVerdictUnanswered = "unanswered"

// SynthesizeFindingAnswer is a repeat review's answer about one earlier
// finding: the id the repair review prompt gave it, and whether the repair
// fixed it (design D5). Verdict is accepted or rejected when the implementer
// disputed or deferred the finding, or SynthesizeVerdictUnanswered when the
// reviewer's words do not mention it, with the reviewer's reason; both are
// optional and appended after Fixed.
type SynthesizeFindingAnswer struct {
	ID      string `json:"id"`
	Fixed   bool   `json:"fixed"`
	Verdict string `json:"verdict,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// SynthesizeFindingResponse is an implementer's answer to one finding it was
// sent: its id, its status (fixed, disputed, deferred or unanswered), and
// what a fixed answer names as its commit or path:line or why a disputed or
// deferred answer says so.
type SynthesizeFindingResponse struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Where  string `json:"where,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// SynthesizeNarration is a completed implementer's structured account of the
// change, as the Studio's narration panel shows it.
type SynthesizeNarration struct {
	Issue             string              `json:"issue,omitempty"`
	Approach          string              `json:"approach,omitempty"`
	ExistingBehaviour string              `json:"existingBehaviour,omitempty"`
	Alternatives      string              `json:"alternatives,omitempty"`
	Tradeoffs         string              `json:"tradeoffs,omitempty"`
	Choice            string              `json:"choice,omitempty"`
	Verification      string              `json:"verification,omitempty"`
	Limitations       string              `json:"limitations,omitempty"`
	Excerpts          []SynthesizeExcerpt `json:"excerpts,omitempty"`
}

// SynthesizeExcerpt is one code excerpt under a narration section.
type SynthesizeExcerpt struct {
	Path string `json:"path"`
	Lang string `json:"lang,omitempty"`
	Code string `json:"code"`
}

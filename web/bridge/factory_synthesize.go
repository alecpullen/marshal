package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"
)

// factorySynthesizeMethod is the host-level ACP method that turns a factory
// worker's finished turn into the canonical FactoryReport (factory report
// synthesis, plan 1). web/ is standard-library-only and cannot import
// acpwire, so the method name and the wire shapes below are mirrored here; a
// field this forgets is absent from the request, never wrong.
const factorySynthesizeMethod = "host/synthesize_report"

// factoryHostSynthesizeCeiling mirrors the host's ceiling over one whole
// host/synthesize_report call (internal/acp hostSynthesizeTimeout): the host
// asks the provider again inside it, each attempt bounded at 90s.
const factoryHostSynthesizeCeiling = 5 * time.Minute

// factorySynthesizeTimeout bounds one host/synthesize_report call. It sits just
// above the host's own ceiling so a host-side timeout surfaces as the host's
// error rather than as this caller's deadline hiding it. It was 65s, under the
// host's old 60s bound; once the host's attempts grew to 90s inside a 5m
// ceiling, a slow answer was cut here before the host's first attempt could
// end, and every retry was cut the same way.
const factorySynthesizeTimeout = factoryHostSynthesizeCeiling + 10*time.Second

// The bounds a synthesis request carries. They are rune counts, so a message a
// provider tokenized into multi-byte characters is still cut at a character
// boundary and never mid-rune.
const (
	// factorySynthPlanMaxRunes caps the approved plan a synthesis request
	// carries: scope context without the whole document (8 KiB).
	factorySynthPlanMaxRunes = 8_192
	// factorySynthGitMaxRunes caps each local git read (4 KiB).
	factorySynthGitMaxRunes = 4_096
	// factorySynthTailMaxRunes caps the assistant messages a short final
	// message is completed with (24 KiB).
	factorySynthTailMaxRunes = 24_576
	// factorySynthFinalMaxRunes caps the turn's final message a synthesis
	// request carries. An overlong message keeps its head and tail with an
	// explicit notice in the middle, so the JSON-RPC frame stays safely
	// below acp.Server's 1 MiB line limit.
	factorySynthFinalMaxRunes = 65_536
	// factorySynthShortFinalRunes is the length below which a final message
	// is treated as a stub ("Done.") and the turn's own assistant messages
	// are added to the request.
	factorySynthShortFinalRunes = 200
	// factorySynthRecentMax is how many of those assistant messages are used.
	factorySynthRecentMax = 2
)

// factorySynthCapFinal bounds the turn's final message to the synthesis
// request. A message over the cap keeps its head and tail with a notice of
// what was omitted: the turn's conclusion is usually at its end.
func factorySynthCapFinal(text string) string {
	runes := []rune(text)
	if len(runes) <= factorySynthFinalMaxRunes {
		return text
	}
	head := factorySynthFinalMaxRunes / 2
	tail := factorySynthFinalMaxRunes - head
	omitted := len(runes) - factorySynthFinalMaxRunes
	return string(runes[:head]) +
		fmt.Sprintf("\n\n[%d characters of the final message omitted here]\n\n", omitted) +
		string(runes[len(runes)-tail:])
}

// factorySynthRequest is host/synthesize_report's params, as the bridge sends
// them. The machine-owned identifiers a report carries (operationId,
// continuationId, baseSha, headSha) are deliberately absent: the bridge stamps
// them, so the model can neither invent nor copy them from an earlier round.
type factorySynthRequest struct {
	Role                    string                 `json:"role"`
	TaskTitle               string                 `json:"taskTitle,omitempty"`
	Plan                    string                 `json:"plan,omitempty"`
	PlanSteps               []factorySynthPlanStep `json:"planSteps,omitempty"`
	FinalMessage            string                 `json:"finalMessage"`
	RecentAssistantMessages []string               `json:"recentAssistantMessages,omitempty"`
	// TurnError is why the worker's turn ended other than cleanly — its turn
	// error or the last stream error kept on the effect — so an incomplete
	// report can name the transport cause rather than a generic sentence. It is
	// omitted when the turn ended cleanly.
	TurnError     string                     `json:"turnError,omitempty"`
	GitContext    *factorySynthGitContext    `json:"gitContext,omitempty"`
	ReviewContext *factorySynthReviewContext `json:"reviewContext,omitempty"`
	Routing       json.RawMessage            `json:"routing,omitempty"`
	// Driver is the trusted Factory dispatch attribution for this synthesis
	// call: the item, approval, effect and the synthesis phase.
	Driver *UsageDriver `json:"driver,omitempty"`
	// OCRContext supplies the OCR evidence ids an assisted review may
	// adjudicate (factory OCR D5): the run id and the evidence ids the
	// reviewer prompt quoted. It is nil for every other review.
	OCRContext *factorySynthOCRContext `json:"ocrContext,omitempty"`
}

// factorySynthPlanStep is one step of the plan an implementer's report accounts
// for: the N of the plan's `## Task N` heading and its title.
type factorySynthPlanStep struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
}

// factorySynthOCRContext is what an assisted reviewer synthesis is told about
// the supplied OCR evidence: the run id and the evidence ids the prompt
// quoted. The synthesis may adjudicate only these ids.
type factorySynthOCRContext struct {
	RunID       string   `json:"runId"`
	EvidenceIDs []string `json:"evidenceIds,omitempty"`
}

// factorySynthUsage mirrors acpwire.SynthesizeUsage: what one synthesis call
// spent, measured at the provider send boundary.
type factorySynthUsage struct {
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

// factorySynthGitContext is the round's committed changes, between the round's
// base and its head. It grounds an implementer's narration in what was really
// committed rather than in what the turn says it did.
type factorySynthGitContext struct {
	BaseSHA  string `json:"baseSha,omitempty"`
	HeadSHA  string `json:"headSha,omitempty"`
	Commits  string `json:"commits,omitempty"`
	DiffStat string `json:"diffStat,omitempty"`
}

// factorySynthReviewContext is the round under review plus the findings earlier
// rounds of the same approval reported, so a re-reported finding keeps the
// title it was first given. RequiredAnswers names the earlier findings the
// repeat review must answer, by id (design D5).
type factorySynthReviewContext struct {
	BaseSHA         string   `json:"baseSha,omitempty"`
	HeadSHA         string   `json:"headSha,omitempty"`
	EarlierFindings []string `json:"earlierFindings,omitempty"`
	RequiredAnswers []string `json:"requiredAnswers,omitempty"`
}

// factorySynthResponse is host/synthesize_report's result: the canonical report
// fields, without the identifiers the caller stamps.
type factorySynthResponse struct {
	Outcome  string `json:"outcome"`
	Summary  string `json:"summary"`
	Question string `json:"question"`
	Reason   string `json:"reason"`
	// Choices are the ways forward a needs_input turn offered. The
	// synthesizer transcribes them from the worker's message, and the bridge
	// cleans them exactly as a parsed report's (factory-question-choices C1,
	// C2).
	Choices []FactoryChoice `json:"choices"`
	// PersonOnly says that only a person can decide the question the turn
	// asked: the synthesizer's reading of the turn's own sentence about who
	// can decide, transcribed exactly as the worker wrote it. Absent means the
	// turn would have proceeded on its recommendation (factory reliability
	// finding 9).
	PersonOnly *bool    `json:"personOnly"`
	Remaining  []string `json:"remaining"`
	// LeftForPerson is what the round could not do and left for a person, one
	// entry per step with what it needs, transcribed from the worker's own
	// report (design D4). It is cleaned exactly as a parsed report's is.
	LeftForPerson    []string              `json:"leftForPerson"`
	InputsAccessible *bool                 `json:"inputsAccessible"`
	Findings         []factorySynthFinding `json:"findings"`
	FindingAnswers   []FindingAnswer       `json:"findingAnswers"`
	// FindingResponses is an implementer's answer to each finding its repair
	// report was sent. It is empty on every other report.
	FindingResponses []FindingResponse `json:"findingResponses"`
	// OCRDispositions is a reviewer's adjudication of the supplied OCR
	// evidence in assisted mode (factory OCR D5). It is empty on every other
	// review.
	OCRDispositions []FactoryOCRDisposition `json:"ocrDispositions"`
	Narration       *factorySynthNarration  `json:"narration"`
	// RoundNote is what this round did and why, transcribed from the worker's
	// own report when it wrote one (design D7). It is optional metadata on a
	// later implementer round's report: a worker that wrote none leaves it
	// empty, and the bridge never invents one.
	RoundNote string `json:"roundNote"`
	// PlainSummary is what changed and what is left, in two plain sentences.
	PlainSummary string `json:"plainSummary"`
	// Steps is what the report says of each plan step, by number, each once.
	Steps []FactoryStepReport `json:"steps"`
	// PlanDifferences is what the report says about following the plan: nil
	// when the report does not say, empty when the plan was followed exactly.
	PlanDifferences []string `json:"planDifferences"`
	Model           string   `json:"model"`
	Attempts        int      `json:"attempts"`
	// Usage is what the synthesis call spent; absent from an older host, which
	// is reported as a gap rather than a zero cost.
	Usage *factorySynthUsage `json:"usage,omitempty"`
}

// factorySynthFinding is one reviewer finding as the synthesizer reported it.
type factorySynthFinding struct {
	Severity      string `json:"severity"`
	Title         string `json:"title"`
	Path          string `json:"path"`
	Line          int    `json:"line"`
	Body          string `json:"body"`
	OutsideRepair bool   `json:"outsideRepair"`
}

// factorySynthNarration is a completed implementer's account of the change.
type factorySynthNarration struct {
	Issue             string                `json:"issue"`
	Approach          string                `json:"approach"`
	ExistingBehaviour string                `json:"existingBehaviour"`
	Alternatives      string                `json:"alternatives"`
	Tradeoffs         string                `json:"tradeoffs"`
	Choice            string                `json:"choice"`
	Verification      string                `json:"verification"`
	Limitations       string                `json:"limitations"`
	Excerpts          []factorySynthExcerpt `json:"excerpts"`
}

// factorySynthExcerpt is one code excerpt under a narration section.
type factorySynthExcerpt struct {
	Path string `json:"path"`
	Lang string `json:"lang"`
	Code string `json:"code"`
}

// factoryReportSynthesizer is the optional seam a factory effects adapter
// offers when it can synthesize a report from a recovered turn's text. A
// controller whose adapter has none stays conservative: a recovered report that
// does not parse is simply not accepted.
type factoryReportSynthesizer interface {
	SynthesizeRecoveredReport(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, text string) (FactoryReport, string, error)
}

// SynthesizeRecoveredReport is the adapter's half of a recovered continuation's
// synthesis: the same seam a live turn uses, over the text a crash left behind.
func (f *factoryEffects) SynthesizeRecoveredReport(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, text string) (FactoryReport, string, error) {
	if f == nil || f.workers == nil {
		return FactoryReport{}, "", fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	return f.workers.synthesizeRecoveredReport(ctx, item, effect, worker, text)
}

// synthesizeRecoveredReport turns the final text a crash recovered into the
// canonical report. There is no turn stack to read, so the evidence is the text
// itself: a recovered turn that wrote its analysis in several messages is
// outside what the transcript proves, and the caller falls back to the
// conservative answer rather than guessing.
func (w *factoryWorkers) synthesizeRecoveredReport(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, text string) (FactoryReport, string, error) {
	report, _, event, err := w.synthesizeTurnReport(ctx, item, effect, worker, factoryTurnOutput{FinalMessage: text})
	return report, event, err
}

// factoryTurnOutput is what one finished turn contributes to synthesis: the new
// final node's identity and text, the turn it belongs to, and — when the final
// message is a stub — the turn's own assistant messages. TurnError is the
// transport stall the agent's loop recovered from mid-turn, read from the turn
// evidence rather than from the effect's settlement fields, which are written
// only after the turn returns. Recorded reports that the post-turn stack held a
// new final node: an empty TurnError on a recorded turn means the turn ended
// cleanly rather than that nothing is known about it.
type factoryTurnOutput struct {
	FinalID      string
	TurnID       string
	FinalMessage string
	Recent       []string
	TurnError    string
	Recorded     bool
}

// factoryTurnRecoveredError extracts the provider error from the system notice
// the agent loop added to the transcript when it salvaged a stalled stream
// mid-turn. It returns "" for any other message.
func factoryTurnRecoveredError(content string) string {
	for _, s := range []struct{ prefix, suffix string }{
		{"Recovered from a provider stream error mid-turn (", "); continuing with the response received so far."},
		{"Recovered the partial response received before the provider rejected a later attempt as too long (", "); continuing with it."},
	} {
		if rest, ok := strings.CutPrefix(content, s.prefix); ok {
			if body, ok := strings.CutSuffix(rest, s.suffix); ok {
				return strings.TrimSpace(body)
			}
		}
	}
	return ""
}

// factoryTurnEvidence extracts a turn's output from the post-turn stack: the
// new final node, and up to the last two non-empty assistant messages of the
// same turn when that final message is too short to be the work ("Done.").
//
// Only the same turn's messages are used: an earlier turn's analysis says
// nothing about what this turn did, and mixing them would let a previous
// round's words describe this one.
func factoryTurnEvidence(afterStack json.RawMessage, oldFinalID string) factoryTurnOutput {
	var tree struct {
		Nodes []struct {
			ID      string `json:"id"`
			Kind    string `json:"kind"`
			Parent  string `json:"parent"`
			Message *struct {
				Content string `json:"content"`
				Role    string `json:"role"`
			} `json:"message"`
			// Step carries a step node's narrations: what the worker
			// said between tool calls. Both native and external ACP
			// workers write intermediate assistant text here, never as
			// message nodes.
			Step *struct {
				Narration []string `json:"narration"`
			} `json:"step"`
		} `json:"nodes"`
	}
	if json.Unmarshal(afterStack, &tree) != nil {
		return factoryTurnOutput{}
	}
	// This turn's final node is the newest one in the post-turn stack, read
	// exactly as factoryFinal reads the pre-turn one. Anything older belongs to
	// an earlier round: a stack whose newest final is still the pre-turn one
	// proves this turn wrote none, and taking the one before it would describe
	// this turn — and, in Continue, stamp it with this continuation — using a
	// previous round's words. Repair rounds reuse the worker session, so a stack
	// holding several finals is normal.
	var out factoryTurnOutput
	for i := len(tree.Nodes) - 1; i >= 0; i-- {
		node := tree.Nodes[i]
		if node.Kind != "final" || node.ID == "" {
			continue
		}
		out.FinalID = node.ID
		if node.ID == oldFinalID {
			// No new final node this turn: nothing is carried, so the caller
			// rejects the turn instead of synthesizing an older report.
			return factoryTurnOutput{FinalID: out.FinalID}
		}
		out.TurnID = node.Parent
		out.Recorded = true
		if node.Message != nil {
			out.FinalMessage = node.Message.Content
		}
		break
	}
	if out.FinalID == "" {
		return out
	}
	// A stream stall the loop recovered from mid-turn is recorded as a system
	// notice in the same turn. Reading it here is what lets synthesis name the
	// transport cause: the effect's settlement fields are not written yet while
	// Execute is still running.
	for i := len(tree.Nodes) - 1; i >= 0; i-- {
		node := tree.Nodes[i]
		if node.Kind != "message" || node.Parent != out.TurnID || node.Message == nil || node.Message.Role != "system" {
			continue
		}
		if errText := factoryTurnRecoveredError(strings.TrimSpace(node.Message.Content)); errText != "" {
			out.TurnError = errText
			break
		}
	}
	if len([]rune(strings.TrimSpace(out.FinalMessage))) >= factorySynthShortFinalRunes {
		return out
	}
	// Walking backwards keeps the newest messages when the turn wrote more than
	// the request carries; they are reversed afterwards so the request reads in
	// the order the turn ran. Both shapes the stack projects assistant text in
	// are read: a message node, and a step node's narrations, which is what
	// every real turn writes between tool calls.
	var tail []string
	total := 0
	newestFirst := func(body string) bool {
		body = strings.TrimSpace(body)
		if body == "" {
			return true
		}
		if len(tail) >= factorySynthRecentMax {
			return false
		}
		room := factorySynthTailMaxRunes - total
		if room <= 0 {
			return false
		}
		if len([]rune(body)) > room {
			body = factoryCapRunes(body, room)
		}
		tail = append(tail, body)
		total += len([]rune(body))
		return len(tail) < factorySynthRecentMax && total < factorySynthTailMaxRunes
	}
	for i := len(tree.Nodes) - 1; i >= 0 && len(tail) < factorySynthRecentMax && total < factorySynthTailMaxRunes; i-- {
		node := tree.Nodes[i]
		if node.Parent != out.TurnID {
			continue
		}
		switch node.Kind {
		case "message":
			if node.Message == nil || node.Message.Role != "assistant" {
				continue
			}
			newestFirst(node.Message.Content)
		case "step":
			if node.Step == nil {
				continue
			}
			// A step's narrations are chronological, so walking them in
			// reverse keeps the newest first like the messages.
			for n := len(node.Step.Narration) - 1; n >= 0 && len(tail) < factorySynthRecentMax && total < factorySynthTailMaxRunes; n-- {
				newestFirst(node.Step.Narration[n])
			}
		}
	}
	for i, j := 0, len(tail)-1; i < j; i, j = i+1, j-1 {
		tail[i], tail[j] = tail[j], tail[i]
	}
	out.Recent = tail
	return out
}

// factoryCapRunes truncates s to at most max runes, so a capped value never
// ends mid-character.
func factoryCapRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}

// factorySynthInput is one approved input as a synthesis request carries it:
// capped at max runes and, when it had to be cut, followed by a line saying so.
//
// A cut that says nothing reads as the whole input, which is how a review's
// input pack came to end mid-sentence with no way to tell what was left out
// (design D5). The line names how much was shown, how much there was, and where
// the whole input is.
//
// The seed runs once, with the first approval's plan and spec (factory_git.go),
// so the checkout copy exists for revision 1 alone: naming it from a later
// revision would send a reader to the older plan its own seed wrote. The notice
// gates on the revision exactly as the prompt does (factorySourcePrompt), and a
// later revision says where the rest really is — the approval the turn ran
// under, which the seed never copied into the checkout.
func factorySynthInput(itemID, name string, revision uint64, text string, max int) string {
	runes := []rune(text)
	if max <= 0 || len(runes) <= max {
		return factoryCapRunes(text, max)
	}
	where := fmt.Sprintf("The whole input is at %s in your checkout.", factorySeedFilePath(itemID, name))
	if revision > 1 {
		where = fmt.Sprintf("The whole input is revision %d of this item's approved plan; the seed wrote no copy of it to the checkout.", revision)
	}
	return fmt.Sprintf("%s\n\n[This input was shortened: the first %d of %d characters are shown. %s]",
		string(runes[:max]), max, len(runes), where)
}

// synthesizeReport turns one finished turn into its canonical report: it builds
// the request from the item, the effect and the turn, asks the synthesizer, and
// validates and stamps the answer.
func (w *factoryWorkers) synthesizeReport(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, turn factoryTurnOutput) (FactoryReport, error) {
	report, _, err := w.synthesizeReportOn(ctx, item, effect, worker, turn, nil)
	return report, err
}

// synthesizeReportOn is synthesizeReport on one route: the item's own route
// when override is empty, and the given routing object otherwise. It also
// answers with the route that answered, so a caller can tell which model
// transcribed the turn.
func (w *factoryWorkers) synthesizeReportOn(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, turn factoryTurnOutput, override json.RawMessage) (FactoryReport, string, error) {
	call := w.synthesize
	if call == nil {
		call = w.fleet.synthesizeFactoryReport
	}
	req := w.factorySynthRequest(ctx, item, effect, worker, turn)
	if len(override) > 0 {
		// The same turn, on another route: nothing about the evidence
		// changes, only the model asked to transcribe it.
		req.Routing = override
	}
	res, err := call(ctx, req)
	if err != nil {
		// A control call that never answered — a timeout, a control-agent
		// restart, a transport failure or a provider rate limit — says
		// nothing about the turn's report: the outcome is uncertain, never a
		// permanent invalid result the controller would confirm.
		var unsupported ErrUnsupported
		if errors.As(err, &unsupported) {
			return FactoryReport{}, "", err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return FactoryReport{}, "", ctxErr
		}
		return FactoryReport{}, "", fmt.Errorf("%w: %w", ErrFactoryUncertain, err)
	}
	// Synthesis spend is charged to the item, effect and synthesis phase in
	// the ledger once, keyed by the call's durable usage id; a bridge without a
	// ledger, or an older host that sent no usage, records nothing.
	if w.fleet != nil {
		w.fleet.recordSynthesisUsage(item, effect, worker, res)
	}
	var required []string
	if worker.Role == "reviewer" {
		required = factoryReviewRequiredAnswerIDs(item, effect)
	} else {
		required = factoryRepairRequiredIDs(item, effect)
	}
	report, err := factoryReportFromSynthesisOCRWithPlanSteps(res, effect, worker.Role, req.TurnError, req.OCRContext, req.PlanSteps, required...)
	if err != nil {
		// The synthesizer answered, and the answer itself is unusable: that
		// is a semantic report failure, which another turn cannot repair.
		return FactoryReport{}, "", fmt.Errorf("%w: %w", ErrFactoryInvalidResult, err)
	}
	return report, factorySynthAnsweredRoute(res, req), nil
}

// factorySynthAnsweredRoute names the route that transcribed the turn: what
// the host reported as the model that answered, else the route the request
// named, else "-" when neither says one.
func factorySynthAnsweredRoute(res factorySynthResponse, req factorySynthRequest) string {
	if model := strings.TrimSpace(res.Model); model != "" {
		return model
	}
	if label := factoryRouteLabel(req.Routing); label != "-" {
		return label
	}
	return "-"
}

// synthesizeFactoryReport is the production synthesizer: one stateless request
// to the control agent, which resolves a provider from the user config and runs
// the synthesis engine.
//
// A bridge with no control agent to ask — a fleet built without a marshal
// binary and without an injected control child — answers ErrUnsupported, which
// is also what an older marshal binary answers: there is nothing to synthesize
// with, so the caller keeps the legacy JSON report path.
func (f *Fleet) synthesizeFactoryReport(ctx context.Context, req factorySynthRequest) (factorySynthResponse, error) {
	if f == nil || (f.newControl == nil && strings.TrimSpace(f.marshalBin) == "") {
		return factorySynthResponse{}, ErrUnsupported{Feature: "synthesize_report"}
	}
	params, err := factorySynthParams(req)
	if err != nil {
		return factorySynthResponse{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, factorySynthesizeTimeout)
	defer cancel()
	raw, err := f.controlCall(ctx, factorySynthesizeMethod, params, false)
	if err != nil {
		return factorySynthResponse{}, err
	}
	return decodeFactorySynthResponse(raw)
}

// decodeFactorySynthResponse decodes one host/synthesize_report answer as the
// control call returned it.
func decodeFactorySynthResponse(raw []byte) (factorySynthResponse, error) {
	var res factorySynthResponse
	if err := json.Unmarshal(raw, &res); err != nil {
		return factorySynthResponse{}, fmt.Errorf("decode host/synthesize_report result: %w", err)
	}
	return res, nil
}

// ResolveSynthesizedReportOCR decodes one host/synthesize_report answer (raw
// JSON, as the control call returned it) and resolves the reviewer's OCR
// adjudications against the report's retained findings (factory OCR D5). It is
// the bridge's half of the attribution boundary, exported so the host's
// synthesis normalization and the bridge's resolution can be exercised as one
// path across the boundary, not only each half.
func ResolveSynthesizedReportOCR(raw json.RawMessage, effect FactoryEffect, role, runID string, evidenceIDs []string, requiredAnswers ...string) (FactoryReport, error) {
	res, err := decodeFactorySynthResponse(raw)
	if err != nil {
		return FactoryReport{}, err
	}
	var ocr *factorySynthOCRContext
	if len(evidenceIDs) > 0 {
		ocr = &factorySynthOCRContext{RunID: runID, EvidenceIDs: evidenceIDs}
	}
	return factoryReportFromSynthesisOCR(res, effect, role, factoryEffectTurnError(effect), ocr, requiredAnswers...)
}

// factorySynthParams renders a request as the params object controlCall sends.
func factorySynthParams(req factorySynthRequest) (map[string]any, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	var params map[string]any
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, err
	}
	return params, nil
}

// factorySynthRequest assembles what the synthesizer is told. The plan is
// capped, git context grounds an implementer, and earlier findings keep a
// reviewer's re-reported titles. Routing is the item's implementer route with
// the implementer role named, for both roles: synthesis is transcription, and
// it runs on the tier the work item was approved to run on (decision D2).
// When the implementer route names an external agent there is no Marshal model
// to run on, so synthesis runs on the approval's reviewer route instead (D8).
func (w *factoryWorkers) factorySynthRequest(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, turn factoryTurnOutput) factorySynthRequest {
	req := factorySynthRequest{
		Role:                    worker.Role,
		Driver:                  factoryUsageDriver(item, effect, UsagePhaseSynthesis),
		TaskTitle:               item.Title,
		FinalMessage:            factorySynthCapFinal(turn.FinalMessage),
		TurnError:               factoryTurnErrorFor(turn, effect),
		RecentAssistantMessages: turn.Recent,
	}
	if approval, ok := factorySynthApprovalOf(item, effect); ok {
		req.Plan = factorySynthInput(item.ID, "plan.md", approval.Revision, approval.Plan, factorySynthPlanMaxRunes)
		if effect.Kind == "implement" {
			for _, step := range factoryPlanSteps(approval.Plan) {
				req.PlanSteps = append(req.PlanSteps, factorySynthPlanStep{Number: step.Number, Title: step.Title})
			}
		}
	} else if effect.Kind == "implement" {
		plan, _ := factoryItemPlan(item)
		for _, step := range factoryPlanSteps(plan) {
			req.PlanSteps = append(req.PlanSteps, factorySynthPlanStep{Number: step.Number, Title: step.Title})
		}
	}
	if approval, ok := factoryReportApprovalOf(item, effect); ok {
		req.Routing = factoryReportRouteWithPool(approval.Config, approval.ImplementerPoolRoutes)
	}
	if worker.Role == "reviewer" {
		req.ReviewContext = factorySynthReviewContextOf(item, effect)
		req.OCRContext = factorySynthOCRContextOf(item, effect)
	} else {
		req.GitContext = w.factorySynthGitContext(ctx, item, effect, worker)
	}
	return req
}

// factorySynthOCRContextOf answers the supplied OCR evidence an assisted
// review synthesis may adjudicate: the run id and the evidence ids the
// reviewer prompt quoted. Only a matching sanitized run from an assisted
// approval supplies ids; every other mode, role or unavailable run supplies
// none, so the synthesis invents no attribution.
func factorySynthOCRContextOf(item FactoryItem, effect FactoryEffect) *factorySynthOCRContext {
	if effect.Kind != "review" || !factoryOCRPromptAssisted(item, effect) {
		return nil
	}
	approval, ok := factoryOCRApprovalForEffect(item, effect)
	if !ok || approval.Config.OCR == nil {
		return nil
	}
	ocr := approval.Config.OCR
	round := factoryOCRRoundForEffect(item, effect)
	if round == nil || round.OCRRun == nil {
		return nil
	}
	base, head := effect.ExpectedBase, effect.ExpectedHead
	if base == "" {
		base = round.BaseSHA
	}
	if head == "" {
		head = round.HeadSHA
	}
	want := FactoryOCRRun{
		EffectID:         effect.ID,
		ApprovalRevision: approval.Revision,
		BaseSHA:          base,
		HeadSHA:          head,
		Profile:          ocr.Profile,
		Digest:           ocr.Digest,
	}
	run := round.OCRRun
	if !factoryOCRRunSameKey(*run, want) {
		return nil
	}
	if run.State != factoryOCRStateComplete && run.State != factoryOCRStatePartial {
		return nil
	}
	findings, _ := factoryOCREvidenceFindings(run)
	if len(findings) == 0 {
		return nil
	}
	ids := make([]string, 0, len(findings))
	for _, f := range findings {
		if id := strings.TrimSpace(f.ID); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	runID := strings.TrimSpace(run.RunID)
	if runID == "" {
		runID = "ocr-" + effect.ID
	}
	return &factorySynthOCRContext{RunID: runID, EvidenceIDs: ids}
}

// factorySynthApprovalOf is the approval whose plan a turn's report is
// transcribed against: the revision the effect carries, and the newest
// approval when the item holds no matching one. A turn that finishes after a
// re-approval is transcribed against the plan it actually ran with, not the
// newer approval's. The report's routes are factoryReportApprovalOf's, not
// this approval's.
func factorySynthApprovalOf(item FactoryItem, effect FactoryEffect) (FactoryApproval, bool) {
	if len(item.Approvals) == 0 {
		return FactoryApproval{}, false
	}
	if rev := effect.ApprovalRevision; rev > 0 {
		for _, approval := range item.Approvals {
			if approval.Revision == rev {
				return approval, true
			}
		}
	}
	return item.Approvals[len(item.Approvals)-1], true
}

// factorySynthReviewContextOf states the range under review and the findings
// earlier reviews of this approval reported, in the same "round N [severity]
// title (path) [id R/I]" shape the repair prompt renders them, plus the ids
// the repeat review must answer about (design D5).
func factorySynthReviewContextOf(item FactoryItem, effect FactoryEffect) *factorySynthReviewContext {
	out := &factorySynthReviewContext{BaseSHA: effect.ExpectedBase, HeadSHA: effect.ExpectedHead}
	evidence, ok := factoryRepairEvidenceOf(item, effect)
	if !ok {
		return out
	}
	findings := evidence.Findings
	if len(findings) > factoryRepairFindingsMax {
		findings = findings[len(findings)-factoryRepairFindingsMax:]
	}
	for _, earlier := range findings {
		line := fmt.Sprintf("round %d [%s] %s", earlier.Round, earlier.Finding.Severity, earlier.Finding.Title)
		if earlier.Finding.Path != "" {
			line += " (" + earlier.Finding.Path + ")"
		}
		line += " [id " + earlier.ID + "]"
		out.EarlierFindings = append(out.EarlierFindings, line)
	}
	for _, earlier := range factoryRepairRequiredAnswers(item, effect, evidence) {
		out.RequiredAnswers = append(out.RequiredAnswers, earlier.ID)
	}
	return out
}

// factorySynthGitContext reads the round's committed changes from the worker's
// retained checkout: the commits and the diffstat between the round's base and
// HEAD. It is best-effort: a round that answered needs_input before committing,
// or a checkout git cannot describe, simply omits the context rather than
// failing a turn whose report is otherwise sound.
func (w *factoryWorkers) factorySynthGitContext(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker) *factorySynthGitContext {
	if w == nil || w.fleet == nil || w.fleet.git == nil {
		return nil
	}
	base := effect.ExpectedBase
	if base == "" {
		base = item.BaseSHA
	}
	if base == "" {
		return nil
	}
	a, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok || a.Project == "" {
		return nil
	}
	head := effect.ExpectedHead
	if head == "" {
		head = "HEAD"
	}
	rng := base + ".." + head
	ctx, cancel := context.WithTimeout(ctx, factoryProgressTimeout)
	defer cancel()
	out := &factorySynthGitContext{BaseSHA: base}
	if head != "HEAD" {
		out.HeadSHA = head
	}
	if raw, err := w.fleet.git.runCtx(ctx, a.Project, Credential{}, "log", "--format=%h %s", rng); err == nil {
		out.Commits = factoryCapRunes(strings.TrimSpace(string(raw)), factorySynthGitMaxRunes)
	}
	if raw, err := w.fleet.git.runCtx(ctx, a.Project, Credential{}, "diff", "--stat", rng); err == nil {
		out.DiffStat = factoryCapRunes(strings.TrimSpace(string(raw)), factorySynthGitMaxRunes)
	}
	if out.Commits == "" && out.DiffStat == "" {
		return nil
	}
	return out
}

// factoryEffectTurnError is why the worker turn behind effect ended other than
// cleanly, as the effect's settlement fields kept it: the effect's outcome
// error (a failed turn) or the last stream stall cause recorded on the effect.
// It is "" when the effect keeps neither. A retry's dispatched effect still
// carries the previous attempt's StallCause, so a turn whose own evidence was
// read must not use this: factoryTurnErrorFor gates the fallback on the turn
// evidence being absent.
func factoryEffectTurnError(effect FactoryEffect) string {
	if effect.Outcome != nil {
		if text := strings.TrimSpace(effect.Outcome.Error); text != "" {
			return text
		}
	}
	return strings.TrimSpace(effect.StallCause)
}

// factoryTurnErrorFor names the worker turn's error for synthesis: the stall
// the turn evidence recorded, or "" when the turn's own evidence was read and
// reports a clean end. The evidence wins because the effect is still the
// dispatched record while Execute runs: its Outcome and StallCause are
// settlement fields, and on a retry the effect still carries the previous
// attempt's stall cause. Only when no new turn was recorded does it fall back
// to the effect's settlement error.
func factoryTurnErrorFor(turn factoryTurnOutput, effect FactoryEffect) string {
	if text := strings.TrimSpace(turn.TurnError); text != "" {
		return text
	}
	if turn.Recorded {
		return ""
	}
	return factoryEffectTurnError(effect)
}

// factoryReviewInputsQuestion is what a person is asked when a reviewer could
// not read an input its review needs. It is the same question a parsed report's
// inputsAccessible false produces, so a synthesized review asks it identically.
const factoryReviewInputsQuestion = "The reviewer could not read an input it needs to review this change. Should it review against what it can read (for example the plan alone), or can you make the input available?"

// factoryReportFromSynthesis turns a synthesized answer into the canonical
// report: it stamps the operation the model never sees, enforces the safety
// invariants, and validates the fields a downstream reader depends on. An
// incomplete answer is never coerced into a finished one, and a hand-back is
// never coerced into either.
func factoryReportFromSynthesis(res factorySynthResponse, effect FactoryEffect, role, turnError string, requiredAnswers ...string) (FactoryReport, error) {
	return factoryReportFromSynthesisWithPlanSteps(res, effect, role, turnError, nil, requiredAnswers...)
}

// factoryReportFromSynthesisWithPlanSteps is factoryReportFromSynthesis with
// the plan step list the request carried, so the plain summary and each step's
// state are kept under the same rules the host applies.
func factoryReportFromSynthesisWithPlanSteps(res factorySynthResponse, effect FactoryEffect, role, turnError string, planSteps []factorySynthPlanStep, requiredAnswers ...string) (FactoryReport, error) {
	report := FactoryReport{OperationID: effect.ID, Summary: res.Summary, Question: res.Question, Reason: res.Reason}
	switch res.Outcome {
	case "incomplete":
		reason := strings.TrimSpace(res.Reason)
		turnErr := strings.TrimSpace(turnError)
		if reason == "" {
			// An incomplete answer names why the turn did not finish; without
			// it the decision and the Studio's stop card can only show a
			// generic sentence. It is refused rather than substituted, and the
			// worker's own turn error is named beside the refusal.
			msg := "factory: synthesizer reported an incomplete turn without a reason"
			if turnErr != "" {
				msg = fmt.Sprintf("%s (the worker's turn ended: %s)", msg, turnErr)
			}
			return FactoryReport{}, errors.New(msg)
		}
		msg := fmt.Sprintf("factory: synthesizer reported an incomplete turn: %s", reason)
		if turnErr != "" && !strings.Contains(reason, turnErr) {
			// The worker's own turn error is the transport cause the person
			// needs: the decision and the stop card name it beside the
			// synthesizer's reason.
			msg = fmt.Sprintf("%s (the worker's turn ended: %s)", msg, turnErr)
		}
		return FactoryReport{}, errors.New(msg)
	case "partial":
		// A hand-back is an implementer's alone: a review is given or it is
		// not, and there is no half of one to resume. Its range is the bridge's
		// own fact too — the caller stamps the round's base and the head the
		// turn ended on, and the model never supplies either.
		if role != "implementer" || (effect.Kind != "" && effect.Kind != "implement") {
			return FactoryReport{}, fmt.Errorf("factory: a review or describe is never partial")
		}
		report.Outcome = "partial"
		report.BaseSHA, report.HeadSHA = effect.ExpectedBase, effect.ExpectedHead
		report.Remaining = factorySynthRemaining(res.Remaining)
	case "complete", "needs_input":
		report.Outcome = res.Outcome
	default:
		return FactoryReport{}, fmt.Errorf("factory: synthesized report outcome %q is not complete, needs_input, partial or incomplete", res.Outcome)
	}
	if report.Outcome == "needs_input" && (strings.TrimSpace(report.Question) == "" || strings.TrimSpace(report.Reason) == "") {
		return FactoryReport{}, fmt.Errorf("factory: needs_input requires question and reason")
	}
	if report.Outcome == "complete" && strings.TrimSpace(report.Summary) == "" {
		return FactoryReport{}, fmt.Errorf("factory: completed report requires summary")
	}
	if report.Outcome == "partial" {
		// A hand-back that does not say both what it finished and what is left
		// is not one: it would resume a worker with nothing to resume it on.
		if strings.TrimSpace(report.Summary) == "" {
			return FactoryReport{}, fmt.Errorf("factory: a partial report requires a summary of what it finished")
		}
		if len(report.Remaining) == 0 {
			return FactoryReport{}, fmt.Errorf("factory: a partial report requires a remaining list")
		}
	}
	// inputsAccessible is a reviewer's report of whether it could read every
	// input it needed. An implementer is never asked for it, so a synthesizer
	// that volunteers one cannot make an implementer's report claim it.
	if role == "reviewer" && res.InputsAccessible != nil {
		report.InputsAccessible = *res.InputsAccessible
	}
	switch role {
	case "reviewer":
		if report.Outcome == "complete" && res.InputsAccessible != nil && !*res.InputsAccessible {
			// A reviewer that says it could not read an input has not reviewed
			// the change. It is the question it is, exactly as a parsed report
			// turns it into one (factory_prompts.go's ParseFactoryReport).
			reason := strings.TrimSpace(res.Reason)
			if reason == "" {
				return FactoryReport{}, fmt.Errorf("factory: review reported inputsAccessible false without a reason naming the input it could not read")
			}
			report.Outcome, report.Reason, report.Question = "needs_input", reason, factoryReviewInputsQuestion
		}
		if report.Outcome == "complete" {
			if res.InputsAccessible == nil || !*res.InputsAccessible {
				return FactoryReport{}, fmt.Errorf("factory: review evidence incomplete or mismatched")
			}
			// The range is the bridge's fact, never the model's: it is stamped
			// from the effect, which is what the checkout is checked against
			// immediately afterwards.
			if effect.ExpectedBase == "" || effect.ExpectedHead == "" {
				return FactoryReport{}, fmt.Errorf("factory: review evidence incomplete or mismatched")
			}
			report.BaseSHA, report.HeadSHA = effect.ExpectedBase, effect.ExpectedHead
			kept, err := factorySynthFindings(res.Findings)
			if err != nil {
				return FactoryReport{}, err
			}
			report.Findings = kept
			answers, err := factorySynthFindingAnswers(res.FindingAnswers)
			if err != nil {
				return FactoryReport{}, err
			}
			if !factoryFindingAnswersComplete(answers, requiredAnswers) {
				return FactoryReport{}, fmt.Errorf("factory: review evidence incomplete or mismatched")
			}
			report.FindingAnswers = answers
		}
	case "implementer":
		if report.Outcome == "complete" {
			if res.Narration == nil {
				return FactoryReport{}, fmt.Errorf("factory: completed implementer report requires a narration")
			}
			narration := factorySynthNarrationOf(res.Narration)
			if strings.TrimSpace(narration.Issue) == "" {
				return FactoryReport{}, fmt.Errorf("factory: narration issue is required")
			}
			if strings.TrimSpace(narration.Approach) == "" {
				return FactoryReport{}, fmt.Errorf("factory: narration approach is required")
			}
			if err := validateFactoryNarration(narration); err != nil {
				return FactoryReport{}, err
			}
			report.Narration = narration
			report.RoundNote = strings.TrimSpace(res.RoundNote)
			if err := validateFactoryRoundNote(report.RoundNote); err != nil {
				return FactoryReport{}, err
			}
			report.FindingResponses = factorySynthFindingResponses(res.FindingResponses, requiredAnswers)
		}
	default:
		return FactoryReport{}, fmt.Errorf("factory: unknown worker role")
	}
	// A narration that arrives on a needs_input report is kept and validated
	// like any other, so an oversized one never reaches the store. A hand-back
	// carries none: its account of the work is the summary and its remaining
	// list, and nothing else the model volunteered belongs on the round.
	if report.Outcome != "partial" && report.Narration == nil && res.Narration != nil {
		narration := factorySynthNarrationOf(res.Narration)
		if err := validateFactoryNarration(narration); err != nil {
			return FactoryReport{}, err
		}
		report.Narration = narration
	}
	// A question's ways forward are the report's to carry, so the Studio can
	// draw them and the worker's next prompt can name the one taken
	// (factory-question-choices C1, C3, C5). The synthesizer transcribes them
	// from the worker's plain markdown, and they are cleaned here by exactly
	// the rules a parsed report's are, so a malformed list costs the buttons
	// and never the question.
	if report.Outcome == "needs_input" {
		report.Choices = factoryCleanChoices(res.Choices)
		// The flag travels with the choices it qualifies: with no list there is
		// nothing for the factory to take, so there is nothing for it to say.
		report.PersonOnly = len(report.Choices) > 0 && res.PersonOnly != nil && *res.PersonOnly
	}
	// The steps the round could not do are the report's whatever outcome it
	// finished with: they are what a person still has to do about the work, and
	// they never make a finished round a question (design D4).
	report.LeftForPerson = factoryCleanLeftForPerson(res.LeftForPerson)
	if role == "implementer" && (report.Outcome == "complete" || report.Outcome == "partial") {
		factoryApplyStepReport(&report, res, planSteps)
	}
	return report, nil
}

// factoryApplyStepReport copies an implementer report's plain summary and step
// states under the host's rules: the summary is trimmed to 500 runes, and a
// step is kept only when it is in the request's list, carries done or left, and
// does not repeat a number.
func factoryApplyStepReport(report *FactoryReport, res factorySynthResponse, planSteps []factorySynthPlanStep) {
	summary := strings.TrimSpace(res.PlainSummary)
	if runes := []rune(summary); len(runes) > 500 {
		summary = string(runes[:500])
	}
	report.PlainSummary = summary
	allowed := make(map[int]bool, len(planSteps))
	for _, step := range planSteps {
		allowed[step.Number] = true
	}
	seen := map[int]bool{}
	var steps []FactoryStepReport
	for _, step := range res.Steps {
		if step.Number <= 0 || !allowed[step.Number] || seen[step.Number] {
			continue
		}
		if step.State != "done" && step.State != "left" {
			continue
		}
		seen[step.Number] = true
		steps = append(steps, FactoryStepReport{Number: step.Number, State: step.State})
	}
	report.Steps = steps
	if res.PlanDifferences != nil {
		differences := []string{}
		for _, d := range res.PlanDifferences {
			if t := strings.TrimSpace(d); t != "" {
				differences = append(differences, t)
			}
		}
		report.PlanMatch = &FactoryPlanMatch{Differences: differences}
	}
}

// factoryReportFromSynthesisOCR is factoryReportFromSynthesis for a review
// whose synthesis was told which OCR evidence ids it may adjudicate (factory
// OCR D5). The dispositions are resolved only after the report's findings
// have been validated and retained, so a dropped empty nit never shifts a
// finding's index, and every finding keeps its own Marshal severity.
func factoryReportFromSynthesisOCR(res factorySynthResponse, effect FactoryEffect, role, turnError string, ocr *factorySynthOCRContext, requiredAnswers ...string) (FactoryReport, error) {
	return factoryReportFromSynthesisOCRWithPlanSteps(res, effect, role, turnError, ocr, nil, requiredAnswers...)
}

// factoryReportFromSynthesisOCRWithPlanSteps is factoryReportFromSynthesisOCR
// with the request's plan step list carried through.
func factoryReportFromSynthesisOCRWithPlanSteps(res factorySynthResponse, effect FactoryEffect, role, turnError string, ocr *factorySynthOCRContext, planSteps []factorySynthPlanStep, requiredAnswers ...string) (FactoryReport, error) {
	report, err := factoryReportFromSynthesisWithPlanSteps(res, effect, role, turnError, planSteps, requiredAnswers...)
	if err != nil {
		return FactoryReport{}, err
	}
	if role == "reviewer" && report.Outcome == "complete" && ocr != nil {
		mapping := factorySynthFindingMapping(res.Findings)
		report.OCRDispositions = factoryResolveOCRDispositions(res.OCRDispositions, ocr, report.Findings, mapping)
	}
	return report, nil
}

// factorySynthFindingMapping maps each 1-based position of the synthesized
// findings to its 1-based position among the retained report findings after
// validation, or 0 when validation dropped it (a nameless nit). It mirrors
// factorySynthFindings exactly and reads the same retained list the report
// keeps, so a disposition's finding reference resolves to the retained
// finding and never to a dropped nit or an earlier round's finding.
func factorySynthFindingMapping(findings []factorySynthFinding) map[int]int {
	mapping := make(map[int]int, len(findings))
	kept := 0
	for n, finding := range findings {
		title := finding.Title
		if strings.TrimSpace(title) == "" {
			title = factoryFindingTitleFromBody(finding.Body)
		}
		if title == "" {
			if finding.Severity == "nit" {
				mapping[n+1] = 0
				continue
			}
			return nil
		}
		switch finding.Severity {
		case "blocking", "should-fix", "nit":
		default:
			return nil
		}
		kept++
		mapping[n+1] = kept
	}
	return mapping
}

// factoryResolveOCRDispositions resolves a synthesizer's OCR adjudications
// against the retained report findings (factory OCR D5). Only a supplied
// evidence id is kept; confirmed and duplicate adjudications must reference a
// retained finding, and an unknown, malformed or conflicting link becomes
// visibly unverified. A supplied id with no adjudication is recorded as
// unverified rather than silently dropped, so every supplied evidence id stays
// visible. Findings and their grades are never changed, and OCR severity is
// never copied onto a finding.
func factoryResolveOCRDispositions(dispositions []FactoryOCRDisposition, ocr *factorySynthOCRContext, retained []ReviewFinding, mapping map[int]int) []FactoryOCRDisposition {
	if ocr == nil || len(ocr.EvidenceIDs) == 0 {
		return nil
	}
	runID := strings.TrimSpace(ocr.RunID)
	var order []string
	seen := map[string]bool{}
	for _, id := range ocr.EvidenceIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		if len(order) >= factoryOCRMaxFindings {
			break
		}
		seen[id] = true
		order = append(order, id)
	}
	if len(order) == 0 {
		return nil
	}
	allowed := map[string]bool{}
	for _, id := range order {
		allowed[id] = true
	}
	type resolvedEntry struct {
		disposition FactoryOCRDisposition
		conflict    bool
	}
	byID := map[string]*resolvedEntry{}
	for _, raw := range dispositions {
		d := FactoryOCRDisposition{
			RunID:      factorySynthRunID(raw.RunID),
			EvidenceID: strings.TrimSpace(raw.EvidenceID),
			Status:     strings.ToLower(strings.TrimSpace(raw.Status)),
			Reason:     strings.TrimSpace(raw.Reason),
			Finding:    raw.Finding,
		}
		if d.EvidenceID == "" || !allowed[d.EvidenceID] {
			// The synthesis may adjudicate only a supplied evidence id.
			continue
		}
		d.Reason, _ = factoryOCRClipString(d.Reason, factoryOCRMaxReasonBytes, false)
		if d.RunID == "" {
			d.RunID = runID
		}
		if runID != "" && d.RunID != runID {
			d.Status = "unverified"
			d.Finding = 0
		}
		switch d.Status {
		case "confirmed", "duplicate", "dismissed", "unverified":
		default:
			d.Status = "unverified"
			d.Finding = 0
		}
		if d.Status == "dismissed" || d.Status == "unverified" {
			d.Finding = 0
		} else {
			retainedIndex, ok := mapping[d.Finding]
			if d.Finding <= 0 || !ok || retainedIndex <= 0 || retainedIndex > len(retained) {
				// A confirmed or duplicate adjudication must reference a
				// retained finding of this report.
				d.Status = "unverified"
				d.Finding = 0
			} else {
				d.Finding = retainedIndex
			}
		}
		existing, ok := byID[d.EvidenceID]
		if !ok {
			byID[d.EvidenceID] = &resolvedEntry{disposition: d}
			continue
		}
		if existing.disposition.RunID == d.RunID && existing.disposition.Status == d.Status &&
			existing.disposition.Reason == d.Reason && existing.disposition.Finding == d.Finding {
			continue
		}
		// Two different adjudications of one evidence id conflict: the id is
		// visibly unverified rather than attributed either way.
		existing.conflict = true
		existing.disposition.Status = "unverified"
		existing.disposition.Finding = 0
	}
	out := make([]FactoryOCRDisposition, 0, len(order))
	for _, id := range order {
		if entry, ok := byID[id]; ok {
			d := entry.disposition
			if entry.conflict {
				d.Status = "unverified"
				d.Finding = 0
			}
			out = append(out, d)
			continue
		}
		out = append(out, FactoryOCRDisposition{
			RunID: runID, EvidenceID: id, Status: "unverified", Reason: "no disposition recorded",
		})
	}
	return out
}

// factorySynthRunID sanitizes a model-written run id for an OCR disposition:
// it is clipped to the OCR run id bound and made single-line, so a model can
// never persist an unbounded or multi-line string as the run a disposition
// attributes its evidence to.
func factorySynthRunID(raw string) string {
	clipped, _ := factoryOCRClipString(strings.TrimSpace(raw), factoryOCRMaxRunIDBytes, false)
	return strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\t', '\r':
			return ' '
		}
		return r
	}, clipped)
}

// factorySynthRemaining normalizes a hand-back's remaining list: each entry is
// trimmed, and an entry that says nothing is dropped. An entry is one piece of
// plan work in the turn's own words, so blank padding is not work.
func factorySynthRemaining(remaining []string) []string {
	var kept []string
	for _, item := range remaining {
		if item = strings.TrimSpace(item); item != "" {
			kept = append(kept, item)
		}
	}
	return kept
}

// factoryOwnStepNames are the factory's own steps after a turn. An entry is
// only dropped when it names one of them.
var factoryOwnStepNames = factoryWordSet("push pushes pushing pushed pr prs pull ci review reviews reviewing")

// factoryOwnStepWords are the only words an entry about nothing but the
// factory's own steps is made of, the names included.
var factoryOwnStepWords = factoryWordSet("push pushes pushing pushed pr prs pull ci review reviews reviewing " +
	"a after all and any are as be branch by checks delivery do done every factory factorys for from happen happens in " +
	"instructed is it its itself left needs of on open opening or own part perform performed performs remain remaining remains " +
	"report request requests resulting round run running runs s side step steps still take taken that the then these they this " +
	"those to turn turns wait waiting will with work")

// factoryWordSet is the set of the words in words, which are parted by spaces.
func factoryWordSet(words string) map[string]bool {
	out := map[string]bool{}
	for _, word := range strings.Split(words, " ") {
		if word != "" {
			out[word] = true
		}
	}
	return out
}

// factoryOwnStep reports whether entry is about the factory's own steps and
// nothing else: every word is in factoryOwnStepWords and one is in
// factoryOwnStepNames. A word it does not know makes it false, so an entry that
// names a tag, a token, a device or a file is always kept.
func factoryOwnStep(entry string) bool {
	lowered := strings.ToLower(entry)
	lowered = strings.NewReplacer("'", "", "’", "", "`", "").Replace(lowered)
	words := strings.FieldsFunc(lowered, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if len(words) == 0 {
		return false
	}
	named := false
	for _, word := range words {
		if !factoryOwnStepWords[word] {
			return false
		}
		if factoryOwnStepNames[word] {
			named = true
		}
	}
	return named
}

// factoryCleanLeftForPerson normalizes the steps one round leaves for a person
// (design D4). An entry about nothing but the factory's own steps is skipped
// before the repeat check, an entry is trimmed and its inner spacing collapsed,
// an entry that says nothing is dropped, and an entry repeating one already
// kept — ignoring case and spacing — is not carried twice, because two wordings
// of one step would read on the item and in the pull request as two steps. The
// order the worker gave is kept: it is the order it expects the person to work
// in.
func factoryCleanLeftForPerson(left []string) []string {
	var kept []string
	seen := make(map[string]bool, len(left))
	for _, entry := range left {
		entry = strings.Join(strings.Fields(entry), " ")
		if entry == "" || factoryOwnStep(entry) {
			continue
		}
		key := strings.ToLower(entry)
		if seen[key] {
			continue
		}
		seen[key] = true
		kept = append(kept, entry)
	}
	return kept
}

// factorySynthFindings normalizes a reviewer's synthesized findings with the
// same rules a parsed report gets: a finding with no title takes one from its
// body, a nameless nit is dropped, and a nameless blocking or should-fix
// finding — or one with an unknown severity — rejects the report, because
// dropping it would let the change pass unreviewed.
func factorySynthFindings(findings []factorySynthFinding) ([]ReviewFinding, error) {
	kept := make([]ReviewFinding, 0, len(findings))
	for _, finding := range findings {
		out := ReviewFinding{Severity: finding.Severity, Title: finding.Title, Path: finding.Path, Line: finding.Line, Body: finding.Body, OutsideRepair: finding.OutsideRepair}
		if strings.TrimSpace(out.Title) == "" {
			out.Title = factoryFindingTitleFromBody(out.Body)
		}
		if out.Title == "" {
			if out.Severity == "nit" {
				continue
			}
			return nil, fmt.Errorf("factory: review finding requires title")
		}
		switch out.Severity {
		case "blocking", "should-fix", "nit":
		default:
			return nil, fmt.Errorf("factory: invalid review finding severity")
		}
		kept = append(kept, out)
	}
	return kept, nil
}

// factorySynthFindingResponses normalizes an implementer's synthesized finding
// responses: the id is trimmed, an entry whose status is not fixed, disputed,
// deferred or unanswered is dropped, a repeated id keeps its first answer, and
// every required id the report did not mention is recorded as unanswered, so a
// required finding is never silently left without an answer.
func factorySynthFindingResponses(responses []FindingResponse, required []string) []FindingResponse {
	seen := make(map[string]bool, len(responses))
	kept := make([]FindingResponse, 0, len(responses)+len(required))
	for _, response := range responses {
		id := strings.TrimSpace(response.ID)
		if id == "" || seen[id] {
			continue
		}
		status := strings.TrimSpace(response.Status)
		switch status {
		case "fixed", "disputed", "deferred", "unanswered":
		default:
			continue
		}
		seen[id] = true
		kept = append(kept, FindingResponse{ID: id, Status: status, Where: strings.TrimSpace(response.Where), Reason: strings.TrimSpace(response.Reason)})
	}
	for _, id := range required {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		kept = append(kept, FindingResponse{ID: id, Status: "unanswered"})
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// factorySynthFindingAnswers normalizes a synthesized repeat review's answers
// about earlier findings: the id is trimmed, an answer with no id is dropped
// because it names nothing a check can match, and an id the answer lists twice
// with conflicting fixed values is refused — the same finding cannot be both
// fixed and not fixed, and guessing which answer was meant would report a
// verdict the reviewer never gave.
func factorySynthFindingAnswers(answers []FindingAnswer) ([]FindingAnswer, error) {
	var kept []FindingAnswer
	fixed := make(map[string]bool, len(answers))
	for _, answer := range answers {
		id := strings.TrimSpace(answer.ID)
		if id == "" {
			continue
		}
		verdict := strings.TrimSpace(answer.Verdict)
		switch verdict {
		case "", "accepted", "rejected", factoryVerdictUnanswered:
		default:
			return nil, fmt.Errorf("factory: finding answers verdict %q is not accepted, rejected or unanswered", verdict)
		}
		if answer.Fixed && verdict == factoryVerdictUnanswered {
			return nil, fmt.Errorf("factory: finding answers list %q as fixed and unanswered", id)
		}
		reason := strings.TrimSpace(answer.Reason)
		if prev, ok := fixed[id]; ok {
			if prev != answer.Fixed {
				return nil, fmt.Errorf("factory: finding answers list %q with conflicting fixed values", id)
			}
			continue
		}
		fixed[id] = answer.Fixed
		kept = append(kept, FindingAnswer{ID: id, Fixed: answer.Fixed || verdict == "accepted", Verdict: verdict, Reason: reason})
	}
	return kept, nil
}

// factorySynthNarrationOf converts a synthesized narration to the narration the
// report carries.
func factorySynthNarrationOf(n *factorySynthNarration) *FactoryNarration {
	out := &FactoryNarration{
		Issue:             n.Issue,
		Approach:          n.Approach,
		ExistingBehaviour: n.ExistingBehaviour,
		Alternatives:      n.Alternatives,
		Tradeoffs:         n.Tradeoffs,
		Choice:            n.Choice,
		Verification:      n.Verification,
		Limitations:       n.Limitations,
	}
	for _, excerpt := range n.Excerpts {
		out.Excerpts = append(out.Excerpts, FactoryExcerpt{Path: excerpt.Path, Lang: excerpt.Lang, Code: excerpt.Code})
	}
	return out
}

// factoryResolvedReport is one finished turn's report and where it came from.
// A synthesized report is the canonical path; a parsed one is the legacy
// fallback the bridge keeps for an older control agent.
type factoryResolvedReport struct {
	Report      FactoryReport
	Turn        factoryTurnOutput
	Synthesized bool
	// Route names the route that transcribed the turn, so a report from the
	// fallback route can be told from one the item's own route answered.
	Route string
	// ReportEvent is the report_model history message when a later approved
	// model wrote the report, or "" when the first choice did.
	ReportEvent string
}

// factoryResolveReportRetries bounds how many more times one finished turn's
// report is synthesized after a transient failure on the same evidence. The
// work is already done and committed; only the read of its report was lost,
// so it is the factory's to ask again rather than a person's to re-run.
const factoryResolveReportRetries = 2

// factoryResolveReportBackoffMin and Max bound the wait before asking again,
// in the same style as the factory's other backoffs: a dropped connection or
// a control-agent restart needs a moment to come back, and retrying the same
// failure immediately only spends another request.
const (
	factoryResolveReportBackoffMin = time.Second
	factoryResolveReportBackoffMax = 3 * time.Second
)

// factoryResolveReportBackoff is the wait before the nth retry (1-based).
func factoryResolveReportBackoff(n int) time.Duration {
	d := factoryResolveReportBackoffMin
	for k := 1; k < n && d < factoryResolveReportBackoffMax; k++ {
		d *= 2
	}
	if d > factoryResolveReportBackoffMax {
		d = factoryResolveReportBackoffMax
	}
	return d
}

// factoryResolveReportWait waits d, or returns early with the context's error.
// A wait is the caller's to end: a cancelled or superseded turn is yielding
// and never waits a retry's backoff out.
func factoryResolveReportWait(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// synthesizeTurnReport is one finished turn's report, asked of each approved
// model in turn: the implementer's approved pool or route, the reviewer's,
// then the follow-up reviewer's.
//
// A provider limit ("no usage left", "too many requests") moves to the next
// model at once. Another transient failure — a dropped or cut stream, a
// provider that never answered — is asked again on the same model, as before,
// but only for the first route; each later route is asked once. A semantic
// rejection, ErrUnsupported and a cancelled context end the walk as they did.
// When no approved model can write the report, the error is a
// factoryReportUnreadError carrying the sentence a person reads.
func (w *factoryWorkers) synthesizeTurnReport(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, turn factoryTurnOutput) (FactoryReport, string, string, error) {
	var routes []json.RawMessage
	if approval, ok := factoryReportApprovalOf(item, effect); ok {
		routes = factoryReportRoutes(approval)
	}
	if len(routes) == 0 {
		// No approved Marshal model: the host's own default answers, as before.
		routes = []json.RawMessage{nil}
	}
	var tried []factoryReportTry
	var lastErr error
	for i, route := range routes {
		attempts := 1
		if i == 0 {
			attempts += factoryResolveReportRetries
		}
		for attempt := 1; attempt <= attempts; attempt++ {
			if attempt > 1 {
				if werr := factoryResolveReportWait(ctx, w.resolveReportBackoff(attempt-1)); werr != nil {
					return FactoryReport{}, "", "", werr
				}
			}
			report, gotRoute, err := w.synthesizeReportOn(ctx, item, effect, worker, turn, route)
			if err == nil {
				return report, gotRoute, factoryReportModelEvent(gotRoute, tried), nil
			}
			var unsupported ErrUnsupported
			if errors.As(err, &unsupported) {
				// An older control agent, or a bridge with no control agent at
				// all: the caller falls back to the legacy JSON report, which
				// another attempt changes nothing about.
				return FactoryReport{}, "", "", err
			}
			if ctx.Err() != nil || !errors.Is(err, ErrFactoryUncertain) {
				// Cancellation, a semantic rejection and anything else Core 1
				// classified are answered as they are.
				return FactoryReport{}, "", "", err
			}
			lastErr = err
			_, limited := factoryReportLimited(err)
			if limited {
				if len(route) > 0 {
					tried = append(tried, factoryReportTry{Model: factoryReportRouteName(route), Limited: true})
				}
				break
			}
			if attempt == attempts && len(route) > 0 {
				tried = append(tried, factoryReportTry{Model: factoryReportRouteName(route)})
			}
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("%w: no route answered the report", ErrFactoryUncertain)
	}
	// The person reads only the plain sentence above (R5); the provider's own
	// refusal may name an account, so it is kept in the daemon's log alone.
	slog.Default().Warn("webbridge: factory report not written by an approved model",
		"item", item.ID, "effect", effect.ID, "role", worker.Role, "err", lastErr)
	return FactoryReport{}, "", "", &factoryReportUnreadError{Role: worker.Role, Tried: tried, Err: lastErr}
}

// factoryServiceRouteModel is the model a worker route names, read through the
// same worker-route rules a dispatch uses so a preset-era route resolves the
// way it would have run.
func factoryServiceRouteModel(route json.RawMessage, role string) string {
	resolved := factoryWorkerRoute(route, role)
	if len(resolved) == 0 {
		return ""
	}
	var read factoryRouteRead
	if json.Unmarshal(resolved, &read) != nil {
		return ""
	}
	return strings.TrimSpace(read.Model)
}

// resolveTurnReport turns the turn a worker just ran into its report. A turn
// that produced nothing new is rejected outright; otherwise the report is
// synthesized, and an ErrUnsupported answer — an older control agent, or a
// bridge with no control agent at all — falls back to the legacy JSON report the
// worker used to write.
func (w *factoryWorkers) resolveTurnReport(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, afterStack json.RawMessage, oldFinalID string) (factoryResolvedReport, error) {
	if err := ctx.Err(); err != nil {
		// A cancelled or expired turn context is the caller yielding, not a
		// report failure: the turn stays re-synthesizable.
		return factoryResolvedReport{}, err
	}
	turn := factoryTurnEvidence(afterStack, oldFinalID)
	if turn.FinalID == "" || turn.FinalID == oldFinalID {
		return factoryResolvedReport{}, fmt.Errorf("%w: no new final report in turn", ErrFactoryInvalidResult)
	}
	if strings.TrimSpace(turn.FinalMessage) == "" && len(turn.Recent) == 0 {
		return factoryResolvedReport{}, fmt.Errorf("%w: no new final report in turn", ErrFactoryInvalidResult)
	}
	report, route, event, err := w.synthesizeTurnReport(ctx, item, effect, worker, turn)
	if err == nil {
		return factoryResolvedReport{Report: report, Turn: turn, Synthesized: true, Route: route, ReportEvent: event}, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		// A cancelled or expired turn context is the caller yielding, not a
		// report failure: the turn stays re-synthesizable.
		return factoryResolvedReport{}, ctxErr
	}
	var unsupported ErrUnsupported
	if !errors.As(err, &unsupported) {
		// synthesizeReport already classified the failure: a semantic report
		// error keeps ErrFactoryInvalidResult, and a transport, timeout or
		// control-agent failure keeps ErrFactoryUncertain, so a transient
		// interruption never permanently fails a completed turn.
		return factoryResolvedReport{}, err
	}
	parsed, perr := parseFactoryReport(turn.FinalMessage, effect.ID, worker.Role, effect.Kind, effect.ExpectedBase, effect.ExpectedHead, factoryReviewRequiredAnswerIDs(item, effect))
	if perr != nil {
		return factoryResolvedReport{}, fmt.Errorf("%w: %v", ErrFactoryInvalidResult, perr)
	}
	return factoryResolvedReport{Report: parsed, Turn: turn}, nil
}

// resolveReport is resolveTurnReport for a caller that only needs the report.
func (w *factoryWorkers) resolveReport(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, afterStack json.RawMessage, oldFinalID string) (FactoryReport, error) {
	resolved, err := w.resolveTurnReport(ctx, item, effect, worker, afterStack, oldFinalID)
	return resolved.Report, err
}

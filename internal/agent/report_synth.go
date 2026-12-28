package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"marshal/internal/acpwire"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/schema"
)

// Factory report synthesis turns a factory worker's finished turn — plain
// markdown an implementer or reviewer wrote — into the canonical report the
// bridge stores, without asking the working model to serialize JSON at the end
// of a long tool loop. The worker keeps doing engineering; this call does the
// serialization.
//
// The engine is deliberately stateless: it takes a provider and a model, sends
// one small conversation (plus at most one repair turn), and answers with the
// report fields alone. The identifiers a report carries — operationId,
// continuationId, baseSha, headSha — are stamped by the caller, so nothing the
// model writes can invent or resurrect them.

// The bounds synthesized narration is clamped to. They mirror the bridge's
// factoryNarrationMax* validation, tightened: the synthesizer clamps rather
// than fails, so a verdict is never lost to verbosity (design D8). A tighter
// bound here always passes the bridge's own check.
const (
	// synthesizeMaxSectionRunes bounds each narration section.
	synthesizeMaxSectionRunes = 8_000
	// synthesizeMaxExcerptRunes bounds one excerpt's code.
	synthesizeMaxExcerptRunes = 4_000
	// synthesizeMaxExcerpts bounds how many excerpts one narration carries.
	synthesizeMaxExcerpts = 6
	// synthesizeMaxTotalRunes bounds the whole narration.
	synthesizeMaxTotalRunes = 24_000
	// synthesizeMaxPathRunes bounds one excerpt's path.
	synthesizeMaxPathRunes = 260
	// synthesizeMaxLangRunes bounds one excerpt's language tag.
	synthesizeMaxLangRunes = 32
	// synthesizeMaxAttempts is the whole budget: the first attempt and one
	// bounded repair retry.
	synthesizeMaxAttempts = 2
	// synthesizeAttemptTimeout bounds one synthesis attempt. A model writing a
	// ~10 KB report can be slow, and the whole call's ceiling used to cut it
	// off mid-stream, which surfaced as a stream that ended without a
	// completion signal rather than as the deadline it was.
	synthesizeAttemptTimeout = 90 * time.Second
	// synthesizeMaxTransientRetries bounds how many times one attempt's answer
	// is asked again after a transient failure: a dropped or interrupted
	// stream, a provider rate limit or 5xx, a connection reset. A transient
	// retry spends no repair attempt and appends nothing to the conversation.
	synthesizeMaxTransientRetries = 2
	// synthesizeFindingTitleMaxRunes bounds a title derived from a finding's
	// body, the ellipsis included.
	synthesizeFindingTitleMaxRunes = 80
	// synthesizeMaxChoices bounds how many ways forward one question carries.
	// It mirrors the bridge's own factoryChoiceMax: the caller keeps the first
	// few anyway, and a bound here keeps a runaway answer small.
	synthesizeMaxChoices = 4
	// synthesizeMaxOCRDispositions bounds how many OCR evidence ids one
	// assisted review adjudicates; it mirrors the bridge's bound of 40.
	synthesizeMaxOCRDispositions = 40
	// synthesizeMaxOCRReasonRunes bounds one disposition's reason.
	synthesizeMaxOCRReasonRunes = 512
	// synthesizeRepairAssistantMaxRunes bounds the assistant text echoed back
	// into the repair turn when the rejected answer carried no extractable JSON
	// object: the model still needs to see what it said, without an unbounded
	// copy of its whole output.
	synthesizeRepairAssistantMaxRunes = 8_000
	// synthesizeToolName is the synthetic tool a Tier 2 provider is required to
	// call, for backends that ignore ResponseFormat but honour ToolChoice.
	synthesizeToolName = "emit_factory_report"
)

// synthesizeImplementerSchema is the implementer's structured-output schema.
//
// Every property is required and additionalProperties is false because that is
// what a strict json_schema (OpenAI, Codex) demands; a field the turn has
// nothing for is simply an empty string, and the post-parse validation decides
// what the outcome actually needs.
const synthesizeImplementerSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["outcome", "summary", "question", "reason", "choices", "personOnly", "remaining", "leftForPerson", "narration", "roundNote", "findingResponses", "plainSummary", "steps", "planDifferences"],
  "properties": {
    "outcome": {"type": "string", "enum": ["complete", "needs_input", "incomplete", "partial"]},
    "summary": {"type": "string"},
    "question": {"type": "string"},
    "reason": {"type": "string", "description": "Why the turn did not finish; required when outcome is incomplete or needs_input."},
    "roundNote": {"type": "string"},
    "plainSummary": {"type": "string"},
    "planDifferences": {"type": "array", "items": {"type": "string"}},
    "steps": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["number", "state"],
        "properties": {
          "number": {"type": "integer"},
          "state": {"type": "string", "enum": ["done", "left"]}
        }
      }
    },
    "findingResponses": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["id", "status", "where", "reason"],
        "properties": {
          "id": {"type": "string"},
          "status": {"type": "string", "enum": ["fixed", "disputed", "deferred", "unanswered"]},
          "where": {"type": "string"},
          "reason": {"type": "string"}
        }
      }
    },
    "choices": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["label", "detail", "recommended"],
        "properties": {
          "label": {"type": "string"},
          "detail": {"type": "string"},
          "recommended": {"type": "boolean"}
        }
      }
    },
    "personOnly": {"type": "boolean"},
    "remaining": {"type": "array", "items": {"type": "string"}},
    "leftForPerson": {"type": "array", "items": {"type": "string"}},
    "narration": {
      "type": "object",
      "additionalProperties": false,
      "required": ["issue", "approach", "existingBehaviour", "alternatives", "tradeoffs", "choice", "verification", "limitations", "excerpts"],
      "properties": {
        "issue": {"type": "string"},
        "approach": {"type": "string"},
        "existingBehaviour": {"type": "string"},
        "alternatives": {"type": "string"},
        "tradeoffs": {"type": "string"},
        "choice": {"type": "string"},
        "verification": {"type": "string"},
        "limitations": {"type": "string"},
        "excerpts": {
          "type": "array",
          "items": {
            "type": "object",
            "additionalProperties": false,
            "required": ["path", "lang", "code"],
            "properties": {
              "path": {"type": "string"},
              "lang": {"type": "string"},
              "code": {"type": "string"}
            }
          }
        }
      }
    }
  }
}`

// synthesizeReviewerSchema is the reviewer's structured-output schema. It
// never asks for a narration, so a review can never be mistaken for an
// implementation's write-up.
//
// findingCounts sits directly after outcome and before summary because the
// order matters: a model that writes in schema order commits to the finding
// counts before it lists the findings, which is what keeps a long list from
// being dropped.
const synthesizeReviewerSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["outcome", "findingCounts", "summary", "question", "reason", "choices", "personOnly", "inputsAccessible", "findings", "noFindingsReason", "findingAnswers", "ocrDispositions"],
  "properties": {
    "outcome": {"type": "string", "enum": ["complete", "needs_input", "incomplete"]},
    "findingCounts": {
      "type": "object",
      "additionalProperties": false,
      "required": ["blocking", "shouldFix", "nit"],
      "properties": {
        "blocking": {"type": "integer"},
        "shouldFix": {"type": "integer"},
        "nit": {"type": "integer"}
      }
    },
    "summary": {"type": "string"},
    "question": {"type": "string"},
    "reason": {"type": "string", "description": "Why the turn did not finish; required when outcome is incomplete or needs_input."},
    "choices": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["label", "detail", "recommended"],
        "properties": {
          "label": {"type": "string"},
          "detail": {"type": "string"},
          "recommended": {"type": "boolean"}
        }
      }
    },
    "personOnly": {"type": "boolean"},
    "inputsAccessible": {"type": "boolean"},
    "findings": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["severity", "title", "path", "line", "body", "outsideRepair"],
        "properties": {
          "severity": {"type": "string", "enum": ["blocking", "should-fix", "nit"]},
          "title": {"type": "string"},
          "path": {"type": "string"},
          "line": {"type": "integer"},
          "body": {"type": "string"},
          "outsideRepair": {"type": "boolean"}
        }
      }
    },
    "noFindingsReason": {"type": "string"},
    "findingAnswers": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["id", "fixed", "verdict", "reason"],
        "properties": {
          "id": {"type": "string"},
          "fixed": {"type": "boolean"},
          "verdict": {"type": "string", "enum": ["", "accepted", "rejected", "unanswered"]},
          "reason": {"type": "string"}
        }
      }
    },
    "ocrDispositions": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["runId", "evidenceId", "status", "reason", "finding"],
        "properties": {
          "runId": {"type": "string"},
          "evidenceId": {"type": "string"},
          "status": {"type": "string", "enum": ["confirmed", "duplicate", "dismissed", "unverified"]},
          "reason": {"type": "string"},
          "finding": {"type": "integer", "minimum": 0}
        }
      }
    }
  }
}`

// SynthesizeFactoryReport turns one finished factory turn into the report
// fields the caller stamps and stores.
//
// It validates the request, picks the strongest structured-output mechanism
// the provider actually honours, drains one streaming answer, and normalizes
// and semantically validates the result. A failure to parse or validate gets
// exactly one repair turn that names the error; if that fails too, the error
// is returned and the caller decides what the turn is worth.
func SynthesizeFactoryReport(ctx context.Context, p provider.Provider, model string, params acpwire.SynthesizeReportParams, opts ...SynthesizeOptions) (acpwire.SynthesizeReportResult, error) {
	if p == nil {
		return acpwire.SynthesizeReportResult{}, errors.New("report synthesis: no provider")
	}
	if strings.TrimSpace(model) == "" {
		return acpwire.SynthesizeReportResult{}, errors.New("report synthesis: no model")
	}
	role := strings.TrimSpace(params.Role)
	if role != acpwire.SynthesizeRoleImplementer && role != acpwire.SynthesizeRoleReviewer {
		return acpwire.SynthesizeReportResult{}, fmt.Errorf("report synthesis: unknown role %q", params.Role)
	}
	if !synthesizeHasTurnOutput(params) {
		return acpwire.SynthesizeReportResult{}, errors.New("report synthesis: the turn has no output to synthesize")
	}
	var options SynthesizeOptions
	if len(opts) > 0 {
		options = opts[0]
	}

	roleSchema := synthesizeRoleSchema(role)
	conv := []schema.ChatMessage{
		{Role: acpwire.RoleSystem, Content: synthesizeSystemPrompt(role)},
		{Role: acpwire.RoleUser, Content: synthesizeUserPrompt(params)},
	}

	caps := p.Capabilities(ctx)
	tier := synthesizeTierFor(caps)

	var lastErr error
	var meter synthesizeMeter
	downgraded := false
	for attempt := 1; attempt <= synthesizeMaxAttempts; attempt++ {
		var out synthesizeAnswer
		var err error
		for {
			out, err = synthesizeCallWithRetries(ctx, p, synthesizeRequest(model, conv, roleSchema, caps, tier, options.ThinkingOptions), &meter, options)
			if err == nil {
				break
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				// The caller's own cancellation, or the ceiling this whole
				// call runs under, ended the answer and is never retried:
				// returning it is what keeps a cancelled synthesis cancelled
				// and an expired ceiling expired rather than a report
				// failure.
				if errors.Is(err, ctxErr) {
					return acpwire.SynthesizeReportResult{}, fmt.Errorf("report synthesis: %w", err)
				}
				return acpwire.SynthesizeReportResult{}, fmt.Errorf("report synthesis: %w", ctxErr)
			}
			// A provider that rejects json_schema outright is downgraded once,
			// on the same conversation: nothing the model said is being
			// repaired, only the mechanism it answered through. The downgrade
			// spends no answer attempt, so the first parsed answer still gets
			// the checks and the one repair turn a first answer is owed.
			if attempt == 1 && !downgraded && tier == synthesizeTierSchema && synthesizeSchemaRejected(err) {
				tier = synthesizeDowngrade(caps)
				downgraded = true
				lastErr = err
				continue
			}
			return acpwire.SynthesizeReportResult{}, fmt.Errorf("report synthesis: %w", err)
		}

		raw := out.jsonBytes()
		res, verr := synthesizeParse(raw, role, params.OCRContext, params.ReviewContext, attempt == synthesizeMaxAttempts, synthesizeTurnText(params), params.PlanSteps...)
		if verr == nil {
			res.Attempts = attempt
			res.Usage = meter.snapshot()
			return res, nil
		}
		if out.finishReason == "length" {
			// The provider stopped at its output token limit, so the answer is
			// cut off rather than wrong: the repair turn names that so the model
			// writes a shorter report instead of repeating the same length.
			verr = fmt.Errorf("the answer was truncated at the output token limit; write a more concise report: %w", verr)
		}
		lastErr = verr
		if attempt == synthesizeMaxAttempts {
			break
		}
		// The repair turn continues the same conversation: the rejected answer
		// stays in it, and the model is told exactly what was wrong with it.
		// The assistant message is never empty — Anthropic's adapter drops one
		// and a strict OpenAI-compatible endpoint rejects one — so a rejection
		// with no extractable JSON echoes the answer text instead.
		reply := string(raw)
		if strings.TrimSpace(reply) == "" {
			if snippet := strings.TrimSpace(out.text); snippet != "" {
				reply = synthesizeTruncateRunes(snippet, synthesizeRepairAssistantMaxRunes)
			} else {
				reply = "(empty response)"
			}
		}
		conv = append(conv,
			schema.ChatMessage{Role: acpwire.RoleAssistant, Content: reply},
			schema.ChatMessage{Role: acpwire.RoleUser, Content: synthesizeRepairPrompt(verr)},
		)
	}
	if lastErr == nil {
		lastErr = errors.New("no answer after retries")
	}
	return acpwire.SynthesizeReportResult{}, fmt.Errorf("report synthesis: %w", lastErr)
}

// synthesizeHasTurnOutput reports whether the request carries anything to
// synthesize: a final message, or at least one earlier assistant message from
// the same turn.
func synthesizeHasTurnOutput(params acpwire.SynthesizeReportParams) bool {
	if strings.TrimSpace(params.FinalMessage) != "" {
		return true
	}
	for _, msg := range params.RecentAssistantMessages {
		if strings.TrimSpace(msg) != "" {
			return true
		}
	}
	return false
}

// synthesizeRoleSchema is the role's structured-output schema.
func synthesizeRoleSchema(role string) json.RawMessage {
	if role == acpwire.SynthesizeRoleReviewer {
		return json.RawMessage(synthesizeReviewerSchema)
	}
	return json.RawMessage(synthesizeImplementerSchema)
}

// synthesizeTier is the strongest mechanism a provider honours for a
// guaranteed-JSON answer.
type synthesizeTier int

const (
	// synthesizeTierSchema is native structured output: a json_schema response
	// format (OpenAI-compatible, Codex, Ollama with structured output opted in).
	synthesizeTierSchema synthesizeTier = iota
	// synthesizeTierObject is json_object mode: what a provider that rejected
	// json_schema is asked for on the retry.
	synthesizeTierObject
	// synthesizeTierTool is a synthetic tool the model is required to call. It
	// is the only reliable mechanism on Anthropic and on ollama.com's cloud
	// endpoint, which both silently ignore ResponseFormat but honour
	// ToolChoice: "required".
	synthesizeTierTool
	// synthesizeTierText is a JSON-only prompt and nothing else.
	synthesizeTierText
)

// synthesizeTierFor picks the tier the provider's reported capabilities
// support.
func synthesizeTierFor(caps schema.ProviderCapabilities) synthesizeTier {
	switch {
	case caps.StructuredOutput:
		return synthesizeTierSchema
	case caps.ToolCalling:
		return synthesizeTierTool
	default:
		return synthesizeTierText
	}
}

// synthesizeDowngrade is the tier a provider is retried with after it rejected
// json_schema outright.
//
// A provider that honours tool calling keeps its strict schema through the
// emit_factory_report tool, which is stronger than json_object mode and is the
// only mechanism an endpoint that ignores ResponseFormat honours. Object mode
// is used only when the provider reports JSON mode and cannot call tools.
func synthesizeDowngrade(caps schema.ProviderCapabilities) synthesizeTier {
	switch {
	case caps.ToolCalling:
		return synthesizeTierTool
	case caps.JSONMode:
		return synthesizeTierObject
	default:
		return synthesizeTierText
	}
}

// SynthesizeOptions carries what the caller already resolved about the
// synthesis model, so the engine does not re-read the model cache itself.
type SynthesizeOptions struct {
	// ThinkingOptions is the model's resolved thinking controls. It decides
	// the lowest effort the request may ask for: a reasoning-only model that
	// rejects "off"/"none" is never sent one. Nil means unknown, and the
	// request then leaves Thinking unset rather than guessing.
	ThinkingOptions *schema.ThinkingOptions
	// AttemptTimeout overrides the per-attempt bound. Zero uses
	// synthesizeAttemptTimeout; a caller with a shorter deadline of its own
	// keeps it, because the caller's context always bounds the attempt too.
	AttemptTimeout time.Duration
	// transientBackoff overrides the wait before a transient retry, so a test
	// proves the retry without sleeping through the real one. Nil uses
	// synthesizeTransientBackoff.
	transientBackoff func(retry int) time.Duration
}

// attemptTimeout is the per-attempt bound this call runs with.
func (o SynthesizeOptions) attemptTimeout() time.Duration {
	if o.AttemptTimeout > 0 {
		return o.AttemptTimeout
	}
	return synthesizeAttemptTimeout
}

// backoff is the wait before the given transient retry (1-based).
func (o SynthesizeOptions) backoff(retry int) time.Duration {
	if o.transientBackoff != nil {
		return o.transientBackoff(retry)
	}
	return synthesizeTransientBackoff(retry)
}

// synthesizeTransientBackoff is the bounded wait before the nth transient
// retry: one second, then three. The waits are short because a finished turn's
// report is still waiting to be stored, and long enough for a provider that
// dropped a connection to be worth asking again.
func synthesizeTransientBackoff(retry int) time.Duration {
	switch {
	case retry <= 1:
		return time.Second
	default:
		return 3 * time.Second
	}
}

// synthesizeWait waits d, or returns early with the context's error when the
// call's context ends first. A wait is the caller's to end: a superseded or
// cancelled synthesis never sits through a retry's backoff.
func synthesizeWait(ctx context.Context, d time.Duration) error {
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

// synthesizeThinkingLevel picks the reasoning effort a synthesis request may
// ask for. Synthesis is transcription, not reasoning, so it wants the least
// reasoning the model offers: "off" when the model can turn thinking off,
// otherwise its lowest supported effort, and "" when the controls are unknown
// or name no level (the provider default is then left alone).
func synthesizeThinkingLevel(opts *schema.ThinkingOptions) string {
	if opts == nil || len(opts.Levels) == 0 {
		return ""
	}
	for _, level := range opts.Levels {
		switch level {
		case "off", "none":
			return "off"
		}
	}
	// The levels are the model's own wire values, lowest first; the first is
	// the least reasoning it supports ("low" on the Codex effort control).
	return opts.Levels[0]
}

// synthesizeRequest builds one synthesis request for the given tier.
//
// Streaming is unconditional: every Marshal provider implements Chat as a
// stream, and the Codex backend refuses a non-streaming one. Thinking is the
// model's lowest supported level (synthesis is transcription, not reasoning)
// and temperature is zero so the same turn always yields the same report —
// unless the backend locks its own sampling temperature, in which case the field
// is omitted rather than fought.
func synthesizeRequest(model string, conv []schema.ChatMessage, roleSchema json.RawMessage, caps schema.ProviderCapabilities, tier synthesizeTier, thinkingOpts *schema.ThinkingOptions) schema.ChatRequest {
	zero := 0.0
	req := schema.ChatRequest{
		Model:           model,
		Messages:        conv,
		Stream:          true,
		Thinking:        synthesizeThinkingLevel(thinkingOpts),
		ThinkingOptions: thinkingOpts,
	}
	if !caps.TemperatureLocked {
		req.Temperature = &zero
	}
	switch tier {
	case synthesizeTierSchema:
		req.ResponseFormat = &schema.ResponseFormat{
			Type:       "json_schema",
			JSONSchema: &schema.JSONSchemaSpec{Name: "factory_report", Strict: true, Schema: roleSchema},
		}
	case synthesizeTierObject:
		req.ResponseFormat = &schema.ResponseFormat{Type: "json_object"}
	case synthesizeTierTool:
		req.Tools = []schema.ToolDefinition{{
			Name:        synthesizeToolName,
			Description: "Emit the synthesized factory report. Call this exactly once with the whole report.",
			Parameters:  roleSchema,
		}}
		req.ToolChoice = "required"
	}
	return req
}

// synthesizeAnswer is what one synthesis exchange produced.
type synthesizeAnswer struct {
	// text is the accumulated answer text, thinking deltas excluded.
	text string
	// toolArgs is the emit_factory_report tool call's arguments, when the
	// provider answered through the synthetic tool.
	toolArgs json.RawMessage
	// finishReason is the upstream finish_reason of the completed stream
	// ("stop", "length", …), so a truncated answer can be named as one.
	finishReason string
}

// jsonBytes is the payload to parse: the synthetic tool call's arguments when
// there is one, else whatever JSON the answer text carries, fenced or raw.
func (a synthesizeAnswer) jsonBytes() []byte {
	if len(a.toolArgs) > 0 {
		return a.toolArgs
	}
	return synthesizeExtractJSON(a.text)
}

// synthesizeMeter records what a synthesis call spent at the provider send
// boundary: each observed request (retries and the schema downgrade included),
// each request that ended without a provider usage report, and the reported
// token totals. It is per-call local state; nothing is shared between calls.
type synthesizeMeter struct {
	requests   int
	usageGaps  int
	prompt     int
	completion int
	reasoning  int
	cacheRead  int
	cacheWrite int
}

func (m *synthesizeMeter) add(u *schema.TokenUsage) {
	if u == nil {
		return
	}
	m.prompt += u.PromptTokens
	m.completion += u.CompletionTokens
	m.reasoning += u.ReasoningTokens
	m.cacheRead += u.CacheReadTokens
	m.cacheWrite += u.CacheWriteTokens
}

// snapshot renders the measured call as the wire's optional usage record. The
// request boundary is instrumented for every synthesis call, so RequestsKnown
// is true even when no request was made (a known zero).
func (m *synthesizeMeter) snapshot() *acpwire.SynthesizeUsage {
	if m == nil {
		return nil
	}
	return &acpwire.SynthesizeUsage{
		Requests:         m.requests,
		RequestsKnown:    true,
		UsageGaps:        m.usageGaps,
		PromptTokens:     m.prompt,
		CompletionTokens: m.completion,
		ReasoningTokens:  m.reasoning,
		CacheReadTokens:  m.cacheRead,
		CacheWriteTokens: m.cacheWrite,
	}
}

// synthesizeCall drains one streaming synthesis exchange.
//
// Thinking deltas are ignored: a reasoning model's narration is not the report.
// A truncated stream is an error, never a partial report: an answer that was
// cut off says nothing trustworthy about a finished turn.
//
// Every provider send is observed at the p.Chat boundary: meter counts the
// request, and a request that ends without a provider usage event is counted as
// a gap so partial token totals are never shown as complete.
func synthesizeCall(ctx context.Context, p provider.Provider, req schema.ChatRequest, meter *synthesizeMeter) (synthesizeAnswer, error) {
	var out synthesizeAnswer
	started := time.Now()
	if meter != nil {
		meter.requests++
	}
	usageReported := false
	defer func() {
		if meter != nil && !usageReported {
			meter.usageGaps++
		}
	}()
	events, err := p.Chat(ctx, req)
	if err != nil {
		return out, err
	}
	var b strings.Builder
	done := false
	for ev := range events {
		switch ev.Type {
		case schema.ChatEventDelta:
			if ev.Kind == schema.DeltaThinking {
				continue
			}
			b.WriteString(ev.Delta)
		case schema.ChatEventError:
			if ev.Err == nil {
				return out, errors.New("provider reported an error with no detail")
			}
			return out, ev.Err
		case schema.ChatEventInterrupted:
			if ev.Err != nil {
				return out, ev.Err
			}
			return out, errors.New("the answer stream was interrupted before it finished")
		case schema.ChatEventDone:
			done = true
			out.finishReason = ev.FinishReason
			if ev.Usage != nil {
				usageReported = true
				if meter != nil {
					meter.add(ev.Usage)
				}
			}
			b.WriteString(ev.Delta)
			for _, call := range ev.ToolCalls {
				if call.Name == synthesizeToolName && len(call.Args) > 0 {
					out.toolArgs = call.Args
				}
			}
		}
	}
	if !done {
		if ctxErr := ctx.Err(); ctxErr != nil {
			if errors.Is(ctxErr, context.DeadlineExceeded) {
				// The attempt's own deadline ended the stream: that is a
				// timeout, never a provider answer that stopped without a
				// signal, and naming it as one is what tells a slow model
				// from a dropped connection.
				return out, &synthesizeTimeoutError{elapsed: time.Since(started), err: ctxErr}
			}
			// The caller cancelled the attempt: the caller's own decision,
			// not a provider that stopped without a signal.
			return out, ctxErr
		}
		return out, fmt.Errorf("the answer stream ended without a completion signal (%d bytes received)", b.Len())
	}
	out.text = b.String()
	return out, nil
}

// synthesizeTimeoutError is one synthesis attempt that ran out of time: the
// stream it was reading was cut by a deadline rather than by a provider that
// stopped without a completion signal. It unwraps to the context's error, so a
// caller still sees context.DeadlineExceeded, and its message names how long
// the attempt ran.
type synthesizeTimeoutError struct {
	elapsed time.Duration
	err     error
}

func (e *synthesizeTimeoutError) Error() string {
	return fmt.Sprintf("synthesis timed out after %s: %v", e.elapsed.Round(time.Second), e.err)
}

func (e *synthesizeTimeoutError) Unwrap() error { return e.err }

// synthesizeCallWithRetries drains one attempt's answer, giving each attempt a
// bound of its own and asking again after a transient failure.
//
// A bound per attempt rather than per call is what lets a slow model finish a
// ~10 KB report: the whole call is bounded by the caller's context, and one
// attempt is bounded by the attempt timeout, so a slow first attempt is not the
// thing that decides every later one.
//
// A transient retry spends no repair attempt and appends nothing to the
// conversation: the same request is sent again, after a bounded wait the
// caller's context can end. Cancellation, a context that has expired, and a
// schema rejection are never retried here.
func synthesizeCallWithRetries(ctx context.Context, p provider.Provider, req schema.ChatRequest, meter *synthesizeMeter, options SynthesizeOptions) (synthesizeAnswer, error) {
	var lastErr error
	for retry := 0; ; retry++ {
		attemptCtx, cancelAttempt := context.WithTimeout(ctx, options.attemptTimeout())
		out, err := synthesizeCall(attemptCtx, p, req, meter)
		cancelAttempt()
		if err == nil {
			return out, nil
		}
		lastErr = err
		if ctx.Err() != nil || retry >= synthesizeMaxTransientRetries || !synthesizeTransient(err) {
			return out, lastErr
		}
		if werr := synthesizeWait(ctx, options.backoff(retry+1)); werr != nil {
			// The wait was ended by the caller: the answer was never asked
			// again, and the caller's own error is what stopped it.
			return out, werr
		}
	}
}

// synthesizeTransient reports whether err is a failure worth asking again for:
// a stream that was cut or interrupted mid-answer, or a provider error the
// agent's own retry ladder treats as transient (a rate limit, a 5xx, a lost
// connection, a bare EOF).
//
// The caller's own cancellation is not transient, and neither is a deadline that
// is not an attempt's timeout — the overall ceiling this call runs under — nor
// a provider refusing the answer's format: those retry the same failure.
func synthesizeTransient(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var timedOut *synthesizeTimeoutError
	if errors.As(err, &timedOut) {
		// One attempt ran out of time, not the whole call: a slow model is
		// worth asking again.
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) {
		// A bare deadline is the caller's own ceiling, which retrying cannot
		// outlast.
		return false
	}
	if synthesizeSchemaRejected(err) {
		// A rejected response format is downgraded once, never retried here.
		return false
	}
	msg := err.Error()
	for _, needle := range []string{
		"the answer stream ended without a completion signal",
		"the answer stream was interrupted before it finished",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	// The agent's own classification is the one the turn's retry ladder uses:
	// a 429, a 5xx, a reset connection or a network error is transient, and
	// a 4xx answer or a thinking-loop abort is not.
	return isRetryableChatError(err)
}

// synthesizeSchemaRejected reports whether err is a provider refusing the
// json_schema response format itself — an endpoint or proxy that does not
// implement it rather than a transient failure. Only that kind of error is
// worth spending the single retry on a weaker mechanism.
func synthesizeSchemaRejected(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"json_schema",
		"json schema",
		"response_format",
		"response format",
		"text.format",
		"structured output",
		"invalid schema",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// synthesizeExtractJSON finds the JSON object in an answer that may be raw,
// fenced, or wrapped in the model's prose.
//
// A fenced block is where a model that fences its answer put the answer itself,
// so the last valid object inside a fence wins over anything in the prose around
// it. With no fenced object, it scans balanced {...} candidates from each '{'
// until one is valid JSON, rather than stopping at the first brace: a model that
// wrote `func f() { return }` before its answer would otherwise hand back a
// fragment of its own prose. It returns nil when the text holds no valid object.
func synthesizeExtractJSON(text string) []byte {
	var best []byte
	for _, block := range synthesizeFencedBlocks(text) {
		for start := 0; start < len(block); start++ {
			if block[start] != '{' {
				continue
			}
			obj, end := synthesizeBalancedObject(block, start)
			if end < 0 {
				break
			}
			if json.Valid(obj) {
				best = obj
			}
			start = end
		}
	}
	if best != nil {
		return best
	}
	for start := 0; start < len(text); start++ {
		if text[start] != '{' {
			continue
		}
		obj, end := synthesizeBalancedObject(text, start)
		if end < 0 {
			return nil
		}
		if json.Valid(obj) {
			return obj
		}
	}
	return nil
}

// synthesizeFencedBlocks returns the bodies of the ``` fences in text, the
// optional language tag on the opening line excluded. An unclosed fence is
// ignored: it has no body the model finished writing.
func synthesizeFencedBlocks(text string) []string {
	var blocks []string
	for i := 0; i < len(text); {
		open := strings.Index(text[i:], "```")
		if open < 0 {
			break
		}
		open += i
		bodyStart := open + 3
		nl := strings.IndexByte(text[bodyStart:], '\n')
		if nl < 0 {
			break
		}
		bodyStart += nl + 1
		close := strings.Index(text[bodyStart:], "```")
		if close < 0 {
			break
		}
		blocks = append(blocks, text[bodyStart:bodyStart+close])
		i = bodyStart + close + 3
	}
	return blocks
}

// synthesizeBalancedObject returns the balanced {...} object starting at the
// '{' at start, respecting string literals and escapes so a brace inside an
// excerpt's code cannot end it early. end is the index of the closing '}', or
// -1 when the object never closes.
func synthesizeBalancedObject(text string, start int) (obj []byte, end int) {
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(text); i++ {
		c := text[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return []byte(text[start : i+1]), i
			}
		}
	}
	return nil, -1
}

// synthesizeParse unmarshals and normalizes one answer, returning the report or
// the exact reason it is not usable. The reason is what the repair turn is told
// and what a caller sees after the retry, so it names the field that is wrong.
func synthesizeParse(raw []byte, role string, ocr *acpwire.SynthesizeOCRContext, review *acpwire.SynthesizeReviewContext, last bool, turn string, planSteps ...acpwire.SynthesizePlanStep) (acpwire.SynthesizeReportResult, error) {
	var res acpwire.SynthesizeReportResult
	if len(raw) == 0 {
		return res, errors.New("the answer carried no JSON object")
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return res, fmt.Errorf("the answer is not one JSON object of the expected shape: %v", err)
	}
	// Diagnostics belong to the caller, never to the model.
	res.Model = ""
	res.Attempts = 0

	outcome := strings.TrimSpace(res.Outcome)
	switch outcome {
	case acpwire.SynthesizeOutcomeComplete, acpwire.SynthesizeOutcomeNeedsInput, acpwire.SynthesizeOutcomeIncomplete, acpwire.SynthesizeOutcomePartial:
	case "":
		return res, errors.New(`"outcome" is required and must be "complete", "needs_input", "incomplete" or "partial"`)
	default:
		return res, fmt.Errorf(`"outcome" is %q, which is not "complete", "needs_input", "incomplete" or "partial"`, res.Outcome)
	}
	res.Outcome = outcome
	// A review is given or it is not: there is no such thing as half a verdict,
	// so the outcome that describes a hand-back is refused for that role even
	// when a model offers it.
	if role == acpwire.SynthesizeRoleReviewer && outcome == acpwire.SynthesizeOutcomePartial {
		return res, errors.New(`a review is never "partial": use "complete" with the findings the review reached, or "incomplete" when it reached no verdict`)
	}

	res.Summary = strings.TrimSpace(res.Summary)
	res.Question = strings.TrimSpace(res.Question)
	res.Reason = strings.TrimSpace(res.Reason)
	res.Remaining = synthesizeNormalizeRemaining(res.Remaining)

	switch outcome {
	case acpwire.SynthesizeOutcomeNeedsInput:
		if res.Question == "" {
			return res, errors.New(`outcome "needs_input" requires a non-empty "question": what the person must answer`)
		}
		if res.Reason == "" {
			return res, errors.New(`outcome "needs_input" requires a non-empty "reason": why the turn stopped there`)
		}
	case acpwire.SynthesizeOutcomeComplete:
		if res.Summary == "" {
			return res, errors.New(`outcome "complete" requires a non-empty "summary"`)
		}
	case acpwire.SynthesizeOutcomePartial:
		// A hand-back is only useful if it says both what it finished and what
		// is left: without the summary there is no account of the work, and
		// without the list there is nothing to resume it with.
		if res.Summary == "" {
			return res, errors.New(`outcome "partial" requires a non-empty "summary": what the turn finished`)
		}
		if len(res.Remaining) == 0 {
			return res, errors.New(`outcome "partial" requires a non-empty "remaining" list: what the turn left undone, one item per piece of plan work`)
		}
	case acpwire.SynthesizeOutcomeIncomplete:
		// An incomplete outcome is a refusal to report, and its reason is the
		// whole message a person acts on: without it the decision, the Studio's
		// stop card and the history can only show a generic sentence. It is
		// repaired by the repair turn rather than substituted.
		if res.Reason == "" {
			return res, errors.New(`outcome "incomplete" requires a non-empty "reason": why the turn did not finish`)
		}
	}

	if role == acpwire.SynthesizeRoleReviewer {
		// The completeness check reads the reviewer's own counts before the
		// normalization below can drop a nameless nit from the list.
		if outcome == acpwire.SynthesizeOutcomeComplete && res.InputsAccessible != nil && *res.InputsAccessible {
			var check synthesizeReviewCheck
			if err := json.Unmarshal(raw, &check); err != nil {
				return res, fmt.Errorf("the answer's finding check is not valid: %v", err)
			}
			if err := synthesizeCheckFindings(check, res.Findings, res.Summary, turn, last); err != nil {
				return res, err
			}
		}
		if err := synthesizeNormalizeReview(&res, outcome, ocr, review); err != nil {
			return res, err
		}
	} else {
		if err := synthesizeNormalizeNarration(&res, outcome); err != nil {
			return res, err
		}
	}
	synthesizeDropForeignFields(&res, role, outcome)
	synthesizeNormalizeChoices(&res, outcome)
	synthesizeNormalizeStepReport(&res, role, outcome, planSteps)
	return res, nil
}

// synthesizeNormalizeStepReport keeps an implementer's plain summary and step
// report only on a complete or partial implementer outcome, trims the summary
// to its bound, and drops a step that is not in the request's list, carries
// another state or repeats a number. A bad entry is never a reason to refuse a
// report.
func synthesizeNormalizeStepReport(res *acpwire.SynthesizeReportResult, role, outcome string, planSteps []acpwire.SynthesizePlanStep) {
	if role != acpwire.SynthesizeRoleImplementer || (outcome != acpwire.SynthesizeOutcomeComplete && outcome != acpwire.SynthesizeOutcomePartial) {
		res.PlainSummary = ""
		res.Steps = nil
		return
	}
	res.PlainSummary = synthesizeTruncateRunes(strings.TrimSpace(res.PlainSummary), 500)
	if res.PlanDifferences != nil {
		kept := []string{}
		for _, d := range res.PlanDifferences {
			if t := strings.TrimSpace(d); t != "" {
				kept = append(kept, t)
			}
		}
		res.PlanDifferences = kept
	}
	allowed := make(map[int]bool, len(planSteps))
	for _, step := range planSteps {
		allowed[step.Number] = true
	}
	seen := map[int]bool{}
	var kept []acpwire.SynthesizeStepReport
	for _, step := range res.Steps {
		if step.Number <= 0 || !allowed[step.Number] || seen[step.Number] {
			continue
		}
		if step.State != "done" && step.State != "left" {
			continue
		}
		seen[step.Number] = true
		kept = append(kept, acpwire.SynthesizeStepReport{Number: step.Number, State: step.State})
	}
	res.Steps = kept
}

// synthesizeNormalizeRemaining trims a partial report's remaining list and
// drops the entries that say nothing. An entry is one piece of plan work in the
// turn's own words, so blank padding is not work; an item the model padded with
// whitespace is the same item once trimmed.
func synthesizeNormalizeRemaining(remaining []string) []string {
	var kept []string
	for _, item := range remaining {
		if item = strings.TrimSpace(item); item != "" {
			kept = append(kept, item)
		}
	}
	return kept
}

// synthesizeNormalizeChoices trims the ways forward a turn offered and drops
// the ones that say nothing.
//
// Only a needs_input report carries choices (factory-question-choices C1): a
// completed turn's choices describe a question nobody was asked, so they are
// discarded exactly like a foreign field. The caller applies its own bounds and
// de-duplication when it stores the report, so this only removes what the
// synthesizer left blank; a choice list is never a reason to reject a report.
func synthesizeNormalizeChoices(res *acpwire.SynthesizeReportResult, outcome string) {
	if outcome != acpwire.SynthesizeOutcomeNeedsInput {
		res.Choices = nil
		// personOnly describes a question, so a turn that asked none carries
		// nothing a person-only flag could mean.
		res.PersonOnly = nil
		return
	}
	kept := make([]acpwire.SynthesizeChoice, 0, len(res.Choices))
	for _, choice := range res.Choices {
		choice.Label = strings.TrimSpace(choice.Label)
		choice.Detail = strings.TrimSpace(choice.Detail)
		if choice.Label == "" {
			continue
		}
		if len(kept) == synthesizeMaxChoices {
			break
		}
		kept = append(kept, choice)
	}
	if len(kept) == 0 {
		kept = nil
		// A question with no ways forward has nothing the factory could take,
		// so a person-only flag beside it would only say the obvious. It is
		// dropped here as the bridge drops it at parse time.
		res.PersonOnly = nil
	}
	res.Choices = kept
}

// synthesizeDropForeignFields removes whatever the answer reported outside its
// role and outcome, after the role's own normalization has read what it needs.
//
// A strict json_schema requires every property it lists, so a structured-output
// provider fills the fields its role has no use for with empty values: an
// implementer's needs_input answer arrives with an empty narration and an empty
// remaining list, and a reviewer's arrives with an empty findings array.
// Passing those through would claim a write-up the turn never gave, or a
// hand-back it never made. Only a completed implementer carries a narration,
// only a partial implementer carries what remains, and only a reviewer carries
// findings and the accessibility answer.
func synthesizeDropForeignFields(res *acpwire.SynthesizeReportResult, role, outcome string) {
	if role != acpwire.SynthesizeRoleReviewer {
		res.Findings = nil
		res.FindingAnswers = nil
		res.InputsAccessible = nil
		res.OCRDispositions = nil
	}
	if role != acpwire.SynthesizeRoleReviewer || outcome != acpwire.SynthesizeOutcomeComplete {
		res.OCRDispositions = nil
	}
	if outcome != acpwire.SynthesizeOutcomePartial {
		res.Remaining = nil
	}
	if role != acpwire.SynthesizeRoleImplementer || outcome != acpwire.SynthesizeOutcomeComplete {
		res.Narration = nil
		res.RoundNote = ""
		res.FindingResponses = nil
	}
}

// synthesizeNormalizeNarration validates and clamps an implementer's narration.
//
// A completed implementation must say what problem it solved and how. Bound
// violations are clamped rather than rejected: a finished, tested round must
// never be lost because its write-up was long (design D8).
func synthesizeNormalizeNarration(res *acpwire.SynthesizeReportResult, outcome string) error {
	if outcome == acpwire.SynthesizeOutcomeComplete {
		if res.Narration == nil {
			return errors.New(`a completed implementation requires a "narration" object`)
		}
		if strings.TrimSpace(res.Narration.Issue) == "" {
			return errors.New(`narration "issue" is required: the problem the change solves`)
		}
		if strings.TrimSpace(res.Narration.Approach) == "" {
			return errors.New(`narration "approach" is required: what the change does about it`)
		}
	}
	if res.Narration != nil {
		synthesizeClampNarration(res.Narration)
	}
	res.RoundNote = synthesizeTruncateRunes(strings.TrimSpace(res.RoundNote), synthesizeMaxSectionRunes)
	res.FindingResponses = synthesizeNormalizeFindingResponses(res.FindingResponses)
	return nil
}

// synthesizeNormalizeFindingResponses trims an implementer's answers to the
// findings its repair report was sent, drops an entry with no id or a status
// that is not fixed, disputed, deferred or unanswered, and keeps the first
// answer for an id listed twice.
func synthesizeNormalizeFindingResponses(raw []acpwire.SynthesizeFindingResponse) []acpwire.SynthesizeFindingResponse {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	kept := make([]acpwire.SynthesizeFindingResponse, 0, len(raw))
	for _, response := range raw {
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
		kept = append(kept, acpwire.SynthesizeFindingResponse{
			ID:     id,
			Status: status,
			Where:  strings.TrimSpace(response.Where),
			Reason: strings.TrimSpace(response.Reason),
		})
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// synthesizeNormalizeReview validates and normalizes a reviewer's report.
//
// A completed review must say whether it could read what it reviewed: a review
// with no accessibility answer, or one that admits it could not read an input
// and gives no reason, is not a verdict a person can act on. A finding is never
// dropped for being inconvenient: a nameless nit is dropped because it says
// nothing, but a blocking or should-fix finding with no text at all rejects the
// report, since silently losing it would let the change pass unreviewed.
func synthesizeNormalizeReview(res *acpwire.SynthesizeReportResult, outcome string, ocr *acpwire.SynthesizeOCRContext, review *acpwire.SynthesizeReviewContext) error {
	if outcome != acpwire.SynthesizeOutcomeComplete {
		return nil
	}
	if res.InputsAccessible == nil {
		return errors.New(`a completed review requires "inputsAccessible": whether it could read every input it needed`)
	}
	if !*res.InputsAccessible {
		if res.Reason == "" {
			return errors.New(`"inputsAccessible" is false, so a "reason" naming the input the reviewer could not read is required`)
		}
		// A reviewer that could not read an input has not reviewed the
		// change, so any OCR adjudication it volunteered is about evidence
		// it could not read and is dropped rather than carried.
		res.OCRDispositions = nil
		return nil
	}
	kept := make([]acpwire.SynthesizeFinding, 0, len(res.Findings))
	// retained maps each 1-based position in the reviewer's original findings
	// to its 1-based position among the retained findings, or 0 when it was
	// dropped (a nameless nit). A disposition's finding reference names the
	// original list, so it must be remapped here, before the answer leaves the
	// host, or it would resolve against the wrong finding in the bridge.
	retained := make(map[int]int, len(res.Findings))
	for n, finding := range res.Findings {
		finding.Severity = strings.TrimSpace(finding.Severity)
		finding.Title = strings.TrimSpace(finding.Title)
		finding.Path = strings.TrimSpace(finding.Path)
		if finding.Title == "" {
			finding.Title = synthesizeTitleFromBody(finding.Body)
		}
		if finding.Title == "" {
			if finding.Severity == acpwire.FindingNit {
				retained[n+1] = 0
				continue
			}
			return fmt.Errorf("a %q finding needs a title, or a body to take one from", finding.Severity)
		}
		switch finding.Severity {
		case acpwire.FindingBlocking, acpwire.FindingShouldFix, acpwire.FindingNit:
		default:
			return fmt.Errorf("finding severity %q is not one of %q, %q or %q", finding.Severity, acpwire.FindingBlocking, acpwire.FindingShouldFix, acpwire.FindingNit)
		}
		kept = append(kept, finding)
		retained[n+1] = len(kept)
	}
	// A completed review genuinely found nothing: the empty slice says so, and a
	// consumer can tell it from "there was no review".
	res.Findings = kept
	answers, err := synthesizeNormalizeFindingAnswers(res.FindingAnswers, review)
	if err != nil {
		return err
	}
	res.FindingAnswers = answers
	synthesizeNormalizeOCRDispositions(res, ocr, retained)
	return nil
}

// synthesizeNormalizeFindingAnswers trims a repeat review's answers about
// earlier findings, rejects an id listed twice with conflicting fixed values,
// and requires every finding id the round asked about (design D5). A repeat
// review that omits a required id has not answered the review, so the report
// is refused and Attempt 2 repairs it rather than the bridge finding out later.
func synthesizeNormalizeFindingAnswers(raw []acpwire.SynthesizeFindingAnswer, review *acpwire.SynthesizeReviewContext) ([]acpwire.SynthesizeFindingAnswer, error) {
	answers := make([]acpwire.SynthesizeFindingAnswer, 0, len(raw))
	fixed := make(map[string]bool, len(raw))
	for _, answer := range raw {
		answer.ID = strings.TrimSpace(answer.ID)
		if answer.ID == "" {
			continue
		}
		answer.Verdict = strings.TrimSpace(answer.Verdict)
		answer.Reason = strings.TrimSpace(answer.Reason)
		switch answer.Verdict {
		case "", "accepted", "rejected", acpwire.SynthesizeVerdictUnanswered:
		default:
			return nil, fmt.Errorf(`findingAnswers lists id %q with verdict %q, which is not "accepted", "rejected" or "unanswered"`, answer.ID, answer.Verdict)
		}
		if answer.Fixed && answer.Verdict == acpwire.SynthesizeVerdictUnanswered {
			return nil, fmt.Errorf(`findingAnswers lists id %q as fixed and unanswered`, answer.ID)
		}
		if prev, ok := fixed[answer.ID]; ok {
			if prev != answer.Fixed {
				return nil, fmt.Errorf(`findingAnswers lists id %q with conflicting "fixed" values: each id must appear once`, answer.ID)
			}
			continue
		}
		fixed[answer.ID] = answer.Fixed
		answer.Fixed = answer.Fixed || answer.Verdict == "accepted"
		answers = append(answers, answer)
	}
	if review != nil {
		var missing []string
		for _, id := range review.RequiredAnswers {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			if _, ok := fixed[id]; !ok {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf(`findingAnswers is missing the required finding id(s) %s: answer each one with "fixed": true or false, or verdict "unanswered" when the reviewer did not mention it`, strings.Join(missing, ", "))
		}
	}
	if len(answers) == 0 {
		answers = nil
	}
	return answers, nil
}

// synthesizeNormalizeOCRDispositions normalizes a reviewer's OCR adjudications
// against the supplied evidence ids (factory OCR D5). Only a supplied id is
// kept; a malformed or conflicting entry becomes visibly unverified; a
// confirmed or duplicate entry without a retained finding reference is
// unverified; and a supplied id with no adjudication is recorded as unverified
// rather than silently dropped. retained maps the reviewer's original 1-based
// finding positions to the retained findings' positions, so a dropped nameless
// nit never shifts a reference. No OCR severity is copied onto a finding.
func synthesizeNormalizeOCRDispositions(res *acpwire.SynthesizeReportResult, ocr *acpwire.SynthesizeOCRContext, retained map[int]int) {
	if ocr == nil {
		res.OCRDispositions = nil
		return
	}
	runID := strings.TrimSpace(ocr.RunID)
	var order []string
	allowed := map[string]bool{}
	for _, id := range ocr.EvidenceIDs {
		id = strings.TrimSpace(id)
		if id == "" || allowed[id] {
			continue
		}
		if len(order) >= synthesizeMaxOCRDispositions {
			break
		}
		allowed[id] = true
		order = append(order, id)
	}
	if len(order) == 0 {
		res.OCRDispositions = nil
		return
	}
	type normalized struct {
		disposition acpwire.SynthesizeOCRDisposition
		conflict    bool
	}
	byID := map[string]*normalized{}
	for _, d := range res.OCRDispositions {
		d.RunID = strings.TrimSpace(d.RunID)
		d.EvidenceID = strings.TrimSpace(d.EvidenceID)
		d.Status = strings.ToLower(strings.TrimSpace(d.Status))
		d.Reason = synthesizeTruncateRunes(strings.TrimSpace(d.Reason), synthesizeMaxOCRReasonRunes)
		if d.EvidenceID == "" || !allowed[d.EvidenceID] {
			// The synthesis may name only a supplied evidence id.
			continue
		}
		if d.RunID == "" {
			d.RunID = runID
		}
		switch d.Status {
		case "confirmed", "duplicate", "dismissed", "unverified":
		default:
			d.Status = "unverified"
			d.Finding = 0
		}
		if runID != "" && d.RunID != runID {
			d.Status = "unverified"
			d.Finding = 0
		}
		if d.Status == "dismissed" || d.Status == "unverified" {
			d.Finding = 0
		} else if retainedIndex, ok := retained[d.Finding]; d.Finding <= 0 || !ok || retainedIndex <= 0 {
			// A confirmed or duplicate adjudication must reference a retained
			// finding; a dropped nit or an out-of-range reference is visibly
			// unverified.
			d.Status = "unverified"
			d.Finding = 0
		} else {
			d.Finding = retainedIndex
		}
		existing, ok := byID[d.EvidenceID]
		if !ok {
			byID[d.EvidenceID] = &normalized{disposition: d}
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
	out := make([]acpwire.SynthesizeOCRDisposition, 0, len(order))
	for _, id := range order {
		if n, ok := byID[id]; ok {
			d := n.disposition
			if n.conflict {
				d.Status = "unverified"
				d.Finding = 0
			}
			out = append(out, d)
			continue
		}
		out = append(out, acpwire.SynthesizeOCRDisposition{
			RunID: runID, EvidenceID: id, Status: "unverified", Reason: "no disposition recorded",
		})
	}
	res.OCRDispositions = out
}

// synthesizeClampNarration applies the fixed bounds to a narration in place: it
// truncates overlong sections and excerpts, drops an excerpt whose path is not
// repository-relative or whose language tag could break a fence, and keeps the
// whole under the total budget.
func synthesizeClampNarration(n *acpwire.SynthesizeNarration) {
	for _, section := range []*string{
		&n.Issue, &n.Approach, &n.ExistingBehaviour, &n.Alternatives,
		&n.Tradeoffs, &n.Choice, &n.Verification, &n.Limitations,
	} {
		*section = synthesizeTruncateRunes(strings.TrimSpace(*section), synthesizeMaxSectionRunes)
	}

	kept := make([]acpwire.SynthesizeExcerpt, 0, len(n.Excerpts))
	for _, excerpt := range n.Excerpts {
		if len(kept) == synthesizeMaxExcerpts {
			break
		}
		excerpt.Path = synthesizeTruncateRunes(strings.TrimSpace(excerpt.Path), synthesizeMaxPathRunes)
		excerpt.Lang = synthesizeTruncateRunes(strings.TrimSpace(excerpt.Lang), synthesizeMaxLangRunes)
		if !synthesizeExcerptPathOK(excerpt.Path) || !synthesizeExcerptLangOK(excerpt.Lang) {
			continue
		}
		if strings.TrimSpace(excerpt.Code) == "" {
			continue
		}
		excerpt.Code = synthesizeTruncateRunes(excerpt.Code, synthesizeMaxExcerptRunes)
		kept = append(kept, excerpt)
	}
	if len(kept) == 0 {
		kept = nil
	}
	n.Excerpts = kept
	synthesizeTrimToTotal(n)
}

// synthesizeTrimToTotal cuts a narration down to the total budget by finding
// the largest per-part cap the whole fits under and applying it to every part.
//
// A shared cap keeps the narration's shape: one long section cannot starve the
// others, and a section that is already short is untouched. Binary search over
// the cap keeps this linear in the number of parts, not in their length.
func synthesizeTrimToTotal(n *acpwire.SynthesizeNarration) {
	parts := []*string{
		&n.Issue, &n.Approach, &n.ExistingBehaviour, &n.Alternatives,
		&n.Tradeoffs, &n.Choice, &n.Verification, &n.Limitations,
	}
	for i := range n.Excerpts {
		parts = append(parts, &n.Excerpts[i].Code)
	}
	sizes := make([]int, len(parts))
	total, longest := 0, 0
	for i, part := range parts {
		sizes[i] = utf8.RuneCountInString(*part)
		total += sizes[i]
		if sizes[i] > longest {
			longest = sizes[i]
		}
	}
	if total <= synthesizeMaxTotalRunes {
		return
	}
	// totalAt(cap) is monotonic, so the largest cap that fits is found by
	// bisection between 0 (fits: the narration is empty) and longest.
	totalAt := func(cap int) int {
		sum := 0
		for _, size := range sizes {
			if size < cap {
				sum += size
			} else {
				sum += cap
			}
		}
		return sum
	}
	lo, hi := 0, longest
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if totalAt(mid) <= synthesizeMaxTotalRunes {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	for i, part := range parts {
		if sizes[i] > lo {
			*part = synthesizeTruncateRunes(*part, lo)
		}
	}
	// An excerpt the shared cap left with no code is dropped in place rather
	// than deleted while ranging over the slice: a mutating range over a
	// shrinking slice panics on the next index once a non-last entry is
	// removed.
	kept := n.Excerpts[:0]
	for _, excerpt := range n.Excerpts {
		if excerpt.Code != "" {
			kept = append(kept, excerpt)
		}
	}
	if len(kept) == 0 {
		n.Excerpts = nil
	} else {
		n.Excerpts = kept
	}
}

// synthesizeExcerptPathOK reports whether a path is repository-relative. A
// truncated path can only lose its last segments, so this check after the
// truncation is the shape rule alone.
func synthesizeExcerptPathOK(path string) bool {
	if path == "" || strings.HasPrefix(path, "/") || strings.HasPrefix(path, "~") || strings.Contains(path, `\`) {
		return false
	}
	if synthesizeHasControlRune(path) || synthesizeHasDrivePrefix(path) {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// synthesizeExcerptLangOK reports whether a language tag can be rendered on a
// fence's opening line: no backtick and no control character, either of which
// could close the fence or break the line.
func synthesizeExcerptLangOK(lang string) bool {
	return !synthesizeHasControlRune(lang) && !strings.Contains(lang, "`")
}

// synthesizeHasControlRune reports a control character: anything below U+0020,
// plus U+007F.
func synthesizeHasControlRune(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// synthesizeHasDrivePrefix reports a Windows drive prefix: one ASCII letter,
// a ':', then a separator or the end of the path.
func synthesizeHasDrivePrefix(path string) bool {
	if len(path) < 2 || path[1] != ':' {
		return false
	}
	if c := path[0]; !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') {
		return false
	}
	return len(path) == 2 || path[2] == '/' || path[2] == '\\'
}

// synthesizeTitleFromBody derives a finding's title from its body: the first
// non-empty line, trimmed, cut at a word boundary to the title bound with a
// trailing ellipsis. This mirrors the bridge's own fallback, so a title the
// synthesizer derives is the title the bridge would have derived.
func synthesizeTitleFromBody(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		runes := []rune(line)
		if len(runes) <= synthesizeFindingTitleMaxRunes {
			return line
		}
		cut := runes[:synthesizeFindingTitleMaxRunes-1]
		if !unicode.IsSpace(runes[synthesizeFindingTitleMaxRunes-1]) {
			if at := strings.LastIndexFunc(string(cut), unicode.IsSpace); at > 0 {
				cut = []rune(string(cut)[:at])
			}
		}
		return strings.TrimRightFunc(string(cut), unicode.IsSpace) + "…"
	}
	return ""
}

// synthesizeTruncateRunes returns s cut to at most n runes, on a rune boundary.
func synthesizeTruncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n])
}

// synthesizeSystemPrompt is the role's instruction: what the report is, what it
// must never claim, and which identifiers it must not write.
//
// The two prohibitions that matter most are stated for both roles. A model that
// invents a "complete" outcome turns an abandoned turn into a fake finished
// round, and a model that drops or downgrades a reviewer finding turns a
// rejected change into an approved one.
func synthesizeSystemPrompt(role string) string {
	common := `Answer with one JSON object only — no prose before or after it, no markdown fence.

Never write operationId, continuationId, baseSha, headSha or any other identifier: the caller stamps those from its own state, and anything you write there is discarded.`

	if role == acpwire.SynthesizeRoleReviewer {
		return `You turn a code reviewer's finished turn into one JSON report. The reviewer already read the change; you are transcribing its verdict, not reviewing anything yourself.

` + common + `

Rules:
- Use outcome "complete" only when the review actually finished. It needs a summary, an inputsAccessible flag, and the reviewer's findings.
- Report every finding the reviewer reported, with the severity the reviewer gave it: "blocking", "should-fix" or "nit". Never drop a finding, never merge two into one, and never downgrade or upgrade a severity — a "blocking" finding stays "blocking".
- First count the findings that still stand in the turn, by severity, into findingCounts; then list every one of them in findings. A finding that stands from an earlier round counts. One the turn says is fixed does not, nor does an OCR item apart from the finding made of it. When none stands, every count is 0.
- Quote the reviewer's own title, or use its first line; keep its path, line and body. Do not invent a finding, a file or a line number.
- Set outsideRepair true only for a finding the reviewer says is outside the repair or was there before this change. Leave it false for a finding the reviewer says this change introduced, for one inside the repair's changes, on a first review, and when the reviewer does not say.
- When the review context lists required finding answers — each with its id — transcribe the reviewer's answer for every one into findingAnswers: {"id": the id, "fixed": true if the reviewer says the repair fixed it, false if it did not, and "fixed": false with "verdict": "unanswered" when the reviewer's words do not say either way: never infer that an unmentioned finding is not fixed, "verdict": "accepted" or "rejected" when the reviewer accepted or rejected the implementer's dispute or deferral, "reason": the reviewer's reason}. Every listed id must appear once. Leave findingAnswers empty when no ids are listed.
- When the review says it could not read something it needed (a missing file, an unreadable diff, a truncated plan), set inputsAccessible to false and put a reason naming that input. Never report a review of a change the reviewer could not see.
- OCR evidence is never something the review needed. When OCR evidence is the only thing that was missing, partial or unavailable, set inputsAccessible to true and keep the outcome "complete".
- findings is an empty array only when the reviewer completed the review and found nothing; when the list is empty, set noFindingsReason to why no finding stands, and leave it empty when there are findings.
- Use "needs_input" with a non-empty question and reason when the turn ended by asking the person something; use "incomplete" with a non-empty reason saying why the review was cut off or never reached a verdict. The reason is required: an incomplete answer with an empty reason is refused and costs the one repair retry. Never report "incomplete" work as "complete".
- When the question offered the person ways forward — a list of options, one of them the reviewer's own pick — copy each into choices: label (the words the person would tap, without any "(recommended)" marker the turn added), an optional one-sentence detail, and recommended true on the reviewer's own pick. Never invent a choice the turn did not offer; leave choices empty when it offered none.
- Set personOnly true only when the turn said plainly that only a person can decide, and said why: the question turns on product intent, it would change the approved scope, the plan and the spec conflict, it needs access the reviewer does not have, or it would edit another feature's files. That is the turn's own sentence, not your judgement of the question: when it said nothing of the kind, leave personOnly false, because the factory then takes the recommended choice and the reviewer carries on. Never set personOnly true for an offer the turn expected a person to pick from.`
	}

	return `You turn a coding agent's finished turn into one JSON report. The agent already did the work; you are transcribing what it did, not doing it and not re-checking it.

` + common + `

Rules:
- Use outcome "complete" only when the turn finished the task. It needs a summary of what changed and a narration: issue (the problem the change solves) and approach (what the change does about it), plus existingBehaviour, alternatives, tradeoffs, choice, verification and limitations wherever the turn shows them.
- If the turn wrote a separate short note on what this round did and why (a round note, beside the whole-change narration), copy it into roundNote in the turn's own words; otherwise leave roundNote empty. Never invent one for a round that wrote none.
- If the turn wrote two plain sentences under "In plain words", copy them into plainSummary; otherwise leave it empty.
- Copy each entry under "Differences from the plan" into planDifferences, and leave it empty when that part says none. When the turn has no such part, add one entry: "The report does not say whether the plan was followed."
- For each step in the list of plan steps, add {"number", "state"} to steps: "done" when the turn says it finished that step, "left" when it says it did not. Leave a step out when the turn does not say. Never decide it from the plan alone.
- When the turn was sent findings in a repair prompt (each with an id), transcribe its answer for every one into findingResponses: {"id": the id, "status": "fixed", "disputed", "deferred" or "unanswered", "where": what a fixed answer names as the commit or path:line, "reason": why a disputed or deferred answer says so} in the turn's own words. Use status "unanswered" for an id the report does not mention. Leave findingResponses empty when the turn was sent no findings.
- Use outcome "partial" when the turn handed work back on purpose: it finished part of the plan, committed that work, and said what is left. It needs a non-empty summary of what it finished and a non-empty "remaining" list, one entry per piece of plan work still to do, in the turn's own words. "I stopped at task 2; tasks 2b and 3 remain" is partial. Say what remains as work, not as an apology.
- Use outcome "incomplete" with a non-empty reason saying why the turn did not finish when the turn did not reach a state it chose: it was cut off, its output stopped mid-sentence or ran out of room, it stopped without saying why, or its output cannot be read. That is a turn with no usable account of itself, and a person has to look at it. The reason is required: an incomplete answer with an empty reason is refused and costs the one repair retry.
- These two are not interchangeable. A hand-back names what is left and can be resumed exactly where it stopped; a cut-off turn cannot be resumed, because nothing in it says what is missing. When the turn names what remains, answer "partial". When you cannot tell what it did or what is left, answer "incomplete". Never answer "complete" for either, and never answer "partial" for a turn you could not read.
- Use "needs_input" with a non-empty question and reason when the turn ended by asking the person something or waiting on a decision.
- Put every step the turn could not do — a token, a machine, a device, a live service, a release tag it has no access for — into leftForPerson, one entry per step with what it needs, in the turn's own words. The turn still finished: leftForPerson is not a question, and a complete outcome that carries a list is still complete. Leave it empty when the turn left nothing for a person. Never list the factory's own steps: pushing the branch, the pull request, its CI run and its review happen after every turn without a person. Never list a test the plan leaves to CI, work the turn finished, or a statement that nothing was pushed or merged.
- When the question offered the person ways forward — a list of options, one of them the worker's own pick — copy each into choices: label (the words the person would tap, without any "(recommended)" marker the turn added), an optional one-sentence detail, and recommended true on the worker's own pick. Never invent a choice the turn did not offer; leave choices empty when it offered none.
- Set personOnly true only when the turn said plainly that only a person can decide, and said why: the question turns on product intent, it would change the approved scope, the plan and the spec conflict, it needs access the worker does not have, or it would edit another feature's files. That is the turn's own sentence, not your judgement of the question: when it said nothing of the kind, leave personOnly false, because the factory then takes the recommended choice and the worker carries on. Never set personOnly true for an offer the turn expected a person to pick from.
- Ground every field in the turn's own messages and the supplied git context. Do not invent files, commands, tests, results or commit subjects.
- Copy any mention of a discarded or abandoned subagent into narration.limitations verbatim; the caller checks that accounting.
- excerpts: at most 6, each with a repository-relative path exactly as the turn wrote it, an optional language tag, and the code itself. Leave out an excerpt whose path you are unsure of rather than guessing.`
}

// synthesizeTurnText is the finished turn's own words: its final message and
// any earlier assistant messages, in order. The completeness doubt reads it
// for words about standing findings; an implementer's turn never uses it.
func synthesizeTurnText(params acpwire.SynthesizeReportParams) string {
	var parts []string
	if final := strings.TrimSpace(params.FinalMessage); final != "" {
		parts = append(parts, final)
	}
	for _, msg := range params.RecentAssistantMessages {
		if msg = strings.TrimSpace(msg); msg != "" {
			parts = append(parts, msg)
		}
	}
	return strings.Join(parts, "\n")
}

// synthesizeUserPrompt is the single user message the synthesizer reads: the
// turn's own output, the evidence around it, and the scope it was given.
func synthesizeUserPrompt(params acpwire.SynthesizeReportParams) string {
	var b strings.Builder
	role := strings.TrimSpace(params.Role)
	fmt.Fprintf(&b, "Role: %s\n", role)
	if title := strings.TrimSpace(params.TaskTitle); title != "" {
		fmt.Fprintf(&b, "Task: %s\n", title)
	}

	b.WriteString("\n## The turn's final message\n")
	final := strings.TrimSpace(params.FinalMessage)
	if final == "" {
		final = "(empty: the agent's output is in the earlier messages below)"
	}
	b.WriteString(final)
	b.WriteString("\n")
	if turnErr := strings.TrimSpace(params.TurnError); turnErr != "" {
		// The worker's turn ended other than cleanly: its transport error is
		// what an incomplete outcome must name, so the person reads the real
		// cause rather than a generic sentence.
		fmt.Fprintf(&b, "\n## The worker's turn ended: %s\n", turnErr)
	}

	var earlier []string
	for _, msg := range params.RecentAssistantMessages {
		if msg = strings.TrimSpace(msg); msg != "" {
			earlier = append(earlier, msg)
		}
	}
	if len(earlier) > 0 {
		b.WriteString("\n## Earlier assistant messages from the same turn (oldest first)\n")
		for i, msg := range earlier {
			fmt.Fprintf(&b, "\n--- message %d ---\n%s\n", i+1, msg)
		}
	}

	if g := params.GitContext; g != nil && (g.Commits != "" || g.DiffStat != "" || g.BaseSHA != "" || g.HeadSHA != "") {
		b.WriteString("\n## What this round committed\n")
		if g.BaseSHA != "" || g.HeadSHA != "" {
			fmt.Fprintf(&b, "Range: %s..%s\n", orNone(g.BaseSHA), orNone(g.HeadSHA))
		}
		if commits := strings.TrimSpace(g.Commits); commits != "" {
			fmt.Fprintf(&b, "\nCommits:\n%s\n", commits)
		}
		if stat := strings.TrimSpace(g.DiffStat); stat != "" {
			fmt.Fprintf(&b, "\nDiff stat:\n%s\n", stat)
		}
	}

	if r := params.ReviewContext; r != nil && (r.BaseSHA != "" || r.HeadSHA != "" || len(r.EarlierFindings) > 0 || len(r.RequiredAnswers) > 0) {
		b.WriteString("\n## The change under review\n")
		if r.BaseSHA != "" || r.HeadSHA != "" {
			fmt.Fprintf(&b, "Range: %s..%s\n", orNone(r.BaseSHA), orNone(r.HeadSHA))
		}
		if len(r.EarlierFindings) > 0 {
			b.WriteString("\nFindings earlier rounds reported, as they were worded then. A finding the reviewer reports again keeps the title it has here:\n")
			for _, finding := range r.EarlierFindings {
				if finding = strings.TrimSpace(finding); finding != "" {
					fmt.Fprintf(&b, "- %s\n", finding)
				}
			}
		}
		if len(r.RequiredAnswers) > 0 {
			b.WriteString("\nThis repeat review must answer, for each finding id below, whether it is fixed. Transcribe each answer into findingAnswers, with verdict \"unanswered\" for one the reviewer did not mention:\n")
			for _, id := range r.RequiredAnswers {
				if id = strings.TrimSpace(id); id != "" {
					fmt.Fprintf(&b, "- %s\n", id)
				}
			}
		}
	}

	if ocr := params.OCRContext; ocr != nil && len(ocr.EvidenceIDs) > 0 {
		b.WriteString("\n## OCR evidence supplied to this review (assisted mode)\n")
		b.WriteString("The reviewer was supplied this OCR evidence as quoted data and adjudicated it. Transcribe its disposition for each supplied evidence id below into ocrDispositions, naming only these ids — never invent an evidence id:\n")
		for _, id := range ocr.EvidenceIDs {
			if id = strings.TrimSpace(id); id != "" {
				fmt.Fprintf(&b, "- %s\n", id)
			}
		}
		fmt.Fprintf(&b, "Run id: %s\n", orNone(ocr.RunID))
		b.WriteString("For each evidence id write {runId, evidenceId, status, reason, finding}: status is \"confirmed\", \"duplicate\", \"dismissed\" or \"unverified\" with the reviewer's reason; for \"confirmed\" or \"duplicate\" give the 1-based position of the final report finding it maps to as \"finding\", and 0 otherwise. A supplied id with no disposition is recorded as unverified. Keep each finding's own Marshal severity (blocking, should-fix or nit): never map an OCR severity (critical, high, medium, low) onto a finding's severity. Leave ocrDispositions empty when no ids are listed.\n")
	}

	if len(params.PlanSteps) > 0 {
		b.WriteString("\nPlan steps:\n")
		for _, step := range params.PlanSteps {
			fmt.Fprintf(&b, "- %d: %s\n", step.Number, step.Title)
		}
	}
	if plan := strings.TrimSpace(params.Plan); plan != "" {
		b.WriteString("\n## The plan this task comes from (excerpt)\n")
		b.WriteString(plan)
		b.WriteString("\n")
	}

	b.WriteString("\nNow answer with the report JSON object.")
	return b.String()
}

// orNone renders an empty identifier as "unknown" rather than as a bare gap, so
// a prompt never shows "Range: ..abc".
func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "unknown"
	}
	return s
}

// synthesizeRepairPrompt is the follow-up turn that names the exact error. It
// stays short: the rejected answer is already in the conversation.
func synthesizeRepairPrompt(err error) string {
	return "That answer could not be used: " + err.Error() +
		".\n\nAnswer again with one JSON object only, in the same shape, correcting exactly that problem and keeping every other field's content."
}

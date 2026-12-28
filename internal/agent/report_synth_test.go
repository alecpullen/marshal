package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/schema"
	"marshal/web/bridge"
)

// synthStep is one scripted answer: what the fake provider streams for one
// Chat call.
type synthStep struct {
	text     string
	thinking string
	toolName string
	toolArgs json.RawMessage
	// err is delivered as a ChatEventError, or returned from Chat itself when
	// errAtOpen is set (the shape of a non-streaming HTTP 4xx).
	err       error
	errAtOpen bool
	// interrupted ends the stream before any completion signal; done false does
	// the same without an event.
	interrupted bool
	noDone      bool
	// finishReason is the upstream finish_reason carried on the done event
	// ("stop", "length", …).
	finishReason string
	// delay holds the answer back before it is streamed, so a test proves a
	// slow model finishes inside its attempt's bound.
	delay time.Duration
	// waitCtx closes the stream with no completion signal once the context
	// ends: the shape of a stream a deadline or a cancellation cut.
	waitCtx bool
}

// synthProvider is a scripted provider.Provider: it records every request and
// answers the nth call with the nth step (repeating the last one).
type synthProvider struct {
	caps  schema.ProviderCapabilities
	steps []synthStep
	reqs  []schema.ChatRequest
}

func (p *synthProvider) Name() string { return "fake" }

func (p *synthProvider) Models(context.Context) ([]schema.ModelInfo, error) { return nil, nil }

func (p *synthProvider) Capabilities(context.Context) schema.ProviderCapabilities { return p.caps }

func (p *synthProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	idx := len(p.reqs)
	p.reqs = append(p.reqs, req)
	step := synthStep{}
	if len(p.steps) > 0 {
		step = p.steps[len(p.steps)-1]
		if idx < len(p.steps) {
			step = p.steps[idx]
		}
	}
	if step.errAtOpen && step.err != nil {
		return nil, step.err
	}
	ch := make(chan schema.ChatEvent, 8)
	go func() {
		defer close(ch)
		if step.waitCtx {
			// The stream is cut mid-answer: it closes with no completion
			// signal once the context ends.
			<-ctx.Done()
			return
		}
		if step.delay > 0 {
			t := time.NewTimer(step.delay)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
		if step.thinking != "" {
			ch <- schema.ChatEvent{Type: schema.ChatEventDelta, Kind: schema.DeltaThinking, Delta: step.thinking}
		}
		if step.text != "" {
			ch <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: step.text}
		}
		if step.err != nil {
			ch <- schema.ChatEvent{Type: schema.ChatEventError, Err: step.err}
			return
		}
		if step.interrupted {
			ch <- schema.ChatEvent{Type: schema.ChatEventInterrupted}
			return
		}
		if step.noDone {
			return
		}
		done := schema.ChatEvent{Type: schema.ChatEventDone, FinishReason: step.finishReason}
		if step.toolName != "" {
			done.ToolCalls = []schema.ToolCall{{ID: "call_1", Name: step.toolName, Args: step.toolArgs}}
		}
		ch <- done
	}()
	return ch, nil
}

// The three provider shapes the engine dispatches on.
var (
	// synthCapsStructured is an OpenAI-compatible endpoint: structured output.
	synthCapsStructured = schema.ProviderCapabilities{ToolCalling: true, JSONMode: true, StructuredOutput: true, Reasoning: true}
	// synthCapsTool is Anthropic or ollama.com: ResponseFormat is ignored, a
	// required tool call is honoured.
	synthCapsTool = schema.ProviderCapabilities{ToolCalling: true, StructuredOutput: false, Reasoning: true}
	// synthCapsPlain is a backend with neither guarantee.
	synthCapsPlain = schema.ProviderCapabilities{}
)

const synthImplementerComplete = `{
  "outcome": "complete",
  "summary": "Added the retry guard.",
  "question": "",
  "reason": "",
  "narration": {
    "issue": "The upload retried after the token expired.",
    "approach": "Refresh the token before each attempt.",
    "existingBehaviour": "",
    "alternatives": "",
    "tradeoffs": "",
    "choice": "",
    "verification": "go test ./internal/upload",
    "limitations": "Discarded subagent 'scan' after it failed twice.",
    "excerpts": [{"path": "internal/upload/client.go", "lang": "go", "code": "if err := refresh(); err != nil {\n\treturn err\n}"}]
  }
}`

const synthReviewerComplete = `{
  "outcome": "complete",
  "summary": "One blocker in the token refresh.",
  "question": "",
  "reason": "",
  "inputsAccessible": true,
  "findings": [
    {"severity": "blocking", "title": "Refresh error is ignored", "path": "internal/upload/client.go", "line": 42, "body": "The returned error is dropped, so an expired token still retries."},
    {"severity": "nit", "title": "", "path": "", "line": 0, "body": ""}
  ]
}`

// newSynthProvider builds a fake with the given capabilities and steps.
func newSynthProvider(caps schema.ProviderCapabilities, steps ...synthStep) *synthProvider {
	return &synthProvider{caps: caps, steps: steps}
}

// mustSynth runs the engine and fails the test on error.
func mustSynth(t *testing.T, p provider.Provider, params acpwire.SynthesizeReportParams) acpwire.SynthesizeReportResult {
	t.Helper()
	res, err := SynthesizeFactoryReport(context.Background(), p, "test-model", params)
	if err != nil {
		t.Fatalf("SynthesizeFactoryReport: %v", err)
	}
	return res
}

// wantError runs the engine and fails the test unless it errors.
func wantSynthError(t *testing.T, p provider.Provider, params acpwire.SynthesizeReportParams) error {
	t.Helper()
	_, err := SynthesizeFactoryReport(context.Background(), p, "test-model", params)
	if err == nil {
		t.Fatalf("SynthesizeFactoryReport: want an error")
	}
	return err
}

func TestSynthesizeFactoryReportTier1Implementer(t *testing.T) {
	p := newSynthProvider(synthCapsStructured, synthStep{text: synthImplementerComplete})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Implemented the retry guard and ran the package tests."})

	if res.Outcome != acpwire.SynthesizeOutcomeComplete || res.Summary != "Added the retry guard." {
		t.Fatalf("outcome/summary = %q/%q", res.Outcome, res.Summary)
	}
	if res.Attempts != 1 {
		t.Fatalf("Attempts = %d, want 1", res.Attempts)
	}
	if res.Model != "" {
		t.Fatalf("Model = %q: the engine must leave it to the caller to stamp", res.Model)
	}
	if res.Narration == nil || res.Narration.Issue == "" || res.Narration.Approach == "" {
		t.Fatalf("narration = %+v, want issue and approach", res.Narration)
	}
	if got := res.Narration.Limitations; !strings.Contains(got, "Discarded subagent 'scan'") {
		t.Fatalf("limitations = %q, want the discarded subagent kept verbatim", got)
	}
	if len(res.Narration.Excerpts) != 1 || res.Narration.Excerpts[0].Path != "internal/upload/client.go" {
		t.Fatalf("excerpts = %+v", res.Narration.Excerpts)
	}

	if len(p.reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(p.reqs))
	}
	req := p.reqs[0]
	if !req.Stream {
		t.Error("Stream = false, want true: every Marshal provider streams")
	}
	// With no resolved thinking controls the request leaves Thinking unset —
	// the provider default — rather than asking for "off", which a
	// reasoning-only model rejects.
	if req.Thinking != "" {
		t.Errorf("Thinking = %q, want unset without resolved controls", req.Thinking)
	}
	if req.Temperature == nil || *req.Temperature != 0 {
		t.Errorf("Temperature = %v, want 0", req.Temperature)
	}
	if req.ResponseFormat == nil || req.ResponseFormat.Type != "json_schema" {
		t.Fatalf("ResponseFormat = %+v, want json_schema", req.ResponseFormat)
	}
	if req.ResponseFormat.JSONSchema == nil || !req.ResponseFormat.JSONSchema.Strict || req.ResponseFormat.JSONSchema.Name != "factory_report" {
		t.Fatalf("JSONSchema = %+v", req.ResponseFormat.JSONSchema)
	}
	if len(req.Tools) != 0 || req.ToolChoice != "" {
		t.Errorf("tier 1 sent tools (%d) / tool choice %q", len(req.Tools), req.ToolChoice)
	}
	if req.Messages[0].Role != acpwire.RoleSystem || !strings.Contains(req.Messages[0].Content, "Never answer \"complete\"") {
		t.Errorf("system prompt missing its prohibitions: %q", req.Messages[0].Content)
	}
	if !strings.Contains(req.Messages[1].Content, "Implemented the retry guard") {
		t.Errorf("user prompt does not carry the turn output: %q", req.Messages[1].Content)
	}
}

func TestSynthesizeFactoryReportTier1ReviewerPreservesFindings(t *testing.T) {
	p := newSynthProvider(synthCapsStructured, synthStep{text: synthReviewerComplete})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "Reviewed: one blocker (token refresh ignores the error)."})

	if res.InputsAccessible == nil || !*res.InputsAccessible {
		t.Fatalf("InputsAccessible = %v, want true", res.InputsAccessible)
	}
	if len(res.Findings) != 1 {
		t.Fatalf("findings = %+v, want exactly the one blocker (the nameless nit is dropped)", res.Findings)
	}
	if got := res.Findings[0]; got.Severity != "blocking" || got.Title != "Refresh error is ignored" || got.Line != 42 || got.Path != "internal/upload/client.go" {
		t.Fatalf("finding = %+v, want the reviewer's own severity, title, path and line", got)
	}
	if res.Narration != nil {
		t.Fatalf("Narration = %+v: a review is never asked for one", res.Narration)
	}
	schema := string(p.reqs[0].ResponseFormat.JSONSchema.Schema)
	if strings.Contains(schema, "narration") {
		t.Error("reviewer schema asks for a narration")
	}
	if !strings.Contains(schema, `"blocking"`) || !strings.Contains(schema, `"should-fix"`) || !strings.Contains(schema, `"nit"`) {
		t.Error("reviewer schema does not pin the three severities")
	}
}

func TestSynthesizeFactoryReportReviewerEmptyFindings(t *testing.T) {
	payload := `{"outcome":"complete","summary":"Reviewed; nothing to report.","question":"","reason":"","inputsAccessible":true}`
	p := newSynthProvider(synthCapsStructured, synthStep{text: payload})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "LGTM."})
	if res.Findings == nil {
		t.Fatal("Findings = nil, want the empty slice a completed review reports")
	}
	if len(res.Findings) != 0 {
		t.Fatalf("Findings = %+v, want none", res.Findings)
	}
	// The empty slice is only useful if it survives the wire: encoding/json
	// drops a nil or empty slice behind omitempty, and a caller reading the
	// reply would then see a completed review with no findings key at all —
	// the shape it reads as "no review". The bridge's own parser treats that
	// as incomplete evidence.
	encoded := string(mustMarshal(t, res))
	if !strings.Contains(encoded, `"findings":[]`) {
		t.Fatalf("encoded result = %s, want an explicit empty findings array", encoded)
	}
}

// The strict json_schema shapes. A provider honouring the schema must fill
// every required property, so an implementer's needs_input or incomplete
// answer always arrives with a narration object of empty strings, and a
// reviewer's always arrives with a findings array. The engine must drop what
// the role and outcome do not own rather than hand an empty narration to the
// caller as if the turn had written one.
const (
	synthStrictNeedsInput = `{
  "outcome": "needs_input",
  "summary": "",
  "question": "Which branch should this land on?",
  "reason": "The plan names two integration branches.",
  "narration": {
    "issue": "", "approach": "", "existingBehaviour": "", "alternatives": "",
    "tradeoffs": "", "choice": "", "verification": "", "limitations": "", "excerpts": []
  }
}`

	synthStrictIncomplete = `{
  "outcome": "incomplete",
  "summary": "",
  "question": "",
  "reason": "The turn was cut off mid-edit.",
  "narration": {
    "issue": "", "approach": "", "existingBehaviour": "", "alternatives": "",
    "tradeoffs": "", "choice": "", "verification": "", "limitations": "", "excerpts": []
  }
}`
)

func TestSynthesizeFactoryReportDropsFieldsOutsideTheOutcome(t *testing.T) {
	implementer := acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Guard added."}

	t.Run("implementer needs_input carries no narration", func(t *testing.T) {
		p := newSynthProvider(synthCapsStructured, synthStep{text: synthStrictNeedsInput})
		res := mustSynth(t, p, implementer)
		if res.Outcome != acpwire.SynthesizeOutcomeNeedsInput {
			t.Fatalf("Outcome = %q", res.Outcome)
		}
		if res.Narration != nil {
			t.Fatalf("Narration = %+v: only a completed implementation narrates", res.Narration)
		}
	})

	t.Run("implementer incomplete carries no narration", func(t *testing.T) {
		p := newSynthProvider(synthCapsStructured, synthStep{text: synthStrictIncomplete})
		res := mustSynth(t, p, implementer)
		if res.Outcome != acpwire.SynthesizeOutcomeIncomplete {
			t.Fatalf("Outcome = %q", res.Outcome)
		}
		if res.Narration != nil {
			t.Fatalf("Narration = %+v: an incomplete turn has no write-up to report", res.Narration)
		}
	})

	t.Run("implementer result carries no reviewer fields", func(t *testing.T) {
		// A provider that is not held to the strict schema can volunteer the
		// other role's fields; they must not leak through.
		payload := `{"outcome":"complete","summary":"Added the guard.","question":"","reason":"",
			"inputsAccessible":true,
			"findings":[{"severity":"blocking","title":"invented","body":"no review happened"}],
			"narration":{"issue":"The upload retried.","approach":"Refresh first.","excerpts":[]}}`
		p := newSynthProvider(synthCapsPlain, synthStep{text: payload})
		res := mustSynth(t, p, implementer)
		if res.Findings != nil {
			t.Fatalf("Findings = %+v: an implementation reports no review findings", res.Findings)
		}
		if res.InputsAccessible != nil {
			t.Fatalf("InputsAccessible = %v: only a reviewer answers it", *res.InputsAccessible)
		}
		if res.Narration == nil {
			t.Fatal("Narration = nil, want the completed implementation's write-up kept")
		}
	})

	t.Run("reviewer result carries no narration", func(t *testing.T) {
		payload := `{"outcome":"complete","summary":"LGTM.","question":"","reason":"","inputsAccessible":true,
			"findings":[],"narration":{"issue":"invented","approach":"no implementation happened"}}`
		p := newSynthProvider(synthCapsPlain, synthStep{text: payload})
		res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "LGTM."})
		if res.Narration != nil {
			t.Fatalf("Narration = %+v: a review is never asked for a write-up", res.Narration)
		}
	})
}

func TestSynthesizeFactoryReportNeedsInputAndIncomplete(t *testing.T) {
	t.Run("needs_input", func(t *testing.T) {
		payload := `{"outcome":"needs_input","summary":"","question":"Which branch should this land on?","reason":"The plan names two integration branches."}`
		p := newSynthProvider(synthCapsStructured, synthStep{text: payload})
		res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "I need to know which branch before I open the PR."})
		if res.Outcome != acpwire.SynthesizeOutcomeNeedsInput {
			t.Fatalf("Outcome = %q", res.Outcome)
		}
		if res.Question == "" || res.Reason == "" {
			t.Fatalf("question/reason = %q/%q", res.Question, res.Reason)
		}
	})

	t.Run("incomplete", func(t *testing.T) {
		payload := `{"outcome":"incomplete","summary":"","question":"","reason":"The turn was cut off mid-edit."}`
		p := newSynthProvider(synthCapsStructured, synthStep{text: payload})
		res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "I was in the middle of"})
		if res.Outcome != acpwire.SynthesizeOutcomeIncomplete || res.Reason == "" {
			t.Fatalf("outcome/reason = %q/%q", res.Outcome, res.Reason)
		}
		if res.Narration != nil {
			t.Fatalf("Narration = %+v: an incomplete turn has no narration to give", res.Narration)
		}
	})
}

// A hand-back is only a hand-back if it says both what it finished and what is
// left. Anything less is a turn a person has to read, so it is refused and the
// synthesizer's one repair turn is spent telling it what is missing.
func TestSynthPartialNeedsSummaryAndRemaining(t *testing.T) {
	t.Run("without remaining", func(t *testing.T) {
		p := newSynthProvider(synthCapsStructured, synthStep{
			text: `{"outcome":"partial","summary":"Task 1 landed.","remaining":["   "],"question":"","reason":""}`,
		})
		err := wantSynthError(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Task 1 done; two tasks left."})
		if !strings.Contains(err.Error(), "remaining") {
			t.Fatalf("error = %v, want it to name the missing remaining list", err)
		}
		if res := p.reqs; len(res) != synthesizeMaxAttempts {
			t.Fatalf("requests = %d, want the bounded repair retry to have run", len(res))
		}
	})

	t.Run("without summary", func(t *testing.T) {
		p := newSynthProvider(synthCapsStructured, synthStep{
			text: `{"outcome":"partial","summary":"  ","remaining":["Task 2: the bridge"],"question":"","reason":""}`,
		})
		err := wantSynthError(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Here is what is left."})
		if !strings.Contains(err.Error(), `non-empty "summary"`) {
			t.Fatalf("error = %v, want it to name the missing summary", err)
		}
	})

	t.Run("accepted", func(t *testing.T) {
		// The answer fills the fields a strict schema requires even where this
		// outcome has no use for them: a partial carries no narration, and
		// whatever it volunteers there is dropped rather than kept.
		payload := `{
		  "outcome": "partial",
		  "summary": "  Task 1 landed: the synthesizer's fourth outcome. ",
		  "question": "",
		  "reason": "",
		  "remaining": ["Task 2: the bridge's reading", "   ", "  Task 3: continuing  "],
		  "narration": {"issue": "unused", "approach": "unused"}
		}`
		p := newSynthProvider(synthCapsStructured, synthStep{text: payload})
		res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Task 1 of 3 committed; tasks 2 and 3 remain."})
		if res.Outcome != acpwire.SynthesizeOutcomePartial {
			t.Fatalf("Outcome = %q, want %q", res.Outcome, acpwire.SynthesizeOutcomePartial)
		}
		if res.Summary != "Task 1 landed: the synthesizer's fourth outcome." {
			t.Fatalf("Summary = %q", res.Summary)
		}
		if got, want := strings.Join(res.Remaining, "|"), "Task 2: the bridge's reading|Task 3: continuing"; got != want {
			t.Fatalf("Remaining = %q, want %q", got, want)
		}
		if res.Narration != nil {
			t.Fatalf("Narration = %+v: a partial turn carries no narration", res.Narration)
		}
	})
}

func TestReportInstructionsLeaveOutTheFactorysSteps(t *testing.T) {
	rules := synthesizeSystemPrompt(acpwire.SynthesizeRoleImplementer)
	want := "Never list the factory's own steps: pushing the branch, the pull request, its CI run and its review happen after every turn without a person."
	if !strings.Contains(rules, want) {
		t.Fatalf("the implementer rules do not say %q:\n%s", want, rules)
	}
}

// A review is given or it is not. The outcome that describes a hand-back is
// never offered to a reviewer, and one a model volunteers anyway is refused.
func TestSynthReviewerIsNeverPartial(t *testing.T) {
	if strings.Contains(synthesizeReviewerSchema, acpwire.SynthesizeOutcomePartial) {
		t.Fatal("the reviewer schema offers the partial outcome")
	}
	p := newSynthProvider(synthCapsStructured, synthStep{
		text: `{"outcome":"partial","summary":"Reviewed half the diff.","remaining":["the rest of it"],"inputsAccessible":true,"findings":[]}`,
	})
	err := wantSynthError(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "I read the first half of the change."})
	if !strings.Contains(err.Error(), "never") {
		t.Fatalf("error = %v, want it to say a review is never partial", err)
	}
}

// The rules are the whole difference between the two outcomes: an honest
// hand-back and a cut-off turn once shared one answer, so what tells them apart
// is the instruction and nothing else.
func TestSynthRulesTellPartialFromIncomplete(t *testing.T) {
	rules := synthesizeSystemPrompt(acpwire.SynthesizeRoleImplementer)
	for _, want := range []string{
		`"partial"`,
		`"incomplete"`,
		"handed work back",
		"cut off",
		"not interchangeable",
	} {
		if !strings.Contains(rules, want) {
			t.Fatalf("the implementer rules do not mention %q:\n%s", want, rules)
		}
	}
	if strings.Contains(rules, "handed work back. Use \"incomplete\"") {
		t.Fatal("the rules still send a hand-back to the incomplete outcome")
	}
	// Both roles' prompts state that an incomplete answer's reason is required,
	// since synthesizeParse refuses an empty one for either role.
	for _, role := range []string{acpwire.SynthesizeRoleImplementer, acpwire.SynthesizeRoleReviewer} {
		roleRules := synthesizeSystemPrompt(role)
		for _, want := range []string{"non-empty reason", "The reason is required"} {
			if !strings.Contains(roleRules, want) {
				t.Fatalf("the %s rules do not mention %q:\n%s", role, want, roleRules)
			}
		}
	}

	// The implementer's schema is what a strict structured-output provider
	// answers through, so the outcome and its list have to be in it, and both
	// have to be required: a property the schema does not require a provider
	// may omit entirely.
	var schema struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal([]byte(synthesizeImplementerSchema), &schema); err != nil {
		t.Fatalf("the implementer schema is not valid JSON: %v", err)
	}
	if !strings.Contains(string(schema.Properties["outcome"]), acpwire.SynthesizeOutcomePartial) {
		t.Fatal("the implementer schema's outcome enum does not offer partial")
	}
	required := strings.Join(schema.Required, ",")
	if !strings.Contains(required, "remaining") {
		t.Fatalf("required = %v, want remaining among them", schema.Required)
	}
	if _, ok := schema.Properties["remaining"]; !ok {
		t.Fatal("the implementer schema declares no remaining property")
	}
}

func TestSynthesizeFactoryReportDowngradesOnSchemaRejection(t *testing.T) {
	p := newSynthProvider(synthCapsStructured,
		synthStep{err: errors.New("400 Bad Request: response_format json_schema is not supported by this model"), errAtOpen: true},
		synthStep{text: synthImplementerComplete},
	)
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Done: guard added."})

	if res.Attempts != 1 {
		t.Fatalf("Attempts = %d, want 1 (the downgrade is a mechanism retry, not a model answer)", res.Attempts)
	}
	if len(p.reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(p.reqs))
	}
	// The provider reports tool calling, so the retry keeps the strict schema
	// through the synthetic emit_factory_report tool rather than falling back
	// to json_object mode, which an endpoint that ignores ResponseFormat also
	// refuses.
	if rf := p.reqs[1].ResponseFormat; rf != nil {
		t.Fatalf("retry ResponseFormat = %+v, want none: the retry answers through the synthetic tool", rf)
	}
	if len(p.reqs[1].Tools) != 1 || p.reqs[1].Tools[0].Name != synthesizeToolName || p.reqs[1].ToolChoice != "required" {
		t.Fatalf("retry tools = %+v / tool choice %q, want %s required", p.reqs[1].Tools, p.reqs[1].ToolChoice, synthesizeToolName)
	}
	// The downgrade must not lose the conversation, only change the mechanism.
	if got, want := len(p.reqs[1].Messages), len(p.reqs[0].Messages); got != want {
		t.Fatalf("retry messages = %d, want %d unchanged", got, want)
	}
}

func TestSynthesizeFactoryReportTier2ToolCall(t *testing.T) {
	args := json.RawMessage(synthImplementerComplete)
	p := newSynthProvider(synthCapsTool, synthStep{toolName: "emit_factory_report", toolArgs: args})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Guard added, tests pass."})

	if res.Outcome != acpwire.SynthesizeOutcomeComplete || res.Narration == nil {
		t.Fatalf("result = %+v", res)
	}
	req := p.reqs[0]
	if req.ResponseFormat != nil {
		t.Errorf("ResponseFormat = %+v: a tool-tier provider ignores it", req.ResponseFormat)
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != "emit_factory_report" {
		t.Fatalf("Tools = %+v, want the synthetic emit_factory_report definition", req.Tools)
	}
	if req.ToolChoice != "required" {
		t.Fatalf("ToolChoice = %q, want %q", req.ToolChoice, "required")
	}
	if len(req.Tools[0].Parameters) == 0 || !json.Valid(req.Tools[0].Parameters) {
		t.Fatalf("tool parameters are not the role schema: %q", req.Tools[0].Parameters)
	}
}

func TestSynthesizeFactoryReportTier2TextFallback(t *testing.T) {
	// A provider that ignores ToolChoice and writes the JSON as text anyway.
	p := newSynthProvider(synthCapsTool, synthStep{text: "Here is the report:\n" + synthReviewerComplete})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "One blocker, see above."})
	if len(res.Findings) != 1 || res.Findings[0].Severity != "blocking" {
		t.Fatalf("findings = %+v", res.Findings)
	}
}

func TestSynthesizeFactoryReportTier3Extraction(t *testing.T) {
	fenced := "Sure.\n```json\n" + synthImplementerComplete + "\n```\n"
	raw := synthImplementerComplete

	for name, text := range map[string]string{"fenced": fenced, "raw": raw} {
		t.Run(name, func(t *testing.T) {
			p := newSynthProvider(synthCapsPlain, synthStep{text: text})
			res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Done."})
			if res.Outcome != acpwire.SynthesizeOutcomeComplete || res.Narration == nil {
				t.Fatalf("result = %+v", res)
			}
			if rf := p.reqs[0].ResponseFormat; rf != nil {
				t.Errorf("ResponseFormat = %+v: neither capability is available", rf)
			}
			if p.reqs[0].ToolChoice != "" || len(p.reqs[0].Tools) != 0 {
				t.Errorf("tier 3 sent tools")
			}
		})
	}
}

func TestSynthesizeFactoryReportRepairRetry(t *testing.T) {
	// Attempt 1 is complete but has no narration.issue: a semantic failure, not
	// a parse one.
	first := `{"outcome":"complete","summary":"Done.","narration":{"issue":"","approach":"Added the guard."}}`
	p := newSynthProvider(synthCapsStructured,
		synthStep{text: first},
		synthStep{text: synthImplementerComplete},
	)
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Guard added."})

	if res.Attempts != 2 {
		t.Fatalf("Attempts = %d, want 2", res.Attempts)
	}
	if len(p.reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(p.reqs))
	}
	repair := p.reqs[1].Messages
	if len(repair) != 4 {
		t.Fatalf("repair conversation has %d messages, want system+user+assistant+user", len(repair))
	}
	if repair[2].Role != acpwire.RoleAssistant || !strings.Contains(repair[2].Content, `"issue":""`) {
		t.Fatalf("the rejected answer is not in the repair conversation: %+v", repair[2])
	}
	if repair[3].Role != acpwire.RoleUser || !strings.Contains(repair[3].Content, `narration "issue" is required`) {
		t.Fatalf("the repair turn does not name the exact error: %q", repair[3].Content)
	}
}

func TestSynthesizeFactoryReportRepairExhausted(t *testing.T) {
	bad := `{"outcome":"complete","summary":"Done."}`
	p := newSynthProvider(synthCapsStructured, synthStep{text: bad}, synthStep{text: bad})
	err := wantSynthError(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Guard added."})
	if !strings.Contains(err.Error(), `narration`) {
		t.Fatalf("error = %v, want the narration failure named", err)
	}
	if len(p.reqs) != 2 {
		t.Fatalf("requests = %d, want exactly 2 attempts", len(p.reqs))
	}
}

func TestSynthesizeFactoryReportInvalidSeverityIsRepaired(t *testing.T) {
	first := `{"outcome":"complete","summary":"Reviewed.","inputsAccessible":true,"findings":[{"severity":"critical","title":"Token refresh ignores the error","body":"x"}]}`
	second := `{"outcome":"complete","summary":"Reviewed.","inputsAccessible":true,"findings":[{"severity":"blocking","title":"Token refresh ignores the error","body":"x"}]}`
	p := newSynthProvider(synthCapsStructured, synthStep{text: first}, synthStep{text: second})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "One critical finding."})
	if res.Attempts != 2 || len(res.Findings) != 1 || res.Findings[0].Severity != "blocking" {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(p.reqs[1].Messages[3].Content, `"critical"`) {
		t.Fatalf("the repair turn does not name the bad severity: %q", p.reqs[1].Messages[3].Content)
	}
}

func TestSynthesizeFactoryReportClampsNarration(t *testing.T) {
	long := strings.Repeat("x", 9_000)
	src := acpwire.SynthesizeReportResult{
		Outcome: acpwire.SynthesizeOutcomeComplete,
		Summary: "Clamped.",
		Narration: &acpwire.SynthesizeNarration{
			Issue:    long,
			Approach: "Refresh before each attempt.",
			Excerpts: []acpwire.SynthesizeExcerpt{
				{Path: "/etc/passwd", Lang: "go", Code: "nope"},
				{Path: "../escape.go", Lang: "go", Code: "nope"},
				{Path: "a.go", Lang: "go`", Code: "nope"},
				{Path: "ok.go", Lang: "go", Code: string(synthRepeatRunes('c', 5_000))},
				{Path: "b.go", Lang: "go", Code: "b"},
				{Path: "c.go", Lang: "go", Code: "c"},
				{Path: "d.go", Lang: "go", Code: "d"},
				{Path: "e.go", Lang: "go", Code: "e"},
			},
		},
	}
	payload, err := json.Marshal(src)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	p := newSynthProvider(synthCapsStructured, synthStep{text: string(payload)})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: long})

	n := res.Narration
	if got := len([]rune(n.Issue)); got > synthesizeMaxSectionRunes {
		t.Fatalf("issue is %d runes, at most %d allowed", got, synthesizeMaxSectionRunes)
	}
	if len(n.Excerpts) > synthesizeMaxExcerpts {
		t.Fatalf("excerpts = %d, at most %d allowed", len(n.Excerpts), synthesizeMaxExcerpts)
	}
	if len(n.Excerpts) == 0 {
		t.Fatal("every usable excerpt was dropped")
	}
	for _, excerpt := range n.Excerpts {
		if excerpt.Path == "ok.go" {
			if got := len([]rune(excerpt.Code)); got > synthesizeMaxExcerptRunes {
				t.Fatalf("excerpt code is %d runes, at most %d allowed", got, synthesizeMaxExcerptRunes)
			}
		}
		if strings.HasPrefix(excerpt.Path, "/") || strings.Contains(excerpt.Path, "..") || strings.Contains(excerpt.Lang, "`") {
			t.Fatalf("unsafe excerpt survived clamping: %+v", excerpt)
		}
	}
	if n.Excerpts[0].Path != "ok.go" {
		t.Fatalf("first kept excerpt = %q, want ok.go: the three unsafe ones are dropped in order", n.Excerpts[0].Path)
	}
}

func TestSynthesizeFactoryReportClampsTotal(t *testing.T) {
	long := strings.Repeat("y", 8_000)
	src := acpwire.SynthesizeReportResult{
		Outcome: acpwire.SynthesizeOutcomeComplete,
		Summary: "Long.",
		Narration: &acpwire.SynthesizeNarration{
			Issue: long, Approach: long, ExistingBehaviour: long, Alternatives: long,
			Tradeoffs: long, Choice: long, Verification: long, Limitations: long,
		},
	}
	payload, err := json.Marshal(src)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	p := newSynthProvider(synthCapsStructured, synthStep{text: string(payload)})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Very long turn."})

	n := res.Narration
	total := len([]rune(n.Issue)) + len([]rune(n.Approach)) + len([]rune(n.ExistingBehaviour)) +
		len([]rune(n.Alternatives)) + len([]rune(n.Tradeoffs)) + len([]rune(n.Choice)) +
		len([]rune(n.Verification)) + len([]rune(n.Limitations))
	if total > synthesizeMaxTotalRunes {
		t.Fatalf("narration total is %d runes, at most %d allowed", total, synthesizeMaxTotalRunes)
	}
	if total == 0 || n.Issue == "" {
		t.Fatal("clamping starved the narration entirely")
	}
}

func TestSynthesizeFactoryReportReviewerInputsInaccessible(t *testing.T) {
	payload := `{"outcome":"complete","summary":"Could not read the diff.","reason":"git diff returned nothing for the range.","inputsAccessible":false,"findings":[]}`
	p := newSynthProvider(synthCapsStructured, synthStep{text: payload})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "I cannot read the diff at this range."})
	if res.InputsAccessible == nil || *res.InputsAccessible {
		t.Fatalf("InputsAccessible = %v, want false preserved", res.InputsAccessible)
	}
	if !strings.Contains(res.Reason, "git diff") {
		t.Fatalf("Reason = %q, want the reviewer's own reason", res.Reason)
	}
}

func TestSynthesizeFactoryReportTemperatureLockedAndThinkingIgnored(t *testing.T) {
	caps := synthCapsStructured
	caps.TemperatureLocked = true
	step := synthStep{
		thinking: "Let me think about which outcome fits. The worker said it finished.",
		text:     synthImplementerComplete,
	}
	p := newSynthProvider(caps, step)
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Guard added."})

	if p.reqs[0].Temperature != nil {
		t.Fatalf("Temperature = %v, want it omitted when the backend locks it", *p.reqs[0].Temperature)
	}
	if !strings.Contains(string(mustMarshal(t, res)), "complete") {
		t.Fatal("the answer was not parsed")
	}
	// The thinking text is not JSON, so a parse that included it would fail;
	// reaching a result at all proves the delta was ignored.
	if strings.Contains(p.reqs[0].Messages[1].Content, "Let me think") {
		t.Fatal("thinking text leaked into the prompt")
	}
}

func TestSynthesizeFactoryReportRejects(t *testing.T) {
	valid := acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "done"}
	cases := []struct {
		name   string
		p      provider.Provider
		model  string
		params acpwire.SynthesizeReportParams
		want   string
	}{
		{
			name: "no provider", model: "m", params: valid, want: "no provider",
		},
		{
			name: "no model", p: newSynthProvider(synthCapsStructured), model: "", params: valid, want: "no model",
		},
		{
			name: "unknown role", p: newSynthProvider(synthCapsStructured), model: "m",
			params: acpwire.SynthesizeReportParams{Role: "planner", FinalMessage: "done"}, want: "unknown role",
		},
		{
			name: "no turn output", p: newSynthProvider(synthCapsStructured), model: "m",
			params: acpwire.SynthesizeReportParams{Role: "implementer"}, want: "no output",
		},
		{
			name: "needs_input without question", p: newSynthProvider(synthCapsStructured, synthStep{
				text: `{"outcome":"needs_input","reason":"blocked"}`,
			}), model: "m", params: valid, want: `requires a non-empty "question"`,
		},
		{
			name: "complete without summary", p: newSynthProvider(synthCapsStructured, synthStep{
				text: `{"outcome":"complete","summary":"  "}`,
			}), model: "m", params: valid, want: `requires a non-empty "summary"`,
		},
		{
			name: "reviewer without inputsAccessible", p: newSynthProvider(synthCapsStructured, synthStep{
				text: `{"outcome":"complete","summary":"ok","findings":[]}`,
			}), model: "m", params: acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "reviewed"},
			want: `"inputsAccessible"`,
		},
		{
			name: "reviewer inputsAccessible false without reason", p: newSynthProvider(synthCapsStructured, synthStep{
				text: `{"outcome":"complete","summary":"ok","inputsAccessible":false,"findings":[]}`,
			}), model: "m", params: acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "reviewed"},
			want: `"reason" naming the input`,
		},
		{
			name: "answer is not json", p: newSynthProvider(synthCapsStructured, synthStep{text: "I finished the task."}),
			model: "m", params: valid, want: "no JSON object",
		},
		{
			name: "stream error", p: newSynthProvider(synthCapsStructured, synthStep{err: errors.New("connection reset")}),
			model: "m", params: valid, want: "connection reset",
		},
		{
			name: "stream interrupted", p: newSynthProvider(synthCapsStructured, synthStep{text: `{"outcome":"com`, interrupted: true}),
			model: "m", params: valid, want: "interrupted",
		},
		{
			name: "stream without completion", p: newSynthProvider(synthCapsStructured, synthStep{text: synthImplementerComplete, noDone: true}),
			model: "m", params: valid, want: "without a completion signal",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model := tc.model
			if model == "" && tc.name != "no model" {
				model = "m"
			}
			_, err := SynthesizeFactoryReport(context.Background(), tc.p, model, tc.params)
			if err == nil {
				t.Fatalf("want an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestSynthesizeFactoryReportStreamsThinkingOnly(t *testing.T) {
	// A provider that answers entirely in thinking text must not be read as an
	// answer.
	p := newSynthProvider(synthCapsStructured, synthStep{thinking: synthImplementerComplete})
	wantSynthError(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "done"})
}

// synthImplementerQuestion is a needs_input answer offering the person ways
// forward: one choice the worker picked, one it left blank, and one it did not
// recommend. The blank one must not survive into the report.
const synthImplementerQuestion = `{
  "outcome": "needs_input",
  "summary": "",
  "question": "Which branch should the change target?",
  "reason": "The plan names two branches.",
  "choices": [
    {"label": " target the release branch ", "detail": " It is already cut. ", "recommended": true},
    {"label": "  ", "detail": "says nothing", "recommended": false},
    {"label": "target the main branch", "detail": "", "recommended": false}
  ],
  "narration": null
}`

// TestSynthesizeCarriesAQuestionsChoices pins factory-question-choices C1 on the
// production path: the ways forward a worker offered are transcribed into the
// answer, trimmed, with the choice that says nothing dropped, and the
// synthesizer is told to transcribe them.
func TestSynthesizeCarriesAQuestionsChoices(t *testing.T) {
	p := newSynthProvider(synthCapsStructured, synthStep{text: synthImplementerQuestion})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Which branch should I target? The release branch or main?"})

	if res.Outcome != acpwire.SynthesizeOutcomeNeedsInput {
		t.Fatalf("outcome = %q, want needs_input", res.Outcome)
	}
	want := []acpwire.SynthesizeChoice{
		{Label: "target the release branch", Detail: "It is already cut.", Recommended: true},
		{Label: "target the main branch"},
	}
	if len(res.Choices) != len(want) {
		t.Fatalf("choices = %+v, want %+v", res.Choices, want)
	}
	for n := range want {
		if res.Choices[n] != want[n] {
			t.Fatalf("choice %d = %+v, want %+v", n, res.Choices[n], want[n])
		}
	}
	if prompt := p.reqs[0].Messages[0].Content; !strings.Contains(prompt, "choices") {
		t.Fatalf("the system prompt does not tell the synthesizer to transcribe choices: %q", prompt)
	}
}

// TestSynthesizeDropsChoicesOnACompletedTurn pins decision C1's bound: choices
// describe a question nobody was asked, so a completed turn carries none even
// when the answer volunteered some.
func TestSynthesizeDropsChoicesOnACompletedTurn(t *testing.T) {
	answer := strings.Replace(synthImplementerQuestion, `"outcome": "needs_input"`, `"outcome": "complete"`, 1)
	answer = strings.Replace(answer, `"summary": ""`, `"summary": "Added the retry guard."`, 1)
	answer = strings.Replace(answer, `"narration": null`, `"narration": {"issue": "the upload retried", "approach": "refresh the token"}`, 1)
	p := newSynthProvider(synthCapsStructured, synthStep{text: answer})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Done."})
	if res.Outcome != acpwire.SynthesizeOutcomeComplete {
		t.Fatalf("outcome = %q, want complete", res.Outcome)
	}
	if len(res.Choices) != 0 {
		t.Fatalf("a completed turn carried choices: %+v", res.Choices)
	}
}

// TestSynthesizeBoundsManyChoices pins the engine's own bound: a runaway answer
// keeps the first few ways forward rather than growing the result without end.
func TestSynthesizeBoundsManyChoices(t *testing.T) {
	var items []string
	for _, label := range []string{"one", "two", "three", "four", "five", "six"} {
		items = append(items, `{"label": "`+label+`", "detail": "", "recommended": false}`)
	}
	answer := `{"outcome": "needs_input", "summary": "", "question": "which?", "reason": "several", "choices": [` + strings.Join(items, ",") + `], "narration": null}`
	p := newSynthProvider(synthCapsStructured, synthStep{text: answer})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "which of these?"})
	if len(res.Choices) != synthesizeMaxChoices {
		t.Fatalf("choices = %d, want the engine's bound %d", len(res.Choices), synthesizeMaxChoices)
	}
}

// TestSynthesizeCarriesPersonOnly pins factory reliability finding 9 in the
// engine: the flag the synthesizer transcribed survives on a question, is
// dropped from a turn that asked none, and is dropped when the question has no
// ways forward for it to qualify.
func TestSynthesizeCarriesPersonOnly(t *testing.T) {
	withFlag := strings.Replace(synthImplementerQuestion,
		`  "narration": null`, `  "personOnly": true,
  "narration": null`, 1)

	t.Run("a question keeps it", func(t *testing.T) {
		p := newSynthProvider(synthCapsStructured, synthStep{text: withFlag})
		res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Only a person can decide which branch to target."})
		if res.PersonOnly == nil || !*res.PersonOnly {
			t.Fatalf("personOnly = %v, want true", res.PersonOnly)
		}
	})

	t.Run("an answer without it leaves it absent", func(t *testing.T) {
		p := newSynthProvider(synthCapsStructured, synthStep{text: synthImplementerQuestion})
		res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Which branch should I target?"})
		if res.PersonOnly != nil {
			t.Fatalf("personOnly = %v, want absent", *res.PersonOnly)
		}
	})

	t.Run("a completed turn carries none", func(t *testing.T) {
		answer := strings.Replace(withFlag, `"outcome": "needs_input"`, `"outcome": "complete"`, 1)
		answer = strings.Replace(answer, `"summary": ""`, `"summary": "Added the retry guard."`, 1)
		answer = strings.Replace(answer, `"narration": null`, `"narration": {"issue": "the upload retried", "approach": "refresh the token"}`, 1)
		p := newSynthProvider(synthCapsStructured, synthStep{text: answer})
		res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Done."})
		if res.PersonOnly != nil {
			t.Fatalf("a completed turn carried personOnly: %v", *res.PersonOnly)
		}
	})

	t.Run("a question with no choices drops it", func(t *testing.T) {
		answer := `{"outcome": "needs_input", "summary": "", "question": "which?", "reason": "several", "choices": [], "personOnly": true, "narration": null}`
		p := newSynthProvider(synthCapsStructured, synthStep{text: answer})
		res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "which one?"})
		if res.PersonOnly != nil {
			t.Fatalf("a question with no choices carried personOnly: %v", *res.PersonOnly)
		}
	})
}

// mustMarshal renders v as JSON, failing the test on error.
func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

// synthRepeatRunes builds a string of n copies of r.
func synthRepeatRunes(r rune, n int) []rune {
	out := make([]rune, n)
	for i := range out {
		out[i] = r
	}
	return out
}

func ocrAttributionFinding(severity, title, path string) map[string]any {
	return map[string]any{
		"severity": severity, "title": title, "path": path,
		"line": 0, "body": "", "outsideRepair": false,
	}
}

func ocrAttributionDisposition(runID, evidenceID, status, reason string, finding int) map[string]any {
	return map[string]any{
		"runId": runID, "evidenceId": evidenceID, "status": status,
		"reason": reason, "finding": finding,
	}
}

func ocrAttributionPayload(t *testing.T, findings, dispositions []map[string]any) []byte {
	t.Helper()
	payload := map[string]any{
		"outcome": "complete", "summary": "Reviewed.", "question": "", "reason": "",
		"inputsAccessible": true, "findings": findings,
	}
	if dispositions != nil {
		payload["ocrDispositions"] = dispositions
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestOCRAttribution covers the synthesis engine's OCR adjudications (factory
// OCR D5): supplied ids only, duplicate and malformed entries unverified,
// missing dispositions visibly unverified, repeated titles and dropped empty
// nits independent of attribution, Marshal severity kept separate, old replies
// without dispositions, and earlier round answers preserved beside them.
func TestOCRAttribution(t *testing.T) {
	ocrCtx := &acpwire.SynthesizeOCRContext{RunID: "run-1", EvidenceIDs: []string{"f1", "f2", "f3"}}

	t.Run("constrains to supplied ids and conflicts stay unverified", func(t *testing.T) {
		raw := ocrAttributionPayload(t,
			[]map[string]any{ocrAttributionFinding("blocking", "loop never ends", "a.go")},
			[]map[string]any{
				ocrAttributionDisposition("run-1", "f1", "confirmed", "verified in source", 1),
				ocrAttributionDisposition("run-1", "f1", "dismissed", "changed my mind", 0),
				ocrAttributionDisposition("run-1", "f3", "confirmed", "no finding reference", 0),
				ocrAttributionDisposition("run-1", "zz", "confirmed", "invented id", 1),
			})
		res, err := synthesizeParse(raw, acpwire.SynthesizeRoleReviewer, ocrCtx, nil, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(res.OCRDispositions) != 3 {
			t.Fatalf("dispositions = %+v, want the three supplied ids in order", res.OCRDispositions)
		}
		for _, d := range res.OCRDispositions {
			if d.Status != "unverified" || d.Finding != 0 {
				t.Fatalf("disposition %+v, want visibly unverified with no finding", d)
			}
		}
		if res.OCRDispositions[1].EvidenceID != "f2" || res.OCRDispositions[1].Reason != "no disposition recorded" {
			t.Fatalf("missing disposition = %+v", res.OCRDispositions[1])
		}
		for _, d := range res.OCRDispositions {
			if d.EvidenceID == "zz" {
				t.Fatal("an unsupplied evidence id was kept")
			}
		}
	})

	t.Run("repeated titles and dropped empty nits stay independent", func(t *testing.T) {
		raw := ocrAttributionPayload(t,
			[]map[string]any{
				{"severity": "nit", "title": "", "path": "a.go", "line": 0, "body": "", "outsideRepair": false},
				ocrAttributionFinding("should-fix", "Same title", "a.go"),
				ocrAttributionFinding("should-fix", "Same title", "b.go"),
			},
			[]map[string]any{
				ocrAttributionDisposition("run-1", "f1", "confirmed", "verified", 3),
				ocrAttributionDisposition("run-1", "f2", "duplicate", "same as the other", 2),
			})
		res, err := synthesizeParse(raw, acpwire.SynthesizeRoleReviewer, ocrCtx, nil, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Findings) != 2 {
			t.Fatalf("findings = %+v, want the nameless nit dropped", res.Findings)
		}
		if res.Findings[0].Title != "Same title" || res.Findings[1].Title != "Same title" {
			t.Fatalf("repeated titles were changed: %+v", res.Findings)
		}
		byID := map[string]acpwire.SynthesizeOCRDisposition{}
		for _, d := range res.OCRDispositions {
			byID[d.EvidenceID] = d
		}
		if byID["f1"].Status != "confirmed" || byID["f1"].Finding != 2 || byID["f2"].Finding != 1 {
			t.Fatalf("dispositions = %+v, want retained positional references for repeated titles", res.OCRDispositions)
		}
		if res.Findings[byID["f1"].Finding-1].Path != "b.go" || res.Findings[byID["f2"].Finding-1].Path != "a.go" {
			t.Fatalf("dispositions resolved to %+v, want b.go and a.go", res.Findings)
		}
	})

	t.Run("capped severity stays Marshal's and invalid severity rejects", func(t *testing.T) {
		raw := ocrAttributionPayload(t,
			[]map[string]any{ocrAttributionFinding("should-fix", "bug", "a.go")},
			[]map[string]any{ocrAttributionDisposition("run-1", "f1", "confirmed", "verified", 1)})
		res, err := synthesizeParse(raw, acpwire.SynthesizeRoleReviewer, ocrCtx, nil, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if res.Findings[0].Severity != "should-fix" {
			t.Fatalf("finding severity = %q, want the reviewer's should-fix", res.Findings[0].Severity)
		}
		// An unknown severity still rejects the report even when a disposition
		// confirms an OCR finding; OCR severity is never mapped onto it.
		bad := ocrAttributionPayload(t,
			[]map[string]any{ocrAttributionFinding("critical", "bug", "a.go")},
			[]map[string]any{ocrAttributionDisposition("run-1", "f1", "confirmed", "verified", 1)})
		if _, err := synthesizeParse(bad, acpwire.SynthesizeRoleReviewer, ocrCtx, nil, false, ""); err == nil {
			t.Fatal("an invalid finding severity was accepted because a disposition confirmed it")
		}
		for _, d := range res.OCRDispositions {
			if d.Status == "confirmed" && d.Reason != "verified" {
				t.Fatalf("disposition reason = %q", d.Reason)
			}
		}
	})

	t.Run("old replies without dispositions and unrelated fields drop", func(t *testing.T) {
		old := ocrAttributionPayload(t,
			[]map[string]any{ocrAttributionFinding("blocking", "bug", "a.go")}, nil)
		res, err := synthesizeParse(old, acpwire.SynthesizeRoleReviewer, ocrCtx, nil, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(res.OCRDispositions) != 3 {
			t.Fatalf("old reply dispositions = %+v, want every supplied id unverified", res.OCRDispositions)
		}
		for _, d := range res.OCRDispositions {
			if d.Status != "unverified" {
				t.Fatalf("old reply disposition = %+v, want unverified", d)
			}
		}
		// Old replies keep their bytes: an empty dispositions list is omitted.
		encoded := string(mustMarshal(t, acpwire.SynthesizeReportResult{
			Outcome: "complete", Summary: "Reviewed.", Findings: []acpwire.SynthesizeFinding{},
		}))
		if strings.Contains(encoded, "ocrDispositions") {
			t.Fatalf("an old reply gained an ocrDispositions key: %s", encoded)
		}
		// Without an OCR context, dispositions are never stored.
		withDisps := ocrAttributionPayload(t,
			[]map[string]any{ocrAttributionFinding("blocking", "bug", "a.go")},
			[]map[string]any{ocrAttributionDisposition("run-1", "f1", "confirmed", "verified", 1)})
		plain, err := synthesizeParse(withDisps, acpwire.SynthesizeRoleReviewer, nil, nil, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if plain.OCRDispositions != nil {
			t.Fatalf("dispositions survived without an OCR context: %+v", plain.OCRDispositions)
		}
		// An implementer never carries dispositions either.
		impl := `{"outcome":"complete","summary":"done","question":"","reason":"","choices":[],"personOnly":false,"remaining":[],"leftForPerson":[],"narration":{"issue":"i","approach":"a","existingBehaviour":"","alternatives":"","tradeoffs":"","choice":"","verification":"","limitations":"","excerpts":[]},"ocrDispositions":[]}`
		implRes, err := synthesizeParse([]byte(impl), acpwire.SynthesizeRoleImplementer, ocrCtx, nil, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if implRes.OCRDispositions != nil {
			t.Fatalf("an implementer carried OCR dispositions: %+v", implRes.OCRDispositions)
		}
	})

	t.Run("earlier round answers stay beside dispositions", func(t *testing.T) {
		raw, err := json.Marshal(map[string]any{
			"outcome": "complete", "summary": "Reviewed.", "question": "", "reason": "",
			"inputsAccessible": true,
			"findings":         []map[string]any{ocrAttributionFinding("blocking", "bug", "a.go")},
			"ocrDispositions":  []map[string]any{ocrAttributionDisposition("run-1", "f1", "dismissed", "not a defect", 0)},
			"findingAnswers":   []map[string]any{{"id": "1/0", "fixed": false}},
		})
		if err != nil {
			t.Fatal(err)
		}
		params := acpwire.SynthesizeReportParams{
			Role: "reviewer", FinalMessage: "reviewed", OCRContext: ocrCtx,
			ReviewContext: &acpwire.SynthesizeReviewContext{
				RequiredAnswers: []string{"1/0"},
				EarlierFindings: []string{"round 1 [should-fix] earlier (a.go) [id 1/0]"},
			},
		}
		res, err := synthesizeParse(raw, acpwire.SynthesizeRoleReviewer, params.OCRContext, params.ReviewContext, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(res.OCRDispositions) != 3 || res.OCRDispositions[0].Status != "dismissed" {
			t.Fatalf("dispositions = %+v", res.OCRDispositions)
		}
		prompt := synthesizeUserPrompt(params)
		if !strings.Contains(prompt, "- f1") || !strings.Contains(prompt, "never invent an evidence id") {
			t.Fatalf("prompt does not constrain synthesis to the supplied ids: %s", prompt)
		}
		if !strings.Contains(prompt, "never map an OCR severity") {
			t.Fatal("prompt does not keep OCR severity separate")
		}
		if !strings.Contains(prompt, "- 1/0") {
			t.Fatalf("prompt lost the earlier round's required answer: %s", prompt)
		}
	})
}

// TestOCRAttributionAcrossHostAndBridge runs the host's synthesis
// normalization (synthesizeParse) and then the bridge's resolution over the
// same wire answer, so a dropped nameless nit cannot shift a disposition's
// finding reference at the boundary (factory OCR D5).
func TestOCRAttributionAcrossHostAndBridge(t *testing.T) {
	ocrCtx := &acpwire.SynthesizeOCRContext{RunID: "run-1", EvidenceIDs: []string{"f1", "f2", "f3"}}
	raw := ocrAttributionPayload(t,
		[]map[string]any{
			{"severity": "nit", "title": "", "path": "a.go", "line": 0, "body": "", "outsideRepair": false},
			ocrAttributionFinding("should-fix", "Same title", "b.go"),
			ocrAttributionFinding("should-fix", "Same title", "c.go"),
		},
		[]map[string]any{
			ocrAttributionDisposition("run-1", "f1", "confirmed", "verified in source", 3),
			ocrAttributionDisposition("run-1", "f2", "duplicate", "same as the other", 2),
			ocrAttributionDisposition("run-1", "f3", "confirmed", "points at a dropped nit", 1),
		})
	res, err := synthesizeParse(raw, acpwire.SynthesizeRoleReviewer, ocrCtx, nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	report, err := bridge.ResolveSynthesizedReportOCR(wire,
		bridge.FactoryEffect{ID: "review-1", ExpectedBase: "base", ExpectedHead: "head"},
		acpwire.SynthesizeRoleReviewer, "run-1", []string{"f1", "f2", "f3"})
	if err != nil {
		t.Fatalf("bridge resolution: %v", err)
	}
	if len(report.Findings) != 2 {
		t.Fatalf("findings = %+v, want the nameless nit dropped once", report.Findings)
	}
	if report.Findings[0].Path != "b.go" || report.Findings[1].Path != "c.go" {
		t.Fatalf("findings = %+v, want b.go then c.go", report.Findings)
	}
	for _, f := range report.Findings {
		if f.Title != "Same title" || f.Severity != "should-fix" {
			t.Fatalf("finding = %+v, want repeated titles and the reviewer's severity", f)
		}
	}
	byID := map[string]bridge.FactoryOCRDisposition{}
	for _, d := range report.OCRDispositions {
		byID[d.EvidenceID] = d
	}
	if len(byID) != 3 {
		t.Fatalf("dispositions = %+v, want all three supplied ids", report.OCRDispositions)
	}
	if d := byID["f1"]; d.Status != "confirmed" || d.Finding != 2 || d.Reason != "verified in source" {
		t.Fatalf("f1 disposition = %+v, want finding 2 (c.go)", d)
	}
	if d := byID["f1"]; report.Findings[d.Finding-1].Path != "c.go" {
		t.Fatalf("f1 resolved to %+v, want c.go", report.Findings[d.Finding-1])
	}
	if d := byID["f2"]; d.Status != "duplicate" || d.Finding != 1 || d.Reason != "same as the other" {
		t.Fatalf("f2 disposition = %+v, want finding 1 (b.go)", d)
	}
	if d := byID["f2"]; report.Findings[d.Finding-1].Path != "b.go" {
		t.Fatalf("f2 resolved to %+v, want b.go", report.Findings[d.Finding-1])
	}
	if d := byID["f3"]; d.Status != "unverified" || d.Finding != 0 {
		t.Fatalf("f3 disposition = %+v, want unverified for the dropped nit", d)
	}
}

// An incomplete outcome names why the turn did not finish: a reason of "" is
// refused and repaired rather than substituted with a default sentence, because
// the decision, the Studio's stop card and the history carry only that reason.
func TestSynthesizeIncompleteRequiresReason(t *testing.T) {
	t.Run("empty reason is repaired, not substituted", func(t *testing.T) {
		first := `{"outcome":"incomplete","summary":"","question":"","reason":""}`
		second := `{"outcome":"incomplete","summary":"","question":"","reason":"The turn was cut off mid-edit."}`
		p := newSynthProvider(synthCapsStructured, synthStep{text: first}, synthStep{text: second})
		res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "I started editing."})
		if res.Outcome != acpwire.SynthesizeOutcomeIncomplete || res.Reason != "The turn was cut off mid-edit." {
			t.Fatalf("outcome/reason = %q/%q, want the turn's own reason", res.Outcome, res.Reason)
		}
		if len(p.reqs) != 2 {
			t.Fatalf("requests = %d, want the bounded repair retry to have run", len(p.reqs))
		}
		if got := p.reqs[1].Messages[3].Content; !strings.Contains(got, "incomplete") || !strings.Contains(got, "reason") {
			t.Fatalf("the repair turn does not name the missing reason: %q", got)
		}
	})

	t.Run("empty reason twice is refused", func(t *testing.T) {
		empty := `{"outcome":"incomplete","summary":"","question":"","reason":""}`
		p := newSynthProvider(synthCapsStructured, synthStep{text: empty}, synthStep{text: empty})
		err := wantSynthError(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "I started editing."})
		if !strings.Contains(err.Error(), "reason") {
			t.Fatalf("error = %v, want the missing reason named", err)
		}
	})

	t.Run("request carries the worker turn error", func(t *testing.T) {
		payload := `{"outcome":"incomplete","summary":"","question":"","reason":"The stream stalled."}`
		p := newSynthProvider(synthCapsStructured, synthStep{text: payload})
		turnErr := "no stream activity from deepseek/deepseek-v4.1-flash for 5m0s; reconnect budget of 2m0s exhausted"
		mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "I started editing.", TurnError: turnErr})
		if got := p.reqs[0].Messages[1].Content; !strings.Contains(got, "worker's turn ended: "+turnErr) {
			t.Fatalf("the user prompt does not carry the worker's turn error: %q", got)
		}
	})
}

// An over-budget narration whose excerpts include an empty one must clamp
// without panicking: deleting an entry while ranging over a shrinking slice
// used to run past the end of the slice.
func TestSynthesizeClampsOverBudgetNarrationWithEmptyExcerpts(t *testing.T) {
	long := strings.Repeat("z", synthesizeMaxSectionRunes)
	n := &acpwire.SynthesizeNarration{
		Issue: long, Approach: long, ExistingBehaviour: long, Alternatives: long,
		Tradeoffs: long, Choice: long, Verification: long, Limitations: long,
		Excerpts: []acpwire.SynthesizeExcerpt{
			{Path: "a.go", Code: strings.Repeat("x", 1_000)},
			{Path: "b.go", Code: ""},
			{Path: "c.go", Code: strings.Repeat("y", 1_000)},
		},
	}
	synthesizeClampNarration(n)
	for _, ex := range n.Excerpts {
		if ex.Path == "b.go" || strings.TrimSpace(ex.Code) == "" {
			t.Fatalf("an empty-code excerpt survived clamping: %+v", n.Excerpts)
		}
	}
	// Compaction itself stays safe with an empty excerpt before the last one.
	direct := &acpwire.SynthesizeNarration{
		Issue: long, Approach: long, ExistingBehaviour: long,
		Excerpts: []acpwire.SynthesizeExcerpt{
			{Path: "a.go", Code: ""},
			{Path: "b.go", Code: "kept"},
		},
	}
	synthesizeTrimToTotal(direct)
	if len(direct.Excerpts) != 1 || direct.Excerpts[0].Path != "b.go" {
		t.Fatalf("compacted excerpts = %+v, want only b.go", direct.Excerpts)
	}
}

// A repeat review must answer every finding id the round asked about, and a
// duplicate id with conflicting fixed values is refused, so Attempt 2 repairs
// the report rather than the bridge rejecting it later.
func TestSynthesizeRepeatReviewRequiresFindingAnswers(t *testing.T) {
	reviewCtx := &acpwire.SynthesizeReviewContext{RequiredAnswers: []string{"1/0", "2/0"}}
	params := acpwire.SynthesizeReportParams{
		Role: "reviewer", FinalMessage: "Reviewed the repair.", ReviewContext: reviewCtx,
	}
	prompt := synthesizeUserPrompt(params)
	if !strings.Contains(prompt, "- 1/0") || !strings.Contains(prompt, "- 2/0") {
		t.Fatalf("prompt does not name the required answers: %s", prompt)
	}

	finding := `{"severity":"should-fix","title":"A","path":"a.go","line":1,"body":"b","outsideRepair":false}`
	missing := `{"outcome":"complete","summary":"Fixed.","inputsAccessible":true,"findings":[` + finding + `],"findingAnswers":[{"id":"1/0","fixed":true}]}`
	complete := `{"outcome":"complete","summary":"Fixed.","inputsAccessible":true,"findings":[` + finding + `],"findingAnswers":[{"id":"1/0","fixed":true},{"id":"2/0","fixed":false}]}`
	p := newSynthProvider(synthCapsStructured, synthStep{text: missing}, synthStep{text: complete})
	res := mustSynth(t, p, params)
	if len(p.reqs) != 2 {
		t.Fatalf("requests = %d, want the omitted answer repaired", len(p.reqs))
	}
	if got := p.reqs[1].Messages[3].Content; !strings.Contains(got, "2/0") {
		t.Fatalf("the repair prompt does not name the missing id: %q", got)
	}
	if len(res.FindingAnswers) != 2 || res.FindingAnswers[1].Fixed {
		t.Fatalf("finding answers = %+v", res.FindingAnswers)
	}

	conflict := `{"outcome":"complete","summary":"Fixed.","inputsAccessible":true,"findings":[],"findingAnswers":[{"id":"1/0","fixed":true},{"id":"1/0","fixed":false}]}`
	p2 := newSynthProvider(synthCapsStructured, synthStep{text: conflict}, synthStep{text: complete})
	mustSynth(t, p2, params)
	if len(p2.reqs) != 2 {
		t.Fatalf("requests = %d, want the conflicting duplicate answers repaired", len(p2.reqs))
	}
	if got := p2.reqs[1].Messages[3].Content; !strings.Contains(got, "conflicting") {
		t.Fatalf("the repair prompt does not name the conflict: %q", got)
	}
}

// TestSynthesizeReviewKeepsAnUnansweredFinding pins D2: a repeat review may say
// an earlier finding was not mentioned, and the answer is kept with fixed false.
func TestSynthesizeReviewKeepsAnUnansweredFinding(t *testing.T) {
	reviewCtx := &acpwire.SynthesizeReviewContext{RequiredAnswers: []string{"1/0"}}
	raw := `{"outcome":"complete","summary":"Reviewed the repair.","inputsAccessible":true,"findings":[],"findingAnswers":[{"id":"1/0","fixed":false,"verdict":"unanswered","reason":""}]}`
	res, err := synthesizeParse([]byte(raw), acpwire.SynthesizeRoleReviewer, nil, reviewCtx, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.FindingAnswers) != 1 {
		t.Fatalf("finding answers = %+v, want one", res.FindingAnswers)
	}
	if got := res.FindingAnswers[0]; got.Verdict != acpwire.SynthesizeVerdictUnanswered || got.Fixed {
		t.Fatalf("unanswered answer = %+v, want verdict unanswered and fixed false", got)
	}
}

// TestSynthesizeReviewRefusesFixedAndUnanswered pins that an answer cannot be
// both fixed and unanswered: the attempt is refused and the repair retry runs.
func TestSynthesizeReviewRefusesFixedAndUnanswered(t *testing.T) {
	reviewCtx := &acpwire.SynthesizeReviewContext{RequiredAnswers: []string{"1/0"}}
	params := acpwire.SynthesizeReportParams{
		Role: "reviewer", FinalMessage: "Reviewed the repair.", ReviewContext: reviewCtx,
	}
	both := `{"outcome":"complete","summary":"Reviewed.","inputsAccessible":true,"findings":[],"findingAnswers":[{"id":"1/0","fixed":true,"verdict":"unanswered","reason":""}]}`
	good := `{"outcome":"complete","summary":"Reviewed.","inputsAccessible":true,"findings":[],"findingAnswers":[{"id":"1/0","fixed":false,"verdict":"unanswered","reason":""}]}`
	p := newSynthProvider(synthCapsStructured, synthStep{text: both}, synthStep{text: good})
	res := mustSynth(t, p, params)
	if len(p.reqs) != 2 {
		t.Fatalf("requests = %d, want the fixed-and-unanswered answer repaired", len(p.reqs))
	}
	if got := p.reqs[1].Messages[3].Content; !strings.Contains(got, `findingAnswers lists id "1/0" as fixed and unanswered`) {
		t.Fatalf("the repair prompt does not name the refusal: %q", got)
	}
	if len(res.FindingAnswers) != 1 || res.FindingAnswers[0].Fixed {
		t.Fatalf("finding answers = %+v, want the repaired answer", res.FindingAnswers)
	}
}

// A reviewer that could not read an input has not reviewed the change, so any
// OCR adjudication it volunteered is dropped rather than carried.
func TestSynthesizeInaccessibleReviewClearsOCRDispositions(t *testing.T) {
	ocrCtx := &acpwire.SynthesizeOCRContext{RunID: "run-1", EvidenceIDs: []string{"f1"}}
	raw := `{"outcome":"complete","summary":"Could not read.","reason":"the diff was truncated","inputsAccessible":false,"findings":[],"ocrDispositions":[{"runId":"run-1","evidenceId":"f1","status":"confirmed","reason":"x","finding":0}]}`
	res, err := synthesizeParse([]byte(raw), acpwire.SynthesizeRoleReviewer, ocrCtx, nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.InputsAccessible == nil || *res.InputsAccessible {
		t.Fatalf("InputsAccessible = %v, want false", res.InputsAccessible)
	}
	if res.OCRDispositions != nil {
		t.Fatalf("OCR dispositions survived an inaccessible review: %+v", res.OCRDispositions)
	}
}

// Extraction must not stop at a brace in the model's prose: a fenced block is
// the answer, and otherwise the first balanced object that is valid JSON wins.
func TestSynthesizeExtractJSONSkipsProseBraces(t *testing.T) {
	text := "The change runs func f() { return } and then gives the report:\n{\"outcome\":\"complete\",\"summary\":\"Done.\"}"
	if got := string(synthesizeExtractJSON(text)); got != `{"outcome":"complete","summary":"Done."}` {
		t.Fatalf("extracted %q", got)
	}
	fenced := "Prose with { return } first.\n```json\n{\"outcome\":\"complete\"}\n```\n"
	if got := string(synthesizeExtractJSON(fenced)); got != `{"outcome":"complete"}` {
		t.Fatalf("fenced extraction = %q", got)
	}
	two := "```json\n{\"outcome\":\"partial\"}\n{\"outcome\":\"complete\"}\n```"
	if got := string(synthesizeExtractJSON(two)); got != `{"outcome":"complete"}` {
		t.Fatalf("last fenced object = %q", got)
	}
}

// The repair turn never sends an empty assistant message, and an answer cut off
// at the output token limit is named as truncated so Attempt 2 asks for a
// shorter report.
func TestSynthesizeRepairNeverSendsAnEmptyAssistantMessage(t *testing.T) {
	truncated := `{"outcome":"complete","summary":"Added the guard"`
	p := newSynthProvider(synthCapsStructured,
		synthStep{text: truncated, finishReason: "length"},
		synthStep{text: synthImplementerComplete},
	)
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Added the guard."})
	if len(p.reqs) != 2 {
		t.Fatalf("requests = %d, want one repair retry", len(p.reqs))
	}
	repair := p.reqs[1]
	if repair.Messages[2].Content == "" {
		t.Fatal("the repair turn sent an empty assistant message")
	}
	if !strings.Contains(repair.Messages[3].Content, "output token limit") {
		t.Fatalf("the repair prompt does not surface the truncation: %q", repair.Messages[3].Content)
	}
	if res.Outcome != acpwire.SynthesizeOutcomeComplete {
		t.Fatalf("outcome = %q", res.Outcome)
	}

	empty := newSynthProvider(synthCapsStructured,
		synthStep{text: ""},
		synthStep{text: synthImplementerComplete},
	)
	mustSynth(t, empty, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Added the guard."})
	if len(empty.reqs) != 2 {
		t.Fatalf("requests = %d, want one repair retry", len(empty.reqs))
	}
	if got := empty.reqs[1].Messages[2].Content; got != "(empty response)" {
		t.Fatalf("empty-answer repair assistant message = %q", got)
	}
}

// A provider that reports tool calling but not JSON mode is downgraded to the
// synthetic emit_factory_report tool, never to json_object mode it does not
// support — openai_codex being the case that broke.
func TestSynthesizeDowngradePrefersToolCalling(t *testing.T) {
	codex := schema.ProviderCapabilities{StructuredOutput: true, JSONMode: false, ToolCalling: true, Reasoning: true}
	if got := synthesizeDowngrade(codex); got != synthesizeTierTool {
		t.Fatalf("synthesizeDowngrade(openai_codex) = %v, want the tool tier", got)
	}
	if got := synthesizeDowngrade(schema.ProviderCapabilities{JSONMode: true}); got != synthesizeTierObject {
		t.Fatalf("synthesizeDowngrade(JSONMode) = %v, want object", got)
	}
	if got := synthesizeDowngrade(schema.ProviderCapabilities{}); got != synthesizeTierText {
		t.Fatalf("synthesizeDowngrade(no guarantees) = %v, want text", got)
	}
}

// A generic HTTP 400 that names no schema or format problem must not spend
// the single retry downgrading the structured-output mechanism.
func TestSynthesizeSchemaRejectedNeedsAFormatKeyword(t *testing.T) {
	if synthesizeSchemaRejected(errors.New("400 bad request: invalid reasoning effort")) {
		t.Fatal("a generic 400 was read as a rejected json_schema")
	}
	if !synthesizeSchemaRejected(errors.New("400 bad request: text.format is not supported")) {
		t.Fatal("a text.format refusal was not read as a rejected json_schema")
	}
}

// Synthesis on a reasoning-only model must never ask for "off"/"none", and with
// unknown controls it leaves Thinking unset rather than guessing.
func TestSynthesizeThinkingFollowsModelControls(t *testing.T) {
	params := acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Guard added."}

	reasoningOnly := &schema.ThinkingOptions{Levels: []string{"low", "medium", "high"}, Mode: "effort"}
	p := newSynthProvider(synthCapsStructured, synthStep{text: synthImplementerComplete})
	if _, err := SynthesizeFactoryReport(context.Background(), p, "test-model", params, SynthesizeOptions{ThinkingOptions: reasoningOnly}); err != nil {
		t.Fatalf("SynthesizeFactoryReport: %v", err)
	}
	if got := p.reqs[0].Thinking; got == "off" || got == "none" {
		t.Fatalf("Thinking = %q, want the model's lowest supported effort", got)
	}
	if got := p.reqs[0].Thinking; got != "low" {
		t.Fatalf("Thinking = %q, want low", got)
	}
	if p.reqs[0].ThinkingOptions != reasoningOnly {
		t.Fatal("the request does not carry the model's thinking options")
	}

	unknown := newSynthProvider(synthCapsStructured, synthStep{text: synthImplementerComplete})
	if _, err := SynthesizeFactoryReport(context.Background(), unknown, "test-model", params); err != nil {
		t.Fatalf("SynthesizeFactoryReport(unknown): %v", err)
	}
	if got := unknown.reqs[0].Thinking; got != "" {
		t.Fatalf("Thinking = %q with unknown controls, want unset rather than off", got)
	}

	canOff := &schema.ThinkingOptions{Levels: []string{"off", "low"}, Mode: "effort"}
	withOff := newSynthProvider(synthCapsStructured, synthStep{text: synthImplementerComplete})
	if _, err := SynthesizeFactoryReport(context.Background(), withOff, "test-model", params, SynthesizeOptions{ThinkingOptions: canOff}); err != nil {
		t.Fatalf("SynthesizeFactoryReport(canOff): %v", err)
	}
	if got := withOff.reqs[0].Thinking; got != "off" {
		t.Fatalf("Thinking = %q, want off when the model supports it", got)
	}
}

// TestSynthesizeAttemptTimeoutIsNamedAsATimeout pins that a stream the
// attempt's own deadline cut is reported as the timeout it was, never as a
// provider answer that stopped without a completion signal: the two used to
// read the same, so a slow model looked like a dropped connection.
func TestSynthesizeAttemptTimeoutIsNamedAsATimeout(t *testing.T) {
	params := acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Guard added."}
	p := newSynthProvider(synthCapsStructured, synthStep{waitCtx: true})
	_, err := SynthesizeFactoryReport(context.Background(), p, "test-model", params, SynthesizeOptions{
		AttemptTimeout:   20 * time.Millisecond,
		transientBackoff: func(int) time.Duration { return 0 },
	})
	if err == nil {
		t.Fatal("SynthesizeFactoryReport: want the timeout error")
	}
	if !strings.Contains(err.Error(), "synthesis timed out after") {
		t.Fatalf("err = %v, want the attempt named as a timeout", err)
	}
	if strings.Contains(err.Error(), "ended without a completion signal") {
		t.Fatalf("err = %v, want the timeout rather than the stream message", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded preserved", err)
	}
}

// TestSynthesizeSlowAnswerFitsInsideTheAttemptBound pins that the bound is per
// attempt: a slow model writing its report still answers when it finishes
// inside it. The real bound is 90 seconds; the bound is injected here so the
// shape is proved without a slow test.
func TestSynthesizeSlowAnswerFitsInsideTheAttemptBound(t *testing.T) {
	params := acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Guard added."}
	p := newSynthProvider(synthCapsStructured, synthStep{text: synthImplementerComplete, delay: 30 * time.Millisecond})
	res, err := SynthesizeFactoryReport(context.Background(), p, "test-model", params, SynthesizeOptions{
		AttemptTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("SynthesizeFactoryReport: %v", err)
	}
	if strings.TrimSpace(res.Summary) == "" {
		t.Fatal("a slow answer inside its attempt's bound produced no report")
	}
	if len(p.reqs) != 1 {
		t.Fatalf("requests = %d, want the one slow attempt", len(p.reqs))
	}
	if synthesizeAttemptTimeout != 90*time.Second {
		t.Fatalf("synthesizeAttemptTimeout = %s, want 90s", synthesizeAttemptTimeout)
	}
}

// TestSynthesizeOverallCeilingStopsSlowAttempts pins that the overall ceiling
// still bounds a loop of slow attempts: each attempt has its own bound, and the
// call's context ends the whole thing rather than letting retries run past it.
func TestSynthesizeOverallCeilingStopsSlowAttempts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Millisecond)
	defer cancel()
	params := acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Guard added."}
	p := newSynthProvider(synthCapsStructured, synthStep{waitCtx: true})
	started := time.Now()
	_, err := SynthesizeFactoryReport(ctx, p, "test-model", params, SynthesizeOptions{
		AttemptTimeout:   25 * time.Millisecond,
		transientBackoff: func(int) time.Duration { return 0 },
	})
	if err == nil {
		t.Fatal("SynthesizeFactoryReport: want the ceiling's error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if len(p.reqs) > synthesizeMaxTransientRetries+1 {
		t.Fatalf("requests = %d, want at most %d", len(p.reqs), synthesizeMaxTransientRetries+1)
	}
	if waited := time.Since(started); waited > 5*time.Second {
		t.Fatalf("SynthesizeFactoryReport ran %s, want the ceiling to stop it", waited)
	}
}

// TestSynthesizeRetriesATransientStreamFailure pins that a cut or interrupted
// stream is asked again inside the same attempt: the retry spends no repair
// attempt, appends nothing to the conversation, and is bounded.
func TestSynthesizeRetriesATransientStreamFailure(t *testing.T) {
	params := acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Guard added."}
	noWait := SynthesizeOptions{transientBackoff: func(int) time.Duration { return 0 }}

	t.Run("one cut stream then success", func(t *testing.T) {
		p := newSynthProvider(synthCapsStructured,
			synthStep{noDone: true},
			synthStep{text: synthImplementerComplete})
		res, err := SynthesizeFactoryReport(context.Background(), p, "test-model", params, noWait)
		if err != nil {
			t.Fatalf("SynthesizeFactoryReport: %v", err)
		}
		if res.Attempts != 1 {
			t.Fatalf("Attempts = %d, want 1: a transient retry spends no repair attempt", res.Attempts)
		}
		if len(p.reqs) != 2 {
			t.Fatalf("requests = %d, want the attempt asked twice", len(p.reqs))
		}
		if len(p.reqs[1].Messages) != len(p.reqs[0].Messages) {
			t.Fatal("a transient retry appended to the conversation")
		}
	})

	t.Run("two cut streams then success", func(t *testing.T) {
		p := newSynthProvider(synthCapsStructured,
			synthStep{noDone: true},
			synthStep{interrupted: true},
			synthStep{text: synthImplementerComplete})
		res, err := SynthesizeFactoryReport(context.Background(), p, "test-model", params, noWait)
		if err != nil {
			t.Fatalf("SynthesizeFactoryReport: %v", err)
		}
		if res.Attempts != 1 {
			t.Fatalf("Attempts = %d, want 1", res.Attempts)
		}
		if len(p.reqs) != 3 {
			t.Fatalf("requests = %d, want the attempt asked three times", len(p.reqs))
		}
	})

	t.Run("three cut streams fail", func(t *testing.T) {
		p := newSynthProvider(synthCapsStructured, synthStep{noDone: true})
		_, err := SynthesizeFactoryReport(context.Background(), p, "test-model", params, noWait)
		if err == nil {
			t.Fatal("want the cut stream's error")
		}
		if !strings.Contains(err.Error(), "ended without a completion signal") {
			t.Fatalf("err = %v, want the cut stream's own error", err)
		}
		if len(p.reqs) != synthesizeMaxTransientRetries+1 {
			t.Fatalf("requests = %d, want %d", len(p.reqs), synthesizeMaxTransientRetries+1)
		}
	})

	t.Run("cancellation stops at once", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		p := newSynthProvider(synthCapsStructured, synthStep{waitCtx: true})
		_, err := SynthesizeFactoryReport(ctx, p, "test-model", params, noWait)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if len(p.reqs) != 1 {
			t.Fatalf("requests = %d, want a cancelled synthesis asked once", len(p.reqs))
		}
	})

	t.Run("a schema rejection is not retried here", func(t *testing.T) {
		rejected := errors.New("400 bad request: response_format json_schema is not supported")
		p := newSynthProvider(schema.ProviderCapabilities{StructuredOutput: true},
			synthStep{err: rejected, errAtOpen: true},
			synthStep{text: synthImplementerComplete})
		if _, err := SynthesizeFactoryReport(context.Background(), p, "test-model", params, noWait); err != nil {
			t.Fatalf("SynthesizeFactoryReport: %v", err)
		}
		if len(p.reqs) != 2 {
			t.Fatalf("requests = %d, want the one downgrade and no transient retry", len(p.reqs))
		}
		if synthesizeTransient(rejected) {
			t.Fatal("a schema rejection was classified transient")
		}
	})
}

// TestReviewerReportRuleCopiesTheOutsideRepairLabel proves the reviewer's
// synthesis rules copy the reviewer's own outsideRepair answer rather than
// working it out from the paths the repair touched.
func TestReviewerReportRuleCopiesTheOutsideRepairLabel(t *testing.T) {
	rules := synthesizeSystemPrompt(acpwire.SynthesizeRoleReviewer)
	if !strings.Contains(rules, "Set outsideRepair true only for a finding the reviewer says is outside the repair") {
		t.Fatal("the reviewer synthesis rules do not copy the reviewer's outsideRepair label")
	}
	if !strings.Contains(rules, "when the reviewer does not say") {
		t.Fatal("the reviewer synthesis rules do not default outsideRepair to false when the reviewer does not say")
	}
	if strings.Contains(rules, "in code the repair did not touch is marked") {
		t.Fatal("the reviewer synthesis rules still work out the label from the paths the repair touched")
	}
}

// TestReviewSynthOCRIsNotAnInput proves the reviewer's synthesis rules say
// missing OCR evidence is never an input the review needed, and the
// implementer's do not.
func TestReviewSynthOCRIsNotAnInput(t *testing.T) {
	const rule = `OCR evidence is never something the review needed. When OCR evidence is the only thing that was missing, partial or unavailable, set inputsAccessible to true and keep the outcome "complete".`
	if !strings.Contains(synthesizeSystemPrompt(acpwire.SynthesizeRoleReviewer), rule) {
		t.Fatal("the reviewer synthesis rules do not carry the OCR-is-not-an-input rule")
	}
	if strings.Contains(synthesizeSystemPrompt(acpwire.SynthesizeRoleImplementer), rule) {
		t.Fatal("the implementer synthesis rules carry the reviewer's OCR rule")
	}
}

func TestSynthesizeImplementerKeepsStepsAndPlainSummary(t *testing.T) {
	steps := []acpwire.SynthesizePlanStep{{Number: 1, Title: "One"}, {Number: 2, Title: "Two"}}
	complete := `{"outcome":"complete","summary":"did it","narration":{"issue":"i","approach":"a"},"plainSummary":"Changed X. Left Y.","steps":[{"number":1,"state":"done"}]}`
	res, err := synthesizeParse([]byte(complete), acpwire.SynthesizeRoleImplementer, nil, nil, false, "", steps...)
	if err != nil {
		t.Fatal(err)
	}
	if res.PlainSummary != "Changed X. Left Y." || len(res.Steps) != 1 || res.Steps[0] != (acpwire.SynthesizeStepReport{Number: 1, State: "done"}) {
		t.Fatalf("complete result = %+v", res)
	}
	partial := `{"outcome":"partial","summary":"did part","remaining":["rest"],"plainSummary":"Did part. Rest left.","steps":[{"number":2,"state":"left"}]}`
	res, err = synthesizeParse([]byte(partial), acpwire.SynthesizeRoleImplementer, nil, nil, false, "", steps...)
	if err != nil {
		t.Fatal(err)
	}
	if res.PlainSummary != "Did part. Rest left." || len(res.Steps) != 1 || res.Steps[0] != (acpwire.SynthesizeStepReport{Number: 2, State: "left"}) {
		t.Fatalf("partial result = %+v", res)
	}
}

func TestSynthesizeDropsStepsThatAreNotInTheList(t *testing.T) {
	steps := []acpwire.SynthesizePlanStep{{Number: 1, Title: "One"}, {Number: 2, Title: "Two"}}
	raw := `{"outcome":"complete","summary":"did it","narration":{"issue":"i","approach":"a"},"steps":[{"number":9,"state":"done"},{"number":1,"state":"done"},{"number":1,"state":"left"},{"number":2,"state":"maybe"},{"number":2,"state":"left"}]}`
	res, err := synthesizeParse([]byte(raw), acpwire.SynthesizeRoleImplementer, nil, nil, false, "", steps...)
	if err != nil {
		t.Fatal(err)
	}
	want := []acpwire.SynthesizeStepReport{{Number: 1, State: "done"}, {Number: 2, State: "left"}}
	if len(res.Steps) != len(want) || res.Steps[0] != want[0] || res.Steps[1] != want[1] {
		t.Fatalf("steps = %+v, want %+v", res.Steps, want)
	}
}

func TestSynthesizeReviewerCarriesNoSteps(t *testing.T) {
	steps := []acpwire.SynthesizePlanStep{{Number: 1, Title: "One"}}
	raw := `{"outcome":"complete","summary":"looked","inputsAccessible":true,"findings":[],"plainSummary":"x","steps":[{"number":1,"state":"done"}]}`
	res, err := synthesizeParse([]byte(raw), acpwire.SynthesizeRoleReviewer, nil, nil, false, "", steps...)
	if err != nil {
		t.Fatal(err)
	}
	if res.PlainSummary != "" || len(res.Steps) != 0 {
		t.Fatalf("reviewer result carries steps: %+v", res)
	}
}

func TestSynthesizeUserPromptListsStepsBeyondThePlanCut(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 400; i++ {
		b.WriteString("x")
	}
	prompt := synthesizeUserPrompt(acpwire.SynthesizeReportParams{
		Role:         acpwire.SynthesizeRoleImplementer,
		Plan:         b.String(),
		PlanSteps:    []acpwire.SynthesizePlanStep{{Number: 1, Title: "One"}, {Number: 12, Title: "Last step"}},
		FinalMessage: "done",
	})
	if !strings.Contains(prompt, "Plan steps:") || !strings.Contains(prompt, "- 12: Last step") {
		t.Fatalf("prompt does not list the plan steps:\n%s", prompt)
	}
}

func TestSynthesizePlanDifferencesEmptyIsNotNull(t *testing.T) {
	payload := `{
  "outcome": "complete",
  "summary": "Added the retry guard.",
  "question": "",
  "reason": "",
  "narration": {"issue": "i", "approach": "a", "existingBehaviour": "", "alternatives": "", "tradeoffs": "", "choice": "", "verification": "", "limitations": "", "excerpts": []},
  "planDifferences": []
}`
	p := newSynthProvider(synthCapsStructured, synthStep{text: payload})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "Done."})
	if res.PlanDifferences == nil || len(res.PlanDifferences) != 0 {
		t.Fatalf("PlanDifferences = %#v, want an empty non-nil list", res.PlanDifferences)
	}
	wire, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wire), `"planDifferences":[]`) {
		t.Fatalf("wire bytes = %s, want \"planDifferences\":[]", wire)
	}
}

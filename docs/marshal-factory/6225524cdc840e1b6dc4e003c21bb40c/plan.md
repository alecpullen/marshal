# Implementation Plan: Factory Report Synthesis Correctness & Hardening

Follow `AGENTS.md`. Keep `web/` standard-library only (`TestWebIsStdlibOnly`). Run targeted Go tests after each task.

---

### Task 1: Fix `synthesizeTrimToTotal` panic, `synthesizeExtractJSON`, repair turn, and host `RequiredAnswers`/OCR validation

**Files:**
- `internal/agent/report_synth.go`
- `internal/agent/report_synth_test.go`

**Changes:**
1. In `synthesizeTrimToTotal` (`internal/agent/report_synth.go:1018-1023`):
   - Replace the mutating `for i := range n.Excerpts` loop with safe in-place compaction:
     ```go
     kept := n.Excerpts[:0]
     for _, ex := range n.Excerpts {
         if ex.Code != "" {
             kept = append(kept, ex)
         }
     }
     if len(kept) == 0 {
         n.Excerpts = nil
     } else {
         n.Excerpts = kept
     }
     ```
   - In `synthesizeClampNarration`, also skip excerpts whose `strings.TrimSpace(ex.Code) == ""`.
2. In `SynthesizeFactoryReport` / `synthesizeParse` / `synthesizeNormalizeReview` (`report_synth.go:251, 577, 770-829, 1210`):
   - Pass `params.ReviewContext` into `synthesizeParse` and `synthesizeNormalizeReview`.
   - In `synthesizeNormalizeReview`:
     - When `!*res.InputsAccessible`, set `res.OCRDispositions = nil` before returning (line 781).
     - When `outcome == "complete"` and `*res.InputsAccessible`, validate `res.FindingAnswers`: trim IDs, reject duplicate IDs with conflicting `Fixed` booleans, and verify every required ID in `reviewCtx.RequiredAnswers` is present — returning a clear error naming the missing or conflicting IDs so Attempt 2 repairs the report.
   - In `synthesizeUserPrompt` (line 1210): extend the guard to `if r := params.ReviewContext; r != nil && (r.BaseSHA != "" || r.HeadSHA != "" || len(r.EarlierFindings) > 0 || len(r.RequiredAnswers) > 0)`.
3. In `synthesizeCall` and `SynthesizeFactoryReport` repair loop (`report_synth.go:250-266, 485-500`):
   - Track `finishReason` from streaming events in `synthesizeCall`; if `finishReason == "length"` and JSON extraction/parsing fails, surface an explicit truncation error (e.g. `"response truncated at output token limit; write a more concise report"`) for Attempt 2.
   - When building the Attempt 2 assistant message (`lines 263-266`), use `string(raw)` if non-empty, else a bounded snippet of `strings.TrimSpace(out.text)`, else `"(empty response)"` so Anthropic and strict OpenAI-compatible endpoints never receive an empty assistant message.
4. In `synthesizeExtractJSON` (`report_synth.go:538-572`):
   - Prefer the last valid JSON object inside a fenced ```` ```json ```` / ```` ``` ```` block if present, and otherwise iterate candidate balanced `{...}` spans in `text` until `json.Valid(candidate)` succeeds rather than stopping at the first `{` in prose.
5. Add tests in `internal/agent/report_synth_test.go`:
   - Over-budget narration with multiple excerpts including empty `Code` in non-last position does not panic and compacts cleanly.
   - Repeat review omitting a `RequiredAnswers` ID or returning conflicting duplicate answers fails Attempt 1 and repairs on Attempt 2; `ReviewContext` with only `RequiredAnswers` is included in the user prompt.
   - `InputsAccessible == false` clears `OCRDispositions`.
   - `synthesizeExtractJSON` skips prose braces (`func f() { return }`) and extracts the trailing JSON object.
   - Attempt 2 repair never sends an empty assistant message and surfaces `finish_reason == "length"`.

**Verify:**
```bash
go test ./internal/agent -run "TestSynthesize" -v
```

---

### Task 2: Fix OpenAI Responses API `text.format`, `synthesizeDowngrade`, thinking effort, and host `SynthesizeReporter`

**Files:**
- `internal/llm/provider/openai_compatible_responses.go`
- `internal/llm/provider/openai_compatible_responses_test.go` (or existing responses test file)
- `internal/agent/report_synth.go`
- `internal/acp/synthesize.go`
- `internal/acp/synthesize_test.go`

**Changes:**
1. In `internal/llm/provider/openai_compatible_responses.go` (lines 88-90, 372-375):
   - Replace `Format *schema.ResponseFormat` in `responsesText` with a dedicated flat `responsesTextFormat` struct:
     ```go
     type responsesTextFormat struct {
         Type   string          `json:"type"`
         Name   string          `json:"name,omitempty"`
         Strict bool            `json:"strict,omitempty"`
         Schema json.RawMessage `json:"schema,omitempty"`
     }
     ```
   - Convert `req.ResponseFormat`: when `Type == "json_schema"` and `JSONSchema != nil`, populate top-level `Type: "json_schema"`, `Name`, `Strict`, `Schema`; otherwise set `Type: req.ResponseFormat.Type`.
2. In `internal/agent/report_synth.go`:
   - Fix `synthesizeDowngrade(caps schema.ProviderCapabilities)` (lines 332-341):
     ```go
     switch {
     case caps.ToolCalling:
         return synthesizeTierTool
     case caps.JSONMode:
         return synthesizeTierObject
     default:
         return synthesizeTierText
     }
     ```
   - Narrow `synthesizeSchemaRejected(err)` (lines 512-531): remove bare `"400"` from the unconditional needle list; keep explicit schema/format needles (`"json_schema"`, `"json schema"`, `"response_format"`, `"response format"`, `"text.format"`, `"structured output"`, `"invalid schema"`).
   - Fix unconditional `Thinking: "off"` in `synthesizeRequest` (line 356): derive the lowest supported thinking level from the model's `schema.ThinkingOptions` (passed in from `SynthesizeReporter` or queried via `provider.ThinkingOptionsFor`): use `"off"` only when `"off"` or `"none"` is supported, otherwise pick the lowest supported effort (or leave `Thinking: ""` if none applies), and attach `ThinkingOptions` on `schema.ChatRequest` so providers validate effort accurately.
3. In `internal/acp/synthesize.go`:
   - Wrap `ctx` with `runCtx, cancelReq := cancellable(ctx); defer cancelReq()` at the start of `SynthesizeReport`, and derive `synthCtx, cancel := context.WithTimeout(runCtx, hostSynthesizeTimeout)`.
   - Look up any configured model pricing override from `cfg.Models.Overrides[name+"/"+modelID]` (and pass `override.Pricing` into `pricing.Lookup(name, modelID, overridePricing, nil)` and `pricing.Known(name, modelID, overridePricing)`).
   - Resolve `thinkingOpts := provider.ThinkingOptionsFor(config.DataDir(r.home), name, pc, modelID, overrideThinking)` (where `overrideThinking` is `cfg.Models.Overrides[name+"/"+modelID].Thinking` if configured) and pass it to `agent.SynthesizeFactoryReport` (or via a clean optional helper/struct field so existing callers remain clean).
4. Add unit tests:
   - Responses API request serialization emits flat `text.format` (`type`, `name`, `strict`, `schema` at top level, no nested `json_schema`).
   - `synthesizeDowngrade` selects `synthesizeTierTool` for `openai_codex` (`StructuredOutput: true, JSONMode: false, ToolCalling: true`) and never returns `synthesizeTierObject` when `JSONMode == false`.
   - `synthesizeSchemaRejected` returns `false` for generic HTTP 400s (e.g. `"400 bad request: invalid reasoning effort"`).
   - Synthesis on a reasoning-only model (`o3` / Codex where `"off"`/`"none"` is unsupported) does not send `"off"`/`"none"`.
   - `SynthesizeReporter.SynthesizeReport` applies `[models.overrides.<ref>.pricing]` and cancels on `$/cancel_request`.

**Verify:**
```bash
go test ./internal/llm/provider/... ./internal/agent -run "TestSynthesize" ./internal/acp -run "TestSynthesize" -v
```

---

### Task 3: Fix `factoryTurnEvidence` (`step.narration`), `FinalMessage` cap, `FindingAnswers` normalization, OCR RunID clipping, and `resolveTurnReport` error classification

**Files:**
- `web/bridge/factory_synthesize.go`
- `web/bridge/factory_synthesize_test.go`

**Changes:**
1. In `web/bridge/factory_synthesize.go`:
   - In `factoryTurnEvidence` (lines 256-343):
     - Decode `Step *struct { Narration []string \`json:"narration"\` } \`json:"step"\`` on each stack node alongside `Message`.
     - Collect recent assistant messages from **both** `node.Kind == "step"` (when `node.Parent == out.TurnID` and `node.Step != nil`, walking `node.Step.Narration` in reverse) and `node.Kind == "message"` (`role == "assistant"`), respecting `factorySynthRecentMax` and `factorySynthTailMaxRunes`, then reversing to chronological order.
   - Add a `FinalMessage` rune cap (`factorySynthFinalMaxRunes = 65_536`) in `factorySynthRequest` construction: when `FinalMessage` exceeds the cap, preserve head + tail with an explicit truncation notice so the JSON-RPC frame always stays safely below `acp.Server`'s 1 MiB line limit.
   - In `factoryReportFromSynthesis` (lines 784-787): normalize `answers := factorySynthFindingAnswers(res.FindingAnswers)` **before** calling `factoryFindingAnswersComplete(answers, requiredAnswers)`, and reject duplicate IDs with conflicting `Fixed` booleans.
   - In `factoryResolveOCRDispositions` (lines 931-949): clip/sanitize `d.RunID` to single-line `factoryOCRMaxRunIDBytes` (never persisting unbounded/control-char model strings).
   - In `resolveTurnReport` (lines 1123-1130):
     - If `ctx.Err() != nil`, return `ctx.Err()` directly (never misclassifying cancellation/yield as `ErrFactoryInvalidResult`).
     - Distinguish semantic report failures (e.g. `outcome == "incomplete"`, validation errors from `factoryReportFromSynthesis` / `ErrFactoryInvalidResult`) from transport/timeout/control-agent/provider errors (`ErrFactoryUncertain`, preserving `%w` error chains) so a transient control-agent restart or provider 429 does not permanently fail a completed worker turn.
2. Add tests in `web/bridge/factory_synthesize_test.go`:
   - Real `kind: "step"` (`step.narration`) nodes with a short `"Done."` final message (and empty final message) populate `RecentAssistantMessages` in chronological order.
   - Oversized `FinalMessage` (> 65,536 runes) is bounded cleanly while preserving head and tail.
   - Whitespace-padded `FindingAnswers` IDs pass completeness; conflicting duplicate `FindingAnswers` IDs are rejected.
   - `resolveTurnReport` preserves `context.Canceled` and classifies transport/timeout errors as `ErrFactoryUncertain` rather than `ErrFactoryInvalidResult`.
   - `factoryResolveOCRDispositions` sanitizes oversized/control-char `RunID`.

**Verify:**
```bash
go test ./web/bridge -run "TestFactorySynth|TestResolveTurnReport|TestWebIsStdlibOnly" -v
go test ./internal/agent/... ./internal/acp/... ./internal/llm/provider/...
```

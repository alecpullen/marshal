# Factory Report Synthesis: Panic Fix, Real Turn Evidence, Codex/Responses API, and Error/Validation Hardening

## Problem

Auditing both sides of Factory report synthesis (`internal/agent/report_synth.go`, `internal/acp/synthesize.go`, `internal/llm/provider/openai_compatible_responses.go`, and `web/bridge/factory_synthesize.go`) on `origin/main` revealed three P0 defects and several high-impact validation/error-handling bugs:

1. **Deterministic slice-bounds panic in `synthesizeTrimToTotal` (`internal/agent/report_synth.go:1018-1023`).**
   - `for i := range n.Excerpts` deletes excerpts with `Code == ""` via `n.Excerpts = append(n.Excerpts[:i], n.Excerpts[i+1:]...)` and runs `i--`. In Go, `range` captures the initial slice length and overwrites `i` on every iteration, so any over-budget narration (> 24,000 runes) with >= 2 excerpts where a non-last excerpt has empty `Code` deterministically panics (`index out of range`), crashing `host/synthesize_report` and failing an already-completed implementer round.
2. **`factoryTurnEvidence` misses all intermediate assistant messages on real turns (`web/bridge/factory_synthesize.go:256-267, 320-343`).**
   - Both native Marshal workers (`internal/agent/runner.go`) and external ACP workers (`internal/extagent/transcript.go`) emit intermediate assistant narrations via `State.AddNarration`, which `viewmodel.Project` (`internal/viewmodel/stack.go:470-481`) projects onto `kind: "step"` nodes (`step.narration: []string`), never `kind: "message"` nodes.
   - `factoryTurnEvidence` only reads `node.Kind == "message"` (`role == "assistant"`), so on real turns `RecentAssistantMessages` is always empty. Any worker that writes findings/work details during tool steps and finishes with a short stub (`"Done."`, < 200 runes) or empty final message loses its findings or fails with `no new final report in turn`.
3. **Report synthesis is broken on `openai_codex` and OpenAI Responses API / reasoning-only models:**
   - **Nested `json_schema` shape (`internal/llm/provider/openai_compatible_responses.go:88-90, 372-375`):** `responsesText` embeds `*schema.ResponseFormat` directly, producing `text.format: {"type":"json_schema","json_schema":{"name":...,"strict":true,"schema":...}}`. The Responses API requires `name`, `strict`, and `schema` flattened directly on `text.format` (HTTP 400).
   - **Dead-code `synthesizeDowngrade` (`internal/agent/report_synth.go:332-341`):** `synthesizeDowngrade(caps)` checks `case caps.StructuredOutput` first (always true when downgrading from `synthesizeTierSchema`), making `case caps.ToolCalling` unreachable and ignoring `caps.JSONMode`. On `openai_codex` (`StructuredOutput: true, JSONMode: false, ToolCalling: true`), it downgrades to `json_object`, which fails with HTTP 400 again.
   - **Unconditional `Thinking: "off"` (`report_synth.go:356`):** Translates to `"effort": "none"` / `"reasoning_effort": "none"`, which Codex and reasoning-only models (`o3`, `o4-mini`) reject with HTTP 400. Because `synthesizeSchemaRejected` (`report_synth.go:512-531`) matches any `"400"`, it wastes the single retry downgrading the schema while still sending `"effort": "none"`.
4. **Missing host `RequiredAnswers` validation & conflict-prone `FindingAnswers` (`report_synth.go:251, 577, 770-829, 1210`, `factory_synthesize.go:784-787, 1070-1080`).**
   - `SynthesizeFactoryReport` does not pass `params.ReviewContext` into `synthesizeParse`, so omitted required finding IDs bypass Attempt 2 (`synthesizeRepairPrompt`) and fail later on the bridge.
   - `synthesizeUserPrompt:1210` omits `|| len(r.RequiredAnswers) > 0` from its guard.
   - `factoryReportFromSynthesis:784` runs `factoryFindingAnswersComplete` before `factorySynthFindingAnswers` trims whitespace, and neither host nor bridge rejects duplicate `findingAnswers` with conflicting `Fixed` booleans.
5. **`resolveTurnReport` flattens transient/cancellation errors into permanent `ErrFactoryInvalidResult` (`web/bridge/factory_synthesize.go:1123-1130`, `internal/acp/synthesize.go:70, 98`).**
   - Wrapping every non-`ErrUnsupported` error with `fmt.Errorf("%w: %v", ErrFactoryInvalidResult, err)` severs `context.Canceled`, `context.DeadlineExceeded`, control-agent restarts, and provider 429s, causing the controller to confirm a permanent worker failure instead of yielding/leaving the turn re-synthesizable (`ErrFactoryUncertain`).
   - `(*SynthesizeReporter).SynthesizeReport` also does not wrap `ctx` with `cancellable(ctx)`, so a `$/cancel_request` from the bridge cannot abort an in-flight synthesis call.
6. **Robustness & usage attribution gaps:**
   - `FinalMessage` in `factorySynthRequest` has no rune cap and can blow `acp.Server`'s 1 MiB JSON-RPC frame cap or overflow synthesis context.
   - Attempt 2 repair appends `{Role: "assistant", Content: ""}` when `raw == nil` (dropped by Anthropic's message adapter) and ignores `FinishReason == "length"`.
   - `synthesizeExtractJSON` stops at the first `{` in prose instead of trying fenced JSON blocks or subsequent `{...}` objects.
   - `SynthesizeReporter.SynthesizeReport` (`internal/acp/synthesize.go:110, 118`) passes `nil` pricing override to `pricing.Lookup`/`pricing.Known`, ignoring `[models.overrides.<ref>.pricing]`.
   - `synthesizeNormalizeReview` (`report_synth.go:777-782`) returns early on `!*res.InputsAccessible` without clearing `res.OCRDispositions`, and `factoryResolveOCRDispositions` (`factory_synthesize.go:931-949`) does not clip/sanitize `d.RunID` when mismatched.

## Goals & Decisions

1. **Zero-panic narration clamping (`internal/agent/report_synth.go`):**
   - Replace the `range` slice-deletion loop in `synthesizeTrimToTotal` with safe in-place compaction (`kept := n.Excerpts[:0]`), and skip empty-code excerpts cleanly in `synthesizeClampNarration`.
2. **Real `step.narration` turn evidence (`web/bridge/factory_synthesize.go`):**
   - Decode `Step *struct { Narration []string \`json:"narration"\` } \`json:"step"\`` on `session/stack` nodes in `factoryTurnEvidence`, collecting non-empty narrations from both `kind: "step"` (`parent == out.TurnID`) and `kind: "message"` (`role == "assistant"`) in reverse chronological order within `factorySynthRecentMax` and `factorySynthTailMaxRunes`, then reversing to chronological order.
   - Cap `FinalMessage` (e.g. `factorySynthFinalMaxRunes = 65_536`, preserving head + tail with an explicit truncation notice) so synthesis requests always fit comfortably inside `acp.Server`'s 1 MiB frame limit.
3. **Working Responses API / Codex / reasoning-model synthesis (`internal/llm/provider/openai_compatible_responses.go`, `internal/acp/synthesize.go`, `internal/agent/report_synth.go`):**
   - Serialize `responsesText.Format` using a dedicated flat Responses API struct (`type`, `name`, `strict`, `schema` at top level when `Type == "json_schema"`, and `type` alone for `json_object`/`text`).
   - Fix `synthesizeDowngrade(caps)`: prefer `synthesizeTierTool` when `caps.ToolCalling` is true (preserving strict schema enforcement via `emit_factory_report`), else `synthesizeTierObject` only when `caps.JSONMode` is true, else `synthesizeTierText`.
   - Resolve the target model's `ThinkingOptions` (via `provider.ThinkingOptionsFor` or passing `ThinkingOptions` into `SynthesizeFactoryReport` / `synthesizeRequest`): set `Thinking: "off"` only when `"off"`/`"none"` is supported by the model; otherwise pick the lowest supported effort (or omit `Thinking` when the model has no thinking option or rejects `"off"`).
   - Narrow `synthesizeSchemaRejected(err)` so bare `"400"` without a schema/format keyword (`json_schema`, `json schema`, `response_format`, `response format`, `structured output`, `invalid schema`, `text.format`) no longer triggers a bogus schema downgrade on unrelated 400s (auth, reasoning effort, context length).
4. **Host `RequiredAnswers` validation, conflict-safe `FindingAnswers`, repair-turn quality & pricing (`internal/agent/report_synth.go`, `internal/acp/synthesize.go`, `web/bridge/factory_synthesize.go`):**
   - Pass `params.ReviewContext` into `synthesizeParse` / `synthesizeNormalizeReview`: when `outcome == "complete"` and `*res.InputsAccessible`, verify every `RequiredAnswers` ID is present and no ID appears with conflicting `Fixed` values, returning an actionable error for Attempt 2 repair. Clear `res.OCRDispositions = nil` when `!*res.InputsAccessible`.
   - Include `|| len(r.RequiredAnswers) > 0` in `synthesizeUserPrompt`'s review-context guard.
   - In `factoryReportFromSynthesis`: normalize `FindingAnswers` (`factorySynthFindingAnswers`) *before* `factoryFindingAnswersComplete`, and reject conflicting duplicate IDs. Also clip/sanitize `d.RunID` in `factoryResolveOCRDispositions`.
   - On Attempt 2 repair: never append an empty assistant message (use `string(raw)` when non-empty, else a capped snippet of `out.text`, else a non-empty fallback marker); detect `ev.FinishReason == "length"` and return a clear truncation error so Attempt 2 asks for a concise report.
   - Improve `synthesizeExtractJSON` to prefer fenced JSON blocks when present and scan subsequent balanced `{...}` candidates if an earlier brace span in prose is not valid JSON.
   - In `internal/acp/synthesize.go`: wrap `ctx` with `cancellable(ctx)`, and resolve `cfg.Models.Overrides[name+"/"+modelID].Pricing` (passing it to `pricing.Lookup` and `pricing.Known`).
5. **Preserve error semantics in `resolveTurnReport` (`web/bridge/factory_synthesize.go`):**
   - Return `ctx.Err()` directly when `ctx.Err() != nil` (never wrapping cancellation as `ErrFactoryInvalidResult`).
   - Preserve error wrapping (`%w`) and distinguish semantic synthesis/report failures (`ErrFactoryInvalidResult`) from transport/timeout/control-agent/rate-limit failures (`ErrFactoryUncertain` or unwrapped retryable error) so completed turns survive transient control-agent or provider interruptions.

## Non-Goals

- Changing `web/bridge/child.go`'s `$/cancel_request` sender (handled in `factory-ocr-4-lifecycle` alongside `(*ocrHost).Review`).
- Changing `factory_controller.go`'s `factoryFindingAnswerFixed` or round convergence (handled in `factory-prompts-2-convergence`).

## Verification

- `go test ./internal/agent/... ./internal/acp/... ./internal/llm/provider/... ./web/bridge/...` passes (including `TestWebIsStdlibOnly` and new unit/integration tests for every fix above).

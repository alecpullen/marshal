---
key: factory-report-synthesis-1
needs: []
---

# Factory Report Synthesis 1: Synthesis Engine and `host/synthesize_report` ACP RPC

Date: 2026-12-12
Design: `docs/studio-fleet-factory/factory-report-synthesis-design.md` (decisions D1–D8)
Authored against `main` at `0c0f0163`.

## Goal

Implement the agent-side report synthesis engine and expose it as a stateless host-level ACP method `host/synthesize_report` on the `marshal acp` server. No bridge worker behavior or factory prompts change in this plan; everything ships behind the new RPC with full unit test coverage.

## Scope and files owned

- **Create**: `internal/acpwire/synthesize.go`
- **Create**: `internal/agent/report_synth.go`
- **Create**: `internal/agent/report_synth_test.go`
- **Create**: `internal/acp/synthesize.go`
- **Create**: `internal/acp/synthesize_test.go`
- **Modify**: `internal/acp/host.go` (register `host/synthesize_report` in `registerHandlers`, refusing viewers)

Do **not** modify `web/bridge/contract/viewers.go` (`ContainerViewerMethods` must NOT contain `host/synthesize_report`), and do **not** modify any files under `web/` or `app/`.

## Tasks

### Task 1 — Wire types in `internal/acpwire/synthesize.go`

Add `internal/acpwire/synthesize.go` (package `acpwire`, Go stdlib imports only, strict camelCase JSON tags so `internal/acpwire/rules_test.go` passes):

- Constant `MethodHostSynthesizeReport = "host/synthesize_report"`.
- `SynthesizeReportParams`:
  - `Role string` (`json:"role"`) — `"implementer"` or `"reviewer"`
  - `TaskTitle string` (`json:"taskTitle,omitempty"`)
  - `Plan string` (`json:"plan,omitempty"`)
  - `FinalMessage string` (`json:"finalMessage"`)
  - `RecentAssistantMessages []string` (`json:"recentAssistantMessages,omitempty"`)
  - `GitContext *SynthesizeGitContext` (`json:"gitContext,omitempty"`)
  - `ReviewContext *SynthesizeReviewContext` (`json:"reviewContext,omitempty"`)
  - `Routing *SynthesizeRouting` (`json:"routing,omitempty"`) — `{Model string "json:\"model,omitempty\"", Thinking string "json:\"thinking,omitempty\"", Role string "json:\"role,omitempty\""}`
- `SynthesizeGitContext`: `BaseSHA`, `HeadSHA`, `Commits`, `DiffStat` (`baseSha`, `headSha`, `commits`, `diffStat`).
- `SynthesizeReviewContext`: `BaseSHA`, `HeadSHA`, `EarlierFindings []string` (`baseSha`, `headSha`, `earlierFindings`).
- `SynthesizeReportResult`:
  - `Outcome string` (`json:"outcome"`) — `"complete"`, `"needs_input"`, or `"incomplete"`
  - `Summary string` (`json:"summary,omitempty"`)
  - `Question string` (`json:"question,omitempty"`)
  - `Reason string` (`json:"reason,omitempty"`)
  - `InputsAccessible *bool` (`json:"inputsAccessible,omitempty"`)
  - `Findings []SynthesizeFinding` (`json:"findings,omitempty"`)
  - `Narration *SynthesizeNarration` (`json:"narration,omitempty"`)
  - `Model string` (`json:"model,omitempty"`)
  - `Attempts int` (`json:"attempts,omitempty"`)
- `SynthesizeFinding`: `Severity`, `Title`, `Path`, `Line int`, `Body` (`severity`, `title`, `path`, `line`, `body`).
- `SynthesizeNarration`: `Issue`, `Approach`, `ExistingBehaviour`, `Alternatives`, `Tradeoffs`, `Choice`, `Verification`, `Limitations`, `Excerpts []SynthesizeExcerpt`.
- `SynthesizeExcerpt`: `Path`, `Lang`, `Code`.

Verify `go test ./internal/acpwire/...` passes `TestWireImportsOnlyTheStandardLibrary` and all JSON naming rule tests.

### Task 2 — Synthesis engine in `internal/agent/report_synth.go`

Implement `SynthesizeFactoryReport(ctx context.Context, p provider.Provider, model string, params acpwire.SynthesizeReportParams) (acpwire.SynthesizeReportResult, error)`:

1. **Input validation**: require `p != nil`, `model != ""`, `role` in `{"implementer", "reviewer"}`, and non-empty `finalMessage` (or at least one non-empty entry in `recentAssistantMessages`).
2. **Role-specific JSON Schemas** (embedded `json.RawMessage` constants):
   - Implementer schema: `outcome` enum `["complete", "needs_input", "incomplete"]`, `summary`, `question`, `reason`, `narration` (`issue`, `approach`, `existingBehaviour`, `alternatives`, `tradeoffs`, `choice`, `verification`, `limitations`, `excerpts`: `[{path, lang, code}]`).
   - Reviewer schema: `outcome` enum `["complete", "needs_input", "incomplete"]`, `summary`, `question`, `reason`, `inputsAccessible` (boolean), `findings` (`[{severity: "blocking"|"should-fix"|"nit", title, path, line, body}]`).
3. **System and user prompts**:
   - Explicitly prohibit fabricating `complete` for an unfinished/abandoned turn (use `outcome: "incomplete"` with a clear `reason`).
   - For implementers: ground `narration` in `finalMessage`, `recentAssistantMessages`, and `gitContext`; require `narration.issue` and `narration.approach` on `complete`; preserve any mention of discarded/abandoned subagents in `narration.limitations` verbatim; only emit repository-relative excerpt paths.
   - For reviewers: never drop or downgrade any finding (`blocking` / `should-fix` / `nit`); preserve exact earlier finding titles when re-reported; set `inputsAccessible: false` with a `reason` naming the unreadable input whenever the reviewer reported it could not access a required input; emit `findings: []` only when the reviewer actually completed the review with no findings.
4. **3-tier provider capability dispatch** (inspecting `caps := p.Capabilities()`):
   - **Tier 1 (`caps.StructuredOutput == true`)**: send `ResponseFormat: &schema.ResponseFormat{Type: "json_schema", JSONSchema: &schema.JSONSchemaSpec{Name: "factory_report", Strict: true, Schema: roleSchema}}`. If the provider returns an HTTP 400 / invalid-schema error, downgrade the retry to `ResponseFormat: &schema.ResponseFormat{Type: "json_object"}` (or Tier 2/3 if unavailable).
   - **Tier 2 (`!caps.StructuredOutput && caps.ToolCalling`)**: pass a single `schema.ToolDefinition{Name: "emit_factory_report", Description: "...", Parameters: roleSchema}` with `ToolChoice: "required"`. Extract JSON from the matching `emit_factory_report` tool call's `Args` on `ChatEventDone.ToolCalls`; if no tool call arrived, fall back to extracting JSON from accumulated answer text.
   - **Tier 3 (neither)**: JSON-only system prompt; extract JSON from fenced or raw answer text.
   - Always set `Stream: true`, `Thinking: "off"`, and `Temperature: &zero` (omitting `Temperature` if `caps.TemperatureLocked` is true). Ignore `schema.DeltaThinking` deltas; return on `ChatEventError` / `ChatEventInterrupted` / stream ending without `ChatEventDone`.
5. **Post-parse normalization, clamping, and semantic validation**:
   - Validate `outcome` in `{"complete", "needs_input", "incomplete"}`.
   - On `needs_input`: require non-empty `question` and `reason`.
   - On `complete`: require non-empty `summary`.
   - For implementer `complete`: require non-nil `narration` with non-empty `issue` and `approach`. Clamp narration fields cleanly to Marshal's bounds (`8,000` runes per section, `4,000` runes per excerpt, max `6` excerpts, `24,000` total runes, `260` runes per path, `32` runes per lang), dropping any excerpt with an invalid non-repo-relative path or backtick/control-char lang tag instead of rejecting the whole report.
   - For reviewer `complete`: require non-nil `inputsAccessible`; if `*inputsAccessible == true`, normalize nil `findings` to empty slice `[]`, derive missing `title` from first non-empty line of `body` (capped at 80 runes with `…`), drop nameless `nit`, and validate every remaining finding has non-empty `title` and severity in `{"blocking", "should-fix", "nit"}`.
   - On `incomplete`: preserve `reason` (defaulting to a concise explanation if empty).
6. **1 bounded repair retry**:
   - At most 2 attempts total (`Attempts: 1` or `2`).
   - If attempt 1 returns unparseable text or fails semantic validation, send one follow-up turn appending the assistant output and a user message stating the exact error, then re-parse and re-validate.
   - Return an error if attempt 2 still fails.

### Task 3 — Unit tests in `internal/agent/report_synth_test.go`

Add comprehensive table-driven unit tests with fake `provider.Provider` implementations (no network):

- Tier 1 (`StructuredOutput: true`): implementer `complete` with narration + excerpts; reviewer `complete` with findings; reviewer `complete` with empty findings; `needs_input`; `incomplete`.
- Tier 1 HTTP 400 downgrade to `json_object` succeeds on retry.
- Tier 2 (`StructuredOutput: false, ToolCalling: true` — Anthropic and `ollama-cloud` shape): verifies `emit_factory_report` tool definition and `ToolChoice: "required"` are sent and `ToolCalls[0].Args` is parsed; verifies fallback when model emits text JSON instead of a tool call.
- Tier 3 (`StructuredOutput: false, ToolCalling: false`): extracts fenced and raw JSON from text.
- Repair retry: attempt 1 returns missing `narration.issue` or invalid severity -> attempt 2 receives exact error and succeeds (`Attempts == 2`); persistent failure after 2 attempts returns error.
- Narration clamping: oversized sections/excerpts/total runes are clamped cleanly within bounds; absolute/traversal excerpt paths (`/etc/passwd`, `../foo`) and backtick lang tags are dropped without failing synthesis.
- Reviewer `inputsAccessible: false` preserved accurately; `Temperature` omitted when `TemperatureLocked: true`; `Thinking: "off"` always set; `DeltaThinking` ignored.

### Task 4 — Host ACP handler in `internal/acp/synthesize.go`, `internal/acp/host.go`, and `internal/acp/synthesize_test.go`

1. Create `internal/acp/synthesize.go`:
   - `const hostSynthesizeTimeout = 60 * time.Second`.
   - Method `func (m *ConfigManager) SynthesizeReport(ctx context.Context, params json.RawMessage) (any, error)` (or dedicated helper sharing `m.home`, `m.load`, and an injectable provider factory `buildProvider func(name string, pc config.ProviderConfig, dataDir string, margin int) (provider.Provider, error)` defaulting to `provider.NewFromConfig`).
   - Unmarshal `acpwire.SynthesizeReportParams` (returning `invalidParamsError` on malformed JSON or missing required fields).
   - Resolve `(providerName, modelID, pc)` from user-global config (`m.load()`):
     1. If `params.Routing != nil && params.Routing.Model != ""`, parse with `routing.ParseModelRef`: if valid and `cfg.Providers[provName]` exists, use it.
     2. Otherwise (empty routing or external ACP agent not in `cfg.Providers`), resolve `routing.RoleImplementer` via `routing.NewStaticRouter(cfg.RoutingConfig())`; if unbound, fall back to `cfg.Models.Default`.
     3. If still no configured Marshal provider exists, return a clear error.
   - Bound `ctx` with `context.WithTimeout(ctx, hostSynthesizeTimeout)`.
   - Call `agent.SynthesizeFactoryReport(synthCtx, prov, modelID, p)`, stamp `res.Model = providerName + "/" + modelID`, and return `res`.
2. Wire in `internal/acp/host.go` inside `registerHandlers`:
   - If `viewer`: `srv.Handle(acpwire.MethodHostSynthesizeReport, refuse)` (returning `viewerLifecycleRefusal()`).
   - Else: `srv.Handle(acpwire.MethodHostSynthesizeReport, cfgMgr.SynthesizeReport)`.
3. Add `internal/acp/synthesize_test.go`:
   - Valid `routing.model` resolves that provider/model and returns synthesized result with `model` and `attempts`.
   - Empty `routing` falls back to configured `implementer` / `default` slot.
   - Non-Marshal `routing.model` (e.g. external agent ref) falls back to configured Marshal `implementer` / `default` slot.
   - No configured provider returns explicit error.
   - Viewer connection refuses `host/synthesize_report` with `viewerLifecycleRefusal()`.
   - Assert `acpwire.MethodHostSynthesizeReport` is **not** present in `web/bridge/contract` `ContainerViewerMethods` (or mirror the pattern in `internal/acp/external_agents_test.go` checking viewer refusal on `registerHandlers`).

## Verification

Run and ensure all pass with zero warnings:

```bash
go test ./internal/acpwire/... ./internal/agent/... ./internal/acp/...
go test ./web/bridge -run TestWebIsStdlibOnly
go vet ./internal/acpwire/... ./internal/agent/... ./internal/acp/...
```

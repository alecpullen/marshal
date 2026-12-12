# Studio-Side Factory Report Synthesis

Date: 2026-12-12
Status: Approved direction (Mode A — always synthesize on the work item's implementer model).
Authored against `main` at `0c0f0163`.

## Context and problem

Today, every factory implementer and reviewer turn is required to end with a hand-serialized fenced JSON `FactoryReport` block (`web/bridge/factory_prompts.go:851`, `web/bridge/factory_prompts.go:167`). That block forces the coding or reviewing model to reproduce:

- Machine-owned identifiers (`operationId`, `continuationId`, `baseSha`, `headSha`) that the bridge already knows before dispatching the turn.
- A deeply nested `narration` JSON object (`issue`, `approach`, `existingBehaviour`, `alternatives`, `tradeoffs`, `choice`, `verification`, `limitations`, and `excerpts` with escaped multi-line code blocks) — or a structured `findings` array with strict enum severities (`blocking`, `should-fix`, `nit`).

In live factory operation, this contract is a recurring failure mode:

1. **Missing fences or malformed JSON** (for example item `0C7F28`, where the model finished cleanly and wrote valid report fields without a ` ```json ` fence; or items where escaped code snippets in `excerpts` break JSON syntax or exceed `factoryNarrationMax*` rune limits).
2. **Stale IDs copied from earlier turns** (a resumed worker copies an earlier round's `operationId` or omits `continuationId`).
3. **Narration written as prose above the JSON block** instead of inside `"narration": {...}`, causing `ParseFactoryReport` to reject an otherwise completed, tested, committed implementation round as `ErrFactoryInvalidResult`.
4. **Wasted compute and manual recovery**: every report rejection discards or stalls a completed turn and forces a human retry or a fresh repair round even when the branch diff and review analysis are sound.

The root cause is asking the worker agent — whose job is to inspect code, edit files, run tests, or audit a diff — to double as a strict JSON serializer after a long multi-step tool loop.

## Approved direction

**Mode A (always synthesize) on the work item's implementer model:**

1. **Workers finish in plain markdown.** Factory implementer and reviewer prompts stop asking workers to emit fenced JSON reports, `operationId`, `continuationId`, `baseSha`, `headSha`, or escaped JSON `narration`. Workers write a normal engineering summary / review in plain markdown.
2. **The bridge always synthesizes the canonical `FactoryReport`.** Immediately after `PromptResult` returns `stopReason == "end_turn"`, the bridge extracts the worker's turn output (plus local git context for implementers), calls a stateless host-level ACP RPC `host/synthesize_report` on the bridge's control agent, deterministically stamps all machine-known fields, and validates the resulting `FactoryReport`.
3. **Synthesis always uses the item's implementer model.** `approval.Config.ImplementerRouting` (resolved with role `"implementer"`) runs synthesis for both implementer and reviewer turns. No separate synthesizer routing configuration is introduced.

## Scope and boundaries

- **Agent side (`internal/acpwire`, `internal/agent`, `internal/acp`)**: owns the wire types, JSON schemas, provider capability dispatch, structured-output / tool-calling / fallback synthesis loop, narration clamping, and the `host/synthesize_report` ACP handler.
- **Bridge side (`web/bridge`)**: stays strictly Go standard-library-only (`TestWebIsStdlibOnly` in `web/bridge/boundary_test.go`). Calls `host/synthesize_report` over the control agent (`f.controlCall`), collects turn text and local git context, stamps deterministic fields, enforces safety invariants, and sends plain-markdown worker prompts.
- **No `web/bridge/contract` or Flutter Studio (`app/`) changes required**: the synthesized result populates the existing `contract.FactoryReport` wire type unchanged. No Dart contract regeneration or UI changes are needed.

---

## §1 Architecture and ownership

```
  Worker session (native / container / external ACP)
    │  plain markdown prompt (BuildFactoryPrompt / BuildFactoryContinuationPrompt)
    ▼
  PromptResult(...) → end_turn
    │
    ▼
  web/bridge (stdlib only)
    ├── Read session/stack (extract final message + short-final tail fallback)
    ├── (implementer) Collect local gitContext (git log + git diff --stat vs base)
    ├── Resolve synthesis routing = approval.Config.ImplementerRouting (role: "implementer")
    ├── Call f.controlCall(ctx, "host/synthesize_report", params, false)
    │         │
    │         ▼  JSON-RPC over control agent stdio (host process)
    │   internal/acp (host.go + synthesize.go)
    │     ├── Refused on viewer connections; NOT in contract.ContainerViewerMethods
    │     ├── Resolve provider + model from user config + routing (fallback: implementer / default)
    │     └── Call internal/agent.SynthesizeFactoryReport(ctx, provider, model, req)
    │           ├── Tier 1: ResponseFormat json_schema (with 400 -> json_object fallback)
    │           ├── Tier 2: Synthetic tool emit_factory_report (ToolChoice: "required")
    │           ├── Tier 3: JSON-only prompt + fenced/raw JSON extraction
    │           ├── 1 bounded repair retry on parse/schema failure
    │           └── Clamp narration lengths/counts cleanly
    │         │
    │         ▼  SynthesizeReportResult JSON
    ├── Stamp deterministic fields: operationId, continuationId, baseSha, headSha
    ├── Enforce safety invariants:
    │     • outcome == "incomplete" -> ErrFactoryInvalidResult (never fabricate complete)
    │     • reviewer inputsAccessible == false -> convert to needs_input (preserve existing rule)
    │     • validateFactoryNarration + finding severity/title validation
    └── Return FactoryOutcome{Report: &report, ...}
```

### Why the control agent (`f.controlCall`)?

The bridge already supervises a long-lived host-process `marshal acp` control agent (`web/bridge/control.go`) for stateless host RPCs (`config/*`, `workspace/*`, `agent_registry/*`). Hosting `host/synthesize_report` on the control agent gives four clean properties:

1. **Zero worker session mutation.** The worker's `session.State`, transcript, and KV-cache prompt prefix (`TestPromptPrefixStableAcrossSteps`) are untouched.
2. **Never wakes a parked implementer.** Synthesizing a reviewer's report does not need the implementer's runtime or a project child to be running.
3. **Uniform across worker runtimes.** Native workers, containerized workers, and external ACP agents (`claude`, `codex`, etc.) all go through the exact same bridge -> control-agent path.
4. **Clean downgrade semantics.** `f.controlCall` automatically turns JSON-RPC `-32601` (method not found) into `ErrUnsupported`, allowing a mixed-version bridge talking to an older `marshal` binary to fall back cleanly to `ParseFactoryReport`.

---

## §2 ACP contract (`host/synthesize_report`)

Defined in `internal/acpwire/synthesize.go` (stdlib-only, strict camelCase JSON tags complying with `internal/acpwire/rules_test.go`) and mirrored as stdlib structs in `web/bridge/factory_synthesize.go`.

Method constant: `acpwire.MethodHostSynthesizeReport = "host/synthesize_report"`.

### Request (`SynthesizeReportParams`)

```json
{
  "role": "implementer | reviewer",
  "taskTitle": "string",
  "plan": "string (optional, truncated to budget)",
  "finalMessage": "string",
  "recentAssistantMessages": ["string"],
  "gitContext": {
    "baseSha": "string",
    "headSha": "string",
    "commits": "string (git log --format='%h %s' base..head)",
    "diffStat": "string (git diff --stat base..head)"
  },
  "reviewContext": {
    "baseSha": "string",
    "headSha": "string",
    "earlierFindings": ["round 1 [should-fix] title (path)"]
  },
  "routing": {
    "model": "provider/model",
    "thinking": "",
    "role": "implementer"
  }
}
```

- `finalMessage` is required (or `recentAssistantMessages` non-empty when the final node is empty/short).
- `gitContext` is populated only for `role == "implementer"`.
- `reviewContext` is populated only for `role == "reviewer"`.
- `routing` carries the work item's `approval.Config.ImplementerRouting` with `role: "implementer"`. May be omitted/empty.
- Notice `operationId` and `continuationId` are **not** sent to the model — the bridge stamps them deterministically after synthesis returns.

### Response (`SynthesizeReportResult`)

```json
{
  "outcome": "complete | needs_input | incomplete",
  "summary": "string",
  "question": "string",
  "reason": "string",
  "inputsAccessible": true,
  "findings": [
    {
      "severity": "blocking | should-fix | nit",
      "title": "string",
      "path": "string",
      "line": 0,
      "body": "string"
    }
  ],
  "narration": {
    "issue": "string",
    "approach": "string",
    "existingBehaviour": "string",
    "alternatives": "string",
    "tradeoffs": "string",
    "choice": "string",
    "verification": "string",
    "limitations": "string",
    "excerpts": [
      { "path": "repo/relative/path.go", "lang": "go", "code": "..." }
    ]
  },
  "model": "provider/model",
  "attempts": 1
}
```

- `inputsAccessible` is `*bool` (present only for `role == "reviewer"`).
- `findings` is present only for `role == "reviewer"` (non-nil slice `[]` when zero findings).
- `narration` is present only for `role == "implementer"` when `outcome == "complete"`.
- `model` and `attempts` are diagnostic metadata for logging/observability.

### Security and viewer isolation

- Registered in `internal/acp/host.go` (`registerHandlers`):
  - On non-viewer connections (supervising bridge connection): serves `host/synthesize_report`.
  - On viewer connections (`viewer == true`): returns `viewerLifecycleRefusal()`, matching `config/external_agents` and `agent_registry/*`.
- **Must NOT** be added to `contract.ContainerViewerMethods` (`web/bridge/contract/viewers.go`). Containerized viewer sockets cannot invoke it; a dedicated test pins both the viewer refusal and absence from `ContainerViewerMethods`.

---

## §3 Provider strategy and structured output enforcement

Marshal supports four provider backends (`internal/llm/provider/factory.go`), each with different structured-output guarantees:

| Provider | `caps.StructuredOutput` | `caps.ToolCalling` | Synthesis mechanism |
|---|---|---|---|
| `openai_compatible` | `true` (default) | `pc.ToolCalling` | Tier 1: `ResponseFormat{Type: "json_schema", Strict: true}` -> fallback to `json_object` on HTTP 400 |
| `openai_codex` | `true` | `true` | Tier 1: `ResponseFormat{Type: "json_schema", Strict: true}` (Responses API `text.format`) |
| `ollama` (local with `structured_output = true`) | `true` | `pc.ToolCalling` | Tier 1: `ResponseFormat{Type: "json_schema"}` (native Ollama `format` grammar) |
| `anthropic` | `false` (`anthropic.go:501` drops `ResponseFormat`) | `true` | Tier 2: synthetic tool `emit_factory_report` with `Parameters: schema`, `ToolChoice: "required"` |
| `ollama` (e.g. `ollama-cloud`, `structured_output = false` — `factory.go:82-89`) | `false` | `true` | Tier 2: synthetic tool `emit_factory_report` with `Parameters: schema`, `ToolChoice: "required"` |
| Any provider with both `false` | `false` | `false` | Tier 3: JSON-only system prompt + fenced/raw JSON extraction |

### Important provider nuances

1. **Why Tier 2 matters on `ollama-cloud` and Anthropic.** `internal/llm/provider/factory.go:82-89` explicitly sets `StructuredOutput = false` for Ollama providers unless `structured_output = true` is opted in, because `ollama.com` cloud silently ignores `format` constraints. Likewise `internal/llm/provider/anthropic.go:498-527` intentionally ignores `ResponseFormat` and maps `ToolChoice: "required"` to `{"type": "any"}`. Using a single synthetic tool `emit_factory_report` whenever `!caps.StructuredOutput && caps.ToolCalling` works natively on both Anthropic and `ollama-cloud` with **zero changes to `anthropic.go` or `ollama_native.go`**.
2. **Stream collection for both tool calls and text.** `provider.Chat(ctx, req)` streams `schema.ChatEvent` values: answer text arrives in `ChatEventDelta` (`Kind == DeltaAnswer`; `DeltaThinking` is ignored), and tool calls arrive in `ChatEventDone.ToolCalls` (`internal/llm/schema/event.go:62-64`). In Tier 2, the synthesizer prefers the `emit_factory_report` tool call's `Args`; if a provider ignores `ToolChoice: "required"` and emits JSON in text instead, the synthesizer extracts JSON from the accumulated text before falling back to a repair retry.
3. **Streaming enabled.** `OpenAICodex` only accepts `Stream: true` (`openai_codex.go:62`), and every Marshal provider implements `Chat(ctx, req)` with `Stream: true`. The synthesizer always sets `Stream: true` and drains the event channel.
4. **Zero thinking & deterministic temperature.** The synthesizer sets `Thinking: "off"` (ignored by providers without reasoning capability) and `Temperature: 0.0` (omitted when `caps.TemperatureLocked == true`).
5. **Bounded repair retry.** Every synthesis call gets at most **2 attempts** (1 initial + 1 repair retry):
   - If Tier 1 gets an HTTP 400 / unsupported `json_schema` error from a proxy, the retry downgrades to `ResponseFormat{Type: "json_object"}` (or Tier 2/3 if `ToolCalling`/bare) rather than failing immediately.
   - If the returned JSON fails unmarshalling or semantic validation (e.g. missing required `narration.issue` on `complete`, invalid finding severity, missing `question`/`reason` on `needs_input`), the single repair turn appends the assistant's invalid payload plus a concise user message listing the exact validation error(s).
   - If the second attempt still fails, `host/synthesize_report` returns an explicit error, which the bridge turns into `ErrFactoryInvalidResult`.
6. **Timeout.** `host/synthesize_report` bounds the entire synthesis call (including any single repair retry) to `60s` (or the caller's shorter context deadline).

### Role-specific JSON Schemas

Two distinct schemas keep the output minimal and prevent cross-role field confusion:

- **Implementer schema**: `outcome` (`"complete" | "needs_input" | "incomplete"`), `summary`, `question`, `reason`, `narration` (`issue`, `approach`, `existingBehaviour`, `alternatives`, `tradeoffs`, `choice`, `verification`, `limitations`, `excerpts`: array of `{path, lang, code}`). Never asks for `findings` or `inputsAccessible`.
- **Reviewer schema**: `outcome` (`"complete" | "needs_input" | "incomplete"`), `summary`, `question`, `reason`, `inputsAccessible` (boolean), `findings` (array of `{severity: "blocking"|"should-fix"|"nit", title, path, line, body}`). Never asks for `narration`.

---

## §4 Grounding inputs, deterministic stamping, and safety invariants

### Input assembly (bridge side)

1. **Final message + short-final tail fallback.** `factoryTurnEvidence(afterStack, oldFinalID)` reads the new `Kind == "final"` node's `Message.Content`. If `finalMessage` is shorter than 200 runes (for instance, a worker that wrote its detailed analysis in an earlier assistant step message and ended with `"Done."`), the bridge also includes up to the last 2 non-empty assistant `Kind == "message"` nodes from the **same turn** (matching `Parent == finalTurnID`), capped at 24 KiB total so synthesis stays fast and cheap.
2. **Implementer `gitContext`.** For `role == "implementer"`, the bridge runs read-only git queries against the worker's retained checkout between the round's base (`effect.ExpectedBase` or `item.BaseSHA`) and current `HEAD`:
   - `git log --format=%h %s <base>..HEAD` (capped at 4 KiB)
   - `git diff --stat <base>..HEAD` (capped at 4 KiB)
   This grounds `narration.issue`, `narration.approach`, and excerpt paths in actual committed changes, preventing hallucinated file paths or summaries. If git fails (e.g. `needs_input` before any commit), `gitContext` is omitted cleanly.
3. **Reviewer `reviewContext`.** For `role == "reviewer"`, the bridge supplies `baseSha` (`effect.ExpectedBase`), `headSha` (`effect.ExpectedHead`), and the list of earlier round findings (matching `factoryRepairReviewSection`) so the synthesizer preserves exact titles when the reviewer re-reports an unresolved finding.
4. **Plan excerpt.** `approval.Plan` is passed capped at 8 KiB (UTF-8 rune-safe truncation) so the synthesizer has scope context without blowing the prompt budget.

### Deterministic stamping (bridge side)

The model never invents or copies transport/git identity fields. After `host/synthesize_report` returns `res`, the bridge constructs `FactoryReport` directly:

- `OperationID`: always stamped from `effect.ID`.
- `BaseSHA`, `HeadSHA`: for reviewers, stamped from `effect.ExpectedBase` and `effect.ExpectedHead` (matching `obs.HeadSHA == effect.ExpectedHead` checked right afterwards); for implementers, `HeadSHA`/`TreeSHA`/`BaseSHA` come from `w.Observe(ctx, item)` as today.
- `Continuation`: in `Continue`, stamped from `d.ContinuationID` (proven by `final != "" && final != oldFinal` on the synchronous continuation turn).

### Safety invariants (non-negotiable)

1. **Never fabricate completion.** The synthesizer system prompt explicitly instructs:
   - Use `outcome: "incomplete"` if the worker appears cut off, abandoned the task without finishing, or did not produce enough evidence to determine completion or a review verdict.
   - Never output `outcome: "complete"` with `findings: []` unless the reviewer explicitly concluded the review with no findings (or only listed findings that are faithfully reproduced).
   - Never drop, merge away, or downgrade the severity of any finding the reviewer reported (`blocking` stays `blocking`, `should-fix` stays `should-fix`, `nit` stays `nit`).
   - On `outcome == "incomplete"`, the bridge returns `fmt.Errorf("%w: synthesizer reported incomplete turn: %s", ErrFactoryInvalidResult, res.Reason)`.
2. **Preserve `inputsAccessible: false` -> `needs_input`.** If a reviewer's synthesized report has `outcome == "complete"` and `inputsAccessible == false`, the bridge applies the exact existing conversion from `web/bridge/factory_prompts.go:222-236` (converting it to `needs_input` with the reviewer's `reason` and the standard human prompt).
3. **Preserve discarded-subagent accounting.** The implementer synthesizer prompt explicitly instructs copying any mention of discarded/abandoned subagents into `narration.limitations` verbatim, so `factoryDelegatedIntegration` continues to enforce subagent accountability.
4. **Clean narration clamping instead of rejecting finished work.** Inside `internal/agent/report_synth.go`, synthesized narration fields are deterministically clamped to `web/bridge/factory_prompts.go`'s bounds (`8,000` runes/section, `4,000` runes/excerpt, max `6` excerpts, `24,000` total runes, `260` runes/path, `32` runes/lang), and any excerpt with an invalid non-repo-relative path or unsafe lang tag is dropped rather than rejecting the whole round. Bridge validation (`validateFactoryNarration`) still runs as a defense-in-depth guard.
5. **Finding title fallback.** Reuses `factoryFindingTitleFromBody` and the existing finding validation (`blocking`/`should-fix`/`nit`, reject nameless blocking/should-fix).

---

## §5 Model selection and routing resolution

Per the approved direction, synthesis **always** runs on the work item's **implementer model**:

1. Bridge passes `approval.Config.ImplementerRouting` (augmented with `"role": "implementer"` via `factoryWorkerRoute`) as `params.Routing`.
2. In `internal/acp/synthesize.go`, the handler resolves `(providerName, modelID, providerConfig)` from user-global config (`ConfigManager.load`, which reads `~/.config/marshal/config.toml` merged over defaults):
   - **Primary**: if `params.Routing.Model` is non-empty and parses as `<provider>/<model>` (`routing.ParseModelRef`) and `<provider>` exists in `cfg.Providers`, use that provider and model.
   - **Fallback 1 (empty routing or external ACP agent)**: if `params.Routing` is empty, or its `model` refers to an external ACP agent (not a Marshal provider in `cfg.Providers`), resolve `routing.RoleImplementer` through `routing.NewStaticRouter(cfg.RoutingConfig())`.
   - **Fallback 2**: if `RoleImplementer` is unbound, fall back to `cfg.Models.Default`.
   - **Failure**: if no Marshal provider is configured at all, return a clear ACP error (`no configured Marshal provider available for report synthesis`), which surfaces cleanly on the work item rather than silently hanging.
3. Provider construction uses `provider.NewFromConfig(providerName, pc, config.DataDir(home), cfg.Agent.ThinkingBudgetMargin)` — reusing the exact same credential, OAuth/Codex, and discovery-cache wiring as `ConfigManager.ProbeProvider` (`internal/acp/config.go:66`).

---

## §6 Plain-markdown worker prompts and rollout sequencing

To keep every PR small, reviewable, and independently green in CI, implementation is split into three sequential plans:

1. **Plan 1 — Synthesis engine and `host/synthesize_report` ACP RPC** (`internal/acpwire`, `internal/agent`, `internal/acp`):
   - Ships the complete synthesizer engine, provider 3-tier dispatch, schemas, narration clamping, ACP handler, viewer/container isolation, and unit tests.
   - Zero behavioral change to factory runs yet.
2. **Plan 2 — Bridge client, worker wiring, and continuation recovery** (`web/bridge`):
   - Adds the stdlib-only `host/synthesize_report` client, turn-evidence + `gitContext` extraction, deterministic stamping, and wires synthesis into `factoryWorkers.Execute`, `factoryWorkers.Continue`, and `continuationEvidence`/`recoveryContinuationOutcome`.
   - Falls back to `ParseFactoryReport` **only** when the control agent returns `ErrUnsupported` (older `marshal` binary or unit-test fakes that do not register `host/synthesize_report`), keeping mixed-version deployments and all existing bridge tests green.
3. **Plan 3 — Mode A plain-markdown prompts and test cutover** (`web/bridge`):
   - Replaces the fenced-JSON instructions in `BuildFactoryPrompt`, `BuildFactoryContinuationPrompt`, and `factoryReportFieldsPrompt` with concise plain-markdown completion guidance for implementers and reviewers.
   - Keeps `ParseFactoryReport` as the legacy/fallback parser for `ErrUnsupported` and updates prompt & end-to-end worker tests to cover plain-markdown implementer, reviewer, `needs_input`, `inputsAccessible: false`, continuation, and crash-recovery flows.

---

## §7 Delegated continuations and crash recovery

Today, `factoryWorkers.Continue` (`web/bridge/factory_workers.go:875`) and `continuationEvidence` (`web/bridge/factory_workers.go:1007`) identify a continuation turn's reply by calling `factoryReportContinuationID(node.Message.Content)` on the worker's JSON report. Under Mode A, workers no longer emit JSON `continuationId`.

How continuation binding works without worker JSON:

1. **Live `Continue` turn (`factory_workers.go:842-885`)**: `Continue` reads `oldFinal` from `before`, synchronously sends `BuildFactoryContinuationPrompt` (which still carries `Continuation ID: <d.ContinuationID>` in its header), awaits `turn.StopReason == "end_turn"`, reads `after`, and checks `final != "" && final != oldFinal`. That already proves the new final message belongs to this continuation turn. `Continue` synthesizes the report from that turn and stamps `result.Continuation = d.ContinuationID`.
2. **Crash recovery (`continuationEvidence`, `factory_workers.go:968-1018`)**: In `session/stack`, each turn has a root turn ID (`Parent`), a user prompt node (`Kind == "message"`, `Message.Role == "user"`), and (once finished) a final node (`Kind == "final"`). `continuationEvidence` matches any turn `T != d.ParentTurnID` whose user prompt node contains `"Continuation ID: " + d.ContinuationID` (and still falls back to matching legacy JSON `continuationId` in `final` nodes for in-flight turns from before upgrade). When `T` has a `Kind == "final"` node with non-empty `Message.Content`, `ev.Accepted = true`, `ev.Turn = T`, `ev.Report = node.Message.Content`.
3. **Recovery synthesis (`recoveryContinuationOutcome`, `factory_recovery.go:287-338`)**: When `proof.Report` is recovered after a crash, if it parses directly as a valid legacy `FactoryReport`, accept it; otherwise synthesize it via the bridge's synthesizer seam (with the item's implementer routing and checkout git context). If synthesis fails or is unavailable, `recoveryContinuationOutcome` returns `false` so the effect remains `uncertain` safely.

---

## Decisions

- **D1 — Always synthesize (Mode A).** Workers never serialize JSON reports; synthesis runs unconditionally after `end_turn`. Simpler prompts, no dual-mode ambiguity, and eliminates every class of worker JSON-formatting failure.
- **D2 — Use the item's implementer model.** `approval.Config.ImplementerRouting` (with `role: "implementer"`) runs synthesis for both implementers and reviewers. Avoids adding a third model-routing field to project/factory settings and keeps costs bounded by the implementer tier.
- **D3 — Host on the control agent via `host/synthesize_report`.** Reuses `web/bridge/control.go` (`f.controlCall`), keeps `web/` 100% stdlib-only, never mutates worker sessions or KV-cache prefixes, never wakes parked workers, and supports native, container, and external ACP workers uniformly.
- **D4 — Viewer & container refusal.** `host/synthesize_report` returns `viewerLifecycleRefusal()` on viewer connections and is excluded from `contract.ContainerViewerMethods`.
- **D5 — Three-tier provider enforcement.** Tier 1 (`json_schema` -> `json_object` on 400) when `caps.StructuredOutput` is true; Tier 2 (`emit_factory_report` synthetic tool with `ToolChoice: "required"`) when `!caps.StructuredOutput && caps.ToolCalling` (Anthropic, `ollama-cloud`); Tier 3 (JSON-only prompt + extraction) otherwise. Every tier gets at most 1 bounded repair retry.
- **D6 — Bridge stamps deterministic metadata.** `operationId`, `continuationId`, `baseSha`, `headSha`, and `changedPaths` are never trusted to the synthesizer; the bridge stamps them directly.
- **D7 — Explicit `incomplete` outcome.** Synthesizer must emit `outcome: "incomplete"` rather than inventing `complete` or dropping findings; bridge rejects `incomplete` as `ErrFactoryInvalidResult`.
- **D8 — Clamp narration, never reject for verbosity.** Synthesized narration fields exceeding `factoryNarrationMax*` are clamped cleanly (and malformed excerpt paths dropped) instead of failing a completed round.
- **D9 — Structural continuation binding.** Crash recovery matches continuation turns by the bridge's own `"Continuation ID: <id>"` line in the turn's user message node (`Kind == "message"`, `Role == "user"`), with backwards compatibility for legacy JSON `continuationId`.

---

## Risks and mitigations

| Risk | Mitigation |
|---|---|
| **Latency / cost of one extra LLM call per turn** | Synthesis sets `Thinking: "off"`, `Temperature: 0.0`, compact inputs (capped plan/messages/diffStat), and runs on the implementer model (typically fast tier). Usually 1–3s, negligible vs. a 2–10 minute worker turn. |
| **Synthesizer hallucinates or drops a reviewer finding** | Explicit system prompt prohibition, full reviewer markdown passed verbatim (not summarized first), earlier finding titles passed for repair reviews, and unit tests asserting finding preservation and `incomplete` refusal. |
| **External ACP implementer has no Marshal provider in `ImplementerRouting`** | `internal/acp/synthesize.go` detects non-Marshal routing and falls back to the host's configured Marshal `implementer` / `models.default` slot, surfacing a clear error only if no Marshal provider exists at all. |
| **Provider returns 400 on `json_schema` or ignores `ToolChoice: "required"`** | Tier 1 downgrades to `json_object` on 400; Tier 2 falls back to extracting JSON from text if no tool call arrived; both get 1 bounded repair retry with exact validation error feedback. |
| **Rolling upgrade (new bridge + old `marshal` binary)** | `f.controlCall` returns `ErrUnsupported` on `-32601`; bridge falls back to `ParseFactoryReport`. |
| **Prompt cutover breaks existing tests or in-flight continuations** | 3-plan rollout lands engine -> bridge wiring (with fallback) -> prompt cutover in order; `continuationEvidence` accepts both structural user-prompt binding and legacy JSON `continuationId`. |

---

## Verification and test matrix

- **Plan 1**:
  - `go test ./internal/acpwire/...` (verifies stdlib-only and camelCase JSON rules).
  - `go test ./internal/agent/... -run TestSynthesizeFactoryReport` (covers Tier 1 `json_schema`, Tier 1 400 -> `json_object` downgrade, Tier 2 `emit_factory_report` tool call, Tier 2 text fallback, Tier 3 raw JSON, 1 repair retry success & failure, `incomplete` outcome, `inputsAccessible: false`, narration clamping & bad excerpt path stripping, finding severity preservation).
  - `go test ./internal/acp/... -run TestHostSynthesizeReport` (covers valid routing, empty routing fallback, external-agent routing fallback, missing provider error, viewer refusal, and absence from `contract.ContainerViewerMethods`).
  - `go test ./web/bridge -run TestWebIsStdlibOnly`.
- **Plan 2**:
  - `umask 0022 && go test ./web/bridge/... -run 'TestFactorySynthesize|TestFactoryWorker|TestFactoryRecovery|TestFactorySubagent|TestWebIsStdlibOnly'` (covers implementer & reviewer synthesis in `Execute` and `Continue`, short-final tail fallback, `gitContext` collection, deterministic stamping, `incomplete` -> `ErrFactoryInvalidResult`, `inputsAccessible: false` -> `needs_input`, `ErrUnsupported` fallback to `ParseFactoryReport`, structural `continuationEvidence` matching + legacy fallback, and crash recovery synthesis).
- **Plan 3**:
  - `umask 0022 && go test ./web/bridge/...` (full bridge suite with plain-markdown prompts, no JSON-block instructions in `BuildFactoryPrompt` / `BuildFactoryContinuationPrompt`, end-to-end plain-markdown implementer/reviewer/continuation/recovery tests).
  - `scripts/test.sh` and `go vet ./...`.

## Non-goals

- Adding a third model-routing slot (`synthesizerRouting`) in Studio settings or `FactoryConfig`.
- Modifying `web/bridge/contract` wire types or the Flutter Studio UI.
- Changing how non-factory sessions, TUI turns, or subagents report results.
- Removing `ParseFactoryReport` (kept as a lightweight fallback for `ErrUnsupported` / legacy recovery).

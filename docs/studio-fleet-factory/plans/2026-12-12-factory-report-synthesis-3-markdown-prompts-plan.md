---
key: factory-report-synthesis-3
needs:
  - key: factory-report-synthesis-2
---

# Factory Report Synthesis 3: Plain-Markdown Worker Prompts and Mode A Cutover

Date: 2026-12-12
Design: `docs/studio-fleet-factory/factory-report-synthesis-design.md` (decisions D1, D6, D9)
Depends on: `factory-report-synthesis-2`
Authored against `main` at `0c0f0163`.

## Goal

Cut factory implementer and reviewer prompts over to Mode A: remove all instructions asking workers to hand-serialize fenced JSON reports (`operationId`, `continuationId`, `baseSha`, `headSha`, escaped `narration` JSON), replace them with crisp plain-markdown completion guidance, and update prompt and end-to-end worker tests accordingly.

## Scope and files owned

- **Modify**: `web/bridge/factory_prompts.go` (`buildFactoryPrompt`, `factoryReportFieldsPrompt`, review/implementer completion wording)
- **Modify**: `web/bridge/factory_workers.go` (`BuildFactoryContinuationPrompt`)
- **Modify**: `web/bridge/factory_prompts_test.go`
- **Modify**: `web/bridge/factory_report_rejections_test.go`
- **Modify**: `web/bridge/factory_workers_test.go` (and any other bridge test asserting the old fenced-JSON prompt wording)

Keep `ParseFactoryReport` and `factoryReportBlock` intact in `web/bridge/factory_prompts.go` as the `ErrUnsupported` / legacy-recovery fallback. Do **not** import any `marshal/internal/...` or third-party package in `web/`.

## Tasks

### Task 1 — Update `web/bridge/factory_prompts.go` to plain-markdown completion instructions

1. Update `buildFactoryPrompt` (`web/bridge/factory_prompts.go:691-750`):
   - **Implementer instructions**:
     - Remove `"The narration goes in the final JSON report's narration object, described below; prose outside the JSON block is not read."`
     - Instruct the implementer to finish with a clear plain-markdown engineering report covering:
       - Concise summary of the completed work (or, if blocked, clearly state that human input is needed along with the specific question and reason).
       - Issue and approach (required), plus existing behaviour changed, alternatives/trade-offs considered, implementation choice, verification performed (commands/tests run and outcomes), limitations (explicitly naming any discarded subagents), and optional short code excerpts with repository-relative file paths.
     - Keep all safety/scope/repair/conflict/restack/delegation/subagent/answered-question instructions unchanged.
   - **Reviewer instructions**:
     - Keep `Review base SHA`, `Candidate head SHA`, `Reviewer instructions`, ask-mode read-only rule, `factoryReviewerDelegationSection`, `factoryReviewSeveritiesPrompt`, `factoryReviewerNeedsInputPrompt`, `factoryBuiltOnSection`, and `factoryRepairReviewSection`.
     - Replace `"Report inputsAccessible, baseSha, headSha, and findings (possibly [])."` with clear plain-markdown guidance: state whether all required inputs were accessible (naming any unreadable input and why if not), give a concise verdict summary, and list every finding with its severity (`blocking`, `should-fix`, or `nit`), title, file path, line number (when applicable), and explanation — or explicitly state that there are no findings. If blocked, clearly state that human input is needed with the question and reason.
2. Update `factoryReportFieldsPrompt` (`web/bridge/factory_prompts.go:851-873`):
   - Replace the fenced-JSON schema instructions with concise plain-markdown closing instructions for `implement` vs `review` (stating explicitly that no JSON block is required; the factory structures the report from the markdown response).
   - Remove the `"never copy an operation ID from an earlier report"` and `"narration is a JSON object inside that block"` paragraphs.

### Task 2 — Update `BuildFactoryContinuationPrompt` in `web/bridge/factory_workers.go`

In `web/bridge/factory_workers.go:712-742`:

- **Keep** `Factory operation ID: %s\nContinuation ID: %s\n` in the prompt header — `continuationEvidence` uses that exact `"Continuation ID: <id>"` line in the turn's user message node for structural crash-recovery matching (decision D9)!
- Replace the JSON-block closing instructions with plain-markdown continuation guidance (write a fresh plain-markdown report incorporating what the settled children established; no JSON block needed).

### Task 3 — Update prompt and end-to-end tests

1. Update assertions in `web/bridge/factory_prompts_test.go`, `web/bridge/factory_report_rejections_test.go`, and any other test under `web/bridge/` that checks the old `"Finish with a fenced JSON block"` prompt text:
   - Assert that `BuildFactoryPrompt` (for both `implement` and `review`) and `BuildFactoryContinuationPrompt` do **not** ask for a fenced JSON block or JSON `narration` object.
   - Assert that `BuildFactoryPrompt` still carries:
     - Implementer: issue/approach/verification/limitations/excerpts guidance, discarded-subagent limitations reminder, repair evidence, conflict/restack guidance, answered-question section.
     - Reviewer: `baseSha`/`headSha`, ask-mode read-only rule, severity rubric (`blocking`, `should-fix`, `nit`), `inputsAccessible` / unreadable-input guidance, `Built on` section, repair review section.
   - Assert that `BuildFactoryContinuationPrompt` still carries `Continuation ID: <id>` in the header (pinning decision D9).
   - Keep all existing `ParseFactoryReport` / `factoryReportBlock` unit tests intact so the legacy fallback remains pinned.
2. Add/verify an end-to-end bridge test in `web/bridge/factory_workers_test.go` (or `web/bridge/factory_synthesize_test.go`) exercising a complete plain-markdown implementer -> plain-markdown reviewer -> plain-markdown repair -> plain-markdown clean review lifecycle through the wired synthesizer with zero JSON emitted by any worker.

## Verification

Run the full relevant suite and vet:

```bash
umask 0022 && go test ./web/bridge/...
scripts/test.sh
go vet ./...
```

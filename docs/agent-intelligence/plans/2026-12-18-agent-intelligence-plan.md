# Marshal intelligence features — implementation plan

**Goal:** Implement the three approved features: a persistent per-session working ledger, user-controlled agent-directed durable memory saving, and on-demand project evidence recall.

**Specs:**
- [Session working ledger](../session-working-ledger-design.md)
- [Agent-directed durable memory](../agent-directed-memory-design.md)
- [On-demand project evidence recall](../project-evidence-recall-design.md)

**Base:** Commit `0d0709784` (`chore: satisfy final plan verification gates`), the current HEAD when this plan was authored. The checkout already contains unrelated uncommitted changes. Do not overwrite or include those changes; execute from a clean worktree at the base commit if possible, or preserve them explicitly.

**Non-goals:** No project-level working ledger, Studio ledger editor, automatic per-turn evidence retrieval, cross-project evidence search, automatic memory extraction, or agent-controlled memory confirmation/promotion.

**Assumptions:**
- Session working state uses the approved version-1 JSON shape and limits in its spec.
- `memory.save_policy` is user-global, defaults to `draft`, and project config cannot override it.
- Compaction's state update is a separate best-effort structured model call, only at compaction/rollover boundaries; it must never block the ordinary summary or rollover.
- Recorded tool results are searchable only if their full result body was retained in the archived `tool_calls` payload. Audit summaries are not substitutes for full outputs.

## Architecture and dependency order

The working-state record/store contract is first. The agent tool, volatile prompt rendering, and compaction updater consume it; the ACP/TUI editor consumes it through a wire DTO and service methods. Memory policy/tool work follows because it also touches native-tool registration and policy evaluation. Archive indexing and `transcript_read` call lookup precede the cross-source `evidence_search` tool.

All tasks are **sequential**. They share `internal/db/migrations.go`, `internal/tools/native/native.go`, or the same Go test packages, and later tasks consume earlier contracts. No task is parallel-safe.

## Contracts

These declarations are the cross-task API. Keep the domain package independent of `db`, `acpwire`, and TUI packages. Wire DTOs in `acpwire` mirror the JSON fields; `acpwire` must not import `internal/workingstate`.

```go
package workingstate

import (
	"context"
	"errors"
)

var ErrStaleRevision = errors.New("working state revision is stale")

var ErrUnsupportedVersion = errors.New("working state version is not supported")

type Origin string

const (
	OriginUser      Origin = "user"
	OriginAgent     Origin = "agent"
	OriginCompaction Origin = "compaction"
)

type SourceKind string

const (
	SourceFile     SourceKind = "file"
	SourceTurn     SourceKind = "turn"
	SourceToolCall SourceKind = "tool_call"
)

type SourceLocator struct {
	Kind          SourceKind `json:"kind"`
	Path          string     `json:"path,omitempty"`
	StartLine     int        `json:"start_line,omitempty"`
	EndLine       int        `json:"end_line,omitempty"`
	SessionID     string     `json:"session_id,omitempty"`
	GenerationSeq *int       `json:"generation_seq,omitempty"`
	TurnSeq       *int       `json:"turn_seq,omitempty"`
	ToolCallID    string     `json:"tool_call_id,omitempty"`
}

type Item struct {
	ID     string         `json:"id"`
	Text   string         `json:"text"`
	Origin Origin         `json:"origin"`
	Source *SourceLocator `json:"source,omitempty"`
}

type FindingStatus string

const (
	FindingVerified FindingStatus = "verified"
	FindingInferred FindingStatus = "inferred"
)

type Finding struct {
	Item
	Status FindingStatus `json:"status"`
}

type SuggestionOperation string

const (
	SuggestionReplace SuggestionOperation = "replace"
	SuggestionRemove  SuggestionOperation = "remove"
)

type Suggestion struct {
	ID             string              `json:"id"`
	TargetField    string              `json:"target_field"`
	TargetItemID   string              `json:"target_item_id,omitempty"`
	Operation      SuggestionOperation `json:"operation"`
	ProposedItem   *Item               `json:"proposed_item,omitempty"`
}

type Record struct {
	Version                 int          `json:"version"`
	Goal                    *Item        `json:"goal"`
	Constraints             []Item       `json:"constraints"`
	Decisions               []Item       `json:"decisions"`
	Findings                []Finding    `json:"findings"`
	OpenQuestions           []Item       `json:"open_questions"`
	NextStep                *Item        `json:"next_step"`
	PendingCompactionUpdates []Suggestion `json:"pending_compaction_updates"`
}

type Snapshot struct {
	Record   Record
	Revision uint64
}

type PatchOperation string

const (
	PatchSetGoal       PatchOperation = "set_goal"
	PatchSetNextStep   PatchOperation = "set_next_step"
	PatchAddItem       PatchOperation = "add_item"
	PatchUpdateItem    PatchOperation = "update_item"
	PatchRemoveItem    PatchOperation = "remove_item"
	PatchApplySuggestion PatchOperation = "apply_suggestion"
	PatchDismissSuggestion PatchOperation = "dismiss_suggestion"
)

type Patch struct {
	Operation    PatchOperation
	Field        string
	ItemID       string
	Text         string
	Status       FindingStatus
	Source       *SourceLocator
	SuggestionID string
}

type Store interface {
	Read(ctx context.Context, sessionID string) (Snapshot, error)
	CompareAndSwap(ctx context.Context, sessionID string, expectedRevision uint64, record Record) (Snapshot, error)
}

func Empty() Record
func Validate(record Record) error
func Apply(record Record, patch Patch, origin Origin) (Record, error)
```

```go
package config

type MemorySavePolicy string

const (
	MemorySaveDraft   MemorySavePolicy = "draft"
	MemorySaveApprove MemorySavePolicy = "approve"
)

type MemoryConfig struct {
	SavePolicy MemorySavePolicy `toml:"save_policy"`
}
```

`Config` gains `Memory MemoryConfig` with `toml:"memory"`; `config.Default()` sets `Memory.SavePolicy` to `MemorySaveDraft`.

The archive-search contract consumed by Task 6 is:

```go
package db

import (
	"context"
	"time"
)

type ArchivedToolResultHit struct {
	SessionID     string
	GenerationID  string
	GenerationSeq int
	TurnSeq       int
	ToolName      string
	ToolCallID    string
	Output        string
	CreatedAt     time.Time
}

type ArchivedToolResultSearcher interface {
	SearchArchivedToolResults(ctx context.Context, sessionID, query string, limit int) ([]ArchivedToolResultHit, error)
}
```

The existing `*db.DB` implements `workingstate.Store` directly through `Read` and `CompareAndSwap`; pass that DB as the same store to the agent and ACP service. No store constructor is added.

## Task 1: Add the versioned working-state record and persistent store

**Goal:** A session can read and compare-and-swap a validated working-state record in the project database, including the empty revision-0 and first-write revision-1 cases.

**Files:**
- Create `internal/workingstate/record.go`
- Create `internal/workingstate/record_test.go`
- Modify `internal/db/migrations.go`
- Create `internal/db/session_working_state.go`
- Create `internal/db/session_working_state_test.go`

**Steps:**
1. Implement the `workingstate` contracts above, including version-1 validation, the 32 KiB serialized limit, 8-entry-per-list limit, 1,000-character text limit, finding/source validation, supported suggestion operations, and patch application. Generate item/suggestion IDs with `crypto/rand` UUIDs. Empty goal/next-step text clears that field after whitespace trimming. `Validate` and `Apply` reject any record whose `Version` is not `1` with `ErrUnsupportedVersion`; `Read` returns a stored future-version record as-is without rewriting it, so callers treat a non-1 version as read-only and offer no write.
2. Add `migrateSessionWorkingState` to the migration sequence in `internal/db/migrations.go`. Create one row per `agent_sessions.id` with `ON DELETE CASCADE`, integer `revision`, and JSON `record_json`.
3. Implement `Read` and `CompareAndSwap` directly on `*db.DB`, satisfying `workingstate.Store`. Missing rows read as `workingstate.Empty()` at revision 0; compare-and-swap from revision 0 inserts revision 1. Later writes use a conditional SQL update. Return `workingstate.ErrStaleRevision` when the expected revision does not match, and `workingstate.ErrUnsupportedVersion` without overwriting a row whose stored record has an unsupported future version; never use last-writer-wins.
4. Add tests named `TestRecordValidationEnforcesVersionAndBounds`, `TestApplyPatchUsesStableIDs`, `TestWorkingStateReadStartsEmptyAtRevisionZero`, `TestWorkingStateFirstWriteCreatesRevisionOne`, `TestWorkingStateCompareAndSwapRejectsStaleRevision`, `TestWorkingStateUnsupportedVersionReadsReadOnly`, and `TestWorkingStateCascadeDeletesWithSession`.

**Verify:** `CGO_ENABLED=1 go test ./internal/workingstate ./internal/db` — all tests pass, including the existing DB migration and memory tests.

## Task 2: Wire the ledger into agent tools, prompts, and compaction

**Goal:** The agent can deliberately update the current session ledger, sees it in the volatile working-state tail, and retains a safe best-effort compaction update.

**Files:**
- Modify `internal/app/app.go`
- Modify `internal/contextpack/contextpack.go`, `internal/contextpack/render.go`, and `internal/contextpack/render_test.go`
- Modify `internal/agent/runner.go`, `internal/agent/prompts.go`, `internal/agent/route.go`, `internal/agent/rollover.go`, and `internal/agent/handoff.go`
- Create `internal/agent/working_state.go` and `internal/agent/working_state_test.go`
- Modify `internal/agent/prompts_test.go`, `internal/agent/cacheprefix_test.go`, and `internal/agent/rollover_test.go`
- Modify `internal/tools/native/native.go` and `internal/tools/native/native_test.go`
- Modify `internal/tools/policy/evaluation.go` and `internal/tools/policy/evaluation_test.go`
- Create `internal/tools/native/working_state.go` and `internal/tools/native/working_state_test.go`

**Steps:**
1. In `internal/app/app.go`, pass the session's existing `*db.DB` as `workingstate.Store` to the runner and native tool options. Add a `WorkingStateStore workingstate.Store` field to `Runner` and native `Options`; do not create a second store instance.
2. Add `contextpack.SectionWorkingState`; classify it as volatile in `contextpack.IsVolatile` and render it through `RenderVolatile`. Do not include it in `RenderStable`.
3. Add a runner helper that reads the current store snapshot for the active session and renders the record as a complete-entry-only section capped at 1,200 estimated tokens. Use the approved priority order: goal, constraints, next step, decisions, verified findings, open questions, inferred findings, suggestions. When the store is missing or the stored record has an unsupported version, the helper omits the section and the request proceeds without it. Feed it as a volatile pack section so it renders inside `BuildWorkingStateMessage`'s tail on every provider request; never rewrite any message before the transcript.
4. Implement `working_state` as a native tool using the `Patch` contract. Bind the session ID from the tool's session, validate and apply one patch with compare-and-swap, report the new revision, and reread/rebase on a stale revision. On `ErrUnsupportedVersion` it reports a read-only non-persisted error; when the store is missing it reports that the update was not persisted rather than claiming a save. Do not accept another session ID or whole-record replacement. Register it only when its store/session dependencies exist. In `internal/tools/policy/evaluation.go`, add it to the same session-state exception as `todo.write`: no per-call approval in Ask or Act, and no workspace-file capability is granted.
5. Add a best-effort `Runner` compaction helper that sends the discarded wire plus current record to the current provider with a strict JSON-only patch instruction. Validate each returned patch, add non-conflicting additions with `OriginCompaction`, and store conflicting replacements/removals as pending suggestions. Run this once in the common compaction path before either `Rollover.Controller.Rollover` or `summarizeAndContinue`. Swallow/log compaction-update errors and continue the existing summary/rollover unchanged; never apply an invalid patch or claim it persisted.
6. Add tests named `TestWorkingStateToolAppliesRevisionCheckedPatch`, `TestWorkingStateToolRejectsVerifiedFindingWithoutSource`, `TestWorkingStateToolReportsMissingStoreNotPersisted`, `TestWorkingStateAllowedAsSessionState`, `TestWorkingStateMessageOnlyChangesVolatileTail`, `TestWorkingStateSavedLedgerAppearsInNextRequest`, `TestWorkingStateSectionHonorsPriorityAndBudget`, `TestWorkingStateCompactionAddsNewFindingsAndSuggestsConflicts`, and `TestWorkingStateCompactionFailureDoesNotBlockSummary`. Keep `TestPromptPrefixStableAcrossSteps` passing.

**Verify:** `CGO_ENABLED=1 go test ./internal/workingstate ./internal/contextpack ./internal/agent ./internal/tools/native ./internal/tools/policy` — all tests pass; the cache-prefix test confirms the ledger is volatile-only.

## Task 3: Expose the ledger through ACP and the TUI session sheet

**Goal:** The TUI can view and edit the active session ledger through ACP with revision conflicts surfaced instead of overwritten.

**Files:**
- Create `internal/acpwire/working_state.go`
- Modify `internal/acpclient/acpclient.go` and `internal/acpclient/rpc/transcript.go`
- Modify `internal/acpclient/rpc/transcript_test.go`
- Modify `internal/acp/service/service.go`; create `internal/acp/service/working_state.go` and `internal/acp/service/working_state_test.go`
- Create `internal/acp/working_state.go`; modify `internal/acp/sheet.go` to register the handlers
- Create `internal/acp/working_state_test.go`
- Modify `internal/acp/acptest/acptest.go` and `internal/acp/conformance_test.go`
- Modify `internal/app/tui/seam_test.go`
- Modify `internal/app/tui/sessionsheet/section.go`, `internal/app/tui/sessionsheet/panel.go`, and `internal/app/tui/sessionsheet_wiring_test.go`
- Create `internal/app/tui/sessionsheet/section_working_state.go` and `internal/app/tui/sessionsheet/working_state_editor.go`
- Modify `internal/app/tui/model.go`
- Modify `internal/app/app.go` to inject the same store into the ACP service

**Steps:**
1. Define stdlib-only ACP DTOs in `internal/acpwire/working_state.go` that mirror every field of `workingstate.Record`, `Snapshot`, and `Patch`, with the same JSON names; do not import `internal/workingstate` from `internal/acpwire`. The wire types are `WorkingStateRecord`, `WorkingStateSnapshot{Record, Revision}`, and `WorkingStatePatch` with `expectedRevision`, `operation`, `field`, `itemId`, `text`, `status`, `source`, and `suggestionId` fields.
2. Add service methods for reading and applying a revision-checked patch using the injected `workingstate.Store`. Register `session/working_state` and `session/working_state_update` in the same ACP server registration path as `session/sheet`; map stale revision to a typed conflict response and missing DB/session to the existing ACP error conventions.
3. Add `WorkingState(ctx context.Context) (acpwire.WorkingStateSnapshot, error)` and `UpdateWorkingState(ctx context.Context, expectedRevision uint64, patch acpwire.WorkingStatePatch) (acpwire.WorkingStateSnapshot, error)` to `acpclient.Session`, implement their RPC calls in `internal/acpclient/rpc/transcript.go`, and update the ACP test adapter, conformance seam, and TUI stub.
4. Add the latest fetched snapshot to `sessionsheet.Data` and a cached snapshot to `Model`. On opening the sheet and on `r` in the working-state section, issue an asynchronous `WorkingState` client call and apply its response through a dedicated model message; do not call ACP during every render. Add a `WorkingStateSection` to `DefaultSections`. Enter on that section opens the editor from the latest fetched snapshot. In the editor, Up/Down selects goal, next step, and list items; `e` edits the selected item with `internal/app/tui/textfield`; `a` adds an item to the selected list; `d` deletes the selected list item; Enter saves the single selected-field patch; Esc cancels an unsaved edit. A stale revision shows a conflict and offers reload or discard; it never silently retries over newer data. Keep the UI TUI-only; do not change Studio contracts.
5. In the editor, an unsupported future version or a missing DB surfaces as read-only with no save action and no overwrite. Add tests named `TestWorkingStateACPReadWriteAndStaleRevision`, `TestWorkingStateRPCMethodsUseSessionIDAndRevision`, `TestWorkingStateSectionRendersEmptyAndPopulated`, `TestWorkingStateEditorSavesAndCancels`, `TestWorkingStateEditorSurfacesStaleRevision`, and `TestWorkingStateEditorReadsReadOnlyOnUnsupportedVersion`. Verify the TUI still uses only the `acpclient.Session` seam.

**Verify:** `CGO_ENABLED=1 go test ./internal/acp/... ./internal/acpclient/... ./internal/app/tui/...` — all tests pass, including the TUI boundary test.

## Task 4: Add configurable agent-directed memory saving

**Goal:** `memory.save` persists explicit tentative project memories with source provenance and enforces the user-global draft/approval policy.

**Files:**
- Modify `internal/app/config/types.go`, `internal/app/config/defaults.go`, `internal/app/config/layers.go`, and `internal/app/config/diagnostics.go`
- Create `internal/app/config/memory_policy_test.go`
- Modify `internal/app/tui/settings/frames_agent.go` and `internal/app/tui/settings/frames_agent_test.go`
- Modify `internal/tools/policy/evaluation.go` and `internal/tools/policy/evaluation_test.go`
- Modify `internal/db/memories.go` and `internal/db/memory_scopes_test.go`
- Modify `internal/tools/native/native.go` and `internal/tools/native/native_test.go`
- Create `internal/tools/native/memory_save.go` and `internal/tools/native/memory_save_test.go`
- Modify `internal/app/app_test.go`

**Steps:**
1. Add `Config.Memory` and the `MemoryConfig`/policy constants in Contracts. Set `draft` in `config.Default()`. Extend the project-layer filtering and diagnostics using the existing user-global-only patterns in `internal/app/config/layers.go` and `internal/app/config/diagnostics.go`; project `[memory] save_policy` is ignored with a warning. Invalid user-global values produce a diagnostic and resolve to `approve`.
2. Add an `enumField` for `memory.save_policy` to `agentFrame` in `internal/app/tui/settings/frames_agent.go`, with `TomlPath = "memory.save_policy"` and `SetFieldWriteGlobal(f, true)`. Extend `frames_agent_test.go` to verify the two options, default, and global write target.
3. Add a result-returning DB helper (for example `SaveMemoryWithResult`) that preserves the existing `SaveMemoryWith` behavior but returns the row ID for create/dedup cases. Add tests proving new rows are tentative/project-scoped, matching rows are returned without changing confidence/scope, and stale rows are not revived.
4. Add `memory.save` to native registration as a workspace-state write. The tool accepts only `kind` and bounded `content`, derives project/session/provenance from its runtime, and uses the result-returning DB helper. It cannot set scope/confidence or curate records.
5. In `PolicyEngine.evaluateNonShell`, preserve Ask-mode's non-read-only ceiling and explicit deny behavior. For `memory.save` in `draft`, allow without a per-call prompt unless explicitly denied. For `approve`, return an explicit-confirm decision that generic allow rules and Auto cannot bypass. Do not make a blanket grant for later calls. Keep other tools' permission behavior unchanged.
6. Add tests named `TestMemorySavePolicyDefaultsDraft`, `TestMemorySavePolicyProjectValueIgnored`, `TestMemorySavePolicySettingIsGlobal`, `TestMemorySavePolicyInvalidResolvesApprove`, `TestMemorySaveDraftAllowsUnlessDenied`, `TestMemorySaveApproveForcesOneShotConfirmation`, `TestMemorySaveIsDeniedInAskMode`, `TestMemorySaveCreatesTentativeProjectMemory`, `TestMemorySaveValidationErrorReportsNoSave`, `TestMemorySaveApprovalDenialWritesNothing`, and `TestMemorySaveDuplicateDoesNotCurate`. Extend `TestDBMemoryProviderInjectsOnlyCuratedMemories` in `internal/app/app_test.go` to show a `memory.save` draft is excluded until curated.

**Verify:** `CGO_ENABLED=1 go test ./internal/app/config ./internal/app/tui/settings ./internal/tools/policy ./internal/db ./internal/tools/native ./internal/app` — all tests pass, including the curated-only injection tests.

## Task 5: Index and fetch retained archived tool results

**Goal:** Archived tool-result bodies are searchable with exact locators, and `transcript_read` can return one full retained call result by ID.

**Files:**
- Modify `internal/db/migrations.go`, `internal/db/generations.go`, and `internal/db/generations_search.go`
- Modify `internal/db/generations_test.go` and `internal/db/generations_search_test.go`
- Modify `internal/tools/native/transcript.go` and `internal/tools/native/transcript_test.go`

**Steps:**
1. Add a migration that rebuilds/extends `generation_turns_fts` to index both turn content and the archived `tool_calls` payload while preserving existing turn rows and search behavior. Update the archival writer in `internal/db/generations.go` so newly archived turns write both indexed fields transactionally.
2. Implement the `SearchArchivedToolResults` contract. Parse the stored tool-call payload into tool name, stable call ID, output body, and source metadata. Search full retained output only; do not substitute `tool_calls` audit `result_summary` for an output body. Return session/generation/turn/call ID and timestamp.
3. Extend `transcript_read` argument parsing with `tool_call_id`. Resolve an archived call using `session_id`, `generation_seq`, `turn_seq`, and call ID; resolve a live call from the current session's structured transcript tree. Return the full retained result under the existing character cap and explicit truncation marker. Reject mismatched/missing IDs; do not use call ID as an unscoped project-wide lookup.
4. Add tests named `TestGenerationTurnFTSIndexesToolCallOutput`, `TestSearchArchivedToolResultsReturnsStableLocator`, `TestSearchArchivedTurnsStillFindsTurnContent`, `TestTranscriptReadToolCallIDReadsArchivedResult`, and `TestTranscriptReadToolCallIDReadsLiveResult`. Also cover missing payload and wrong-call-ID errors.

**Verify:** `CGO_ENABLED=1 go test ./internal/db ./internal/tools/native` — existing turn-content search and transcript paging tests remain green; new tests find and fetch only retained tool outputs.

## Task 6: Add on-demand cross-source `evidence_search`

**Goal:** The agent can search active-project files, archived/live conversation, and retained tool results in one bounded call with source-specific locators and partial-source status.

**Files:**
- Create `internal/tools/native/evidence_search.go`
- Create `internal/tools/native/evidence_search_test.go`
- Modify `internal/tools/native/native.go`
- Modify `internal/tools/native/native_test.go` only if the expected registration set is pinned there

**Steps:**
1. Define the `evidence_search` schema: non-empty query up to 1,000 characters; optional sources from `workspace`, `history`, and `tool_results` defaulting to all; optional project-relative workspace path prefix, rejecting absolute/traversal paths. Register it only when the DB, project scope, and session state needed for its requested sources are available.
2. Reuse `codebase_search.go`'s `searchEmbedder` behavior and `retrieval` sources for workspace hits. Use `db.SearchArchivedTurns` for archived conversation, the live transcript messages for current conversation, and Task 5's `SearchArchivedToolResults` plus the current `viewmodel.SnapshotOf`/`viewmodel.Build` call nodes for tool results. Do not recursively dispatch the existing tools through the registry.
3. Return per-source statuses (`searched`, `no index`, `unavailable`, `failed`) and group results by source, retaining only each source's native rank. Include typed file, turn, or tool-call locators. Enforce at most 5 hits/source, 1,200 characters/hit, and 12,000 characters/response; preserve UTF-8 boundaries and omit whole lower-ranked hits rather than cutting one.
4. Deduplicate live and archived copies by stable source identity. A failed source must not discard other sources' results. Report semantic fallback as lexical when the embedder is unavailable. Never search another project or write ledger/memory state.
5. Add tests named `TestEvidenceSearchAllSourcesIncludesLocators`, `TestEvidenceSearchIsProjectScoped`, `TestEvidenceSearchReportsPartialFailures`, `TestEvidenceSearchFallsBackToLexical`, `TestEvidenceSearchDeduplicatesLiveAndArchivedCalls`, `TestEvidenceSearchCapsUTF8Results`, and `TestEvidenceSearchIsNotAutomatic`.

**Verify:** `CGO_ENABLED=1 go test ./internal/tools/native ./internal/retrieval ./internal/db` — all new source, isolation, partial-failure, and output-bound tests pass.

## Task 7: Full integration verification

**Goal:** The three features pass the repository's full supported checks together, with no boundary or prompt-prefix regressions.

**Files:** Any Go source/test files above that need formatting or a verification-driven correction; do not include unrelated pre-existing working-tree changes.

**Steps:**
1. Run `gofmt -w` on every Go file changed by Tasks 1–6.
2. Run the full Go suite, build, vet, and formatting check below. Fix only failures introduced by these tasks; report any unrelated known/environmental failure with its exact command/output.
3. Confirm `TestPromptPrefixStableAcrossSteps`, `TestTUIStaysOnTheClientSeam`, and `TestWebIsStdlibOnly` pass. The plan does not add Studio or `web/` dependencies.

**Verify:**
- `scripts/test.sh full` — full repository test suite passes.
- `CGO_ENABLED=1 go build ./cmd/marshal` — binary builds.
- `go vet ./...` — no vet findings.
- `gofmt -l` on the changed Go paths — no output.

## Integration notes

- Commit each task after its verification, using `<plan-slug>: task N — <task title>`.
- Do not mark any task parallel-safe. Task 2 and Task 4 and Task 6 all touch native registration; Task 1 and Task 5 both touch DB migrations; Task 3 and Task 4 share app/config wiring and test dependencies.
- `internal/acpwire` remains a wire-only package; `internal/app/tui` remains on `acpclient.Session`; `web/` and Studio are untouched.
- The working ledger store is session-keyed. A later project-level ledger must be a separate opt-in source/merge, not an implicit change to new-session initialization.
- Tentative memories remain excluded by the current curated-only injection rule. `memory.save_policy=approve` is one-shot and is not converted into a remembered permission.

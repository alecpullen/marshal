# ML-02 — Proposal review and application: implementation plan

Date: 2026-12-21
Status: ready for review; not executed.
Base: `a02912142` (ML-01, ML-03 and ML-05 plans committed on this worktree).
Specification: [ml-02-proposal-review-spec.md](../ml-02-proposal-review-spec.md) (approved).
Prerequisites: [ML-01 plan](2026-12-21-ml-01-explicit-reflection-plan.md) — its **Contracts**
are pinned inputs, used as named and never restated;
[ML-03 plan](2026-12-21-ml-03-personal-preferences-plan.md) — this plan supplies
`service.SuggestionLessonSource` and never duplicates ML-03's `db.LoadReflectionRows`.
Milestones: [milestones.md](../milestones.md).
Authoring workflow: `internal/skills/builtin/marshal-writing-plans.md`, `internal/skills/builtin/work-decomposition.md`.

**Goal:** every project lesson of a valid `/reflect` result becomes a durable,
project-scoped, exact-deduplicated **suggestion** that stays out of prompts until a
person edits, approves, dismisses, or safely undoes it — in the TUI and in Studio.

**How this plan is written.** Contracts holds real Go declarations; prose steps name
the decision and the verified anchor (`file:line` at `a02912142`). Declarations
from other plans are used as named, never restated: ML-01's
`session.ContentTypeReflection`, `session.ReflectionCandidate`,
`session.ReflectionLesson`, `session.AddReflection`, `db.SaveReflectionMessage`,
`reflection.Snapshot/BuildRequest/Validate/Render`, `acpwire.ReflectResult`,
`service.Session.Reflect`; ML-03's `service.SuggestionLessonSource`
(`ReviewedLesson(ctx, projectID, suggestionID int64) (string, error)`),
`service.Deps.SuggestionLessons`, `db.ReflectionRow`, `db.LoadReflectionRows`,
`ReflectResult.PreferenceNotice`. This plan never restates or replaces them.

## Non-goals (from the spec)

Preference storage, prompt injection and its ledger (ML-03); skills (ML-04); recall
(ML-05); semantic or embedding dedup; reopening a resolved suggestion; applying a
suggestion to workspace or global scope; background reflection; any Factory effect;
a new TUI or Studio screen.

## Decisions this plan pins

1. **A separate project-scoped ledger.** Two new tables/indexes in the PROJECT
database, added as migration version 8 (`migrations` at
`internal/db/migrations.go:346-353` holds six entries today, ML-01 appends version
7, this plan appends version 8 last). The existing
`session/memory_suggestions` operation (`internal/acp/memory.go:211-240`, registered
at `internal/acp/host.go:1036`, used by `web/bridge/library.go:427`) keeps its
cross-project memory-promotion meaning and is neither reused nor redefined; ML-02
adds `session/suggestion_*`.
2. **Exact dedup is `db.MemoryContentHash` over the lesson text.**
`NormalizeMemoryContent` and `MemoryContentHash` (`internal/db/memories.go:24-38`)
are reused verbatim; no second normalization and no similarity match exists. The
unique index is `(project_id, original_hash)`.
3. **One transaction commits the Reflection row, the branch tip and every suggestion
   write.** ML-01's `db.SaveReflectionMessage` is that insert+tip transaction;
ML-02 adds `db.SaveReflectionCommit`, which does the same insert and tip move plus
one `queueSuggestionInTx` per lesson on the same `*sql.Tx`, and
`State.AddReflectionQueued`, which uses it when the candidate carries lessons. No
second transaction is added anywhere.
4. **Cited turns are ML-01's stable turn references, never in-memory message ids.**
`session.Message.ID` is an in-memory id (`internal/app/session/messages.go:115-147`)
and a persisted row's id is `DBID`; neither is stored as a citation. A suggestion
source keeps the Reflection row id (`DBID`), session id, generation, rationale and the
`turns` strings ML-01 validated (`ReflectionLesson.Turns`). Availability is
rechecked on the agent side: a citation resolves when the live transcript holds a
message whose rendered reference `Turns <n>` equals the cited string, or when the
generation still holds an archived turn with that sequence number.
5. **Approval is one server-side transaction with an exact before/after snapshot.**
`db.ApproveSuggestion` applies the spec's four cases (new row; reuse a
`tentative`/`stale` project row; refresh an exact confirmed project row keeping its
wording; resolve `covered` over a shared-scope row and mutate nothing) and stores
`memory_id` plus the before/after snapshots of the seven mutable fields.
`db.UndoSuggestion` compares the linked project row with the after snapshot and
refuses anything else with `ErrUndoUnsafe`, changing nothing; it never writes a
workspace or global memory.
6. **One revision counter, one winner.** `revision` starts at 1 and every committed
change increments it; edit, approve and dismiss carry the revision the client last
read. A stale revision is `ErrSuggestionStale` → `acpwire.CodeInvalidParams` naming
the stale revision. Every transition reads the row inside its transaction, so
concurrent duplicates resolve once and a retry observes the committed state.
7. **One new ACP group of five new-only methods**, registered through
`settingsFailureOf` (`internal/acp/settings.go:988`) in a new
`registerSuggestions` beside the browser block at `internal/acp/host.go:1123-1138`,
mirroring `registerBrowsers` (`internal/acp/browsers.go:532`). The manager takes
the same `Lookup func(sessionID string) (*service.Session, bool)` that
`NewBrowserManager(BrowserManagerConfig{Lookup: manager.Service})`
(`internal/acp/host.go:1123`) uses.
8. **The result-time summary is one new field on `acpwire.ReflectResult`:**
`SuggestionSummary string` (`json:"suggestionSummary,omitempty"`), rendered by
`db.SuggestionSummary` from the commit's outcomes. ML-03's `PreferenceNotice` sits
beside it; the two are independent.
9. **Surfaces are sections/modes, not screens.** The TUI docks the existing memory
browser (`internal/app/tui/memory/panel.go`, opened by `openMemory` at
`internal/app/tui/model.go:7392`) in a Suggestions mode toggled with `tab`; Studio
adds a `SuggestionsSection` inside the existing Library `MemoryTab`
(`app/lib/src/ui/library/memory_tab.dart`). Pending suggestions render separately
from active memories and resolved history in both.
10. **ML-03's conversion seam is satisfied without a new dependency.**
`service.Session.ReviewedLesson` implements `service.SuggestionLessonSource`;
`service.New` (`internal/acp/service/service.go:389`) assigns the new session as
`d.SuggestionLessons` when the runtime passed none, so ML-03's conversion works as
soon as ML-02 lands and conversion never mutates the suggestion.
11. **Approval never rewrites a prompt prefix.** Approval writes project memory
only; the memory snapshot is read at the next turn boundary by the existing
`Runner.mergeMemories` path, so an in-flight prompt and the cache-stable prefix are
untouched (AGENTS.md, *Cache-stable prompt prefix*).

## Assumptions

1. **ML-01 is executed before ML-02.** ML-01's plan is committed but not executed at
   `a02912142`. This plan names ML-01's `db.SaveReflectionMessage`,
   `session.AddReflection`, `session.ReflectionCandidate`, `acpwire.ReflectResult`,
   `reflection.Validate/Render` and `service.Session.Reflect`. If ML-01's execution
   changes those declarations, Tasks 2 and 5 adapt to ML-01's actual signatures and
   nothing else changes; this plan adds no wire method of its own for reflection.
2. **The workspace name is `os.Getenv("MARSHAL_WORKSPACE")`**, as
   `internal/acp/memory.go:94` and `internal/app/app.go:431` already read it. A
   session with no workspace variable sees only project and global rows.
3. **The cited turn reference is ML-01's `Turns <n>` string.** Availability parses
   its trailing decimal integer `n` and checks the live transcript for a message
   rendered as `Turns <n>`, else `db.GenerationTurnExists(generation, n)`. If
   ML-01's execution renders references differently, only `citationAccessible` in
   `internal/acp/service/suggestions.go` changes.
4. **ACP error codes.** A stale revision, an unavailable source, and a wrong-state or
   unsafe-undo refusal return the existing `acpwire.CodeInvalidParams` with a
   message naming which one (as ML-03's plan assumes); a missing database returns
   `acpwire.CodeNoDatabase`. No new wire code is added.
5. **`*db.DB` is the production `SuggestionStore`.** No new constructor and no new
   `internal/app` wiring: `service.Session` falls back to `s.state.DB()` when
   `Deps.Suggestions` is nil, so `internal/app/servicedeps.go` needs no change. If
   `db` later cannot satisfy `SuggestionStore` directly, Task 4 wraps it in
   `internal/acp/service` and no other task changes.
6. **`db.DB.SQLDB()` exists** (ML-03's plan uses it for an injected failure) and is
   used in Task 3's atomicity test to add a failing trigger.
7. **Studio timestamps are RFC 3339 strings**, as `MemoryEntry`'s are
   (`web/bridge/contract/library.go:103`); the ACP wire keeps `time.Time` as
   ML-03's `acpwire.PreferenceEntry` does. `web/bridge/library.go` forwards the
   agent's JSON unchanged through `writeRaw`, as `memoryList` does.
8. **The TUI edit control is the browser's own filter field.** Editing a pending
   suggestion reuses `p.filter` (`textfield.Model`, `internal/app/tui/memory/panel.go:46`)
   set with `SetValue`, so no second text input is added to the docked panel.
9. **The `/reflect` summary display extends ML-01's command surface in one line.
   ** ML-01's `service.Session.Command` "reflect" branch
   (`internal/acp/service/commands.go`) appends a non-empty `SuggestionSummary` to the
   command's result text; Studio and the TUI therefore show it without a new field.
   If ML-01's execution shapes that branch differently, the same one-line append
   moves to wherever it returns `ReflectResult`.
10. **ML-03's plan touches the same two surface files** —
    `app/lib/src/ui/library/memory_tab.dart` and `internal/app/tui/memory/panel.go`.
    This plan adds a `SuggestionsSection` and a Suggestions mode without changing
    the memory code paths; whichever plan lands second rebases its lines in those
    two files.
11. **The plan file is committed**, because the repository commits every
    `docs/marshal-learning/plans/` plan with its authoring work (ML-01, ML-03 and
    ML-05 plans are committed on this worktree).

## Contracts

These declarations are what every task codes against. Every anchor was verified in
the repository while authoring.

### `internal/db` — the suggestion ledger

```go
// internal/db/migration_suggestions.go (new)
package db

// migrateProjectSuggestions (version 8) creates project_suggestions and its two
// indexes. It reads PRAGMA table_info(project_suggestions) and returns nil when a
// row is already there, so re-running it is a no-op — the guard shape
// migrationToolAuditAddContent uses
// (internal/db/migration_toolaudit.go:40-64).
func migrateProjectSuggestions(tx execer) error
```

```go
// internal/db/suggestions.go (new)
package db

// Suggestion lifecycle states.
const (
	SuggestionStatePending   = "pending"
	SuggestionStateApproved  = "approved"
	SuggestionStateDismissed = "dismissed"
	SuggestionStateCovered   = "covered"
	SuggestionStateUndone    = "undone"
)

// SuggestionKinds are the kinds a reviewer may choose. A new suggestion starts
// as "fact".
var SuggestionKinds = []string{"fact", "architecture", "decision"}

// Queue actions a Reflection commit reports for one candidate.
const (
	// QueueQueued is a newly inserted pending suggestion.
	QueueQueued = "queued"
	// QueueMerged is a pending suggestion that gained the candidate's source
	// without its wording or kind changing.
	QueueMerged = "merged"
	// QueueReviewed is an already resolved suggestion that gained the
	// candidate's source and kept its state.
	QueueReviewed = "reviewed"
	// QueueCovered is a candidate an exact non-stale active memory already
	// covers: no suggestion row was created.
	QueueCovered = "covered"
)

// Suggestion errors. A failed mutation leaves the previous durable state
// unchanged.
var (
	ErrSuggestionNotFound = errors.New("db: no such suggestion")
	ErrSuggestionStale    = errors.New("db: stale suggestion revision")
	ErrSuggestionState    = errors.New("db: suggestion state does not allow this")
	ErrSuggestionKind     = errors.New("db: suggestion kind must be fact, architecture or decision")
	ErrSuggestionLesson   = errors.New("db: suggestion lesson is empty")
	ErrUndoUnsafe         = errors.New("db: the approved memory changed since approval")
)

// SuggestionSource is one immutable provenance record of a suggestion: the
// Reflection message row that proposed it, its session and generation, that
// candidate's model rationale (untrusted display text), and the stable turn
// references ML-01 validated. An exact duplicate appends a source; no source is
// ever edited.
type SuggestionSource struct {
	ReflectionID int64    `json:"reflectionId,omitempty"`
	SessionID    string   `json:"sessionId,omitempty"`
	Generation   string   `json:"generation,omitempty"`
	Rationale    string   `json:"rationale,omitempty"`
	Turns        []string `json:"turns,omitempty"`
}

// Suggestion is one project-scoped suggestion row. OriginalLesson is the
// immutable model wording the hash is over; Lesson is the reviewer's current,
// editable text. BeforeMemory is the zero snapshot when approval created a new
// memory row.
type Suggestion struct {
	ID             int64
	ProjectID      int64
	OriginalHash   string
	OriginalLesson string
	Lesson         string
	Kind           string
	State          string
	Revision       int64
	Sources        []SuggestionSource
	MemoryID       int64
	BeforeMemory   MemorySnapshot
	AfterMemory    MemorySnapshot
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ResolvedAt     *time.Time
}

// MemorySnapshot is the exact mutable state of one project memory row, stored by
// an approval so a later undo can verify and restore it. Zero when that side of
// the change does not exist.
type MemorySnapshot struct {
	Kind            string    `json:"kind"`
	Content         string    `json:"content"`
	Confidence      string    `json:"confidence"`
	SourceSessionID string    `json:"sourceSessionId"`
	Scope           string    `json:"scope"`
	ScopeKey        string    `json:"scopeKey"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// SuggestionQueue is one candidate lesson a Reflection commit queues.
type SuggestionQueue struct {
	ProjectID int64
	Lesson    string
	Kind      string
	Source    SuggestionSource
}

// QueueOutcome is what the ledger did with one queued candidate, in candidate
// order. SuggestionID is the row's id, 0 for QueueCovered.
type QueueOutcome struct {
	Lesson       string
	Action       string
	SuggestionID int64
}

// ReflectionCommit is everything one Reflection commit writes: the display
// entry, its validated candidate JSON, and the project lessons it queues.
// Workspace selects the shared-scope rows the suppression check reads.
type ReflectionCommit struct {
	SessionID      string
	Content        string
	CreatedAt      time.Time
	ParentID       int64
	ReflectionJSON string
	Workspace      string
	Queue          []SuggestionQueue
}

// SaveReflectionCommit inserts the Reflection message, moves the session's branch
// tip to it, and applies Queue, all in ONE transaction: the dedup lookup for each
// candidate runs on that same transaction. Any failure rolls the transaction
// back: no Reflection row, no changed tip and no suggestion write is visible. It
// fills each queue item's Source.ReflectionID with the new message row id before
// queueing, and returns the new row id and the outcomes in Queue order.
func (db *DB) SaveReflectionCommit(c ReflectionCommit) (int64, []QueueOutcome, error)

// QueueSuggestion applies one candidate in its own transaction with the same
// rules SaveReflectionCommit applies to one queue item. create reports whether a
// row was inserted.
func (db *DB) QueueSuggestion(ctx context.Context, projectID int64, workspace string, q SuggestionQueue, now time.Time) (QueueOutcome, error)

// ListSuggestions returns the project's suggestions newest first: pending rows
// first, then resolved history. It never reads another project's rows.
func (db *DB) ListSuggestions(ctx context.Context, projectID int64) ([]Suggestion, error)

// GetSuggestion reads one suggestion scoped to projectID.
func (db *DB) GetSuggestion(ctx context.Context, projectID, id int64) (Suggestion, error)

// EditSuggestion changes a pending suggestion's Lesson and Kind when revision
// matches. OriginalLesson, OriginalHash, Sources and the Reflection provenance
// are untouched; revision increments. A non-pending row is ErrSuggestionState, a
// wrong revision ErrSuggestionStale, an unknown kind ErrSuggestionKind and an
// empty lesson ErrSuggestionLesson.
func (db *DB) EditSuggestion(ctx context.Context, projectID, id, revision int64, lesson, kind string, now time.Time) (Suggestion, error)

// DismissSuggestion resolves a pending suggestion as dismissed.
func (db *DB) DismissSuggestion(ctx context.Context, projectID, id, revision int64, now time.Time) (Suggestion, error)

// ApproveSuggestion applies the reviewed lesson to project memory in ONE
// transaction: a non-pending row is ErrSuggestionState and a wrong revision
// ErrSuggestionStale. With no exact memory in the project's context it creates a
// confirmed project-scoped memory; with an exact tentative or stale project row
// it reuses that row as confirmed with the reviewed kind, lesson and source
// session; with an exact confirmed project row it refreshes kind, source session
// and updated_at and keeps the existing wording; with an exact non-stale
// workspace or global row it resolves the suggestion as covered and mutates no
// memory. It stores memory_id and the exact before/after snapshots. No
// workspace or global row is ever written.
func (db *DB) ApproveSuggestion(ctx context.Context, projectID, id, revision int64, workspace string, now time.Time) (Suggestion, error)

// UndoSuggestion undoes an approved suggestion in ONE transaction. It reads the
// linked memory row and requires it to be project-scoped, owned by projectID and
// exactly equal to the stored after snapshot; anything else is ErrUndoUnsafe and
// changes nothing. It deletes a row the approval created, or restores the stored
// before snapshot of a row it reused or refreshed, then marks the suggestion
// undone. Undo never writes a workspace or global memory.
func (db *DB) UndoSuggestion(ctx context.Context, projectID, id int64, now time.Time) (Suggestion, error)

// ReviewedLesson returns the suggestion's current reviewed lesson text, scoped to
// the owning project. It mutates nothing.
func (db *DB) ReviewedLesson(ctx context.Context, projectID, suggestionID int64) (string, error)

// GenerationTurnExists reports whether generation still holds an archived turn
// whose turn_seq is turnSeq, so a citation that outlived the live branch can be
// rechecked.
func (db *DB) GenerationTurnExists(generationID string, turnSeq int) (bool, error)

// SuggestionSummary renders the server-generated result-time summary of one
// commit's outcomes: a fixed sentence naming the counts of newly queued, merged,
// already covered and already reviewed candidates. It is "" when outcomes is
// empty and never contains a lesson's wording.
func SuggestionSummary(outcomes []QueueOutcome) string
```

### `internal/app/session` — the atomic session entry

```go
// internal/app/session/messages.go, beside ML-01's AddReflection
//
// AddReflectionQueued commits the Reflection entry exactly as AddReflection does
// and, when candidate carries project lessons, queues them as project suggestions
// in the SAME project-database transaction through db.SaveReflectionCommit: the
// message row, the branch tip and every suggestion insert/update commit together
// or not at all. A candidate with no lesson calls ML-01's SaveReflectionMessage
// path and returns no outcome. On any error nothing is appended, no id is
// advanced, no event is published and no outcome is reported. workspace is the
// session's workspace name for the shared-scope suppression check.
func (s *State) AddReflectionQueued(content string, candidate ReflectionCandidate, projectID int64, workspace string) (Message, []db.QueueOutcome, error)
```

### `internal/acpwire` — the wire types

```go
// internal/acpwire/suggestions.go (new)
package acpwire

const (
	MethodSuggestionList    = "session/suggestion_list"
	MethodSuggestionEdit    = "session/suggestion_edit"
	MethodSuggestionApprove = "session/suggestion_approve"
	MethodSuggestionDismiss = "session/suggestion_dismiss"
	MethodSuggestionUndo    = "session/suggestion_undo"
)

// SuggestionCitation is one cited source turn, with whether the agent side
// could resolve it just now.
type SuggestionCitation struct {
	Generation string `json:"generation,omitempty"`
	Turn       string `json:"turn"`
	Accessible bool   `json:"accessible"`
}

// SuggestionSource is one suggestion's immutable provenance. Rationale is
// untrusted display text.
type SuggestionSource struct {
	ReflectionID int64                `json:"reflectionId,omitempty"`
	SessionID    string               `json:"sessionId,omitempty"`
	Generation   string               `json:"generation,omitempty"`
	Rationale    string               `json:"rationale,omitempty"`
	Citations    []SuggestionCitation `json:"citations,omitempty"`
}

// SuggestionEntry is one suggestion on the wire. SourceAvailable is the agent
// side's recheck: false means every cited turn is gone, which disables approval
// while dismissal stays possible.
type SuggestionEntry struct {
	ID              int64              `json:"id"`
	Kind            string             `json:"kind"`
	State           string             `json:"state"`
	OriginalLesson  string             `json:"originalLesson"`
	Lesson          string             `json:"lesson"`
	Revision        int64              `json:"revision"`
	Sources         []SuggestionSource `json:"sources,omitempty"`
	MemoryID        int64              `json:"memoryId,omitempty"`
	SourceAvailable bool               `json:"sourceAvailable"`
	CreatedAt       time.Time          `json:"createdAt"`
	UpdatedAt       time.Time          `json:"updatedAt"`
	ResolvedAt      *time.Time         `json:"resolvedAt,omitempty"`
}

// SuggestionsResult is session/suggestion_list's result: pending suggestions
// separate from resolved history, each newest first.
type SuggestionsResult struct {
	Pending  []SuggestionEntry `json:"pending"`
	Resolved []SuggestionEntry `json:"resolved"`
}

// SuggestionResult is every suggestion mutation's result: the committed entry.
type SuggestionResult struct {
	Entry SuggestionEntry `json:"entry"`
}

type SuggestionEditParams struct {
	SessionID string `json:"sessionId"`
	ID        int64  `json:"id"`
	Revision  int64  `json:"revision"`
	Lesson    string `json:"lesson"`
	Kind      string `json:"kind"`
}

type SuggestionDecisionParams struct {
	SessionID string `json:"sessionId"`
	ID        int64  `json:"id"`
	Revision  int64  `json:"revision"`
}

type SuggestionUndoParams struct {
	SessionID string `json:"sessionId"`
	ID        int64  `json:"id"`
}

// internal/acpwire/endcalls.go — ML-01's ReflectResult gains, beside ML-03's
// PreferenceNotice:
//
// SuggestionSummary is the server-generated result-time summary of the project
// suggestions the commit queued, merged, or found already covered or reviewed.
// Later status changes appear in the memory surfaces, never here.
type ReflectResult struct {
	Text              string `json:"text"`
	PreferenceNotice  string `json:"preferenceNotice,omitempty"`
	SuggestionSummary string `json:"suggestionSummary,omitempty"`
}
```

### `internal/acp/service` — the session's suggestion operations

```go
// internal/acp/service/suggestions.go (new)
package service

// SuggestionStore is the project suggestion ledger the session's suggestion
// operations use. *db.DB satisfies it; a stub satisfies it in tests.
type SuggestionStore interface {
	ListSuggestions(ctx context.Context, projectID int64) ([]db.Suggestion, error)
	GetSuggestion(ctx context.Context, projectID, id int64) (db.Suggestion, error)
	EditSuggestion(ctx context.Context, projectID, id, revision int64, lesson, kind string, now time.Time) (db.Suggestion, error)
	ApproveSuggestion(ctx context.Context, projectID, id, revision int64, workspace string, now time.Time) (db.Suggestion, error)
	DismissSuggestion(ctx context.Context, projectID, id, revision int64, now time.Time) (db.Suggestion, error)
	UndoSuggestion(ctx context.Context, projectID, id int64, now time.Time) (db.Suggestion, error)
	ReviewedLesson(ctx context.Context, projectID, suggestionID int64) (string, error)
	GenerationTurnExists(generationID string, turnSeq int) (bool, error)
}

var _ SuggestionStore = (*db.DB)(nil)

// internal/acp/service/service.go: Deps gains, beside Preferences (ML-03)
	// Suggestions is the project suggestion ledger. Nil means the session
	// uses its state's project database, which satisfies SuggestionStore.
	// With neither, every suggestion call refuses with CodeNoDatabase.
	Suggestions SuggestionStore

// internal/acp/service/suggestions.go

// Suggestions lists the session project's suggestions: pending first, then
// resolved history, newest first, each with its cited turns rechecked against
// the owning project. The project comes from the session, never from the
// caller. It refuses with CodeNoDatabase when there is no ledger.
func (s *Session) Suggestions(ctx context.Context) (acpwire.SuggestionsResult, error)

// EditSuggestion changes a pending suggestion's lesson and kind at revision. A
// stale revision, a wrong state, an unknown kind or an empty lesson is
// CodeInvalidParams naming which, with nothing changed.
func (s *Session) EditSuggestion(ctx context.Context, id, revision int64, lesson, kind string) (acpwire.SuggestionResult, error)

// ApproveSuggestion applies a pending suggestion to project memory. It first
// rechecks the cited turns: when every cited turn is gone it refuses with
// CodeInvalidParams and changes nothing. The project comes from the session.
func (s *Session) ApproveSuggestion(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error)

// DismissSuggestion resolves a pending suggestion as dismissed.
func (s *Session) DismissSuggestion(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error)

// UndoSuggestion undoes an approved suggestion when its linked project memory
// still matches the applied snapshot. Otherwise it refuses with
// CodeInvalidParams and changes nothing.
func (s *Session) UndoSuggestion(ctx context.Context, id int64) (acpwire.SuggestionResult, error)

// ReviewedLesson returns a suggestion's current reviewed lesson text, scoped to
// the owning project. Session therefore satisfies ML-03's SuggestionLessonSource,
// and New assigns the session as its own suggestion source when Deps carries no
// other. It never mutates the suggestion.
func (s *Session) ReviewedLesson(ctx context.Context, projectID, suggestionID int64) (string, error)
```

### `internal/acp` — the wire handlers

```go
// internal/acp/suggestions.go (new)
package acp

// SuggestionManager dispatches the session/suggestion_* methods onto the
// session's service, as BrowserManager does for the browser methods.
type SuggestionManagerConfig struct {
	Lookup func(sessionID string) (*service.Session, bool)
}

type SuggestionManager struct { /* unexported fields */ }

func NewSuggestionManager(cfg SuggestionManagerConfig) *SuggestionManager

func (m *SuggestionManager) List(ctx context.Context, params json.RawMessage) (any, error)
func (m *SuggestionManager) Edit(ctx context.Context, params json.RawMessage) (any, error)
func (m *SuggestionManager) Approve(ctx context.Context, params json.RawMessage) (any, error)
func (m *SuggestionManager) Dismiss(ctx context.Context, params json.RawMessage) (any, error)
func (m *SuggestionManager) Undo(ctx context.Context, params json.RawMessage) (any, error)

// registerSuggestions registers the five new-only methods through
// settingsFailureOf (internal/acp/settings.go:988), as registerBrowsers
// (internal/acp/browsers.go:532) registers its new-only ones: no marshalOr
// branch and no entry in others.
func registerSuggestions(srv *Server, m *SuggestionManager)
```

### `internal/acpclient` — the client seam

```go
// internal/acpclient/acpclient.go: Session gains, beside Memories (line 688)
	// Suggestions lists the project's suggestions: pending first, then
	// resolved history.
	//
	// ACP: session/suggestion_list (new).
	Suggestions(ctx context.Context) (acpwire.SuggestionsResult, error)

	// EditSuggestion changes a pending suggestion's lesson and kind at
	// revision.
	//
	// ACP: session/suggestion_edit (new).
	EditSuggestion(ctx context.Context, id, revision int64, lesson, kind string) (acpwire.SuggestionResult, error)

	// ApproveSuggestion applies a pending suggestion to project memory at
	// revision.
	//
	// ACP: session/suggestion_approve (new).
	ApproveSuggestion(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error)

	// DismissSuggestion resolves a pending suggestion as dismissed.
	//
	// ACP: session/suggestion_dismiss (new).
	DismissSuggestion(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error)

	// UndoSuggestion undoes an approved suggestion when its memory is
	// unchanged.
	//
	// ACP: session/suggestion_undo (new).
	UndoSuggestion(ctx context.Context, id int64) (acpwire.SuggestionResult, error)

// internal/acpclient/rpc/suggestions.go (new): each method
//   var result acpwire.SuggestionResult
//   if err := s.conn.Call(ctx, acpwire.MethodSuggestionX, params, &result); err != nil { return ..., err }
//   return result, nil
// as Session.Command does (internal/acpclient/rpc/browsers.go:59-67).

// internal/acpclient/methods.go: Methods gains five rows beside the memory rows
// (Exists false, as a new method's row is):
	{Iface: "Session", Name: "Suggestions", ACP: "session/suggestion_list"},
	{Iface: "Session", Name: "EditSuggestion", ACP: "session/suggestion_edit"},
	{Iface: "Session", Name: "ApproveSuggestion", ACP: "session/suggestion_approve"},
	{Iface: "Session", Name: "DismissSuggestion", ACP: "session/suggestion_dismiss"},
	{Iface: "Session", Name: "UndoSuggestion", ACP: "session/suggestion_undo"},
```

### `web/bridge/contract` — the stdlib-only Studio wire

```go
// web/bridge/contract/suggestions.go (new)
package contract

// SuggestionCitation is one cited source turn, with whether it was accessible
// at the read.
type SuggestionCitation struct {
	Generation string `json:"generation,omitempty"`
	Turn       string `json:"turn"`
	Accessible bool   `json:"accessible"`
}

// SuggestionSource is one suggestion's provenance. Rationale is untrusted
// display text.
type SuggestionSource struct {
	ReflectionID int64                `json:"reflectionId,omitempty"`
	SessionID    string               `json:"sessionId,omitempty"`
	Generation   string               `json:"generation,omitempty"`
	Rationale    string               `json:"rationale,omitempty"`
	Citations    []SuggestionCitation `json:"citations,omitempty"`
}

// SuggestionEntry is one project suggestion: GET /api/library/suggestions's
// entry. Times are RFC 3339 strings, as MemoryEntry's are.
type SuggestionEntry struct {
	ID              int64              `json:"id"`
	Kind            string             `json:"kind"`
	State           string             `json:"state"`
	OriginalLesson  string             `json:"originalLesson"`
	Lesson          string             `json:"lesson"`
	Revision        int64              `json:"revision"`
	Sources         []SuggestionSource `json:"sources,omitempty"`
	MemoryID        int64              `json:"memoryId,omitempty"`
	SourceAvailable bool               `json:"sourceAvailable"`
	CreatedAt       string             `json:"createdAt"`
	UpdatedAt       string             `json:"updatedAt"`
	ResolvedAt      string             `json:"resolvedAt,omitempty"`
}

// SuggestionsResult is GET /api/library/suggestions's answer.
type SuggestionsResult struct {
	Pending  []SuggestionEntry `json:"pending"`
	Resolved []SuggestionEntry `json:"resolved"`
}

// SuggestionResult is every suggestion write's answer.
type SuggestionResult struct {
	Entry SuggestionEntry `json:"entry"`
}

// SuggestionEdit is PATCH /api/library/suggestions/{id}'s body.
type SuggestionEdit struct {
	Revision int64  `json:"revision"`
	Lesson   string `json:"lesson"`
	Kind     string `json:"kind"`
}

// SuggestionDecision is the body the approve and dismiss writes take. The
// undo write takes no body.
type SuggestionDecision struct {
	Revision int64 `json:"revision"`
}

// web/bridge/contract/viewers.go: ContainerViewerMethods gains, in sorted
// order after "session/suggest" (line 84):
	"session/suggestion_approve",
	"session/suggestion_dismiss",
	"session/suggestion_edit",
	"session/suggestion_list",
	"session/suggestion_undo",
```

### `internal/app/tui/memory` — the Suggestions mode

```go
// internal/app/tui/memory/messages.go gains
//
// SuggestionActionMsg is emitted after a suggestion action so the parent model
// can note the receipt. Text is the suggestion's lesson first line.
type SuggestionActionMsg struct {
	Action string
	Text   string
	Err    error
}

// internal/app/tui/memory/suggestions.go (new)
//
// SuggestionSource is what the browser's Suggestions mode calls on the session
// seam. A nil List means the mode is unavailable.
type SuggestionSource struct {
	List    func(ctx context.Context) (acpwire.SuggestionsResult, error)
	Edit    func(ctx context.Context, id, revision int64, lesson, kind string) (acpwire.SuggestionResult, error)
	Approve func(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error)
	Dismiss func(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error)
	Undo    func(ctx context.Context, id int64) (acpwire.SuggestionResult, error)
}

// WithSuggestions attaches src to the browser and returns it, so NewPanel keeps
// its signature.
func (p *BrowserPanel) WithSuggestions(src SuggestionSource) *BrowserPanel

// SuggestionLine renders one suggestion row inside width columns through
// chrome.Row, as the memory rows are (panel.go:124-140): the state, the kind,
// the lesson's first line, and a muted source line naming "source unavailable"
// when SourceAvailable is false. A resolved row names its state and no action.
func SuggestionLine(e acpwire.SuggestionEntry, width int) string
```

### Studio — the Dart surface

```dart
// app/lib/src/client/bridge_client.dart gains, beside memory (line 876)
Future<SuggestionsResult> suggestions({required String project});
Future<SuggestionResult> editSuggestion({required String project, required int id, required int revision, required String lesson, required String kind});
Future<SuggestionResult> approveSuggestion({required String project, required int id, required int revision});
Future<SuggestionResult> dismissSuggestion({required String project, required int id, required int revision});
Future<SuggestionResult> undoSuggestion({required String project, required int id});

// app/lib/src/model/suggestions_model.dart (new)
//
// SuggestionsModel holds the loaded lists, the busy flag and the last error,
// and reloads after a committed mutation, keeping the previous lists on a
// failure.
class SuggestionsModel extends ChangeNotifier {
  SuggestionsModel({required this.client, required this.project});
  List<SuggestionEntry> get pending;
  List<SuggestionEntry> get resolved;
  bool get busy;
  String? get error;
  Future<void> load();
  Future<void> edit(SuggestionEntry entry, {required String lesson, required String kind});
  Future<void> approve(SuggestionEntry entry);
  Future<void> dismiss(SuggestionEntry entry);
  Future<void> undo(SuggestionEntry entry);
}

// app/lib/src/ui/library/suggestions_section.dart (new)
//
// SuggestionsSection renders pending suggestions, then resolved history, from
// the kit and tokens only (docs/studio-flutter/design-system.md).
class SuggestionsSection extends StatefulWidget {
  const SuggestionsSection({super.key, required this.model, this.state});
  final SuggestionsModel model;
  final StateKind? state;
}
```

---

## Task 1: The project suggestion ledger

**Goal:** one project database holds project-scoped suggestions with exact dedup
queueing, revision-checked edit and dismiss, and archived-turn existence reads,
enforced inside transactions.

**Files:** `internal/db/migration_suggestions.go` (new),
`internal/db/suggestions.go` (new), `internal/db/migrations.go`,
`internal/db/suggestions_test.go` (new).

**Steps:**

1. `migration_suggestions.go` (new): declare `migrateProjectSuggestions(tx execer) error`.
   Read `PRAGMA table_info(project_suggestions)` the way
   `migrationToolAuditAddContent` reads `PRAGMA table_info(turn_tool_audit)`
   (`internal/db/migration_toolaudit.go:40-64`); when a row named
   `project_suggestions` exists return nil, else run through `tx.Exec`:
   - `CREATE TABLE IF NOT EXISTS project_suggestions (id INTEGER PRIMARY KEY AUTOINCREMENT, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, original_hash TEXT NOT NULL, original_lesson TEXT NOT NULL, lesson TEXT NOT NULL, kind TEXT NOT NULL DEFAULT 'fact', state TEXT NOT NULL DEFAULT 'pending', revision INTEGER NOT NULL DEFAULT 1, sources_json TEXT NOT NULL DEFAULT '[]', memory_id INTEGER NOT NULL DEFAULT 0, before_memory_json TEXT NOT NULL DEFAULT '', after_memory_json TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, resolved_at TEXT NOT NULL DEFAULT '')`
   - `CREATE UNIQUE INDEX IF NOT EXISTS idx_project_suggestions_hash ON project_suggestions(project_id, original_hash)`
   - `CREATE INDEX IF NOT EXISTS idx_project_suggestions_state ON project_suggestions(project_id, state)`
2. `internal/db/migrations.go`: in the `init()` at line 346 append
   `migrations = append(migrations, migrateProjectSuggestions)` last, after ML-01's
   `migrateMessageReflection`, so it takes version 8.
3. `internal/db/suggestions.go` (new): declare every symbol under
   **Contracts → `internal/db`** verbatim (the const blocks, `SuggestionKinds`, the
   errors, the types, and every method signature).
4. Same file: add the row reader: `suggestionColumns` naming the 15 columns,
   `scanSuggestion(row rowScanner) (Suggestion, error)` parsing `created_at`,
   `updated_at` and `resolved_at` as RFC 3339 (UTC; `resolved_at` empty is nil)
   and `sources_json`, `before_memory_json`, `after_memory_json` as JSON
   (`""` is the zero value). Use the existing `rowScanner` interface
   (`internal/db/memories.go:139`).
5. Same file: add `queueSuggestionInTx(tx execer, projectID int64, workspace string, q SuggestionQueue, now time.Time) (QueueOutcome, error)`,
   the one dedup implementation. Its body, in this order:
   - `lesson := strings.TrimSpace(q.Lesson)`; empty is `ErrSuggestionLesson`;
     `kind := q.Kind`; `""` becomes `"fact"`; a kind outside `SuggestionKinds`
     is `ErrSuggestionKind`.
   - `hash := MemoryContentHash(lesson)`; read
     `SELECT ` + suggestionColumns + ` FROM project_suggestions WHERE project_id = ? AND original_hash = ?`.
     A row appends `q.Source` to `Sources` only when no existing source has the
     same `ReflectionID` and equal `Turns`, writes the new `sources_json`, and
     changes nothing else — no `lesson`, `kind`, `original_lesson`, `revision` or
     `state`. A `pending` row returns `QueueMerged`; any resolved row returns
     `QueueReviewed`; both return the row id.
   - else read `SELECT id FROM memories WHERE content_hash = ? AND confidence NOT IN ('tentative','stale') AND ((scope = 'project' AND project_id = ?) OR (scope = 'workspace' AND ? <> '' AND scope_key = ?) OR scope = 'global') LIMIT 1`
     with `(hash, projectID, workspace, workspace)`. A row returns
     `QueueOutcome{Lesson: q.Lesson, Action: QueueCovered}` and no suggestion
     row: an exact non-stale shared or confirmed project memory covers it. An exact
     `tentative` or `stale` project row is deliberately not a suppression.
   - else `INSERT INTO project_suggestions (project_id, original_hash, original_lesson, lesson, kind, state, revision, sources_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`
     with `projectID`, `hash`, `lesson` (as `original_lesson`), `lesson`, `kind`,
     `SuggestionStatePending`, one-source JSON and `now.UTC().Format(time.RFC3339)`,
     and return `QueueOutcome{Lesson: q.Lesson, Action: QueueQueued, SuggestionID: id}`.
6. Same file: `QueueSuggestion` runs `db.withImmediateTx(context.Background(), "queue suggestion", ...)`
   (`internal/db/db.go:92`) calling `queueSuggestionInTx` inside.
7. Same file: `GetSuggestion` reads
   `SELECT ` + suggestionColumns + ` FROM project_suggestions WHERE id = ? AND project_id = ?`,
   mapping `sql.ErrNoRows` to `ErrSuggestionNotFound`; `ListSuggestions` reads
   `... WHERE project_id = ? ORDER BY CASE state WHEN 'pending' THEN 0 ELSE 1 END, created_at DESC, id DESC`.
   `EditSuggestion` and `DismissSuggestion` each open one transaction
   (`db.sqlDB.Begin()` with `defer tx.Rollback()`), read the row scoped to
   `projectID`, compare `revision` (`ErrSuggestionStale`), accept `pending` only
   (`ErrSuggestionState`), and for edit validate the trimmed lesson and kind as
   step 5 does, write `lesson`, `kind`, `updated_at` and `revision = revision + 1`
   (dismiss writes `state = 'dismissed'`, `resolved_at`, `updated_at`,
   `revision + 1`), commit, and return the row re-read inside the transaction.
   `ReviewedLesson` reads `SELECT lesson FROM project_suggestions WHERE id = ? AND project_id = ?`
   (`sql.ErrNoRows` → `ErrSuggestionNotFound`). `GenerationTurnExists` reads
   `SELECT 1 FROM generation_turns WHERE generation_id = ? AND turn_seq = ? LIMIT 1`
   and maps `sql.ErrNoRows` to false.
8. `suggestions_test.go` (new): one test function per behavior, on a fresh
   `db.Open` in `t.TempDir()` with two projects:
   - `TestQueueSuggestionInsertsOnePendingRow` (outcome `QueueQueued`, one row,
     `original_lesson` and `lesson` equal the input, kind `fact`, revision 1, one
     source, `memory_id` 0).
   - `TestQueueSuggestionMergesPendingSourceWithoutOverwritingEdits` (edit the
     lesson and kind, then queue an exact duplicate from another Reflection id →
     one row, `QueueMerged`, lesson, kind and revision unchanged, two sources).
   - `TestQueueSuggestionKeepsResolvedSuggestionResolved` (dismiss, then queue an
     exact duplicate → `QueueReviewed`, state still `dismissed`, two sources).
   - `TestQueueSuggestionSuppressesWhenAnActiveMemoryCoversIt` (a confirmed
     project memory of the same content → `QueueCovered`, no suggestion row; the
     same with a `global` row, and with a `workspace` row whose `scope_key` equals
     the passed workspace).
   - `TestQueueSuggestionStaysPendingOverATentativeProjectMemory` (an exact
     tentative row → `QueueQueued`, one pending suggestion), and the same with a
     `stale` row.
   - `TestQueueSuggestionKeepsSimilarLessonsDistinct` (one word different → two
     rows; a punctuation change → two rows).
   - `TestSuggestionsAreScopedToTheOwningProject` (`ListSuggestions` returns none
     of the other project's rows; `GetSuggestion` with the wrong project is
     `ErrSuggestionNotFound`).
   - `TestEditSuggestionRejectsAStaleRevisionAndKeepsTheRow` (old revision →
     `ErrSuggestionStale`; the right revision succeeds and increments).
   - `TestEditSuggestionRefusesAnEmptyLessonAndAnUnknownKind`
     (`ErrSuggestionLesson`, `ErrSuggestionKind`, row unchanged).
   - `TestEditSuggestionKeepsOriginalLessonAndSources` (original lesson, sources
     and their timestamps unchanged).
   - `TestDismissSuggestionResolvesPendingAndRefusesAResolvedRow` (`dismissed`,
     `resolved_at` set, revision incremented; a second dismiss is
     `ErrSuggestionState`).
   - `TestReviewedLessonIsScopedToTheProject`.
   - `TestGenerationTurnExistsReadsArchivedTurns` (archive one turn through
     `ArchiveTurns` (`internal/db/generations.go:68`), true for its `turn_seq`,
     false for another generation and another sequence).
   - `TestProjectSuggestionsMigrationIsIdempotent` (run the migration twice and
     reopen the database; no error and one table shape).

**Verify:** `scripts/test.sh quick ./internal/db -run 'Suggestion|ReviewedLesson|GenerationTurn'`
→ every listed test passes; `scripts/test.sh quick ./internal/db` → the whole
package passes, including the migration-idempotence coverage.

---

## Task 2: The atomic Reflection commit with queued suggestions

**Goal:** one transaction writes the Reflection message, moves the branch tip and
queues every project lesson, and the session entry appends nothing on any failure.

**Files:** `internal/db/suggestions.go`, `internal/db/suggestion_commit_test.go` (new),
`internal/app/session/messages.go`, `internal/app/session/reflection_queue_test.go` (new).

**Steps:**

1. `suggestions.go`: add `SaveReflectionCommit` per **Contracts**. Body:
   `tx, err := db.sqlDB.Begin()`; `defer tx.Rollback()`; insert the message row
   with the same column list ML-01's `SaveReflectionMessage` inserts —
   `session_id`, `role` `"system"`, `content_type` `"reflection"`, `reasoning`
   NULL, `think_duration_ms` NULL, `created_at` `c.CreatedAt.UTC().Format(time.RFC3339)`,
   `final` 0, `parent_id` NULL when `c.ParentID <= 0`, `step_seq` NULL,
   `images_json` `""`, `reflection_json` `c.ReflectionJSON`; move the tip with
   `UPDATE agent_sessions SET leaf_message_id = ?, branch_emptied = 0 WHERE id = ?`
   and the new row id; then for each `q` of `c.Queue` in order, set
   `q.ProjectID = c.ProjectID` when it is 0, set `q.Source.ReflectionID` to the new
   row id, call `queueSuggestionInTx(tx, q.ProjectID, c.Workspace, q, c.CreatedAt)`
   and append its outcome; `tx.Commit()`. Any error returns `0, nil, err` with the
   rollback done.
2. Same file: add `SuggestionSummary` per **Contracts**. Body: count outcomes by
   `Action`; return `""` when `len(outcomes) == 0`; else
   `fmt.Sprintf("queued %d new, merged %d, already covered %d, already reviewed %d", queued, merged, covered, reviewed)`.
   It never includes a lesson's wording.
3. `internal/app/session/messages.go`: add `AddReflectionQueued` per **Contracts**
   beside ML-01's `AddReflection`. Body: marshal `candidate` to JSON and return
   the error on failure; `if !s.persistenceEnabled()` return the error ML-01's
   `AddReflection` returns; take `s.mu`; build
   `db.ReflectionCommit{SessionID: s.sessionID, Content: content, CreatedAt: s.clockNow(), ParentID: s.leafDBID, ReflectionJSON: string(raw), Workspace: workspace, Queue: queue}`
   where each `queue` item is
   `db.SuggestionQueue{ProjectID: projectID, Lesson: l.Lesson, Kind: "fact", Source: db.SuggestionSource{SessionID: s.sessionID, Generation: candidate.Generation, Rationale: l.Rationale, Turns: l.Turns}}`
   for each `l` of `candidate.Lessons` in order; call
   `s.db.SaveReflectionCommit(commit)` — which fills each source's `ReflectionID`
   with the new row id; on error unlock and return `Message{}, nil, err` with
   nothing appended, `s.nextMsgID` unchanged, `s.leafID` unchanged and no event
   published; on success append the in-memory message exactly as ML-01's
   `AddReflection` appends it (the id above `s.nextMsgID`, `DBID` the new row id,
   `RoleSystem`, `ContentTypeReflection`, `ReflectionJSON: string(raw)`), set
   `s.leafID`, unlock and publish `EventMessageAdded`. When
   `len(candidate.Lessons) == 0` it calls `s.db.SaveReflectionMessage` with the
   same arguments ML-01's `AddReflection` passes and returns no outcome.
4. `suggestion_commit_test.go` (new):
   `TestSaveReflectionCommitWritesRowTipAndSuggestions` (two lessons → one
   reflection row, the tip at it, two pending suggestions, two `QueueQueued`
   outcomes, each source's `ReflectionID` the new row id);
   `TestSaveReflectionCommitRollsBackEverythingOnSuggestionFailure` (a queue item
   with kind `"nonsense"` → error, `GetMessages` holds no reflection row, the
   branch tip is unchanged and no suggestion row exists);
   `TestSaveReflectionCommitReportsCoveredWithoutARow` (one covered and one new
   lesson → outcomes `QueueCovered` then `QueueQueued`, one suggestion row);
   `TestSuggestionSummaryCountsEveryOutcome` (one of each action plus the empty
   case).
5. `reflection_queue_test.go` (new), on a persisted session state as ML-01's
   `TestAddReflectionPersistsAndPublishes` builds one:
   `TestAddReflectionQueuedPersistsRowAndSuggestions` (one reflection message with
   `ContentTypeReflection`, `LeafID` at it, one pending suggestion whose
   `memory_id` is 0 and whose source carries the reflection message's `DBID` and
   the cited turns);
   `TestAddReflectionQueuedWithNoLessonCallsThePlainCommit` (an empty `Lessons`
   slice → one message, no suggestion, no outcome);
   `TestAddReflectionQueuedStoresNothingWhenSuggestionsFail` (a lesson whose kind
   is invalid, or a closed database → error, `Messages()` unchanged, `LeafID()`
   unchanged, no suggestion row).

**Verify:** `scripts/test.sh quick ./internal/db -run 'SaveReflectionCommit|SuggestionSummary'`
→ passes; `scripts/test.sh quick ./internal/app/session -run 'AddReflectionQueued'`
→ passes.

---

## Task 3: Approval, covered resolution and safe undo

**Goal:** approving applies a suggestion to project memory in one transaction with
before/after snapshots, resolves `covered` without touching shared memory, and undo
restores or deletes only an unchanged project row.

**Files:** `internal/db/suggestions.go`, `internal/db/suggestion_apply_test.go` (new).

**Steps:**

1. `suggestions.go`: add `snapshotOfMemory(m Memory) MemorySnapshot` and
   `applySnapshot` reads/writes the seven fields (kind, content, confidence,
   source session, scope, scope key, updated_at) in both directions.
2. Same file: `ApproveSuggestion` per **Contracts**. One transaction
   (`db.sqlDB.Begin()` with `defer tx.Rollback()`): read the suggestion scoped to
   `projectID` (`ErrSuggestionNotFound`), compare `revision` (`ErrSuggestionStale`),
   require `pending` (`ErrSuggestionState`), then `hash := MemoryContentHash(s.Lesson)`
   and resolve the case:
   - read `SELECT ` + memoryColumns + ` FROM memories WHERE content_hash = ? AND confidence NOT IN ('tentative','stale') AND ((scope = 'workspace' AND ? <> '' AND scope_key = ?) OR scope = 'global') LIMIT 1`
     with `(hash, workspace, workspace)`: a row resolves the suggestion as
     `covered` — `state = 'covered'`, `resolved_at`, `updated_at`,
     `revision + 1`, `memory_id` 0, no snapshot — and writes no memory;
   - else read `SELECT ` + memoryColumns + ` FROM memories WHERE content_hash = ? AND project_id = ? AND scope = 'project' LIMIT 1`
     for `(hash, projectID)`. A `confirmed` row keeps its wording:
     `before := snapshotOfMemory(row)`, then
     `UPDATE memories SET kind = ?, source_session_id = COALESCE(NULLIF(?, ''), source_session_id), updated_at = ? WHERE id = ?`
     with the reviewed kind, the suggestion's first source session id and `now`,
     then `after` from the row re-read inside the transaction. A `tentative` or
     `stale` row is reused: `before := snapshotOfMemory(row)`, then
     `UPDATE memories SET kind = ?, content = ?, content_hash = ?, confidence = 'confirmed', source_session_id = COALESCE(NULLIF(?, ''), source_session_id), updated_at = ? WHERE id = ?`
     with the reviewed kind, lesson, `hash`, the source session id and `now`,
     then `after`;
   - else insert a confirmed project row:
     `INSERT INTO memories (project_id, kind, content, content_hash, confidence, source_session_id, created_at, updated_at, scope, scope_key, owner_id, learned_agent, learned_step, confirmed_by) VALUES (?, ?, ?, ?, 'confirmed', COALESCE(NULLIF(?, ''), ''), ?, ?, 'project', '', '', '', 0, '[]')`
     with the reviewed kind, lesson, `hash`, the suggestion's first source
     session id, and `now.UTC().Format(time.RFC3339)` for both timestamps, then
     `pruneMemories(tx, projectID)` as `SaveMemoryWith` does
     (`internal/db/memories.go:113`); `before` is the zero snapshot and `after`
     the inserted row's snapshot.
   Write `state = 'approved'` (or `'covered'`), `memory_id`, the two snapshot JSON
   strings, `resolved_at`, `updated_at` and `revision + 1`, commit, and return
   the row re-read in the transaction.
3. Same file: `UndoSuggestion` per **Contracts**. One transaction: read the
   suggestion scoped to `projectID`; require `approved` (`ErrSuggestionState`);
   read the linked row with `SELECT ` + memoryColumns + ` FROM memories WHERE id = ?`
   (`sql.ErrNoRows` → `ErrUndoUnsafe`) and require `scope == MemoryScopeProject`,
   `ProjectID == projectID` and `snapshotOfMemory(row) == s.AfterMemory` (all seven
   fields), otherwise `ErrUndoUnsafe` with nothing written. With `s.BeforeMemory`
   zero run `DELETE FROM memories WHERE id = ?`; otherwise
   `UPDATE memories SET kind = ?, content = ?, content_hash = ?, confidence = ?, source_session_id = NULLIF(?, ''), scope = 'project', scope_key = '', updated_at = ? WHERE id = ?`
   from the before snapshot (`content_hash = MemoryContentHash(before.Content)`).
   Then set `state = 'undone'`, `resolved_at`, `updated_at`, `revision + 1`,
   commit, return the re-read row.
4. `suggestion_apply_test.go` (new), one test function per behavior:
   - `TestApproveCreatesOneConfirmedProjectMemory` (state `approved`, one new
     confirmed project-scoped row with the reviewed lesson and kind, `memory_id`
     its id, zero before snapshot, after snapshot matching the row, and
     `GetScopedMemories` now returns it).
   - `TestApproveReusesATentativeProjectRow` (a tentative exact row → reused and
     now confirmed, kind and source session updated, `memory_id` equal to the old
     id, still one row), and the same with a `stale` row.
   - `TestApproveRefreshesAConfirmedProjectRowAndKeepsItsWording` (queue the
     suggestion, then insert a confirmed exact row with a different kind; approve
     → the row keeps its wording, kind and `updated_at` change, one row, before
     snapshot holding the pre-approval state).
   - `TestApproveResolvesCoveredForASharedScopeRow` (an exact `global` row
     inserted after queueing → state `covered`, `memory_id` 0, the global row
     unchanged), and the same with a `workspace` row for the passed workspace.
   - `TestApproveRejectsAStaleRevisionAndANonPendingRow` (`ErrSuggestionStale`,
     `ErrSuggestionState`, no memory change).
   - `TestConcurrentApproveHasOneWinner` (two goroutines approve the same
     revision → exactly one succeeds, one active project row, the other returns
     `ErrSuggestionStale` or `ErrSuggestionState`).
   - `TestUndoDeletesARowTheApprovalCreated` (after undo: state `undone`, the
     row is gone).
   - `TestUndoRestoresAReusedRow` (the tentative row's kind, content, confidence,
     source session and `updated_at` are restored exactly).
   - `TestUndoRefusesAChangedSharedOrStaleRow` (change the row's content, mark it
     `stale`, or promote it with `PromoteMemory` (`internal/db/memories.go:278`) →
     `ErrUndoUnsafe`, the suggestion stays `approved` and the row is unchanged in
     each case).
   - `TestUndoNeverDeletesOrRewritesASharedMemory` (a `covered` suggestion has no
     linked row: `UndoSuggestion` is `ErrSuggestionState` and the shared row is
     unchanged).
   - `TestApproveAndUndoAreAtomicOnInjectedFailure` (add a `BEFORE UPDATE` trigger
     on `memories` through `db.SQLDB()` that raises an error → approve fails, the
     suggestion is still `pending` and no memory row exists; drop the trigger,
     approve, then add a trigger on `project_suggestions` → undo fails and both
     the row and the suggestion are unchanged).

**Verify:** `scripts/test.sh quick ./internal/db -run 'Suggestion|Undo'` → every
listed test passes; `scripts/test.sh quick ./internal/db` → the package passes.

---

## Task 4: The session's suggestion operations

**Goal:** one session lists, edits, approves, dismisses and undoes its project's
suggestions with cited-turn rechecks, derives the project server-side, and
satisfies ML-03's `SuggestionLessonSource`.

**Files:** `internal/acp/service/service.go`, `internal/acp/service/suggestions.go` (new),
`internal/acp/service/suggestions_test.go` (new).

**Steps:**

1. `service.go`: add the `Suggestions SuggestionStore` field to `Deps` per
   **Contracts**, beside `Memories`-carrying `State`, and add the matching
   `suggestions SuggestionStore` field on `Session` copied in `newSession`
   (the constructor that sets `s.projectID` and `s.state`).
2. `service.go` `New` (line 389): after
   `sess := withExternalAgent(withRecord(newSession(d), d), d)` add
   `if d.SuggestionLessons == nil { d.SuggestionLessons = sess }`, so ML-03's
   conversion seam resolves to this session when the runtime passed none. Then
   keep the existing `withExternalAgent(withRecord(...))` chain; if
   `newSession(d)` does not read `d.SuggestionLessons`, copy `d.SuggestionLessons`
   onto `sess` in `New` the way `withRecord` copies `d.ConfigWritten`.
3. `suggestions.go` (new): declare `SuggestionStore`, the
   `var _ SuggestionStore = (*db.DB)(nil)` assertion and the six methods per
   **Contracts**. Add `func (s *Session) suggestionStore() SuggestionStore`
   returning `s.suggestions` when non-nil, else `s.state.DB()`, else nil; each
   method starts with `store == nil` → `errNoDatabase`
   (`internal/acp/service/browsers.go:11`).
4. Same file: add `entryOf(s db.Suggestion) acpwire.SuggestionEntry` mapping every
   field, `citationAccessible(src db.SuggestionSource, turn string) bool` and
   `sourceAvailable(s db.Suggestion) bool`: a citation is accessible when
   `s.state.Messages()` (`internal/app/session/messages.go:479`) holds a message
   whose `fmt.Sprintf("Turns %d", m.ID)` equals `turn`, else when
   `src.Generation != ""` and `turn`'s trailing decimal integer
   (`strconv.Atoi(strings.TrimPrefix(turn, "Turns "))`) resolves through
   `store.GenerationTurnExists(src.Generation, n)`; `sourceAvailable` is true when
   any citation of any source is accessible (a source with no turns contributes
   none). Map each source's `Turns` into `acpwire.SuggestionCitation{Generation:
   src.Generation, Turn: turn, Accessible: ...}`.
5. Same file: `Suggestions` reads `store.ListSuggestions(ctx, s.projectID)`, splits
   `pending` from the rest (the store's order is pending first, newest first, and
   is preserved as returned), and fills each entry's `SourceAvailable`.
   `EditSuggestion`, `ApproveSuggestion`, `DismissSuggestion` and `UndoSuggestion`
   call the matching store method with `s.projectID` and `time.Now()`, wrap the
   result in `acpwire.SuggestionResult{Entry: entryOf(...)}`, and map every error
   through one `suggestionError(err error) error` helper: `db.ErrSuggestionStale` →
   `&acpwire.Error{Code: acpwire.CodeInvalidParams, Message: "suggestion revision is stale"}`,
   `db.ErrSuggestionState` → `"suggestion state does not allow this action"`,
   `db.ErrUndoUnsafe` → `"undo is unsafe: the memory changed since approval"`,
   `db.ErrSuggestionKind` → `"kind must be fact, architecture or decision"`,
   `db.ErrSuggestionLesson` → `"lesson text is empty"`,
   `db.ErrSuggestionNotFound` → `"unknown suggestion"`, and any other error
   unchanged.
6. Same file: `ApproveSuggestion` first calls `store.GetSuggestion(ctx, s.projectID, id)`,
   and when `!sourceAvailable(s)` returns the `CodeInvalidParams` error
   `"every cited source turn is unavailable"` without calling the store's approve.
   `ReviewedLesson` returns `store.ReviewedLesson(ctx, projectID, suggestionID)`
   with the passed project id only: no other method of this file takes a project
   from a caller.
7. `suggestions_test.go` (new): a stub `SuggestionStore` that records its calls,
   a persisted `session.State` (the shape ML-01's `reflect_test.go` builds) and a
   `service.New(service.Deps{State: ..., Suggestions: stub})` session. One test
   function per behavior:
   - `TestSuggestionsListsPendingAndResolvedWithSources` (two pending and one
     dismissed → `Pending` length 2 in store order, `Resolved` length 1, each
     source's citations present, `SourceAvailable` true).
   - `TestSuggestionsWithoutALedgerIsUnavailable` (a session whose state has no
     database and no store → `CodeNoDatabase`).
   - `TestApproveSuggestionRefusesWhenEveryCitationIsGone` (a suggestion whose
     cited turn resolves neither live nor archived → `CodeInvalidParams`, the
     stub's `ApproveSuggestion` not called).
   - `TestApproveSuggestionAcceptsAnArchivedCitation` (the live branch has no
     such turn, the stub's `GenerationTurnExists` reports true for its generation
     and sequence → the stub's approve is called and its result returned).
   - `TestEditSuggestionPassesTheRevision` (the stub records
     `id`, `revision`, `lesson`, `kind` and `s.projectID`).
   - `TestDismissSuggestionPassesTheRevision`.
   - `TestUndoSuggestionPassesTheIDAndMapsUnsafeUndo` (the stub returns
     `db.ErrUndoUnsafe` → `CodeInvalidParams` naming undo).
   - `TestSuggestionErrorsMapToInvalidParams` (each of the five store errors maps
     to the sentence step 5 pins).
   - `TestReviewedLessonPassesTheProjectAndMutatesNothing` (the stub's
     `ReviewedLesson` is called once and no other stub method is).
   - `TestServiceSatisfiesML03SuggestionLessonSource` (a
     `var _ SuggestionLessonSource = (*Session)(nil)` assertion in the test file,
     and a `service.New(service.Deps{State: ..., Suggestions: stub})` session
     answers `ReviewedLesson` through the same stub).

**Verify:** `scripts/test.sh quick ./internal/acp/service -run 'Suggestion|ReviewedLesson'`
→ every listed test passes; `scripts/test.sh quick ./internal/acp/service` → the
package passes.

---

## Task 5: Reflection commits its lessons and reports the summary

**Goal:** a valid `/reflect` result commits its Reflection entry, its branch tip
and its pending suggestions in one transaction, and reports the result-time summary.

**Files:** `internal/acpwire/endcalls.go`, `internal/acp/service/reflect.go`
(ML-01's file), `internal/acp/service/commands.go` (ML-01's file),
`internal/acp/service/reflect_test.go` (ML-01's file).

**Steps:**

1. `internal/acpwire/endcalls.go`: add `SuggestionSummary string` to
   `ReflectResult` per **Contracts**, beside ML-03's `PreferenceNotice`.
2. `internal/acp/service/reflect.go` (ML-01's file): replace the
   `s.state.AddReflection(...)` commit with
   `msg, outcomes, err := s.state.AddReflectionQueued(body, candidate, s.projectID, os.Getenv("MARSHAL_WORKSPACE"))`
   (import `os`); on error return the same refused result ML-01 returns (nothing
   committed); on success set
   `res.SuggestionSummary = db.SuggestionSummary(outcomes)` beside the `Text` the
   method already returns. Read the `session.ReflectionCandidate` ML-01 already
   builds from the validated lessons: no second model call, no second transaction
   and no change to the evidence snapshot, validation, deadline, stale check or
   cancellation path. `candidate.Lessons` carries the validated lessons verbatim,
   each with its `Turns`.
3. `internal/acp/service/reflect.go`: keep the rest of the method unchanged — the
   run slot claim, the `CodeNoDatabase` / `CodeNoRunner` refusals, the stale
   leaf/generation recheck, and `AddReflectionQueued`'s all-or-nothing commit
   replace only the earlier single-row commit.
4. `internal/acp/service/commands.go` (ML-01's file): in the `"reflect"` branch of
   `Session.Command` (ML-01's Task 7 step 5, which returns
   `acpwire.CommandResult{Text: res.Text}`), return
   `acpwire.CommandResult{Text: appendSummary(res.Text, res.SuggestionSummary)}`,
   where `appendSummary(text, summary string) string` returns `text` when summary is
   empty, else `text + "\n" + summary`. This is the one place a wire client sees
   the summary.
5. `internal/acp/service/reflect_test.go` (ML-01's file): add
   `TestReflectQueuesLessonsAndReportsTheSummary` (a valid reply with two lessons
   against a persisted state → one reflection message, two pending suggestions
   whose sources carry the reflection row id and the cited turns, `LeafID` at the
   message, and `SuggestionSummary` naming `queued 2 new`);
   `TestReflectReportsCoveredWithoutASuggestion` (an exact confirmed project
   memory already holds a lesson → one suggestion and
   `SuggestionSummary` naming `already covered 1`);
   `TestReflectQueuesNothingOnAnInvalidReply` (a reply citing a foreign turn →
   error, no message, no suggestion, `SuggestionSummary` empty);
   `TestReflectLeavesSuggestionsOutOfTheContextPack` (after a successful
   reflection, the project's `GetScopedMemories` holds no row whose content is the
   lesson, and `Service.Session.Memories` returns none for it);
   `TestReflectCommitsNoPartialStateOnSuggestionFailure` (a stub whose
   `ListSuggestions` is unused and whose `AddReflectionQueued` path fails through
   a closed database → error, nothing appended, no suggestion);
   `TestReflectSummaryIsTheOnlyResultTimeReport` (change a suggestion's state
   afterwards through the service methods → a second `Memories` read shows the new
   state while a re-read of the saved Reflection entry's `SuggestionSummary` is
   unchanged).

**Verify:** `scripts/test.sh quick ./internal/acp/service -run 'Reflect'` → every
listed test passes, including ML-01's existing tests; `scripts/test.sh quick
./internal/app/session` → the package still passes.

---

## Task 6: The `session/suggestion_*` wire methods

**Goal:** the five suggestion methods exist on the wire, are registered as
new-only handlers, and are mapped on the client seam and in the container-viewer
list.

**Files:** `internal/acpwire/suggestions.go` (new), `internal/acp/suggestions.go`
(new), `internal/acp/host.go`, `internal/acp/suggestions_test.go` (new),
`internal/acpclient/acpclient.go`, `internal/acpclient/rpc/suggestions.go` (new),
`internal/acpclient/methods.go`, `internal/acpclient/rpc/suggestions_test.go`
(new), `web/bridge/contract/viewers.go`.

**Steps:**

1. `internal/acpwire/suggestions.go` (new): declare every symbol under
   **Contracts → `internal/acpwire`** verbatim (the five method constants, the
   params and result types).
2. `internal/acp/suggestions.go` (new): declare `SuggestionManagerConfig`,
   `SuggestionManager` and `NewSuggestionManager` per **Contracts**, panicking on
   a nil `Lookup` as `NewMemoryManager` does (`internal/acp/memory.go:38`), and
   the five handlers: each decodes its wire params with
   `decodeParams(params, &p, acpwire.MethodSuggestionX)`, resolves
   `sess, ok := m.lookup(p.SessionID)` (unknown session →
   `invalidParamsError("acp: unknown session: %s", p.SessionID)`), and returns the
   session service's matching result, following `BrowserManager.Command`
   (`internal/acp/browsers.go:59-67`).
3. Same file: `registerSuggestions(srv *Server, m *SuggestionManager)` registers
   the five methods with
   `srv.Handle(acpwire.MethodSuggestionX, settingsFailureOf(m.X))` — new-only, so
   no `marshalOr` branch and no entry in `others`, as `registerBrowsers`
   (`internal/acp/browsers.go:532-565`) registers its new-only methods.
4. `internal/acp/host.go`: beside the `registerBrowsers(srv, browsers, ...)` call
   at `:1123-1138` construct
   `suggestions := NewSuggestionManager(SuggestionManagerConfig{Lookup: manager.Service})`
   and call `registerSuggestions(srv, suggestions)`.
5. `internal/acp/suggestions_test.go` (new): a session whose service carries a
   stub `SuggestionStore`, served the five methods. One test function per method —
   `TestSuggestionManagerListForwardsToTheSession`,
   `TestSuggestionManagerEditForwardsRevisionAndKind`,
   `TestSuggestionManagerApproveForwardsRevision`,
   `TestSuggestionManagerDismissForwardsRevision`,
   `TestSuggestionManagerUndoForwardsID` — each asserting the call reaches the
   stub with the decoded params and the result comes back;
   `TestSuggestionManagerUnknownSessionIsInvalidParams` (an unknown session id →
   invalid params naming the method, the stub not called);
   `TestSuggestionMethodsAreRegistered` (a `Server` after
   `registerSuggestions` answers all five method constants and a failure keeps a
   coded error's message, as `settingsFailureOf` does).
6. `internal/acpclient/acpclient.go`: add the five methods to `Session` per
   **Contracts**, beside `Memories` (line 688), each carrying the `// ACP:` line
   the method table reads.
7. `internal/acpclient/rpc/suggestions.go` (new): one method per operation
   following `Session.Command` (`internal/acpclient/rpc/browsers.go:59-67`), each
   sending its `acpwire.Suggestion*Params` with `SessionID: s.id` and decoding the
   result.
8. `internal/acpclient/methods.go`: add the five rows to `Methods` beside the
   memory rows, `Exists` omitted.
9. `internal/acpclient/rpc/suggestions_test.go` (new): `List` sends
   `acpwire.ControlParams{SessionID: "s1"}` on `session/suggestion_list` and
   decodes a result; `Approve` sends id and revision and decodes the entry;
   `Undo` sends only the id, following `rpc/ending_test.go:234-241`.
10. `web/bridge/contract/viewers.go`: add the five names to
    `ContainerViewerMethods` in sorted order after `"session/suggest"` (line 84).
    Then run `go test ./web/bridge/contract/dartgen -run
    TestDartContractIsCurrent -update` so the Dart mirror names the new methods.

**Verify:** `scripts/test.sh quick ./internal/acp ./internal/acpclient/... ./web/bridge/contract/...`
→ the method-table, handler, container-viewer and sorted-list tests pass;
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent` → passes
after the regeneration.

---

## Task 7: The TUI Suggestions mode

**Goal:** the docked memory browser shows pending suggestions separately from
resolved history, with edit/kind, approve, dismiss, undo and source navigation
through the session seam, and no new screen.

**Files:** `internal/app/tui/memory/messages.go`,
`internal/app/tui/memory/suggestions.go` (new),
`internal/app/tui/memory/suggestions_test.go` (new),
`internal/app/tui/memory/panel.go`, `internal/app/tui/model.go`,
`internal/app/tui/model_test.go`.

**Steps:**

1. `messages.go`: add `SuggestionActionMsg` per **Contracts**.
2. `suggestions.go` (new): declare `SuggestionSource`, `WithSuggestions` and
   `SuggestionLine` per **Contracts**. `SuggestionLine` builds the row through
   `chrome.Row` with `chrome.SelectionMarker`/`chrome.BlankMarker` as
   `panel.go:124-140` does: the lesson's first line (`memoryTitle`,
   `internal/app/tui/memory/entries.go:44`), the state and kind
   (`pending · fact`, `approved`, `dismissed`, `covered`, `undone`), and a muted
   third cell naming `source unavailable` when `!SourceAvailable`; a resolved row
   names no next action.
3. `panel.go`: add to `BrowserPanel` (the struct at line 26) a `mode` field
   (memory or suggestions), a `sugg SuggestionSource`, `suggPending`,
   `suggResolved []acpwire.SuggestionEntry`, `suggCursor int`, `suggErr error`,
   `suggArmed bool`, `suggEditing bool`, `suggKindIdx int`. Keep `NewPanel`'s
   signature and add `WithSuggestions`; a nil `sugg.List` makes the suggestions
   mode unavailable.
4. `panel.go` `Update`: on `tab` switch mode; entering the suggestions mode calls
   `p.sugg.List(context.Background())` and stores the result or the error in
   `suggErr`. In the suggestions mode: `up`/`down` move `suggCursor` over pending
   then resolved rows; `enter` on a pending row approves it (`Approve` with the
   entry's `ID` and `Revision`) unless `!SourceAvailable`, which the footer notes
   and blocks no dismissal; `e` starts editing the selected pending row by
   `p.filter.SetValue(entry.Lesson)` and focusing the filter, and `enter` while
   editing commits `Edit` with the filter's new text and the selected kind; `k`
   cycles the selected kind through `db.SuggestionKinds`; `ctrl+d` twice dismisses
   a pending row (`Dismiss` with the revision); `u` undoes an approved row
   (`Undo` with the id) only when the row's state is `approved`; `o` emits
   `SuggestionActionMsg{Action: "source", Text: lessonTitle}` so the parent can
   note how to reach the cited turns, which the detail line lists. Every call
   emits `SuggestionActionMsg{Action, Text, Err}` and, on success, reloads the
   list through `p.sugg.List`; a failure leaves the shown list unchanged and sets
   `suggErr`.
5. `panel.go` `View`: in the suggestions mode render `chrome.PanelWithHints` with
the title `Suggestions` and hints `⏎ approve · e edit · k kind · ctrl+d dismiss · u
undo · tab memory · esc close`, the pending group first under the heading
`Pending (N)`, then the resolved group under `Resolved (N)`, the unavailable
line when `suggErr` is non-nil, and the empty line `nothing to review` when both
groups are empty. The memory mode's rendering is unchanged.
6. `internal/app/tui/model.go`: `openMemory` (line 7392) passes the source
through `memory.NewPanel(...).WithSuggestions(memory.SuggestionSource{List: ..., Edit:
..., Approve: ..., Dismiss: ..., Undo: ...})` built from `sess.Suggestions(ctx)`,
`sess.EditSuggestion`, `sess.ApproveSuggestion`, `sess.DismissSuggestion` and
`sess.UndoSuggestion`; a `CodeNoDatabase` answer from `Memories` keeps today's
early return, and a session whose suggestion list answers `CodeNoDatabase` passes a
`List` that returns that error so the memory list still opens and the suggestions
mode shows unavailable.
7. `model.go`: add a `memory.SuggestionActionMsg` case beside the
   `memory.ShowMsg` and `memory.DeletedMsg` cases (lines 2143-2156): on
   `msg.Err != nil` note `"✗ " + msg.Action + " failed: " + msg.Err.Error()`, else
   note `"✓ " + msg.Action + "d suggestion: " + msg.Text` for approve/dismiss/undo
   and `"✓ edited suggestion: " + msg.Text` for edit; refresh the viewport. A
   `source` action notes the suggestion's filename and cited turns, which the panel
   renders.
8. `internal/app/tui/model.go`: in ML-01's `"reflect"` entry of
   `tuiCommandEffects` (`internal/app/tui/commands_dispatch.go:282`), note a
   non-empty `res.SuggestionSummary` after a successful run, so a TUI user sees the
   result-time summary without opening the memory browser (see **Assumptions 9**).
9. `suggestions_test.go` (new): `TestSuggestionLineShowsEveryState` (pending,
   approved, dismissed, covered and undone rows render their state and kind, and an
   unavailable source line appears only when `SourceAvailable` is false);
   `TestWithSuggestionsSwitchesModeOnTab` (a nil source renders the unavailable
   line and leaves the memory list working; a stub source renders pending and
   resolved groups separately);
   `TestSuggestionsModeApprovesDismissesAndUndoes` (each key calls its stub with
   the selected row's id and revision and emits the matching
   `SuggestionActionMsg`);
   `TestSuggestionsModeRefusesApprovalForAnUnavailableSource` (the approve stub is
   not called and the footer names the unavailable evidence; dismiss still calls
   its stub);
   `TestSuggestionsModeEditUsesTheFilterAndKeepsTheOriginal` (edit calls the stub
   with the filter's new text and does not change the entry's
   `OriginalLesson`);
   `TestSuggestionsModeFailureLeavesTheListShown` (a failing stub sets the footer
   error and keeps the rendered rows).
10. `internal/app/tui/model_test.go`: add
    `TestMemoryBrowserOpensTheSuggestionsMode` (a stub session whose `Suggestions`
    answers one pending and one resolved entry; open the browser and press `tab`,
    and the panel shows the pending group, following
    `TestMemoryBrowserOpensOnCtrlK` at line 2353-2377) and
    `TestMemoryBrowserClosesAfterAnApprovalReceipt` (an approval emits the receipt
    and notes it).

**Verify:** `scripts/test.sh quick ./internal/app/tui/...` → every listed test
passes, including the existing memory-panel and busy-command tests; `CGO_ENABLED=1
go test ./internal/app/tui -run 'TestTUIStaysOnTheClientSeam|MemoryBrowser'` →
passes, proving the TUI still reaches the agent only through `internal/acpclient`.

---

## Task 8: Studio's suggestion routes over the bridge

**Goal:** the project's suggestion ledger is reachable over stdlib-only bridge
routes that forward each call to its `session/suggestion_*` method, with the
contract types and the regenerated Dart mirror.

**Files:** `web/bridge/contract/suggestions.go` (new),
`web/bridge/library.go`, `web/bridge/audit_fragments.go`,
`web/bridge/library_test.go`.

**Steps:**

1. `web/bridge/contract/suggestions.go` (new): declare every symbol under
   **Contracts → `web/bridge/contract`** verbatim. Regenerate the Dart mirror
   with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. `web/bridge/library.go`: beside the memory routes at `:485-489` register, one
   literal each as that function is written:
   `GET /api/library/suggestions` → `s.suggestionList`,
   `PATCH /api/library/suggestions/{id}` → `s.suggestionEdit`,
   `POST /api/library/suggestions/{id}/approve` → `s.suggestionApprove`,
   `POST /api/library/suggestions/{id}/dismiss` → `s.suggestionDismiss`,
   `POST /api/library/suggestions/{id}/undo` → `s.suggestionUndo`.
   `suggestionList` resolves the project with `memoryProject(w, r)`, calls
   `s.fleet.libraryCall(r.Context(), "project", project, "session/suggestion_list", nil)`
   and `writeRaw(w, raw)`, as `memoryList` does. Each mutating handler resolves
   the project the same way, parses the id with a `suggestionID(w, r)` helper (a
   non-zero integer, as `memoryID` does at `:340`), builds the params the route
   names (`id`, `revision`, and `lesson`/`kind` for edit), calls
   `s.fleet.libraryCall(r.Context(), "project", project, "session/suggestion_*", params)`,
   and `writeRaw(w, raw)` — the agent's JSON is the contract's JSON. No audit
   event is added for the read; each write records one audit event
   (`AuditSuggestionApproved`, `AuditSuggestionDismissed`, `AuditSuggestionUndone`,
   `AuditSuggestionEdited`, declared in `web/bridge/audit.go` beside
   `AuditMemoryDeleted` at line 43).
3. `web/bridge/audit_fragments.go`: add one entry per new state-changing route
   beside the memory ones (lines 225-227):
   `"PATCH /api/library/suggestions/{id}": {Fragment: "edited a suggestion"}`,
   `"POST /api/library/suggestions/{id}/approve": {Fragment: "approved a suggestion"}`,
   `"POST /api/library/suggestions/{id}/dismiss": {Fragment: "dismissed a suggestion"}`,
   `"POST /api/library/suggestions/{id}/undo": {Fragment: "undid a suggestion"}`.
   The `GET` route needs no fragment.
4. `web/bridge/library_test.go`: add `TestSuggestionRoutesForwardToTheAgent`
   (each route calls its `session/suggestion_*` method with the params the body
   names — edit forwards `revision`, `lesson` and `kind`; approve and dismiss
   forward `revision`; undo forwards only the id — and the answer round-trips) and
   `TestSuggestionRoutesRefuseAnUnknownSessionOrLedger` (the agent's
   `CodeNoDatabase` answers 200 with the error for the list and a non-200 for a
   write, as the memory routes' coverage pins).
**Verify:** `scripts/test.sh quick ./web/bridge/...` → passes, including
`TestWebIsStdlibOnly`, the route-fragment coverage and the two new suggestion
route tests; `go test ./web/bridge/contract/dartgen -run
TestDartContractIsCurrent` → passes with no further regeneration.

---

## Task 9: Studio's Suggestions section

**Goal:** Studio's Library Memory tab shows pending suggestions separately from
resolved history, with edit/kind, approve, dismiss and undo through the bridge
client, built from the kit and tokens only, with no new screen.

**Files:** `app/lib/src/client/bridge_client.dart`,
`app/lib/src/client/contract.g.dart`,
`app/lib/src/model/suggestions_model.dart` (new),
`app/lib/src/ui/library/suggestions_section.dart` (new),
`app/lib/src/ui/library/memory_tab.dart`,
`app/test/support/screens.dart`,
`app/test/suggestions_test.dart` (new).

**Steps:**

1. `app/lib/src/client/bridge_client.dart`: add `suggestions`, `editSuggestion`,
   `approveSuggestion`, `dismissSuggestion` and `undoSuggestion` per **Contracts**,
   following `memory` at `:876-923` (`_objectOf` for the GET, `_post` for the
   writes; the PATCH edit posts the edit body to
   `/api/library/suggestions/$id` with `'PATCH'` method through `Request`).
2. `app/lib/src/model/suggestions_model.dart` (new): implement
   `SuggestionsModel` per **Contracts**: `load` reads the bridge and stores
   `pending`, `resolved` and `error`; each mutation sets `busy`, calls the bridge,
   reloads on success and keeps the previous lists on failure; `dispose` is
   inherited. Every state is exposed for the section's empty, loading and error
   cases.
3. `app/lib/src/ui/library/suggestions_section.dart` (new): implement
   `SuggestionsSection` from `ui/kit/kit.dart` and `ui/tokens.dart` only, following
   `docs/studio-flutter/design-system.md`: a `Label('Suggestions', count: N)` with
   the pending group then the resolved group, an `AskCard` per pending suggestion
   naming its state and kind and its lesson, a `ThreadRow`-style row per resolved
   one, `StateMessage` for loading, empty, error and stale, a tooltip on every
   unlabelled control, `AskCard`'s confirm for approve and dismiss, and each
   control disabled while `busy` or when `sourceAvailable` is false for approve.
   Editing opens a `Sheet` with a text field holding the current lesson and a kind
   selector over `fact`/`architecture`/`decision`; the original lesson, rationale
   and cited turns render read-only, with a `source unavailable` line when
   `sourceAvailable` is false.
4. `app/lib/src/ui/library/memory_tab.dart`: render `SuggestionsSection` beneath
   the existing memory list with its own heading and its own `SuggestionsModel`
   built from the tab's project, keeping the memory code paths unchanged. A project
   that changed rebuilds the model as `_chooseProject` does.
5. `app/test/support/screens.dart`: register `SuggestionsSection` in the screen
   registry beside the memory fixture at line 1004, with fixtures for pending,
   empty, approved, dismissed, covered, undone, unavailable source, loading, stale
   revision, error and unavailable ledger states.
6. `app/test/suggestions_test.dart` (new): the design-rule, tooltip, state,
   overflow, gallery and contrast tests the design system requires over the new
   section, through the existing test helpers, plus one test per pending, empty,
   approved, dismissed, covered, undone, unavailable-source and error state.

**Verify:** `cd app && flutter test test/suggestions_test.dart` → passes, and
`cd app && flutter test` → the whole app suite passes, including
`boundary_test.dart`, `design_rules_test.dart`, `tooltips_test.dart`,
`states_test.dart`, `overflow_test.dart`, `gallery_test.dart` and
`contrast_test.dart`.

---

## Task 10: Full verification

**Goal:** the whole repository builds and the affected suites pass, with every
spec acceptance case covered by a named test.

**Files:** none (verification only).

**Verify:**

1. `gofmt -l .` → prints nothing.
2. `CGO_ENABLED=1 go build ./cmd/marshal` → succeeds.
3. `go vet ./...` → clean.
4. `scripts/test.sh quick` → passes, including `./internal/db`,
   `./internal/app/session`, `./internal/reflection`, `./internal/acp/service`,
   `./internal/acp`, `./internal/acpclient/...`, `./internal/app/...`,
   `./web/bridge/...`.
5. `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent` →
   passes with no further regeneration.
6. `go test ./web/bridge -run TestWebIsStdlibOnly` and
   `CGO_ENABLED=1 go test ./internal/app/tui -run TestTUIStaysOnTheClientSeam` →
   both pass, proving the new bridge code is stdlib only and the TUI reaches
   suggestions only through `internal/acpclient`.
7. Every row of the spec's acceptance table has one named test: auto-queue and
   reconnect (Task 2's `TestSaveReflectionCommitWritesRowTipAndSuggestions`, Task
   5's `TestReflectQueuesLessonsAndReportsTheSummary`, Task 6's handler tests,
   Task 7's `TestMemoryBrowserOpensTheSuggestionsMode`, Task 8's
   `TestSuggestionRoutesForwardToTheAgent`); no premature activation (Task 5's
   `TestReflectLeavesSuggestionsOutOfTheContextPack`); edit and evidence (Task 1's
   `TestEditSuggestionKeepsOriginalLessonAndSources`, Task 4's
   `TestApproveSuggestionAcceptsAnArchivedCitation`, Task 7's
   `TestSuggestionsModeEditUsesTheFilterAndKeepsTheOriginal`); source deletion
   (Task 4's `TestApproveSuggestionRefusesWhenEveryCitationIsGone`, Task 7's
   `TestSuggestionsModeRefusesApprovalForAnUnavailableSource`); exact dedup (Task
   1's five `TestQueueSuggestion*` tests); apply and undo (Task 3's approve and
   undo tests); concurrency and atomicity (Task 2's rollback test, Task 3's
   `TestConcurrentApproveHasOneWinner` and
   `TestApproveAndUndoAreAtomicOnInjectedFailure`); client states (Task 7's
   suggestion-line tests, bridge routes in Task 8, and Task 9's fixtures and
   `app/test/suggestions_test.dart`).

**Integration notes:** a failure in `scripts/test.sh quick` is fixed in the task
that caused it, never waived. Tasks are sequential: Task 1 defines the ledger every
later task consumes, Task 2 the atomic commit, Task 3 the apply and undo, Task 4
the service seam, Task 5 the reflection commit path, Task 6 the wire methods,
Task 7 the TUI surface, Task 8 the Studio bridge routes and Task 9 the Studio
surface — ten tasks in all. ML-02's plan touches two files ML-03's plan also
touches — `app/lib/src/ui/library/memory_tab.dart` and
`internal/app/tui/memory/panel.go` — and adds a `SuggestionsSection` and a
Suggestions mode beside ML-03's Preferences code, so whichever lands second
rebases only its lines. If the `app` suite is run, `cd app && flutter test` is
expected to pass; the goldens are Linux-pinned, so regenerate them on Linux only
with `flutter test --update-goldens test/gallery_test.dart`.

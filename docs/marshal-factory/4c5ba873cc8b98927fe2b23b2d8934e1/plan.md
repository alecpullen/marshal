# ML-03 — Personal working preferences: implementation plan

Date: 2026-12-21
Status: ready for review; not executed.
Base: `a02912142` (head of this worktree; ML-01 and ML-05 plans committed).
Specification: [ml-03-personal-preferences-spec.md](../ml-03-personal-preferences-spec.md) (approved).
Prerequisites: [ML-01 plan](2026-12-21-ml-01-explicit-reflection-plan.md) — its **Contracts** are pinned inputs to this plan and are used as named, never restated; [ML-02 spec](../ml-02-proposal-review-spec.md).
Milestones: [milestones.md](../milestones.md).
Authoring workflow: `internal/skills/builtin/marshal-writing-plans.md`, `internal/skills/builtin/work-decomposition.md`.

**Goal:** a person's cross-project working preference lives in a separate host-local
SQLite ledger, is proposed by one explicit `/reflect` (or authored, or converted from an
ML-02 project suggestion, with no model call), is confirmed explicitly, and reaches the
model only as a distinct `Personal preferences` section snapshotted at the next turn
boundary — low priority, never a permission, never shared with a remote host.

**How this plan is written.** Contracts holds real Go declarations; prose steps name the
decision and the verified anchor (`file:line` at `a02912142`). Steps that name an ML-01
symbol (`session.ReflectionPreference`, `reflection.BuildRequest(model, ev, preferences bool)`,
`reflection.Validate(reply, ev, preferences bool)`, `reflection.Render`,
session `AddReflection`, `acpwire.ReflectResult`) build on the Contracts pinned in the
ML-01 plan and never restate them.

**Non-goals (from the spec):** fleet or remote-host preference sync; background,
scheduled or additional model inference; model routing or an automatic provider switch;
semantic or embedding preference deduplication; preference-driven permission, trust or
safety changes; skill learning; deleting the source session when a preference is
forgotten; a new TUI or Studio screen; Factory work.

## Decisions this plan pins

1. **A separate host-local ledger file.** `config.PreferenceLedgerPath(home)` is
   `DataDir(home)/preferences/ledger.db` (`internal/app/config/locations.go:36`). It is its
own SQLite file, outside every project directory and every project database. No migration
is appended to the project `migrations` list (`internal/db/migrations.go:339-353`, whose
version 7 is ML-01's `migrateMessageReflection`). The ledger keeps its own versioned
schema list inside `internal/preferences`.
2. **Host identity is generated server-side.** On first open `preferences.Open` writes a
   random 32-hex `host_id` into the ledger's `meta` table and returns it from
   `Store.HostID()`. No ACP params, HTTP body, project path or session field ever selects
   a host identity or a ledger path.
3. **Three concepts, one table, state-driven.** A `pending` proposal, an `active`
   preference and a `forgotten` tombstone are states of one `preferences` row
   (`State`); `dismissed` and `covered` are the other resolved states. A forgotten row has
   empty `text`, `original_text` and `rationale`, and its sources reduced to `SourceRef`s
   with no rationale and no citations.
4. **Exact dedup is the only dedup.** `Fingerprint` is hex sha256 over `Normalize`d text:
   lowercase, internal whitespace runs collapsed to one space, leading and trailing
   whitespace trimmed; punctuation is significant. Uniqueness is two `UNIQUE` indexes inside
   one transaction: active text (`WHERE state = 'active'`) and the idempotency tuple
   `(project_id, session_id, reflection_id, candidate_index)`. No similarity match exists
   anywhere.
5. **Idempotent proposal creation across the storage boundary.** The validated candidate
   stays on the Reflection message row (ML-01's `reflection_json`), so `Propose` is keyed by
   that tuple and is a no-op on a repeat. `Session.Preferences` reconciles before listing:
   for every stored Reflection row of the session whose candidate carries a preference and
   whose tuple the ledger has not committed, it calls `Propose` again. Reconciliation makes
   no model call; a failed `Propose` sets `Unavailable` and never claims the proposal
   exists.
6. **One prompt section, stable, low priority.** `contextpack.SectionPreferences` (title
   `Personal preferences`, priority `17`) is a **stable** section (`IsVolatile` stays false)
   built once per turn at the turn-setup site `internal/agent/runner.go:1772` beside
   `r.mergeMemories`, so a mid-turn change never rewrites the turn's cache-stable prefix.
   Only `active` rows are read — never a pending proposal, a dismissed/covered/forgotten
   row, the model's original wording or its rationale.
7. **A failed snapshot is never a stale one.** `MergePreferences` is replace-only: an empty
   or failed snapshot removes any previous preferences section. `r.mergePreferences` returns
   the load error, turn setup records it with `State.SetPreferenceSnapshotError`, and
   `Session.Preferences` reports it as `Unavailable`; a preference problem never fails the
   engineering turn.
8. **Direct user actions need no review.** `CreateManual`, `Forget` and an `Edit` of an
   active preference are immediate: no model call, no proposal step, no fabricated citation.
   An inferred proposal keeps its model wording, rationale and citations immutable; only
   `Edit`/`Approve` change the reviewed `Text`.
9. **Approval resolves, never overwrites.** `Approve` checks revision, state, source and
   dedup in one transaction: a stale revision is `ErrStale`, a wrong state is `ErrWrongState`,
   an inferred proposal whose every citation rechecks inaccessible is `ErrSourceGone`, and an
   identical active preference resolves the proposal as `covered` with the active row
   untouched.
10. **One new ACP group, one bridge route family.** Seven new session-scoped methods
    (`session/preferences_list`, `_create`, `_edit`, `_approve`, `_dismiss`, `_forget`,
    `_convert`) are new-only handlers registered through `settingsFailureOf`
    (`internal/acp/settings.go:988`) in a new `registerPreferences` beside `registerBrowsers`
    (`internal/acp/browsers.go:532`), wired in `registerHandlers`
    (`internal/acp/host.go:655`, beside the browser block at `:1123-1138`). Studio reaches
    them through `web/bridge` routes under `/api/library/preferences` beside the existing
    `/api/library/memory` routes (`web/bridge/library.go:485-489`), with contract types in
    `web/bridge/contract` (stdlib only) and the Dart mirror regenerated.
11. **The client surfaces are sections, not screens.** The TUI extends the docked memory
    browser (`internal/app/tui/memory/panel.go`, opened by `openMemory` at
    `internal/app/tui/model.go:7392`) with a Preferences mode reached with `tab`; Studio adds
    a `PreferencesSection` inside the existing Library `MemoryTab`
    (`app/lib/src/ui/library/memory_tab.dart`). Neither client decides scope, dedup or prompt
    content.
12. **Conversion is one seam, not a dependency on ML-02's stores.**
    `service.SuggestionLessonSource.ReviewedLesson` is the only thing ML-03 needs from ML-02;
    conversion never mutates the source suggestion.

## Assumptions

1. **ML-01 is executed before ML-03.** ML-01's plan is committed but not executed at
   `a02912142` (`internal/reflection`, `internal/db/session_reflection.go` and
   `ContentTypeReflection` do not exist yet). This plan adds two declarations to ML-01's
   files: `db.LoadReflectionRows` (Task 4) and the optional `PreferenceNotice` field on
   `acpwire.ReflectResult` (Task 4). Every other ML-01 symbol is used as the ML-01 plan
   pins it; if ML-01's execution changes those two, Task 4 adapts to ML-01's actual
   declarations and nothing else changes.
2. **ML-02 is planned separately.** Conversion needs a suggestion's current reviewed
   lesson; `SuggestionLessonSource` is that seam. `internal/app` wires it to ML-02's ledger
   when ML-02 lands and passes `nil` until then, so conversion answers "conversion is
   unavailable" while manual creation, inference and every other action work.
3. **ACP error codes.** A stale revision, a source-gone refusal and a wrong-state refusal
   return the existing `acpwire.CodeInvalidParams` with a message naming which one, and a
   missing ledger returns `acpwire.CodeNoDatabase`, as `session/memory_list` already does
   (`internal/acp/memory.go:101-103`). No new wire code is added.
4. **The preference snapshot is loaded per turn, not per request.** The only call site is
   the turn-setup block at `internal/agent/runner.go:1772`, which is also why the spec's
   "next normal prompt boundary" holds. The snapshot read uses `context.Background()` so a
   per-request cancellation cannot drop it.
5. **The ledger owns its schema.** `internal/preferences` creates its file and applies its
   own `ledgerMigrations` list; the project `migrations` list is untouched by this plan.
6. **Studio contract timestamps are RFC 3339 strings**, as `MemoryEntry`'s are
   (`web/bridge/contract/library.go:103`); the ACP wire keeps `time.Time` as
   `acpwire.MemoryEntry` does (`internal/acpwire/browsers.go:17`).
7. **The Studio section is a sibling inside the existing Memory tab.** `MemoryTab` already
   takes a `MemoryModel` and a project (`app/lib/src/ui/library/memory_tab.dart:17-36`);
   `PreferencesSection` is a separate widget with its own model in the same tab, so existing
   memory code paths are unchanged.
8. **Preference inference is switched off where the `/reflect` request is built.**
   `service.Session.Reflect` (ML-01's Task 5) passes `preferences` to
   `reflection.BuildRequest(route.Model, ev, preferences)` from `Deps.PreferenceInference`;
   that binding is Task 7 here. With it false the response is validated with `preferences`
   false, so a preference item in the reply rejects the whole response, as ML-01's
   `Validate` pins.

## Contracts

### `internal/preferences` (new package)

```go
// Package preferences is the host-local personal working-preference ledger: one SQLite
// file, separate from every project database, project memory and project suggestion. It
// holds a pending proposal, an active preference and a text-free forgotten tombstone.
package preferences

// State is one record's lifecycle state.
type State string

const (
	// StatePending is a reviewable proposal. Never in a prompt snapshot.
	StatePending State = "pending"
	// StateActive is a confirmed host-local preference: the only state the prompt
	// snapshot reads.
	StateActive State = "active"
	// StateDismissed is a resolved proposal the person refused.
	StateDismissed State = "dismissed"
	// StateCovered is a resolved proposal an exact active preference covers.
	StateCovered State = "covered"
	// StateForgotten is a text-free tombstone: it blocks an identical automatic
	// proposal and keeps no wording.
	StateForgotten State = "forgotten"
)

// Origin records how a record came to exist.
type Origin string

const (
	// OriginReflection is a candidate inferred by one explicit /reflect.
	OriginReflection Origin = "reflection"
	// OriginProjectSuggestion is a proposal converted from an ML-02 project
	// suggestion's reviewed lesson.
	OriginProjectSuggestion Origin = "project-suggestion"
	// OriginManual is a preference the person authored directly.
	OriginManual Origin = "manual"
)

// Citation is one cited source turn. Accessible is the agent side's recheck
// result, never persisted as part of a preference's wording.
type Citation struct {
	Generation string `json:"generation,omitempty"`
	Turn       string `json:"turn"`
	Accessible bool   `json:"accessible"`
}

// SourceRef is the minimal provenance a source keeps, and all a forgotten
// tombstone keeps.
type SourceRef struct {
	Origin       Origin `json:"origin"`
	ProjectID    int64  `json:"projectId,omitempty"`
	SessionID    string `json:"sessionId,omitempty"`
	Generation   string `json:"generation,omitempty"`
	ReflectionID string `json:"reflectionId,omitempty"` // Reflection message row id, base 10
	CandidateIdx int    `json:"candidateIndex,omitempty"`
	SuggestionID int64  `json:"suggestionId,omitempty"`
}

// Source is a record's immutable provenance. Rationale is untrusted display
// text: never edited, never rendered into a prompt.
type Source struct {
	SourceRef
	Rationale string     `json:"rationale,omitempty"`
	Citations []Citation `json:"citations,omitempty"`
}

// Record is one ledger row. A forgotten tombstone has StateForgotten, empty
// Text, OriginalText and Rationale, and Sources reduced to SourceRefs.
type Record struct {
	ID           string     `json:"id"`
	State        State      `json:"state"`
	Origin       Origin     `json:"origin"`
	Text         string     `json:"text"`
	OriginalText string     `json:"originalText,omitempty"`
	Rationale    string     `json:"rationale,omitempty"`
	Fingerprint  string     `json:"fingerprint"`
	Revision     int64      `json:"revision"`
	Sources      []Source   `json:"sources,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
	ResolvedAt   *time.Time `json:"resolvedAt,omitempty"`
}

// Errors: a failed mutation leaves the previous durable state unchanged.
var (
	ErrNotFound   = errors.New("preferences: no such preference")
	ErrStale      = errors.New("preferences: stale revision")
	ErrEmptyText  = errors.New("preferences: preference text is empty")
	ErrSourceGone = errors.New("preferences: every cited source turn is unavailable")
	ErrWrongState = errors.New("preferences: record state does not allow this")
)

// Normalize returns the exact-match form of text: lowercase, internal whitespace
// runs collapsed to one space, leading and trailing whitespace trimmed. Punctuation
// is significant.
func Normalize(text string) string

// Fingerprint is hex sha256 over Normalize(text) as UTF-8.
func Fingerprint(text string) string

// OpenInput opens the ledger at path.
type OpenInput struct {
	Path string
	// Now is the clock for created/updated stamps. Nil means time.Now.
	Now func() time.Time
}

// Store is the host-local preference ledger over one SQLite file. It is the
// single writer: every mutation runs in one transaction, and uniqueness of active
// text and of the idempotency tuple is enforced by the schema.
type Store struct { /* unexported fields */ }

// Open opens or creates the ledger, applies its own schema, and returns the store.
// The host identity is a random 32-hex value written into the ledger's meta table
// on first open; it is never taken from a caller.
func Open(in OpenInput) (*Store, error)

func (s *Store) Close() error

// HostID is the ledger's server-generated host identity.
func (s *Store) HostID() string

// ProposeInput is one validated candidate, or one converted suggestion.
type ProposeInput struct {
	// Text is the candidate's proposed wording.
	Text string
	// Source is the immutable provenance (origin, ids, rationale, citations).
	Source Source
}

// Propose commits a pending proposal, or merges into the exact record the
// normalized text already has. created reports a newly committed pending row. It
// is idempotent on (ProjectID, SessionID, ReflectionID, CandidateIdx): a repeat
// commits nothing and returns the existing record with created false. A pending
// duplicate gains the new source and citations without changing Text,
// OriginalText, Rationale or Revision; a resolved duplicate keeps its state; an
// exact active preference returns that record with StateActive and created false,
// which the caller reports as covered.
func (s *Store) Propose(ctx context.Context, in ProposeInput) (Record, bool, error)

// ProposalFor reports the record the idempotency tuple committed.
func (s *Store) ProposalFor(ctx context.Context, projectID int64, sessionID, reflectionID string, candidateIdx int) (Record, bool, error)

// Active returns the active preferences in creation order: the prompt snapshot
// and nothing else.
func (s *Store) Active(ctx context.Context) ([]Record, error)

// List returns every record: pending proposals, then active preferences, then
// resolved history (dismissed, covered, forgotten), each newest first.
func (s *Store) List(ctx context.Context) ([]Record, error)

// CreateManual saves a person's own preference as active at once: that action is
// the authorization and no citation is recorded. An exact active duplicate
// returns that record with StateActive and created false.
func (s *Store) CreateManual(ctx context.Context, text string) (Record, bool, error)

// Edit changes a pending proposal's or an active preference's Text when revision
// matches. It never changes OriginalText, Rationale or Sources.
func (s *Store) Edit(ctx context.Context, id string, revision int64, text string) (Record, error)

// ApproveInput is one approval. Text is the reviewed wording ("" keeps the
// stored Text). SourceAvailable is the agent side's recheck of the cited turns;
// false refuses an inferred proposal with ErrSourceGone.
type ApproveInput struct {
	ID              string
	Revision        int64
	Text            string
	SourceAvailable bool
}

// Approve resolves a pending proposal inside one transaction: a stale revision is
// ErrStale, a non-pending record is ErrWrongState, an inaccessible inferred
// source is ErrSourceGone. When an identical active preference exists the
// proposal resolves as StateCovered without touching that preference (covered
// true); otherwise the proposal becomes active with the reviewed Text (covered
// false).
func (s *Store) Approve(ctx context.Context, in ApproveInput) (Record, bool, error)

// Dismiss resolves a pending proposal as StateDismissed.
func (s *Store) Dismiss(ctx context.Context, id string, revision int64) (Record, error)

// Forget erases an active preference's Text, OriginalText, Rationale and its
// sources' rationale and citations in one transaction, leaving the text-free
// tombstone.
func (s *Store) Forget(ctx context.Context, id string, revision int64) (Record, error)

// Convert records a separate pending proposal from an ML-02 suggestion's reviewed
// lesson. It never mutates that suggestion.
func (s *Store) Convert(ctx context.Context, projectID, suggestionID int64, lesson string) (Record, bool, error)

// Ledger is what the session's preference operations need. *Store satisfies it;
// a stub satisfies it in tests.
type Ledger interface {
	HostID() string
	List(ctx context.Context) ([]Record, error)
	Active(ctx context.Context) ([]Record, error)
	Propose(ctx context.Context, in ProposeInput) (Record, bool, error)
	ProposalFor(ctx context.Context, projectID int64, sessionID, reflectionID string, candidateIdx int) (Record, bool, error)
	CreateManual(ctx context.Context, text string) (Record, bool, error)
	Edit(ctx context.Context, id string, revision int64, text string) (Record, error)
	Approve(ctx context.Context, in ApproveInput) (Record, bool, error)
	Dismiss(ctx context.Context, id string, revision int64) (Record, error)
	Forget(ctx context.Context, id string, revision int64) (Record, error)
	Convert(ctx context.Context, projectID, suggestionID int64, lesson string) (Record, bool, error)
}
```

### `internal/app/config` — host-local settings

```go
// internal/app/config/locations.go, beside DaemonDir (line 46)
//
// PreferenceLedgerPath is the host-local preference ledger file:
// DataDir(home)/preferences/ledger.db. It is outside every project directory.
func PreferenceLedgerPath(home string) string

// internal/app/config/types.go, in Config after Verification (line 61)
	// Learning holds the local learning toggles. User-global only, like
	// Verification: a project config never chooses what the agent learns, so
	// LoadLayers strips the section from a project file and reports it.
	Learning LearningConfig `toml:"learning"`

// LearningConfig holds the local learning toggles.
type LearningConfig struct {
	// PreferenceInference lets the explicit /reflect ask the configured model
	// for one possible personal preference. False keeps project lessons and
	// every manual preference path; it schedules nothing else.
	PreferenceInference bool `toml:"preference_inference"`
}
```

### `internal/contextpack` — the prompt section

```go
// internal/contextpack/contextpack.go, beside SectionMemory (line 33)
	SectionPreferences SectionKind = "preferences"

// internal/contextpack/builder.go, beside newMemorySection (line 295)

// PreferenceNote is one active personal preference for the prompt snapshot.
type PreferenceNote struct {
	// Text is the preference's reviewed wording and nothing else: never the
	// proposal's model wording, rationale or citations.
	Text string
}

// preferencePrecedence is the section's fixed first line: the precedence rule
// and that a preference changes no authority.
const preferencePrecedence = "These are low-priority personal defaults. System and developer policy, the current user request and applicable project instructions take precedence; a preference never grants or removes permissions, changes trust or overrides a safety rule. If two preferences conflict and it matters to this task, ask the user."

// newPreferencesSection builds the Personal preferences section: title
// "Personal preferences", Priority 17 (after Project Memories 15 and Session
// summaries 16, before Plan), one "- text" line per note after the fixed
// precedence line. Empty when there is no note.
func newPreferencesSection(prefs []PreferenceNote) (Section, bool)

// MergePreferences replaces any existing preferences section in pack
// (replace-only: an empty prefs slice removes it, so a stale snapshot is never
// injected) and rebuilds the pack within maxTokens. Mirrors MergeMemories
// (internal/contextpack/builder.go:322).
func MergePreferences(pack Pack, prefs []PreferenceNote, maxTokens int, now func() time.Time) Pack
```

### `internal/agent` — the per-turn snapshot

```go
// internal/agent/runner.go, beside MemoryProvider (line 280)

// PreferenceProvider supplies the local host's active personal preferences for
// one turn's prompt snapshot. It is called once per turn boundary.
type PreferenceProvider interface {
	Preferences(ctx context.Context) ([]contextpack.PreferenceNote, error)
}

// Runner gains the field beside MemoryProvider (line 280)
	PreferenceProvider PreferenceProvider

// internal/agent/route.go, beside mergeMemories (line 379)
//
// mergePreferences replaces the context pack's Personal preferences section with
// the host ledger's active preferences. A provider error, like a nil provider,
// replaces any previous section with none and is returned: a stale snapshot is
// never injected. It makes no model call.
func (r *Runner) mergePreferences(maxTokenOverride int) error

// internal/app/session/session.go, beside the other per-session state

// SetPreferenceSnapshotError records the last preference snapshot failure (nil
// when the last turn boundary loaded one), which the session's preference list
// reports as its unavailable status.
func (s *State) SetPreferenceSnapshotError(err error)

// PreferenceSnapshotError is the last preference snapshot failure, or nil.
func (s *State) PreferenceSnapshotError() error
```

### `internal/db` — reading stored Reflection rows back

```go
// internal/db/session_reflection.go (ML-01's file) gains

// ReflectionRow is one stored Reflection message's validated candidate, read back
// so a proposal the host ledger never committed reconciles from the durable entry.
type ReflectionRow struct {
	MessageID      int64
	SessionID      string
	CreatedAt      time.Time
	ReflectionJSON string
}

// LoadReflectionRows returns the session's Reflection messages, newest first.
func (db *DB) LoadReflectionRows(sessionID string) ([]ReflectionRow, error)
```

### `internal/acpwire` — the wire types

```go
// internal/acpwire/preferences.go (new)
const (
	MethodPreferencesList    = "session/preferences_list"
	MethodPreferencesCreate  = "session/preferences_create"
	MethodPreferencesEdit    = "session/preferences_edit"
	MethodPreferencesApprove = "session/preferences_approve"
	MethodPreferencesDismiss = "session/preferences_dismiss"
	MethodPreferencesForget  = "session/preferences_forget"
	MethodPreferencesConvert = "session/preferences_convert"
)

// PreferenceCitation is one cited source turn, with whether the agent side
// could recheck it just now.
type PreferenceCitation struct {
	Generation string `json:"generation,omitempty"`
	Turn       string `json:"turn"`
	Accessible bool   `json:"accessible"`
}

// PreferenceSource is one record's provenance. Rationale is untrusted display
// text; a forgotten tombstone carries no rationale and no citations.
type PreferenceSource struct {
	Origin       string               `json:"origin"`
	SessionID    string               `json:"sessionId,omitempty"`
	Generation   string               `json:"generation,omitempty"`
	ReflectionID string               `json:"reflectionId,omitempty"`
	SuggestionID int64                `json:"suggestionId,omitempty"`
	Rationale    string               `json:"rationale,omitempty"`
	Citations    []PreferenceCitation `json:"citations,omitempty"`
}

// PreferenceEntry is one ledger record on the wire. Text, OriginalText and
// Rationale are empty for a forgotten tombstone.
type PreferenceEntry struct {
	ID           string             `json:"id"`
	State        string             `json:"state"`
	Origin       string             `json:"origin"`
	Text         string             `json:"text"`
	OriginalText string             `json:"originalText,omitempty"`
	Rationale    string             `json:"rationale,omitempty"`
	Revision     int64              `json:"revision"`
	Sources      []PreferenceSource `json:"sources,omitempty"`
	CreatedAt    time.Time          `json:"createdAt"`
	UpdatedAt    time.Time          `json:"updatedAt"`
	ResolvedAt   *time.Time         `json:"resolvedAt,omitempty"`
}

// PreferencesResult is session/preferences_list's result. Unavailable names why
// the ledger or a reconciliation could not be read ("" when complete).
type PreferencesResult struct {
	Entries     []PreferenceEntry `json:"entries"`
	Unavailable string            `json:"unavailable,omitempty"`
}

// PreferenceMutationResult is every preference mutation's result.
type PreferenceMutationResult struct {
	Entry   PreferenceEntry `json:"entry"`
	Created bool            `json:"created"`
	// Covered reports an approval resolved as covered by an identical active
	// preference, which was left unchanged.
	Covered bool `json:"covered"`
}

type PreferencesCreateParams struct {
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
}

type PreferencesEditParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
	Revision  int64  `json:"revision"`
	Text      string `json:"text"`
}

type PreferencesApproveParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
	Revision  int64  `json:"revision"`
	Text      string `json:"text,omitempty"`
}

type PreferencesDecisionParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
	Revision  int64  `json:"revision"`
}

type PreferencesConvertParams struct {
	SessionID    string `json:"sessionId"`
	SuggestionID int64  `json:"suggestionId"`
}

// internal/acpwire/endcalls.go — ML-01's ReflectResult gains
//
// PreferenceNotice is the server's sentence when a validated preference
// candidate could not yet be committed to the host ledger. It never claims a
// proposal was saved.
type ReflectResult struct {
	Text             string `json:"text"`
	PreferenceNotice string `json:"preferenceNotice,omitempty"`
}
```

### `internal/acp/service` — the session's preference operations

```go
// internal/acp/service/service.go: Deps gains
	// Preferences is the host-local preference ledger. Nil means the session
	// has no ledger: every preference call refuses with CodeNoDatabase, while
	// /reflect and project lessons keep working.
	Preferences preferences.Ledger
	// SuggestionLessons resolves an ML-02 project suggestion's reviewed
	// lesson for conversion. Nil means conversion is unavailable.
	SuggestionLessons SuggestionLessonSource

// internal/acp/service/preferences.go (new)

// SuggestionLessonSource resolves an ML-02 project suggestion's current
// reviewed lesson text, scoped to the owning project.
type SuggestionLessonSource interface {
	ReviewedLesson(ctx context.Context, projectID, suggestionID int64) (string, error)
}

// Preferences lists the host ledger's records: pending proposals, active
// preferences, then resolved history. Before listing it reconciles stored
// Reflection candidates the ledger never committed, with no model call; a
// reconciliation or ledger failure returns the entries it could read with
// Unavailable set. A nil ledger refuses with CodeNoDatabase.
func (s *Session) Preferences(ctx context.Context) (acpwire.PreferencesResult, error)

func (s *Session) CreatePreference(ctx context.Context, text string) (acpwire.PreferenceMutationResult, error)
func (s *Session) EditPreference(ctx context.Context, id string, revision int64, text string) (acpwire.PreferenceMutationResult, error)
func (s *Session) ApprovePreference(ctx context.Context, id string, revision int64, text string) (acpwire.PreferenceMutationResult, error)
func (s *Session) DismissPreference(ctx context.Context, id string, revision int64) (acpwire.PreferenceMutationResult, error)
func (s *Session) ForgetPreference(ctx context.Context, id string, revision int64) (acpwire.PreferenceMutationResult, error)
func (s *Session) ConvertSuggestionToPreference(ctx context.Context, suggestionID int64) (acpwire.PreferenceMutationResult, error)
```

### `internal/acp` — the wire handlers

```go
// internal/acp/preferences.go (new)

// PreferenceManager dispatches the session/preferences_* methods onto the
// session's service, as BrowserManager does for the browser methods.
type PreferenceManagerConfig struct {
	Lookup func(sessionID string) (*service.Session, bool)
}

type PreferenceManager struct { /* unexported fields */ }

func NewPreferenceManager(cfg PreferenceManagerConfig) *PreferenceManager

func (m *PreferenceManager) List(ctx context.Context, params json.RawMessage) (any, error)
func (m *PreferenceManager) Create(ctx context.Context, params json.RawMessage) (any, error)
func (m *PreferenceManager) Edit(ctx context.Context, params json.RawMessage) (any, error)
func (m *PreferenceManager) Approve(ctx context.Context, params json.RawMessage) (any, error)
func (m *PreferenceManager) Dismiss(ctx context.Context, params json.RawMessage) (any, error)
func (m *PreferenceManager) Forget(ctx context.Context, params json.RawMessage) (any, error)
func (m *PreferenceManager) Convert(ctx context.Context, params json.RawMessage) (any, error)

// registerPreferences registers the seven new-only methods through
// settingsFailureOf (internal/acp/settings.go:988), as registerBrowsers
// (internal/acp/browsers.go:532) registers its new-only methods.
func registerPreferences(srv *Server, prefs *PreferenceManager)
```

### `internal/acpclient` — the client seam

```go
// internal/acpclient/acpclient.go: Session gains, beside Memories (line 688)
	// Preferences lists the host-local preference records.
	//
	// ACP: session/preferences_list (new).
	Preferences(ctx context.Context) (acpwire.PreferencesResult, error)

	// CreatePreference saves a person-authored preference, active at once.
	//
	// ACP: session/preferences_create (new).
	CreatePreference(ctx context.Context, text string) (acpwire.PreferenceMutationResult, error)

	// EditPreference changes a pending proposal's or an active preference's
	// wording at revision.
	//
	// ACP: session/preferences_edit (new).
	EditPreference(ctx context.Context, id string, revision int64, text string) (acpwire.PreferenceMutationResult, error)

	// ApprovePreference confirms a pending proposal with the reviewed wording.
	//
	// ACP: session/preferences_approve (new).
	ApprovePreference(ctx context.Context, id string, revision int64, text string) (acpwire.PreferenceMutationResult, error)

	// DismissPreference refuses a pending proposal.
	//
	// ACP: session/preferences_dismiss (new).
	DismissPreference(ctx context.Context, id string, revision int64) (acpwire.PreferenceMutationResult, error)

	// ForgetPreference erases an active preference's text and leaves a tombstone.
	//
	// ACP: session/preferences_forget (new).
	ForgetPreference(ctx context.Context, id string, revision int64) (acpwire.PreferenceMutationResult, error)

	// ConvertSuggestionToPreference creates a separate pending proposal from
	// an ML-02 suggestion's reviewed lesson.
	//
	// ACP: session/preferences_convert (new).
	ConvertSuggestionToPreference(ctx context.Context, suggestionID int64) (acpwire.PreferenceMutationResult, error)

// internal/acpclient/rpc/preferences.go (new): each method is
//   params := acpwire.PreferencesXParams{SessionID: s.id, ...}
//   if err := s.conn.Call(ctx, acpwire.MethodPreferencesX, params, &result); err != nil { ... }
//   return result, nil
// as Session.Command does (internal/acpclient/rpc/browsers.go:59-67).

// internal/acpclient/methods.go: Methods gains seven rows beside the memory rows,
// ACP "session/preferences_list" … "session/preferences_convert".
```

### `web/bridge/contract` — the stdlib-only Studio wire

```go
// web/bridge/contract/viewers.go: ContainerViewerMethods gains, in sorted order
	"session/preferences_approve",
	"session/preferences_convert",
	"session/preferences_create",
	"session/preferences_dismiss",
	"session/preferences_edit",
	"session/preferences_forget",
	"session/preferences_list",

// web/bridge/contract/library.go, beside MemoryEntry (line 103)

// PreferenceCitation is one cited source turn, with whether it was accessible
// at the read.
type PreferenceCitation struct {
	Generation string `json:"generation,omitempty"`
	Turn       string `json:"turn"`
	Accessible bool   `json:"accessible"`
}

// PreferenceSource is one record's provenance. Times are RFC 3339 strings.
type PreferenceSource struct {
	Origin       string               `json:"origin"`
	SessionID    string               `json:"sessionId,omitempty"`
	Generation   string               `json:"generation,omitempty"`
	ReflectionID string               `json:"reflectionId,omitempty"`
	SuggestionID int64                `json:"suggestionId,omitempty"`
	Rationale    string               `json:"rationale,omitempty"`
	Citations    []PreferenceCitation `json:"citations,omitempty"`
}

// PreferenceEntry is one ledger record: GET /api/library/preferences's entry.
type PreferenceEntry struct {
	ID           string             `json:"id"`
	State        string             `json:"state"`
	Origin       string             `json:"origin"`
	Text         string             `json:"text"`
	OriginalText string             `json:"originalText,omitempty"`
	Rationale    string             `json:"rationale,omitempty"`
	Revision     int64              `json:"revision"`
	Sources      []PreferenceSource `json:"sources,omitempty"`
	CreatedAt    string             `json:"createdAt"`
	UpdatedAt    string             `json:"updatedAt"`
	ResolvedAt   string             `json:"resolvedAt,omitempty"`
}

// PreferencesResult is GET /api/library/preferences's answer.
type PreferencesResult struct {
	Entries     []PreferenceEntry `json:"entries"`
	Unavailable string            `json:"unavailable,omitempty"`
}

// PreferenceMutationResult is every preference write's answer.
type PreferenceMutationResult struct {
	Entry   PreferenceEntry `json:"entry"`
	Created bool            `json:"created"`
	Covered bool            `json:"covered"`
}
```

### `internal/app` — wiring

```go
// internal/app/preference_provider.go (new)

// ledgerPreferenceProvider adapts the host preference ledger to
// agent.PreferenceProvider, as dbMemoryProvider does for memories
// (internal/app/app.go:423).
type ledgerPreferenceProvider struct { /* ledger preferences.Ledger */ }

func newLedgerPreferenceProvider(ledger preferences.Ledger) *ledgerPreferenceProvider

// Preferences returns the ledger's active preferences as prompt snapshot notes.
// Every error is returned unswallowed: the runner records it and injects no
// stale snapshot.
func (p *ledgerPreferenceProvider) Preferences(ctx context.Context) ([]contextpack.PreferenceNote, error)
```

## Task 1: The host-local preference ledger

**Goal:** one SQLite file holds pending proposals, active preferences and
text-free tombstones, with exact dedup, revision checks and idempotent proposal
creation enforced inside transactions and a server-generated host identity.

**Files:** `internal/preferences/preferences.go` (new),
`internal/preferences/store.go` (new), `internal/preferences/schema.go` (new),
`internal/preferences/preferences_test.go` (new),
`internal/preferences/store_test.go` (new).

**Steps:**

1. `preferences.go` (new): declare every symbol under **Contracts →
   `internal/preferences`** (types, constants, errors). Implement `Normalize`
   with `strings.ToLower` then `strings.Fields` joined by one space (which also
   trims and collapses runs), and `Fingerprint` with `sha256.Sum256` over the
   normalized UTF-8 bytes, hex encoded. No other normalization and no similarity
   function exists.
2. `schema.go` (new): `func openLedgerDB(path string) (*sql.DB, error)` opening
   `sql.Open("sqlite", path)` with `_ "modernc.org/sqlite"`, one connection and
   `PRAGMA busy_timeout`, following `internal/db/dbpool.go:42`; a local `execer`
   interface; and a versioned slice `var ledgerMigrations []func(execer) error`
   with one migration creating:
   - `CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`;
   - `CREATE TABLE IF NOT EXISTS preferences (id TEXT PRIMARY KEY, state TEXT NOT NULL, origin TEXT NOT NULL, text TEXT NOT NULL DEFAULT '', original_text TEXT NOT NULL DEFAULT '', rationale TEXT NOT NULL DEFAULT '', fingerprint TEXT NOT NULL, revision INTEGER NOT NULL, project_id INTEGER NOT NULL DEFAULT 0, session_id TEXT NOT NULL DEFAULT '', reflection_id TEXT NOT NULL DEFAULT '', candidate_index INTEGER NOT NULL DEFAULT 0, sources_json TEXT NOT NULL DEFAULT '[]', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, resolved_at TEXT NOT NULL DEFAULT '')`;
   - `CREATE UNIQUE INDEX IF NOT EXISTS preferences_active_fingerprint ON preferences(fingerprint) WHERE state = 'active'`;
   - `CREATE UNIQUE INDEX IF NOT EXISTS preferences_idempotency ON preferences(project_id, session_id, reflection_id, candidate_index) WHERE reflection_id <> ''`;
   and an applying loop reading `PRAGMA user_version`, running the remaining
   migrations in one `BEGIN IMMEDIATE` transaction and writing the new version.
3. `store.go` (new): `Open` opens the file, applies `ledgerMigrations`, reads
   `host_id` from `meta`; when absent it writes 16 `crypto/rand` bytes hex-encoded
   (32 characters) in the same transaction and returns it. `HostID` returns the
   cached value; `Close` closes the connection. Add
   `var _ Ledger = (*Store)(nil)`.
4. `store.go`: implement every mutation in one
   `tx, err := db.BeginTx(ctx, nil)` with `defer tx.Rollback()` and `tx.Commit()`.
   Inside the transaction: read the row, compare `revision` against the input
   (`ErrStale`), refuse a state the operation does not accept with
   `ErrWrongState` and an absent id with `ErrNotFound`; on every committed change
   set `revision = revision + 1` and `updated_at`; give a new row a fresh random
   16-byte hex id. Then per method:
   - `Propose`: look up the idempotency tuple first (skipped when
     `Source.ReflectionID == ""`), then the fingerprint: active → return that row
     with `created false`; pending → append `Source` when its
     `(origin, session, reflectionId, suggestionId)` is not already present, leave
     `text`, `original_text`, `rationale` and `revision` unchanged, commit, return
     `created false`; any resolved state → return the row unchanged, `created
     false`; otherwise insert a pending row with `text = original_text =
     in.Text`, `rationale = in.Source.Rationale`, `fingerprint =
     Fingerprint(in.Text)`, `revision = 1`, `created true`.
   - `Approve`: read the pending row first; when `!in.SourceAvailable && origin ==
     OriginReflection` return `ErrSourceGone`; when an active row holds the same
     fingerprint resolve the proposal to `StateCovered` (`resolved_at`,
     `revision + 1`) without touching that active row, returning `covered true`;
     otherwise set `state = 'active'`, `text` to the trimmed `in.Text` when non-empty
     else the stored text, `fingerprint = Fingerprint(text)`, `resolved_at`,
     `revision + 1`, returning `covered false`.
   - `Forget`: require `state = 'active'`; set `state = 'forgotten'`; clear `text`,
     `original_text`, `rationale`; rewrite `sources_json` to `SourceRef`s only (no
     `rationale`, no `citations`); clear `reflection_id` and `candidate_index` to
     `''`/`0` so a later identical proposal is not an idempotent no-op against a
     tombstone; keep `fingerprint`, timestamps and `resolved_at` so an identical
     automatic proposal is refused.
   - `Edit`: accept `pending` and `active` only; set the trimmed `text` and
     `fingerprint = Fingerprint(text)`; a different active row already holding that
     fingerprint returns `ErrStale`.
   - `CreateManual` and `Convert` follow `Propose`'s insert/merge rules with
     `OriginManual` (`Source` carrying only `Origin`, no citations) and
     `OriginProjectSuggestion` (`Source` carrying `ProjectID` and `SuggestionID`).
   - `Active` selects `WHERE state = 'active' ORDER BY created_at, id`; `List`
     orders pending, then active, then resolved, each `created_at DESC, id`.
5. `store_test.go` (new): one test per behavior —
   `TestOpenGeneratesAndKeepsHostID` (two opens of one file return the same
   32-hex id; two files differ), `TestProposeCreatesOnePendingProposal`,
   `TestProposeIsIdempotentOnTheTuple`, `TestProposeMergesPendingCitationsWithoutOverwritingEdits`,
   `TestProposeOnActiveIsCoveredNotOverwritten`,
   `TestProposeOnTombstoneStaysForgotten`,
   `TestPunctuationDistinctFingerprintsStaySeparate`,
   `TestApproveRefusesStaleRevision`, `TestApproveRefusesSourceGone`,
   `TestApproveResolvesCoveredWhenActiveAppearedAfterQueueing`,
   `TestApproveAndForgetAreAtomicOnInjectedFailure` (a trigger through `SQLDB()`
   failing the update leaves the row pending), `TestForgetErasesTextAndLeavesTombstone`,
   `TestConcurrentApproveHasOneWinner` (two goroutines, one active row),
   `TestCreateManualNeedsNoCitation` (sources hold only `origin`).
6. `preferences_test.go` (new): `TestNormalizeTrimsAndCollapsesWhitespace`,
   `TestNormalizeKeepsPunctuationDistinct`, `TestFingerprintIsHexSha256`.

**Verify:** `scripts/test.sh quick ./internal/preferences` → every listed test
passes.

## Task 2: The local preference-inference setting and ledger path

**Goal:** `[learning] preference_inference` is a user-global-only setting, true by
default, saved and merged like the other sections, ignored from a project file with
a diagnostic, and the ledger path is derived from the data dir.

**Files:** `internal/app/config/locations.go`, `internal/app/config/types.go`,
`internal/app/config/defaults.go`, `internal/app/config/file_types.go`,
`internal/app/config/merge.go`, `internal/app/config/save.go`,
`internal/app/config/load.go`, `internal/app/config/learning_test.go` (new),
`internal/app/config/locations_test.go`.

**Steps:**

1. `locations.go`: add `PreferenceLedgerPath(home string) string` per **Contracts**,
   beside `DaemonDir` (line 46).
2. `types.go`: add the `Learning LearningConfig` field to `Config` after
   `Verification` (line 61) and the `LearningConfig` type per **Contracts**.
3. `defaults.go`: in `Default()` (line 11) set
   `Learning: LearningConfig{PreferenceInference: true}` beside `Postmortem` (line 192).
4. `file_types.go`: add `type fileLearning struct { PreferenceInference *bool
   `toml:"preference_inference"` }` and `Learning *fileLearning `toml:"learning"``
   to the file config struct beside `Postmortem` (line 435).
5. `merge.go`: beside the `Postmortem` merge (line 375) apply
   `file.Learning.PreferenceInference` to `cfg.Learning.PreferenceInference` when
   both the table and the value are non-nil.
6. `save.go`: beside the `Postmortem` save (line 552) write `file.Learning` only
   when `cfg.Learning != def.Learning`; the key is therefore omitted while it
   holds the default, exactly as `Postmortem` is.
7. `load.go`: in the user-global-only strip that already removes `Verification`
   from a project layer (the block whose comment names it), drop `learning` too
   and report the same diagnostic shape naming `[learning]`. Find it by searching
   `LoadLayers` for `Verification`; do not add a second strip path.
8. `locations_test.go`: add `TestPreferenceLedgerPathIsUnderTheDataDir` (honours
   `MARSHAL_DATA_DIR` and `XDG_DATA_HOME`, like `TestDataDirIsUnderTheDataDir` at
   line 31).
9. `learning_test.go` (new): `TestPreferenceInferenceDefaultsTrue`,
   `TestLearningConfigRoundTrip` (write false, reload, false),
   `TestLearningIsStrippedFromAProjectConfig` (a project file's
   `preference_inference = false` leaves the merged value true and reports a
   diagnostic), `TestLearningSaveOmitsTheDefault` (a default config saves no
   `[learning]` table).

**Verify:** `scripts/test.sh quick ./internal/app/config` → the package passes,
including the new tests.

## Task 3: The Personal preferences prompt section per turn

**Goal:** one turn boundary snapshots the host ledger's active preferences into a
distinct, stable `Personal preferences` section; a load failure injects no stale
section and records an unavailable status; a mid-turn change never rewrites the
turn's prefix.

**Files:** `internal/contextpack/contextpack.go`,
`internal/contextpack/builder.go`,
`internal/contextpack/builder_preferences_test.go` (new),
`internal/agent/runner.go`, `internal/agent/route.go`,
`internal/agent/runner_preferences_test.go` (new),
`internal/app/session/session.go`,
`internal/app/session/preference_test.go` (new).

**Steps:**

1. `internal/contextpack/contextpack.go`: add `SectionPreferences` to the
   `SectionKind` const block beside `SectionMemory` (line 33). Leave `IsVolatile`
   (`internal/contextpack/render.go:42`) unchanged, so the section renders in the
   stable part of the pack.
2. `builder.go`: add `PreferenceNote`, `preferencePrecedence` and
   `newPreferencesSection` per **Contracts**, beside `newMemorySection` (line 295).
   The section is `Section{Kind: SectionPreferences, Title: "Personal
   preferences", Priority: 17, Content: preferencePrecedence + "\n" + one "- " +
   trimmed note per line}`; notes arrive in ledger order and are not re-sorted;
   blank notes are skipped.
3. `builder.go`: add `MergePreferences` per **Contracts**, mirroring
   `MergeMemories` (line 322): `replaceSection(pack.Sections,
   SectionPreferences, section, hasPrefs, SectionPlan, SectionSessionSummaries,
   SectionFileSnippet, SectionToolOutput)` then `buildPackFromSections`. An empty
   slice passes `hasPrefs` false, which removes any previous section.
4. `internal/agent/runner.go`: add `PreferenceProvider` and the
   `Runner.PreferenceProvider` field per **Contracts** beside `MemoryProvider`
   (line 280), and copy it where `r.MemoryProvider = other.MemoryProvider` is
   (line 991). Add `Runner.mergePreferences(maxTokenOverride int) error` in
   `internal/agent/route.go` beside `mergeMemories` (line 379): with a nil provider
   merge `nil` notes (clearing any previous section) and return nil; otherwise
   `notes, err := r.PreferenceProvider.Preferences(context.Background())`; on
   error merge `nil` notes inside the same `UpdateContextPack` call and return the
   error; on success merge `notes` with `contextpack.MergePreferences(pack, notes,
   maxTokens, r.Now)` where `maxTokens` resolves as `mergeMemories` does.
5. `internal/agent/runner.go:1772`: after
   `r.mergeMemories(route.ContextBudget.MaxRepoContextTokens)` call
   `r.mergePreferences(route.ContextBudget.MaxRepoContextTokens)` and record its
   result with `r.State.SetPreferenceSnapshotError(err)` (nil on success). This is
   the turn-setup block; nothing inside the turn reloads preferences.
6. `internal/app/session/session.go`: add `SetPreferenceSnapshotError` and
   `PreferenceSnapshotError` per **Contracts**, guarded by the state's existing
   mutex beside the other mutable fields.
7. `builder_preferences_test.go` (new): `TestMergePreferencesAddsASectionAfterMemories`
   (memories, summaries and preferences present → rendered stable order is memories,
   summaries, preferences, plan), `TestMergePreferencesWithNoNotesRemovesAStaleSection`,
   `TestPreferencesSectionCarriesThePrecedenceLine` (content starts with
   `preferencePrecedence`, no rationale text present),
   `TestSectionPreferencesIsStable` (`IsVolatile(SectionPreferences)` false and the
   section renders inside `RenderStable`, not `RenderVolatile`).
8. `runner_preferences_test.go` (new): a stub `PreferenceProvider` plus a scripted
   provider as `runner_chatonce_test.go` (ML-01's Task 4) uses. Tests:
   `TestTurnSetupSnapshotsPreferencesOnce` (two model calls in one turn → one
   `Preferences` call and a byte-identical pack message across both requests),
   `TestPreferenceChangeMidTurnWaitsForTheNextTurn` (the provider answers
   differently on the second turn → the second turn's pack carries it and the first
   did not), `TestPreferenceLoadFailureInjectsNoStaleSection` (turn 1 succeeds,
   turn 2's provider errors → no preferences section in the pack and
   `PreferenceSnapshotError()` non-nil), `TestPreferencesChangeNoAuthority` (an
   active preference naming a tool changes no permission decision: the same tool
   call is refused before and after).
9. `internal/app/session/preference_test.go` (new):
   `TestPreferenceSnapshotErrorRoundTrips` (set then clear).

**Verify:** `scripts/test.sh quick ./internal/contextpack ./internal/app/session` →
passes; `CGO_ENABLED=1 go test ./internal/agent -run 'Preferences'` → passes.

## Task 4: Stored Reflection rows and the ledger-failure notice

**Goal:** the session can read its stored Reflection candidates back so an
uncommitted proposal reconciles without another model call, and `/reflect` can
report a ledger failure without claiming a proposal was saved.

**Files:** `internal/db/session_reflection.go` (ML-01's file),
`internal/db/session_reflection_test.go` (ML-01's file),
`internal/acpwire/endcalls.go`, `internal/acp/service/reflect.go` (ML-01's file),
`internal/acp/service/reflect_test.go` (ML-01's file).

**Steps:**

1. `internal/db/session_reflection.go`: add `ReflectionRow` and
   `LoadReflectionRows` per **Contracts** — `SELECT id, session_id, created_at,
   reflection_json FROM messages WHERE session_id = ? AND content_type =
   'reflection' ORDER BY id DESC`, scanning `created_at` as the stored timestamp
   form the other message readers use.
2. `internal/db/session_reflection_test.go`: add
   `TestLoadReflectionRowsReturnsCandidatesNewestFirst` (two saved reflections,
   newest first, JSON intact, and a session with none returns an empty slice).
3. `internal/acpwire/endcalls.go`: add `PreferenceNotice` to `ReflectResult` per
   **Contracts**.
4. `internal/acp/service/reflect.go` (ML-01's file): add one step after
   `s.state.AddReflection(...)` commits and before returning: when the validated
   candidate carried a `ReflectionPreference` and `s.preferences` (Task 7 adds the
   field to `Session`, reading `Deps.Preferences`) is non-nil, call
   `s.preferences.Propose(ctx, preferences.ProposeInput{Text: pref.Preference,
   Source: preferences.Source{SourceRef: preferences.SourceRef{Origin:
   preferences.OriginReflection, ProjectID: s.projectID, SessionID:
   s.state.SessionID(), Generation: candidate.Generation, ReflectionID:
   strconv.FormatInt(msg.ID, 10), CandidateIdx: 0}, Rationale: pref.Rationale,
   Citations: citations from pref.Turns with Accessible true}})`; a returned error
   sets `PreferenceNotice` to a sentence naming the ledger failure and that the
   proposal is not yet available for review. The Reflection entry is already
   committed and stays; no model call happens again.
5. `internal/acp/service/reflect_test.go` (ML-01's file): add
   `TestReflectProposesAPreferenceBesideTheEntry` (a reply with one preference
   item calls the stub ledger once with the Reflection row id and the cited turns,
   and the returned `Text` is unchanged), and
   `TestReflectReportsALedgerFailureWithoutClaimingSuccess` (a stub ledger
   returning an error leaves exactly one Reflection entry, sets `PreferenceNotice`
   non-empty and the returned `Text` unchanged), and
   `TestReflectWithoutPreferencesLeavesTheLedgerUntouched` (a stub ledger that
   fails the test if called; a reply with a preference item when
   `BuildRequest` was called with `preferences` false is rejected by `Validate`, so
   no entry and no ledger call).

**Verify:** `scripts/test.sh quick ./internal/db -run 'Reflection'` → passes;
`scripts/test.sh quick ./internal/acp/service -run 'Reflect'` → passes.

## Task 5: The session's preference operations

**Goal:** the session lists the host ledger's records after reconciling stored
Reflection candidates, and creates, edits, approves, dismisses, forgets and converts
preferences server-side, scoped to the owning project and with no model call.

**Files:** `internal/acp/service/service.go`,
`internal/acp/service/preferences.go` (new),
`internal/acp/service/preferences_test.go` (new).

**Steps:**

1. `service.go`: add the `Preferences preferences.Ledger` and
   `SuggestionLessons SuggestionLessonSource` fields to `Deps` per **Contracts**,
   beside the other runtime calls; add the matching `preferences` and
   `suggestionLessons` fields on `Session` copied in `New` (where `s.projectID` and
   `s.refs` are set).
2. `preferences.go` (new): implement the seven methods per **Contracts**. Each
   starts with `if s.preferences == nil { return ..., &acpwire.Error{Code:
   acpwire.CodeNoDatabase, Message: "preferences need a host-local ledger"} }`.
   Every returned record is mapped to `acpwire.PreferenceEntry`, with a
   tombstone's `Text`, `OriginalText` and `Rationale` empty and its `Sources`
   carrying only the origin facts.
3. `preferences.go` `Preferences`: start from `s.preferences.List(ctx)`; on a
   ledger error return the error. Then reconcile: read
   `rows, err := s.state.DB().LoadReflectionRows(s.state.SessionID())`; on error
   return the entries read so far with `Unavailable` naming the reconciliation
   failure. For each row, decode ML-01's `session.ReflectionCandidate`; when it
   carries a `ReflectionPreference` and `s.preferences.ProposalFor(ctx,
   s.projectID, sessionID, strconv.FormatInt(row.MessageID, 10), 0)` reports not
   found, call `Propose` with exactly the input Task 4 step 4 builds from that row
   (citations marked `Accessible` by re-reading the row's cited turns from the
   session's state — an unreadable citation is `Accessible` false). A `Propose`
   error sets `Unavailable` and the loop continues; the list is re-read once after
   reconciliation so a committed proposal is present in the answer. No model call
   exists on this path.
4. `preferences.go` `ApprovePreference`: build `preferences.ApproveInput{ID: id,
   Revision: revision, Text: text, SourceAvailable: s.citationsAccessible(ctx,
   id)}`; `SourceAvailable` is true for a proposal whose `Origin` is not
   `reflection`, and for an inferred proposal when at least one cited turn still
   resolves in the session's stored branch or generation. Map `ErrStale`,
   `ErrSourceGone`, `ErrWrongState` and `ErrNotFound` to
   `acpwire.CodeInvalidParams` with a message naming which one, per
   **Assumptions 3**.
5. `preferences.go` `ConvertSuggestionToPreference`: refuse with
   `CodeInvalidParams` "conversion is unavailable" when `s.suggestionLessons ==
   nil`; otherwise call `ReviewedLesson(ctx, s.projectID, suggestionID)` and then
   `s.preferences.Convert(ctx, s.projectID, suggestionID, lesson)`. It never calls
   the suggestion store's mutating methods.
6. `preferences_test.go` (new): a stub `preferences.Ledger` that records its calls,
   a persisted `session.State` and a `service.New(service.Deps{...})` session. One
   test per behavior — `TestPreferencesListsPendingActiveAndResolved`,
   `TestPreferencesReconcilesAnUncommittedReflectionCandidate` (a stored Reflection
   row whose tuple the stub reports missing → one `Propose` with that row id and
   its cited turns, and the committed proposal is in the result),
   `TestPreferencesReportsAnUnavailableReconciliation` (the stub's `Propose` errors
   → `Unavailable` non-empty and the entries still returned),
   `TestPreferencesWithoutALedgerIsUnavailable` (`CodeNoDatabase`),
   `TestCreatePreferenceSavesActiveWithNoModelCall` (no stub method other than
   `CreateManual` is called and the request path makes no provider call),
   `TestEditPreferencePassesTheRevision`, `TestApprovePreferenceRefusesASourceGoneCandidate`
   (citations unresolvable → `CodeInvalidParams`, stub `Approve` not called),
   `TestApprovePreferenceReportsCovered` (the stub returns `covered true` and the
   result carries it), `TestDismissPreferenceAndForgetPreferencePassTheRevision`,
   `TestForgetPreferenceKeepsTheSession` (the session's messages are unchanged),
   `TestConvertSuggestionCreatesASeparateProposal` (the stub lesson source is read
   once and the stub `Convert` is called with that lesson and the suggestion id),
   `TestConvertSuggestionWithoutTheSourceIsUnavailable` (nil lesson source →
   `CodeInvalidParams` and no ledger call).

**Verify:** `scripts/test.sh quick ./internal/acp/service -run 'Preference'` →
passes; `scripts/test.sh quick ./internal/acp/service` → the package still passes.

## Task 6: The `session/preferences_*` wire methods

**Goal:** the seven methods exist on the wire, are registered as new-only handlers,
and are mapped on the client seam and in the container-viewer list.

**Files:** `internal/acpwire/preferences.go` (new), `internal/acp/preferences.go`
(new), `internal/acp/host.go`, `internal/acp/preferences_test.go` (new),
`internal/acpclient/acpclient.go`, `internal/acpclient/rpc/preferences.go` (new),
`internal/acpclient/methods.go`, `internal/acpclient/rpc/preferences_test.go` (new),
`web/bridge/contract/viewers.go`.

**Steps:**

1. `internal/acpwire/preferences.go` (new): declare every symbol under **Contracts →
   `internal/acpwire`** (method names and the params/result types) verbatim.
2. `internal/acp/preferences.go` (new): declare `PreferenceManagerConfig`,
   `PreferenceManager` and `NewPreferenceManager` per **Contracts**, and each of the
   seven handlers following `BrowserManager.MemoryList`
   (`internal/acp/browsers.go:264-275`): decode params with the method's wire
   type, resolve the session through `m.lookup(p.SessionID)` (unknown session =
   invalid params error naming the method), and return the session service's result.
3. `internal/acp/preferences.go`: `registerPreferences` registers the seven
   methods through `srv.Handle(acpwire.MethodPreferencesX,
   settingsFailureOf(prefs.X))` — new-only, so no `marshalOr` branch and no entry
   in `others`.
4. `internal/acp/host.go`: construct the manager and call
   `registerPreferences(srv, prefs)` beside the `registerBrowsers` call at
   `:1123-1138`. `PreferenceManagerConfig.Lookup` is the service lookup that
   block already uses.
5. `internal/acp/preferences_test.go` (new): a service with a stub ledger served
   over the server; one test per method asserting the call reaches the service and
   the result comes back, plus `TestPreferencesMethodTableCoversTheInterfaces`
   style coverage that the registration list holds all seven constants.
6. `internal/acpclient/acpclient.go`: add the seven methods to `Session` per
   **Contracts**, beside `Memories` (line 688), each carrying the `// ACP:` line the
   method table reads.
7. `internal/acpclient/rpc/preferences.go` (new): one method per operation
   following `Session.Command` (`internal/acpclient/rpc/browsers.go:59-67`).
8. `internal/acpclient/methods.go`: add the seven rows to `Methods` beside the
   memory rows.
9. `internal/acpclient/rpc/preferences_test.go` (new): `List` sends
   `PreferencesListParams{SessionID: "s1"}` on `session/preferences_list` and
   decodes the result; `Approve` sends the revision and id, following
   `rpc/ending_test.go:234-241`.
10. `web/bridge/contract/viewers.go`: add the seven names to
    `ContainerViewerMethods` in sorted order. Run
    `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`
    afterwards (Task 9 adds the bridge routes and the Dart client methods).

**Verify:** `scripts/test.sh quick ./internal/acp ./internal/acpclient/... ./web/bridge/contract/...`
→ the method-table, handler and container-viewer tests pass;
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent` → passes
after the regeneration.

## Task 7: Wiring the ledger into the runtime

**Goal:** a host-local ledger is opened once under the data dir, its active
preferences reach the turn snapshot, `Deps.Preferences` and
`Deps.PreferenceInference` are bound, and a host with no ledger still runs every
engineering turn and `/reflect`.

**Files:** `internal/app/preference_provider.go` (new),
`internal/app/preference_provider_test.go` (new), `internal/app/app.go`,
`internal/app/turns.go`, `internal/acp/service/service.go`,
`internal/acp/service/reflect.go` (ML-01's file).

**Steps:**

1. `internal/app/preference_provider.go` (new): declare
   `ledgerPreferenceProvider` and `newLedgerPreferenceProvider` per **Contracts**.
   `Preferences` calls `p.ledger.Active(ctx)`, returns an empty slice when the
   ledger has none, and maps each record's `Text` to a
   `contextpack.PreferenceNote`; any error is returned unchanged.
2. `internal/app/app.go`: open the ledger once beside the project database open
   (`db.Open` sites at `:1576` and `:2255` are the model: open, assign, never
   fatal). `ledger, err := preferences.Open(preferences.OpenInput{Path:
   config.PreferenceLedgerPath(home)})`; on error set the ledger to nil and log
   the failure with the other startup diagnostics, so no turn and no `/reflect`
   depends on it. Close it through the same shutdown path the project database
   closes on.
3. `internal/app/app.go`: set `runner.PreferenceProvider =
   newLedgerPreferenceProvider(ledger)` beside `runner.MemoryProvider =
   newDBMemoryProvider(database)` (`:1576`) and in the session-runtime path at
   `:2255`; a nil ledger assigns a nil provider, which clears any previous
   section (`mergePreferences`).
4. `internal/app/turns.go`: in `bindTurnDeps` (line 171) set
   `d.Preferences = rt.preferencesLedger` and
   `d.SuggestionLessons = rt.suggestionLessons`, and bind `Deps.PreferenceInference`
   from `rt.config.Load().Learning.PreferenceInference` on each request (so a
   settings change takes effect without a restart). `rt.suggestionLessons` is nil
   until ML-02 lands (Assumption 2).
5. `internal/acp/service/service.go`: add the `PreferenceInference func() bool`
   field to `Deps` (beside `Preferences`) and the matching field on `Session`;
   nil means true, the documented default.
6. `internal/acp/service/reflect.go` (ML-01's file): pass
   `preferences := s.preferenceInference == nil || s.preferenceInference()` to
   `reflection.BuildRequest(route.Model, ev, preferences)` and
   `reflection.Validate(reply, ev, preferences)`; with it false no preference
   item is accepted and the project lessons are unchanged (ML-01's Contracts).
7. `internal/app/preference_provider_test.go` (new):
   `TestLedgerProviderMapsActivePreferences` (a stub ledger returning two active
   rows yields two notes in order, with no rationale),
   `TestLedgerProviderReturnsTheLedgerError` (a stub ledger error is returned
   unchanged), `TestNoLedgerLeavesEveryTurnRunning` (a runtime whose ledger open
   failed builds a turn and runs it, with no preferences section and
   `PreferenceSnapshotError()` nil), `TestPreferenceInferenceSettingReachesReflect`
   (a false setting makes `/reflect` call the stub provider with `preferences`
   false; a true one with true).

**Verify:** `scripts/test.sh quick ./internal/app -run 'Preference'` → passes;
`scripts/test.sh quick ./internal/acp/service -run 'Reflect'` → passes.

## Task 8: The TUI Preferences section

**Goal:** the docked memory browser shows pending proposals, active preferences
and resolved history in a separate Preferences mode, with review, edit, approve,
dismiss and forget through the session seam, and no new screen.

**Files:** `internal/app/tui/memory/tab.go` (new),
`internal/app/tui/memory/tab_test.go` (new), `internal/app/tui/memory/panel.go`,
`internal/app/tui/memory/messages.go`, `internal/app/tui/model.go`,
`internal/app/tui/model_test.go`.

**Steps:**

1. `messages.go`: add `PreferenceTabMsg{}` (switch between the Memory and
   Preferences modes) and `PreferenceActionMsg{Action string, ID string, Revision
   int64, Text string, Err error}` beside `ShowMsg` and `DeletedMsg`.
2. `tab.go` (new): declare `PreferenceSource` (the functions the panel needs:
   `List func() (acpwire.PreferencesResult, error)`, `Create`, `Edit`, `Approve`,
   `Dismiss`, `Forget`, `Convert`) and helpers `Phase(m acpwire.PreferenceEntry)
   string` returning one of `pending`, `active`, `resolved`, and
   `EntryLine(e acpwire.PreferenceEntry, width int) string` built with
   `chrome.Row` as the memory rows are (`panel.go:124-140`). A pending entry
   renders its state, tentative label, editable wording, rationale and cited turns;
   a manual entry renders its wording, `author: you` and no evidence line; a
   tombstone renders `forgotten · no wording kept` and no rationale or citations.
3. `panel.go`: `BrowserPanel` gains a `mode` field (`memory` or `preferences`), a
   `prefs PreferenceSource`, and `NewPanel` keeps its signature by gaining one
   `prefs PreferenceSource` parameter (`nil` means no Preferences mode); `Update`
   switches mode on `tab` and, in Preferences mode, maps `enter` (approve a pending
   proposal, or edit an active one — the draft comes from the composer's value set
   with `m.input.SetValue`), `d` (dismiss a pending proposal), `ctrl+d` twice
   (forget an active preference) and `c` (convert an ML-02 suggestion, when the
   mode was opened with a suggestion id) onto the `PreferenceSource` calls. Every
   failure renders in the panel footer and leaves the shown list unchanged until the
   next refresh.
4. `panel.go` `View`: in Preferences mode render the three groups with their
   headings, the `unavailable` line when `List`'s result carries one, and the empty
   line naming the host-local scope; keep the memory mode's rendering unchanged.
5. `internal/app/tui/model.go`: `openMemory` (line 7392) passes a
   `PreferenceSource` built from `sess.Preferences(ctx)`, `CreatePreference`,
   `EditPreference`, `ApprovePreference`, `DismissPreference`,
   `ForgetPreference` and `ConvertSuggestionToPreference`; a `CodeNoDatabase`
   answer from `Preferences` passes a source whose `List` returns that error, so the
   preferences mode shows its unavailable state while the memory list still opens.
   Add the `PreferenceTabMsg` and `PreferenceActionMsg` cases beside the
   `memory.ShowMsg` / `memory.DeletedMsg` cases (lines 2143-2156) and note a
   failed action with `m.note`.
6. `tab_test.go` (new): `TestEntryLineShowsAllThreeStates` (pending, active,
   forgotten lines; a tombstone has no rationale or citations),
   `TestManualEntryNamesTheAuthorAndShowsNoEvidence`,
   `TestUnavailableIsShownInPreferencesMode`.
7. `internal/app/tui/model_test.go`: add
   `TestMemoryBrowserOpensThePreferencesMode` (a stub session whose
   `Preferences` answers one active entry; `tab` switches mode and the panel shows
   it, following `TestMemoryBrowserOpensOnCtrlK` at line 2353-2377) and
   `TestPreferencesModeWithoutALedgerShowsUnavailable` (a `CodeNoDatabase` answer
   renders the unavailable line, and the memory list still shows).

**Verify:** `scripts/test.sh quick ./internal/app/tui/...` → passes.

## Task 9: Studio's Preferences section and bridge routes

**Goal:** Studio's Library Memory tab shows a separate Preferences section with
the same state groups and controls, reached through stdlib-only bridge routes and
the regenerated Dart contract, with no new screen.

**Files:** `web/bridge/contract/library.go`, `web/bridge/library.go`,
`web/bridge/library_test.go`, `web/bridge/audit_fragments.go`,
`app/lib/src/client/bridge_client.dart`, `app/lib/src/client/contract.g.dart`,
`app/lib/src/model/preferences_model.dart` (new),
`app/lib/src/ui/library/preferences_section.dart` (new),
`app/lib/src/ui/library/memory_tab.dart`, `app/test/support/screens.dart`,
`app/test/preferences_test.dart` (new).

**Steps:**

1. `web/bridge/contract/library.go`: add `PreferenceCitation`,
   `PreferenceSource`, `PreferenceEntry`, `PreferencesResult` and
   `PreferenceMutationResult` per **Contracts**, beside `MemoryEntry` (line 103).
   Regenerate the Dart mirror with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. `web/bridge/library.go`: beside the memory routes (`:485-489`) add
   `GET /api/library/preferences`, `POST /api/library/preferences`,
   `PATCH /api/library/preferences/{id}`, `POST /api/library/preferences/{id}/approve`,
   `POST /api/library/preferences/{id}/dismiss`,
   `POST /api/library/preferences/{id}/forget` and
   `POST /api/library/preferences/convert`. Each resolves the project's session as
   `memoryList` does through the library's session resolution, forwards to the
   matching `session/preferences_*` method, maps `acpwire.Time` to RFC 3339
   strings, and returns the contract types. A missing ledger (`CodeNoDatabase`)
   answers 200 with `Unavailable` for the list and 409 with the message for a
   mutation.
3. `web/bridge/audit_fragments.go`: add a fragment per new mutating route beside
   the memory ones (lines 225-227).
4. `web/bridge/library_test.go`: add `TestPreferencesRoutesForwardToTheAgent` (each
   route calls its `session/preferences_*` method with the params the body names
   and the answer round-trips) and `TestPreferencesListReportsUnavailable`.
5. `app/lib/src/client/bridge_client.dart`: add `preferences(project)`, `createPreference`,
   `editPreference`, `approvePreference`, `dismissPreference`, `forgetPreference` and
   `convertSuggestionToPreference`, following `memories` (`:879-885`).
6. `app/lib/src/model/preferences_model.dart` (new): a `PreferencesModel` holding
   the loaded `PreferencesResult`, the busy flag, the last error and the unavailable
   message, with `load`, `create`, `edit`, `approve`, `dismiss`, `forget` and
   `convert` methods that reload after a committed mutation and keep the previous
   list on a failure.
7. `app/lib/src/ui/library/preferences_section.dart` (new): a `PreferencesSection`
   built only from `ui/kit/kit.dart` and `ui/tokens.dart` per
   `docs/studio-flutter/design-system.md` — three groups (pending proposals, active
   preferences, resolved history), an `AskCard`-style row per entry, the state label,
   editable wording for a pending proposal, rationale and cited turns, `author: you`
   and no evidence row for a manual preference, `forgotten · no wording kept` for a
   tombstone, `StateMessage` for empty/loading/error/unavailable, a tooltip on every
   unlabelled control, and approve/dismiss/edit/forget/convert controls each
   disabled while busy or stale.
8. `memory_tab.dart`: render `PreferencesSection` beneath the existing memory list
   with its own heading, keeping the memory code paths unchanged; pass its own
   `PreferencesModel` built from the tab's project.
9. `app/test/support/screens.dart`: register `PreferencesSection` with fixtures
   for empty, pending, active, dismissed, covered, forgotten, inaccessible source,
   loading, stale revision, unavailable ledger and error states.
10. `app/test/preferences_test.dart` (new): the design-rule, tooltip, state,
    overflow, gallery and contrast tests the design system requires cover the new
    section through the existing test helpers.

**Verify:** `scripts/test.sh quick ./web/bridge/...` → passes;
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent` → passes;
`cd app && flutter test test/preferences_test.dart` → passes.

## Task 10: Full verification

**Goal:** the whole repository builds and the affected suites pass, with every spec
acceptance case covered by a named test.

**Files:** none (verification only).

**Verify:**

1. `gofmt -l .` → prints nothing.
2. `CGO_ENABLED=1 go build ./cmd/marshal` → succeeds.
3. `go vet ./...` → clean.
4. `scripts/test.sh quick` → passes: `./internal/preferences`,
   `./internal/contextpack`, `./internal/agent`, `./internal/acp/service`,
   `./internal/acp`, `./internal/acpclient/...`, `./internal/app/...`,
   `./web/bridge/...`.
5. `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent` →
   passes with no further regeneration.
6. `go test ./web/bridge -run TestWebIsStdlibOnly` and
   `go test ./internal/app/tui -run TestTUIStaysOnTheClientSeam` → both pass,
   proving the new bridge code is stdlib only and the TUI reaches preferences only
   through `internal/acpclient`.
7. Every row of the spec's acceptance table has one named test: reflection
   contract (ML-01's `reflect_test.go` plus Task 4's
   `TestReflectProposesAPreferenceBesideTheEntry`), independent proposals
   (Task 4, plus Task 9's bridge forwarding), confirmation and scope (Task 5's
   `TestCreatePreferenceSavesActiveWithNoModelCall`, Task 7's
   `TestNoLedgerLeavesEveryTurnRunning`), no-LLM paths (Task 5's conversion and
   manual tests with a stub that fails on any provider call), dedup and evidence
   (Task 1's store tests), lifecycle and privacy (Task 1's tombstone tests, Task 2's
   `TestTurnSetupSnapshotsPreferencesOnce`), prompt precedence (Task 3's
   `TestPreferencesSectionCarriesThePrecedenceLine` and
   `TestPreferencesChangeNoAuthority`), persistence and concurrency (Task 1's atomic
   and concurrent tests, Task 5's reconciliation tests), client states (Task 8's TUI
   tests, Task 9's fixtures).

**Integration notes:** a failure in `scripts/test.sh quick` is fixed in the task that
caused it, never waived. Tasks are sequential: Task 1 defines the ledger every later
task consumes, Task 2 the setting and path, Task 3 the prompt section, Task 4 the
Reflection read-back Task 5 reconciles from, Task 6 the wire methods Tasks 8 and 9
call, Task 7 the runtime wiring. The Studio `PreferencesSection` reuses only the kit
and tokens; if the kit lacks a piece, extend the design system first (document, kit,
gallery and goldens together), never a one-off in the screen. If the `app` suite is
run, `cd app && flutter test` is expected to pass.

# ML-04 — Skill learning, classification and refinement: implementation plan

**Spec:** [ml-04-skill-drafts-spec.md](../ml-04-skill-drafts-spec.md) (approved; authoritative for scope, limits and acceptance)
**Milestone tracker:** [milestones.md](../milestones.md)
**Authored against:** `a02912142`
**Skill:** `marshal-writing-plans`, `work-decomposition`

## Goal

A person can ask Marshal to learn from the session they just finished. `/learn`
gathers a bounded, cited evidence set from the active session and a bounded
read-only look at the repository, then a tool-free drafting pass proposes up to
three independent project skills — new flat Markdown skills, or refinements of a
project skill file the session already holds — which the person reviews, edits,
applies or dismisses in the TUI and in Studio. Separately, every skill carries
an optional type that both surfaces display, filter on and let the person set (or
undo) on a Marshal-managed copy, without changing how Marshal discovers,
resolves, selects or loads a skill.

## Non-goals

- No background, scheduled or automatic run; no evidence from another session,
  project or agent (spec, *Non-goals*).
- No automatic apply, no global skill authoring, no built-in or shared skill
  editing (spec, *Scope and trust boundaries*).
- No resolver, precedence, autoload, prompt-selection, tool-policy or authority
  change from a skill's type (spec, *Type vocabulary and compatibility*).
- No bundle creation and no supporting assets: a draft is one Markdown file.
- No command or tool execution as part of `/learn` or of applying a recipe.
- `/postmortem` and `/reflect` are unchanged.

## Dependencies and sequencing

ML-04 reuses, and does not restate, the contracts of the ML-01 and ML-02 plans:

- **Session evidence** — `internal/reflection`'s `Snapshot`, `Evidence` and
  `TurnRef` (ML-01 plan, *Contracts → internal/reflection*). `/learn` calls
  `Snapshot` over the active branch of the active generation and keeps its
  result; it never re-implements turn eligibility, the eight-turn ceiling or the
  8 KiB evidence budget.
- **The tool-free provider call** — `func (r *Runner) Chat(ctx context.Context,
  messages []schema.ChatMessage) (schema.ChatMessage, error)`
  (`internal/agent/runner.go:3099`), already the tool-free call the runtime
  reaches as `Runtime.SuggestNextReply` (`internal/app/turns.go:96`). If ML-01
  lands `Runner.ChatOnce` with a token cap, Task 5's `LearnDraftOnce` swaps
  `Chat` for `ChatOnce` and nothing else changes.
- **Review semantics** — ML-02's conventions: every mutation is a server-side,
  session-scoped operation, a client sends back the revision it last read, and a
  stale revision is rejected without mutation.
- **The one run slot** — `Session.runTurn` (`internal/acp/service/turns.go:291`)
  is the one path a session's run takes, so `/learn` is refused while a turn,
  a reflection or another `/learn` run is in flight (`errTurnBusy`), is cancelled
  by `Stop`, and ends on session close.

Tasks 5, 6, 7 and 9 need ML-01's `internal/reflection` package to exist. If it
has not landed, Task 4 carries the one import it needs; no other task changes.

## Assumptions

1. **ML-01 is implemented before Tasks 5-9 compile.** `internal/reflection`
   exposes `Snapshot(messages []session.Message, generation string, outcomes
   map[int64][]Outcome) Evidence` and `Evidence.Turns[].Ref` is the stable turn
   reference. If ML-01's names differ, only `internal/acp/service/learn.go`
   (Task 6) and `internal/skilldraft/evidence.go` (Task 4) adapt.
2. **Bounded repository inspection reaches the repositories through one small
   interface, not through a tool registry dispatch.** The interface below is the
   contract ML-04 codes against; the adapter that supplies it over the session's
   existing file/search path is Task 7's first step, and that step confirms the
   exact adapter target before writing any other code in the task. Bounding — the
   three searches, five files and 16 KiB — lives in `skilldraft.Gather`, so the
   adapter itself stays a plain read-only path lookup and search.
3. **The drafting call carries no token cap** because `Runner.Chat` has none; the
   reply is bounded by `skilldraft.MaxResponseBytes` and the call by
   `skilldraft.Deadline`. If ML-01's `ChatOnce` exists, Task 5 sends
   `MaxTokens: &skilldraft.MaxOutputTokens` through it.
4. **Drafts are session-owned database rows.** A new run never replaces an
   existing pending draft; a draft's revision is the row's optimistic revision and
   a resolved draft is never reopened.
5. **The `/learn` command reaches wire clients the same way ML-01's `/reflect`
   was planned to**: a registry row with `TUIOnly: true` whose headless
   implementation the agent side supplies itself, reported as `headless` to a
   wire client. `internal/acp/mcpauth.go:24` (`headlessCommandNames`) and its
   `supportsHeadless` (`:45`) are that pattern in the repository today; if ML-01
   has added the service-side command set already, Task 8 adds `"learn"` to it,
   otherwise Task 8 adds the set once for both commands.
6. **Type undo is session-owned memory**, one record per (scope, source) for the
   most recent change, holding the prior normalized type and the value ML-04 set.
   It is not persisted across restart. The spec's requirements — preserve
   unrelated content edits, refuse when the type changed since — are carried by
   the record.
7. **`/learn` is refused while the session is busy** rather than queued, which
   is what the one run slot gives it.

## Contracts

Every declaration below is what the tasks code against. Anchors were verified in
the repository while authoring.

### `internal/skills` — the type vocabulary and its writer

```go
// internal/skills/skill.go

const (
	TypeWorkflow           = "workflow"
	TypeChecklist          = "checklist"
	TypeTemplate           = "template"
	TypeTroubleshooting    = "troubleshooting"
	TypeTechnicalReference = "technical-reference"
	TypeCommandToolRecipe  = "command-tool-recipe"
)

// NormalizeType maps a stored value to one of the six recognized types, or ""
// when the value is absent or unrecognized. An unknown value is never an
// error: the skill loads and displays as Uncategorized.
func NormalizeType(raw string) string

// TypeLabel is the display label of a normalized type: Workflow, Checklist,
// Template, Troubleshooting, Technical reference, Command or tool recipe, and
// Uncategorized for "".
func TypeLabel(typ string) string

// SetType sets (or, for typ "", removes) the frontmatter type of the skill
// file raw and returns the new bytes. Every other byte is preserved: the
// delimiter, field order, comments, blank lines, line endings and the body. A
// file with no frontmatter, a file with no closing delimiter and an
// unrecognized typ are errors, and return raw unchanged.
func SetType(raw, typ string) (string, error)

// Skill gains one field, filled by Parse from validateSkill:
	Type string

// frontmatter (internal/skills/skill.go:78) gains:
	Type string `toml:"type" yaml:"type"`
```

`Parse` and `validateSkill` (`internal/skills/skill.go:141`) fill `Skill.Type`
through `NormalizeType`; nothing else in `internal/skills` reads it.
`resolve.go`'s `sourceRank` (`:156`), `tool.go`'s `SkillLoader` and
`removal.go` are unchanged.

### `internal/db` — draft persistence

```go
// internal/db/skill_drafts.go (new)

// ErrStaleRevision reports that a draft's stored revision no longer matches the
// revision the caller last read.
var ErrStaleRevision = errors.New("db: stale revision")

// SkillDraftRow is one persisted /learn draft. Body is the marshalled draft
// and is stored and returned opaque.
type SkillDraftRow struct {
	ID       int64
	SessionID string
	Status   string
	Revision int64
	Body     string
}

// SaveSkillDraft inserts one draft for sessionID and returns it with Revision
// 1. A distinct row is created every time: a new /learn run never replaces an
// existing pending draft.
func (db *DB) SaveSkillDraft(sessionID, status, body string) (SkillDraftRow, error)

// UpdateSkillDraft replaces row id's status and body when its stored revision
// still equals revision and bumps the revision; otherwise it returns
// ErrStaleRevision and changes nothing.
func (db *DB) UpdateSkillDraft(id, revision int64, status, body string) (SkillDraftRow, error)

// ListSkillDrafts returns sessionID's drafts, oldest first.
func (db *DB) ListSkillDrafts(sessionID string) ([]SkillDraftRow, error)
```

`internal/db/migration_skill_drafts.go` (new) appends `migrateSkillDrafts` to
the versioned list (`internal/db/migrations.go:346-353`), creating
`skill_drafts` with `session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON
DELETE CASCADE` when the table is absent (the idempotent `PRAGMA table_info`
shape of `migrationToolAuditAddContent`, `internal/db/migration_toolaudit.go:40`).

### `internal/skilldraft` (new package) — evidence, request, validation, bounds

```go
package skilldraft

const (
	// MaxSearches, MaxFiles and MaxExcerptBytes are the fixed caps on one
	// /learn run's read-only repository inspection.
	MaxSearches     = 3
	MaxFiles        = 5
	MaxExcerptBytes = 16 * 1024
	// MaxDrafts is the fixed ceiling on independently validated drafts.
	MaxDrafts = 3
	// MaxResponseBytes caps the drafting reply whatever the adapter does with
	// MaxOutputTokens.
	MaxResponseBytes = 8192
	// MaxOutputTokens is requested from a provider that honours a cap.
	MaxOutputTokens = 1024
	// Deadline is the fixed model-inference deadline.
	Deadline = 60 * time.Second
)

// Match is one search hit: a project-relative path and a 1-based line.
type Match struct {
	Path string
	Line int
	Text string
}

// FileExcerpt is one captured source excerpt: a project-relative path, the
// inclusive 1-based line range captured and the text of those lines only.
type FileExcerpt struct {
	Path      string
	StartLine int
	EndLine   int
	Text      string
}

// SkillLearner is the bounded read-only repository view one /learn run uses.
// It returns what the project holds, never a transcript excerpt and never a
// tool result, and it writes nothing. The adapter that satisfies it is Task 7's
// first step.
type SkillLearner interface {
	// Search returns at most limit matches for pattern, in the workspace's
	// own order, under the same ignore rules and symlink policy the
	// file/search tools apply.
	Search(pattern string, limit int) ([]Match, error)
	// ReadFile returns the excerpt of path: lines startLine-endLine
	// (1-based, inclusive; 0 means the whole file within the caller's bound).
	ReadFile(path string, startLine, endLine int) (FileExcerpt, error)
}

// TurnCitation is one cited completed turn from ML-01's evidence: its stable
// reference and the turn's user text and final answer.
type TurnCitation struct {
	Ref    string
	User   string
	Answer string
}

// Target is one project skill Markdown file the active session held in its
// skill context (autoloaded or explicitly loaded) and which a refinement may
// name. Ref is the identifier the drafting model must use.
type Target struct {
	Ref    string
	Name   string
	Scope  string
	Source string
	Path   string
	Body   string
}

// FileCitation is one captured excerpt with the hash of the bytes it was
// captured from, so a later listing can tell when the source changed.
type FileCitation struct {
	Path      string
	StartLine int
	EndLine   int
	Text      string
	Hash      string
}

// Evidence is everything the drafting pass receives: the cited turns, the
// captured excerpts and the exact refinement targets. No other transcript text
// reaches the model, and the drafting pass cannot call tools.
type Evidence struct {
	Generation string
	FirstTurn  string
	LastTurn   string
	Clipped    bool
	Turns      []TurnCitation
	Files      []FileCitation
	Targets    []Target
}

// Instruction is the fixed drafting instruction: static, outside the evidence
// budget, it asks for one JSON object and nothing else. Its text is written
// once, in Task 4.
const Instruction = ""

// Seeds derives the repository searches for one run deterministically: the
// invocation topic when given, then path-shaped and identifier-shaped tokens
// from the cited turns, newest first, deduplicated, at most MaxSearches. It
// makes no model call.
func Seeds(topic string, turns []TurnCitation) []string

// Gather runs the bounded inspection: at most MaxSearches searches, at most
// MaxFiles distinct files and at most MaxExcerptBytes of selected excerpts. It
// stops at a cap and reports the exact counts, and a failed search or read
// names that step in Failed while keeping what earlier steps gathered.
type GatherResult struct {
	Files      []FileCitation
	Searches   int
	FilesRead  int
	Bytes      int
	Failed     string
}

func Gather(learner SkillLearner, seeds []string) GatherResult

// Request is one drafting pass's input. TypeHint is the optional invocation
// preference and is never a constraint on the model.
type Request struct {
	Evidence Evidence
	TypeHint string
	Manual   bool
}

// BuildRequest builds the one tool-free chat request: Instruction first, the
// serialized evidence second, Tools nil and ToolChoice empty.
func BuildRequest(model string, req Request) schema.ChatRequest

// Draft is one validated proposal. Kind is "new" or "refinement". A new draft
// carries Name, Description and Markdown; a refinement carries Target (a
// Target's Ref) and Diff against that target's Body.
type Draft struct {
	Kind        string
	Type        string
	Purpose     string
	Rationale   string
	Turns       []string
	Files       []FileCitation
	Name        string
	Description string
	Markdown    string
	Target      string
	Diff        string
}

// Rejection is one proposal the run refused and why. A rejected proposal
// never discards the run's other proposals.
type Rejection struct {
	Index  int
	Reason string
}

// Validate parses the drafting reply and validates every proposal
// independently: purpose, rationale, a recognized type through
// skills.NormalizeType, and at least one citation naming a supplied turn or a
// supplied file path; a new draft needs skills.ValidName(Name), a non-empty
// Description and frontmatter that skills.Parse accepts; a refinement needs a
// Target that is one of ev.Targets and a Diff that ApplyDiff applies to that
// target's Body. A reply over MaxResponseBytes, that is not one JSON object,
// or that holds more than MaxDrafts proposals is one error and yields no draft.
func Validate(reply string, ev Evidence) ([]Draft, []Rejection, error)

// ApplyDiff applies a unified diff to base and returns the new body, or an
// error when the diff does not apply cleanly.
func ApplyDiff(base, diff string) (string, error)
```

### `internal/app` — the tool-free drafting call

```go
// internal/app/turns.go, beside SuggestNextReply (line 96).

// LearnDraftOnce is the runtime's tool-free one-shot provider call for
// /learn's drafting pass, on the session's configured model. It sends req
// through the runner's Chat (internal/agent/runner.go:3099) with no tools and
// no working-state tail. A runtime with no runner returns the unavailable
// error the session reports, without a model call.
func (rt *Runtime) LearnDraftOnce(ctx context.Context, req schema.ChatRequest) (schema.ChatMessage, error)

// bindTurnDeps (line 171) gains:
	d.LearnDraft = rt.LearnDraftOnce
```

### `internal/acp/service` — the session's operations

```go
// internal/acp/service/service.go: Deps gains
	// LearnDraft is the runtime's tool-free one-shot provider call for
	// /learn's drafting pass. Nil means the session cannot draft: Learn
	// reports the manual path and makes no model call.
	LearnDraft func(ctx context.Context, req schema.ChatRequest) (schema.ChatMessage, error)
	// LearnLearner returns the bounded read-only repository view a /learn
	// run inspects. Nil means no repository evidence is gathered.
	LearnLearner func() skilldraft.SkillLearner

// Session (internal/acp/service/service.go:226) gains, guarded by skillsWriteMu
// and mu respectively: the learned evidence source above and the type-undo
// map.

// internal/acp/service/learn.go (new)

// Learn runs one explicit /learn on the session: it claims the session's one
// run slot through runTurn (a turn, a reflection or another /learn refuses
// with CodeBusy and nothing is queued), selects the session evidence with
// reflection.Snapshot, gathers at most MaxSearches searches, MaxFiles files
// and MaxExcerptBytes of excerpts through the session's SkillLearner, and —
// only when there is any evidence and a configured model — makes one
// tool-free drafting call. Each validated proposal is persisted as its own
// pending draft. It never writes skill content and never writes the global
// store.
//
// With no evidence it makes no model call and returns Manual true. With no
// LearnDraft it returns Manual true and the evidence it gathered, with no
// call. A cancelled or timed-out call persists no draft. A retrieval step
// that failed is named in RetrievalFailed and drafting proceeds from what
// remains.
func (s *Session) Learn(ctx context.Context, params acpwire.LearnParams) (acpwire.LearnResult, error)

// LearnManual creates one pending draft with no model call: from the named
// template, or as a refinement of one refinable project skill whose content
// starts as that skill's current body. It refuses an unknown template, a
// target that is not a refinable project skill of this session and an
// untrusted project.
func (s *Session) LearnManual(ctx context.Context, params acpwire.LearnManualParams) (acpwire.SkillDraft, error)

// LearnDrafts lists the session's drafts, pending and resolved, recomputing
// each citation now: a cited file whose current bytes differ from the capture
// marks the draft stale, and a cited turn whose source is gone marks it
// source-unavailable.
func (s *Session) LearnDrafts(ctx context.Context) ([]acpwire.SkillDraft, error)

// EditLearnDraft replaces a pending draft's content or type when its revision
// still matches; the original proposal, rationale and citations are immutable.
func (s *Session) EditLearnDraft(ctx context.Context, params acpwire.SkillDraftEditParams) (acpwire.SkillDraft, error)

// ApplyLearnDraft writes a pending draft's reviewed content into the trusted
// project's .marshal/skills/ store. It refuses an untrusted project, a stale
// revision, a content or destination that differs from what the session holds,
// a stale evidence snapshot without AckStale, a draft whose every cited turn is
// gone, an invalid skill name, a path outside the store, an ambiguous target
// and a target that changed since review — writing nothing. It writes one flat
// Markdown file (or replaces one refinement target), validates the bytes with
// skills.Parse and checks that skills.Resolve now selects them.
func (s *Session) ApplyLearnDraft(ctx context.Context, params acpwire.SkillDraftApplyParams) (acpwire.SkillDraft, error)

// DismissLearnDraft marks a pending draft dismissed. A resolved draft is
// never reopened.
func (s *Session) DismissLearnDraft(ctx context.Context, params acpwire.SkillDraftResolveParams) (acpwire.SkillDraft, error)

// RevertLearnDraft removes the file an applied new-skill draft created, or
// restores the bytes its refinement replaced, only while the target still
// matches what ML-04 wrote.
func (s *Session) RevertLearnDraft(ctx context.Context, params acpwire.SkillDraftResolveParams) (acpwire.SkillDraft, error)

// internal/acp/service/skill_type.go (new)

// SetSkillType writes a Marshal-managed copy's optional type into its skill
// file. It refuses a built-in or shared copy and a project copy of an
// untrusted project, records the prior type for undo and returns the result.
func (s *Session) SetSkillType(ctx context.Context, params acpwire.SkillTypeParams) (acpwire.SkillTypeResult, error)

// UndoSkillType restores the type ML-04 replaced, only while the file's
// stored type still equals the value ML-04 set; an unrelated content edit is
// preserved and the type is still restored. Otherwise it refuses.
func (s *Session) UndoSkillType(ctx context.Context, params acpwire.SkillTypeParams) (acpwire.SkillTypeResult, error)
```

`s.Skills` (`internal/acp/service/skills.go:101`) fills the two new
`acpwire.SkillEntry` fields from the parsed skill through `skills.TypeLabel`.
A refinable target is an active skill of this session whose resolved winner has
`Source == skills.SourceProject`: iterate `s.state.ActiveSkills()`
(`internal/app/session/session.go:4521`), resolve with
`skills.Resolve(s.stores(), prefer)` (`internal/skills/resolve.go:88`) and take
the winner's `SourceName` under `s.projectSkillsDir()`.

### `internal/acpwire` — wire types and methods

```go
// internal/acpwire/browsers.go: SkillEntry (line 34) gains
	Type      string `json:"type,omitempty"`
	TypeLabel string `json:"typeLabel,omitempty"`

// internal/acpwire/skill_drafts.go (new)

const (
	MethodLearn             = "session/learn"
	MethodLearnManual       = "session/learn_manual"
	MethodLearnDrafts       = "session/learn_drafts"
	MethodLearnDraftEdit    = "session/learn_draft_edit"
	MethodLearnDraftApply   = "session/learn_draft_apply"
	MethodLearnDraftDismiss = "session/learn_draft_dismiss"
	MethodLearnDraftRevert  = "session/learn_draft_revert"
	MethodSkillsSetType     = "session/skills_set_type"
	MethodSkillsUndoType    = "session/skills_undo_type"
)

// RunLearn marks one /learn run in the session's one run slot (P4 D4).
const RunLearn RunKind = "learn"

type LearnParams struct {
	SessionID string `json:"sessionId"`
	Topic     string `json:"topic,omitempty"`
	TypeHint  string `json:"typeHint,omitempty"`
}

type LearnResult struct {
	Drafts          []SkillDraft `json:"drafts,omitempty"`
	Manual          bool       `json:"manual,omitempty"`
	Searches        int        `json:"searches,omitempty"`
	Files           int        `json:"files,omitempty"`
	Bytes           int        `json:"bytes,omitempty"`
	RetrievalFailed string     `json:"retrievalFailed,omitempty"`
}

type LearnManualParams struct {
	SessionID string `json:"sessionId"`
	Template  string `json:"template,omitempty"`
	Target    string `json:"target,omitempty"`
}

// SkillDraftCitation names one piece of evidence: a session turn by its
// reference, or a captured file excerpt by path and 1-based line range.
// Available is false when a cited turn's source cannot be read; Stale is true
// when the cited file's bytes changed since capture.
type SkillDraftCitation struct {
	Ref       string `json:"ref,omitempty"`
	Path      string `json:"path,omitempty"`
	StartLine int    `json:"startLine,omitempty"`
	EndLine   int    `json:"endLine,omitempty"`
	Text      string `json:"text,omitempty"`
	Available bool   `json:"available,omitempty"`
	Stale     bool   `json:"stale,omitempty"`
}

// SkillDraft is one draft as a client shows and acts on it. Status is
// pending, applied, dismissed or reverted. Original is the proposal as
// generated (provenance); Content is the current final content or diff.
type SkillDraft struct {
	ID                int64                `json:"id"`
	Revision          int64                `json:"revision"`
	Status            string               `json:"status"`
	Kind              string               `json:"kind"`
	Type              string               `json:"type,omitempty"`
	TypeLabel         string               `json:"typeLabel,omitempty"`
	Purpose           string               `json:"purpose,omitempty"`
	Rationale         string               `json:"rationale,omitempty"`
	Turns             []SkillDraftCitation `json:"turns,omitempty"`
	Files             []SkillDraftCitation `json:"files,omitempty"`
	Original          string               `json:"original,omitempty"`
	Content           string               `json:"content,omitempty"`
	TargetScope       string               `json:"targetScope,omitempty"`
	TargetSource      string               `json:"targetSource,omitempty"`
	TargetPath        string               `json:"targetPath,omitempty"`
	Shadowing         string               `json:"shadowing,omitempty"`
	Stale             bool                 `json:"stale,omitempty"`
	StaleReason       string               `json:"staleReason,omitempty"`
	SourceUnavailable bool                 `json:"sourceUnavailable,omitempty"`
	Error             string               `json:"error,omitempty"`
	CanRevert         bool                 `json:"canRevert,omitempty"`
}

type SkillDraftEditParams struct {
	SessionID string `json:"sessionId"`
	ID        int64  `json:"id"`
	Revision  int64  `json:"revision"`
	Content   string `json:"content,omitempty"`
	Type      string `json:"type,omitempty"`
}

// SkillDraftApplyParams carries the content and destination the client
// displayed, so a session refuses a review of something else.
type SkillDraftApplyParams struct {
	SessionID  string `json:"sessionId"`
	ID         int64  `json:"id"`
	Revision   int64  `json:"revision"`
	Content    string `json:"content"`
	TargetPath string `json:"targetPath,omitempty"`
	AckStale   bool   `json:"ackStale,omitempty"`
}

type SkillDraftResolveParams struct {
	SessionID string `json:"sessionId"`
	ID        int64  `json:"id"`
}

type SkillTypeParams struct {
	SessionID string `json:"sessionId"`
	Scope     string `json:"scope"`
	Source    string `json:"source"`
	Type      string `json:"type"`
}

type SkillTypeResult struct {
	Scope     string `json:"scope"`
	Source    string `json:"source"`
	Type      string `json:"type"`
	TypeLabel string `json:"typeLabel"`
	CanUndo   bool   `json:"canUndo,omitempty"`
}
```

### `internal/acp`, `internal/acpclient`, `web/bridge/contract`

```go
// internal/acp/browsers.go: BrowserManager gains one handler per method
// above, each decoding its params with decodeParams(params, &p, method) and
// calling the session's method through m.service(p.SessionID). They are
// registered in registerBrowsers (line 532) with the direct
// srv.Handle(method, settingsFailureOf(browsers.X)) form, which is the form
// for a method a wire client alone reaches (as MethodSkillsInstall is).

// internal/acpclient/acpclient.go: Session gains one method per wire method,
// each with its `// ACP: session/... (new)` line; internal/acpclient/rpc/
// skill_drafts.go (new) implements them with s.conn.Call; and
// internal/acpclient/methods.go gains one row per method.

// web/bridge/contract/viewers.go: ContainerViewerMethods gains, in the
// list's sorted order, the eight browser methods:
	"session/learn",
	"session/learn_draft_apply",
	"session/learn_draft_dismiss",
	"session/learn_draft_edit",
	"session/learn_draft_revert",
	"session/learn_drafts",
	"session/learn_manual",
	"session/skills_set_type",
	"session/skills_undo_type",
```

### `web/bridge` and the Studio contract

```go
// web/bridge/contract/library.go: SkillEntry (line 5) gains
	Source    string `json:"source,omitempty"`
	Type      string `json:"type,omitempty"`
	TypeLabel string `json:"typeLabel,omitempty"`

// New contract types, beside SkillEntry in web/bridge/contract/library.go:
// SkillDraftCitation, SkillDraft, SkillDraftEditBody, SkillDraftApplyBody,
// SkillDraftResolveBody, SkillTypeBody, SkillTypeView, SkillDraftList.
// They mirror the acpwire shapes field for field; no internal Go type crosses.

// web/bridge/library.go routes, beside the skill routes (lines 475-479):
	GET  /api/library/skills/drafts          -> session/learn_drafts
	POST /api/library/skills/drafts/manual   -> session/learn_manual
	POST /api/library/skills/drafts/edit     -> session/learn_draft_edit
	POST /api/library/skills/drafts/apply    -> session/learn_draft_apply
	POST /api/library/skills/drafts/dismiss  -> session/learn_draft_dismiss
	POST /api/library/skills/drafts/revert   -> session/learn_draft_revert
	POST /api/library/skills/type            -> session/skills_set_type
	POST /api/library/skills/type/undo        -> session/skills_undo_type
```

### Decisions pinned (do not revisit)

1. The six stored values are `workflow`, `checklist`, `template`,
   `troubleshooting`, `technical-reference`, `command-tool-recipe`; their
   labels are Workflow, Checklist, Template, Troubleshooting, Technical
   reference, Command or tool recipe. A missing or unknown value loads and
   displays as **Uncategorized**, with no backfill of existing skills.
2. Type is metadata only: nothing in resolution, selection, autoload, prompt
   injection, tool policy or authority reads it.
3. Type editing is offered for Marshal-managed project and global copies only;
   built-in and shared copies are read-only and say so; a project edit needs a
   trusted project; a change is an immediate save with no model call; undo
   restores only the prior type while the stored type still equals what ML-04
   set, preserving unrelated content edits.
4. `/learn` evidence is ML-01's session evidence plus at most 3 searches,
   5 source files and 16 KiB of selected excerpts; retrieval precedes
   drafting; the drafting pass is tool-free and receives only that evidence.
5. Up to 3 drafts per run, validated independently, each with its own
   lifecycle; a draft is a new flat Markdown project skill or a diff against
   one refinable project skill file the session holds; never a bundle or asset.
6. The manual path makes no model call and never writes global content; it
   reuses the same draft lifecycle.
7. Apply needs a trusted project and confirmed displayed content and
   destination, writes only under the trusted project's `.marshal/skills/`,
   refuses invalid names, path escapes, ambiguous targets, read-only copies,
   changed targets and unacknowledged stale evidence, validates with
   `skills.Parse` and checks `skills.Resolve`; revert only while the target
   still matches what ML-04 wrote.
8. Drafts are session-owned rows, never replace an existing pending draft, are
   shown after reconnect without re-running retrieval or drafting, and are not
   active skills or prompt context.
9. Failure behaviour follows the spec's table: no evidence → no model call and
   the manual path; no reusable knowledge → no draft; caps reached → stop and
   show the evidence gathered; invalid output or citation → that draft alone
   is rejected; cancellation or timeout → no partial draft and no retry; busy →
   decline without queueing; retrieval failure → name the step and draft from
   what remains; write, validation, resolver or undo failure → a clear error,
   the recoverable content kept, nothing unrelated touched; client disconnect
   → the work is not cancelled.
10. The TUI renders only and reaches the agent side through
    `internal/acpclient`; Studio reaches it through `web/bridge/contract`
    (standard library only) and its Dart client; no internal Go type crosses
    into `web/`.

## Task 1: The skill type in the parser, and its surgical writer

**Goal:** a skill file carries an optional recognized type in either
frontmatter form, and setting it changes only that field.

**Files:** `internal/skills/skill.go`, `internal/skills/frontmatter.go` (new),
`internal/skills/skill_test.go`.

**Steps:**

1. In `internal/skills/skill.go` add the six type constants, `NormalizeType`
   and `TypeLabel`; add `Type string` to `Skill` and `Type string` with the
   `toml`/`yaml` tags to `frontmatter` (line 78).
2. In `validateSkill` (line 141) set `Type: NormalizeType(fm.Type)`; an
   unknown value is not an error.
3. `internal/skills/frontmatter.go` (new): `SetType` per **Contracts** —
   detect the block with the same `+++`/`---` rule `parseFrontmatter` uses
   (`internal/skills/skill.go:88-102`), normalize CRLF only for detection and
   restore the original line endings when writing, replace a present `type`
   line in place or insert one before the closing delimiter, remove it for
   `""`, and leave every other byte untouched.
4. Tests: two parser tests (a TOML file with `type = "troubleshooting"`, a
   YAML file with `type: workflow`), one for an absent type, one for an
   unknown value (`type = "mystery"` → loads with empty `Type`), and a
   `TypeLabel` table over the six values and `""` → Uncategorized; in
   `frontmatter_test.go`, one test per behaviour: set on TOML and on YAML
   preserves comments, field order and other fields; changing replaces only the
   type line; removing deletes only that line; round-trip
   `Parse(SetType(raw, t)).Type == t` for each of the six in both forms; no
   frontmatter, no closing delimiter and an unrecognized value are errors and
   return `raw` unchanged.

**Verify:** `scripts/test.sh quick ./internal/skills` → the package passes,
including the new type and frontmatter tests.

## Task 2: The type on the wire and in the listing

**Goal:** every listed skill reports its type and label to the TUI and to the
Studio bridge.

**Files:** `internal/acpwire/browsers.go`, `internal/acp/service/skills.go`,
`internal/acp/service/skills_test.go`, `web/bridge/contract/library.go`,
`web/bridge/contract/fixture_test.go`.

**Steps:**

1. Add `Type` and `TypeLabel` to `acpwire.SkillEntry` (line 34).
2. In `Session.Skills` (`internal/acp/service/skills.go:101`) fill both from
   the candidate's `Skill.Type` through `skills.TypeLabel`.
3. Add `Source`, `Type` and `TypeLabel` to the Studio contract's `SkillEntry`
   (`web/bridge/contract/library.go:5`), and keep it in the reflection table
   in `web/bridge/contract/fixture_test.go:259`.
4. Tests in `internal/acp/service/skills_test.go`: a skill file with a type is
   listed with that value and label; one with an unknown type is listed with
   `""` and Uncategorized.

**Verify:** `scripts/test.sh quick ./internal/acp/service -run 'Skills'` →
passes; `scripts/test.sh quick ./web/bridge/contract` → passes (the contract
adds fields only, so its Dart currency test still holds until Task 10 adds new
contract types).

## Task 3: Setting and undoing a managed copy's type

**Goal:** a person can set and undo the type of a Marshal-managed copy, with
the refusals and the undo rule the spec states.

**Files:** `internal/acp/service/skill_type.go` (new),
`internal/acp/service/skill_type_test.go` (new).

**Steps:**

1. `SetSkillType` per **Contracts**: read the copy's file from the store the
   listed entry came from — the session's own listing
   (`s.listed(scope, source)`, `internal/acp/service/skills.go:77`) supplies
   `SourceName` and the scope picks `s.globalSkillsDir()` or
   `s.projectSkillsDir()` (`:47`, `:55`); refuse `skills.SourceBuiltin` and
   `skills.SourceShared`; refuse a project copy when `!s.state.Trusted()`;
   read, apply `skills.SetType`, write back (atomic where possible, keeping
   the prior bytes for undo); record the prior normalized type and the value
   written in the session's undo map under `s.skillsWriteMu`.
2. `UndoSkillType`: re-read and `skills.Parse` the file; refuse when its
   `Type` no longer equals the value ML-04 set; otherwise write the prior type
   back through `skills.SetType`, so an unrelated body edit survives, drop the
   record and return the result.
3. Tests over a temporary home and project store: set and undo on a project
   copy; set and undo on a global copy; a built-in and a shared copy refused
   with the file untouched; an untrusted project refused with no write; undo
   after a second type change refused and the file unchanged; undo after a body
   edit restores the type and keeps the body.

**Verify:** `scripts/test.sh quick ./internal/acp/service -run 'SkillType'` →
passes; `scripts/test.sh quick ./internal/acp/service` → the package passes.

## Task 4: Draft persistence and the drafting package

**Goal:** a draft and its revision round-trip through SQLite, and the bounded
evidence, request and validation of a drafting pass exist and are tested.

**Files:** `internal/db/migration_skill_drafts.go` (new),
`internal/db/skill_drafts.go` (new),
`internal/db/migrations.go`, `internal/db/skill_drafts_test.go` (new),
`internal/skilldraft/{evidence.go,seeds.go,gather.go,request.go,validate.go,diff.go}`
and one `_test.go` per file (new).

**Steps:**

1. `migration_skill_drafts.go` (new) with `migrateSkillDrafts(tx execer) error`,
   and its append in `internal/db/migrations.go` as the next free version:
   version 9 once ML-01's version 7 and ML-02's version 8 are in place. If
   ML-04 is executed before ML-02, take the next free version after the last
   appended migration instead of hard-coding 9.
2. `skill_drafts.go` (new) with `SaveSkillDraft`, `UpdateSkillDraft`
   (`UPDATE ... WHERE id = ? AND revision = ?`, `RowsAffected == 0` →
   `ErrStaleRevision`) and `ListSkillDrafts` per **Contracts**.
3. Declare the `internal/skilldraft` symbols per **Contracts** verbatim.
   `Seeds`, `Gather`, `BuildRequest`, `Validate` and `ApplyDiff` follow the
   spec's limits; `Evidence` is assembled by Task 6 from ML-01's snapshot.
4. Tests: `internal/db/skill_drafts_test.go` — two drafts for one session
   listed oldest first, another session's draft absent, and a stale update
   returning `ErrStaleRevision` with the stored body unchanged.
   `internal/skilldraft` — one test per behaviour: the search, file and byte
   caps each stopping gather with the exact counts; a failed search naming
   itself and keeping earlier excerpts; `Seeds` topic-first, deduplicated and
   capped; a valid new draft and a valid refinement; an uncited proposal, a
   foreign turn reference, a foreign file path, four proposals, malformed JSON,
   a non-JSON reply and an oversized reply; a refinement naming an unknown
   target and one whose diff does not apply; `ApplyDiff` clean and conflicting.

**Verify:** `scripts/test.sh quick ./internal/db -run 'SkillDraft'` → passes;
`scripts/test.sh quick ./internal/skilldraft` → passes;
`scripts/test.sh quick ./internal/db` → the package passes.

## Task 5: The runtime's tool-free drafting call

**Goal:** the runtime makes one tool-free drafting call on the session's model.

**Files:** `internal/app/turns.go`, `internal/app/turns_test.go`.

**Steps:**

1. `LearnDraftOnce` per **Contracts**, beside `SuggestNextReply` (line 96):
   read `runner := rt.Runner` under `rt.mu`; return the unavailable error
   when nil; call `runner.Chat(ctx, req.Messages)` (or `ChatOnce` when ML-01
   provides it).
2. `bindTurnDeps` (line 171) sets `d.LearnDraft = rt.LearnDraftOnce`.
3. Tests: `TestLearnDraftOnceWithoutRunnerIsUnavailable` (an error and no
   call) and `TestLearnDraftOnceSendsNoTools` (a scripted runner captures
   the call: no tools, the runner's model, and the returned text is the
   provider's).

**Verify:** `scripts/test.sh quick ./internal/app -run 'LearnDraftOnce'` →
passes; `scripts/test.sh quick ./internal/app` → passes.

## Task 6: The session's `/learn` run

**Goal:** `/learn` claims the run slot, gathers bounded evidence, drafts
without tools and persists up to three pending drafts, or refuses and reports
why with nothing written.

**Files:** `internal/acp/service/learn.go` (new),
`internal/acp/service/learn_test.go` (new).

**Steps:**

1. Declare `Deps.LearnDraft` and `Deps.LearnLearner` and the session's two
   fields per **Contracts**; bind them in `internal/app/turns.go` (Task 5).
2. `Learn` per **Contracts**: refuse `s.closed.Load()`; refuse a session
   without persistence with a `CodeNoDatabase` error; run the work inside
   `s.runTurn(ctx, runSpec{kind: acpwire.RunLearn, detach: true, work: ...})`
   so a busy session gets `errTurnBusy`, `Stop` cancels it and session close
   ends it; inside the work take the evidence from ML-01's snapshot, derive
   seeds and gather through the session's `SkillLearner`, and — with any
   evidence and a `LearnDraft` — build the request, call it under
   `skilldraft.Deadline`, validate and persist each validated draft through
   `SaveSkillDraft`; return the result with the counts and any retrieval
   failure.
3. `LearnManual` per **Contracts**: build one pending draft with no model
   call, from a named template or as a refinement of one refinable target.
4. Tests over a persisted test session and a scripted drafting call: one cited
   draft persisted as one pending draft with a revision; a busy session refused
   with no call and nothing written; no evidence → no call and `Manual`; no
   drafting call → `Manual` and no write; an invalid proposal rejected alone
   while the valid one is persisted; cancellation and timeout writing nothing;
   a retrieval failure named in `RetrievalFailed` while drafting proceeds; a
   second run creating its own drafts without replacing the first; a composite
   stored draft body round-tripping through `ListSkillDrafts`.

**Verify:** `scripts/test.sh quick ./internal/acp/service -run 'Learn'` →
passes; `scripts/test.sh quick ./internal/acp/service` → passes.

## Task 7: The read-only repository adapter

**Goal:** a `skilldraft.SkillLearner` exists over the session's existing
file/search path, so `/learn` can inspect the repository read-only.

**Files:** the adapter file the first step confirms, plus `internal/app/app.go`
(wiring `Deps.LearnLearner`) and its test.

**Steps:**

1. **First step, before any edit:** locate the session's existing file/search
   path the adapter wraps and confirm its target. Until that is confirmed no
   other code in this task is written. The adapter implements exactly
   `Search(pattern string, limit int) ([]skilldraft.Match, error)` and
   `ReadFile(path string, startLine, endLine int)
   (skilldraft.FileExcerpt, error)`, uses the same workspace-root resolution,
   ignore rules and symlink policy the file and search tools use, and writes
   nothing (no file-ledger entry, no approval prompt, no tool result).
2. `internal/app/app.go` sets `Deps.LearnLearner` to return the adapter when a
   workspace root is configured and nil otherwise.
3. Tests: a search returns matches for a file in a temporary workspace and
   skips an ignored path; a read returns only the requested line range; a read
   of a path outside the workspace root is refused; a second `/learn` run's
   `Gather` stops at the three-search and five-file caps.

**Verify:** `scripts/test.sh quick ./internal/... -run 'SkillLearner|Learn'` →
passes.

## Task 8: Draft review, apply, dismiss and revert

**Goal:** a person can read, edit, apply, dismiss and revert a draft, with
the spec's refusals, confirmation and staleness rules.

**Files:** `internal/acp/service/learn.go`,
`internal/acp/service/learn_apply_test.go` (new).

**Steps:**

1. `LearnDrafts`: read `ListSkillDrafts`, render each draft with its citations
   recomputed — a cited file whose current bytes differ marks it stale, a cited
   turn whose source can no longer be read marks it source-unavailable — and
   include the current resolver winner for the draft's declared name.
2. `EditLearnDraft`: refuse a non-pending draft and a stale revision; update
   content and/or type through `UpdateSkillDraft`.
3. `ApplyLearnDraft`: refuse an untrusted project, a stale revision, a content
   or destination different from the draft's, a stale snapshot without
   `AckStale`, a draft whose every cited turn is gone, an invalid name, a path
   outside `s.projectSkillsDir()`, and an ambiguous target; write one flat
   Markdown file or replace the one refinement target (keeping its prior bytes
   for revert); validate the written bytes with `skills.Parse` and confirm
   `skills.Resolve` selects them; mark applied. On any refusal nothing is
   written and the draft is unchanged.
4. `DismissLearnDraft` (pending → dismissed; a resolved draft unchanged) and
   `RevertLearnDraft` (only an applied draft, only while the target still
   equals what ML-04 wrote).
5. Tests: apply creates one file and the resolver selects it; apply refuses an
   untrusted project, a stale revision, a mismatched content, a path escape,
   a built-in or shared target, a changed target, a stale snapshot without
   acknowledgement and a draft whose every cited turn was deleted — each with
   nothing written; edit preserves the original proposal, rationale and
   citations; dismiss leaves a resolved draft unchanged; revert removes an
   applied file and refuses after a later edit.

**Verify:** `scripts/test.sh quick ./internal/acp/service -run 'LearnDraft'` →
passes.

## Task 9: The wire methods, the clients and the Studio contract

**Goal:** every new method exists on the wire, in the client table, and in the
Studio contract, and `/learn` is offered to a wire client.

**Files:** `internal/acpwire/skill_drafts.go` (new),
`internal/acp/browsers.go`, `internal/acp/browsers_test.go`,
`internal/acpclient/acpclient.go`, `internal/acpclient/methods.go`,
`internal/acpclient/rpc/skill_drafts.go` (new),
`internal/acpclient/rpc/skill_drafts_test.go` (new),
`web/bridge/contract/viewers.go`,
`web/bridge/contract/container_viewers_test.go`,
`internal/acp/mcpauth.go` and its test.

**Steps:**

1. `internal/acpwire/skill_drafts.go` per **Contracts**, plus the two fields on
   `SkillEntry` and `RunLearn` on the run kinds.
2. `internal/acp/browsers.go`: the nine handlers per **Contracts**, each
   decoding its params and calling the session; register them in
   `registerBrowsers` (line 532).
3. `internal/acpclient`: the nine methods on `Session`, their `rpc`
   implementations and their rows in `methods.go`.
4. `web/bridge/contract/viewers.go`: add the nine names to
   `ContainerViewerMethods` in its sorted position.
5. `/learn` for a wire client: add `"learn"` to the headless command set
   (`internal/acp/mcpauth.go:24`, guarded by `supportsHeadless` at `:45`) and
   run it on the session's `Learn`, so `command_list` reports it `headless` and
   `session/command` runs it (the same path ML-01 planned for `/reflect`).
6. Tests: a wire call per method reaching a session stub and returning its
   result; the rpc test sending each method with `sessionId`; the container
   viewer test unchanged and passing; the headless command set test reporting
   `/learn` as headless and running it.

**Verify:**
`scripts/test.sh quick ./internal/acp ./internal/acpclient/... ./web/bridge/contract/...`
→ passes; `scripts/test.sh quick ./internal/acp -run 'Headless'` → passes.

## Task 10: The TUI: `/learn`, the drafts panel and the type editor

**Goal:** the TUI offers `/learn`, reviews drafts and shows, filters and edits
skill types, staying on the client seam.

**Files:** `internal/commands/commands.go`,
`internal/app/tui/commands_dispatch.go`,
`internal/app/tui/commands_dispatch_test.go`,
`internal/app/tui/skills/panel.go`, `internal/app/tui/skills/panel_test.go`,
`internal/app/tui/learn/panel.go` (new),
`internal/app/tui/learn/panel_test.go` (new).

**Steps:**

1. `internal/commands/commands.go`: add the `learn` row beside `postmortem`
   (line 876), `Group: groupWorkflow`, `TUIOnly: true`, description
   "Propose project skills from this session, and review them".
2. `internal/app/tui/commands_dispatch.go`: add a `"learn"` entry to
   `tuiCommandEffects` (line 282) that refuses while busy through
   `refuseBusyCommand` (`:173`) and otherwise runs `sess.Learn` through
   `startSessionRun` (`internal/app/tui/model.go:4364`) and opens the learn
   panel with the result.
3. `internal/app/tui/skills/panel.go`: extend `Service` (line 33) with
   `SetSkillType` and `UndoSkillType`; show `TypeLabel` on each row's summary
   and in its detail frame; add a type filter field to the header; for a
   global copy and a trusted project copy add a type selector and an undo
   action while the session reports undo available; a built-in or shared copy
   says why instead of offering it.
4. `internal/app/tui/learn/panel.go` (new): the drafts panel — per draft its
   kind, type label, purpose, rationale, cited turns and files with their
   availability and staleness, content or diff, destination and shadowing —
   with edit, apply (confirming the displayed content and destination and
   acknowledging stale sources), dismiss and revert actions, and, when the run
   reported the manual path, create-from-template and edit-an-existing-skill
   entries that call `LearnManual`.
5. Tests: `TestLearnRefusesWhileBusy` and `TestLearnCallsTheSession` in
   `commands_dispatch_test.go`; type filter and read-only-copy cases in
   `skills/panel_test.go`; `learn/panel_test.go` covering pending, empty,
   stale, source-unavailable and error states and that every unlabelled
   control has a tooltip.

**Verify:** `scripts/test.sh quick ./internal/commands ./internal/app/tui`
→ passes, including `internal/app/tui/boundary_test.go`.

## Task 11: Studio: bridge routes, contract and Dart UI

**Goal:** Studio shows, filters and edits skill types and reviews `/learn`
drafts through the standard-library-only bridge and its Dart client.

**Files:** `web/bridge/contract/library.go`,
`web/bridge/contract/library_test.go`, `web/bridge/library.go`,
`web/bridge/learn.go` (new), `web/bridge/learn_test.go` (new),
`app/lib/src/client/contract.g.dart` (regenerated),
`app/lib/src/client/bridge_client.dart`,
`app/lib/src/model/library_model.dart`,
`app/lib/src/ui/library/skills_tab.dart`,
`app/lib/src/ui/library/learn_tab.dart` (new),
`app/test/support/screens.dart`.

**Steps:**

1. `web/bridge/contract/library.go`: the contract types per **Contracts**
   (draft, citation, edit/apply/resolve bodies, type body and view), keeping
   `SkillEntry`'s new `Source`, `Type` and `TypeLabel`.
2. `web/bridge/learn.go` (new) and `web/bridge/library.go`: the routes per
   **Contracts**, resolving the session through the existing
   `librarySession`/`libraryCallOn` helpers so the project is never taken from
   the caller, and refusing with the status the existing library handlers use.
3. Regenerate the Dart contract with the command the currency test reports
   (`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
   -update`); add the client calls to `bridge_client.dart`.
4. Read `docs/studio-flutter/design-system.md` before writing any UI.
   `SkillsTab` (`app/lib/src/ui/library/skills_tab.dart`) shows the type
   label, adds a type filter and, for a managed copy, a type editor with undo;
   `LearnTab` shows each draft's evidence, stale warning, content or diff,
   destination and the edit, apply, dismiss and revert actions.
5. Register the new and changed screens' states in
   `app/test/support/screens.dart` (`screens`, line 2780) and its fixtures.

**Verify:** `scripts/test.sh quick ./web/bridge/...` → passes;
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent` →
passes; `cd app && flutter test` → the boundary, design, tooltip, state,
overflow and gallery tests pass.

## Task 12: Full verification

**Goal:** the repository builds and every affected suite passes.

**Files:** none (verification only).

**Verify:**

1. `gofmt -l .` → prints nothing.
2. `CGO_ENABLED=1 go build ./cmd/marshal` → succeeds.
3. `go vet ./...` → clean.
4. `scripts/test.sh quick` → passes (the new packages, the method tables,
   the boundary tests and the existing command tests included).
5. `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent` →
   passes.
6. `cd app && flutter test` → passes.

**Integration notes:** a failure in `scripts/test.sh quick` is fixed in the
change that caused it, never waived. `web/` stays standard-library only
(`web/bridge/boundary_test.go`) and the TUI stays on the client seam
(`internal/app/tui/boundary_test.go`). The TUI/Studio walkthrough of
acceptance criterion 13 is a manual pass over Task 10 and 11's fixtures and
submits no Factory order.

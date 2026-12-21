# ML-01 — Explicit session reflection: implementation plan

**Spec:** [ml-01-explicit-reflection-spec.md](../ml-01-explicit-reflection-spec.md) (approved; authoritative for scope, limits and acceptance)
**Milestone tracker:** [milestones.md](../milestones.md)
**Authored against:** `66222e4bc` (Marshal Learning: add Phase 1 specs and milestone tracker)
**Skill:** `marshal-writing-plans` (inline, non-SDD execution)

## Goal

`/reflect` reviews a bounded slice of the active session and records one labeled,
advisory **Reflection** transcript entry that a person can read again after
reconnecting — in the TUI and in Studio — without changing what Marshal knows or
how it acts.

## Non-goals

- No automatic or background reflection, no cross-session or archived evidence, no
  custom window sizing, no dedicated model routing, no new Studio screens, no
  Factory side effects (spec, *Decisions, assumptions and non-goals*).
- Applying or dismissing lessons (ML-02) and confirming preference candidates
  (ML-03) live in their own milestones; this plan only persists the validated
  structured candidates so those milestones can consume them.
- `/postmortem` is unchanged (`internal/commands/commands.go:876`).

## Assumptions

1. **Studio's `/reflect` runs through the session's command surface**, not a new
   HTTP route: Studio lists session commands through `session/command_list` and
   runs them through `session/command` (`web/bridge/contract/commands.go:1-67`).
   The bridge drops commands whose reported `kind` is `tui_only`
   (`web/bridge/registry.go:853-867`). The plan therefore has the session's
   service report `/reflect` as `headless` and run it itself, mirroring how
   `internal/acp/mcpauth.go:21-47` keeps a command list beside a dispatch table
   for wire-only commands. No Dart change is needed: the persisted entry is a
   `role: 'system'` transcript message, which Studio already draws as a
   `Notice` (`app/lib/src/ui/thread/transcript.dart:1546-1565`).
2. **The tool-free provider call reuses the session's configured route.**
   `agent.Runner.Chat` (`internal/agent/runner.go:3099`) is the existing
   tool-free call (`schema.ChatRequest` with no `Tools`); it cannot set
   `MaxTokens`, so the plan adds `ChatOnce` beside it. No routing slot is
   added; the model is the runner's `Model`, i.e. the session's configured
   model (`internal/app/app.go:1575`, `2127`).
3. **Structured candidates are stored on the message row**, beside the display
   text, as a new idempotent column added by the versioned migration list
   (`internal/db/migrations.go:339-353`), following `migrateMessageImages`.
   Branch switching, retention and deletion therefore apply to the candidate
   unchanged.
4. **Unresolved seam (not a placeholder, a task input):** whether a marshal
   client's `session/command` reaches `internal/acp/service.Session.Command`
   through `BrowserManager.Command` (`internal/acp/browsers.go:62-73`) is read as
   step 1 of Task 7 before any edit; if that path is not the marshal branch, the
   task's dispatch branch moves to `internal/acp/commands.go:158-172` instead,
   which is the same table `supportsHeadless` (`internal/acp/mcpauth.go:45`)
   already guards. The contract shape (a headless kind reported and a service-run
   body) does not change either way.

## Contracts

These declarations are what later tasks code against. Every anchor below was
verified in the repository while authoring.

### `internal/app/session/messages.go`

```go
const (
	// ContentTypeReflection marks ML-01's advisory Reflection entry. It is stored
	// under RoleSystem, which is what keeps it out of history replay
	// (buildHistoryMessages, internal/agent/history.go:47-95, switches on
	// RoleUser and RoleAssistant only) and out of turn boundaries (a turn is a
	// RoleUser prompt).
	ContentTypeReflection ContentType = "reflection"
)

// ReflectionLesson is one cited advisory lesson from an explicit reflection.
// Turns are stable turn references supplied in the evidence snapshot.
type ReflectionLesson struct {
	Lesson    string   `json:"lesson"`
	Rationale string   `json:"rationale"`
	Turns     []string `json:"turns"`
}

// ReflectionPreference is the ML-03 tentative preference candidate: the same
// citation rules with a preference instead of a lesson.
type ReflectionPreference struct {
	Preference string   `json:"preference"`
	Rationale  string   `json:"rationale"`
	Turns      []string `json:"turns"`
}

// ReflectionCandidate is the validated structured data persisted beside the
// display entry so ML-02 and ML-03 can consume it after reconnect without
// another model call.
type ReflectionCandidate struct {
	Generation  string                 `json:"generation"`
	FirstTurn   string                 `json:"firstTurn"`
	LastTurn    string                 `json:"lastTurn"`
	Clipped     bool                   `json:"clipped"`
	Omitted     bool                   `json:"omitted"`
	Lessons     []ReflectionLesson     `json:"lessons"`
	Preferences []ReflectionPreference `json:"preferences,omitempty"`
}

// AddReflection commits the Reflection entry and the session's branch tip
// together and then inserts the message into the in-memory transcript. Any
// persistence failure returns the error and leaves no durable row, no visible
// entry and no changed branch tip — unlike appendMessage it does not
// log-and-continue. It dispatches EventMessageAdded on success, like
// appendMessageStepped (internal/app/session/messages.go:339-446).
func (s *State) AddReflection(content string, candidate ReflectionCandidate) (Message, error)
```

`Message` (`internal/app/session/messages.go:115-147`) gains:

```go
	// ReflectionJSON is the message's validated ReflectionCandidate, when
	// ContentType is ContentTypeReflection. Empty for every other message.
	ReflectionJSON string
```

### `internal/db/session_reflection.go` (new)

```go
package db

// SaveReflectionMessage inserts the Reflection message and moves the session's
// branch tip to it in one transaction, returning the new row id. reflectionJSON
// is the marshalled session.ReflectionCandidate. An insert or tip-update
// failure rolls the transaction back, so no row is written and the stored branch
// tip is unchanged. The single-connection pool (internal/db/dbpool.go:46) makes
// the one transaction the whole write.
func (db *DB) SaveReflectionMessage(sessionID, content string, createdAt time.Time, parentID int64, reflectionJSON string) (int64, error)
```

`db.Message` (`internal/db/sessions.go:13-30`) gains `ReflectionJSON string`,
selected by `MessagesOnBranch` (`internal/db/sessions.go:390`) and `GetMessages`
(`internal/db/sessions.go:438`).

### `internal/db/migration_toolaudit.go` — reading a turn's recorded outcomes

```go
// LoadTurnToolAudit returns the recorded audit entries for one assistant
// message, in seq order. The table and its writer already exist
// (SaveTurnToolAudit, internal/db/migration_toolaudit.go:91). An empty slice
// and no error mean the turn recorded no tool outcomes — an absent row is not a
// recorded verdict.
func (db *DB) LoadTurnToolAudit(sessionID string, messageID int64) ([]ToolAuditEntry, error)
```

### `internal/acpwire`

```go
// internal/acpwire/notes.go — mirrors session.ContentTypeReflection, pinned by
// the content-type table in internal/acp/service/notes_test.go:131-160.
ContentTypeReflection = "reflection"

// internal/acpwire/runs.go — the session's one run slot (P4 D4).
RunReflect RunKind = "reflect" // session/reflect

// internal/acpwire/endcalls.go — the session's reflection method, beside
// MethodPostmortem.
MethodReflect = "session/reflect"

// ReflectResult is session/reflect's result: the advisory entry's display text.
type ReflectResult struct {
	Text string `json:"text"`
}
```

### `internal/reflection` (new package)

```go
package reflection

const (
	// MaxTurns is the fixed eight-turn evidence window ceiling.
	MaxTurns = 8
	// MaxEvidenceBytes is the fixed 8 KiB budget for the serialized evidence
	// block, turn labels and outcome labels included.
	MaxEvidenceBytes = 8192
	// MaxOutputTokens is the fixed output-token request ceiling.
	MaxOutputTokens = 1024
	// MaxResponseBytes is the fixed response-text cap, enforced whatever the
	// adapter did with MaxOutputTokens.
	MaxResponseBytes = 8192
	// MaxLessons is the fixed lesson ceiling: at most three, no preferences
	// counted against it.
	MaxLessons = 3
	// Deadline is the fixed model-inference deadline.
	Deadline = 60 * time.Second
)

// TurnRef is one selected completed conversational turn: its stable reference
// within the session, its textual user message, its completed final assistant
// answer, and the structured outcomes recorded against the turn.
type TurnRef struct {
	Ref       string
	User      string
	Answer    string
	Outcomes  []Outcome // recorded verification outcomes only
}

// Outcome is one recorded test verdict with the tool call that recorded it. A
// claim in the assistant's prose is absent here and stays a claim.
type Outcome struct {
	Tool     string
	Summary  string
	Passed   bool
}

// Evidence is the bounded review input. Generation, FirstTurn and LastTurn are
// the actual range supplied; Clipped records text clipped for the budget and
// Omitted records turns inside the selected window omitted for it.
type Evidence struct {
	Generation string
	FirstTurn  string
	LastTurn   string
	Turns      []TurnRef
	Clipped    bool
	Omitted    bool
}

// Instruction is the fixed reviewer instruction. It is static and outside the
// evidence budget; it asks for one JSON object and nothing else.
const Instruction = `...`

// Snapshot selects at most MaxTurns most recent completed conversational turns
// of the active branch of the active generation, newest first, fills
// MaxEvidenceBytes newest first and clips only on valid UTF-8 boundaries. It
// never selects a turn without a completed, non-salvaged final assistant
// answer, never selects a prior generation or another branch, and never selects
// a ContentTypeReflection entry, a steering message, a background report or a
// synthetic notice.
func Snapshot(messages []session.Message, generation string, outcomes map[int64][]Outcome) Evidence

// BuildRequest builds the one tool-free chat request: Instruction first, the
// serialized evidence block second. Tools are nil and ToolChoice is empty.
func BuildRequest(model string, ev Evidence, preferences bool) schema.ChatRequest

// Validate parses the reviewer's reply and validates it against ev: one JSON
// object with a lessons array (and possible_preferences only when preferences
// is true), each item carrying the required fields and one or more distinct
// citations that all name supplied turn refs. Malformed JSON, excess items,
// uncited or foreign citations, and any non-JSON reply are one error and the
// whole response is rejected.
func Validate(reply string, ev Evidence, preferences bool) ([]session.ReflectionLesson, []session.ReflectionPreference, error)

// Render builds the bounded display body: the server-generated heading with
// the generation and the actual turn range, a clipping notice when Clipped or
// Omitted, each lesson and any enabled preference candidate with its rationale
// and cited turns, or the no-candidate sentence, and the advisory line. The
// model never supplies the heading or range metadata.
func Render(ev Evidence, lessons []session.ReflectionLesson, prefs []session.ReflectionPreference) string
```

### `internal/agent` — the tool-free provider call

```go
// internal/agent/runner.go, beside Chat (line 3099).
//
// ChatOnce makes one tool-free provider call: one schema.ChatRequest to the
// runner's provider (internal/llm/provider/provider.go:11-16) with r.Model,
// Stream false, Tools nil and MaxTokens from req, returning the assembled
// assistant text. It adds no routing slot and no agent tool dispatch.
func (r *Runner) ChatOnce(ctx context.Context, req schema.ChatRequest) (schema.ChatMessage, error)
```

### `internal/app` — the runtime's one-shot call

```go
// internal/app/turns.go, beside SuggestNextReply (line 96).
//
// ReflectOnce is the runtime's tool-free one-shot provider call, bound to
// service.Deps.Reflect. A runtime with no runner returns an error the session
// reports as unavailability without a model call.
func (rt *Runtime) ReflectOnce(ctx context.Context, req schema.ChatRequest) (schema.ChatMessage, error)
```

### `internal/acp/service` — the session's reflection

```go
// internal/acp/service/service.go: Deps gains
	// Reflect is the runtime's tool-free one-shot provider call: one
	// schema.ChatRequest through the session's configured model and provider.
	// Nil means the session has no configured model: Reflect refuses with
	// CodeNoRunner without a model call.
	Reflect func(ctx context.Context, req schema.ChatRequest) (schema.ChatMessage, error)

// internal/acp/service/reflect.go (new)
//
// Reflect runs one explicit reflection on the session: it claims the session's
// run slot (one run at a time, via runTurn at internal/acp/service/turns.go:290),
// builds the evidence snapshot from the active branch of the active generation,
// makes one tool-free provider call, and commits one Reflection entry. It
// returns CodeBusy when a turn or another reflection is running, CodeNoDatabase
// when the session cannot persist transcripts, CodeNoRunner when no configured
// model is available, and one error for a stopped, timed-out, stale, invalid or
// unsaved result. Stop cancels it; session close ends it. It never reports
// success without a committed entry.
func (s *Session) Reflect(ctx context.Context) (acpwire.ReflectResult, error)
```

### `internal/acpclient` — the client side

```go
// internal/acpclient/acpclient.go: Session gains
	// Reflect runs one explicit reflection on the session and returns the
	// advisory entry's text.
	//
	// ACP: session/reflect (new).
	Reflect(ctx context.Context) (acpwire.ReflectResult, error)

// internal/acpclient/rpc/reflect.go (new)
func (s *Session) Reflect(ctx context.Context) (acpwire.ReflectResult, error)

// internal/acpclient/methods.go: Methods gains one row
	{Iface: "Session", Name: "Reflect", ACP: "session/reflect"},
```

### `internal/acp` — the agent-side handler

```go
// internal/acp/ending.go, following Postmortem (line 153).
//
// Reflect handles session/reflect: it runs the session's explicit reflection
// over the session's service.
func (m *EndManager) Reflect(ctx context.Context, params json.RawMessage) (any, error)

// registerEnds (internal/acp/ending.go:391) gains
	srv.Handle(acpwire.MethodReflect, ends.Reflect)
```

### `internal/acp/service` — the wire command surface for Studio

```go
// internal/acp/service/commands.go
//
// serviceCommandNames are the TUI-only commands the session's service runs
// itself so a wire client (Studio) can offer them: Commands reports them as
// CommandKindHeadless and Command runs them through the service method instead
// of a registry handler. Kept beside serviceCommands and pinned by a test, as
// headlessCommandNames is kept beside headlessCommands
// (internal/acp/mcpauth.go:21-47).
var serviceCommandNames = map[string]bool{"reflect": true}
```

### `web/bridge/contract` — the stdlib-only wire list

```go
// web/bridge/contract/viewers.go: ContainerViewerMethods gains, in order
	"session/reflect",
```

## Task 1: Reflection message persistence in the database

**Goal:** A Reflection message with its validated candidate round-trips through
SQLite, and an insert or tip-update failure leaves no row and no changed branch
tip.

**Files:** `internal/db/session_reflection.go` (new),
`internal/db/migration_reflection.go` (new), `internal/db/migrations.go`,
`internal/db/sessions.go`, `internal/db/session_reflection_test.go` (new).

**Steps:**

1. `internal/db/migration_reflection.go` (new): `func migrateMessageReflection(tx execer) error`, following
   `migrationToolAuditAddContent` (`internal/db/migration_toolaudit.go:40-64`) —
   read `PRAGMA table_info(messages)`, return nil when `reflection_json` is
   already a column, else
   `ALTER TABLE messages ADD COLUMN reflection_json TEXT NOT NULL DEFAULT ''`.
2. `internal/db/migrations.go`: in the `init()` at line 346 append
   `migrations = append(migrations, migrateMessageReflection)` last, so it takes
   version 7 (the list today holds six entries, lines 347-352).
3. `internal/db/session_reflection.go` (new): `SaveReflectionMessage` per
   Contracts. Body: `tx, err := db.sqlDB.Begin()`, `defer tx.Rollback()`; insert
   with `session_id, role, content, content_type, reasoning, think_duration_ms,
   created_at, final, parent_id, step_seq, images_json, reflection_json` — role
   `"system"`, content_type `"reflection"`, `reasoning` NULL, `think_duration_ms`
   NULL, `final` 0, `parent_id` NULL when `parentID <= 0`, `step_seq` NULL,
   `images_json` `""`; then `UPDATE agent_sessions SET leaf_message_id = ?,
   branch_emptied = 0 WHERE id = ?` with the new id; `tx.Commit()`. On any
   error return the zero id and the error.
4. `internal/db/sessions.go`: add `ReflectionJSON string` to `Message`
   (line 13), add `reflection_json` to the SELECT column lists and `Scan`
   arguments of `MessagesOnBranch` (line 390) and `GetMessages` (line 438).
5. `internal/db/session_reflection_test.go` (new) with
   `TestSaveReflectionMessageAppendsAndTips` (inserts a user message, saves a
   reflection, asserts `GetLeafMessageID` returns its id and
   `MessagesOnBranch` returns it last with `ContentType "reflection"` and the
   marshalled candidate intact) and
   `TestSaveReflectionMessageLeavesNoRowOnTipFailure` (drops the session row so
   the tip UPDATE affects no row while the insert would succeed, asserts the
   returned error is non-nil and `GetMessages` returns no reflection row).

**Verify:** `scripts/test.sh quick ./internal/db -run 'Reflection'` → both tests
pass; `scripts/test.sh quick ./internal/db` → the whole package still passes,
including `TestMigrationsAreIdempotent`-shaped re-migration coverage.

## Task 2: The `reflection` content type and the atomic session entry

**Goal:** `session.ContentTypeReflection` exists, mirrors `acpwire`, and
`State.AddReflection` commits atomically and is invisible to history replay and
turn boundaries.

**Files:** `internal/app/session/messages.go`, `internal/app/session/reflection_test.go` (new),
`internal/acpwire/notes.go`, `internal/acp/service/notes_test.go`,
`internal/agent/history_test.go`.

**Steps:**

1. Add the declarations under **Contracts → `internal/app/session/messages.go`**
   to `internal/app/session/messages.go`: the `ContentTypeReflection` constant in
   the `ContentType` const block (after `ContentTypeCompaction`, line 56), the
   three candidate types, the `ReflectionJSON` field on `Message` (line 115), and
   `AddReflection`.
2. `AddReflection` body: marshal `candidate` to JSON and abandon on error; take
   `s.mu`; parent is `s.leafDBID`; when `s.persistenceEnabled()` call
   `s.db.SaveReflectionMessage(s.sessionID, content, s.clockNow(), s.leafDBID, string(raw))`;
   on any error unlock and return `Message{}, err` with nothing appended, no
   `nextMsgID` advanced and no event published; on success allocate the
   in-memory id above `s.nextMsgID` exactly as `appendMessageStepped` does
   (lines 349-431), append the `Message` with `Role: RoleSystem`,
   `ContentType: ContentTypeReflection`, `ReflectionJSON: string(raw)`, `Final:`
   false, set `s.leafID = id`, unlock and publish `EventMessageAdded`. Without
   persistence (`!s.persistenceEnabled()`) return an error instead of an
   in-memory-only entry: the spec refuses the command in non-persistent sessions.
3. `internal/app/session/messages.go` `loadFromDB` (line 220): copy
   `dm.ReflectionJSON` into the loaded `Message`.
4. `internal/acpwire/notes.go`: add `ContentTypeReflection = "reflection"` to the
   content-type const block (line 12).
5. `internal/acp/service/notes_test.go`: add
   `{acpwire.ContentTypeReflection, session.ContentTypeReflection}` to the
   `contentTypes` table (line 131).
6. `internal/agent/history_test.go`: add
   `TestBuildHistoryMessagesSkipsReflection` — a prior transcript holding a user
   turn, its final answer and a `RoleSystem`/`ContentTypeReflection` message
   yields exactly the two wire messages, and the reflection body is absent.
7. `internal/app/session/reflection_test.go` (new) with
   `TestAddReflectionPersistsAndPublishes` (persisted state: one message with
   the reflection type, `LeafID` at it, `ReflectionJSON` round-trips),
   `TestAddReflectionStoresNothingWhenPersistenceFails` (a closed or nil DB:
   error returned, `Messages()` unchanged, `LeafID()` unchanged) and
   `TestReflectionIsNotAUserTurn` (a reflection is not returned by a
   `RoleUser`-filtered read, so the rewind picker at
   `internal/app/tui/model.go:7919` never offers it).

**Verify:** `scripts/test.sh quick ./internal/app/session ./internal/acpwire` →
both packages pass, and
`CGO_ENABLED=1 go test ./internal/agent -run TestBuildHistoryMessagesSkipsReflection`
→ passes.

## Task 3: The bounded evidence snapshot, request and reply validation

**Goal:** `internal/reflection` turns a transcript slice into one bounded,
provenance-preserving evidence block, one tool-free request, and a validated
candidate list.

**Files:** `internal/reflection/evidence.go` (new),
`internal/reflection/request.go` (new), `internal/reflection/validate.go` (new),
`internal/reflection/render.go` (new), `internal/reflection/evidence_test.go` (new),
`internal/reflection/request_test.go` (new), `internal/reflection/validate_test.go` (new),
`internal/reflection/render_test.go` (new).

**Steps:**

1. Declare every symbol under **Contracts → `internal/reflection`** verbatim.
2. `evidence.go` `Snapshot`: walk `messages` backwards; a turn boundary is a
   `RoleUser` message whose `ContentType` is `plain`/`markdown` (never
   `ContentTypeSteering`, never a background report); a turn is eligible only when
   its assistant answer is `Final && !Salvaged && RoleAssistant` and non-empty;
   stop at the first `RoleSystem` message whose `ContentType` is
   `ContentTypeCompaction` (the generation boundary is carried by the caller, not
   inferred); skip every `ContentTypeReflection`, `ContentTypeNarration`,
   `ContentTypeSubagentNotice` and `ContentTypeSkill` message; give each selected
   turn the stable reference the caller's generation range uses (the turn's
   `Message.ID` rendered as `Turns N`), never a batch index.
3. Same file: fill the `MaxEvidenceBytes` budget newest first, clip a turn's text
   on the last valid UTF-8 boundary (`utf8.ValidString`/`utf8.DecodeLastRuneInString`)
   and set `Clipped`; drop whole older turns when the budget is spent and set
   `Omitted`; set `FirstTurn`/`LastTurn` from the turns actually supplied.
4. `request.go` `BuildRequest`: `schema.ChatRequest{Model: model, Messages: []schema.ChatMessage{{Role: schema.RoleSystem, Content: Instruction}, {Role: schema.RoleUser, Content: serialize(ev)}}, Stream: false, MaxTokens: &tokenCap, Tools: nil, ToolChoice: ""}`
   where `tokenCap == MaxOutputTokens`; the serialized evidence is the only
   transcript text in the request.
5. `validate.go` `Validate`: reject a reply longer than `MaxResponseBytes`; strip
   a leading/trailing code fence only when the whole reply is one; decode with
   `json.Decoder` and require one object and no trailing tokens; require each
   `lesson`/`rationale` non-empty and `turns` non-empty, distinct and each
   present among `ev.Turns[].Ref`; reject more than `MaxLessons` lessons and
   more than one preference; reject a preference item entirely when
   `preferences` is false.
6. `render.go` `Render`: heading `Reflection · Turns <first>–<last>` (or
   `Reflection · Turn <n>` when first equals last), then a clipping sentence when
   `Clipped` or `Omitted`, then `Candidate: <lesson> <rationale> [Turns a, b]` per
   lesson, `Possible preference: <preference> <rationale> [Turns a, b]` per
   preference, the no-candidate sentence `No project lessons or preference
   candidates found` when both lists are empty, and always the final line
   `Advisory only. No knowledge changed.`
7. Tests: `evidence_test.go` covers the eight-turn ceiling, the 8 KiB budget with
   multibyte text clipped on a rune boundary, newest-first selection reported in
   chronological order, interrupted/salvaged turns excluded, prior-generation and
   other-branch messages excluded, and a reflection entry never selected as
   evidence — one test function per behavior. `validate_test.go` covers a valid
   reply, an uncited item, a foreign citation, four lessons, malformed JSON, a
   non-JSON reply and a reply over `MaxResponseBytes`.

**Verify:** `scripts/test.sh quick ./internal/reflection` → all the listed tests
pass.

## Task 4: The tool-free provider call seam

**Goal:** One tool-free provider call exists on the agent runner and the runtime,
using the session's configured model with a bounded output-token request.

**Files:** `internal/agent/runner.go`, `internal/agent/runner_chatonce_test.go` (new),
`internal/app/turns.go`, `internal/app/turns_test.go`.

**Steps:**

1. `internal/agent/runner.go`: add `ChatOnce` beside `Chat` (line 3099) per
   **Contracts**. Body: copy `Chat`'s loop, but send
   `schema.ChatRequest{Model: r.Model, Messages: req.Messages, Stream: false, MaxTokens: req.MaxTokens, ResponseFormat: req.ResponseFormat}`
   with `Tools` unset and no working-state tail, keep the
   `ChatEventError`/`ChatEventInterrupted` failure rules, and assemble
   `Content` from deltas exactly as `Chat` does.
2. `internal/app/turns.go`: add `ReflectOnce` per **Contracts** beside
   `SuggestNextReply` (line 96) — read `runner := rt.Runner` under `rt.mu`, return
   `errors.New("reflection: no configured model")` when it is nil, else
   `runner.ChatOnce(ctx, req)`.
3. `internal/agent/runner_chatonce_test.go` (new):
   `TestChatOnceSendsNoTools` (a scripted provider captures the request: `Tools`
   is empty, `Stream` false, `MaxTokens` set, `Model` equals the runner's model,
   and the assembled text is the provider's deltas) and
   `TestChatOnceFailsOnStreamError`.
4. `internal/app/turns_test.go`: add `TestReflectOnceWithoutRunnerIsUnavailable`
   (a runtime with no runner returns an error and makes no call).

**Verify:** `scripts/test.sh quick ./internal/app -run 'ReflectOnce|Suggest'` →
passes; `CGO_ENABLED=1 go test ./internal/agent -run 'ChatOnce'` → passes.

## Task 5: The session's reflection run

**Goal:** `service.Session.Reflect` claims the session's run slot, snapshots
evidence, makes one bounded tool-free call, and commits one Reflection entry — or
reports busy, unavailable, stopped, timed out, stale or unsaved with no entry.

**Files:** `internal/acp/service/reflect.go` (new),
`internal/acp/service/service.go`, `internal/app/turns.go`,
`internal/acpwire/runs.go`, `internal/acp/service/reflect_test.go` (new).

**Steps:**

1. `internal/acpwire/runs.go`: add `RunReflect RunKind = "reflect"` to the
   `RunKind` const block (line 166).
2. `internal/acp/service/service.go`: add the `Reflect` field to `Deps` per
   **Contracts**.
3. `internal/app/turns.go`: in `bindTurnDeps` (line 171) add
   `d.Reflect = rt.ReflectOnce` beside `d.Runner = rt.TurnRunner`.
4. `internal/acp/service/reflect.go` (new): implement `Reflect` per **Contracts**:
   refuse `s.closed.Load()` with `errSessionClosed`; refuse when
   `s.state.DB() == nil` or `s.state.SessionID() == ""` with
   `&acpwire.Error{Code: acpwire.CodeNoDatabase, Message: "reflection needs persistent session transcripts"}`;
   refuse when `s.reflect == nil` with
   `&acpwire.Error{Code: acpwire.CodeNoRunner, Message: "reflection is unavailable: no configured model for this session"}`;
   capture `branch := s.state.LeafID()` and `gen := s.state.Generation()` before
   the call; run the work inside `s.runTurn(ctx, runSpec{kind: acpwire.RunReflect, detach: true, work: ...})`
   so the run slot is claimed, `Stop` cancels it, `session/close` ends it, a
   running turn or reflection refuses with `errTurnBusy` (`CodeBusy`), and a
   closing viewer does not cancel it; inside the work build the snapshot from
   `s.state.Messages()` with the session's recorded outcomes (read the turn audit
   rows through the session's DB loader, mapping a verification-shaped `shell.run`
   or `test.run` row with a zero error and an exit code of 0 to a passed outcome
   and any other exit code or error to an unrecorded one — a prose claim is never
   an outcome), build the request with `reflection.BuildRequest(route.Model, ev, false)`,
   call `s.reflect(context.WithTimeout(ctx, reflection.Deadline), req)`, reject a
   reply over `reflection.MaxResponseBytes`, validate with
   `reflection.Validate`, re-check `s.state.LeafID() == branch` and
   `s.state.Generation().ID == gen.ID` (stale otherwise; nothing committed), then
   commit with `s.state.AddReflection(reflection.Render(ev, lessons, prefs), candidate)`
   and return `acpwire.ReflectResult{Text: body}`. Any error path commits
   nothing, and `runTurn`'s busy release runs on every exit.
5. `reflect_test.go` (new): a `service.New(service.Deps{State: ..., Reflect: stub})`
   with a persisted test state and a stub that records its request and returns a
   fixed JSON reply. Tests: `TestReflectSavesOneCitedEntry` (one reflection
   message, `RoleSystem`, `ContentTypeReflection`, candidate JSON with the cited
   turns, `LeafID` at it); `TestReflectRefusesWhileTurnIsBusy` (a `turnSlot` is
   held → `CodeBusy`, stub not called, nothing appended);
   `TestReflectSavesNothingOnInvalidReply` (a reply citing a foreign turn →
   error, nothing appended); `TestReflectSavesNothingOnProviderFailure` and
   `TestReflectSavesNothingOnTimeout` (a stub that blocks until the context ends →
   error, nothing appended, and a later call succeeds);
   `TestReflectDiscardsStaleEvidence` (the stub appends a user message before
   returning → error, nothing appended); `TestReflectCommitsOneNoCandidateEntry`
   (an empty `lessons` array → one saved entry with the no-candidate sentence);
   `TestReflectMakesNoCallWithoutEvidence` (no completed turns → zero stub
   calls, nothing appended); `TestReflectNeedsPersistence` (no DB →
   `CodeNoDatabase`, zero calls); `TestReflectWithoutModelIsUnavailable` (nil
   `Deps.Reflect` → `CodeNoRunner`, nothing appended); `TestStopCancelsReflection`
   (`s.Stop` while the stub blocks → cancelled, nothing appended, and a later
   reflection runs).

**Verify:** `scripts/test.sh quick ./internal/acp/service -run 'Reflect|Stop'` →
all listed tests pass, and `scripts/test.sh quick ./internal/acp/service` passes.

## Task 6: The `session/reflect` wire method

**Goal:** `session/reflect` exists on the wire, is registered and mapped on both
sides, and is reachable by a container viewer.

**Files:** `internal/acpwire/endcalls.go`, `internal/acp/ending.go`,
`internal/acpclient/acpclient.go`, `internal/acpclient/methods.go`,
`internal/acpclient/rpc/reflect.go` (new), `web/bridge/contract/viewers.go`,
`internal/acp/ending_test.go`, `internal/acpclient/rpc/reflect_test.go` (new).

**Steps:**

1. `internal/acpwire/endcalls.go`: add `MethodReflect = "session/reflect"` and
   `ReflectResult` per **Contracts**.
2. `internal/acp/ending.go`: add `EndManager.Reflect` following `Postmortem`
   (lines 153-160): decode `acpwire.ControlParams` with
   `decodeParams(params, &p, acpwire.MethodReflect)`, resolve
   `sess, err := m.service(p.SessionID)`, return `sess.Reflect(ctx)`; register
   `srv.Handle(acpwire.MethodReflect, ends.Reflect)` inside `registerEnds`
   (line 396, beside `MethodPostmortem`).
3. `internal/acpclient/acpclient.go`: add `Reflect` to the `Session` interface
   before `Postmortem` (line 620) per **Contracts**, with the `// ACP:` line the
   method table reads.
4. `internal/acpclient/rpc/reflect.go` (new): `func (s *Session) Reflect(ctx context.Context) (acpwire.ReflectResult, error)`
   calling `s.conn.Call(ctx, acpwire.MethodReflect, acpwire.ControlParams{SessionID: s.id}, &result)`,
   following `rpc/ending.go:177-183`.
5. `internal/acpclient/methods.go`: add the `Reflect` row to `Methods` beside the
   `Postmortem` row (line 93).
6. `web/bridge/contract/viewers.go`: add `"session/reflect",` to
   `ContainerViewerMethods` in sorted order (between `"session/plans"` line 76 and
   `"session/postmortem"` line 78).
7. `internal/acp/ending_test.go`: add the `{"reflect", acpwire.MethodReflect}`
   row to the registration table (line 682) and a
   `TestReflectGoesThroughTheSessionService` case calling the method and asserting
   the service's result comes back.
8. `internal/acpclient/rpc/reflect_test.go` (new): the method sends a
   `ControlParams{SessionID: "s1"}` call on `session/reflect` and decodes the
   result, mirroring `rpc/ending_test.go:234-241`.

**Verify:** `scripts/test.sh quick ./internal/acp ./internal/acpclient/... ./web/bridge/contract/...`
→ the method-table and container-viewer tests pass, and
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent` reports no
change to the contract's types.

## Task 7: The `/reflect` command in the TUI and over the wire for Studio

**Goal:** `/reflect` is offered by TUI discovery and by Studio's command list,
dispatches to the session's reflection, refuses while busy with a clear note, and
its entry renders through the existing transcript rendering in both clients.

**Files:** `internal/commands/commands.go`,
`internal/app/tui/commands_dispatch.go`,
`internal/app/tui/commands_dispatch_test.go`, `internal/acp/service/commands.go`,
`internal/acp/service/commands_test.go` (new or extended).

**Steps:**

1. Read `BrowserManager.Command` (`internal/acp/browsers.go:62-73`) to confirm a
   marshal client's `session/command` reaches `service.Session.Command` (see
   **Assumption 4**); if it does not, move step 5's branch to
   `internal/acp/commands.go:158-172` and add `"reflect": true` to
   `headlessCommandNames` (`internal/acp/mcpauth.go:24`) with its implementation
   in `headlessCommands` (line 37), which is the same table `supportsHeadless`
   (line 45) guards. Either way the wire shape below is unchanged.
2. `internal/commands/commands.go`: add a row to the `commands` slice inside
   `RegisterAll`, following the `postmortem` row (line 876):
   `Name: "reflect"`, `Description: "Review recent completed turns for a durable lesson (advisory only)"`,
   `Group: groupWorkflow`, `TUIOnly: true`.
3. `internal/app/tui/commands_dispatch.go`: add a `"reflect"` entry to
   `tuiCommandEffects` (line 282), following `"review"` (line 514):
   ```go
   "reflect": func(m *Model, _ []string) (tea.Model, tea.Cmd) {
       if m.busy {
           m.refuseBusyCommand("/reflect", "a reflection")
           return m, nil
       }
       sess := m.sess
       return m.startSessionRun("Cannot start reflection", false, func(ctx context.Context) error {
           _, err := sess.Reflect(ctx)
           return err
       })
   },
   ```
   The failure sentence arrives through `handleCommandResult`
   (`internal/app/tui/model.go:7070-7081`), which notes the returned error's
text; no new transcript write is added.
4. `internal/app/tui/commands_dispatch_test.go`: add
   `TestReflectRefusesWhileBusy` (a busy model notes the busy refusal and makes no
   `Reflect` call, keeping the draft, like the `/review` case) and
   `TestReflectCallsTheSession` (a stub session records the call).
5. `internal/acp/service/commands.go`: add `serviceCommandNames` per
   **Contracts**. In `Commands` (line 26) set `out[i].Kind = acpwire.CommandKindHeadless`
   when `serviceCommandNames[strings.ToLower(c.Name)]`, mirroring
   `internal/acp/commands.go:220-223`. In `Command` (line 44) branch after the
   `s.cmds.Lookup` succeeds and before the `cmd.Handler == nil` return: when
   `serviceCommandNames[name]`, call `res, err := s.Reflect(ctx)` and return
   `acpwire.CommandResult{Text: res.Text}, err`.
6. `internal/acp/service/commands_test.go`: add
   `TestReflectIsListedAsHeadlessAndRuns` (the list reports `/reflect` with kind
   `headless` and a handler, and `Command("reflect", nil)` runs the stub's
   reflection and returns its text).

**Verify:** `scripts/test.sh quick ./internal/commands ./internal/app/tui ./internal/acp/service`
→ passes, including the new `Reflect` tests and the existing command-list and
busy-command tests (`internal/app/tui/commands_dispatch_test.go`,
`internal/app/tui/model_test.go:2803`).

## Task 8: Full verification

**Goal:** the whole repository builds and the affected suites pass.

**Files:** none (verification only).

**Verify:**

1. `gofmt -l .` → prints nothing.
2. `CGO_ENABLED=1 go build ./cmd/marshal` → succeeds.
3. `go vet ./...` → clean.
4. `scripts/test.sh quick` → passes (includes the new packages and the method
   tables `internal/acp`, `internal/acpclient`, `web/bridge`).
5. `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent` →
   passes (no contract type changed).

**Integration notes:** Task 8 runs once after Task 7; a failure in
`scripts/test.sh quick` is fixed in the task that caused it, not waived. The
Studio client needs no Dart change for this milestone: the Reflection entry is a
`role: 'system'` transcript message, which `app/lib/src/ui/thread/transcript.dart`
already draws as a `Notice` (`_body`, lines 1554-1564), and `/reflect` reaches
Studio as a `headless` command through the session's command surface. If the
`app` suite is run, `cd app && flutter test` is expected to pass unchanged.

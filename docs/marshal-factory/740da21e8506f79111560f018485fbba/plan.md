# ML-05: Recent and archived conversation recall — implementation plan

Date: 2026-12-21
Status: ready for review; not executed.
Base: `66222e4bc` (`main`, Marshal Learning Phase 1 specs and milestone tracker).
Specification: [ml-05-recent-archived-recall-spec.md](../ml-05-recent-archived-recall-spec.md) (approved).
Milestones: [milestones.md](../milestones.md).
Authoring workflow: `internal/skills/builtin/marshal-writing-plans.md`, `internal/skills/builtin/work-decomposition.md`.

**Goal:** a person searches the active project's live transcripts and archived
generations for a literal phrase, inspects a match with its eligible neighbours,
and quotes selected turns — with citations — into the unsent draft of the current
session, in both the TUI (`/recall`) and Studio, over one service-side ACP method.

**How this plan is written.** No prototype was built. Contracts holds real
declarations; every other step states its decision in prose, with verified anchors
(`file:line` at `66222e4bc`). "As `X` does" means `X` exists and is the model.

**Non-goals (from the spec):** no FTS operators or query syntax; no LLM or embedding
call in search, ranking, inspection or quoting; no cross-project, cross-host or
fleet search; no date/session filters; no automatic insertion into model context;
no agent-callable recall tool (`internal/tools/native/recall.go` stays as it is);
no new memory, skill, preference or active-knowledge record; no client reads of
SQLite or the search index.

**Assumptions:**

- `generation_turns_fts` is a contentless FTS5 table (`internal/db/migrations.go:219`)
  searched by `SearchArchivedTurns` (`internal/db/generations_search.go:23`), which
  wraps the query with `ftsPhrase` (`internal/db/generations_search.go:117`) — double
  quotes around the query, `"` doubled. Recall reuses that same quoting for its
  phrase; it does not re-derive it and exposes no FTS syntax.
- Live messages are the `messages` rows (`internal/db/migrations.go:46`: `session_id`,
  `role`, `content`, `content_type`, `created_at`, `final`), persisted per project
  session and never deleted by rollover. Archived turns are `generation_turns` rows
  (`internal/db/migrations.go:208`) under `session_generations`
  (`internal/db/migrations.go:197`), written by `rollover.Controller.Archive`
  (`internal/rollover/controller.go:111`). A message therefore can exist in both, which
  is why dedup is explicit (Contracts, `recall.Dedupe`).
- The session service reaches the project database and identity through its own
  fields: `s.state.DB()` (`internal/app/session/session.go:1793`), `s.projectID`
  (`internal/acp/service/service.go:226`, used as `s.projectID` in
  `internal/acp/service/history.go:15`), `s.state.SessionID()`
  (`internal/app/session/session.go:1138`), and `s.state.Messages()`
  (`internal/app/session/messages.go:479`).
- ACP handlers are registered with `srv.Handle(name, handler)` (`internal/acp/server.go:92`),
  through per-group registration functions such as `registerTranscript`
  (`internal/acp/sheet.go:348`) and `registerBrowsers` (`internal/acp/browsers.go:532`),
  wired in `registerHandlers` (`internal/acp/host.go:655`, the browser manager block at
  `internal/acp/host.go:1123`-`1138`).
- `acpclient.Methods` (`internal/acpclient/methods.go:19`) is kept in step with the
  interfaces by `TestMethodTableCoversTheInterfaces`
  (`internal/acpclient/methods_test.go:23`) and with the server by
  `TestACPClientMethodTableMatchesTheServer` (`internal/acp/acpclient_methods_test.go:13`).
- The rpc client calls a method with `s.conn.Call(ctx, acpwire.MethodX, params, &result)`
  (as `internal/acpclient/rpc/browsers.go:60`-`67` does).
- The Studio reaches the agent only through `BridgeClient` (`app/lib/src/client/bridge_client.dart:17`)
  routes (`/api/sessions/{id}/stack` at `:1440`), whose server side calls the child
  through `Registry` (`web/bridge/registry.go:1176` `Stack`), and it keeps its wire
  types in `web/bridge/contract` (stdlib only; `TestWebIsStdlibOnly`,
  `web/bridge/boundary_test.go`). The Dart mirror `app/lib/src/client/contract.g.dart`
  is regenerated with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
- The TUI composer is `m.input` (`Value()`/`SetValue()`; `internal/app/tui/model.go:6942`
  dispatch, `m.input.SetValue` in `internal/app/tui/commands_dispatch.go:151`); a
  command opens a modal panel through `m.dock.Open(p)` (`internal/app/tui/model.go:7313`)
  with a type implementing `dock.Panel` (`internal/app/tui/dock/dock.go:32`).
  TUI-only command effects live in `tuiCommandEffects`
  (`internal/app/tui/commands_dispatch.go:282`); slash commands are declared in
  `RegisterAll` (`internal/commands/commands.go:51`).
- The Studio draft is `ThreadViewState.draft` (`app/lib/src/model/thread_view_state.dart:804`
  getter, `:806` setter). Studio UI is built from the kit (`app/lib/src/ui/kit/kit.dart`)
  and `app/lib/src/ui/tokens.dart` only (`docs/studio-flutter/design-system.md`);
  screens are registered with fixtures in `app/test/support/screens.dart`.

**Decisions this plan pins (beyond restating the spec):**

1. **The query is one literal adjacent phrase**, trimmed; empty or whitespace-only
   makes no service call. Matching is case-insensitive on the string itself
   (`recall.FindPhrase`); archived candidates come from the existing FTS5 phrase
   search (reusing `ftsPhrase`), live turns from a literal `LIKE` over the same
   phrase. Neither path interprets query syntax. No model or embedding call exists
   on any of these paths.
2. **Eligibility.** Live: `role = 'user'` with `content_type = 'plain'` and non-blank
   content, or `role = 'assistant'` with `final = 1`, `content_type = 'plain'` and
   non-blank content — the same rule `Session.Messages` applies
   (`internal/acp/service/history.go:34`). Archived: `role = 'user'`; and an
   `assistant` turn that is the last `assistant` turn with an empty `tool_calls`
   before the next `user` turn of the same generation (the final answer of that
   turn segment). Tool, narration and non-final assistant turns, including tool-call
   assistant messages, are never eligible for results, neighbours or quote.
3. **Live and archived join.** Each eligible turn carries a canonical identity
   (`RecallRef`): live by `(sessionId, messageId, role)`, archived by
   `(sessionId, generationId, turnSeq, role)`. A turn that exists in both is one
   result: `recall.Dedupe` pairs them per session and role by content hash and
   occurrence ordinal in the session, keeping the archived identity (it survives
   rollover) and preferring live when both exist. A genuine repeated phrase in two
   distinct turns keeps two occurrences.
4. **Ordering and paging.** Score is the number of case-insensitive occurrences of
   the phrase in the turn; higher first, then newest `createdAt`, then a stable
   identity tiebreak. A page is 10 hits (`recall.PageSize`); the cursor is opaque
   (the last hit's score, timestamp and identity, base64url JSON), and the next page
   holds only hits strictly after it, so the query and ordering are stable across
   pages even if the corpus changes.
5. **Partial search.** The service searches both corpora and reports which ones it
   could not read in `Unavailable` (`"live"`, `"archived"`). One unavailable corpus
   returns the other's hits with the warning; both unavailable is an error, never an
   empty result; a readable corpus with no hits is the ordinary empty state naming
   the active-project scope.
6. **Inspection is re-read, not cached.** `session/recall_context` resolves the
   `RecallRef` against the project's stored turns each call; a source that is gone or
   no longer accessible is refused (`recall.ErrSourceUnavailable`), never replaced.
   One preceding and one following eligible turn are returned when available,
   never across session or generation boundaries; load-more returns 5 more eligible
   turns (`recall.ChunkSize`) on the requested side.
7. **Quoting is composed server-side.** `session/recall_quote` takes the selected
   refs in selection order and the client's existing draft text, re-resolves every
   ref (the same eligibility and access checks as inspection), and returns the
   whole new draft text: existing draft, then the quoted block appended after a
   blank line, each turn preceded by a visible citation line (`recall.Citation`).
   The quoted text (citations excluded) is capped at 8 KiB (`recall.QuoteMax`); the
   turn that crosses the cap is cut at a rune boundary with a visible marker, and
   later selected turns are counted in `Omitted` and named in the marker line. If
   any ref is unavailable or the draft has no room, the call fails and the client
   leaves the draft unchanged. Quoting never sends.
8. **View state is the client's, for one session.** The TUI keeps the recall panel
   state on `Model` keyed by the session ID: a reconnect of the same session keeps
   query, page position, inspection state and selection; `/new` or attaching another
   session starts fresh. Studio keeps its recall panel state on the thread screen's
   state in the same way. No rerun of a search is needed to restore it.
9. **Busy sessions.** Search, context and quote touch no runner state: they are
   read-only calls over the service, allowed during a turn; the quote applies only
   to the unsent composer.

**Execution:** branch from `main` (`git switch -c ml-05-recall`), run tasks in
order, run each task's Verify, `gofmt -w` every Go file a task touches, stage
explicit paths, and commit `ml-05-recall: task N — <title>`. No task pushes.

---

## Contracts

### Wire types — `internal/acpwire/recall.go` (new)

```go
package acpwire

// The recall methods (ML-05).
const (
	MethodRecall        = "session/recall"
	MethodRecallContext = "session/recall_context"
	MethodRecallQuote   = "session/recall_quote"
)

// RecallRef names one eligible turn canonically. Live turns set MessageID and
// Live; archived turns set GenerationID and GenerationSeq. CreatedAt is RFC3339.
type RecallRef struct {
	SessionID     string `json:"sessionId"`
	GenerationID  string `json:"generationId,omitempty"`
	GenerationSeq int    `json:"generationSeq,omitempty"`
	TurnSeq       int    `json:"turnSeq"`
	MessageID     int64  `json:"messageId,omitempty"`
	Role          string `json:"role"`
	CreatedAt     string `json:"createdAt"`
	Live          bool   `json:"live,omitempty"`
}

// RecallSnippet is the bounded snippet around a match: OmittedBefore and
// OmittedAfter mark ellipsis the server inserted rather than text it sent.
type RecallSnippet struct {
	Before        string `json:"before,omitempty"`
	Match         string `json:"match"`
	After         string `json:"after,omitempty"`
	OmittedBefore bool   `json:"omittedBefore,omitempty"`
	OmittedAfter  bool   `json:"omittedAfter,omitempty"`
}

// RecallHit is one result: its canonical ref, its snippet and its score.
type RecallHit struct {
	Ref     RecallRef     `json:"ref"`
	Snippet RecallSnippet `json:"snippet"`
	Score   int           `json:"score"`
}

// RecallParams is session/recall's params. An empty or whitespace-only Query
// is refused by the server; Cursor is a previous result's NextCursor.
type RecallParams struct {
	SessionID string `json:"sessionId"`
	Query     string `json:"query"`
	Cursor    string `json:"cursor,omitempty"`
}

// RecallResult is session/recall's result. Unavailable names each corpus the
// server could not read ("live", "archived"); NextCursor is empty when no
// further page exists.
type RecallResult struct {
	Hits        []RecallHit `json:"hits,omitempty"`
	NextCursor  string      `json:"nextCursor,omitempty"`
	Unavailable []string    `json:"unavailable,omitempty"`
	Total       int         `json:"total"`
}

// RecallContextParams is session/recall_context's params. With LoadMore set
// ("before" or "after") the call returns the next five eligible turns on that
// side of the already-shown range instead of re-centring on Ref.
type RecallContextParams struct {
	SessionID string    `json:"sessionId"`
	Ref       RecallRef `json:"ref"`
	LoadMore  string    `json:"loadMore,omitempty"`
}

// RecallTurn is one inspected eligible turn, Matched for the result's own turn.
type RecallTurn struct {
	Ref     RecallRef `json:"ref"`
	Content string    `json:"content"`
	Matched bool      `json:"matched,omitempty"`
}

// RecallContext is session/recall_context's result: the matching turn and its
// neighbours within the same session and generation.
type RecallContext struct {
	Ref        RecallRef    `json:"ref"`
	Turns      []RecallTurn `json:"turns,omitempty"`
	MoreBefore bool         `json:"moreBefore,omitempty"`
	MoreAfter  bool         `json:"moreAfter,omitempty"`
}

// RecallQuoteParams is session/recall_quote's params: selected turns in the
// user's selection order, and the client's current unsent draft.
type RecallQuoteParams struct {
	SessionID     string      `json:"sessionId"`
	Refs          []RecallRef `json:"refs"`
	ExistingDraft string      `json:"existingDraft"`
}

// RecallQuoteResult is session/recall_quote's result: the whole new draft text
// (existing draft plus the appended quote), whether the cap cut the quote, and
// how many selected turns were left out after the cut.
type RecallQuoteResult struct {
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
	Omitted   int    `json:"omitted,omitempty"`
}
```

### Pure recall rules — `internal/recall/recall.go` (new)

```go
package recall

import (
	"errors"
	"time"
)

const (
	PageSize      = 10
	ChunkSize     = 5
	SnippetMax    = 500
	QuoteMax      = 8 * 1024
	QuoteTruncatedMarker = "[quote truncated at 8 KiB]"
)

var (
	ErrSourceUnavailable = errors.New("recall: the source is no longer available")
	ErrNoRoom            = errors.New("recall: the draft has no room for a quote")
	ErrEmptyQuery        = errors.New("recall: the query is empty")
)

// Turn is one corpus turn before ranking.
type Turn struct {
	SessionID     string
	GenerationID  string
	GenerationSeq int
	TurnSeq       int
	MessageID     int64
	Role          string
	Content       string
	CreatedAt     time.Time
	Live          bool
}

// FindPhrase finds the first case-insensitive occurrence of phrase in content
// and counts all occurrences. ok is false when phrase does not occur.
func FindPhrase(content, phrase string) (start, end, count int, ok bool)

// Snippet returns up to SnippetMax runes of content around the first match,
// with OmittedBefore/OmittedAfter set when it cut text from either side.
func Snippet(content, phrase string) (snippetParts, ok bool)

// snippetParts is Snippet's return: the text before, the matched phrase and the
// text after, each ready to be encoded as acpwire.RecallSnippet.
type snippetParts struct {
	Before, Match, After   string
	OmittedBefore, OmittedAfter bool
}

// Score is the number of case-insensitive occurrences of phrase in content.
func Score(content, phrase string) int

// Rank orders turns by Score descending, then CreatedAt newest first, then
// SessionID, GenerationSeq, TurnSeq and MessageID ascending.
func Rank(turns []Turn, phrase string) []Turn

// Dedupe collapses live and archived copies of one turn. Within a session and
// role, turns of both corpora are grouped by content and ordered oldest first;
// the k-th live and the k-th archived copy of the same content are one turn,
// kept with the archived identity (Live=false). Distinct turns are never merged.
func Dedupe(live, archived []Turn) []Turn

// Cursor encodes the position after turn in a ranked page; After returns the
// turns strictly after that cursor, in the same order.
func Cursor(ranked []Turn, page []Turn) string
func After(ranked []Turn, cursor string) []Turn

// Citation is the visible citation line for a quoted turn.
func Citation(t Turn) string

// Quote appends selected turns to existingDraft after a blank line, each with
// its Citation line. At most QuoteMax bytes of turn text are quoted (citations
// excluded); the crossing turn is cut at a rune boundary with
// QuoteTruncatedMarker, and omitted counts the selected turns left out.
// ErrNoRoom is returned when existingDraft leaves no room for any turn text;
// ErrSourceUnavailable is returned when a selected turn has blank content.
func Quote(selected []Turn, existingDraft string) (text string, truncated bool, omitted int, err error)
```

### Database helpers — `internal/db/recall.go` (new)

```go
package db

// RecallLiveTurn is one eligible live message of a project session.
type RecallLiveTurn struct {
	SessionID string
	MessageID int64
	Role      string
	Content   string
	CreatedAt time.Time
}

// RecallArchivedHit is one eligible archived turn with its generation facts.
type RecallArchivedHit struct {
	SessionID     string
	GenerationID  string
	GenerationSeq int
	TurnSeq       int
	Role          string
	Content       string
	CreatedAt     time.Time
}

// RecallProjectSessionIDs lists every session ID of a project.
func (db *DB) RecallProjectSessionIDs(projectID int64) ([]string, error)

// RecallLiveTurns returns the project's eligible live messages (user plain
// non-blank, assistant final plain non-blank), oldest first.
func (db *DB) RecallLiveTurns(projectID int64) ([]RecallLiveTurn, error)

// RecallArchivedPhrase returns archived turns of the project's sessions whose
// content contains phrase, using generation_turns_fts MATCH ftsPhrase(phrase)
// (the existing literal-phrase quoting). limit <= 0 means 200.
func (db *DB) RecallArchivedPhrase(projectID int64, phrase string, limit int) ([]RecallArchivedHit, error)

// RecallGenerationTurns returns one archived generation's turns in turn_seq
// order (resolving blob-backed content), read to decide eligibility and
// neighbours.
func (db *DB) RecallGenerationTurns(generationID string) ([]ArchivedTurn, error)
```

### Service — `internal/acp/service/recall.go` (new)

```go
package service

// Recall searches the active project's live transcripts and archived generations
// for one literal phrase. It never calls a model or embedding. When one corpus
// is unreadable it returns the other's hits and the unreadable corpus's name;
// when neither is readable it returns an error.
func (s *Session) Recall(ctx context.Context, query, cursor string) (acpwire.RecallResult, error)

// RecallContext returns the matching turn with one eligible preceding and
// following turn of the same session and generation, or five more with
// loadMore ("before" or "after"). A source that no longer resolves is refused
// with recall.ErrSourceUnavailable.
func (s *Session) RecallContext(ctx context.Context, ref acpwire.RecallRef, loadMore string) (acpwire.RecallContext, error)

// RecallQuote re-resolves every ref and returns the client's existing draft
// with the cited quote appended, capped at recall.QuoteMax bytes of turn text.
func (s *Session) RecallQuote(ctx context.Context, refs []acpwire.RecallRef, existingDraft string) (acpwire.RecallQuoteResult, error)

// recallEligibleArchived turns a generation's archived turns into candidates:
// user turns, and the last assistant turn with an empty tool_calls before the
// next user turn. Its neighbours are the same rule applied to the same turns.
func recallEligibleArchived(sessionID string, genSeq int, turns []db.ArchivedTurn) []acpwire.RecallTurn
```

### ACP handlers — `internal/acp/recall.go` (new)

```go
package acp

// registerRecall registers session/recall, session/recall_context and
// session/recall_quote on srv, each served by the session's service.
func registerRecall(srv *Server, lookup func(sessionID string) (*service.Session, bool))
```

### Client seam — `internal/acpclient/acpclient.go`, `methods.go`, `rpc/recall.go`

```go
// added to the Session interface, each with an "ACP:" doc line:
Recall(ctx context.Context, query, cursor string) (acpwire.RecallResult, error)
RecallContext(ctx context.Context, ref acpwire.RecallRef, loadMore string) (acpwire.RecallContext, error)
RecallQuote(ctx context.Context, refs []acpwire.RecallRef, existingDraft string) (acpwire.RecallQuoteResult, error)

// rows added to acpclient.Methods:
{Iface: "Session", Name: "Recall", ACP: "session/recall", Exists: true}
{Iface: "Session", Name: "RecallContext", ACP: "session/recall_context", Exists: true}
{Iface: "Session", Name: "RecallQuote", ACP: "session/recall_quote", Exists: true}
```

### Bridge — contract, registry, HTTP routes, Dart client

```go
// web/bridge/contract/recall.go (new; mirrors internal/acpwire/recall.go's JSON)
type RecallRef struct {
	SessionID     string `json:"sessionId"`
	GenerationID  string `json:"generationId,omitempty"`
	GenerationSeq int    `json:"generationSeq,omitempty"`
	TurnSeq       int    `json:"turnSeq"`
	MessageID     int64  `json:"messageId,omitempty"`
	Role          string `json:"role"`
	CreatedAt     string `json:"createdAt"`
	Live          bool   `json:"live,omitempty"`
}
type RecallSnippet struct {
	Before        string `json:"before,omitempty"`
	Match         string `json:"match"`
	After         string `json:"after,omitempty"`
	OmittedBefore bool   `json:"omittedBefore,omitempty"`
	OmittedAfter  bool   `json:"omittedAfter,omitempty"`
}
type RecallHit struct {
	Ref     RecallRef     `json:"ref"`
	Snippet RecallSnippet `json:"snippet"`
	Score   int           `json:"score"`
}
type RecallResponse struct {
	Hits        []RecallHit `json:"hits,omitempty"`
	NextCursor  string      `json:"nextCursor,omitempty"`
	Unavailable []string    `json:"unavailable,omitempty"`
	Total       int         `json:"total"`
}
type RecallContextRequest struct {
	Ref      RecallRef `json:"ref"`
	LoadMore string    `json:"loadMore,omitempty"`
}
type RecallTurn struct {
	Ref     RecallRef `json:"ref"`
	Content string    `json:"content"`
	Matched bool      `json:"matched,omitempty"`
}
type RecallContextResponse struct {
	Ref        RecallRef    `json:"ref"`
	Turns      []RecallTurn `json:"turns,omitempty"`
	MoreBefore bool         `json:"moreBefore,omitempty"`
	MoreAfter  bool         `json:"moreAfter,omitempty"`
}
type RecallQuoteRequest struct {
	Refs          []RecallRef `json:"refs"`
	ExistingDraft string      `json:"existingDraft"`
}
type RecallQuoteResponse struct {
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
	Omitted   int    `json:"omitted,omitempty"`
}

// web/bridge/registry.go
func (r *Registry) Recall(ctx context.Context, id, query, cursor string) (json.RawMessage, error)
func (r *Registry) RecallContext(ctx context.Context, id string, body json.RawMessage) (json.RawMessage, error)
func (r *Registry) RecallQuote(ctx context.Context, id string, body json.RawMessage) (json.RawMessage, error)

// routes registered in web/bridge/http.go:
//   GET  /api/sessions/{id}/recall?q=&cursor=   -> s.sessionRecall
//   POST /api/sessions/{id}/recall/context      -> s.sessionRecallContext
//   POST /api/sessions/{id}/recall/quote        -> s.sessionRecallQuote

// app/lib/src/client/bridge_client.dart (mirrors the generated contract):
//   Future<RecallResponse> recall(String sessionId, {String query = '', String? cursor})
//   Future<RecallContextResponse> recallContext(String sessionId, RecallRef ref, {String? loadMore})
//   Future<RecallQuoteResponse> recallQuote(String sessionId, List<RecallRef> refs, String existingDraft)
```

### TUI panel — `internal/app/tui/recall/recall.go` (new)

```go
package recall

// Model is the Recall panel: a query field, the result list, the inspection
// view and the selection. It renders only and reaches history through the
// acpclient.Session seam.
type Model struct { /* unexported fields */ }

// New builds the panel for one session. apply writes the unsent composer and
// reports the error it returned, if any.
func New(sess acpclient.Session, apply func(text string) error) *Model

// SetSession binds the panel to a session. The same session keeps every piece
// of view state (query, page, inspection, selection); a different session
// resets it.
func (m *Model) SetSession(sess acpclient.Session)

func (m *Model) Init() tea.Cmd
func (m *Model) Update(msg tea.Msg) tea.Cmd
func (m *Model) View(maxW, maxH int) string
func (m *Model) Sizing() dock.Sizing
```

---

## Task 1: Wire types for the recall methods

**Goal:** `internal/acpwire` declares the three recall method names and their
params/results, with JSON pinned by a test.

**Files:** `internal/acpwire/recall.go` (new), `internal/acpwire/recall_test.go` (new).

**Steps:**
1. Create `internal/acpwire/recall.go` with the declarations in Contracts (imports:
none beyond stdlib; wire types import only the standard library, enforced by
`TestWireImportsOnlyTheStandardLibrary`). Every field carries the `json` tag shown.
2. Create `internal/acpwire/recall_test.go` with:
   - `TestRecallRefJSON` — marshals a live ref and an archived ref and compares
     with their literal JSON (live omits `generationId`/`generationSeq` and sets
     `messageId` and `live`; archived omits `messageId` and `live`).
   - `TestRecallResultJSON` — a result with one hit, `nextCursor`, `unavailable`
     and `total` marshals with those keys; an empty result marshals `{"total":0}`.
   - `TestRecallQuoteResultJSON` — a truncated quote marshals `text`, `truncated`
     and `omitted`.

**Verify:** `go test ./internal/acpwire/...` — all tests pass, including
`TestWireFieldsFollowTheRules` and `TestWireImportsOnlyTheStandardLibrary`.

---

## Task 2: Pure recall rules

**Goal:** `internal/recall` implements phrase match, scoring, ranking, dedup,
snippets, cursors and quote composition as deterministic pure functions.

**Files:** `internal/recall/recall.go` (new), `internal/recall/recall_test.go` (new).

**Steps:**
1. Create `internal/recall/recall.go` with the declarations in Contracts. Note:
   - `FindPhrase` lowercases both sides (runes, not bytes), returns rune offsets
     and the total occurrence count; an empty phrase returns `ok=false`.
   - `Snippet` centres a `SnippetMax`-rune window on the first match (at most 250
     runes before it), trims to rune boundaries, and sets `OmittedBefore` when
     the window starts after rune 0 and `OmittedAfter` when it ends before the last
     rune. `Match` is the content's own text, not the query's casing.
   - `Rank` scores with `Score` and sorts Score desc, CreatedAt desc (after
     `UTC()`), then SessionID, GenerationSeq, TurnSeq, MessageID asc.
   - `Dedupe` groups by (SessionID, Role, Content, UTC CreatedAt truncation not
     used) and pairs the k-th live with the k-th archived copy of that content in
     oldest-first order, keeping the archived identity; unmatched live turns stay
     live. Sort the input by `CreatedAt` then archive/live order before pairing so
     the result is deterministic for any input order.
   - `Cursor`/`After` encode the last page hit's score, `CreatedAt` UnixNano and
     identity as base64url JSON and select strictly-after entries; an unparseable
     cursor returns the whole ranked list.
   - `Citation` returns `"[session <SessionID> · generation <GenerationSeq> · turn <TurnSeq> · <Role>]"`
     for archived and `"[session <SessionID> · live turn <MessageID> · <Role>]"` for
     live.
   - `Quote` returns `ErrSourceUnavailable` for a selected turn with blank content,
     `ErrNoRoom` when `len(existingDraft) + separator` leaves no byte for turn
     text, appends the citation line before each turn, appends turns in selection
     order, counts only turn text against `QuoteMax`, cuts the crossing turn at a
     rune boundary, appends `QuoteTruncatedMarker` and sets `truncated`/`omitted`.
2. Create `internal/recall/recall_test.go` with:
   - `TestFindPhraseLiteral` — `daemon reconnect` matches only the adjacent phrase,
     case-insensitively; `daemon AND reconnect` finds no `daemon reconnect`.
   - `TestRankScoreThenNewest` — two occurrences outranks one; equal scores are
     newest first; the identity tiebreak makes the order stable.
   - `TestSnippetBoundedAndMarked` — a 2000-rune turn yields at most 500 runes;
     the match at the end sets `OmittedBefore`, at the start `OmittedAfter`, a
     short turn neither.
   - `TestDedupePairsLiveAndArchive` — one turn in both corpora yields one entry
     with the archived identity; a content repeated twice in both corpora yields two
     entries; an order-permuted input yields the same output.
   - `TestCursorPaginationStable` — pages of 10 over 25 hits cover all 25 once;
     inserting a newer hit after page 1 does not repeat or skip a page-1 hit.
   - `TestQuoteAppendsAndCites` — quote over an existing draft keeps it, appends
     each selected turn in selection order with its citation, and never drops
     existing text.
   - `TestQuoteCapTruncatesVisibly` — a selected turn over 8 KiB is cut at a rune
     boundary with the marker and `omitted` counts later selections; citations do
     not count against the cap; an 8 KiB draft returns `ErrNoRoom`.

**Verify:** `go test ./internal/recall/...` — all tests pass.

---

## Task 3: Database helpers for the recall corpora

**Goal:** `internal/db` can list a project's sessions, its eligible live
messages, its archived phrase matches, and one generation's turns.

**Files:** `internal/db/recall.go` (new), `internal/db/recall_test.go` (new).

**Steps:**
1. Create `internal/db/recall.go` with the declarations in Contracts. Anchors
   and details:
   - `RecallProjectSessionIDs`: `SELECT id FROM agent_sessions WHERE project_id = ? ORDER BY started_at ASC, id ASC`.
   - `RecallLiveTurns`: join `messages m JOIN agent_sessions s ON s.id = m.session_id`
     `WHERE s.project_id = ? AND trim(m.content) <> '' AND COALESCE(m.content_type,'') = 'plain'`
     `AND ((m.role = 'user') OR (m.role = 'assistant' AND m.final = 1))` ordered by
     `m.created_at ASC, m.id ASC`; parse `created_at` as RFC3339 like
     `TurnsForGeneration` does (`internal/db/generations.go:157`).
   - `RecallArchivedPhrase`: reuse `ftsPhrase` (`internal/db/generations_search.go:117`),
     query `SELECT t.turn_seq, t.role, t.content, t.content_blob_hash, t.created_at,
     g.generation_id, g.seq, g.session_id FROM generation_turns_fts f JOIN generation_turns t
     ON t.id = f.rowid JOIN session_generations g ON g.generation_id = t.generation_id
     JOIN agent_sessions s ON s.id = g.session_id WHERE generation_turns_fts MATCH ?
     AND s.project_id = ? ORDER BY g.started_at DESC, t.turn_seq ASC LIMIT ?` and
     resolve `content_blob_hash` with `db.GetBlob` exactly as
     `SearchArchivedTurns` does (`internal/db/generations_search.go:60`-`95`); rows are
     read fully and closed before `GetBlob`.
   - `RecallGenerationTurns`: `TurnsForGeneration`'s query is already the needed
     read; call it rather than duplicating SQL.
2. Create `internal/db/recall_test.go` that opens a temp DB as
   `internal/db/generations_search_test.go` does and asserts:
   - `TestRecallLiveTurnsEligible` — a user plain turn and a final assistant plain
     turn are returned; narration, tool role, blank content and non-final assistant
     are not.
   - `TestRecallArchivedPhraseLiteral` — `ArchiveTurns` then a phrase finds the
     turn; a query with `AND`/`OR`/`*` matches only that literal text and never
     errors; a blob-backed turn (over `blobThreshold`) is resolved.
   - `TestRecallProjectSessions` — a second project's session and its turns are
     never returned for the first project.

**Verify:** `go test ./internal/db/... -run Recall` — the three tests pass.

---

## Task 4: Service-side recall

**Goal:** the session service searches both corpora, dedups, pages, inspects with
bounded neighbours, and quotes — with no model call.

**Files:** `internal/acp/service/recall.go` (new), `internal/acp/service/recall_test.go` (new).

**Steps:**
1. Create `internal/acp/service/recall.go` with the declarations in Contracts.
   Behaviour, as decided above:
   - `Recall`: trim the query; blank returns `recall.ErrEmptyQuery`. Read
     `database := s.state.DB()`; when nil or `s.projectID == 0`, both corpora are
     unavailable and the call returns an error naming them. Read live through
     `RecallLiveTurns(s.projectID)` and archived through `RecallArchivedPhrase(s.projectID, query, 200)`
     plus `RecallGenerationTurns` per generation that matched, to apply
     `recallEligibleArchived`. A failing read of either corpus appends its name to
     `unavailable`; when both fail, return an error. Convert to `recall.Turn`, call
     `Dedupe`, then `Rank`; slice the page from `recall.After` (cursor) or the top
     (`recall.PageSize`); build snippets with `recall.Snippet`; `Total` is the
     ranked count; `NextCursor` is `recall.Cursor` when hits remain.
     `recallEligibleArchived` keeps `role user` turns and, per segment between
     user turns, the last assistant turn whose `ToolCalls` is empty with non-blank
     content.
   - `RecallContext`: resolve the ref in the same corpus (live by
     `state.Messages()` matched on `MessageID` and eligibility; archived by
     `RecallGenerationTurns(GenerationID)` with `recallEligibleArchived`). No match
     → `recall.ErrSourceUnavailable`. Without `LoadMore` return the match with one
     eligible turn before and after from the same list (never across session or
     generation). With `LoadMore` return the next 5 eligible turns before/after the
     ref. `MoreBefore`/`MoreAfter` report whether more eligible turns exist on
     that side.
   - `RecallQuote`: for each ref in order re-resolve with the same code path as
     `RecallContext` (archived: eligible and present; live: eligible and present),
     collect `[]recall.Turn`, call `recall.Quote(turns, existingDraft)` and map
     errors to themselves (`recall.ErrSourceUnavailable`, `recall.ErrNoRoom`).
2. Create `internal/acp/service/recall_test.go` (fixtures as
   `internal/acp/service/history_test.go:22` builds: `GetOrCreateProject`,
   `CreateSession`, `New(Deps{State, ProjectID})`, and `ArchiveTurns` for archived
   ones):
   - `TestRecallSearchesLiveAndArchiveOnce` — one phrase in a live message and its
     archived copy returns one hit with the archived ref; a phrase only in archive
     and only in live each return their hit.
   - `TestRecallEligibility` — narration, a tool-call assistant turn, a non-final
     assistant message and a tool role never appear in hits, context or quote.
   - `TestRecallRankAndPage` — a two-occurrence turn precedes a one-occurrence
     turn; equal scores newest first; 25 hits page 10/10/5 with a stable cursor.
   - `TestRecallPartialCorpora` — with the live read forced to fail the archived
     hits return with `unavailable: ["live"]`; with both failing the call errors.
   - `TestRecallEmptyQueryMakesNoCall` — a blank query returns
     `ErrEmptyQuery` and reads nothing.
   - `TestRecallContextBounds` — one before and one after when available, never
     across a generation boundary; `LoadMore` returns 5 and sets the side flags.
   - `TestRecallStaleSourceRefused` — deleting the session (or a ref with a
     guessed turn of another project's session) returns
     `recall.ErrSourceUnavailable` for context and quote.
   - `TestRecallQuoteAppendsCitesAndCaps` — existing draft kept, citations per
     turn, 8 KiB cap with `truncated`/`omitted`, `ErrNoRoom` for a full draft.
   - `TestRecallMakesNoModelCall` — build the service with no provider wired and
     run search, context and quote: they succeed.

**Verify:** `go test ./internal/acp/service/... -run Recall` — all eight tests pass.

---

## Task 5: ACP server handlers

**Goal:** a marshal client's `session/recall*` calls reach the session's service.

**Files:** `internal/acp/recall.go` (new), `internal/acp/host.go` (wiring in
`registerHandlers`), `internal/acp/recall_test.go` (new).

**Steps:**
1. Create `internal/acp/recall.go`: `registerRecall(srv, lookup)` registers the
   three methods with `srv.Handle`, each decoding params with `decodeParams`
   (as `internal/acp/browsers.go:63` does), resolving the session with `lookup` (the
   `*service.Session, bool` form `registerTranscript` uses, returning
   `serverErrorf("unknown session: %s", …)` when absent — as `internal/acp/sheet.go`'s
   callers do), calling the service method, and encoding the wire result.
2. In `internal/acp/host.go`'s `registerHandlers`, call `registerRecall(srv, manager.Service)`
   next to the `registerTranscript` call (`internal/acp/host.go:901`), so the three
   methods are registered for every client.
3. Create `internal/acp/recall_test.go` with a test server wired as
   `internal/acp/sheet_test.go:153` wires `registerTranscript`, seeding a project DB
   with live and archived turns:
   - `TestRecallRoundTrip` — `session/recall` returns hits with refs and snippets;
     `session/recall_context` returns the match with its neighbours;
     `session/recall_quote` returns the draft with the citation.
   - `TestRecallUnknownSession` — each method answers an error for an unknown
     session id.
   - `TestRecallBlankQueryError` — an empty query answers an error and no hits.

**Verify:** `go test ./internal/acp/... -run Recall` — the three tests pass.

---

## Task 6: Client seam and rpc implementation

**Goal:** the TUI can call recall through `acpclient.Session`, and the method
tables stay consistent.

**Files:** `internal/acpclient/acpclient.go`, `internal/acpclient/methods.go`,
`internal/acpclient/rpc/recall.go` (new), `internal/acpclient/rpc/recall_test.go`
(new), `internal/acp/acptest/acptest.go` (test fake stubs).

**Steps:**
1. Add the three methods and `ACP:` doc lines to the `Session` interface in
   `internal/acpclient/acpclient.go` (doc style as `Stack`'s at `:270`).
2. Add the three rows to `Methods` in `internal/acpclient/methods.go` (Contracts).
3. Create `internal/acpclient/rpc/recall.go`: `Recall`, `RecallContext`,
   `RecallQuote` call `s.conn.Call(ctx, acpwire.MethodRecall…, params, &result)`
   with `acpwire.RecallParams{SessionID: s.id, Query: query, Cursor: cursor}`,
   `acpwire.RecallContextParams{SessionID: s.id, Ref: ref, LoadMore: loadMore}` and
   `acpwire.RecallQuoteParams{SessionID: s.id, Refs: refs, ExistingDraft: existingDraft}`.
4. Add the three stub methods to `acptest.Session` (`internal/acp/acptest/acptest.go`)
   that fail the test if called, as its `Stack` stub at `:284` does, so every
   package embedding it still compiles.
5. Create `internal/acpclient/rpc/recall_test.go` with an in-process server that
   records the method name and decodes params: `TestRecallCallsItsMethod` — the
   three methods send `session/recall`, `session/recall_context`,
   `session/recall_quote` with the session id and their params, and return the
   decoded result.

**Verify:** `go test ./internal/acpclient/... ./internal/acp/... -run 'Recall|MethodTable|MethodDocs'`
and `go test ./internal/acp/service/... -run TestAdapterDoesNotImportApp` — the
new tests pass, and `TestMethodTableCoversTheInterfaces`,
`TestMethodDocsNameTheirACPMethod`, `TestACPClientMethodTableMatchesTheServer` and
`TestAdapterDoesNotImportApp` pass.

---

## Task 7: Bridge routes and contract types

**Goal:** Studio reaches recall through `/api/sessions/{id}/recall*`, with the
wire types in the stdlib-only contract and the Dart mirror regenerated.

**Files:** `web/bridge/contract/recall.go` (new),
`web/bridge/contract/recall_test.go` (new), `web/bridge/registry.go`,
`web/bridge/http.go`, `web/bridge/http_test.go` (new cases),
`app/lib/src/client/contract.g.dart` (regenerated).

**Steps:**
1. Create `web/bridge/contract/recall.go` with the declarations in Contracts
   (package `contract`; imports: none).
2. In `web/bridge/registry.go` add `Recall`, `RecallContext`, `RecallQuote` on
   `*Registry`, each sending its ACP method over the child and returning the raw
   result JSON, modelled on `Registry.Stack` (`web/bridge/registry.go:1176`):
   `session/recall` params `{sessionId, query, cursor}`,
   `session/recall_context` params `{sessionId, ref, …}`, `session/recall_quote`
   params `{sessionId, refs, existingDraft}`; the JSON keys are those the
   `acpwire` types marshal (web cannot import `internal/acpwire`, so the params
   are built as maps with the same keys: `sessionId`, `query`, `cursor`, `ref`,
   `loadMore`, `refs`, `existingDraft`).
3. In `web/bridge/http.go`'s route table (next to `GET /api/sessions/{id}/stack`
   at `:803`) register `GET /api/sessions/{id}/recall`, `POST /api/sessions/{id}/recall/context`
   and `POST /api/sessions/{id}/recall/quote`, with handlers modelled on
   `sessionStack` (`web/bridge/http.go:2333`): resolve the session with
   `s.registryForSession(r.PathValue("id"))`, read `q` and `cursor` from the query
   for the GET, decode the JSON body for the POSTs, and write the raw result with
   `writeRaw`. An empty `q` answers 400 without calling the child.
4. In `web/bridge/http_test.go` add a test (pattern of the `/stack` cases at
   `:633`): `TestRecallRoutesProxyTheChild` — each route resolves the child
   method `session/recall`, `session/recall_context`, `session/recall_quote`
   and returns its JSON; an empty `q` answers 400 and calls nothing.
5. In `web/bridge/contract/recall_test.go` add `TestRecallContractRoundTrip` — the
   contract types unmarshal the JSON keys the `acpwire` types produce (literals
   copied from `internal/acpwire/recall_test.go`).
6. Regenerate the Dart mirror: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`,
   then commit the regenerated `app/lib/src/client/contract.g.dart`.

**Verify:** `go test ./web/bridge/... -run 'Recall|DartContract'` — the new tests
pass, `TestWebIsStdlibOnly` passes and `TestDartContractIsCurrent` passes.

---

## Task 8: TUI `/recall` command and panel

**Goal:** `/recall` opens a Recall panel; typing a phrase lists results and
opening one shows the turn with one neighbour each side; `/recall` itself
searches nothing.

**Files:** `internal/app/tui/recall/recall.go` (new),
`internal/app/tui/recall/recall_test.go` (new), `internal/commands/commands.go`,
`internal/app/tui/commands_dispatch.go`, `internal/app/tui/model.go`.

**Steps:**
1. Create `internal/app/tui/recall/recall.go` with `Model` as declared in
   Contracts. It renders only: it holds the query field, the results, the cursor,
   the inspection view, the selection and the `unavailable` warning, and reaches
   history solely through `acpclient.Session` (`Recall`, `RecallContext`,
   `RecallQuote`). Results show, per hit, the snippet with the matched phrase
   styled, the source session id, its date, generation, turn and role, and an
   ellipsis where the snippet omitted text. The states it renders are: prompt
   (opening, no query), loading, empty (naming the active project's live and
   archived history as the corpus searched), partial (the hits plus a warning line
   naming each unavailable corpus), error (no corpus readable), inspecting (the
   matched turn and neighbours, labelled and separated, with a load-more action on
   each side), and quote-failed (the failure line, draft untouched). A blank or
   whitespace-only query makes no call.
2. In `internal/commands/commands.go`'s `RegisterAll` add a `recall` command:
   `Name: "recall"`, `Description` "Search recent and archived conversation",
   `Group: groupChat`, `TUIOnly: true`, no Handler (pattern of `fleet` at `:79`).
3. In `internal/app/tui/commands_dispatch.go`'s `tuiCommandEffects` add a
   `"recall"` entry that builds or rebinds the panel with
   `recall.New(m.sess, m.applyRecallQuote)` and opens it with `m.dock.Open(...)`
   (as `openPicker` does at `internal/app/tui/model.go:7313`), storing it on
   `m.recallPanel`; it starts no search.
4. In `internal/app/tui/model.go` add `m.recallPanel *recall.Model` and
   `applyRecallQuote(text string) error` that calls `m.input.SetValue(text)`,
   `m.refreshViewport()` and returns nil. Whenever the model adopts a new session
   handle (`m.sess` replaced after `/new`, a session swap or a reconnect), call
   `m.recallPanel.SetSession(m.sess)` when the panel exists: the panel itself
   keeps its view state for the same session id and resets for a different one
   (Decision 8), so the TUI needs no id comparison.
5. In `internal/app/tui/recall/recall_test.go`, with a fake `acpclient.Session`
   returning scripted results: `TestRecallOpensWithoutSearching` — `New` makes no
   call; `TestRecallBlankQueryMakesNoCall`; `TestRecallShowsPartialWarning` —
   `unavailable: ["live"]` renders the warning beside the hits;
   `TestRecallEmptyNamesCorpus`; `TestRecallInspectionLabelsNeighbours` — match,
   before and after are labelled; `TestRecallKeepsStateAcrossReconnect` —
   `SetSession` with the same session keeps query, hits and inspection;
   `TestRecallResetsOnOtherSession` — a different session clears them.

**Verify:** `go test ./internal/app/tui/... -run Recall` — the seven tests pass;
`go test ./internal/commands/...` passes.

---

## Task 9: TUI inspection, load more and quote to draft

**Goal:** opening a hit loads the turn and its neighbours, load-more adds five
more on a side within the source boundary, and **Quote to draft** appends cited
turns to the unsent input without replacing it, while a busy session still
searches and inspects.

**Files:** `internal/app/tui/recall/recall.go`, `internal/app/tui/recall/recall_test.go`,
`internal/app/tui/model.go`.

**Steps:**
1. In `recall.Model`, opening a hit calls `RecallContext` for its ref; the
   load-more key calls it with `LoadMore: "before"|"after"` and appends the
   returned turns, keeping the selection and the query. Returning from inspection
   to the list keeps the query, page position and selection.
2. Toggle selection of eligible turns (space on a hit in the list or a turn in the
   inspection view); **Quote to draft** calls `RecallQuote` with the selected refs
   in selection order and `apply`'s current text (the panel receives the current
   draft through a `draft func() string` supplied by `New`). On success it calls
   `apply(result.Text)`; on error it shows the failure and calls nothing, leaving
   the draft unchanged. Quoting never sends: it touches the input only.
3. Extend `New` (Contracts) with `draft func() string` so the panel can send the
   current unsent draft; update the constructor in Task 8's effect.
4. Tests in `recall_test.go`:
   `TestRecallLoadMoreAddsFive` — a load-more appends five turns and sets the
   side flag; no call crosses the generation or session boundary;
   `TestRecallQuoteAppendsToExistingDraft` — a fake `RecallQuote` returning the
   appended text sets the input through `apply` and keeps prior text;
   `TestRecallQuoteFailureLeavesDraft` — a refused quote calls `apply` not at all
   and renders the failure;
   `TestRecallBusySessionAllowsSearchInspectQuote` — while the model is busy, the
   search and inspect calls run and quote updates only the input, never a prompt.

**Verify:** `go test ./internal/app/tui/... -run Recall` — all tests pass.

---

## Task 10: Studio recall panel and client methods

**Goal:** the Studio's active session offers a Recall action whose panel
searches, inspects, loads more, and quotes into the thread's unsent draft, built
only from the kit.

**Files:** `app/lib/src/client/bridge_client.dart`,
`app/lib/src/ui/recall/recall_panel.dart` (new),
`app/lib/src/ui/thread/thread_screen.dart`, `app/test/support/screens.dart`,
`app/test/ui/recall_test.dart` (new),
`app/test/ui/thread/recall_quote_test.dart` (new), gallery goldens (regenerated on
Linux only, if the panel is added to the gallery).

**Steps:**
1. Add the three route methods to `BridgeClient` (Contracts), each `_post`/`_get`
   on `/api/sessions/{id}/recall*` and parsing the generated contract types, as
   `stack()` does at `app/lib/src/client/bridge_client.dart:1440`.
2. Before writing the panel read `docs/studio-flutter/design-system.md` and build
   the panel from the kit (`app/lib/src/ui/kit/kit.dart`) with colour, type,
   spacing from `app/lib/src/ui/tokens.dart`; no Material/Cupertino import in the
   screen file. The panel takes the session id, the generated `BridgeClient` (or a
   callback interface) and a `quote` callback so the draft write stays on the
   thread screen. It renders: opening (no query), loading, empty (naming the
   project's live and archived history), partial (hits plus a warning line naming
   each unavailable corpus), error (no corpus readable), results (snippet with
the match styled, source session, date, generation, turn, role, ellipsis for
   omitted text, load-more action), inspection (matched turn plus one neighbour
   each side, labelled, with load-more per side in steps of 5), selection and
   **Quote to draft**. Every unlabelled control gets a tooltip; every state is
   drawn with `StateMessage` or its existing equivalent rather than a new widget.
3. In `thread_screen.dart` add the active session's **Recall** action that opens
   the panel (a sheet or panel beside the thread) for the shown session; the panel
   stays open on its own state while the thread reconnects to the same session and
   closes with the thread.
4. **Quote to draft** passes the selected turns in selection order and
   `ThreadViewState.draft` (`app/lib/src/model/thread_view_state.dart:804`) to
   `recallQuote`; on success it sets `view.draft = result.text` (setter at `:806`);
   on failure it shows the failure and does not touch the draft. A busy session
   still searches and inspects; quote only sets the draft.
5. In `app/test/support/screens.dart` register the panel with fixture data for
   each state (opening, loading, empty, partial, error, results, inspection,
   quote-failed), as other screens do.
6. Tests: `app/test/ui/recall_test.dart` asserts the panel renders each state and
   its tooltips (`design_rules_test`, `tooltips_test`, `states_test`,
   `overflow_test` must pass for the new screen);
   `app/test/ui/thread/recall_quote_test.dart` asserts an existing draft is kept
   and the quote appended, a failed quote leaves the draft unchanged, and a busy
   thread still searches and inspects. If the panel is in the gallery, regenerate
   goldens on Linux only: `flutter test --update-goldens test/gallery_test.dart`.

**Verify:** `cd app && flutter test test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart test/ui/recall_test.dart test/ui/thread/recall_quote_test.dart`
— all pass; on Linux also `flutter test test/gallery_test.dart` passes.

---

## Final verification

Run from the plan's branch after Task 10:

```bash
cd app && flutter test test/gallery_test.dart            # Linux only
cd app && flutter test                                     # whole app suite
cd ..
CGO_ENABLED=1 go build ./cmd/marshal
CGO_ENABLED=1 go vet ./...
scripts/test.sh                                            # packages the diff touches
go test ./internal/acpwire/... ./internal/recall/... ./internal/acp/service/... ./internal/acp/... ./internal/acpclient/... ./internal/app/tui/... ./internal/commands/...
go test ./web/bridge/... -run 'Recall|DartContract|Stdlib'
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
```

Expected: every command succeeds. `scripts/test.sh` passes for the affected
packages; the full Go suite may be run with `scripts/test.sh full` where CI
expects it.

## Integration notes

- **No overlap with ML-01..ML-04.** Recall reads finished history only; it creates
  no memory, skill, preference or suggestion and touches no active-knowledge store.
- **Existing capabilities are unchanged.** `internal/tools/native/recall.go`
  (`searchArchivedTurns`), `session/messages` (`internal/acp/service/history.go:34`)
  and `session/message`-level transcript reads keep their behaviour.
  `generation_turns_fts` and `ftsPhrase` are reused, not altered.
- **Prompt prefix stability.** Recall adds no message to the wire and rewrites no
  prior turn. Only a draft the user later sends carries quoted text into a turn,
  through the existing prompt path.
- **Boundary rules.** `internal/acpwire/recall.go` is stdlib-only;
  `web/bridge/contract/recall.go` mirrors its JSON with no `internal/` import;
  the TUI panel reaches history only through `acpclient.Session`; the Studio UI
  imports only the kit and tokens.
- **Access and retention.** Every operation resolves through the session's project
  and the project's `agent_sessions` rows, so another project's or host's turns are
  never read and a deleted source resolves to no row (refused, never substituted).
- **No model or embedding call.** The three service methods touch only
  `internal/db`, `internal/recall` and `internal/acp/service` and call no
  provider; `TestRecallMakesNoModelCall` pins it.

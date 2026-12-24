# Review notes apart from the backlog: implementation plan

**Goal.** Findings the factory filed are served as review notes, grouped and in pages, and the backlog lists only what
someone wrote.

**Spec.** `docs/backlog-care/feature-spec.md` (B1 to B5).

**Base commit.** `d5fae2b35` on `main`.

**Non-goals.** The background check, any new Studio screen, moving stored entries, changing which findings are filed
apart from B5.

**Assumptions.**

- An entry the bridge filed has `Source.Kind` equal to `backlogSourceFactory`. "Add to backlog" in the Studio files with
  the person's source.
- `backlogReviewNotes` in `web/bridge/backlog_reviews.go` writes `- Where: <path>[:<line>]` and `- Severity: <severity>`.
- `(*BacklogStore).Update` allows a state change only between open and dropped, and `BacklogEntry.Note` exists but only the
  reconciler writes it.
- `backlogList` in `web/bridge/backlog_http.go` answers every entry of one project.
- `factoryToolBacklogList` cuts its answer at `factoryToolListLimit`.
- `TalkDesk` in `app/lib/src/model/talk_desk.dart` fills the New thread menu from `client.backlog(root)`, keeping open
  entries.

## Contracts

```go
// web/bridge/contract/backlog.go

// BacklogEntryUpdate gains:

	// Note says why the entry is dropped. It is accepted only with State
	// dropped, at most 500 characters. Reopening an entry clears it.
	Note *string `json:"note,omitempty"`

// BacklogNote is one review note: the entry, with what its notes say about
// where it is and how serious it was. Path and Severity are empty when the
// notes do not say.
type BacklogNote struct {
	Entry    BacklogEntry `json:"entry"`
	Area     string       `json:"area"`
	Path     string       `json:"path,omitempty"`
	Line     int          `json:"line,omitempty"`
	Severity string       `json:"severity,omitempty"` // nit | should-fix | blocking
}

// BacklogNoteArea is one area of the code and how many open notes it has.
type BacklogNoteArea struct {
	Area      string `json:"area"`
	Open      int    `json:"open"`
	ShouldFix int    `json:"shouldFix"`
}

// BacklogNotes is GET /api/factory/backlog/notes: every area with an open note,
// most notes first and then by name, and one page of the notes that match the
// request. Total counts the matches on every page. Next is empty on the last.
type BacklogNotes struct {
	Areas []BacklogNoteArea `json:"areas"`
	Notes []BacklogNote     `json:"notes"`
	Total int               `json:"total"`
	Next  string            `json:"next,omitempty"`
}

// BacklogNotesClose is POST /api/factory/backlog/notes/close: up to 500 open
// review notes to drop for one reason.
type BacklogNotesClose struct {
	RequestID   string   `json:"requestId"`
	ProjectRoot string   `json:"projectRoot"`
	IDs         []string `json:"ids"`
	Reason      string   `json:"reason"`
}

// BacklogNotesClosed answers it: the notes now dropped, and those left alone
// because they were not open review notes of the project.
type BacklogNotesClosed struct {
	Closed  []string `json:"closed"`
	Skipped []string `json:"skipped"`
}

// web/bridge/backlog_notes.go (new)

// backlogIsNote reports whether the factory filed the entry from a review.
func backlogIsNote(e BacklogEntry) bool

// backlogNoteOf reads an entry's path, line and severity from its own notes.
// It reads only the lines backlogReviewNotes writes, the last of each, because
// a finding's body may contain a line that looks the same.
func backlogNoteOf(e BacklogEntry) contract.BacklogNote

// backlogNoteArea is the area a path belongs to: at most its first four
// directories, without the file's name. A file at the root is "(root)", and no
// path is "(no file)".
func backlogNoteArea(path string) string

// backlogSameNote reports whether two notes say the same about one file: the
// paths are equal, and at least 60% of the words of both titles together are in
// each. Words are compared without case or punctuation. Titles of fewer than
// three words must be equal.
func backlogSameNote(a, b contract.BacklogNote) bool

// backlogNotesQuery is one request for notes. Limit is 1 to 200, 50 when absent.
type backlogNotesQuery struct {
	Area     string
	Severity string
	Text     string
	State    string // open when empty; open or dropped
	After    string
	Limit    int
}

// backlogNotesPage builds the answer from a project's entries. It is pure.
func backlogNotesPage(entries []BacklogEntry, q backlogNotesQuery) (contract.BacklogNotes, error)

// backlogClosedNotWorth starts the reason of a note closed as not worth doing.
// The filing pass reads it (B5), so its words are part of the contract.
const backlogClosedNotWorth = "Not worth doing"
```

## Task 1 — An entry is dropped with a reason

**Goal.** B4.

**Files.** `web/bridge/contract/backlog.go`, `web/bridge/contract/factory_tags_test.go`, `web/bridge/backlog_store.go`,
`web/bridge/backlog_store_test.go`, `app/lib/src/client/contract.g.dart` (generated).

**Steps.**

1. Add `Note` to `BacklogEntryUpdate`, and its tag to the pinned map.
2. `(*BacklogStore).Update` refuses a note without `State` dropped, and one over 500 characters, as the other refusals do.
   It stores the trimmed note. Moving an entry from dropped to open clears it. The note joins the request's digest only
   when it is present, so an older request still replays.
3. Regenerate the Dart contract: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests.** `TestBacklogDropKeepsItsReason`, `TestBacklogReopenClearsTheReason`, `TestBacklogReasonNeedsADrop`,
`TestBacklogReasonSurvivesReplay` (reopen the store from its journal).

**Verify.** `go test ./web/bridge ./web/bridge/contract/... -run 'Backlog|Contract|Tags' -count=1`

**Commit.** `backlog: a dropped entry says why`, ending with the line `Plan-step: 1`.

## Task 2 — Serve the review notes

**Goal.** B3, and closing several.

**Files.** `web/bridge/contract/backlog.go`, `web/bridge/contract/factory_tags_test.go`, `web/bridge/backlog_notes.go` (new),
`web/bridge/backlog_notes_test.go` (new), `web/bridge/backlog_http.go`, `web/bridge/backlog_http_test.go`,
`app/lib/src/client/contract.g.dart` (generated).

**Steps.**

1. Write `backlog_notes.go` from the contracts. Areas always count open notes of the whole project, whatever the filter.
   Notes are ordered should-fix and blocking first, then newest first, then by id. `After` is the id of the last note of
   the page before. An id that no longer matches is refused as invalid input. Text matches the title, the notes or the
   path, without case.
2. Register `GET /api/factory/backlog/notes` with the parameters `project`, `area`, `severity`, `q`, `state`, `after` and
   `limit`, and `POST /api/factory/backlog/notes/close`. Both are literal paths, so they win over `{id}`. Both use
   `backlogScope`, as the list does.
3. The close route applies `Update` to each id in turn with state dropped and the reason. Each update's request ID is the
   body's, a colon and the entry's id, so a repeat is replayed. An id that is missing, in another project, not a review
   note or not open is skipped. A note that this same request closed counts as closed, not skipped. A stale version is
   read again once. A store failure ends the request with that error, and a repeat finishes the rest.
4. Add the new types' tags to the pinned map and regenerate the Dart contract.

**Tests.** One behaviour each:

- `TestBacklogNoteReadsWhereAndSeverity`, with a body that contains its own `- Where:` line
- `TestBacklogNoteArea`, a table
- `TestBacklogNotesPageCountsEveryArea`, `TestBacklogNotesPageOrdersSeriousFirst`, `TestBacklogNotesPagesJoinUp`,
  `TestBacklogNotesPageSearches`, `TestBacklogNotesPageLeavesOutWrittenEntries`
- `TestBacklogNotesRouteRefusesAnUnknownProject`
- `TestBacklogNotesCloseSkipsWhatItMayNotClose`, `TestBacklogNotesCloseReplays`

**Verify.** `go test ./web/bridge ./web/bridge/contract/... -run 'Backlog|Contract|Tags' -count=1`

**Commit.** `backlog: serve review notes by area`, ending with the line `Plan-step: 2`.

## Task 3 — The backlog means what someone wrote

**Goal.** B1, B2.

**Files.** `web/bridge/backlog_http.go`, `web/bridge/backlog_http_test.go`, `web/bridge/mcp_factory_tools.go`,
`web/bridge/backlog_mcp_notes_test.go` (new), `app/lib/src/model/talk_desk.dart`, `app/test/model/talk_test.dart`,
`internal/agentskill` where the skill describes `factory_backlog_list`.

**Steps.**

1. `GET /api/factory/backlog` takes an optional `kind`: `written`, `notes` or `all`. Absent is `all`, so an older Studio
   sees what it did. Any other value is refused.
2. `factory_backlog_list` takes an optional `kind`, `written` (the default) or `notes`, in its arguments type and its input
   schema. Its description says that review notes are findings the factory filed and are listed only when asked for. The
   result gains `notes`, the number of open review notes, so a caller knows they exist.
3. In `TalkDesk`, keep an entry only when it is open and its source's kind is not `factory`. The menu is already hidden
   when there is nothing in it.
4. If the marshal-factory skill describes the backlog list, add one sentence about `kind`. Its currency test says what else
   to update.

**Tests.** `TestBacklogListByKind`, `TestBacklogToolListsWrittenEntries`, `TestBacklogToolListsNotesWhenAsked`, and in
`talk_test.dart`: `review notes are not offered as backlog entries`.

**Verify.** `go test ./web/bridge ./internal/agentskill/... -run 'Backlog|Tool|Skill' -count=1`, and the app's
`test/model/talk_test.dart`.

**Commit.** `backlog: list what someone wrote, and review notes by name`, ending with the line `Plan-step: 3`.

## Task 4 — File less

**Goal.** B5.

**Files.** `web/bridge/backlog_reviews.go`, `web/bridge/backlog_reviews_test.go`, `docs/factory-backlog/design.md`.

**Steps.**

1. In `fileReviews`, after the checks it has, skip a nit that `backlogSameNote` matches to an open review note of the
   project, or to a dropped one whose reason starts with `backlogClosedNotWorth`. Build the notes by path once for each
   call, not once for each candidate. Include what this call filed.
2. Only nits are skipped. A should-fix, deferred or accepted finding is always filed.
3. Add a short section to the design document that says this and points to the new spec.

**Tests.** `TestReviewFilingSkipsWhatAnOpenNoteSays`, `TestReviewFilingSkipsWhatWasNotWorthDoing`,
`TestReviewFilingFilesAgainAfterAFix` (the earlier note was dropped for another reason),
`TestReviewFilingAlwaysFilesShouldFix`, `TestReviewFilingComparesWithinOneFile`.

**Verify.** `go test ./web/bridge -run 'Backlog|ReviewFiling' -count=1`

**Commit.** `backlog: do not file what a note already says`, ending with the line `Plan-step: 4`.

## Final verification

```bash
gofmt -l web internal
go vet ./web/... ./internal/agentskill/...
go test ./web/... ./internal/agentskill/... -count=1
cd app && dart format --output=none --set-exit-if-changed lib test && flutter analyze
```

Then the app's whole test suite.

**Integration note.** Nothing stored changes, so the split appears at once on a daemon that already holds thousands of notes.
The next plan reads `BacklogNote` and closes notes through the same store call.

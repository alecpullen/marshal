# Search history polish: implementation plan

**Goal.** Search results name their conversation, draw every character and are called one thing.

**Spec.** `docs/search-history-polish/feature-spec.md` (S1 to S3).

**Base commit.** `b17ef1fc4` on `main`.

**Non-goals.** No change to what is searched, its ranking, the quote's text, or the names of routes,
types and files.

**Assumptions.** The sessions table holds the title that `UpdateSessionTitle` (`internal/db/sessions.go`)
writes. The bridge relays the agent's encoding, so both wire types change together.

## Contracts

`RecallRef` in `internal/acpwire/recall.go` and in `web/bridge/contract/recall.go` gains, after `Live`:

```go
	// Title is the session's title when the answer was made, "" when it has
	// none. It is for display: a ref sent back is matched without it.
	Title string `json:"title,omitempty"`
```

In `internal/db`:

```go
// SessionTitles answers the titles of the named sessions of one project. A
// session with no title, or not in the project, is left out.
func (db *DB) SessionTitles(projectID int64, ids []string) (map[string]string, error)
```

## Task 1 — Results carry the title

**Goal.** S1, on the agent's side.

**Files.** `internal/db/sessions.go`, `internal/db/sessions_test.go`, `internal/acpwire/recall.go`,
`internal/acp/service/recall.go` and its test, `web/bridge/contract/recall.go`,
`app/lib/src/client/contract.g.dart` (generated).

**Steps.**

1. Add `SessionTitles`, with bound parameters.
2. Fill titles once for each page of results, and once for a context answer. A read that fails leaves
   them empty and does not fail the search.
3. Make sure a ref sent back by a client is looked up without `Title`, and that the bridge's strict
   decoding accepts the field.
4. Regenerate the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests.** `TestSessionTitles` (another project's session is left out), `TestRecallHitsCarryTheTitle`,
`TestARecallRefWithAnOldTitleStillOpens`, `TestRecallWithoutTitlesStillAnswers`.

**Verify.** `go test ./internal/db/ ./internal/acp/service/ -run 'Recall|SessionTitles'` and
`go test ./web/bridge/... -run Recall`

**Commit.** `Search history: Task 1 — results carry the title`

## Task 2 — What the person reads

**Goal.** S1 and S3.

**Files.** `app/lib/src/ui/recall/recall_panel.dart`, `app/lib/src/ui/project/project_recall_view.dart`,
`app/lib/src/ui/thread/thread_screen.dart`, `app/test/ui/thread/recall_quote_test.dart` and the tests
beside the other two.

**Steps.**

1. Both files have their own `_meta`. Replace both with one function in the recall folder: the title,
   then "You" or "Agent", then the age, with the exact time in its tooltip. In the thread's own
   results, say "This conversation" for the open one.
2. Rename the panel's title, its planned state and the button to "Search history".

**Tests.** `a result is named by its conversation`, `an untitled one says so`,
`no id is shown` (search every text drawn for the session id), `the button says Search history`.

**Verify.** The recall tests, and pictures of both surfaces.

**Commit.** `Search history: Task 2 — what the person reads`

## Task 3 — Every character

**Goal.** S2.

**Files.** `app/assets/fonts/`, `app/pubspec.yaml`, `app/lib/src/ui/tokens.dart`,
`app/test/fonts_test.dart`, `docs/studio-flutter/design-system.md`, the gallery's goldens.

**Steps.**

1. Extend `fonts_test.dart` first, to say which characters of U+2500 to U+259F the mono role and its
   fallbacks lack. That failure is the evidence for the rest.
2. Bundle a second fallback under an open font licence that has them at the width of Geist Mono's cell,
   cut down to that range, with its licence file beside it and its source and version in `pubspec.yaml`,
   as the first fallback has. If no download is possible, stop and name the font as left for a person.
3. Add it after `symbols` in the mono roles' `fontFamilyFallback` only.

**Tests.** `every box-drawing character has a glyph`, `a drawn table's edges line up` (equal line widths).

**Verify.** `flutter test test/fonts_test.dart`, then look at a tree and a table in the gallery.

**Commit.** `Search history: Task 3 — every character`

## Final verification

- `scripts/test.sh`, `go test ./web/...`
- `cd app && flutter analyze`, then the app's whole suite, goldens on Linux
- `git diff --check`

# Transcripts 3: the bridge tells each work item's story

**Goal.** The bridge serves what happened to each work item as a few dated lines in
plain words, without a model. A change the person made no longer wakes Marshal by
itself.

**Spec.** `docs/studio-transcripts/feature-spec.md`, decisions M1 to M4, M7 and M14
to M16.

**Base.** `main` at `545a7adb9`.

**Non-goals.** No Studio screens (part 4). Nothing new is stored: a story is worked
out from the item's journal each time it changes. `GET /api/marshal/watch` does not
change.

## Contracts

```go
// web/bridge/contract/marshal_stories.go (new)

// MarshalStoryLine is one thing that happened to a story's work, in the bridge's
// words.
type MarshalStoryLine struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"` // one of the MarshalStory* kinds; draw an unknown one as text
	Text string    `json:"text"`
	By   string    `json:"by"` // "factory", "marshal", "person" or "agent"
}

// MarshalStory is what happened to one work item, oldest line first.
type MarshalStory struct {
	ID    string `json:"id"`    // the item's id, or the update's for a story about no item
	Title string `json:"title"` // the item's title
	// ItemID is empty for a story about the factory itself.
	ItemID    string             `json:"itemId,omitempty"`
	OpenedAt  time.Time          `json:"openedAt"`            // the first line's time
	UpdatedAt time.Time          `json:"updatedAt"`           // the last line's time
	SettledAt *time.Time         `json:"settledAt,omitempty"` // when the item closed
	Repairs   int                `json:"repairs,omitempty"`   // rounds sent back by a review, a check or a conflict
	Lines     []MarshalStoryLine `json:"lines"`
}

// MarshalStories is GET /api/marshal/stories, the newest story first.
type MarshalStories struct {
	Since   time.Time      `json:"since"`
	Stories []MarshalStory `json:"stories"`
}

// The kinds a line can be.
const (
	MarshalStoryApproved  = "approved"
	MarshalStoryStarted   = "started"
	MarshalStoryReview    = "review"
	MarshalStorySentBack  = "sent_back"
	MarshalStoryChecks    = "checks_failed"
	MarshalStoryConflict  = "conflict"
	MarshalStoryNeedsYou  = "needs_you"
	MarshalStoryAnswered  = "answered"
	MarshalStoryRetried   = "retried"
	MarshalStoryPaused    = "paused"
	MarshalStoryReady     = "ready"
	MarshalStoryMerged    = "merged"
	MarshalStoryClosed    = "closed"
	MarshalStoryMarshal   = "marshal"
	MarshalStoryScheduler = "scheduler"
)

// Who a line was by.
const (
	MarshalStoryByFactory = "factory"
	MarshalStoryByMarshal = "marshal"
	MarshalStoryByPerson  = "person"
	MarshalStoryByAgent   = "agent"
)
```

```go
// web/bridge/marshal_stories.go (new)

const (
	marshalStoriesDefaultWindow = 24 * time.Hour
	marshalStoriesMaxWindow     = 30 * 24 * time.Hour
	marshalStoriesLimit         = 300 // stories one answer carries
	marshalStoryLineLimit       = 60  // lines one story carries, the newest kept
)

// marshalStoryOf is one item's story from its journal alone. ok is false when
// nothing in it is worth a line, and for a discarded item.
func marshalStoryOf(item FactoryItem) (story contract.MarshalStory, ok bool)

// marshalStoryRoundLine is the line a round's start makes, from the round's first
// recorded cause. ok is false for a cause that is not news to a person.
func marshalStoryRoundLine(r FactoryRound) (line contract.MarshalStoryLine, ok bool)

// marshalStoryEventLine is the line one journal entry makes. effects maps an
// effect's id to its kind. ok is false for every entry the table does not name.
func marshalStoryEventLine(ev FactoryEvent, effects map[string]string) (line contract.MarshalStoryLine, ok bool)

// marshalStoryBy is who a journal entry was by: Marshal when the bridge's own
// limits admitted it, an agent when a client or a session made the request, and
// otherwise the person.
func marshalStoryBy(ev FactoryEvent) string

// marshalStoryCache keeps each item's story, and rereads only the items the
// journal says changed. Its zero value is ready.
type marshalStoryCache struct {
	mu      sync.Mutex
	seq     uint64
	stories map[string]contract.MarshalStory
}

// read answers every item's story as of now, as copies the caller may change.
func (c *marshalStoryCache) read(changes factoryChangesReader) []contract.MarshalStory

// marshalStoriesSince is the start of the window a request asks for: its RFC 3339
// since, or the default window, held to the longest one. A time that does not parse
// is an error.
func marshalStoriesSince(raw string, now time.Time) (time.Time, error)

// marshalStories answers GET /api/marshal/stories.
func (s *Server) marshalStories(w http.ResponseWriter, r *http.Request)
```

```go
// web/bridge/coordinator.go, in coordinatorService:

	// stories is what GET /api/marshal/stories reads.
	stories marshalStoryCache

// web/bridge/marshal_watcher.go

// marshalNotable gains, last:
	// Quiet marks a change the person made themselves. It is held and told with the
	// next update, and does not start one.
	Quiet bool

// marshalPersonChange reports whether the item's latest change was the person's own
// act: its pull request was merged or closed, or they approved, paused, closed or
// answered it.
func marshalPersonChange(item FactoryItem) bool

// marshalFinishesCommitment reports whether itemID is in an open commitment whose
// items are now all closed.
func marshalFinishesCommitment(itemID string, open [][]string, states map[string]string) bool

// marshalLoud counts the held changes that may start an update.
func marshalLoud(held []marshalNotable) int

// web/bridge/marshal_watch_store.go

// openCommitmentItemListsLocked is each open commitment's items. The caller holds mu.
func (s *marshalWatchStore) openCommitmentItemListsLocked() [][]string
```

## Task 1: One item's journal becomes a story

**Goal.** `marshalStoryOf` gives the right lines for a real item's history.

**Files.** `web/bridge/contract/marshal_stories.go`, `web/bridge/marshal_stories.go`,
`web/bridge/marshal_stories_test.go`, `app/lib/src/client/contract.g.dart`.

**Steps.**

1. Add the contract types, then regenerate the Dart types (Verify).
2. `marshalStoryRoundLine` reads `Causes[0]`, at the round's `StartedAt`, by the
   factory. A round with a zero `StartedAt` makes no line. A round with no causes is
   `first` when its `Number` is 1 and otherwise makes no line.

   | Cause | Kind | Text |
   |---|---|---|
   | `first` | started | Work started |
   | `review` | sent_back | The reviewer sent it back |
   | `ci` | checks_failed | Its checks failed, so it is being repaired |
   | `conflict` | conflict | It conflicted with its target, so it is being repaired |

   `question`, `continuation`, `resume` and `held_work` make no line.
3. `marshalStoryEventLine`:

   | Entry | Kind | Text | By |
   |---|---|---|---|
   | `approve` | approved | Approved | `marshalStoryBy` |
   | `question`, no effect id | needs_you | It asked a question | factory |
   | any other kind in `factoryTimelineDecisionKinds`, no effect id | needs_you | It stopped and needs you | factory |
   | `answer`, `accept` | answered | Answered | `marshalStoryBy` |
   | `answer_by_policy` | answered | The factory took the recommended answer | factory |
   | `retry` | retried | Tried again | `marshalStoryBy` |
   | `stop_requested` | paused | Paused | factory when `Auto`, else `marshalStoryBy` |
   | `effect_completed` of a `set_ready` effect | ready | Ready to merge | factory |
   | `completion_merge_confirmed` | merged | Merged | person |
   | `pr_closed`, message starting `external PR merged` | merged | Merged | person |
   | `pr_closed`, any other message | closed | Closed without merging | person |
   | `closed_by_person` | closed | Closed | person |

   Three decision kinds make no line: `recovery`, `ci_unavailable` and
   `delivery_decision`. The factory settles the first two itself, and the third
   follows a merge the story already tells.
   An entry's message is never shown: it is written for the journal.
4. `marshalStoryBy`: use the test `marshalOwnChange` applies to the newest entry.
   Move that test into `marshalOwnProvenance(p *FactoryProvenance) bool` and call it
   from both. After it, an entry whose provenance has a `ClientID` or a `SessionID`
   is by an agent, and everything else is by the person.
5. `marshalStoryOf` gathers the round lines, one line for each `review` effect at its
   `CreatedAt` (kind `review`, "Review started", by the factory), and the event
   lines. Sort by time, keeping that order for equal times. Then drop a line whose
   `Kind` and `Text` equal the line before it: a merge is journalled twice, and a
   review that was restarted reads once. Keep the newest `marshalStoryLineLimit`.
   `Repairs` counts the rounds whose first cause is `review`, `ci` or `conflict`.
   `SettledAt` is the last line's time when the item's state is `closed`.
6. Tests: `TestMarshalStoryOfARepairedItem` (approved, first round, review, a round
   caused by review, review, `set_ready`, `completion_merge_confirmed`, then
   `pr_closed`: the exact list of texts, one Merged, `Repairs` 1, settled);
   `TestMarshalStorySkipsInternalEntries` (`park`, `spawn`, `retirement_due`,
   `turn_collecting`, `recovery` and `route_changed` make no line);
   `TestMarshalStoryBy` (the person, an MCP client, Marshal's own limits);
   `TestMarshalStoryNeedsYou` (a question, `worker_failed`, and a `restack_conflict`
   that names an effect, which makes no line); `TestMarshalStoryNone` (a draft, and a
   discarded item).

**Verify.**
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`, then
`go test ./web/bridge/ -run TestMarshalStory`

## Task 2: The stories are served

**Goal.** `GET /api/marshal/stories` answers quickly however long the journal is.

**Files.** `web/bridge/marshal_stories.go`, `web/bridge/marshal_stories_test.go`,
`web/bridge/coordinator.go`, `web/bridge/marshal_routes.go`,
`web/bridge/marshal_routes_test.go`.

**Steps.**

1. `marshalStoryCache.read` holds its mutex throughout. It calls
   `ChangedSince(c.seq)`, replaces or removes each returned item's story, and stores
   the returned sequence. When the returned sequence is lower than the stored one the
   journal is another one: clear the map and read again from 0. Never call `ListAll`:
   it copies the whole journal.
2. `marshalStoriesSince` follows `factoryTimelineSince`, with the two new windows.
3. `marshalStories`:
   - The factory is reached as `coordinatorWatchPass` reaches it, through
     `any(s.factory).(factoryChangesReader)`. Without one, or without a watch store,
     answer `errMarshalWatchUnavailable` with `writeMarshalWatchError`.
   - A bad `since` answers 400 in the same way, wrapping `errMarshalWatchInput`.
   - Add Marshal's own actions, from the store's `RecentActions`, to the story of
     their item as `marshal` lines by Marshal. The text is "Marshal tried it again",
     "Marshal checked it again" or "Marshal wrote this plan" for `retry`, `reconcile`
     and `create_draft`, and "Marshal acted on it" otherwise, then ": " and the
     action's reason when it has one. An action on an item with no story makes one,
     with the action's title.
   - Drop a `retried` line by Marshal within a minute of such an action: the action
     says the same thing with its reason.
   - Add a story for each update in the snapshot whose cause is
     `MarshalUpdateFactoryStopped`: its id is the update's, its title "The factory",
     with one `scheduler` line, "The factory stopped, or a pass was stuck", by the
     factory.
   - Sort each story's lines again and refresh `OpenedAt` and `UpdatedAt`. Keep the
     stories updated at or after the start of the window, newest first, at most
     `marshalStoriesLimit`. A kept story has all its lines.
4. Register the route in `marshalHomeRoutes`, and add it to
   `TestMarshalRoutesCheckTheirShape`.
5. Tests, on `newWatcherFixture`: `TestMarshalStoriesWindow` (a story updated before
   the window is left out; one opened before and updated inside it keeps its first
   line); `TestMarshalStoriesReadsOnlyChanges` (a counting reader: the second read
   asks from the first read's sequence, and changes only the moved item's story);
   `TestMarshalStoriesCarryMarshalsActions` (a retry reads once, with its reason);
   `TestMarshalStoriesFactoryStopped`; `TestMarshalStoriesBadSince`.

**Verify.** `go test ./web/bridge/ -run 'TestMarshalStor|TestMarshalRoutes' -race`

## Task 3: The person's own change does not wake Marshal

**Goal.** Merging a pull request makes no model call by itself.

**Files.** `web/bridge/marshal_watcher.go`, `web/bridge/marshal_watch_store.go`, and
their tests.

**Steps.**

1. `marshalPersonChange` looks at the newest history entry. It is false when there is
   none or when `marshalOwnProvenance` says it was Marshal's. It is true for an item
   whose state is `closed`, and for the kinds `approve`, `answer`, `accept`, `retry`,
   `closed_by_person`, and `stop_requested` or `stopped` when `Auto` is not set.
2. In `coordinatorWatchAdvance`, directly after `marshalNotableChanges` and before
   `if first`, set `Quiet` on each notable that names an item. It is quiet when
   `marshalPersonChange(item)` holds and `marshalFinishesCommitment` does not, with
   `nextStates` as the states: when the last item Marshal was asked to follow closes,
   it must hear, or the commitment stays open for nothing.
3. In `mergeMarshalNotables`, where a later read updates a hold's `To` and `Detail`,
   update `Quiet` too, so that the latest change decides.
4. In `marshalUpdateDue`, return false when `marshalLoud(held)` is 0. This goes after
   the `len(held) == 0` check and before the urgent loop. When an update is due it
   still carries every held change, the quiet ones included.
5. The page says "changes waiting to be told", and a quiet hold may wait for hours.
   So use `marshalLoud` in place of `len(heldNext)` for the quiet streak's three
   conditions and for `visible.Held`, and in place of `len(s.watcher.Held)` in the
   store's `Snapshot`. `FirstHeldAt` starts at the first loud hold, and is zero while
   there is none. The `len(heldNext) != heldBefore` comparisons stay, since they
   decide whether to write.
6. Tests: `TestPersonChangeIsQuiet` (a table over the kinds in step 1, and Marshal's
   own retry); `TestMergeAloneSendsNoUpdate` (a merge and an hour of passes: no
   prompt, `Held` 0, quiet checks counted); `TestQuietChangeRidesWithTheNext` (a
   merge, then another item needs input: one prompt that names both);
   `TestFinishedCommitmentWakesMarshal` (the last of a commitment's two items closes:
   one prompt; the first closing sends none).
   Existing tests that move an item to `needs_input` pass unchanged.

**Verify.** `go test ./web/bridge/ -run 'Watcher|Notable|Update|Quiet|Commitment|Person' -race`

## Task 4: Marshal says only what the list cannot

**Goal.** The instruction matches the page.

**Files.** `web/bridge/marshal_update.go`, `web/bridge/marshal_update_test.go`,
`internal/app/coordinator.go` and its test.

**Steps.**

1. In `marshalUpdatePrompt`, replace the final `WriteString`, the one that asks for
   "one short update", with this text:

   ```text
   and then write at most two sentences. The person already sees every change above in a list, so say only what the list cannot: a cause, a risk, what you did, or what you ask. Do not restate what is unchanged, and use titles and pull request numbers, never ids.
   ```

2. In `coordinationPromptAddendum`, replace the paragraph that starts "Report what
   changed and why it matters." with:

   ```text
   The person sees every change to a work item in a list beside this conversation. Do not repeat it. Say what the list cannot: why something happened, what it puts at risk, what you did about it, and what you need from them. Two sentences are usually enough for an update. When the person asks you something, answer it as fully as it needs.
   ```

3. Tests: `TestUpdatePromptShape` also checks for "at most two sentences".
   `TestCoordinationPromptLeavesTheListAlone` in `internal/app` checks that the
   addendum has "Do not repeat it" and still names `marshal_decide`.

**Verify.** `go test ./web/bridge/ -run TestUpdate` and
`go test ./internal/app/ -run Coordinat`

## Task 5: The always-on spec says so

**Goal.** The two specs agree.

**Files.** `docs/marshal-always-on/feature-spec.md`.

**Steps.**

1. In D5, add that a change the person made is held and told with the next update,
   and does not start one, unless it finishes an open commitment.
2. After D11, add D11a: the bridge serves each item's story at
   `GET /api/marshal/stories`, worked out from the journal, and names
   `docs/studio-transcripts` as the spec for it. Do not make it a Markdown link: that
   spec is committed with part 2.

**Verify.** `git diff --check`

## Final verification

- `gofmt -l web internal` prints nothing, and `go vet ./...` is clean.
- `go test ./web/bridge/ -run TestWebIsStdlibOnly`
- `CGO_ENABLED=1 go build ./cmd/marshal && go build ./cmd/webbridge`
- `scripts/test.sh`
- `cd app && flutter analyze`

**Integration.** The route is new, so a Studio that does not know it is unaffected.
`Quiet` is absent from a watch file written before it, which reads as not quiet.

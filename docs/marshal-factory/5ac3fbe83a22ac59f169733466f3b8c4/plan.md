# Marshal threads 8, daemon part: following items

**Goal.** A thread knows how its work items are doing, its agent is woken for a question it can
help with and can answer it, and Factory watch leaves those items to the thread.

**Spec.** `docs/marshal-threads/feature-spec.md`, section 8 (T30 to T34) and T35.

**Base commit.** `35977f01d` on `main`.

**Non-goals.**

- The Studio's cards and lines: a later pull request draws what this one serves.
- A new revision of a started plan as a card (T31's last sentence): its own plan, after this.
- Merging, approving, stopping or retrying by a thread. None of these is added.
- Any change to when the factory answers a question with the worker's own recommendation.

**Assumptions.**

- An item belongs to the thread named by `History[0].Provenance.ThreadID`, as
  `threadItemOwnedBy` reads it. `threadRecord.ItemIDs` stays for display and is not used here.
- `coordinatorSuperviseOnce` runs every 20 seconds and on a wake, so a question reaches its
  thread within about a minute.

## Contracts

`web/bridge/contract/thread.go`:

```go
// ThreadUpdatePrefix opens the first line of a prompt the daemon sent a thread about its
// items: "[marshal-thread-update <id>]". A client draws that turn as an update, not as the
// person's message.
const ThreadUpdatePrefix = "[marshal-thread-update "

// How a thread's item ended.
const (
	ThreadItemMerged = "merged"
	ThreadItemClosed = "closed"
)

// ThreadItem is one work item a thread made, as it stands now.
type ThreadItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// State is the factory's state of the item.
	State string `json:"state"`
	// Outcome is "merged" or "closed" once the item is closed, else "".
	Outcome string `json:"outcome,omitempty"`
	// Line is the newest line of the item's story, "" when it has none.
	Line           string    `json:"line,omitempty"`
	PullRequest    int       `json:"pullRequest,omitempty"`
	PullRequestURL string    `json:"pullRequestUrl,omitempty"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// ThreadProgress is GET /api/threads/{id}/progress: the story of each of the thread's items,
// oldest item first, whatever its age.
type ThreadProgress struct {
	Stories []MarshalStory `json:"stories"`
}
```

`contract.Thread` gains two optional fields:

```go
	// Items are the work items this thread made, oldest first, without discarded ones.
	Items []ThreadItem `json:"items,omitempty"`
	// Done is true when the thread made at least one item and every one has merged or closed.
	Done bool `json:"done,omitempty"`
```

`web/bridge/thread_items.go` (new):

```go
// threadItem is one item of a thread as the daemon keeps it between reads.
type threadItem struct {
	view     contract.ThreadItem
	story    contract.MarshalStory
	hasStory bool
	openedAt time.Time
	version  uint64
	held     bool             // a person holds the item (factoryHeld)
	decision *FactoryDecision // a copy; nil when the item asks nothing
}

// threadItemCache keeps the items threads made, by thread. It rereads only what the journal
// says changed, and keeps nothing for an item no thread made. Its zero value is ready.
type threadItemCache struct {
	mu       sync.Mutex
	seq      uint64
	byItem   map[string]string                // item ID to thread ID
	items    map[string]map[string]threadItem // thread ID to its items
	revision uint64                           // counts changes to any kept item
}

// read brings the cache up to date and answers every thread's items, oldest first, as copies,
// with the cache's revision.
func (c *threadItemCache) read(changes factoryChangesReader) (map[string][]threadItem, uint64)

// threadItemOf is one item as a thread shows it, and the thread that made it. ok is false for
// an item no thread made and for a discarded one.
func threadItemOf(item FactoryItem) (threadID string, out threadItem, ok bool)

// threadItemsFor answers one thread's items, oldest first. It is empty when the factory keeps
// no journal.
func (s *Server) threadItemsFor(threadID string) []threadItem

// threadItemsDone reports whether there is an item and every one has an outcome.
func threadItemsDone(items []threadItem) bool

// threadItemsLine says in one sentence how the items stand, "" for none.
func threadItemsLine(items []threadItem) string

// threadProgress is GET /api/threads/{id}/progress.
func (s *Server) threadProgress(w http.ResponseWriter, r *http.Request)
```

`web/bridge/thread_follow.go` (new):

```go
const (
	threadFollowName     = "follow.json"
	threadUpdateIDPrefix = "thr-upd-"
	threadToolAnswer     = "thread_answer"
	// threadFollowGather is how long a question stands before the thread is woken for it. The
	// factory answers a recommended question by itself in that time.
	threadFollowGather = 30 * time.Second
	// threadFollowQuiet is how long after the thread's last activity it may be woken.
	threadFollowQuiet = 60 * time.Second
	threadAnswerMax   = 4000 // bytes of one answer
)

// threadFollowRecord is what follow.json holds, by decision ID.
type threadFollowRecord struct {
	Version    int                  `json:"version"`
	Told       map[string]time.Time `json:"told,omitempty"`       // the thread's agent was woken for it
	HandedBack map[string]time.Time `json:"handedBack,omitempty"` // Factory watch was given it instead
}

// Follow reads a thread's follow record, an empty one when there is none.
func (s *threadStore) Follow(threadID string) (threadFollowRecord, error)

// UpdateFollow applies change to a thread's follow record and writes it. change returning
// false writes nothing.
func (s *threadStore) UpdateFollow(threadID string, change func(*threadFollowRecord) bool) error

// threadIsUpdateID reports whether a request ID is the daemon's own update to a thread.
func threadIsUpdateID(requestID string) bool

// threadWakes reports whether a decision is one a thread's agent can help with: a question
// that is not only for a person, a disputed finding, or work that does not converge.
func threadWakes(d *FactoryDecision) bool

// threadFollows reports whether a thread can look after its items' questions: it exists, is
// open and has no failure.
func threadFollows(rec threadRecord) bool

// threadUpdateID is the request ID of one update: the prefix and a hash of the decision IDs in
// order, so the same questions make the same ID.
func threadUpdateID(decisionIDs []string) string

// threadUpdatePrompt is the prompt that wakes a thread's agent.
func threadUpdatePrompt(id string, items []threadItem) string

// threadFollowPass tells clients when a thread's items changed, and wakes each thread that has
// a question it was not told about.
func (s *Server) threadFollowPass(ctx context.Context, now time.Time)

// threadMarkTold records that the thread's agent was handed an update, from the decision IDs
// its items carry now that make the same update ID. A failure is logged.
func (s *Server) threadMarkTold(threadID, requestID string)

// threadHandBack is one question whose thread cannot take it.
type threadHandBack struct {
	threadID   string
	decisionID string
	notable    marshalNotable
}

// threadHandBacks lists the open questions of threads that cannot look after them and were not
// handed back before.
func (s *Server) threadHandBacks() []threadHandBack

// threadMarkHandedBack records them as given to Factory watch. A failure is logged.
func (s *Server) threadMarkHandedBack(list []threadHandBack)

// threadReports reports whether a thread is already telling the person about this change of an
// item, so Factory watch leaves it out.
func (s *Server) threadReports(item FactoryItem) bool

// threadAnswer answers one of the thread's items' questions as the thread. It answers a
// factoryToolFailure for an item that is not the thread's, a decision that is not the one
// open, and a decision a thread may not answer.
func (s *Server) threadAnswer(ctx context.Context, rec threadRecord, itemID, decisionID, answer string) error

// threadAnswerToolDefinition is the thread_answer tool's definition.
func threadAnswerToolDefinition() map[string]any
```

Changed signature, `web/bridge/marshal_update.go`:

```go
// threads are the open threads, for the section that says who looks after what.
func marshalUpdatePrompt(id string, held []marshalNotable, watch contract.MarshalWatch, threads []contract.Thread) string
```

`threadService` gains `items threadItemCache`, and `itemsSent uint64`, used only by
`threadFollowPass`.

## Task 1: a thread's items, their stories and Done

**Goal.** `GET /api/threads` shows each thread's items, and `/progress` their stories (T30, T34).

**Files.** `web/bridge/contract/thread.go`, `web/bridge/thread_items.go`,
`web/bridge/threads.go`, `web/bridge/thread_items_test.go`,
`app/lib/src/client/contract.g.dart` (generated).

**Steps.**

1. Add the wire types and fields from Contracts, except `ThreadUpdatePrefix`, which is Task 2's.
   Regenerate the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`. Every new
   field of `Thread` is optional, so no Dart switch or fixture changes.
2. `threadItemOf` takes the story from `marshalStoryOf`. `Outcome` is set only in state
   `closed`: `merged` when the story has a line of kind `MarshalStoryMerged`, else `closed`.
   `Line` is the story's last line. `openedAt` and `UpdatedAt` are the first and last `At` in
   `History`. The pull request comes from `item.PR` when it is not nil.
3. `threadItemCache.read` follows `marshalStoryCache.read` in `marshal_stories.go`, the reset
   for a smaller sequence included. `revision` goes up when a kept item is added, removed or
   replaced.
4. `threadItemsFor` reads `s.factory` through `factoryChangesReader` by type assertion, as
   `coordinatorWatchPass` does.
5. `threadItemsLine`: count the items in these groups and join the ones that are not zero with
   ", ", in this order. When every item has an outcome, only the last two are left, and that is
   the sentence.

   | Items | Words |
   |---|---|
   | `needs_input` | `1 needs you` / `2 need you` |
   | `ready` | `1 ready to merge` |
   | any other state not in this table | `1 in progress` |
   | `draft` | `1 waiting for your approval` |
   | `stopped` | `1 paused` |
   | outcome merged | `1 merged` |
   | outcome closed | `1 closed` |

6. In `threadView` set `Items` and `Done`. In `threadState`, use `threadItemsLine` when it is
   not empty in two places: the `ThreadReadyDone` case, in place of its two sentences, and the
   last `return` of the function. The state stays `ThreadIdle`. An open, changed or partial
   card keeps its line.
7. Add the route `GET /api/threads/{id}/progress` in `threadRoutes`. An unknown thread is 404
   through `writeThreadError`. `Stories` is never null.

**Tests**, in `thread_items_test.go`, with `newThreadReadyFixture` and `makeTwoPlanCard` for
items a thread made:

- `TestThreadItemsAreTheThreadsOwn`: items of two threads and one of no thread; each thread
  lists its own, oldest first.
- `TestThreadItemsLeaveOutDiscarded`.
- `TestThreadItemOutcome`: a merged and a closed item have their outcome; a running one none.
- `TestThreadDone`: false with no items, false with one still open, true when all ended.
- `TestThreadItemsLine`: a table over the groups, with one and with two of each, and one mix.
- `TestThreadLineFollowsItsItems`: after a finished press the thread's line is the items'; an
  open card's line wins over it.
- `TestThreadProgressRoute`: the stories of the thread's items, an old one included; `[]` for a
  thread with none; 404 for an unknown thread.
- `TestThreadItemCacheReadsOnlyChanges`: with `countingStoryReader`, a second read asks from the
  last sequence and the revision does not move.

**Verify.** `go test ./web/bridge ./web/bridge/contract/... -run 'Thread|Dart|Contract' -count=1`
passes.

## Task 2: waking the thread

**Goal.** An open question of a thread's item becomes one turn of its agent (T31, T35).

**Files.** `web/bridge/contract/thread.go`, `web/bridge/thread_follow.go`,
`web/bridge/thread_store.go`, `web/bridge/threads.go`, `web/bridge/coordinator_supervise.go`,
`web/bridge/thread_follow_test.go`.

**Steps.**

1. Add `ThreadUpdatePrefix`. `Follow` and `UpdateFollow` read and write `follow.json` in the
   thread's folder under the store's mutex with `coordinatorWriteAtomic`.
2. `threadWakes` is true for kind `question` without `PersonOnly`, `factoryDisputeKind`,
   `not_converging` and `no_progress`. Everything else is false.
3. `threadFollowPass`, for each thread in the store:
   1. Skip it when `threadFollows` is false.
   2. Take its items where `threadWakes(decision)`, `held` is false, the decision's `CreatedAt`
      is at least `threadFollowGather` ago, and its ID is not in `Told`. Skip the thread when
      none is left.
   3. Skip it when a message is pending, when its session is busy (`threadRegistry` and
      `registrySessionBusy`), when a request waits on the person, or when `ActiveAt` is less
      than `threadFollowQuiet` ago.
   4. Store one message with `PutPending`: request ID `threadUpdateID` of the decision IDs in
      item order, text `threadUpdatePrompt`. Then call `threadDeliver`.

   Before that loop, read the item cache, and when its revision differs from `itemsSent` store
   it there and call `threadUpdated` once.
4. Call `s.threadFollowPass(ctx, s.coordinatorNow())` in `coordinatorSuperviseOnce` directly
   after each of the two calls of `threadPass`.
5. In `threadStore`:
   - `PutPending`: when the waiting message is an update and the new one is not, the new one
     replaces it. A person is never told the thread is busy because of an update. The question
     is not in `Told`, so a later pass wakes the thread again.
   - `ClearPending` and `ResolveDeliveredPending`: an update's text is not added to the recent
     messages, which are the person's.
6. In `threadDeliver`, for a message with an update ID only:
   - After the message is admitted, or is a replay, call `threadMarkTold` before the pending
     message is cleared. A crash between the two sends the same ID again, and its receipt
     answers it.
   - When it cannot be delivered (the `threadEnsure` error that counts as a failed attempt, and
     the `default` case of the admission error), drop it with `DropPending` after the failure is
     recorded, so the thread does not keep trying in place of Factory watch.
   - On `errSendRequestConflict`, call `threadMarkTold` and drop it, and record no failure: the
     same questions were already sent.
7. `threadUpdatePrompt` is laid out as `marshalUpdatePrompt` is: the prefix line, one sentence
   that what follows is data, a fence, then the daemon's instruction. Every value from an item
   goes through `marshalUpdateQuote`. In the fence, for each item: its title, item ID, decision
   ID, the decision's kind, question, reason, and each choice's label. After the fence, exactly:

   ```
   These work items were made from this thread's plans, and each waits on an answer. Read the item with factory_get, and the plan and spec with thread_read_document. If what was agreed in this thread or its documents settles it, answer with thread_answer and say in one line what you answered. If it does not, ask the person, with the answer you recommend first. Never guess. Work that does not converge takes no answer from you: say in two sentences what is wrong and what you recommend. Use titles, never ids, when you write to the person.
   ```

**Tests**, in `thread_follow_test.go`:

- `TestThreadWakes`: a table over the kinds above, `PersonOnly`, `recovery`, `ci_wait`,
  `worker_failed` and nil.
- `TestThreadIsWokenForAQuestion`: one turn, whose text has the prefix, the question and the
  choices.
- `TestThreadIsWokenOnce`: a second pass, and a pass after the store is opened again, send
  nothing.
- `TestThreadIsNotWokenEarly`: nothing before `threadFollowGather`, nor within
  `threadFollowQuiet` of activity.
- `TestThreadIsNotWokenDuringATurn`: nothing while its session is busy; the update after.
- `TestThreadIsNotWokenForAHeldItem`.
- `TestTwoQuestionsMakeOneUpdate`.
- `TestAPersonsMessageReplacesAnUpdate`: the post answers 202, the person's text is what is
  sent, and the update comes in a later pass.
- `TestAnUpdateIsNotTheirMessage`: the recent messages do not have the update's text.
- `TestAnUpdateThatCannotBeSentIsDropped`: with `failRoot`, no message is left waiting and the
  thread shows the failure.
- `TestAnUpdateSurvivesACrash`: the update is admitted, the pending file is put back, and the
  store opened again; nothing is sent twice and the question is told.
- `TestThreadUpdateFencesItsData`: a question that holds a code fence and an instruction stays
  inside the fence.
- `TestThreadItemsAnnounceChanges`: an item's change emits one threads delta; a pass without a
  change emits none.

**Verify.** `go test ./web/bridge -run 'Thread|Update' -count=1` passes.

## Task 3: answering

**Goal.** A thread's agent can answer its own items' questions and nothing else (T31).

**Files.** `web/bridge/thread_follow.go`, `web/bridge/thread_access.go`,
`internal/app/planning.go`, `web/bridge/thread_answer_test.go`, and the prompt's test in
`internal/app`.

**Steps.**

1. Add `threadToolAnswer` to `threadTools`, to the names `threadToolCall` serves, and its
   definition to `threadMCPToolDefinitions`. Its arguments are `itemId`, `decisionId` and
   `answer`, all required strings, with no others allowed. Description: `Answer the question one
   of this thread's work items waits on, when what was agreed here settles it. For a disputed
   finding the answer is one of the choices it offers.`
2. `threadAnswer`, in this order:
   1. `s.factory.Get(itemID)`; an error, or `threadItemOwnedBy` false, is `errThreadItemNotFound`.
      Both answer the same, so a thread learns nothing about other items.
   2. No open decision, or another ID than the one given: a conflict, `The question was already
      answered.`
   3. Kind `question` with `PersonOnly`: denied, `Only the person can answer this. Ask them.`
   4. Kind `factoryDisputeKind`: only `factoryDisputeSideImplementer` or
      `factoryDisputeSideReviewer`; anything else, `factoryDisputeStop` included, is invalid
      input that names the two.
   5. Any other kind than `question`: denied, `This is not a question you can answer. Tell the
      person what you recommend.`
   6. An empty answer, or one over `threadAnswerMax`, is invalid input.
   7. `s.factory.CommandAuthorized` with kind `answer`, `ExpectedVersion` the version just read,
      and request ID `rec.ID + ":" + decisionID + ":answer"`. The principal is
      `ClientID: "thread:" + rec.ID`, the project ID of `item.History[0].Provenance`, action
      `factoryCapabilityAnswerQuestion`, and `ThreadID`. This is how `threadReadyPress` builds
      its own. A factory refusal answers through `factoryFailureOf`.

   `limitThreadAccess` keeps `AnswerQuestion` off. `factory_answer_question` stays refused to a
   thread, and this tool is the only way in.
3. In `planningRoleText`, after the paragraph that begins `Check each plan with`, add:

   ```
   Once plans are started, Marshal wakes you when one of their work items asks something. Answer with thread_answer only when the documents or this talk already settle it. Otherwise ask the person.
   ```

**Tests**, in `thread_answer_test.go`:

- `TestThreadAnswersItsItem`: the item leaves `needs_input`, and its journal entry carries the
  thread's ID.
- `TestThreadCannotAnswerOthers`: another thread's item, one no thread made and an unknown one
  give the same answer.
- `TestThreadCannotAnswerForAPerson`: `PersonOnly`.
- `TestThreadAnswersADispute`: each side works; `Stop` and free text are refused.
- `TestThreadCannotSettleOtherStops`: `not_converging`, `recovery` and `ci_wait`.
- `TestThreadAnswerIsNotLate`: an old decision ID is a conflict and changes nothing.
- `TestThreadStillCannotUseFactoryAnswer`: `factory_answer_question` is refused to a thread.
- `TestClosedThreadCannotAnswer`.

`TestThreadToolListIsExact` compares with `threadTools` and passes unchanged. In `internal/app`,
extend the existing test of the planning prompt to find `thread_answer`.

**Verify.** `go test ./web/bridge ./internal/app -run 'Thread|Planning' -count=1` passes.

## Task 4: one owner each

**Goal.** Factory watch leaves out what a thread reports, and takes what a thread cannot (T32).

**Files.** `web/bridge/marshal_watcher.go`, `web/bridge/marshal_update.go`,
`web/bridge/thread_follow.go`, `web/bridge/marshal_update_test.go`,
`web/bridge/thread_watch_test.go`.

**Steps.**

1. `threadReports(item)` is true when the item's thread passes `threadFollows` and either the
   item is `ready` or `closed`, or it is `needs_input` with a decision that `threadWakes`.
   Recovering, stopped and every other stop stay Factory watch's.
2. In `coordinatorWatchAdvance`, directly after `marshalNotableChanges` answers, drop the
   notables of items where `threadReports` is true, unless the item is in
   `store.openCommitmentItemsLocked()`: the person asked Factory watch about that one.
   `state.States` still records the item's state. `marshalNotableChanges` does not change.
3. `threadHandBacks` lists the items whose thread fails `threadFollows`, or is gone, with a
   decision that `threadWakes` and is not in `HandedBack`. The notable's `From` is empty, `To`
   is the item's state, and `Detail` is `its thread could not take its question`. A thread that
   was deleted has no folder to record this in, but a thread with items cannot be deleted, so
   skip an item whose thread is not in the store.
4. In `coordinatorWatchPass`, read `threadHandBacks` before `WatcherApply` and pass the list to
   `coordinatorWatchAdvance` as a new last parameter. There, append their notables after the
   `if first` block that clears `notables`, and only when it is not the first pass.
   `mergeMarshalNotables` keeps one per item. After `WatcherApply` succeeds, and when it was not
   the first pass, call `threadMarkHandedBack`. It must come after: a pass whose state was not
   kept has told nobody.

   `WatcherApply` holds the watch store's mutex. The thread store's mutex may be taken inside
   it, and nothing takes them the other way round. Never take `lockThread` in this pass.
5. `marshalUpdatePrompt` gains a section after `Decisions waiting for the person`, headed
   `Threads the person has open`, with one line for each thread that is not closed: its title,
   its line, and the titles of its items, all through `marshalUpdateQuote`, at most
   `marshalNotableMax` threads, and `(none)` when there are none. `marshalSendUpdate` passes the
   threads' views. In the closing instruction, before `Do not restate`, add: `A thread looks
   after the questions about its own plans, so leave those to it unless one is listed above. `
   Change the test calls to the new signature.

**Tests**, in `thread_watch_test.go`:

- `TestWatchLeavesAThreadsItems`: ready, closed and a question on a followed thread's item hold
  nothing.
- `TestWatchKeepsMechanicalStops`: recovering, and `needs_input` with `ci_wait`, on the same
  item are held.
- `TestWatchKeepsItemsItWasAskedAbout`: an item in an open commitment is held.
- `TestWatchTakesAClosedThreadsQuestion`: the thread closes with a question open; one notable,
  and none on the next pass.
- `TestWatchTakesAFailedThreadsQuestion`: the same for a thread with a failure, when the
  question came before the failure.
- `TestWatchHandsBackOnlyWhatWasKept`: `WatcherApply` fails; the next pass offers it again.

In `marshal_update_test.go`: `TestUpdateNamesOpenThreads`, with a closed thread left out and a
title that holds a fence kept inside the data.

**Verify.** `go test ./web/bridge -run 'Watch|Update|Thread|Stories' -count=1` passes.

## Final verification

- `gofmt -l web internal` prints nothing and `go vet ./...` passes.
- `go test ./web/... ./internal/app/... -count=1` and `go test -race ./web/bridge -run
  'Thread|Watch|Update' -count=1` pass.
- `scripts/test.sh` passes.
- In `app/`: `flutter analyze` reports nothing, infos included, and `flutter test` passes.

## Integration note

Until the Studio's part ships, a woken thread shows the update's text as if the person had sent
it. Nothing else in the Studio changes. The Studio's part draws `items`, `done`, `/progress` and
turns that begin with `ThreadUpdatePrefix`.

# Transcripts open fast: plan

- **Goal:** an idle conversation shows its saved messages at once, and a transcript is not downloaded twice.
- **Spec:** `docs/transcript-opens-fast/feature-spec.md` (F1–F5, D1–D5)
- **Base commit:** `f54abe1e4` on `main`. Every anchor was checked there. This item needs "Studio: pages keep their shape while they load", which adds `StackStore.connecting`, `ThreadComposer.connection` and `_refusal` in `thread_screen.dart`. Start from a branch that has it.
- **Non-goals:** starting agents faster, saving transcripts on the phone or browser between visits, a containerized agent's history, a factory worker's page.
- **Assumptions:** `marshal transcript <session>` answers for a thread's session when it is run in the thread's work directory. This was checked on two idle threads of a live daemon, in 0.04 and 0.02 seconds.

Read `docs/studio-flutter/design-system.md` before changing anything under
`app/lib/src/ui/`. Use only the kit and `tokens.dart`; write no other number or
colour. `web/` is standard library only.

## Contracts

In a new file, `web/bridge/contract/saved_transcript.go`:

```go
// SavedTranscript is a session's transcript as its project's database holds it,
// read without starting, resuming or attaching anything.
type SavedTranscript struct {
	// SessionID is the session the answer is for.
	SessionID string `json:"sessionId"`
	// State is "live" (the session is open: read its stack instead), "saved"
	// (Stack is the stored transcript) or "unavailable" (Reason says why).
	State string `json:"state"`
	// Stack is the stored transcript, as session/stack would answer it, for
	// State "saved". Its revision means nothing to the live transcript's.
	Stack *StackSnapshot `json:"stack,omitempty"`
	// Reason is the bridge's words for State "unavailable".
	Reason string `json:"reason,omitempty"`
}
```

In a new file, `web/bridge/saved_transcript.go`:

```go
// The states a saved transcript's read answers with.
const (
	savedLive        = "live"
	savedStored      = "saved"
	savedUnavailable = "unavailable"
)

// SavedTranscript reads the stored transcript of id, a session id or an agent
// id. threadDir answers the work directory of the thread whose session id is,
// and false when there is none; nil means the caller has no threads. It never
// starts, resumes, loads or attaches anything. ErrUnknownSession is an id
// nothing on this daemon names, and the control agent's own sessions.
func (f *Fleet) SavedTranscript(ctx context.Context, id string, threadDir func(sessionID string) (string, bool)) (contract.SavedTranscript, error)

// clientSessionLive reports whether a running project or thread child tracks id
// as a client's session. It reads each child under its own lock and starts none.
func (f *Fleet) clientSessionLive(id string) bool

// threadSessionDir is the work directory of the thread whose session is id.
func (s *Server) threadSessionDir(id string) (string, bool)

// sessionSaved serves GET /api/sessions/{id}/saved: 404 for an unknown session,
// and 200 with a state for everything else.
func (s *Server) sessionSaved(w http.ResponseWriter, r *http.Request)
```

In `app/lib/src/client/bridge_client.dart`:

```dart
/// A transcript's tree, or that it is the one the caller already holds.
class StackRead {
  const StackRead({this.snapshot, this.etag = ''});

  /// Null when the bridge answered that nothing changed.
  final StackSnapshot? snapshot;

  /// The validator of what the caller now holds; empty from a bridge that
  /// sends none.
  final String etag;
}

/// GET /api/sessions/{id}/stack, naming the tree the caller holds with [etag].
Future<StackRead> stackRead(String sessionId, {int subagentId = 0, String? etag});

/// GET /api/sessions/{id}/saved: the stored transcript, which starts nothing.
Future<SavedTranscript> savedTranscript(String sessionId);
```

In `app/lib/src/model/stack_store.dart`, two optional named parameters of the
`StackStore` constructor:

```dart
/// Reads the tree, given the validator of the one held or null. A test may pass
/// [fetcher] instead, which is then asked for the whole tree every time.
Future<StackRead> Function(String sessionId, int subagentId, String? etag)? reader,

/// Reads the stored transcript while [opener] runs. Null reads none.
Future<SavedTranscript> Function()? saved,
```

and on `StackCache`:

```dart
/// Whether a tree is held for this transcript.
bool holds(String host, String sessionId, {int subagentId = 0});

/// Keeps [snapshot] for this transcript unless a tree is already held: what a
/// page showed is never replaced by what was read ahead of one. [etag] is its
/// validator, empty for a stored transcript.
void keep(String host, String sessionId, StackSnapshot snapshot, {String etag = ''});
```

`StackStore.connecting` becomes:

```dart
bool get connecting =>
    _openEvents != null &&
    (_status == StackStatus.loading ||
        opener != null && _keptSince != null && _status == StackStatus.ready);
```

In a new file, `app/lib/src/model/transcript_warmer.dart`:

```dart
/// Reads a conversation's transcript ahead of its page (spec F5). It asks the
/// saved read first, and the live one only when that says the session is open,
/// so it never starts an agent (D1).
class TranscriptWarmer {
  TranscriptWarmer({
    required this.cache,
    required this.saved,
    required this.stack,
    DateTime Function()? now,
  });

  final StackCache cache;
  final Future<SavedTranscript> Function(String host, String sessionId) saved;
  final Future<StackRead> Function(String host, String sessionId) stack;

  /// Reads one transcript into [cache]. It does nothing when one is held, while
  /// another read is running, or within thirty seconds of the last try for the
  /// same transcript. A failure is dropped: the page reads for itself.
  Future<void> warm(String host, String sessionId);
}
```

In `app/lib/src/ui/kit/press.dart`, an optional parameter of `Press`, passed
through by `ThreadRow.onIntent` and `TalkRow.onIntent`:

```dart
/// Told once when the pointer has rested on the control for `Motion.fast`, or
/// when it is pressed, whichever is first: a person is about to open it. It is
/// told again only after the pointer has left. It changes nothing on screen.
final VoidCallback? onIntent;
```

In a new file, `app/lib/src/ui/thread/reconnecting_line.dart`:

```dart
/// The line above a message box while saved messages are shown and the session
/// is not open yet (spec F2, F3). It draws nothing in any other state.
class ReconnectingLine extends StatelessWidget {
  const ReconnectingLine({
    super.key,
    required this.store,
    required this.lastActive,
    required this.now,
  });

  final StackStore store;

  /// When the conversation last did something, or null when nobody knows.
  final DateTime? lastActive;
  final DateTime now;
}
```

## Task 1: the daemon reads a saved transcript

**Goal:** `GET /api/sessions/{id}/saved` answers without starting anything.

**Files:** `web/bridge/contract/saved_transcript.go`, `web/bridge/contract/fixture_test.go`, `test/contract/savedtranscript.json`, `web/bridge/saved_transcript.go`, `web/bridge/saved_transcript_test.go`, `web/bridge/http.go`, `app/lib/src/client/contract.g.dart`, `app/test/client/contract_fixture_test.dart`

**Steps:**

1. Add the contract type. Add a fixture file `test/contract/savedtranscript.json`, shaped as `test/contract/factorytranscript.json` is, with one answer of each state, and name it in the file list and the type in the type table of `fixture_test.go`. Regenerate the Dart module with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`, and add the file and the type to the same two lists in `app/test/client/contract_fixture_test.dart`.
2. Write `clientSessionLive` as the loop at the end of `Fleet.ResolveSession`, and make `ResolveSession` keep its own loop, which also needs the registry it finds.
3. Write `SavedTranscript` in this order. The order matters: `Fleet.ResolveSession` and `Fleet.RuntimeForSession` start an idle agent, so neither is called here.
   1. `factoryWorkerForTranscript(id)` finds a factory worker: answer `FactoryWorkerTranscript`, with `parked` turned into `saved`.
   2. Find an agent whose `ID` or `SessionID` is `id` in `f.ws.Agents()`. When `runtimeForAgent(a.ID)` has no error, answer `live`. An agent with a `Workspace` is `unavailable`: "the agent ran in a container, and its history stays inside it while it is not running". Otherwise its directory is `a.Project` and its session `a.SessionID`; an empty one of either is `unavailable`: "the agent has no saved session".
   3. `clientSessionLive(id)` is true: answer `live`.
   4. `threadDir(id)` names a directory: use it.
   5. `ownedSessions()` holds `id`: return `ErrUnknownSession`.
   6. `rootOfSession(ctx, id)` names the project, or its error is returned.
4. Read with `f.readTranscript`, or `f.readStoredTranscript` when it is nil, exactly as `FactoryWorkerTranscript` does, with the same check that the answer is for the session asked for. A read that fails is `unavailable` with `firstLine` of its error.
5. Write `threadSessionDir` from `s.threadAvailable()` and `svc.store.List()`: the record whose `SessionID` is `id`, with `svc.store.WorkDir(rec.ID)`. A closed thread counts. An error from `threadAvailable` answers false.
6. Register the route in `http.go` directly after `"GET /api/sessions/{id}/stack"`. A nil fleet answers `unavailable`. Answer with `writeJSON`.

**Tests**, in `web/bridge/saved_transcript_test.go`, reusing `newTranscriptFleet`, `stackJSON` and `assertNothingStarted` from `factory_worker_transcript_test.go`:

- `TestSavedTranscriptOfAThread`: a thread's session is read from the thread's work directory and answers `saved`; nothing was started.
- `TestSavedTranscriptOfAProjectSession`: an id in the session listing is read from its project's root.
- `TestSavedTranscriptOfAnIdleAgent`: an agent that is not running, asked by agent id and by session id, is read from its project and is not started.
- `TestSavedTranscriptOfAnOpenSession`: a session a running child tracks answers `live` and nothing is read.
- `TestSavedTranscriptOfAContainerAgent`: `unavailable`, and nothing is read.
- `TestSavedTranscriptThatCannotBeRead`: the reader's error is the reason, on one line.
- `TestSavedTranscriptOfNothing`: an unknown id and the control agent's session both answer 404 over HTTP.

**Verify:** `go test ./web/bridge -run 'TestSavedTranscript|TestParkedWorker|TestLiveWorker'`, `go test ./web/bridge/contract/...` and `go vet ./web/...` pass.

**Commit:** `transcript-opens-fast: task 1 — a saved transcript can be read`, with the trailer `Plan-step: 1`.

## Task 2: the daemon says when a transcript has not changed

**Goal:** a second fetch of the same tree has no body.

**Files:** `web/bridge/http.go`, `web/bridge/http_stack_etag_test.go`

**Steps:**

1. In `sessionStack`, replace `writeRaw(w, result)` with `writeJSONConditional(w, r, result)`. `result` is a `json.RawMessage`, which it marshals as it is. `writeRaw` stays for its other callers.

**Tests**, in the new file:

- `TestStackAnswersNotModified`: the first read has an `ETag`; a second that sends it in `If-None-Match` answers 304 with no body; after the child's answer changes, it answers 200 with a different `ETag`.
- `TestStackWithoutAValidator`: a read with no `If-None-Match` answers the whole tree.

**Verify:** `go test ./web/bridge -run 'Stack'` passes.

**Commit:** `transcript-opens-fast: task 2 — an unchanged transcript is not sent again`, with the trailer `Plan-step: 2`.

## Task 3: the app's two reads

**Goal:** the client can make both requests.

**Files:** `app/lib/src/client/bridge_client.dart`, `app/test/client/client_calls.dart`, `app/test/client/requests_test.dart`, `web/bridge/testdata/studio_requests.json`

**Steps:**

1. Write `StackRead`, `stackRead` and `savedTranscript`. `stackRead` follows `factoryItemSummaries`: `headers: {'If-None-Match': ?etag}`, and `response.notModified` answers a `StackRead` with no snapshot and the `etag` that was sent. An empty `etag` is sent as no header.
2. Keep `stack`: its tests and the live test use it.
3. Add both calls to `client_calls.dart` and `requests_test.dart` beside `'stack'`, and regenerate the request list with `UPDATE_STUDIO_REQUESTS=1`, as the note at the head of `requests_test.dart` says.

**Tests**, in `requests_test.dart` or the client test file beside the one for `factoryItemSummaries`:

- `a stack read names what it holds`: the header is sent, a 304 answers no snapshot and the same validator, and a 200 answers both new.

**Verify:** `cd app && flutter test test/client` and, at the root, `go test ./web/bridge -run Studio` pass.

**Commit:** `transcript-opens-fast: task 3 — the app can ask for both`, with the trailer `Plan-step: 3`.

## Task 4: a store shows what is saved while it opens

**Goal:** `StackStore` draws a saved tree at once and replaces it with the live one.

**Files:** `app/lib/src/model/stack_store.dart`, `app/lib/src/model/talk_desk.dart`, `app/lib/main.dart`, `app/test/model/stack_store_test.dart`

**Steps:**

1. Add `reader` and `saved`. With no `reader`, a given `fetcher` is wrapped to answer a `StackRead` with an empty validator, and otherwise `client.stackRead` is used.
2. The store holds `_etag`, the validator of exactly the tree it holds. Set it when a snapshot is applied. Clear it when a patch is applied, when the nodes are cleared and when a saved tree is adopted: from then on the tree is not the one that validator names. `_fetchOnce` sends it when it is not empty.
3. In `_fetchOnce`, an answer with no snapshot means the held tree is current: take the kept revision if the tree came from the cache, clear `_failure` and `_keptSince`, set `ready`, call `_remember()` and notify. The generation and disposal checks come first, as they do for a snapshot.
4. `_Cached` also holds the revision and the validator. `_restore` keeps `_rev` at 0, as its comment requires, takes the validator, and remembers the cached revision for step 3 alone.
5. In `_openThenFollow`, when nothing is held after `_restore`, start `saved` without waiting for it, and then run the opener. When it answers `saved` and the store is not disposed, is still `loading` and holds no nodes, adopt the tree: nodes, roots, `_keptSince` set to now, status `ready`, notify. Any other state, and any error, changes nothing.
6. A tree that is held survives a failed opening. `_open` still sets `error`, and the nodes stay. In `_openThenFollow`, a store with `_keptSince` set goes back to `ready` when it is tried again.
7. In `_failed`, a store with an `opener` and `_keptSince` set does not return early on `ready`: it records the failure and sets `error`. Without this a conversation whose first live read failed would say "Reconnecting…" for ever.
8. Pass `saved` where an `opener` is passed: in `TalkDesk.storeFor`, and in `main.dart`'s `threadStore` for a session.

**Tests**, in `app/test/model/stack_store_test.dart`:

- `a saved transcript shows while the session opens`: the opener has not answered: the saved nodes are held, the status is `ready` and `connecting` is true.
- `the live transcript replaces the saved one`: after the opener and the fetch answer, only the live nodes are held and `connecting` is false.
- `a saved answer that comes late is dropped`: the live tree arrived first and stays.
- `a session that cannot be opened keeps its saved messages`: status `error`, the bridge's words in `failure`, the nodes still held; `reopen()` that works then shows the live tree.
- `a first live read that fails says so`: with a saved tree held, a failed fetch gives `error`.
- `the second read names the tree it holds`: with `reader`, the first call has no validator, the call made when the stream connects sends the first answer's, and a 304 leaves the nodes as they are.
- `a patch drops the validator`: after a patch, the next read sends none.
- `a transcript opened again is current on a 304`: from the cache, a 304 clears `keptSince`, and a patch with the next revision is applied with no other read.

**Verify:** `cd app && flutter test test/model test/ui/talk/thread_open_test.dart test/ui/thread/feel_test.dart` passes.

**Commit:** `transcript-opens-fast: task 4 — saved messages show while a session opens`, with the trailer `Plan-step: 4`.

## Task 5: the line above the message box

**Goal:** the page says that it is reconnecting, and what to do when it cannot.

**Files:** `app/lib/src/ui/thread/reconnecting_line.dart`, `app/lib/src/ui/thread/thread_screen.dart`, `app/lib/src/ui/thread/transcript.dart`, `app/lib/src/ui/marshal/talk_page.dart`, `docs/studio-flutter/design-system.md`, `app/test/support/screens.dart`, `app/test/support/talk_screens.dart`, `app/test/ui/thread/reconnecting_test.dart`

**Steps:**

1. Write `ReconnectingLine`, listening to the store. All its text is `small`.
   - `store.connecting` with nodes held: `Dot(Status.idle)`, "Reconnecting… You can start typing." in `muted`, and at the right end "Saved 13h ago" in `muted`, with `relativeAge(lastActive, now)`. The age is left out when `lastActive` is null, and gives way first when there is no room.
   - `error` or `gone` with nodes held: the store's `failure`, or "This agent was closed while idle." for `gone`, or "The agent could not be reached." for an error with no words, in `err`, and a `Btn` at the right end, *Reopen* for `gone` and *Try again* otherwise, that calls `store.reopen()`.
   - Anything else: `SizedBox.shrink()`.
2. In `thread_screen.dart`, `_refusal` answers null for `error` and `gone` when the store holds nodes, so the messages stay. Draw the line directly above `_composer()`, in its width and side padding, with `widget.thread.lastActive`.
3. In `talk_page.dart`, replace the `Row` under `if (held && storeReason != null)` with the line, so there is one of it, in the same place, with `DateTime.tryParse(thread.activeAt)`. Check that the words that `Row` showed are the line's.
4. In `transcript.dart`, the `StateMessage.stale` for `keptSince` is drawn only when `store.opener == null`: a store with an opener says it in the line. The `Transcript` a person reads does not move when the live tree arrives.
5. Name the line in the design system's §7, under *stale*: a conversation being reopened says so above its message box, and not over its messages.
6. Add two screen cases with fixtures: a session reconnecting, in `screens.dart`, and a Marshal thread reconnecting, in `talk_screens.dart`, each also in its failed state.

**Tests**, in `app/test/ui/thread/reconnecting_test.dart`:

- `saved messages show with the line above the box`: for an agent's page and a Marshal thread: a saved message, "Reconnecting… You can start typing." and "Saved 13h ago" are on screen; the field takes text; Enter posts nothing.
- `the line goes when it is connected`: the line is gone, the text typed is still in the field, and Enter sends it.
- `a failed opening keeps the messages`: the reason, *Try again* and the saved message are all on screen, and *Try again* opens the session again.
- `the messages do not move when the live ones arrive`: the same rows saved and live: the last message's position from the bottom of the list is the same before and after.
- `the line fits a phone at large text`: 390 wide at text scale 2, no exception.

**Verify:** `cd app && flutter test test/ui/thread test/ui/talk test/states_test.dart test/tooltips_test.dart` passes.

**Commit:** `transcript-opens-fast: task 5 — the reconnecting line`, with the trailer `Plan-step: 5`.

## Task 6: reading ahead

**Goal:** a conversation a person is about to open is already being read.

**Files:** `app/lib/src/model/transcript_warmer.dart`, `app/lib/src/model/stack_store.dart`, `app/lib/src/ui/kit/press.dart`, `app/lib/src/ui/kit/thread_row.dart`, `app/lib/src/ui/kit/talk_row.dart`, `app/lib/src/ui/shell/sidebar.dart`, `app/lib/src/ui/shell/shell.dart`, `app/lib/src/ui/marshal/talk_list.dart`, `app/lib/main.dart`, `docs/studio-flutter/design-system.md`, `app/test/model/transcript_warmer_test.dart`, `app/test/kit/thread_row_test.dart`

**Steps:**

1. Add `StackCache.holds` and `keep`. `keep` builds the same `_Cached` as `_remember`, through one shared helper that turns a snapshot into nodes, and evicts the oldest in the same way.
2. Write `TranscriptWarmer`. A `saved` answer is kept with no validator, and a `live` one is followed by `stack`, kept with its own. An `unavailable` one keeps nothing.
3. Add `Press.onIntent`. The timer starts on pointer enter and is cancelled on exit and on dispose; pointer down tells it at once. A disabled control never tells it. Pass it through `ThreadRow` and `TalkRow`, and name it in their §5 rows.
4. In `main.dart`, build one warmer over `stacks` with `savedTranscript` and `stackRead` of the host's client, and hand `warm` to the shell in the services that carry `threadStore`, as an optional function of a host and a session id.
5. In `sidebar.dart`, `_threadRow` passes `onIntent` with the thread's host and id. In `talk_list.dart` the thread rows pass the thread's host and its `sessionID`, and nothing when it has none.
6. The key must be the one the page reads. `threadStore` and `TalkDesk.storeFor` build `StackStore` with `host:` and the session id; use the same two values.

**Tests:**

- `transcript_warmer_test.dart`: `an idle conversation is read from what is saved`, where `stack` is never called; `a running one is read live`, only after `saved` said so; `one that is held is not read`; `one try in thirty seconds`; `a failure is quiet`; `a store opened after shows it at once`, with a `StackStore` over the same cache.
- `thread_row_test.dart`: `resting on a row tells it once`; `passing over a row tells nothing`; `a press tells it before the tap`; `a row that goes away tells nothing`.

**Verify:** `cd app && flutter test test/model test/kit test/ui/shell test/ui/talk test/boundary_test.dart` passes.

**Commit:** `transcript-opens-fast: task 6 — reading ahead`, with the trailer `Plan-step: 6`.

## Final verification

1. In `app/`: `flutter analyze`, `dart format --set-exit-if-changed .`, `flutter test --exclude-tags browser`.
2. At the root: `gofmt -l .` prints nothing, `go vet ./...`, `scripts/test.sh`.
3. `go test -race ./web/bridge -run 'SavedTranscript|Stack'` passes.
4. Render both reconnecting screens at both widths with `scripts/ui-shots.sh --review "<screen case name>"` and compare them with the attached picture.

## Integration note

A Studio with a daemon that has no saved read gets a 404 for it, which Task 4
drops, and no `ETag`, which Task 3 answers as an empty validator. Both then work
as they do today.

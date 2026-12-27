# Messages survive a restart, and a restart is named — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `messages-survive-restart`
**Needs:** `marshal-confirmations`, which edits `marshal_place.dart` and regenerates the Dart contract too.
**Base commit:** `main` at `700cb4f93` (#876). Anchors were checked there; the needed item's changes touch none of them.
**Skill:** `marshal-writing-plans`

## Goal

A message a person sent while an agent worked is still there after a restart, is visible while it waits, and a turn a restart
stopped says so and can be run again (R1–R5).

## Non-goals

Resuming a stopped turn at the step it reached, running anything again without the person, delaying restarts, and *Send now*
receipts after a restart.

## Assumptions (verified at the base)

- `State.steeringQueue` (`internal/app/session/steering.go`) holds waiting messages in memory. Staging moves them to
  `s.steering.stagedMsgs`; `commitSteeringSubmission` (`internal/agent/chat.go`) writes them to the transcript and calls
  `MarkSteeringSubmitted` just before the model request. The legacy path in `steeringCheckpoint`
  (`internal/agent/runner.go`) takes them with `DrainSteering` and writes them at once.
- `ResolvePendingForShutdown` (`internal/app/session/session.go`) empties the queue on a graceful shutdown.
  `EndSteeringTurn` puts unsubmitted messages back in the queue.
- `session_state` holds one JSON value per session and key. `internal/db/session_interaction.go` is the pattern.
  `loadFromDB` (`internal/app/session/messages.go`) restores todos the same way, under `s.mu`.
- `s.steeringMu` is taken before `s.mu`, never the other way round.
- The band travels in every stack snapshot and patch. `BandEvidenceOf` and `ApplyBandEvidence`
  (`internal/acp/service/band.go`) set fields read from the session; `flushProjectorFor` sends a patch when the band's JSON
  changed and the stack is marked dirty, which any session event does.
- `PushSteering` publishes only on the steering broker, which does not mark the stack dirty.
- `Transcript._pending()` draws `ThreadViewState.outgoing`, the messages this page sent and the tree does not hold yet, with
  `PendingMessage`.
- `readingLayout` (`app/lib/src/model/transcript_reading.dart`) writes "Ended without an answer" for a turn with a prompt,
  work, no answer and no end words. A restart's note is a harness notice beginning `Restarting on `, held in the turn's
  `notices`.

## Contracts

`internal/db/steering_queue.go` (new)

```go
// SaveSteeringQueue writes the messages waiting for a session's next step under
// the session_state key "steering_queue", replacing those before. No messages
// removes the row.
func (db *DB) SaveSteeringQueue(sessionID string, messages []string) error

// LoadSteeringQueue reads them, oldest first; none is an empty list. A value
// that cannot be read back is an error rather than an absence.
func (db *DB) LoadSteeringQueue(sessionID string) ([]string, error)
```

`internal/app/session/steering_store.go` (new)

```go
// saveSteering writes every message a person sent that no model request has
// carried: those staged for the running turn, then those still queued. A
// session without a database writes nothing. A failed write is logged: the
// message still waits in memory. Callers hold neither steeringMu nor mu.
func (s *State) saveSteering()

// WaitingSteering returns those same messages, oldest first, for a page to
// draw. It drains nothing.
func (s *State) WaitingSteering() []string
```

`internal/acpwire/stack.go` and `web/bridge/contract/stack.go`: `WireBand` gains

```go
	// Waiting are the messages a person sent that the agent has not read yet,
	// oldest first.
	Waiting []string `json:"waiting,omitempty"`
```

`internal/acp/service/band.go`: `BandEvidence` gains `Waiting []string`.

`app/lib/src/model/stack_store.dart`

```dart
/// The messages the agent has not read yet, oldest first, as the bridge holds
/// them. Empty for a daemon that does not say.
List<String> get waiting;
```

`app/lib/src/model/transcript_reading.dart`

```dart
/// What a turn that a restart stopped says.
const stoppedByRestart = 'Stopped by a restart';

/// The request [turnId] was started with, when it can be sent again: a
/// person's own words. Null for a turn the bridge started and for one whose
/// prompt is not in the tree.
String? promptToRunAgain(StackStore store, String turnId);
```

`app/lib/src/ui/thread/transcript.dart`: `Transcript` gains, and `MarshalPlace` forwards, one optional parameter.

```dart
/// Sends a stopped turn's request again. Null draws no button.
final void Function(String text)? onRunAgain;
```

## Task 1: waiting messages are saved and restored

**Goal:** a replaced process holds the messages the old one accepted (R1, R2).

**Files:** `internal/db/steering_queue.go`, `internal/db/steering_queue_test.go`,
`internal/app/session/steering_store.go`, `internal/app/session/steering_store_test.go`,
`internal/app/session/steering.go`, `internal/app/session/messages.go`

**Steps**

1. Write the two database functions after `session_interaction.go`. No migration: `session_state` takes any key.
2. `WaitingSteering` reads `ctl.stagedMsgs` that are neither `submitted` nor `archived`, then `steeringQueue`, under
   `steeringMu` then `mu`. `saveSteering` writes what it returns. Serialize the read and the write together with a mutex of its
   own, `steeringSaveMu`, taken before both, so an older list can never be written over a newer one.
3. Call `saveSteering` after the locks are released at the end of `PushSteering`, `DrainSteering`, `PopSteering` (when it
   returned a message), `ClearSteering`, `DrainSteeringForInterrupt`, `MarkSteeringSubmitted` (when something changed) and
   `SubmitSendNow` (when it accepted text). In `PushSteering` it comes before the broker publish, so an accepted message is on
   disk before anyone is told.
4. Do not call it from `ResolvePendingForShutdown`, `StageSteering` or `EndSteeringTurn`. The first empties memory because the
   process is ending, and the messages must outlive it. The other two only move messages between the two lists. Say this in
   one comment above the shutdown's queue clearing.
5. In `loadFromDB`, after the todos, load the messages and append each to `s.steeringQueue` with a fresh `rand.Text()` id. An
   error is logged and leaves the queue empty.

**Tests**

- `TestSteeringQueueRoundTrip`, `TestSavingNoMessagesRemovesTheRow` (`internal/db`).
- `TestWaitingMessageSurvivesARestart`: two pushes, `ResolvePendingForShutdown`, a second `New` over the same database; its
  `SteeringQueue` is both, in order.
- `TestStagedMessageSurvivesARestart`: pushed and staged but not submitted; a second state holds it.
- `TestSubmittedMessageIsNotRestored`: after `MarkSteeringSubmitted` a second state holds none.
- `TestClearedAndPoppedMessagesAreNotRestored`.
- `TestSteeringWithoutADatabase`: every call works with `Persistence{}`.

**Verify:** `go test -race ./internal/db/ ./internal/app/session/ -run 'Steering|Waiting|Staged|Submitted|Cleared'` and
`go test ./internal/agent/ -run Steer` pass.

**Commit:** `messages-survive-restart: task 1 — waiting messages are saved` with `Plan-step: 1`.

## Task 2: every page is told what waits

**Goal:** the stack's band carries the waiting messages (R3).

**Files:** `internal/acpwire/stack.go`, `internal/acp/service/band.go`, `internal/acp/service/stack_test.go`,
`internal/acp/stack_test.go`, `internal/app/session/steering.go`, `web/bridge/contract/stack.go`,
`test/contract/stack.json`, `app/lib/src/client/contract.g.dart` (generated)

**Steps**

1. Add the field to both `WireBand`s. `BandEvidenceOf` sets `Waiting` to `src.WaitingSteering()` with each text through
   `strutil.ScrubText`, nil when there are none; `ApplyBandEvidence` copies it.
2. `PushSteering`, `DrainSteering`, `PopSteering` and `ClearSteering` finish with `s.publishEvent(EventSteeringState, …)`
   carrying the current snapshot from `SteeringSnapshot()`, published whether or not the snapshot changed. That marks the
   stack dirty. Keep the broker publish they already make.
3. Add `"waiting": ["Also check the phone"]` to the band in `test/contract/stack.json`, and regenerate with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests**

- `TestStackBandCarriesWaitingMessages` (`internal/acp/service`): present after a push, absent after it is submitted.
- `TestWaitingMessageReachesASubscribedClient` (`internal/acp`): a message steered while a turn is blocked on an approval
  arrives in a stack patch, with no other event.

**Verify:** `go test ./internal/acpwire/ ./internal/acp/... ./web/bridge/contract/... ` passes.

**Commit:** `messages-survive-restart: task 2 — every page is told what waits` with `Plan-step: 2`.

## Task 3: the transcript draws them once

**Goal:** a waiting message is drawn on any page, and not twice on the page that sent it (R3).

**Files:** `app/lib/src/model/stack_store.dart`, `app/lib/src/ui/thread/transcript.dart`,
`app/test/model/stack_store_test.dart`, `app/test/ui/thread/transcript_test.dart`, `app/test/support/screens.dart`,
`docs/studio-flutter/design-system.md`

**Steps**

1. `StackStore.waiting` reads the band node's field.
2. In `_pending()`, after the outgoing messages, draw a `PendingMessage` for each waiting text that no message in
   `widget.view.outgoing` already shows. Match by trimmed text, one outgoing message for one waiting text, so two equal
   messages are drawn twice. Its status is `Waiting for the current step` while the session runs, and `Read with your next
   message` when it does not. It has no buttons.
3. Extend the count that decides whether pending rows exist wherever `view.outgoing.length` is read, so a page with waiting
   messages and no outgoing ones draws them, also when the transcript is empty.
4. Say in the design system's `PendingMessage` row that it also draws a message another page sent or one kept through a
   restart, and add the second status.

**Tests**

- `a message another page sent is drawn as waiting`; `a message this page sent is drawn once`; `two equal messages are drawn
  twice`; `a kept message in an idle session says when it is read`; `it leaves when the band stops carrying it`.

**Verify:** `cd app && flutter analyze` is clean, and
`flutter test test/model/stack_store_test.dart test/ui/thread/transcript_test.dart test/states_test.dart test/design_rules_test.dart`
passes.

**Commit:** `messages-survive-restart: task 3 — the transcript draws them` with `Plan-step: 3`.

## Task 4: a turn a restart stopped says so and can run again

**Goal:** the person knows what happened and has one button (R4, R5).

**Files:** `app/lib/src/model/transcript_reading.dart`, `app/lib/src/ui/thread/transcript.dart`,
`app/lib/src/ui/marshal/marshal_place.dart`, `app/lib/src/ui/places/marshal_place.dart`,
`app/lib/src/ui/marshal/talk_page.dart`, `app/test/model/transcript_reading_test.dart`,
`app/test/ui/thread/transcript_test.dart`, `app/test/ui/marshal_place_test.dart`, `app/test/ui/talk/` (the existing test of
the thread page), `docs/studio-flutter/design-system.md`

**Steps**

1. In `readingLayout`, where `words` is chosen: when the turn has a prompt, no answer and no end words, and one of its
   `notices` begins `Restarting on `, the words are `stoppedByRestart`, whether or not it did any work. The check for "Ended
   without an answer" follows it unchanged. A turn that is running or waiting still says neither.
2. `promptToRunAgain` returns the content of the turn's first `isPromptNode` child. It returns null when that content begins
   with `marshalUpdatePrefix`'s text (`[marshal-update `) or `[turn interrupted]`, or is blank.
3. In the `ReadingKind.end` row, when the words are `stoppedByRestart`, the row is of the last turn, `onRunAgain` is set and
   `promptToRunAgain` answers, draw a `Btn.secondary` labelled `Run again` under the words, `Space.s8` below. It calls
   `onRunAgain` and is off, reading `Sending…`, until the transcript rebuilds with a newer turn or an outgoing message fails.
   Its tooltip is `Sends the same request again. Anything already done stays done.`
4. `TalkPage` and Factory watch's region pass a callback that calls their composer's `send` with the text, and pass null when
   there is no composer, the session is running, the thread is closed, or an ask is waiting. The composer's own draft is left
   as it is: if the person has typed something, keep it. `ComposerModel.send` clears only what it was given, which the
   existing test for a sent line covers.
5. Add the row's button to the design system beside the words a turn ends with.

**Tests**

- `a restart that stopped a turn is named`: with work, and with none.
- `a restart inside a turn that went on to answer is not an ending`.
- `an update the bridge started cannot be run again`.
- `Run again sends the same words once`: two quick presses call back once.
- `only the last turn offers it`; `no callback draws no button`.
- On Factory watch and on a thread: pressing it posts the prompt, and the draft in the field stays.

**Verify:** `cd app && flutter analyze` is clean, and
`flutter test test/model/transcript_reading_test.dart test/ui/thread test/ui/talk test/ui/marshal_place_test.dart test/tooltips_test.dart test/design_rules_test.dart test/boundary_test.dart`
passes.

**Commit:** `messages-survive-restart: task 4 — a stopped turn says so` with `Plan-step: 4`.

## Final verification

```bash
gofmt -l internal web cmd
go vet ./...
CGO_ENABLED=1 go build ./cmd/marshal && go build ./cmd/webbridge
scripts/test.sh
cd app && flutter analyze && flutter test --exclude-tags browser
```

Render a stopped turn with a kept message at 390 and 1440 wide, light and dark, and look at it.

## Integration note

A message is saved until a model request is about to carry it. A process killed between writing the transcript row and
clearing the saved copy can show one message twice; losing one is worse. An older Studio ignores `waiting`. An older `marshal`
child sends none, and the page then shows only what it sent itself.

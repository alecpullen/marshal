# Marshal's confirmations reach the person, and work — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `marshal-confirmations`
**Needs:** nothing.
**Base commit:** `main` at `700cb4f93` (#876). Anchors were checked there.
**Skill:** `marshal-writing-plans`

## Goal

An action Factory watch or a thread needs a person's confirmation for is shown in the Studio, and approving it runs it
(M1–M6).

## Non-goals

The bridge's five-minute receipt lifetime, which actions need a confirmation, the terminal's card, and anything about
messages kept through a restart.

## Assumptions (verified at the base)

- `HTTPClient.Call` (`internal/tools/mcp/http_client.go`) sends a `tools/call`, reads a refusal with
  `userDirectionChallengeOf`, calls `userDirection.confirm` once, and sends the same request again with the receipt in a
  header. `userDirectionChallengeOf` decodes the expiry from `expiresAt`; the bridge writes `receiptExpiresAt`
  (`factoryToolFailure` in `web/bridge/mcp_factory_tools.go`, and the assignment refusal in `web/bridge/coordinator.go`).
- `CallToolResult.IsError` is `omitempty`, so decoding a success over an earlier refusal keeps `IsError` true when the
  answer leaves the field out.
- `confirmMarshalUserDirection` (`internal/app/runtime.go`) asks through `requestMarshalUserDirectionApproval`, then records
  and takes the receipt. `State.ConfirmUserDirection` (`internal/app/session/steering.go`) refuses when
  `assoc.ProjectID != req.ProjectID`. A coordinator's or thread's binding carries `projects[0]`
  (`web/bridge/marshal_enrollment.go`).
- `challengeUserDirectionsLocked` (`web/bridge/mcp_factory_auth.go`) answers a request that presents no receipt with the
  unspent receipt for that operation, or a new one when it lapsed.
- `Registry.PendingRequest(sessionID)` returns the parked request, and `POST /api/permissions/{id}?sessionId=` and
  `POST /api/questions/{id}?sessionId=` already find any project child's registry through `Fleet.requestRegistries`.
- `pc.reg.OnChange` in `web/bridge/projectchild.go` calls `svc.changed()` for a thread's child only, which emits
  `contract.ThreadsDelta`. The Studio's `ThreadsModel` reads `GET /api/threads` again on that delta, on every host, for as
  long as the app runs. `InboxModel` listens to it.
- `AnswerableAsk`, `Transcript.asks` and `Transcript.onAnswer` already draw and answer an ask in a transcript, as
  `TalkPage` does. `MarshalPlace` (`app/lib/src/ui/marshal/marshal_place.dart`) passes neither.

## Contracts

`internal/tools/mcp/http_client.go`

```go
// UserDirectionChallenge gains:
	// Refresh sends the same request again without a receipt and returns the
	// challenge it is answered with, for a confirmation that outlived its
	// receipt. It answers ErrUserDirectionSettled when the request was not
	// challenged again: the caller already holds that answer and must present
	// nothing. Nil when the challenge came from no request.
	Refresh func(ctx context.Context) (UserDirectionChallenge, error)

// ErrUserDirectionSettled says a refreshed request was answered without a
// challenge, so there is nothing left to confirm.
var ErrUserDirectionSettled = errors.New("mcp: the operation was answered without a confirmation")

// decodeResult unmarshals a response's result into the caller's value. A tool
// result is cleared first, so a field the answer omits never keeps what an
// earlier answer put there.
func decodeResult(res Response, result any) error
```

`internal/app/runtime.go`

```go
// userDirectionMargin is how long a receipt must still have to be presented
// rather than refreshed.
const userDirectionMargin = 10 * time.Second

// currentUserDirection returns challenge while its receipt still has
// userDirectionMargin left at now, and otherwise the fresh one its Refresh
// answers with. It fails when the challenge cannot be refreshed, or when the
// fresh one is for another tool or carries another summary: the person agreed
// to the words they read and to nothing else.
func currentUserDirection(ctx context.Context, challenge mcp.UserDirectionChallenge, now time.Time) (mcp.UserDirectionChallenge, error)
```

`web/bridge/contract/thread.go`

```go
// ThreadList gains:
	// Watch is what Factory watch's own conversation is waiting on a person
	// for. Absent when it waits for nothing.
	Watch *WatchAsk `json:"watch,omitempty"`

// WatchAsk is a request parked on Factory watch's session.
type WatchAsk struct {
	SessionID string         `json:"sessionId"`
	Pending   PendingRequest `json:"pending"`
}
```

`web/bridge/threads.go`

```go
// watchAsk returns the request the host's primary conversation is parked on,
// or nil when there is no such conversation, its child is not running, or it
// waits for nothing. It starts nothing.
func (s *Server) watchAsk() *contract.WatchAsk
```

`app/lib/src/model/threads_model.dart`

```dart
/// What Factory watch waits for on [host], or null.
WatchAsk? watchAsk(String host);

/// The host whose Factory watch conversation is [sessionId], or null. It knows
/// only a conversation that is waiting.
String? watchHostOf(String sessionId);
```

`app/lib/src/model/thread_ref.dart`

```dart
/// Factory watch's conversation on [host], as an ask names it: its id is the
/// session the request is answered under and its title is "Factory watch".
ThreadRef watchRef(String host, String sessionId, DateTime at);

/// The words a factory confirmation is asked in: the bridge's sentence for the
/// action without its emphasis marks, or null when [pending] is any other
/// request or carries no sentence.
String? confirmationWords(PendingRequest pending);
```

`app/lib/src/ui/marshal/marshal_place.dart`: `MarshalPlace` gains two optional named parameters.

```dart
/// What this conversation waits for a person to answer.
final List<Ask> asks; // const []

/// Answers one of [asks].
final AnswerAsk? onAnswer;
```

## Task 1: the client reads the field the bridge sends

**Goal:** an unexpired challenge reaches the confirmer with its real expiry (M1).

**Files:** `web/bridge/testdata/user_direction_refusal.json` (new), `web/bridge/marshal_user_direction_test.go`,
`internal/tools/mcp/http_client.go`, `internal/tools/mcp/marshal_studio_test.go`

**Steps**

1. Add the example refusal:

   ```json
   {"code":"user_direction_required","message":"the user must confirm this operation","receipt":"receipt-example","receiptExpiresAt":"2030-01-02T03:04:05Z","summary":"Retry *Example* with 2 more rounds"}
   ```

2. In `userDirectionChallengeOf`, change the payload field's tag from `expiresAt` to `receiptExpiresAt`. Read no second name.
3. In `decodeResult`, when `result` is a non-nil `*CallToolResult`, set it to its zero value before unmarshalling.
4. In `marshal_studio_test.go`, the `approve_and_queue` case writes `receiptExpiresAt`. Leave the enrollment answer's
   `expiresAt` as it is: that is another message.

**Tests**

- `TestUserDirectionRefusalMatchesTheSharedExample` (`web/bridge`): marshalling the `factoryToolFailure` with those values
  equals the file, compared as decoded JSON.
- `TestUserDirectionChallengeReadsTheBridgesRefusal` (`internal/tools/mcp`): a refused `CallToolResult` whose text is that
  file, read from `../../../web/bridge/testdata/`, gives the receipt, the summary and the expiry `2030-01-02T03:04:05Z`.
- `TestDecodeResultClearsAnEarlierRefusal`: a success without `isError`, decoded over a refusal, reports no error.

**Verify:** `go test ./internal/tools/mcp/ ./web/bridge/ -run 'UserDirection|DecodeResult|MarshalStudio'` passes.

**Commit:** `marshal-confirmations: task 1 — the client reads the field the bridge sends` with `Plan-step: 1`.

## Task 2: an approval works for any project, however long it took

**Goal:** approving runs the action (M2, M3).

**Files:** `internal/tools/mcp/http_client.go`, `internal/tools/mcp/marshal_studio_test.go`, `internal/app/runtime.go`,
`internal/app/user_direction_ask_test.go`, `internal/app/session/steering.go`,
`internal/app/session/user_direction_test.go`, `internal/launch/marshal_studio_integration_test.go`

**Steps**

1. In `HTTPClient.Call`, set `challenge.Refresh` before calling `confirm`. It runs `c.roundTrip(ctx, req, map[string]string{})`,
   returns an RPC error as an `*MCPError`, decodes into the same `result`, and returns `userDirectionChallengeOf(params, result)`
   with `Refresh` unset, or `ErrUserDirectionSettled` when that reports none. `Call` already returns `nil` with `result` as it
   stands when `confirm` fails, which is right for `ErrUserDirectionSettled`: the caller gets the refreshed answer.
2. In `confirmMarshalUserDirection`, directly after the approval returns true and before `ConfirmUserDirection`, call
   `currentUserDirection(ctx, challenge, time.Now())` and use the challenge it returns. Return its error unchanged.
3. In `State.ConfirmUserDirection`, remove the comparison of the two project IDs and keep `!assoc.Verified()`. Replace the
   doc comment's last sentence with: "The receipt binds to the recorded association's generation. The project is the
   operation's own: one session may act on several, and the bridge that minted the receipt checks it again."

   `time.Now()` is deliberate in step 2: the bridge's expiry is wall time and a test may freeze the session's clock.

**Tests**

- `TestMarshalUserDirectionSessionUnverified`: replace its last case. A verified session on `project-1` records a
  confirmation for `project-2`, and `TakeUserDirectionReceipt` hands it back for `project-2` and not for `project-1`.
- `TestCurrentUserDirectionKeepsALiveReceipt`: an hour left; `Refresh` is not called.
- `TestCurrentUserDirectionRefreshesALapsedReceipt`: expired; the refreshed receipt is returned.
- `TestCurrentUserDirectionRefusesAnotherOperation`: a refreshed challenge with another summary is an error.
- `TestUserDirectionRefreshSendsTheSameRequest` (`internal/tools/mcp`): a confirmer that calls `Refresh` and returns the new
  receipt causes three requests with one JSON-RPC id and one `requestId`, no receipt on the first two, and one mutation.
- `TestUserDirectionRefreshAnsweredWithoutAChallenge`: access becomes standing before `Refresh`; `Call` returns the success,
  sends nothing more, and the fixture counts one mutation.
- `TestMarshalStudioRealSessionConfirmsAnApproval` (`internal/launch`): the real client against the real bridge. Use
  `newStudioBridge`, `seedDraft` and a grant with `ApprovalAuthority: "user_directed"`; the scripted call passes
  `authority: "user_directed"`. While `sess.Prompt` runs, a goroutine waits up to five seconds for `sess.Pending()` to hold an
  approval and answers it with `AnswerApproval` and the once decision. The draft ends `queued`, and its entry's authority
  origin is the one `factoryAuthorityOriginVerifiedUserDirected` names. A second subtest denies, and the draft stays `draft`
  with no entry. The fixture's `studioServedPass` freezes the session's clock at `time.Unix(100, 0)`; leave that alone.

**Verify:** `go test ./internal/tools/mcp/ ./internal/app/session/ ./internal/launch/ -run 'UserDirection|MarshalStudio'` and
`go test ./internal/app/ -run UserDirection` pass.

**Commit:** `marshal-confirmations: task 2 — an approval works for any project` with `Plan-step: 2`.

## Task 3: the bridge says what Factory watch waits for

**Goal:** `GET /api/threads` carries the request, and a delta announces it (M4).

**Files:** `web/bridge/contract/thread.go`, `web/bridge/contract/fixture_test.go`, `test/contract/threads.json` (new),
`app/test/client/contract_fixture_test.dart`, `app/lib/src/client/contract.g.dart` (generated), `web/bridge/threads.go`,
`web/bridge/projectchild.go`, `web/bridge/coordinator_agent_test.go`

**Steps**

1. Add `WatchAsk` and `ThreadList.Watch`. Add a `threads.json` fixture, listed in both fixture tests the way
   `provider_sign_in.json` is: one idle thread, and a `watch` whose pending request is an approval with
   `params` `{"toolName":"mcp.marshal-studio.factory_act","reason":"Retry *Example* with 2 more rounds"}`.
2. Regenerate the Dart module: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
3. `watchAsk`: read the coordinator service with `s.coordinatorAvailable()`; find the task in `svc.store.List()` with
   `Primary` set and a session (use the store's own listing function; do not call `EnsurePrimary`, which writes). Take its
   directory from `svc.store.WorkDir(task.ID)`, its child from `s.fleet.projectChild(workDir)`, and `pc.reg` under `pc.mu`.
   Return `reg.PendingRequest(task.SessionID)`. Any missing piece answers nil.
4. `threadList` sets `out.Watch = s.watchAsk()`.
5. In the `OnChange` closure in `projectchild.go`, after the `pc.thread` block, add the case of a coordinator's child. Only a
   parked or cleared request, or an ended turn, is announced, because a turn's every frame must not make each Studio read the
   list again:

   ```go
   if !pc.thread && (change == changePending || change == changeTurnEnded) && f.isCoordinatorRoot(pc.root) {
   	if svc := f.threads.Load(); svc != nil {
   		svc.changed()
   	}
   }
   ```

**Tests** (in `coordinator_agent_test.go`, over `newCoordinatorAgentFixture`)

- `TestThreadListCarriesWhatFactoryWatchWaitsFor`: with a `session/request_permission` parked on the primary session, the
  list's `watch` names the session and the tool call id; after `POST /api/permissions/{id}?sessionId=` it is absent.
- `TestThreadListWithoutFactoryWatchHasNoWatch`: no child running gives no `watch`, and no child is started.
- `TestFactoryWatchWaitIsAnnounced`: parking and clearing the request each emit one `DeltaThreads`; a started turn emits none.

**Verify:** `go test ./web/bridge/contract/... ./web/bridge/ -run 'Fixture|Dart|Contract|ThreadList|FactoryWatchWait|CoordinatorAgent|TestWebIsStdlibOnly'`
passes.

**Commit:** `marshal-confirmations: task 3 — the bridge says what Factory watch waits for` with `Plan-step: 3`.

## Task 4: the Studio lists it in Needs you, in plain words

**Goal:** the request is an `Ask` everywhere asks are read (M5, M6).

**Files:** `app/lib/src/model/threads_model.dart`, `app/lib/src/model/thread_ref.dart`,
`app/lib/src/model/inbox_model.dart`, `app/lib/src/ui/shell/shell.dart`, `app/test/model/talk_test.dart`,
`app/test/model/inbox_model_test.dart`, `app/test/support/talk_script.dart`, `app/test/ui/shell/` (the existing test file
that covers an ask opening its thread)

**Steps**

1. `ThreadsModel` keeps each host's `list.watch` beside its list, sets it in `refresh`, and drops it wherever it drops the
   host's list or stores an empty one for a 404. A failed read keeps the last value, as it keeps the last list.
2. `confirmationWords`: for an approval whose `toolName` begins `mcp.marshal-studio.` and whose `reason` is not blank, return
   the reason with every `*title*` pair's marks removed (`RegExp(r'\*([^*]+)\*')`).
3. `describePending` returns `confirmationWords(pending)` first when it is not null. `InboxModel._approvalBody` returns `''`
   when it is not null, so the sentence is not said twice.
4. In `InboxModel._rebuild`, after the loop over `threads?.entries`, add `threads?.watchAsk(host.name)` as
   `_askForPendingOn(host.name, watchRef(...), pending, fallback)`, where the fallback time is the store's `now`. Give
   `watchRef` a new `ThreadRef.watch` flag, false by default, and make `Ask.provenance` say `Marshal` for it as it does for a
   `talkId`.
5. In the shell's `_movedToTalk`, when no talk holds the session and `threads.watchHostOf(place.id)` answers, move to
   `Place.marshal(host: thatHost)` the same way.

**Tests**

- `a request on Factory watch is one ask under its session` (`talk_test.dart`): one ask, titled `Retry Example with 2 more
  rounds`, with an empty body and the actions *Approve once* and *Deny*.
- `answering it posts to its session` (`inbox_model_test.dart`): the request is `/api/permissions/<id>?sessionId=<session>`.
- `it leaves when the list stops carrying it`, `a daemon that sends no watch gives no ask`.
- `a tool approval that is not a factory confirmation keeps its words`: `shell.run` still shows its command as the title.
- `opening Factory watch's ask opens Marshal`, beside the shell's test for a thread's ask.

**Verify:** `cd app && flutter analyze` is clean, and `flutter test test/model test/client test/ui/shell` passes.

**Commit:** `marshal-confirmations: task 4 — Needs you lists it` with `Plan-step: 4`.

## Task 5: Factory watch shows the card

**Goal:** the person can answer where they asked (M5, M6).

**Files:** `app/lib/src/ui/marshal/marshal_place.dart`, `app/lib/src/ui/places/marshal_place.dart`,
`app/test/ui/marshal_place_test.dart`, `app/test/support/marshal_screens.dart`, `app/test/support/screens.dart`,
`docs/studio-flutter/design-system.md`

**Steps**

1. Add `asks` and `onAnswer` to `MarshalPlace`, and pass both to its `Transcript` with `asksFlush: true`.
2. In `_MarshalRegion`'s build, listen to `Listenable.merge([_model, widget.inbox])` (`widget.inbox` may be null), and pass
   the inbox's asks whose thread is on `widget.host` and whose thread id is the conversation's session, with
   `widget.inbox?.answer`. An earlier conversation passes none.
3. While an ask is shown, the page is waiting, not running: `Transcript` already treats a non-empty `asks` so. Do not add a
   second card or a second banner.
4. Add a `Marshal, asking for a confirmation` state to the page's fixtures and register it in `screens.dart` beside the other
   states of `marshal`, at phone and desktop widths.
5. In the design system's sentence about Marshal's conversation (§ at the words "dressed as a briefing"), add that a request
   it is parked on is an `AnswerableAsk` in the transcript, as in a thread.

**Tests**

- `a confirmation is a card in the conversation`: the title and both buttons are drawn once, on a phone and on a desktop.
- `approving answers the ask`, `denying answers the ask`: the callback gets that ask and that action.
- `no ask draws no card`.
- `a question is answered in the conversation`: a question request's options are drawn and pressed.

**Verify:** `cd app && flutter analyze` is clean, and
`flutter test test/ui/marshal_place_test.dart test/states_test.dart test/tooltips_test.dart test/design_rules_test.dart test/boundary_test.dart`
passes. `test/overflow_test.dart` is slow; run it once at the end.

**Commit:** `marshal-confirmations: task 5 — Factory watch shows the card` with `Plan-step: 5`.

## Final verification

```bash
gofmt -l internal web cmd
go vet ./...
CGO_ENABLED=1 go build ./cmd/marshal && go build ./cmd/webbridge
scripts/test.sh
cd app && flutter analyze && flutter test --exclude-tags browser
```

Render the new state with `scripts/ui-shots.sh` at 390 and 1440 wide, light and dark, and look at it: one card, readable
whole, the buttons not covered by the composer.

## Integration note

An older daemon sends no `watch`, and the Studio then shows no card, as today. An older Studio ignores the field. A `marshal`
child from before Task 1 still refuses every confirmation; the daemon replaces its children after an update.

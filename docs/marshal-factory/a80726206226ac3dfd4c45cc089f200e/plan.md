# Threads ask before an external agent runs in a project, and a failed message can be sent again

**Goal.** A thread on an external agent asks for the project's permission before its message is stored, the Studio offers
*Allow and send*, and a thread's failed message is shown with *Send again* and a plain reason.

**Spec.** [docs/thread-agent-permission/feature-spec.md](../feature-spec.md) (P1 to P5).

**Base commit.** `3414e8c8d` on `main`.

**Non-goals.** The runtime's own check in `internal/app/external.go` (`threadAllowed`) and `internal/extagent/engine.go`
(`allowed`) does not change. No session screen outside threads changes. Threads that already failed get no *Send again*.

**Assumptions.**
- `config/external_agents` with a `root` answers `allowed` for that root, counting both the allow-list and a trusted folder
  (`projectAllowed` in `internal/acp/external_agents.go`). Without a `root` it answers `projects`, the allow-list only, so a
  root missing from `projects` must still be asked about on its own.
- `contract.SpawnAgentNotAllowed` (`agent_not_allowed`) already exists in `web/bridge/contract/spawn.go`. Reuse it.
- `web/` is standard library only, and `app/lib/src/ui/` is built only from the kit and tokens.

## Contracts

### `web/bridge/contract/thread.go`

```go
// Thread gains, after Line:

	// Unsent is the person's last message when it failed, so it can be read and sent
	// again. It is nil when the last message did not fail, and for a closed thread.
	Unsent *ThreadUnsent `json:"unsent,omitempty"`

// ThreadUnsent is a message of a thread that failed.
type ThreadUnsent struct {
	// Text is the message, cut to 4 KiB for display. Sending it again sends all of it.
	Text string `json:"text"`
	// Attachments is how many files it carried.
	Attachments int `json:"attachments,omitempty"`
}

// ThreadResendRequest is POST /api/threads/{id}/resend: sends the failed message again
// under a new request ID.
type ThreadResendRequest struct {
	RequestID string `json:"requestId"`
}

// ThreadPermissionRefusal is the 403 body of a thread's start, message or resend refused
// because external agents may not run in one of its projects. Code is SpawnAgentNotAllowed.
type ThreadPermissionRefusal struct {
	Error string `json:"error"` // a sentence
	Code  string `json:"code"`
	Agent string `json:"agent"` // the agent's title
	// Projects are the roots that are not allowed, in the thread's order; never empty.
	Projects []string `json:"projects"`
}
```

### `web/bridge/thread_permission.go` (new)

```go
// ErrThreadPermission is a thread's message refused because external agents may not run in
// one or more of its projects.
type ErrThreadPermission struct {
	Title string
	Roots []string // never empty
}

// Error is "<title> may not run in <folder> yet.", with " and N other projects" after the
// folder when there are more ("1 other project" for one).
func (e ErrThreadPermission) Error() string

// checkThreadPermission answers nil when external agents may run in every root, and an
// ErrThreadPermission naming each one where they may not. It reads nothing and answers nil
// for Marshal's own agent ("" or contract.MarshalAgent) and for no roots. A list or a
// permission it cannot read is that error, classed as checkAccountOwner classes it.
func (f *Fleet) checkThreadPermission(ctx context.Context, agent string, roots []string) error

// threadProjectIDs are the projects a thread reads: ids, or every project registered on
// this daemon when ids is empty. It is empty without a workspace store.
func (s *Server) threadProjectIDs(ids []string) []string

// checkThreadSender answers whether by may send a message on a thread with this runner and
// these projects: first the account's owner (checkAccountOwner), then the projects'
// permission (checkThreadPermission). It answers nil without a fleet.
func (s *Server) checkThreadSender(ctx context.Context, runner string, projectIDs []string, by *Actor) error
```

### `web/bridge/thread_store.go`

```go
const threadUnsentName = "unsent.json"

// PutUnsent keeps msg as the thread's failed message, replacing an earlier one. An update
// the daemon wrote (threadIsUpdateID) is not kept.
func (s *threadStore) PutUnsent(id string, msg contract.PromptRequest) error

// Unsent returns the thread's failed message, if one is kept.
func (s *threadStore) Unsent(id string) (msg contract.PromptRequest, ok bool, err error)

// ClearUnsent forgets the failed message. Having none is not an error.
func (s *threadStore) ClearUnsent(id string) error
```

### `web/bridge/threads.go`

```go
// threadFailureWords is a failure's reason without the transport's own words: it removes a
// leading "jsonrpc error <code>: ", "server error: " and "turn failed: ", in that order,
// each only when it is there. Anything else is answered as it is.
func threadFailureWords(reason string) string

// threadSendFailure is why the send's receipt says it failed, "" when it did not or when
// there is no receipt.
func (s *Server) threadSendFailure(sessionID, requestID string) string

// threadKeepUnsent keeps msg as the thread's failed message when its receipt says it
// failed. A write that fails is logged.
func (s *Server) threadKeepUnsent(svc *threadService, id, sessionID string, msg contract.PromptRequest)

// threadUnsent is the failed message a view shows: the person's message still waiting for
// an agent that did not start, else the kept one. nil unless rec has a Failure and is open.
func (s *Server) threadUnsent(rec threadRecord) *contract.ThreadUnsent

// threadResend is POST /api/threads/{id}/resend.
func (s *Server) threadResend(w http.ResponseWriter, r *http.Request)
```

### App

```dart
// app/lib/src/client/transport.dart: BridgeFailure gains two named fields.
  /// The agent a permission refusal names, or null.
  final String? agent;

  /// The project folders a permission refusal names, else empty.
  final List<String> projects;

// app/lib/src/client/bridge_client.dart
  /// POST /api/threads/{id}/resend: sends the thread's failed message again.
  Future<Thread> resendThreadMessage(String id, ThreadResendRequest request);

// app/lib/src/model/threads_model.dart, in ThreadsModel
  /// Sends the thread's failed message again under a new request ID.
  Future<void> resend(String host, String id);

// app/lib/src/model/talk_permission.dart (new)
/// The projects a refused message needs allowed, on the host that refused it.
typedef TalkPermissionAsk = ({String host, String agent, List<String> projects});

/// The question a thread's refused message asks before it is sent again (P2). One belongs
/// to the thread not started, and one to each thread.
class TalkPermission extends ChangeNotifier {
  TalkPermission(this._allowProject);
  final Future<void> Function(String host, String root) _allowProject;

  /// What is being asked, or null.
  TalkPermissionAsk? get asking;

  /// Whether the projects are being allowed now.
  bool get allowing;

  /// Runs [send]. When the host refuses it for the projects' permission, asks, and runs it
  /// once more after the person allowed them. Not now, and a project that could not be
  /// allowed, throw a [TalkRefusal] in words. Every other failure is rethrown as it is.
  Future<T> guard<T>(String host, Future<T> Function() send);

  /// Allows every project asked about, then lets the send go on. Does nothing when nothing
  /// is asked or a press is already running.
  Future<void> allow();

  /// Not now. Does nothing when nothing is asked, or while the projects are being allowed.
  void decline();
}

// app/lib/src/model/talk_desk.dart, in TalkDesk
  /// The question of the thread not started.
  late final TalkPermission startPermission;

  /// The question of one thread. It outlives the page.
  TalkPermission permissionFor(String host, String threadId);

  /// Sends a thread's failed message again, asking for a permission first when the host
  /// needs one. Throws a [TalkRefusal] in words.
  Future<void> resend(String host, String threadId);

// app/lib/src/ui/shared/agent_permission_box.dart (new; replaces the class of the same name
// in ui/new_work/project_composer.dart)
/// The question a start or a message refused for a project's permission asks.
class AgentPermissionBox extends StatelessWidget {
  const AgentPermissionBox({
    super.key,
    required this.projects, // folders, never empty
    required this.agent,    // the agent's title
    required this.action,   // 'Allow and start' or 'Allow and send'
    required this.busy,
    required this.onAllow,
    required this.onDecline,
  });
}

// app/lib/src/ui/marshal/talk_unsent.dart (new)
/// A thread's failed message: the reason, the message and Send again (P4).
class TalkUnsent extends StatefulWidget {
  const TalkUnsent({
    super.key,
    required this.reason,
    required this.unsent,
    required this.onResend,
  });
  final String reason;
  final ThreadUnsent unsent;
  final Future<void> Function() onResend;
}
```

## Task 1 — A thread's message is refused before it is stored when a project is not allowed

**Goal.** Starting a thread, or sending it a message, answers 403 `agent_not_allowed` with every project that needs allowing.

**Files.** `web/bridge/contract/thread.go`, `web/bridge/thread_permission.go` (new), `web/bridge/threads.go`,
`web/bridge/thread_permission_test.go` (new), `web/bridge/threads_http_test.go`, `web/bridge/account_owner_test.go`,
`app/lib/src/client/contract.g.dart` (generated).

**Steps.**
1. Add the four contract declarations above to `thread.go` (the `Unsent` field, `ThreadUnsent`, `ThreadResendRequest`,
   `ThreadPermissionRefusal`). Regenerate the Dart module:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. In `thread_permission.go` write the declarations above. `checkThreadPermission` calls `config/external_agents` once
   without a root through `f.controlCall`, as `checkAccountOwner` does, and handles its errors the same way. The title is the
   agent's `Title`, else its name. A root found in `answer.Projects` is allowed. Each other root is asked about with
   `{"root": root}`, and is refused when that answer's `Allowed` is false. Keep the order of `roots`.
3. `threadProjectIDs` is the loop in `threadEnsure` beneath the comment "Empty projectIds means every project registered on
   this daemon". Move it out and call the new function there.
4. `checkThreadSender` resolves roots with `s.projectRootsForSession(s.threadProjectIDs(projectIDs))`. The owner is checked
   first, so a person who may not use the account is not asked to allow a project.
5. In `threadCreate`, replace the `s.fleet.checkAccountOwner` block with `checkThreadSender`, passing the request's project as
   the only id when it names one. It stays after the unknown-project check and before `svc.store.Create`: a refused start
   stores nothing.
6. In `threadMessage`, replace both `checkAccountOwner` calls with `checkThreadSender`, using the record's `Runner` and
   `ProjectIDs`. The first one stays before `svc.lockThread`, for the reason its comment gives.
7. In `writeThreadError`, add a case for `ErrThreadPermission` beside `ErrAccountOwner`: status 403 and a
   `contract.ThreadPermissionRefusal`.
8. `threadAgentsResult` in `threads_http_test.go` and `ownerExternalAgents` in `account_owner_test.go` answer for projects
   that are allowed: add `"allowed": true` to both.

**Tests** (`thread_permission_test.go`, on `newThreadFixture`; set `fx.ctl.results["config/external_agents"]`).
- `TestThreadStartAsksForTheProjectsPermission`: with `allowed` false, POST /api/threads on `claude` answers 403 with code
  `agent_not_allowed`, the agent's title and project A's root, and `fx.store().List()` stays empty.
- `TestThreadStartsInAnAllowedProject`: with project A's root in `projects` and `allowed` false, the same POST answers 201.
- `TestThreadStartsInATrustedProject`: with `projects` empty and `allowed` true, it answers 201.
- `TestThreadOnAnyProjectNamesEachProjectNotAllowed`: with no project id, the refusal names both of the fixture's roots.
- `TestThreadMessageAsksForTheProjectsPermission`: a message to an existing Claude thread is refused with the same code and no
  pending message is stored.
- `TestThreadOnMarshalNeedsNoPermission`: a thread with no runner starts with `allowed` false.
- `TestAccountOwnerIsRefusedBeforePermission`: with an owner-only account and `allowed` false, another person gets
  `account_owner`.
- `TestThreadPermissionWords`: `Error()` for one, two and three roots.

**Verify.** `go test ./web/bridge -run 'TestThread|TestAccountOwner|TestOnlyTheOwner|TestWebIsStdlibOnly'` and
`go test ./web/bridge/contract/...` pass.

**Commit.** `thread-agent-permission: task 1 — a thread asks for the project's permission` with `Plan-step: 1`.

## Task 2 — A failed message is kept, and its reason is plain

**Goal.** A thread whose last message failed answers that message in `unsent` and a reason without transport words.

**Files.** `web/bridge/thread_store.go`, `web/bridge/threads.go`, `web/bridge/thread_store_test.go`,
`web/bridge/thread_unsent_test.go` (new), `web/bridge/threads_http_test.go`, `web/bridge/threads_test.go`.

**Steps.**
1. Add the three store methods. They follow `PutPending`, `Pending` and `DropPending`: same lock, `coordinatorWriteAtomic`,
   and the same error wording with "unsent message".
2. Write `threadSendFailure` from the receipt lookup at the top of `threadTurnEnded` (`SendRefused` and `SendUnknown` give the
   reason) and use it there. `threadKeepUnsent` calls it and `PutUnsent`.
3. In `threadDeliver`, change the order after `admitPrompt` succeeds. Today the turn is dispatched first and the failure is
   cleared after it, so a turn refused at once can have its failure wiped. The new order is:

```go
	// The earlier failure is cleared before the turn starts, so a turn that is refused
	// at once cannot have its own failure cleared behind it. The message is still pending
	// here, so a crash before the dispatch sends it again.
	failure := ""
	if admission.dispatch == nil {
		// A replay runs nothing: what became of the send is already in its receipt.
		failure = s.threadSendFailure(current.SessionID, msg.RequestID)
	}
	// 1. svc.store.Update: Failure = failure, ActiveAt = now (the existing block, moved up)
	// 2. svc.store.ClearUnsent(id), or threadKeepUnsent(svc, id, current.SessionID, msg)
	//    when failure is not ""
	// 3. the existing `if admission.dispatch != nil { go func() {...}() }` block
	// 4. the existing threadMarkTold and pending handling, unchanged
```

   Inside the goroutine, call `s.threadKeepUnsent(svc, id, current.SessionID, msg)` between `admission.dispatch()` and
   `s.threadTurnEnded(...)`, so the message is there when the failure becomes visible. Keep `msg`, not `body`: `body` may
   carry the restart notice.
4. `threadFailureWords` is applied where a failure is shown: the `rec.Failure != ""` branch of `threadState`. The record keeps
   the full reason. An existing test that compares `view.Line` with a stored failure compares it with
   `threadFailureWords(...)` of it.
5. `threadView` sets `view.Unsent = s.threadUnsent(rec)`. A pending message counts only when `threadIsUpdateID` is false for
   its request ID. Text is cut with `truncateThreadText(text, threadRecentLimit)`.

**Tests.**
- `TestUnsentIsKeptAndCleared` (store): put, read, replace, clear, clear again, and reopen the store.
- `TestAnUpdateIsNotKeptAsUnsent` (store).
- `TestAFailedMessageIsKept`: the child's `session/prompt` answers a JSON-RPC error; the view is failed, `unsent.text` is the
  message, and the attachment count is right.
- `TestAFailureShowsPlainWords`: the error "server error: turn failed: Claude Agent may not run here" gives the line "Claude
  Agent may not run here".
- `TestThreadFailureWords`: a table with each prefix alone, all three, none, and a prefix in the middle of a sentence.
- `TestAWaitingMessageIsShownWhenTheAgentCannotStart`: the session cannot open; `unsent` is the pending message.
- `TestADeliveredMessageForgetsTheFailedOne`: after a failure, a second message that completes leaves no `unsent`.
- `TestATurnRefusedAtOnceKeepsItsFailure`: the child refuses immediately; after delivery settles, `Failure` is set. Run it
  with `-count=20`.

**Verify.** `go test ./web/bridge -run 'TestThread|TestUnsent|TestAnUpdate|TestAFail|TestAWaiting|TestADelivered'` passes, and
`go test ./web/bridge -run TestATurnRefusedAtOnce -count=20` passes.

**Commit.** `thread-agent-permission: task 2 — a failed message is kept` with `Plan-step: 2`.

## Task 3 — Send a failed message again

**Goal.** `POST /api/threads/{id}/resend` sends the kept message again, once.

**Files.** `web/bridge/threads.go`, `web/bridge/audit_fragments.go`, `web/bridge/thread_unsent_test.go`.

**Steps.**
1. Register the route beside `POST /api/threads/{id}/messages`, and add its fragment "sent a thread's failed message again".
2. `threadResend` reads the body and checks the request ID as `threadMessage` does, then calls `checkThreadSender` before
   taking the thread's lock. Under the lock it reads the record again and refuses a closed thread with `errThreadClosed`. Then:
   - A person's message is still pending: leave it there.
   - Else a message is kept as unsent: give it the new request ID, `PutPending` it, then `ClearUnsent`. This order means a
     crash between the two loses nothing.
   - Else there is nothing to send: answer 200 with the view. A repeated press is safe.

   In the first two cases clear `Failure`, call `svc.reset(id)`, `s.threadUpdated()` and `s.threadWake()`, and answer 202 with
   the view.

**Tests.**
- `TestResendSendsTheWholeMessage`: text over 4 KiB, a link and an attachment reach the child again unchanged, under the new
  request ID.
- `TestResendTwiceSendsOnce`: the second call answers 200 and the child gets one more prompt, not two.
- `TestResendWakesAWaitingMessage`: a message whose agent could not start is tried at once, without waiting for its backoff.
- `TestResendAsksForTheProjectsPermission`: refused with `agent_not_allowed`, and the message is still kept.
- `TestResendOnAClosedThread`: 409 `closed`.

**Verify.** `go test ./web/bridge -run 'TestResend|TestEveryRecordedRouteHasAFragment|TestEverySocketRouteHasAFragment'`
passes.

**Commit.** `thread-agent-permission: task 3 — send a failed message again` with `Plan-step: 3`.

## Task 4 — The app's client and models ask and send again

**Goal.** A refused message asks through `TalkPermission` and is sent after it is allowed, and `TalkDesk.resend` works.

**Files.** `app/lib/src/client/transport.dart`, `app/lib/src/client/bridge_client.dart`,
`app/lib/src/model/talk_permission.dart` (new), `app/lib/src/model/threads_model.dart`, `app/lib/src/model/talk_desk.dart`,
`app/test/client/client_calls.dart`, `app/test/client/requests_test.dart`, `app/test/client/bridge_client_test.dart`,
`app/test/model/talk_permission_test.dart` (new), `web/bridge/testdata/studio_requests.json` (generated).

**Steps.**
1. `bridgeFailure` reads `agent` with `_wordsOf`, and `projects` as the strings of a list (empty when it is absent or not a
   list). `projects` defaults to `const []` in the constructor.
2. Add `resendThreadMessage` beside `sendThreadMessage`. Name it in `client_calls.dart` ("requests only: the fixture runs no
   agent for a thread") and call it in `requests_test.dart` beside `openThread`. Rewrite the record from `app/` with
   `UPDATE_STUDIO_REQUESTS=1 flutter test test/client/requests_test.dart`.
3. `ThreadsModel.resend` mints a request ID with `mintRequestId('talk')` and keeps the answer with `_keep`, as `send` does.
4. In `TalkPermission.guard`, a refusal is a `BridgeFailure` with code `agent_not_allowed` and at least one project. The agent
   is `failure.agent`, else "This agent". A second ask while one is open answers the first with *Not now*. After a yes, a
   second refusal is not asked about again: rethrow it. The words of a no are "Not sent. <agent> is not allowed in <names>
   yet.", with `projectName` of each root joined by commas. `dispose` answers an open question with *Not now*.
5. `TalkDesk` builds each `TalkPermission` with `_clientFor(host).allowExternalAgents(ExternalAgentsAllow(root: root,
   allowed: true))`, keeps the per-thread ones in a map as `_presses` is kept, and disposes them all.
6. `TalkDesk._composer` takes a required `TalkPermission permission`, and its `post` calls `send` through
   `permission.guard`. The `PromptRequest` is built once, outside the guard, so the message sent after allowing has the same
   request ID. `blank` guards inside its `send`, because its host is only known there; give `_composer` the guard as a
   function if that reads better. A `TalkRefusal` thrown by the guard passes through `post` as it is.
7. `resend` runs `threads.resend` through the thread's guard and turns any other failure into
   `TalkRefusal(talkFailureWords(error))`.

**Tests.**
- `bridge_client_test.dart`: "a permission refusal carries its agent and projects".
- `talk_permission_test.dart`: "allowing sends the same message again" (same request ID, two sends, one allow for each
  project); "Not now sends nothing and says so"; "a project that cannot be allowed says why and sends nothing"; "a second
  refusal is not asked again"; "another failure is not a question"; "resend asks too".

**Verify.** From `app/`: `flutter test test/client test/model/talk_permission_test.dart test/model/talk_test.dart
test/boundary_test.dart` passes. From the root: `go test ./web/bridge -run TestStudioRequestsReachARoute` passes.

**Commit.** `thread-agent-permission: task 4 — the app asks and sends again` with `Plan-step: 4`.

## Task 5 — The question and the failed message on screen

**Goal.** A new thread and an open thread show the permission question above the box, and a failed thread shows its message
with *Send again*.

**Files.** `app/lib/src/ui/shared/agent_permission_box.dart` (new), `app/lib/src/ui/new_work/project_composer.dart`,
`app/lib/src/ui/new_work/new_work_dialog.dart`, `app/lib/src/ui/marshal/talk_unsent.dart` (new),
`app/lib/src/ui/marshal/talk_page.dart`, `app/test/support/talk_screens.dart`, `app/test/support/screens.dart`,
`app/test/ui/talk/unsent_test.dart` (new).

**Steps.**
1. Read `docs/studio-flutter/design-system.md` first. Move `AgentPermissionBox` to `ui/shared/` with the constructor above and
   the look it has now. For one project the heading stays "Allow external agents in <name>?". For more it is "Allow external
   agents in <n> projects?" and a line under it lists their names, joined by commas. The two buttons are `action` and *Not
   now*; both are disabled while `busy`.
2. Its three existing uses (one in `new_work_dialog.dart`, two in `project_composer.dart`) pass
   `[model.needsPermission!.project]`, its agent, "Allow and start", `model.starting`, `allowAndStart` and
   `declinePermission`. Their behavior does not change.
3. `NewTalkPage` listens to `desk.startPermission` with the other listenables in `build`, and puts the box last in
   `StartFrame.notes` while something is asked, with "Allow and send". Its `dispose` calls `decline()`, so a message is never
   left waiting on a page that is gone.
4. `_TalkPageState` listens to `desk.permissionFor(host, id)` and draws the box directly above the `ThreadComposer`. Its
   `dispose` calls `decline()`.
5. `TalkUnsent` is a `Box` in the attention tone: the reason; the message in the small muted style, at most three lines with an
   ellipsis; "N attachments" ("1 attachment") when there are any; and *Send again*. While the send runs the button is
   disabled and reads "Sending". A refusal's words appear under it in the error color, and the button returns.
6. `TalkPage` draws `TalkUnsent` after the `note` lines when `thread.unsent` is not null and the thread is not closed, also
   when the thread has no session yet. `note` then leaves out `thread.line`, so the reason is said once. In the
   `store == null` branch the empty message is "Nothing has run yet." when `thread.unsent` is not null, for the same reason.
7. Register two screens in `screens.dart` beside the case that uses `talkFailedScreen`: "threads · failed message" and
   "threads · asks to allow a project", each with every state in `requiredStates`. Add their fixtures to `talk_screens.dart`.

**Tests** (`unsent_test.dart`, on `TalkScript`; extend it to answer `/resend` and `/api/external-agents/projects`).
- "a failed thread shows its message and Send again".
- "Send again posts one resend" with two quick taps.
- "the reason is said once".
- "a refused message asks, allows and sends" and "Not now keeps the draft".
- "a new thread asks above the box" and "leaving the page answers Not now".
- "several projects are named".
- "the box fits at 390" with a long project name and a long message.

**Verify.** From `app/`: `flutter analyze` is clean, and `flutter test test/ui/talk test/ui/new_work
test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart test/contrast_test.dart
test/boundary_test.dart` passes.

**Commit.** `thread-agent-permission: task 5 — the question and the failed message on screen` with `Plan-step: 5`.

## Task 6 — Say it in the threads spec

**Goal.** The threads spec describes the question and *Send again*.

**Files.** `docs/marshal-threads/feature-spec.md`.

**Steps.** In section 3, under T8's *Who runs it*, add that a runner that is an external agent asks for each project's
permission when the first message is sent, and link this feature's spec. In section 9, add a bullet after T37 with no new
number: "**A message that failed** is shown with its reason and *Send again*
([spec](../thread-agent-permission/feature-spec.md))."

**Verify.** `git diff --stat` for the commit lists only that file, and the link's target exists.

**Commit.** `thread-agent-permission: task 6 — the threads spec` with `Plan-step: 6`.

## Final verification

From the root: `gofmt -l web` prints nothing, `go vet ./web/...` is clean, and `go test ./web/... ./cmd/webbridge/...` passes.
From `app/`: `dart format --output=none --set-exit-if-changed lib test`, `flutter analyze` and `flutter test` pass.

**Integration note.** An older Studio shows the refusal's sentence in place of the question and ignores `unsent`. An older
daemon never sends either, so the new Studio behaves as before with it. `unsent.json` is a new file in a thread's folder; a
daemon without this change ignores it, and deleting the thread removes it.

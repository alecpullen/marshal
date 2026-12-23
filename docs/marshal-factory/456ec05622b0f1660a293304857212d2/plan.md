# Marshal threads 1: threads on the daemon

**Goal.** The daemon keeps threads: a person's first message creates one, an agent is
started behind it when it is needed and closed when it is not, and a restart loses nothing.

**Spec.** `docs/marshal-threads/feature-spec.md`, sections 4 (T11 to T13, the data only) and
9 (T35 to T40). Read T6 and T9 too.

**Base.** `main` at `03e7aa220`, with pull request #750 (`docs/session-model-choice/`)
merged: it makes `GET` and `POST /api/sessions/{id}/agent-options` serve sessions on
Marshal's own agent.

**Non-goals.** No planning role, factory access or documents (plan 2): until then a thread
has the coordinator role's local tools and **no** factory connection. No external agents (plan
3): `runner` is refused when it is not empty. No Studio change beyond the generated Dart
contract. The states *plans ready*, *building*, *item needs the person* and *done* come with
the steps that produce them. The primary conversation and the old coordinated tasks are
unchanged, and `tasks.json` keeps its format.

**Assumptions**, checked at the base commit:

- `coordinatorAgentEnsure` (`web/bridge/coordinator_agent.go`) starts a child with
  `s.fleet.projectChildFor(ctx, workDir)` and opens the session with
  `pc.reg.ResumeWithAdditionalDirectories` or `NewWithAdditionalDirectories`;
  `isCoordinatorUnknownSession(err)` recognises a session the agent no longer has.
- `Fleet.isCoordinatorRoot` (`web/bridge/projectchild.go`) decides the `--coordinator` flag
  and `projectChild.coordinator`. `armLinger` returns early for `pc.coordinator`, and
  `startProjectChildLocked` sets `pc.reg.ClientTrust = !pc.coordinator` and `pc.reg.OnChange`.
- `Fleet.sweepIdleSessions` (`web/bridge/idle.go`) uses one timeout, `f.idleTimeout`, for
  every child, and skips a session that has a viewer.
- `Server.admitPrompt` (`web/bridge/receipts.go`) records a send under its request ID and
  returns a `dispatch` that blocks until the turn ends. A repeated ID never starts a second
  turn, before or after a restart.
- `Fleet.listRoot(ctx, root)` (`web/bridge/sessions.go`) answers a root's sessions with the
  titles the agent generated in the background.
- `coordinatorWriteAtomic`, `coordinatorRandomID`, `validCoordinatorRequestID` and
  `coordinatorCleanPath` are reused as they are.

## Contracts

`web/bridge/contract/thread.go` (new):

```go
// ThreadState is where a thread stands. The daemon works it out from records; no
// model writes it.
type ThreadState string

const (
	ThreadAsking  ThreadState = "asking"  // the agent waits for an answer or an approval
	ThreadWorking ThreadState = "working" // a turn runs, or a message waits to be delivered
	ThreadIdle    ThreadState = "idle"    // nothing runs; the next word is the person's
	ThreadFailed  ThreadState = "failed"  // the last message or the agent's start failed
	ThreadClosed  ThreadState = "closed"  // closed for good
)

// Thread is one talk with Marshal about one piece of work.
type Thread struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// ProjectIDs are the projects the thread may read. Empty means every project
	// registered on this daemon.
	ProjectIDs []string `json:"projectIds"`
	// Runner is the external agent that runs the thread; "" is Marshal's own.
	Runner string `json:"runner,omitempty"`
	// SessionID is the agent's session; "" until the agent first started.
	SessionID string      `json:"sessionId,omitempty"`
	State     ThreadState `json:"state"`
	// Line says in one sentence where it stands.
	Line string `json:"line"`
	// RestartedAt is when the agent's session was lost and a new one began, nil when
	// it never was. A screen says so in the thread.
	RestartedAt *time.Time `json:"restartedAt,omitempty"`
	StartedBy   *Actor     `json:"startedBy,omitempty"`
	Host        string     `json:"host,omitempty"`
	Revision    uint64     `json:"revision"`
	CreatedAt   time.Time  `json:"createdAt"`
	// ActiveAt is when a message was last sent or a turn last ended. Lists sort by it.
	ActiveAt time.Time `json:"activeAt"`
}

// ThreadList is GET /api/threads, newest ActiveAt first.
type ThreadList struct {
	Threads []Thread `json:"threads"`
	Host    string   `json:"host,omitempty"`
}

// ThreadCreateRequest is POST /api/threads: the thread's first message. Message.RequestID
// is required and is the create's idempotency key as well as the message's.
type ThreadCreateRequest struct {
	ProjectID string `json:"projectId,omitempty"` // "" is any project
	Runner    string `json:"runner,omitempty"`
	// Options are the first choices of model and effort: agent option id to value.
	Options map[string]string `json:"options,omitempty"`
	Message PromptRequest     `json:"message"`
}

// ThreadRenameRequest is PATCH /api/threads/{id}.
type ThreadRenameRequest struct {
	Title string `json:"title"`
}

// DeltaThreads is the fleet delta that says a thread changed.
const DeltaThreads DeltaKind = "threads"

// ThreadsDelta says the threads changed and should be read again.
type ThreadsDelta struct {
	Kind DeltaKind `json:"kind"`
}
```

`web/bridge/thread_store.go` (new). One folder per thread under `<state dir>/threads/v1/`:

```go
const (
	threadStateSubpath  = "threads/v1"
	threadRecordName    = "thread.json"  // threadRecord
	threadPendingName   = "pending.json" // the one message not yet handed to the agent
	threadRecentName    = "recent.json"  // the person's last messages, for a lost session
	threadWorkName      = "work"         // the agent's working directory
	threadVersion       = 1
	threadRecentCount   = 20
	threadRecentLimit   = 4 << 10 // bytes kept of one message
	threadTitleLimit    = 200
	threadFirstTitleLen = 60 // runes of the first line used until a title is generated
)

var (
	errThreadNotFound = errors.New("bridge: unknown thread")
	errThreadConflict = errors.New("bridge: thread request id reused with different content")
	errThreadClosed   = errors.New("bridge: the thread is closed")
	errThreadBusy     = errors.New("bridge: the thread already has a message on its way")
)

// threadRecord is what thread.json holds.
type threadRecord struct {
	Version     int               `json:"version"`
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	TitleByUser bool              `json:"titleByUser,omitempty"`
	ProjectIDs  []string          `json:"projectIds,omitempty"`
	Runner      string            `json:"runner,omitempty"`
	Options     map[string]string `json:"options,omitempty"` // not yet applied to a session
	SessionID   string            `json:"sessionId,omitempty"`
	Closed      bool              `json:"closed,omitempty"`
	Failure     string            `json:"failure,omitempty"` // the last failure's reason
	RestartedAt *time.Time        `json:"restartedAt,omitempty"`
	StartedBy   *contract.Actor   `json:"startedBy,omitempty"`
	RequestID   string            `json:"requestId"`
	Digest      string            `json:"digest"` // of the create request
	Revision    uint64            `json:"revision"`
	CreatedAt   time.Time         `json:"createdAt"`
	ActiveAt    time.Time         `json:"activeAt"`
}

// openThreadStore reads every thread under stateDir. A folder whose record cannot be
// read is logged and left on disk, and the other threads still load.
func openThreadStore(stateDir string, now func() time.Time) (*threadStore, error)

func (s *threadStore) List() []threadRecord
func (s *threadStore) Get(id string) (threadRecord, error)

// Create stores the thread and its first message, or answers the thread the same
// request made before (created is false). The folder is written in full under a
// temporary name and renamed into place, so a thread never exists without its message.
func (s *threadStore) Create(req contract.ThreadCreateRequest, by *contract.Actor) (rec threadRecord, created bool, err error)

// Update applies change to one record and writes it before it is visible. It adds one
// to Revision. change returning false writes nothing.
func (s *threadStore) Update(id string, change func(*threadRecord) bool) (threadRecord, error)

// PutPending stores the one message waiting for the agent. The same request ID again is
// not an error; another one while a message waits is errThreadBusy.
func (s *threadStore) PutPending(id string, msg contract.PromptRequest) error
func (s *threadStore) Pending(id string) (msg contract.PromptRequest, ok bool, err error)
// ClearPending removes the waiting message when its request ID is requestID, and adds
// its text to the recent messages.
func (s *threadStore) ClearPending(id, requestID string) error
// Recent is the person's last messages, oldest first.
func (s *threadStore) Recent(id string) ([]string, error)

func (s *threadStore) WorkDir(id string) string
// ByWorkDir finds the thread whose working directory root is.
func (s *threadStore) ByWorkDir(root string) (threadRecord, bool)
// Delete removes the thread's folder and record.
func (s *threadStore) Delete(id string) error
```

`web/bridge/threads.go` (new):

```go
// threadIdleTimeout is how long a thread's session lives after its last turn (T35).
const threadIdleTimeout = 10 * time.Minute

// threadService is the daemon's threads: the store and one lock per thread.
type threadService struct { /* store, locks, a kick channel for the worker */ }

// threadEnsure makes the thread's session live: it starts the child and resumes or
// opens the session. It runs no turn. The caller holds the thread's lock.
func (s *Server) threadEnsure(ctx context.Context, rec threadRecord) (*Registry, threadRecord, error)

// threadDeliver hands the thread's waiting message to its agent, starting the agent
// first when needed. A thread with nothing waiting is not touched.
func (s *Server) threadDeliver(ctx context.Context, id string)

// threadPass delivers every waiting message no turn is in the way of.
func (s *Server) threadPass(ctx context.Context)

// threadView is a record as the wire shows it, with its state worked out now.
func (s *Server) threadView(rec threadRecord) contract.Thread

// isThreadRoot reports whether root is a thread's working directory.
func (f *Fleet) isThreadRoot(root string) bool
```

Routes. A thread has no route for reading or stopping a turn: with its `sessionId`, the
session routes that exist do both.

| Route | Answer |
|---|---|
| `GET /api/threads` | `ThreadList` |
| `POST /api/threads` | 201 `Thread`; 200 for a repeat |
| `GET /api/threads/{id}` | `Thread` |
| `PATCH /api/threads/{id}` | `Thread`, renamed |
| `POST /api/threads/{id}/messages` | body `PromptRequest` with a `requestId`; 202 `Thread` |
| `POST /api/threads/{id}/open` | `Thread`, its session live so its transcript can be read |
| `POST /api/threads/{id}/close` | `Thread` |
| `DELETE /api/threads/{id}` | 204 |

Errors answer `{"error": code}`: `not_found` 404, `conflict` 409, `closed` 409, `busy` 409,
`invalid_input` 400, `unknown_project` 400, `unsupported_runner` 400, `unavailable` 503.

## Task 1: The wire types

**Goal.** The contract holds the types above.

**Files.** `web/bridge/contract/thread.go`, `app/lib/src/client/contract.g.dart` (generated).

**Steps.** Add the file as written under Contracts. Run
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Verify.** `go test ./web/bridge/contract/...`

## Task 2: The store

**Goal.** Threads and their waiting message survive a restart at any point.

**Files.** `web/bridge/thread_store.go`, `web/bridge/thread_store_test.go`.

**Steps.**

1. Implement the store as declared. Directories are `0700` and files `0600`, written with
   `coordinatorWriteAtomic`. IDs come from `coordinatorRandomID`.
2. `Create` validates before it writes: a request ID by `validCoordinatorRequestID`, a
   non-blank text. The digest covers the whole request. The title is the text's first
   non-blank line, trimmed, cut to `threadFirstTitleLen` runes with `…` when cut.
3. `Create` writes `thread.json`, `pending.json` and `work/` into `.<id>.tmp`, then renames
   it to `<id>`. `openThreadStore` removes leftover `.<id>.tmp` folders, and no others.

**Tests.**

- `TestThreadStoreCreateIsRepeatable`: the same request twice makes one thread; the same ID
  with another text is `errThreadConflict`; both still hold after reopening the store.
- `TestThreadStoreHoldsTheFirstMessage`: after `Create` and a reopen, `Pending` answers the
  message with its links and attachments.
- `TestThreadStoreTakesOneWaitingMessage`: a second request ID is `errThreadBusy`, the same
  one is not.
- `TestThreadStoreClearsOnlyItsOwnMessage`: `ClearPending` with another request ID leaves the
  message; with its own it is gone and `Recent` ends with its text.
- `TestThreadStoreKeepsTheLastMessages`: after 25 messages `Recent` has the last 20, and a
  text over the limit is cut.
- `TestThreadStoreSurvivesOneBadRecord`: a damaged `thread.json` leaves the other thread
  readable and the damaged folder on disk.
- `TestThreadStoreFirstTitle`: a text that starts with blank lines, and one longer than 60
  runes with multi-byte characters.

**Verify.** `go test ./web/bridge -run TestThreadStore`

## Task 3: The child a thread runs in

**Goal.** A thread's child starts like the coordinator's, but closes when nobody needs it.

**Files.** `web/bridge/projectchild.go`, `web/bridge/idle.go`, `web/bridge/fleet.go`,
`web/bridge/registry.go`, `web/bridge/marshal_enrollment.go`, `web/bridge/threads.go`,
`web/bridge/threads_test.go`.

**Steps.**

1. Add `threads atomic.Pointer[threadService]` to `Fleet` beside `coordinator`, and
   `isThreadRoot` with the same nil checks `isCoordinatorRoot` has.
2. Everywhere `isCoordinatorRoot` is asked in non-test code, a thread root gets the same
   answer: `projectChildForRoot` adds `--coordinator`, `projectChild.coordinator` is true (so
   `ClientTrust` stays false), and the root is not shown as a project.
3. Add `thread bool` to `projectChild`, set where `coordinator` is set. In `armLinger` the
   early return becomes `if pc.coordinator && !pc.thread`.
4. In `sweepIdleSessions` the timeout is chosen per child: `threadIdleTimeout` for a thread
   child, else `f.idleTimeout`. Replace the early return for `timeout <= 0` with a skip of
   that child, so a daemon whose timeout is 0 still closes threads. Compute `cutoff` inside
   the loop. The rule that a watched session is not idle stays.
5. In `enrollMarshalSession`, before the coordinator check, a request whose root is a thread's
   answers `MarshalEnrollmentResponse{State: marshalStateUnavailable}`. Plan 2 replaces this.

6. A restarted child gets each session's project folders back. Add
   `additional []string` to `sessionInfo` in `web/bridge/registry.go`, set by
   `NewWithAdditionalDirectories` and `ResumeWithAdditionalDirectories` under `r.mu` after
   `r.track`, and send it as `AdditionalDirectories` in `resumeAll`. Today a restart resumes
   the primary conversation without them.

**Tests.** Build on `newCoordinatorAgentFixture`.

- `TestRestartKeepsAdditionalDirectories`: after a child restart, `session/resume` names the
  same additional directories the session was opened with.
- `TestThreadChildIsNotAProject`: with a thread's child running, the session index and the
  project list do not name its folder.
- `TestThreadChildLingers`: with its last session closed the thread's child is stopped, and
  the primary's child is not.
- `TestThreadSessionClosesAfterTenMinutes`: an idle thread session is kept at 9 minutes and
  closed at 11, with `idleTimeout` 0 and with 30 minutes, while a project's session follows
  `idleTimeout`.
- `TestThreadHasNoFactoryAccessYet`: enrolling with a thread's root answers unavailable and
  issues no credential.

**Verify.** `go test ./web/bridge -run 'TestThread|TestCoordinator|TestIdle'`

## Task 4: The agent and its messages

**Goal.** A waiting message reaches the agent exactly once, across failures and restarts.

**Files.** `web/bridge/threads.go`, `web/bridge/threads_test.go`,
`web/bridge/coordinator_supervise.go`.

**Steps.**

1. `threadEnsure` returns at once when the child serves the session. Otherwise it follows
   `coordinatorAgentEnsure`'s shape with the thread's `WorkDir`. The additional directories
   are the roots of the thread's projects, chosen as
   `coordinatorAgentAdditionalDirectories` does; move its body into
   `func (s *Server) projectRootsForSession(projectIDs []string) []string` and have both call it.
2. When the agent does not know the stored session, open a new one and record it with
   `RestartedAt` set to now. When there was no stored session, only record it.
3. After a new session is opened, apply `Options` with `reg.SetAgentOption`, `model` before
   any other, then clear them from the record. An option the agent refuses is stored as
   `Failure` ("<value> is not available: <reason>"), and the message is still delivered.
4. `threadDeliver` takes the thread's lock and runs these steps. The order is the point: a
   crash between any two leaves either the message waiting or a receipt that answers a repeat.

   ```go
   // 1. read the waiting message; none: return
   // 2. threadEnsure; an error is recorded as Failure and the message stays
   // 3. admitPrompt(reg, sessionID, msg, rec.StartedBy)
   //    a turn in flight, or a draining daemon: leave the message and return
   // 4. go func() { admission.dispatch(); s.threadTurnEnded(id, sessionID, msg.RequestID) }()
   // 5. ClearPending(id, msg.RequestID); set ActiveAt; clear Failure
   ```

   A nil `dispatch` means the receipt already covers this send: go to step 5.
5. For a session opened in place of a lost one, step 3 sends the message with this text in
   front, the messages from `Recent` as a list:
   `This conversation was started again and its earlier turns are gone. The person's last messages were:`.
   Mark it sent by comparing `RestartedAt` with `ActiveAt`: only the first message after a
   restart carries it. The recent list stores the person's own text, without this.
6. `threadTurnEnded` reads the send's receipt. `refused` and `unknown` store the receipt's
   `Reason` as `Failure`. It sets `ActiveAt`, and unless `TitleByUser` is set it takes the
   session's title from `listRoot` when that is not empty.
7. `threadPass` runs in `coordinatorSuperviseOnce` after `coordinatorAgentPass`, calling
   `threadDeliver` for each open thread with a waiting message. After a failure it waits 5
   seconds, doubling to 5 minutes, before trying that thread again; a person's new message
   resets this.
8. A thread child's `OnChange` also emits `contract.ThreadsDelta`, and every store change
   emits it once. On a turn's end it calls `threadDeliver` for that thread on a new goroutine.

**Tests.**

- `TestThreadDeliversItsFirstMessage`: one `session/new` with the project's root as an
  additional directory, the option set before the prompt, one prompt.
- `TestThreadResumesAfterTheDaemonRestarts`: a new server over the same state directory
  resumes the stored session for the next message and opens no other.
- `TestThreadMessageSurvivesACrashBeforeDispatch`: a store left with a waiting message and no
  receipt sends it once after a restart.
- `TestThreadMessageIsNotSentTwice`: a store left with a waiting message and a receipt that
  says it was dispatched sends nothing, and the message is cleared.
- `TestThreadStartsAgainWhenTheSessionIsGone`: `RestartedAt` is set, the first prompt carries
  the earlier messages, the second does not.
- `TestThreadKeepsAMessageItCouldNotDeliver`: a child that fails to start leaves the message
  waiting and the state `failed` with the reason; when it starts, the message goes.
- `TestThreadTitleFollowsTheSession`: the generated title replaces the first line, and never
  a title the person gave.

**Verify.** `go test -race ./web/bridge -run 'TestThread|TestCoordinatorAgent'`

## Task 5: State and routes

**Goal.** The Studio can list, start, continue, rename, open, close and delete threads.

**Files.** `web/bridge/threads.go`, `web/bridge/threads_http_test.go`, `web/bridge/http.go`,
`web/bridge/audit_fragments.go`.

**Steps.**

1. `threadView` works the state out in this order: closed; a pending question or approval in
   the registry (`PendingRequest`) is `asking`; `Failure` is `failed`; a busy session or a
   waiting message is `working`; else `idle`. Lines: closed "Closed"; asking, the question's
   first line cut to 120 runes, or "Waiting for your approval"; failed, the reason; working
   "Working"; idle "Waiting for your reply". It never starts a child.
2. Set the service up beside `coordinatorSetup`, on the same state directory, and register
   the routes. A project ID the daemon does not know is `unknown_project`. A `runner` is
   `unsupported_runner`. `StartedBy` is `requestActor(r.Context())`.
3. `messages` requires a request ID, refuses a closed thread, stores the message with
   `PutPending`, then wakes the worker. A running turn does not refuse it: it is delivered
   when that turn ends.
4. `close` marks the record closed first, then cancels a running turn, then closes the
   session. A repeat answers the closed thread. `threadDeliver` ignores closed threads.
5. `delete` closes the thread, deletes its session when the child still tracks it, stops the
   child, then removes the folder. Plan 2 refuses it once something was submitted.
6. Add an audit fragment for each state-changing route: "started a thread", "sent a message
   to a thread", "renamed a thread", "opened a thread", "closed a thread", "deleted a thread".

**Tests.**

- `TestThreadRoutesRoundTrip`: create, list, read, rename; a blank title is refused.
- `TestThreadCreateRepeats`: 201, then 200 with the same ID; other content is 409.
- `TestThreadStates`: one case per state and its line, `asking` for both a question and an
  approval.
- `TestThreadListStartsNothing`: listing threads after a restart starts no child.
- `TestThreadOpenRunsNoTurn`: the session is resumed and no prompt is sent.
- `TestThreadCloseEndsIt`: the turn is cancelled, the session closed, and a later message is
  409 `closed`.
- `TestThreadDeleteRemovesItsFolder`: that thread's folder goes and another's stays.
- `TestThreadRefusesARunner` and `TestThreadRefusesAnUnknownProject`.

**Verify.** `go test ./web/bridge -run 'TestThread|TestAudit'`

## Task 6: Full verification

1. Add `web/bridge/thread_store.go` and `threads.go` to the bridge's file notes in
   `docs/ARCHITECTURE.md` if it lists the coordinator's files; otherwise change nothing there.
2. In the spec's T35, add: "Opening a thread loads its session so its transcript can be read.
   That runs no model, and the session closes after the same ten minutes."
3. Run and fix until clean: `gofmt -l web internal cmd` (no output), `go vet ./...`,
   `go test -race ./web/bridge -run TestThread`, `scripts/test.sh`.

**Integration.** One pull request. Nothing shows on screen yet. Plans 2 and 5 build on the
store and the routes.

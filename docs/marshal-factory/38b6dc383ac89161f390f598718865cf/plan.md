# Threads, first use 1: model, search, title and current code

**Goal.** A thread runs on the model set for threads, searches files with the patterns agents write, takes its generated
title while it waits, and reads the code the factory builds from.

**Spec.** `docs/thread-first-use/feature-spec.md` (F5 to F8).

**Base commit.** `eccc04bc9` on `main`.

**Non-goals.** Any Studio change. The clone form's saved token. Outside agents reading a clean copy. Showing in the
Studio which commit a thread reads. Changing which model any other session uses.

**Assumptions.**

- `routedProviderResolver.Resolve` in `internal/app/app.go` picks a role from the task's class, so a runner whose `Role`
  is `RoleThread` or `RoleCoordinator` never reaches its slot. `StaticRouter.ResolveRole` already knows both slots and
  their fallbacks.
- `buildAgentRunnerWithLock` resolves its route before `composeConversation` sets the runner's role, so the role must be
  known from the `session.State` it is given.
- `session.New` is called for a runtime's own state in two places in `internal/app/runtime.go`: the start and the new
  session. The calls in `app.go` make states for child runners, which are not conversations.
- `matchInclude` in `internal/tools/native/search.go` uses `path.Match`, which has no `**`.
- `threadTurnEnded` in `web/bridge/threads.go` is the only place a thread takes its session's title.
- The repository a project uses is `Fleet.projectRepoID(root)`. Mirrors keep branches at `refs/heads/`, and
  `gitRunner.cloneTree` accepts a commit as its ref.
- `threadEnsure` returns early when the thread's child already serves the session, so what follows runs only when the
  session is being opened or resumed.

## Contracts

```go
// internal/app/session/session.go

// WithTurnRole names the role this session's own turns are routed as, for a
// conversation that has a model slot of its own. Empty routes each turn by its
// task class.
func WithTurnRole(role routing.AgentRole) Option

// TurnRole is the role set by WithTurnRole, or empty.
func (s *State) TurnRole() routing.AgentRole
```

```go
// internal/app/conversation_role.go

// turnRole is the role a conversation's turns are routed as: the thread and
// coordinator conversations have model slots of their own, and a project
// session has none.
func (r conversationRole) turnRole() routing.AgentRole
```

```go
// internal/app/app.go

// withTurnRole returns a copy of the resolver whose Resolve answers for role
// whatever the task's class, sharing the provider cache. An empty role returns
// the resolver unchanged. ResolveRole and ResolveTurnModel are not affected.
func (r *routedProviderResolver) withTurnRole(role routing.AgentRole) *routedProviderResolver
```

```go
// web/bridge/thread_sources.go

// threadSources keeps the clean copies of projects that threads read. A copy
// is one commit's files, is never changed after it is made, and is shared by
// every thread that reads that commit:
// <state>/threads/sources/<project id>/<commit>/<folder name>.
type threadSources struct {
	fleet *Fleet
	dir   string
	now   func() time.Time
	mu    sync.Mutex
}

// rootFor is the folder a thread should read for one project: a clean copy of
// the branch the factory builds from, or root itself when the project has no
// registered repository or no copy could be made. It never returns an error:
// a thread must start without the network. A failure is logged with its cause.
func (ts *threadSources) rootFor(ctx context.Context, projectID, root string) string

// prune removes copies that no path in keep names, that are not their
// project's newest, and that were made more than a day ago.
func (ts *threadSources) prune(keep map[string]bool)
```

```go
// web/bridge/thread_store.go, in threadRecord

	// Sources are the folders the thread's session was last opened on, kept so
	// a copy still being read is not removed.
	Sources []string `json:"sources,omitempty"`
```

The bridge's `contract` package does not change, so no Dart is regenerated.

## Task 1 — A conversation's turns use its own model slot

**Goal.** A thread resolves `[models] thread` and the coordinator conversation `[models] marshal`, for the turn, the
status and the effort choice alike.

**Files.** `internal/app/session/session.go`, `internal/app/conversation_role.go`, `internal/app/app.go`,
`internal/app/runtime.go`, `internal/app/conversation_role_test.go`, `internal/app/turn_route_test.go`.

**Steps.**

1. Add the option, the accessor and `turnRole`. The role is set once, when the state is made, and never changes.
2. In `runtime.go`, work out the `conversationRole` before `session.New` at the start, and pass `WithTurnRole`. Do the same
   for the new session, from `rt.conversation`. Keep one switch that turns the run options into the role.
3. Add `withTurnRole`. `withSessionID` and `withTurnModel` build new resolvers field by field: carry the role in both, so no
   copy loses it.
4. Apply `withTurnRole(state.TurnRole())` where `withSessionID(...)` is applied: `buildAgentRunnerWithLock`, the reload in
   `app.go`, and the route choice in `runtime.go`.
5. Leave `Runner.resolveTurnRoute` as it is. It calls `Resolve`, which now answers for the conversation. A chosen model and
   a pool's route still come first.

**Tests.**

- `TestThreadTurnUsesTheThreadSlot`: a runtime started with `WithThreadRole` and a config naming different default and
  thread models sends its first request to the thread's model. Check the request the fake provider received, not the
  router.
- `TestThreadTurnFallsBackToMarshalThenDefault`.
- `TestCoordinatorTurnUsesTheMarshalSlot`.
- `TestThreadKeepsItsSlotAfterReloadAndNewSession`.
- `TestChosenModelOutranksTheThreadSlot`.
- `TestProjectSessionStillUsesTheDefaultSlot`.
- `TestThreadActiveRouteNamesTheThreadModel`: the state's active route shows it before the first turn.

**Verify.** `go test ./internal/app/... ./internal/agent/... ./internal/llm/routing/...`

**Commit.** `Threads: a conversation's turns use its own model slot`, ending with the line `Plan-step: 1`.

## Task 2 — `include` takes `**` and folders

**Goal.** `repo.search` finds what `app/**/*.dart`, `**/*.go`, `app/lib/src/ui` and `app/lib/src/ui/` plainly mean.

**Files.** `internal/tools/native/search.go`, `internal/tools/native/search_test.go`.

**Steps.**

1. Rewrite `matchInclude` to try, in order: the pattern against the whole path, segment by segment, where `**` stands for
   any number of segments, none included; the pattern against the base name when it has no `/`, as today; and, for a
   pattern with no glob character, the pattern as a folder that holds the file. Drop a leading `./` and a trailing `/`
   first.
2. `internal/permissions` has a segment matcher of its own. Do not share it: a permission rule must not change when
   search does. Write the small matcher here.
3. Bound the work: collapse runs of `**` into one before matching, so a pattern of many cannot take exponential time.
4. Validate each segment with `path.Match(segment, "")`, so a malformed glob is still refused with today's message.
5. Give the schema's `include` a description with three examples: `*.go`, `app/**/*.dart` and `internal/app`. The pattern is
   matched against the path from the workspace root, also when `path` narrows the search.
6. Count the files the pattern let through. When the search finds nothing and the count is zero, the footer says
   `no matches; no file matches include "<pattern>"`, before any other coaching, as a `NoticeZeroMatchCoach`.

**Tests.**

- `TestRepoSearchIncludePatterns`, a table: `*.go`, `internal/*.go`, `**/*.go`, `app/**/*.dart` with a file directly in
  `app/` and one three folders down, `app/lib/src/ui`, `app/lib/src/ui/`, `./app/**`, and an exact file path. Each row names
  a file that must match and one that must not, such as `app/lib/src/uikit/a.dart` for `app/lib/src/ui`.
- `TestRepoSearchIncludeIsFromTheWorkspaceRootWithPath`.
- `TestRepoSearchIncludeMatchingNoFileSaysSo`.
- `TestRepoSearchIncludeManyDoubleStarsIsFast`: thirty `**` against a deep path finish well inside a second.
- The existing invalid-glob test still passes.

**Verify.** `go test ./internal/tools/native/...`

**Commit.** `Search: include takes ** and folders, and says when no file matched`, ending with the line `Plan-step: 2`.

## Task 3 — A waiting thread takes its title

**Goal.** A thread that asks a question in its first turn shows its generated title within one pass of the worker.

**Files.** `web/bridge/threads.go`, `web/bridge/threads_test.go`.

**Steps.**

1. Move the title lookup out of `threadTurnEnded` into `threadSessionTitle(ctx, svc, rec) string`, with its ten second
   limit. It answers empty when the person named the thread or no title is known. `threadTurnEnded` uses it.
2. In `threadPass`, before the check for a waiting message, take the title of a thread whose session has a pending request.
   Do this once for each request ID, remembered in memory on the service, so a thread that waits for hours does not read
   its sessions at every pass. Forget the request once a title was read and stored, or when a new request arrives.
3. Store it under the same rule as today: never over a title the person gave, and never on a closed thread. Announce the
   change only when the title changed.

**Tests.**

- `TestThreadTakesItsTitleWhileAsking`.
- `TestThreadTitleWhileAskingNeverReplacesThePersonsTitle`.
- `TestThreadTitleIsReadOncePerRequest`.
- `TestThreadWithoutATitleYetIsAskedAgain`: a title generated after the first pass is still taken.

**Verify.** `go test ./web/bridge -run Thread`

**Commit.** `Threads: a waiting thread takes its generated title`, ending with the line `Plan-step: 3`.

## Task 4 — Clean copies of a project's code

**Goal.** `threadSources` makes, reuses and removes copies. Nothing uses it yet.

**Files.** `web/bridge/thread_sources.go` (new), `web/bridge/thread_sources_test.go` (new).

**Steps.**

1. `rootFor` finds the repository with `projectRepoID`, and its branch: the project's factory default target branch, else
   the repository's branch, else the mirror's head.
2. Refresh the mirror with `EnsureMirrorCapped` and the repository's credential, within 60 seconds. When that fails, use the
   newest copy already there, else return `root`.
3. Resolve the branch to a full commit. If its copy exists, return it.
4. Otherwise clone with `cloneTree` into a folder beside the final one, whose name begins with `.` and ends with `.tmp`,
   and rename the commit's folder into place last. A copy that exists is therefore whole. Remove leftover `.tmp` folders
   when `threadSources` is made.
5. The last part of the path is the base name of `root`, because a thread's tools name a project by its folder.
6. Hold `mu` while a copy is made or removed. Fetching happens outside it.
7. `prune` leaves the newest copy of each project, and every path in `keep`. It only ever removes folders under its own
   `dir`, and does not follow links.
8. Git's own output is logged and never returned.

**Tests.** Use a local repository as the origin, as the mirror tests do.

- `TestThreadSourceReadsTheBranchTheFactoryBuildsFrom`: the project's folder is one commit behind, and the copy is not.
- `TestThreadSourceIsReusedForTheSameCommit`.
- `TestThreadSourceKeepsTheProjectsFolderName`.
- `TestThreadSourceWithoutARepositoryIsTheProjectsFolder`.
- `TestThreadSourceWhenTheFetchFailsUsesTheNewestCopy`, and `TestThreadSourceWhenTheFirstFetchFailsUsesTheProjectsFolder`.
- `TestThreadSourceLeavesNoHalfCopy`: a failed clone leaves nothing that a later call would return.
- `TestThreadSourcePruneKeepsNewestAndNamed`.
- `TestThreadSourceNeverChangesTheProjectsFolder`: its head, its status and its uncommitted file are the same after.

**Verify.** `go test ./web/bridge -run 'ThreadSource|Mirror'`

**Commit.** `Threads: clean copies of a project's code`, ending with the line `Plan-step: 4`.

## Task 5 — Threads read the copies

**Goal.** A Marshal thread's session is opened and resumed on the copies.

**Files.** `web/bridge/threads.go`, `web/bridge/thread_store.go`, `web/bridge/coordinator_agent.go`,
`web/bridge/threads_test.go`, `docs/marshal-threads/feature-spec.md`.

**Steps.**

1. Keep `projectRootsForSession` for the coordinator. For a thread with no runner, map each of its projects through
   `rootFor` after the list is sorted and cut to its limit, so the projects and their order stay as they are. A thread with
   a runner keeps the plain folders.
2. Do this after the early return in `threadEnsure`, so a running agent's folders never change under it.
3. Use the same list for resuming and for opening a new session, and store it in `Sources` once the session is open.
4. Call `prune` after a session was opened, with the `Sources` of every thread that is not closed. A failure to prune is
   logged and never fails the thread.
5. Add one sentence on this to the threads spec where it says a thread needs no checkout.

**Tests.**

- `TestThreadSessionOpensOnTheCleanCopy`: the additional directories the test agent received name the copy.
- `TestThreadResumeReadsTheLatestCommit`: a commit pushed between two starts is in the folder the second one received.
- `TestThreadOnAnOutsideAgentKeepsTheProjectsFolder`.
- `TestThreadStartsWhenNoCopyCanBeMade`.
- `TestRunningThreadKeepsItsFolders`: a second message to a live thread prepares nothing.
- `TestClosedThreadsCopyIsPruned`.

**Verify.** `go test ./web/bridge/...`, which includes `TestWebIsStdlibOnly`.

**Commit.** `Threads: a thread reads the branch the factory builds from`, ending with the line `Plan-step: 5`.

## Final verification

- `gofmt -l internal web` prints nothing, and `go vet ./...` passes.
- `scripts/test.sh` passes for the changed packages.
- `git diff --stat eccc04bc9 -- web/bridge/contract app` is empty.

**Integration note.** Stands alone. The page's half of the spec is the second plan, and neither needs the other.

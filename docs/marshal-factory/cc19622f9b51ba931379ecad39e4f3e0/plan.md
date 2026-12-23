# Marshal threads 2: the planning role, access and documents

**Goal.** A thread run by Marshal can read its projects' code and factory, write its own spec
and plans, and make drafts of its own. The daemon refuses everything else.

**Spec.** `docs/marshal-threads/feature-spec.md`: T16, T17, T18, T22, and T36 for documents.

**Base.** `main` at `03e7aa220` with plan 1 (`2026-12-24-threads-1-daemon-plan.md`) merged.

**Non-goals.** No external agents (plan 3). No "plans ready" card or approval (plan 6). No
Studio screens. Factory watch keeps its own tools and prompt; it changes only in task 1.

**Assumptions**, checked at the base commit:

- `CoordinationRegistry` is applied in one place, `startRuntime` in
  `internal/app/runtime.go`. `Runtime.ReloadConfig` (`internal/app/app.go`) and the new
  session path in `runtime.go` each call `buildAgentRunnerWithLock` and install its registry
  as built, and `Runner.copyReloadable` copies `Registry`, `Role` and
  `SystemPromptAddendum`. So a settings save or an MCP sign-in gives a coordinator session
  every tool today.
- `git.status`, `git.diff`, `git.log` and `git.blame` always run in the session's active root,
  and `repo.search` starts there. A thread's own folder is empty, so it needs these tools
  bound to its projects' roots.
- `native.SafeResolve(root, rel)` refuses absolute paths, `..` and links that leave `root`.
- `question.ask` and `ask_user` are refused for every role but `RoleGeneral`, and
  `question.ask` also while Auto is on.
- The daemon's `/mcp` answers a built-in session through `mcpToolCall`
  (`web/bridge/mcptools.go`), with the binding from `s.toolPrincipal(c).Binding`.

## Contracts

`internal/llm/routing/types.go`:

```go
// RoleThread is a Marshal thread's role: it talks with the person like the general role
// and takes the marshal slot like RoleCoordinator. It is in neither AllRoles nor a settings
// list.
RoleThread AgentRole = "thread"
```

`internal/agent/runner.go`:

```go
// conversational reports whether the runner's role talks with a person: it may ask, be
// steered, and keeps the earlier turns' tool ledger.
func (r *Runner) conversational() bool
```

`internal/app/conversation_role.go` (new):

```go
// conversationRole is what a runtime was composed as. It never changes after the start.
type conversationRole string

const (
	conversationProject     conversationRole = ""
	conversationCoordinator conversationRole = "coordinator"
	conversationThread      conversationRole = "thread"
)

// composeConversation limits a newly built runner and registry to the runtime's role and
// returns the registry to install. Every build goes through it: the start, a reload and a
// new session. A thread whose project tools cannot be built gets an error, never the
// standard tools.
func composeConversation(role conversationRole, projects []PlanningProject, cfg config.Config,
	runner *agent.Runner, reg *registry.Registry) (*registry.Registry, error)
```

`internal/app/planning.go` (new):

```go
// PlanningProject is one project a thread may read.
type PlanningProject struct {
	Name string // the folder's name, made unique with -2, -3…
	Root string
}

// planningProjects names the session's additional directories, in their order.
func planningProjects(roots []string) []PlanningProject

// PlanningRegistry holds the only tools a thread has: transcript_read, todo.write,
// question.ask and tools.select from src; Marshal's Studio tools from src; and file.read,
// repo.search, git.status, git.diff, git.log and git.blame bound to the projects.
func PlanningRegistry(src *registry.Registry, projects []PlanningProject, cfg config.Config) (*registry.Registry, error)

// planningPrompt is the role's instructions (T18).
func planningPrompt(projects []PlanningProject) string

// WithThreadRole composes the runtime as a Marshal thread.
func WithThreadRole() Option
```

`internal/skills/builtin.go`: `func BuiltinText(name string) (string, bool)`, an embedded
skill's text without its front matter.

`internal/acp/run.go`: `RunOptions.Thread bool`; `marshal acp --thread`, given by the bridge
for a thread's folder in place of `--coordinator`.

`web/bridge/contract/thread.go`:

```go
type ThreadDocumentKind string

const (
	ThreadSpec ThreadDocumentKind = "spec"
	ThreadPlan ThreadDocumentKind = "plan"
)

// ThreadDocument is one document of a thread, without its text.
type ThreadDocument struct {
	ID      string             `json:"id"`
	Kind    ThreadDocumentKind `json:"kind"`
	Title   string             `json:"title"`
	Order   int                `json:"order"` // plans, in build order from 1; 0 for the spec
	Version int                `json:"version"`
	Bytes   int                `json:"bytes"`
	SHA256  string             `json:"sha256"` // of the text
	SavedAt time.Time          `json:"savedAt"`
}

// ThreadDocuments is GET /api/threads/{id}/documents: the spec, then the plans in order.
type ThreadDocuments struct {
	Documents []ThreadDocument `json:"documents"`
}

// ThreadDocumentText is GET /api/threads/{id}/documents/{document}, with ?version= for an
// earlier one.
type ThreadDocumentText struct {
	Document ThreadDocument `json:"document"`
	Text     string         `json:"text"`
}
```

`Thread` gains `Documents int json:"documents,omitempty"` and `ItemIDs []string
json:"itemIds,omitempty"`. `FactoryProvenance` gains, last, `ThreadID string
json:"threadId,omitempty"`. `MarshalSessionBinding` gains `ThreadID string
json:"threadId,omitempty"`, and `factoryPrincipal` gains `ThreadID`.

`web/bridge/thread_documents.go` (new):

```go
const threadDocumentLimit = 512 << 10 // one document, as the planner's plan limit

var (
	errThreadDocument        = errors.New("bridge: invalid thread document")
	errThreadDocumentUnknown = errors.New("bridge: unknown thread document")
	errThreadDocumentStale   = errors.New("bridge: the document changed since it was read")
)

// SaveDocument stores a new document (id "") or a new version of one. expected is the
// version the caller last read, 0 for a new document.
func (s *threadStore) SaveDocument(threadID, id string, kind contract.ThreadDocumentKind,
	title, text string, order, expected int) (contract.ThreadDocument, error)
func (s *threadStore) Documents(threadID string) ([]contract.ThreadDocument, error)
// Document reads one version; 0 is the newest.
func (s *threadStore) Document(threadID, id string, version int) (contract.ThreadDocument, string, error)
// RemoveDocument takes a document off the list. Its versions stay on disk.
func (s *threadStore) RemoveDocument(threadID, id string) error
```

`web/bridge/thread_access.go` (new):

```go
// threadTools is every tool a thread may call on /mcp. A name not here is refused before
// it reaches the tool, whatever the thread's capabilities are.
var threadTools = map[string]bool{ /* listed in task 5 */ }

// marshalThreadFactoryAccess is a thread's base access: read, create a draft, edit a draft.
func marshalThreadFactoryAccess() MarshalFactoryAccess

// limitThreadAccess turns off everything a thread may never do, after a project's or a
// session's own settings were applied, so no setting can widen a thread.
func limitThreadAccess(access MarshalFactoryAccess) MarshalFactoryAccess

// threadToolArgs checks one call against the thread and returns the arguments to run it
// with, planDocument and specDocument replaced by the documents' texts.
func (s *Server) threadToolArgs(rec threadRecord, name string, args json.RawMessage) (json.RawMessage, error)
```

## Task 1: A role survives a reload

**Goal.** A coordinator session keeps its limited tools after a settings save and after a
new session.

**Files.** `internal/app/conversation_role.go`, `runtime.go`, `app.go`, `coordinator.go`,
`conversation_role_test.go`.

**Steps.**

1. Store the role and the additional directories on `Runtime` at the start.
2. Move the body of the `runOpts.coordinatorRole` block in `startRuntime` into
   `composeConversation`. Call it there, in `ReloadConfig` and in the new-session path,
   directly after `buildAgentRunnerWithLock` succeeds and before anything uses the registry.
3. An error from it in the two later places takes the same path as a failed build there: the
   previous configuration stays.

**Tests.**

- `TestCoordinatorKeepsItsToolsAfterAReload`: after `ReloadConfig` with a changed setting,
  neither `rt.ToolRegistry` nor the live runner's registry has `shell.run` or `file.write`,
  and the runner's role and prompt are unchanged. **It must fail before step 2.**
- `TestCoordinatorKeepsItsToolsInANewSession`: the same for the new-session path.
- `TestProjectSessionIsNotLimited`: a project session has `shell.run` before and after.

**Verify.** `go test ./internal/app -run 'TestCoordinat|TestProjectSession'`

## Task 2: The thread role talks with the person

**Goal.** The agent loop treats a thread as a conversation, on the marshal model slot.

**Files.** `internal/llm/routing/types.go`, `router.go`, `internal/agent/runner.go`,
`execute.go`, `step.go`, and their tests.

**Steps.**

1. Add `RoleThread`. `RoleSlot` answers `SlotMarshal` for it, and `ResolveRoleIfBound` counts
   it as bound where it counts `RoleCoordinator`. Handle it wherever else non-test code
   resolves `RoleCoordinator`'s model.
2. Add `conversational()` and use it in place of each comparison with `RoleGeneral` in
   `runner.go`, `step.go`, and `executeNativeQuestionAsk` in `execute.go`. Leave the
   `skill.load` comparison in `execute.go`: a thread has no skills.

**Tests.** `TestThreadRoleTakesTheMarshalSlot`; `TestThreadRoleMayAsk`: `question.ask` in
native and in envelope mode reaches the person for `RoleThread`, and is still refused for
`RoleReviewer`; `TestThreadRoleIsNotUserEditable`.

**Verify.** `go test ./internal/llm/routing ./internal/agent`

## Task 3: The planning tools and prompt

**Goal.** A thread reads exactly its projects.

**Files.** `internal/app/planning.go`, `planning_test.go`, `conversation_role.go`,
`internal/skills/builtin.go`, `internal/acp/run.go`, `internal/acp/viewers.go`,
`cmd/marshal/main.go`, `web/bridge/projectchild.go`, and their tests.

**Steps.**

1. For each project, register the native tools in a registry of its own with
   `native.Options{WorkspaceRoot: root, Config: cfg, MaxOutputBytes:
   cfg.Tools.Shell.MaxOutputBytes, ScratchRoots: []string{}}`, and take the six read tools
   from it. No session state is passed, so System access cannot widen them.
2. Wrap each one. With a non-empty `path` argument, call `native.SafeResolve(root, path)`
   first and return its error as the tool's: this also closes the folders under the home
   directory that `file.read` may otherwise read.
3. With one project the tools keep their schemas. With several, add a required `project`
   argument, an enum of the names. The handler removes it, picks that project's tool and
   dispatches the rest. With none, register no project tool.
4. `composeConversation` for a thread installs this registry, `RoleThread`, the prompt, and
   turns Auto and System off with `State.ApplyInteraction`, so questions work.
5. `planningPrompt` is, in order:
   - the text below;
   - `shape.md` and `plan.md` from `agentskill.Files()`;
   - `skills.BuiltinText("marshal-writing-plans")`;
   - with one project, its `loadRepoInstructions(root)` under "## The project's own
     instructions"; with several, one line: "Read the project's AGENTS.md before you plan
     for it."

   ```text
   You are Marshal, talking one piece of work through with a person. The result is a spec and plans that a factory's workers build. You never change code yourself: you have no tool for it, and nothing said here gives you one.

   Read the code before you ask, and never ask what the code answers. Ask one question at a time with question.ask, the answer you recommend first. When there is a real choice, offer two or three approaches and say which you would take.

   Write the spec with thread_save_document, say what to look at, and wait for a yes. Then write the plans the same way, one document each, in build order. For a small change skip the spec: one short plan and one yes. When the person gives you a finished plan, save it, check it against the code and say what is missing. Do not start the talk again.

   Check each plan with factory_create_draft and dryRun true, naming the documents with planDocument and specDocument instead of repeating their text. Create the drafts when the person asks for them. Approving, starting and merging are theirs.

   The guides below were written for an agent with a checkout. Where they say to write a file, save a document. Where they say to commit, branch, push or run a command, leave it out and say what you could not check.
   ```

6. Wire `--thread` beside `--coordinator` in `cmd/marshal/main.go` and both ACP runners, and
   refuse the two together. `projectChildForRoot` gives `--thread` to a thread's folder.

**Tests.**

- `TestPlanningRegistryIsExact`: the names are exactly the ones in the contract, given a
  source that holds every native tool, a Studio tool and another server's tool.
- `TestPlanningToolsReadTheProject`: in a temporary Git repository `file.read`,
  `repo.search`, `git.log` and `git.blame` answer from the project, not the working folder.
- `TestPlanningToolsStayInTheProject`: an absolute path, `../x`, a link out of the project,
  and a file under `~/.config/marshal/skills` are each refused, for every tool with a `path`.
- `TestPlanningToolsNameTheProject`: with two projects a call without `project` is refused,
  and each name reads its own; two folders with one name get different names.
- `TestThreadKeepsItsToolsAfterAReload`.
- `TestThreadAsksInAutoConfig`: with Auto as the configured mode the session starts with it
  off, and a reload leaves it off.
- `TestPlanningPrompt`: it has the text above, both guides, the skill and the project's
  instructions, and no `factory_submit_plans`.

**Verify.** `go test ./internal/app ./internal/skills ./internal/acp ./cmd/marshal`

## Task 4: Documents

**Goal.** The daemon keeps a thread's spec and plans, each save a new version.

**Files.** `web/bridge/contract/thread.go`, `web/bridge/thread_documents.go`,
`web/bridge/threads.go`, `web/bridge/thread_documents_test.go`, and the generated Dart file.

**Steps.**

1. Store them in `documents/<id>/` in the thread's folder: `v<n>.md` for each version and
   `document.json` for the list entry. Write the text first, then the entry: a crash between
   leaves a text no entry names, and the next save of that version replaces it.
2. Refuse with `errThreadDocument`, saying why: an unknown kind, a blank title or one over
   200 bytes, a blank text, text over the limit or not UTF-8, a second spec, a plan without an
   order. A save with the wrong `expected` is `errThreadDocumentStale`. Two plans may not have
   the same order.
3. Add the two read routes, and `Documents` to `threadView`.
4. The restart text of plan 1 (task 4, step 5) gains, when there are documents, "Its
   documents are saved. Read them with thread_documents and thread_read_document."

**Tests.** `TestThreadDocumentVersions` (both versions readable after a reopen);
`TestThreadDocumentStaleSave`; `TestThreadDocumentRefusals`, one case per rule;
`TestThreadDocumentOrder` (spec first, then plans); `TestThreadDocumentRemoveKeepsVersions`;
`TestThreadDocumentRoutes` (an ID with `../`, and another thread's document, are 404).

**Verify.** `go test ./web/bridge/... -run 'TestThreadDocument|TestDartContract'`

## Task 5: Access on the daemon

**Goal.** Whatever tools an agent claims to have, `/mcp` allows a thread only its own acts.

**Files.** `web/bridge/thread_access.go`, `thread_access_test.go`, `client.go`,
`factory_types.go`, `contract/factory.go`, `mcp.go`, `mcptools.go`, `mcp_factory_auth.go`,
`marshal_enrollment.go`, `marshal_studio_tools.go`, `threads.go`.

**Steps.**

1. **Enrollment.** Replace plan 1's refusal: a request with a thread's root is issued a
   credential when the thread is open and its session is the stored one or is being opened,
   as the coordinator's check does it. The binding has `ThreadID`, no `CoordinatorTaskID`, and
   the thread's first project. `marshalBindingIn` moves it only to the thread's own projects.
2. **Capabilities.** In `marshalStatusLocked` a binding with a `ThreadID` starts from
   `marshalThreadFactoryAccess()`, and `limitThreadAccess` is the last step, after the
   project's and the session's layers. In `validMarshalBindingLocked` a thread that is
   closed or gone is refused, so a credential dies with its thread.
3. **Names.** At the top of `mcpToolCall`, before the audit record and the switch:

   ```go
   if threadID := s.toolPrincipal(c).Binding.ThreadID; threadID != "" {
   	rec, args, err := s.admitThreadCall(threadID, p.Name, p.Arguments)
   	if err != nil {
   		writeFactoryToolFailure(w, req.ID, threadToolFailure(err))
   		return
   	}
   	if s.threadToolCall(w, req.ID, rec, p.Name, args) {
   		return
   	}
   	p.Arguments = args
   }
   ```

   `threadTools` is `factory_projects`, `factory_defaults`, `factory_list`, `factory_get`,
   `factory_status`, `factory_health`, `factory_activity`, `factory_transcript`,
   `factory_timeline`, `factory_queue`, `factory_create_draft`, `factory_update_draft`,
   `thread_documents`, `thread_read_document`, `thread_save_document` and
   `thread_remove_document`. `tools/list` offers a thread exactly these.
4. **Its own drafts.** `factoryPrincipal` carries the binding's `ThreadID` into the
   provenance. `threadToolArgs` refuses `factory_update_draft` unless the item's first event
   has this thread's ID in its provenance. The answer is `not_found`, so it does not reveal
   the item. After a draft is created its ID is added to the thread's record; `ItemIDs` is for
   display and is never what allows a change.
5. **Documents as arguments.** `factory_create_draft` and `factory_update_draft` take
   `planDocument` and `specDocument`, IDs of this thread's documents, in place of `plan` and
   `spec`. Giving both forms is refused. The two arguments are in the schemas a thread is
   shown and are refused for every other caller, as unknown arguments are today.
6. **Lifetime.** Closing or deleting a thread revokes its credential. `DELETE` answers 409
   `submitted` when the thread has items.

**Tests.** Each calls `/mcp` with a thread's real credential.

- `TestThreadMayDoItsWork`: reads, saves a document, dry-runs and creates a draft from
  documents, revises that draft.
- `TestThreadIsRefusedEverythingElse`: every tool `/mcp` serves that is not in `threadTools`
  is refused, built from the full tool list so that a new tool is covered.
- `TestThreadCannotBeWidened`: with every capability turned on in the project's defaults and
  in an override for its session, approve, operate, merge and answer stay off.
- `TestThreadProjectDenialHolds`: a project that turns off `createDraft` refuses the create.
- `TestThreadCannotTouchOthersDrafts`: a person's draft and another thread's.
- `TestThreadStaysInItsProjects`: reads and drafts in another project are refused, and an
  any-project thread reaches a project added later.
- `TestThreadAccessEndsWithTheThread`: after close the same credential is unauthorised, and
  after a daemon restart the old one is too.
- `TestThreadDraftsAreItsOwnAfterANewSession`: with a replaced session it still revises its
  earlier draft.
- `TestThreadWithDraftsIsNotDeleted`.

**Verify.** `go test -race ./web/bridge -run 'TestThread|TestMCP|TestMarshal|TestCoordinator'`

## Task 6: Full verification

Run and fix until clean: `gofmt -l web internal cmd` (no output), `go vet ./...`,
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`,
`scripts/test.sh`. Add `--thread` to the `acp` line of `AGENTS.md` only if `--coordinator` is
named there.

**Integration.** One pull request. Task 1 also fixes Factory watch, so say so in the
description. Plan 3 serves the same registry to an external agent.

# External agents plan 5: Plan first is a thread — implementation plan

Date: 2026-12-01. Status: approved 2026-12-01.

Base: `main` at `58ca1a9a`, with these applied first:

1. [plan 1](2026-12-01-ea-1-engine-plan.md) and
   [plan 2](2026-12-01-ea-2-studio-plan.md);
2. `docs/studio-flutter/plans/2026-12-01-factory-ready-plan.md`, which rewrites the
   handoff sheet and its model. **If it has not been merged, stop**: this plan's
   handoff steps are written against its Contracts.

[Plan 3](2026-12-01-ea-3-registry-plan.md) is not needed.

Design: [design.md](../design.md), decision 2 of *Decided by the user*, and D5. The
[2026-11-15 design](../../studio-fleet-factory/claude-acp-worker-design.md)'s rules
about a handoff still hold: documents by default, files only as the user selected
and reviewed them, and nothing applied before approval.

Planning settled these, and design.md records them:

- **A planning thread is an ordinary agent.** It is spawned as every other is, on
  any configured agent, and differs in three things: it starts in Ask, its first
  prompt asks for a plan, and it is marked as planning. Everything else, resuming
  included, is what an agent already has.
- **The plan is what the agent last said.** A planning thread asks for the whole
  plan as the final answer. The person reads it in the thread, and can edit the text
  before it is frozen.
- **It starts in its own worktree, when the project can have one.** The worktree is
  the project's, so D5's permission covers it, and it needs no registered
  repository. A project that cannot have one plans in place: in Ask, nothing is
  written, and only documents can be handed off.
- **Files come from the worktree's own base.** The old planner captured against
  `HEAD`, which moves when the agent commits. The worktree's recorded starting
  commit does not.
- **A handoff with no files carries no snapshot.** Today every capture binds the
  work to one base commit, and `Seed` refuses a base that has moved, so a plan of
  text alone goes stale as soon as someone merges. The text is bound by the
  approval's own hash.
- **A handoff with files is refused at once when the branch has moved**, rather than
  failing later in `Seed`.
- **The planner is removed, not deprecated.** No record of it can be continued. Its
  snapshots and blobs stay, because factory items refer to them.

**How this plan is written.** As plans 1 to 3: prose steps, pinned names, Contracts
hold declarations only, and "as `X` does" means `X` is the model to copy. The
planning prompt in task 2 is given whole: it is content.

## What is there today

Read, and run where marked, on 2026-12-01. It is why the planner is removed rather
than repaired.

1. **Nothing freezes a plan.** `PlanningModel.snapshot` has no caller in `app/lib`
   (grep). `latest` is always null, so `reviewForPlanner` (`shell.dart:2588`) passes
   an empty plan and no snapshot, and `factoryNormalize` refuses the draft: "title,
   plan and repository required". **The handoff can never work.** Its tests call
   `snapshot` themselves.
2. **The prompt is dropped.** `_startPlanning` (`new_work_model.dart`) sends a project
   and a mode. What the person typed goes nowhere.
3. **A permission cannot be answered.** The app posts `{"approved": true}`, which
   `worker_acp.go` returns verbatim. ACP expects a `selected` outcome with an
   `optionId`.
4. **Live checkouts are pruned.** *(run)* With an active planner record and an unsaved
   file in its tree, `Prune` reclaimed 7 bytes and the tree was gone. `Prune` (`web/bridge/disk.go:146`) keeps the
   working trees of agents. A planner's directory is in the same place and is no
   agent's, so a prune, which a spawn can start by itself when the disk is nearly
   full, deletes it with the planner's edits.
5. **A planner is lost on reload** (no list), **cannot be resumed**, and needs an
   environment variable an installed service does not carry (the design's *The
   gap*).

## Goal

- "Plan first" starts a thread that plans, on the project's agent or the one chosen,
  with what the person typed.
- The thread is listed, resumed, answered and steered as every other.
- "Hand to the factory" takes the plan the agent wrote, lets the person edit it and
  choose files, freezes both, and opens the review that exists.
- The planner, its routes, its transcript and its environment variable are gone.

## Non-goals

- Changing the factory, the approval, or what a handoff review asks, beyond the two
  rules above.
- A planner that answers the factory's questions. `PlannerDelegationEnabled` and the
  MCP tools are another thing, and are unchanged, as is `factory_revision_planner.go`.
- Working drafts. A frozen plan is not a draft.
- Handing off from a thread that is not a planning thread.
- Reading old planners in the Studio.

## Assumptions

- **Spawning.** `spawnAgent` and `SpawnClaimed`, as plan 2 leaves them. The first
  prompt is dispatched in `spawnAgent` after the claim, by `rt.reg.Prompt`
  (`http.go`), from `body.Prompt`; `Agent.Prompt` stores what the agent is titled by.
- **Isolation.** `session/new`'s answer carries `workspace` with `activeRoot`,
  `branch`, `baseSha` and `targetBranch` (`internal/acp/worktree.go:26`). The bridge
  reads the branch and the target only (`fleet.go`, `spawn`). An agent's worktrees
  live in `<project>/.marshal/worktrees` (`internal/worktree/dir.go:12`).
  `isolationSupport` (`fleet.go:2114`) answers whether a project can have one. A
  merge clears the agent's isolation fields (`fleet.go`, `Merge`).
- **Containers.** A workspace agent's paths are its own; `rt.bridgePath`
  (`agentpath.go:60`) turns one into the bridge's, and answers a path outside `/work`
  **unchanged**. So its answer must be checked before it is used.
- **The capture is sound and worth keeping.** `planner_snapshot.go` reads each file
  twice, follows no link, refuses `.git`, `.marshal`, `.env*`, keys and ignored files,
  writes content-addressed blobs before an immutable record, and verifies every byte
  on read. It needs a directory and a base commit. `fleet.git.runCtx` is the bridge's
  hardened git, and works in a worktree *(run)*: after the agent committed, a file read
  against the worktree's recorded base was the original, and read against `HEAD`, as
  the planner reads it, was the agent's own version.
- **Blobs are the factory's too.** `preflightSeed` (`factory_git.go:214`) reads
  `<state>/planners/blobs`. The directory keeps its name, and the JSON of a snapshot
  keeps its fields.
- **A message's content is whole on the wire.** `wireItem`
  (`internal/viewmodel/wire.go:197`) caps reasoning, not `Content`. A `final` node
  holds the agent's last answer, and the Studio's `StackStore` has it.
- **The session index hides owned sessions.** `ownedSessions` (`sessions.go:126`)
  names planners among them; with no planner there is nothing to name.
- **After the factory-ready plan**, `HandoffModel` takes `choices`, `ProjectDefaults`
  has lost its host and authority, and the sheet has a target branch. It still takes
  `reviewedSnapshot`, `plannerID` and `handoffSnapshot`, which this plan renames.
- **Test baseline**: plan 2's, with the factory-ready plan's tests.

## Contracts

```go
// web/bridge/contract/spawn.go — new SpawnRequest field

// Plan starts a planning thread: the agent plans Prompt and changes nothing until
// the person says so. It needs a prompt.
Plan bool `json:"plan,omitempty"`

// web/bridge/contract/agents.go — new AgentStatus field
Planning bool `json:"planning,omitempty"`
```

```go
// web/bridge/contract/planner.go keeps PlannerSnapshotArtifact, PlannerSnapshotRequest,
// PlannerRejection, PlannerSnapshotFile, PlannerSnapshotView and PlannerSnapshotReply,
// and loses every other type. It is renamed plansnapshot.go.

// PlanBaseMoved is the code of a handoff refused because its files were changed
// against a commit the target branch no longer is.
const PlanBaseMoved = "plan_base_moved"
```

```go
// web/bridge/workspace.go — new Agent fields, all bridge-view
Planning bool   `json:"planning,omitempty"`
Root     string `json:"root,omitempty"`    // the isolated worktree
BaseSHA  string `json:"baseSha,omitempty"` // the commit it started from

// web/bridge/fleet.go — new SpawnOptions field
Planning bool
```

```go
// web/bridge/plan_prompt.go (new)

// planningPrompt is the first prompt of a planning thread.
func planningPrompt(request string) string
```

```go
// web/bridge/plan_snapshot.go (planner_snapshot.go, renamed and cut)

// PlanSnapshots freezes what a planning thread produced.
type PlanSnapshots struct{ /* unexported */ }

func newPlanSnapshots(fleet *Fleet, stateDir string) *PlanSnapshots

func (s *PlanSnapshots) Create(ctx context.Context, agentID string, req PlannerSnapshotRequest) (PlannerSnapshotReply, error)
func (s *PlanSnapshots) Get(agentID, snapshotID string) (PlannerSnapshotView, error)
func (s *PlanSnapshots) Handoff(ctx context.Context, agentID, snapshotID string, draft FactoryCreate) (FactoryItem, error)

// planTree is where an agent's files are captured from.
type planTree struct {
	Dir  string // resolved; inside the project's worktrees
	Base string
}

// tree answers the agent's worktree; ok is false for an agent with none.
func (s *PlanSnapshots) tree(a Agent) (t planTree, ok bool, err error)

// The record's owner is agentId. A record with plannerId is an old one, and belongs
// to no agent.
//   plannerSnapshotRecord.AgentID string `json:"agentId,omitempty"`

var errPlanBaseMoved = errors.New("the target branch has moved")
```

```go
// web/bridge/factory_effects.go — taken out of the code that resolves an item's base
func (f *Fleet) targetHead(ctx context.Context, repo Repo, branch string, cred Credential) (string, error)

// web/bridge/disk.go
// legacyPlannerTrees are the working trees of planners that were not ended, by
// directory name. Prune keeps them.
func legacyPlannerTrees(stateDir string) map[string]bool
```

```
POST /api/agents/{id}/plan/snapshots                       PlannerSnapshotRequest
GET  /api/agents/{id}/plan/snapshots/{snapshotId}          PlannerSnapshotView
POST /api/agents/{id}/plan/snapshots/{snapshotId}/handoff  FactoryCreate
```

```dart
// app/lib/src/model/plan_handoff_model.dart (new)

/// What "Hand to the factory" collects before the review: the plan, the
/// specification, and the files the person selected.
class PlanHandoffModel extends ChangeNotifier {
  PlanHandoffModel({
    required String agentID,
    required String? Function() lastAnswer,
    Future<List<DiffFile>> Function()? changed, // null: the agent has no worktree
    required Future<PlannerSnapshotReply> Function(PlannerSnapshotRequest) capture,
  });

  String plan;
  String spec;

  /// Whether the person changed the plan since it was taken from the thread.
  bool get edited;

  /// Whether the thread has answered again since the plan was taken from it.
  bool get newerAnswer;
  void takeAnswer();

  List<DiffFile> get files;
  Set<String> get selected;
  void toggle(String path);

  /// Why it cannot be frozen, or null.
  String? get problem;

  Future<PlanSnapshot?> freeze();
  String? get failure;
}

// app/lib/src/model/plan_snapshot.dart (new): PlanSnapshot (PlannerSnapshot, moved
// and renamed) and planSummary, unchanged.

// app/lib/src/model/handoff_model.dart
//   plannerID becomes agentID; reviewedSnapshot is a PlanSnapshot.
```

## Task 1: The bridge knows an agent's worktree

**Goal:** an isolated agent's record holds where its worktree is and what it started
from, and nothing can be read through it that is not the project's.

**Files:** `web/bridge/workspace.go`, `fleet.go`, `fleet_test.go`,
`web/bridge/plan_snapshot.go` (the `tree` function alone, for now),
`web/bridge/plan_tree_test.go` (new).

**Steps:**

1. `spawn` decodes `activeRoot` and `baseSha` beside `branch` and `targetBranch`. Root
   is `rt.bridgePath` of the active root. Both are recorded with the isolation, and
   cleared wherever `Isolated`, `Branch` and `TargetBranch` are (`Merge`, `Discard`).
   An agent recorded before this has neither.
2. `tree(a)`: not ok when the agent is not isolated or has no root. Otherwise the root
   and `<a.Project>/.marshal/worktrees` are both resolved through their links, and the
   root must be a directory strictly inside the other. The base must match
   `plannerCommitPattern`. Anything else is `errPlannerUnavailable`, naming the agent
   and not the path: what an agent reports is not trusted to be a path, and a
   container's can name any place on the host.
3. Tests: `TestAnIsolatedAgentRecordsItsTree`, `TestAMergedAgentHasNoTree`,
   `TestATreeOutsideTheProjectIsRefused`, `TestATreeThatIsALinkOutIsRefused`,
   `TestTheWorktreesDirectoryItselfIsNotATree`,
   `TestAContainersPathOutsideItsWorkIsRefused`,
   `TestAnOlderAgentHasNoTree`, `TestABaseThatIsNotACommitIsRefused`.

**Verify:** `TMPDIR=/private/tmp go test ./web/bridge -run 'Tree|Isolat|Merge|Discard'
-count=1` passes.

## Task 2: Spawning a planning thread

**Goal:** a spawn with `plan` starts an agent that plans and changes nothing.

**Files:** `web/bridge/contract/spawn.go`, `agents.go`, `contract.g.dart`
(generated); `web/bridge/http.go`, `fleet.go`, `workspace.go`, `plan_prompt.go`,
`plan_prompt_test.go` (new), and the spawn tests.

**Steps:**

1. Declare the fields and regenerate the Dart module.
2. In `spawnAgent`, with `body.Plan`:
   - an empty prompt is 400: `A plan needs something to plan.`
   - an explicit mode other than `ask` is 400: `A planning thread starts in Ask.` The
     mode is `ask` and Auto is an explicit false, whatever the project's defaults are.
   - isolation is on when `isolationSupport` answers that the project can, unless the
     request says otherwise.
   - the agent chosen is plan 2's, unchanged: the project's default, or the request's.
3. `SpawnOptions.Planning` is recorded on the agent and reported by `Snapshot`.
   `spawnRequestDigest` gains it with `omitempty`.
4. The dispatch sends `planningPrompt(body.Prompt)`. `Agent.Prompt`, and so the
   title, stays what the person typed.
5. `planningPrompt` is this text, then a blank line, then the request:

   > Plan the work below. Do not change any files and do not run anything that
   > changes the repository. Read what you need to, and check anything the plan
   > depends on rather than assuming it.
   >
   > If a decision is the user's to make and you cannot find the answer, ask before
   > you write the plan.
   >
   > When you are ready, reply with the complete plan and nothing else. It will be
   > carried out by someone who sees only the plan and the repository, so it must
   > stand by itself: what will be true when the work is done, what is out of scope,
   > and then numbered tasks under headings of the form `## Task 1: …`. For each task
   > name the files, what changes in them, the tests to add, and the command that
   > shows it worked.
   >
   > If the user asks for changes to the plan, reply with the whole plan again, not
   > with the changes alone.
   >
   > The work:

6. Tests: `TestAPlanStartsInAsk`, `TestAPlanIgnoresTheProjectsAuto`,
   `TestAPlanNeedsAPrompt`, `TestAPlanInActIsRefused`, `TestAPlanIsIsolatedWhenItCan`,
   `TestAPlanWithoutIsolationStarts`, `TestAPlanIsTitledByTheRequest`,
   `TestAPlanRunsOnTheChosenAgent`, `TestAReplayedPlanIsPromptedOnce`,
   `TestASpawnWithoutAPlanKeepsItsDigest`, `TestTheFleetReportsPlanning`,
   `TestThePlanningPromptEndsWithTheRequest`.

**Verify:** `TMPDIR=/private/tmp go test ./web/bridge/contract/... -count=1` and
`go test ./web/bridge -run 'Spawn|Plan' -count=1` pass.

## Task 3: Freezing an agent's plan

**Goal:** the capture works on an agent instead of a planner.

**Files:** `web/bridge/planner_snapshot.go` → `plan_snapshot.go`,
`planner_snapshot_test.go` → `plan_snapshot_test.go`, `web/bridge/contract/planner.go`
→ `plansnapshot.go`, `planner_store.go` (its `plannerWriteAtomic` moves to
`plan_snapshot.go`), `http.go`.

**Steps:**

1. Rename the files with `git mv`, and change the service's type. The helpers keep
   their names: `plannerDigest`, `plannerFileCreate` and the rest are the factory's
   vocabulary too, and renaming them is not this plan's.
2. `Create(ctx, agentID, req)`: the agent must exist and be planning
   (`errPlannerNotFound`, `errPlannerInvalid: only a planning thread can be handed
   off`). The text limits are unchanged, and the plan must not be empty.
   - With no paths, no file or git is touched, and the base commit is the agent's when
     it has one, else empty.
   - With paths, `tree` must be ok (`errPlannerInvalid: this thread has no worktree to
     take files from`). Each file is captured from `t.Dir` against `t.Base`.
   Everything else about the capture is what it is now.
3. The record has `agentId` and the agent's project. `readSnapshot` requires it to be
   this agent's. An old record, with `plannerId`, is no agent's and answers 404.
4. `Context`, `listSnapshots` and the briefing are removed with their tests.
5. Register the two routes, beside the other agent routes. An agent that stopped can
   still be frozen: its worktree and its transcript are there.
6. Port every capture test, with an agent and a real `git worktree` in place of a
   planner and a checkout. Add `TestACaptureUsesTheWorktreesBase` (the agent committed,
   and the diff is still from the base), `TestDocumentsNeedNoWorktree`,
   `TestFilesNeedAWorktree`, `TestOnlyAPlanningThreadIsFrozen`,
   `TestAnOldPlannersSnapshotIsNoAgents`, `TestAnotherAgentsSnapshotIsNotThisOnes`,
   `TestAStoppedAgentCanBeFrozen`.

**Verify:** `TMPDIR=/private/tmp go test ./web/bridge -run 'Snapshot|Plan|Factory'
-count=1` passes.

## Task 4: The handoff

**Goal:** a frozen plan becomes a factory draft, and one that cannot be carried out is
refused now rather than later.

**Files:** `web/bridge/plan_snapshot.go`, `plan_snapshot_test.go`,
`factory_effects.go`, `factory_snapshot_test.go`, `http.go`.

**Steps:**

1. Take `targetHead` out of the code that fills `o.BaseSHA`
   (`factory_effects.go:103–117`), unchanged, and call it there.
2. `Handoff` keeps `handoff`'s checks: the record is this agent's, every byte is
   verified before the factory sees it, and the draft's repository is the one
   registered for the agent's project. Its plan and specification come from the
   record, never from the body.
3. **Without files**, `draft.EditSnapshot` is nil.
4. **With files**, it is the record's, after `targetHead` of the draft's target branch
   (else the repository's) equals the record's base. A different head is
   `errPlanBaseMoved`, 409 with the code and the words: `These files were changed
   against <first 12>, and <branch> is now at <first 12>. Bring the thread up to date
   and freeze it again, or hand off the plan without files.` A head that
     cannot be read is an error in git's words, and creates nothing.
5. `priorRequest` still answers a replay first, before any check that could have
   changed since: a replayed request answers the item it made.
6. The error mapping of `writeHandoffError` is kept, with the new error.
7. Tests: `TestADocumentsHandoffCarriesNoSnapshot`,
   `TestADocumentsHandoffSurvivesAMovedBranch`,
   `TestAFilesHandoffCarriesTheSelection`, `TestAFilesHandoffOnAMovedBranchIsRefused`,
   `TestARefusedHandoffCreatesNothing`, `TestAReplayedHandoffAnswersItsItem` (after the
   branch moved), `TestAHandoffUsesTheFrozenText`,
   `TestAHandoffForAnotherRepositoryIsRefused`,
   `TestACorruptSnapshotCreatesNothing`, and the factory's own seed tests, unchanged.

**Verify:** `TMPDIR=/private/tmp go test ./web/bridge -run 'Snapshot|Plan|Factory'
-count=1` passes.

## Task 5: The app freezes a plan

**Goal:** the Studio's model for taking a plan from a thread.

**Files:** `app/lib/src/model/plan_handoff_model.dart`, `plan_snapshot.dart` (new),
`handoff_model.dart`, `planning_model.dart`, `app/lib/src/client/bridge_client.dart`,
`docs/studio-flutter/route-parity.md`,
`app/test/model/plan_handoff_model_test.dart` (new), and the tests that name what
moved.

**Steps:**

1. Move `PlannerSnapshot` and `planSummary` to `plan_snapshot.dart` as `PlanSnapshot`.
   `planning_model.dart` exports them until task 8.
2. Three client methods, `freezePlan`, `planSnapshot` and `handOffPlan`, with their
   parity rows. The planner's stay until task 8.
3. `plan` begins as `lastAnswer()`, the newest `final` node's message. `edited`
   compares with what was taken. A newer answer is offered and never taken by itself;
   `takeAnswer` replaces the text, which the screen confirms when `edited`.
4. `files` is read once when the model opens, from the agent's diff route. None is
   selected. A failed read is an empty list and its words.
5. `problem`, in order: no text (`The agent has not written a plan yet.`); a plan over
   512 KiB; a specification over 512 KiB; both over 1 MiB together; over 100 files.
6. `freeze` sends exactly the text and the selected paths, and keeps the answer. A lost
   answer is not sent again by itself: an unused snapshot costs only space.
7. Tests, one for each rule, among them `the plan begins as the last answer`,
   `an edit is kept when the agent answers again`, `taking a newer answer replaces the
   text`, `no file is selected at first`, `only selected files are sent`,
   `an empty plan cannot be frozen`, `a lost answer is not sent again`.

**Verify:** `cd app && flutter test test/model test/client test/route_parity_test.dart`
passes.

## Task 6: Plan first in the composer

**Goal:** "Plan first" spawns a planning thread with what was typed.

**Files:** `app/lib/src/model/new_work_model.dart`,
`app/lib/src/ui/new_work/project_composer.dart`, `new_work_dialog.dart`,
`app/lib/src/model/thread_ref.dart`, `app/lib/src/ui/shell/shell.dart`, and their
tests.

**Steps:**

1. Starting with the kind `planFirst` takes the spawn path, with `plan: true`, no mode,
   the prompt and the agent. Isolation is sent only when the person changed the
   Workspace chip. The Permission mode chip reads `Ask` and is a pill whose note is
   `A plan starts in Ask. You can change it in the thread.`
   `_requestIdFor`'s content includes the kind.
2. Plan 2's refusal of Plan first on another agent is removed, with its test. A
   permission that is missing is asked for as plan 2 asks.
3. `StartedPlanner`, `NewWorkRoutes.plan`, `_startPlanning`, `onPlanned` and the shell's
   `_planners`, `_rememberPlanner` and their lookups are removed. The thread opens as a
   spawned agent's does.
4. `ThreadRef.planning` comes from `AgentStatus.planning`. Its title is the agent's,
   and its kind word in the header is `Plan`.
5. Tests: `plan first sends what was typed`, `plan first sends no mode`,
   `plan first runs on the chosen agent`, `plan first opens its thread`,
   `a planning thread is found after a reload` (from the fleet alone),
   `plan first asks for a missing permission`, `one press starts one thread`.

**Verify:** `cd app && flutter test test/model/new_work_model_test.dart
test/model/thread_ref_test.dart test/ui/new_work test/ui/shell_test.dart` passes.

## Task 7: Hand to the factory

**Goal:** a planning thread's plan is frozen and reviewed from its own screen.

**Files:** `app/lib/src/ui/thread/plan_handoff_sheet.dart` (new), `thread_header.dart`,
`thread_screen.dart`, `app/lib/src/ui/shell/shell.dart`,
`app/lib/src/ui/factory/handoff_sheet.dart`, `app/lib/main.dart`,
`docs/studio-flutter/design-system.md`, `app/test/support/screens.dart`,
`app/test/ui/thread/plan_handoff_sheet_test.dart` (new), and the handoff tests.

Read `docs/studio-flutter/design-system.md` first. This task adds no kit component.

**Steps:**

1. A planning thread's header has `Hand to the factory` before Share, as a `Btn`, and
   as a menu item below `Layout.narrow`. It is faint, with why as its tooltip, when:
   a turn is running (`The agent is still writing`); it waits on an answer (`Answer the
   agent first`); there is no final answer (`The agent has not written a plan yet`); or
   the host has no factory (`This host has no factory`). Other threads have no such
   control. The design system's line about the header says so.
2. It opens a `Sheet`, *Hand to the factory*:
   - `Field.multiline` Plan, and one line under it from `planSummary`.
   - when there is a newer answer, `The agent has answered again.` and `Use its latest
     answer`, which asks first when the text was edited.
   - `Field.multiline` Specification, `Optional`.
   - when the thread has a worktree with changes, `Files to include`: a row for each
     with its added and removed lines, unselected, opening its diff. The note:
     `The factory starts from the target branch. Files you select are applied to it
     exactly as they are now, and you will see each one before you approve.` With no
     changes the group is not drawn.
   - `Freeze and review`.
3. It freezes, and then, when paths were refused, shows each with its reason and
   `Review without them` and `Back`. Nothing is dropped silently.
4. Then the existing handoff sheet opens, bound to the snapshot, as `reviewForPlanner`
   did; that function is renamed `reviewForPlan` and takes the model. A `plan_base_moved`
   refusal is the sheet's failure in the bridge's words, with `Hand off without files`,
   which freezes the same text with none and opens the review again.
5. Closing either sheet keeps the plan, the specification and the selection for that
   thread while the app is open, in the thread's view state, so going back to the
   conversation loses nothing.
6. After a handoff the work item opens. The planning thread stays as it is, and can be
   handed off again.
7. Register the sheet with a fixture for loading, empty (no plan yet), stale, error and
   unavailable, and for: files, refused files, a newer answer, a moved branch.
8. Tests: the control's four reasons; a thread that is not planning has none; the plan
   begins as the last answer; editing and going back keeps it; no file is selected;
   refused files are named; the review shows the frozen text and not the field's later
   one; a moved branch offers to go without files; a second handoff makes a second
   item; at 390 pixels it fits. The end-to-end test (`f6_2_e2e_test.dart`) is rewritten
   to reach the review **from the header, with no call to the model**: that is the test
   whose absence hid today's fault.

**Verify:** `cd app && flutter test test/ui/thread test/ui/factory test/ui/shell
test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart
test/overflow_test.dart test/boundary_test.dart` passes.

## Task 8: The planner is removed

**Goal:** nothing of the planner is left but what the factory uses.

**Files:** the deletions below, and `web/bridge/sessions.go`, `fleet.go`, `http.go`,
`child.go`, `disk.go`, `disk_test.go`, `contract/plansnapshot.go`, `contract.g.dart`,
`app/lib/main.dart`, `bridge_client.dart`, `docs/studio-flutter/route-parity.md`,
`app/test/support/screens.dart`, and the tests that name any of it.

**Steps:**

1. Delete, in `web/bridge`: `planner_service.go`, `planner_store.go`,
   `planner_types.go`, `worker_acp.go`, `worker_backend.go`,
   `planner_service_test.go`, `planner_review_regression_test.go`,
   `worker_acp_test.go`, `worker_acp_integration_test.go`, `worker_backend_test.go`.
   Before deleting a test, move any assertion in it about the capture or the handoff
   that tasks 3 and 4 did not port.
2. Delete, in `app`: `planning_model.dart`, `planning_screen.dart`, their tests, the
   screen's registration, the planner's client methods and parity rows,
   `planningFor`, `_PlanningPlace`, and the export of task 5.
3. `ownedSessions` loses its planners, and `Fleet.planners` goes. `handlerError`
   (`child.go:53`) goes if nothing constructs one. `contract/plansnapshot.go` keeps only
   the six types, and the Dart module is regenerated.
4. `MARSHAL_CLAUDE_ACP_ADAPTER` is read nowhere. `TestNothingNamesThePlanner` (new, in
   `web/bridge`) fails on that name, `/api/planners`, or `PlannerService` in any Go or
   Dart file of the repository outside generated code and itself, so nothing half
   removed stays.
5. `legacyPlannerTrees` reads `<state>/planners/*.json` for `workspaceId` and `state`,
   and `Prune` keeps the trees of those that are not `ended`: they may hold edits
   nobody handed off, and the Studio can no longer reach them. Startup logs each once,
   with its path. A record it cannot read keeps everything in `work/` that no agent
   owns. Nothing removes them but the person.
6. Tests: `TestPruneKeepsAnOldPlannersTree`, `TestPruneTakesAnEndedPlannersTree`,
   `TestAnUnreadablePlannerRecordKeepsEverything`,
   `TestAnOldFactoryItemStillSeedsFromItsBlobs`,
   `TestThePlannerRoutesAreGone` (404).

**Verify:** `TMPDIR=/private/tmp go test ./web/... -count=1` and `cd app && flutter
analyze && flutter test` pass, and
`git grep -n "PlannerService\|api/planners\|CLAUDE_ACP_ADAPTER" -- '*.go' '*.dart'`
prints only `TestNothingNamesThePlanner` and `legacyPlannerTrees`' comment.

## Task 9: Documentation and the hands-on run

**Files:** `docs/external-agents/README.md`, `design.md`, `hands-on.md`,
`docs/studio-fleet-factory/claude-acp-worker-design.md`,
`claude-acp-capability-report.md`, `docs/studio-flutter/f6-factory.md`,
`docs/studio-flutter/f6-2-planning-runs.md`, `docs/ARCHITECTURE.md`.

**Steps:**

1. `README.md`: planning, and that Plan first runs on the project's agent. Where an old
   planner's files are, and that Marshal will not delete them.
2. The two 2026-11-15 documents are marked superseded by this plan, under their status
   lines. The F6 documents' decisions 8 and 9 say what replaced them. The history in
   each stays.
3. `hands-on.md` gains, each `not run`:
   1. Plan first with Marshal's own agent: the prompt arrives, it asks a question, the
      answer is given in Needs you, and the plan comes back.
   2. The same on Claude, with the project's default, and again with the agent chosen.
   3. Reload the browser mid-plan: the thread is there. Restart the daemon: it resumes.
   4. Ask for a change: the whole plan comes back, and a plan edited in the sheet is
      not replaced unless it is asked for.
   5. Hand off a plan with no files, merge something else, and approve: it seeds.
   6. Switch the thread to Act, let it edit two files, hand one off, and see its diff
      in the review. Only that one is seeded.
   7. The same after the branch moved: refused at once, then handed off without files.
   8. A project that cannot have a worktree.
   9. A local project with no registered repository: it plans, and the handoff says
      what is missing.
   10. A workspace project, on Marshal's own agent.
   11. An old planner's directory, made by hand, survives a prune.
   12. From a browser, through the proxy, and at 390 pixels.

**Verify:** every path the documents name exists, and `git diff --check` is clean.

## Final verification

From the repository root, with `CGO_ENABLED=1` and `TMPDIR=/private/tmp`:

1. `gofmt -l .` and `dart format --set-exit-if-changed app/lib app/test` print nothing
   this branch changed.
2. `go vet ./...`
3. `scripts/test.sh full`: this plan deletes shared code, so the affected set is not
   enough.
4. `cd app && flutter analyze && flutter test`
5. The dartgen currency test, `TestWebIsStdlibOnly` and
   `TestTUIStaysOnTheClientSeam`, as plan 2 runs them.
6. `git diff --stat main -- internal` prints nothing.

**Mutation checks.** For each, make the change, see the named test fail, and put it
back:

| Change | Test |
|---|---|
| `tree` skips resolving links | `TestATreeThatIsALinkOutIsRefused` |
| `tree` trusts `bridgePath` | `TestAContainersPathOutsideItsWorkIsRefused` |
| the capture reads `HEAD` | `TestACaptureUsesTheWorktreesBase` |
| a handoff with no files keeps its snapshot | `TestADocumentsHandoffSurvivesAMovedBranch` |
| the moved-branch check is removed | `TestAFilesHandoffOnAMovedBranchIsRefused` |
| the check runs before the replay | `TestAReplayedHandoffAnswersItsItem` |
| the handoff reads the body's plan | `TestAHandoffUsesTheFrozenText` |
| the spawn sends the raw prompt | `TestThePlanningPromptEndsWithTheRequest` and the dispatch test beside it |
| Plan first drops the prompt | `plan first sends what was typed` |
| the header's control opens the review unbound | the rewritten end-to-end test |
| `Prune` ignores old planners | `TestPruneKeepsAnOldPlannersTree` |

**Reviewer's notes.** Task 1's `tree` is the one place a path an agent reported is
read, and task 4 decides what the factory is given. Task 8 is large and mechanical;
what to look for is an assertion that was deleted and not moved.

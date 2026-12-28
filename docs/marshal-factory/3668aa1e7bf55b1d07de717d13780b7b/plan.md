# Remove a project 1: the daemon hides it, and can bring it back

**Goal:** `DELETE /api/projects` refuses while work is open, keeps what is needed to restore the project, and takes it off every list until it is added again.
**Spec:** `docs/remove-project/feature-spec.md` (R1 to R10)
**Factory key:** `remove-project-1`
**Needs:** none
**Base commit:** `b0cc1b2114f1583ef85fe31c6ddade0d3a23d572`
**Non-goals:** no screen; no file is deleted; no change to what an item, thread or agent answers at its own address; no change to a peer host's items.

**Assumptions, verified at the base:**

- `Workspace.RemoveProject` (`web/bridge/workspace.go`) drops the root, its agents, its settings, its identity and every grant in one save. `AddProject` gives a new id to a root without an identity. `workspaceFile` takes new optional fields without a version change.
- `removeProject` (`web/bridge/http.go`) calls `StopProject`, then `RemoveProject` under `factoryAuth.withPolicy`, then emits `ProjectRemovedDelta`.
- `serveAttach`'s handler in `web/bridge/attach.go` calls `ws.AddProject(root)` so that a terminal session lists the project. `registerNewProject` (`web/bridge/newproject.go`) is how the Studio adds a folder, and emits `ProjectAddedDelta`.
- `GET /api/factory/items` (`web/bridge/factory_http.go`) builds `items` from `api.List()` or `ListAll()` and hands them to `factorySummaryList` or answers them whole. An item carries `ProjectRoot` and `HostID`.
- `threadList` (`web/bridge/threads.go`) answers every stored thread. `threadDelete` refuses one with `ItemIDs`. `Workspace.ProjectRootByID` resolves only listed projects.
- `knownRoots` (`web/bridge/sessions.go`) joins the listed projects and the running project children.
- A pin outlives its project (`TestPinsSurviveASaveAndALoad` and the tests beside it).

Commit each task with the subject `remove-project-1: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/contract/projects.go

// RemovedProject is a project taken off this host's lists that can be added back.
type RemovedProject struct {
	Root      string    `json:"root"`
	RemovedAt time.Time `json:"removedAt"`
	// Items and Threads count what comes back with it.
	Items   int `json:"items"`
	Threads int `json:"threads"`
}

// NewProjectOptions gains:
//   Removed []RemovedProject `json:"removed"` // newest first; never null

// ProjectRemovalItem is one unfinished work item in the way.
type ProjectRemovalItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"`
}

// ProjectRemovalRepo is a repository only this project uses.
type ProjectRemovalRepo struct {
	ID  string `json:"id"`
	URL string `json:"url"`
	// HasToken says a saved token would be deleted with it.
	HasToken bool `json:"hasToken"`
}

// ProjectRemoval says what removing a project would do.
type ProjectRemoval struct {
	Root string `json:"root"`
	// OpenItems block the removal. Empty means it may go ahead.
	OpenItems     []ProjectRemovalItem `json:"openItems"`
	Agents        []string             `json:"agents"` // the names of the agents it stops
	FinishedItems int                  `json:"finishedItems"`
	Threads       int                  `json:"threads"`
	// AccessEnds says an outside app holds access that would be revoked.
	AccessEnds bool                 `json:"accessEnds"`
	Repos      []ProjectRemovalRepo `json:"repos"`
}

// RemoveProjectRequest is the body of DELETE /api/projects.
type RemoveProjectRequest struct {
	Root string `json:"root"`
	// Disconnect also removes the repositories ProjectRemoval.Repos lists,
	// and the tokens saved for them.
	Disconnect bool `json:"disconnect,omitempty"`
}
```

```go
// web/bridge/workspace.go

// removedProject is what AddProject restores. It is server-only.
type removedProject struct {
	Root      string           `json:"root"`
	ID        string           `json:"id"`
	Settings  *ProjectSettings `json:"settings,omitempty"`
	RemovedAt time.Time        `json:"removedAt"`
}

// workspaceFile gains: RemovedProjects []removedProject `json:"removedProjects,omitempty"`

// RegisterProject lists root as AddProject does, unless a person removed it.
func (w *Workspace) RegisterProject(root string) error

// RemovedProjects are the projects a person removed, newest first.
func (w *Workspace) RemovedProjects() []removedProject
```

```go
// web/bridge/project_removal.go (new)

// projectRemovalFor says what removing root would do now.
func (s *Server) projectRemovalFor(root string) (contract.ProjectRemoval, error)

// itemListed reports whether a list shows the item: it is unfinished, it
// belongs to another host, or its project is listed here.
func (s *Server) itemListed(item FactoryItem) bool

// threadListed reports whether a list shows the thread: it names no project,
// or at least one it names is listed here.
func (s *Server) threadListed(rec threadRecord) bool
```

New route: `GET /api/projects/removal?root=…` answers `ProjectRemoval`, and 404 for a root that is not listed.

## Task 1: Remember a removed project

**Goal:** the workspace can restore a project with its id and settings.
**Files:** `web/bridge/workspace.go`, `web/bridge/workspace_test.go`

**Steps:**

1. Add `removedProject`, the file field, and its load and save. A root that is both listed and removed on load is treated as listed.
2. `RemoveProject` records the root, its id and its settings before it drops them. Grants are revoked as today and are not recorded. Removing a root that is not listed records nothing.
3. `AddProject` on a removed root restores its id and settings and drops the record, in the same save.
4. Add `RegisterProject`: for a removed root it changes nothing and returns nil. Otherwise it is `AddProject`.
5. The existing tests about settings and identity after a removal still hold: `ProjectSettingsFor` and `ProjectRootByID` answer nothing while it is removed.

**Tests:**

- `TestAddingARemovedProjectBackKeepsItsIDAndSettings`, through a save and a load.
- `TestAddingARemovedProjectBackDoesNotRestoreAccess`.
- `TestRegisteringARemovedProjectLeavesItRemoved`.

**Verify:** `go test ./web/bridge -run 'Workspace|Project|Pin'`

## Task 2: Stay removed

**Goal:** using the folder in a terminal does not list the project again.
**Files:** `web/bridge/attach.go`, `web/bridge/sessions.go`, `cmd/webbridge/main.go`, and their tests

**Steps:**

1. The attach handler and the `--cwd-root` registration in `cmd/webbridge/main.go` call `RegisterProject`. An explicit `--project` and `registerNewProject` keep `AddProject`.
2. `knownRoots` leaves out a removed root, so its sessions are not listed. `rootOfSession` still finds a session of a removed root whose child is running, so an attached terminal keeps working.

**Tests:**

- `TestAttachingToARemovedProjectDoesNotListIt`: the attach works, and `GET /api/projects` does not name the root.
- `TestSessionsOfARemovedProjectAreNotListed`.

**Verify:** `go test ./web/bridge ./cmd/webbridge -run 'Attach|Session|Project'`

## Task 3: Say what it would do, and refuse while work is open

**Goal:** the preview, the refusal and the optional disconnect.
**Files:** `web/bridge/contract/projects.go`, `web/bridge/contract/fixture_test.go`, `web/bridge/project_removal.go`, `web/bridge/http.go`, `web/bridge/newproject.go`, new `web/bridge/project_removal_test.go`, and the generated `app/lib/src/client/contract.g.dart`

**Steps:**

1. Add the contract types, their fixtures, and regenerate the Dart contract with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. `projectRemovalFor` reads the factory's full list. An item counts when its `ProjectRoot` is the root and it belongs to this host. It is unfinished unless its state is `closed` or `discarded`. A repository counts when the project's items or its intake settings name it, and no other listed project's do. Threads are those whose only listed project is this one.
3. Serve `GET /api/projects/removal`.
4. `removeProject` reads `RemoveProjectRequest`, and computes the removal before it stops anything. With unfinished items it answers 409 with `{"error": "...", "code": "open_work", "removal": ProjectRemoval}` and changes nothing.
5. With `Disconnect`, after the project is removed, remove each listed repository and delete its saved token through the functions the two existing routes use, unless another repository names the same token. A failure there does not undo the removal: answer 200 and log it.
6. `GET /api/projects/new` answers `removed` with the counts, always as a list.

**Tests:**

- `TestRemovalNamesUnfinishedWorkAndRefuses`: a draft and a ready item are both named, and the project, its agents and its grants are unchanged.
- `TestRemovalCountsWhatItHides`.
- `TestRemovalDisconnectsOnlyItsOwnRepository`: a repository two listed projects use is neither offered nor removed.
- `TestRemovalKeepsATokenAnotherRepositoryUses`.
- `TestNewProjectOptionsListsRemovedProjects`.

**Verify:** `go test ./web/bridge ./web/bridge/contract/... -run 'Removal|NewProject|Fixture|DartContract'`

## Task 4: Take it off every list

**Goal:** nothing of an unlisted project is listed, and a finished thread can be deleted.
**Files:** `web/bridge/project_removal.go`, `web/bridge/factory_http.go`, `web/bridge/threads.go`, `web/bridge/project_removal_test.go`, `web/bridge/threads_test.go`

**Steps:**

1. Filter the items with `itemListed` in `GET /api/factory/items` before either view is built, for the default list, `include=closed` and `state=closed`. An unlisted finished item that a listed one needs stays, so an edge still resolves.
2. Filter `threadList` with `threadListed`. The Factory watch thread is always listed.
3. `threadDelete` refuses a thread with `ItemIDs` only while one of those items exists and is not closed or discarded.
4. After a removal and after adding back, clients read the lists again. Send the updates that `threadUpdated` and the factory list already use, beside the two project deltas.

**Tests:**

- `TestItemsOfAnUnlistedProjectAreNotListed`: all three forms of the list, for a root that was never recorded as removed as well as for one that was.
- `TestAPeersItemsAreListedWithoutTheirProjectHere`.
- `TestAnUnlistedItemStillOpensByItsID`.
- `TestThreadsOfAnUnlistedProjectAreNotListed`: one that also names a listed project stays.
- `TestAddingAProjectBackListsItsWorkAgain`.
- `TestAThreadWhoseItemsAreFinishedCanBeDeleted`, and that one with an open item cannot.

**Verify:** `go test ./web/bridge -run 'Unlisted|Listed|Thread|FactoryItems|Removal'`

## Final verification

- `gofmt -l web cmd` prints nothing; `go vet ./web/... ./cmd/...` is clean.
- `go test ./web/... ./cmd/webbridge/...`
- `docs/ARCHITECTURE.md`: where it describes how a terminal session lists a project, say that a removed one stays removed.

## Integration note

The app reads `removed`, `GET /api/projects/removal` and the refusal in plan 2. Until then the Studio looks the same, except that finished work of unlisted projects leaves its lists.

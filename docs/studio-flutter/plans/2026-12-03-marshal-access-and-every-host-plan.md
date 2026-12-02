# Marshal's factory access, and reads of every host

A plan to show and set what Marshal's own session may do in each project's
factory, and to make the Overview and Library read every host and project they
claim to. The **Findings** section is the spec.

- **Authored against**: `main` at `b7b238db`. Run it after the settings-saves
  plan; it touches no file that plan does except `main.dart`.
- **Executed as**: one commit per task, `access-every-host: task N — <title>`.
- **Verification runs on Linux.**

## How the findings were gathered

On 2026-12-03, by reading `main` and `docs/studio-flutter/route-parity.md`,
which marks the four `/api/marshal/access` routes "dropped: nothing in the
Studio sets the marshal-wide access choice".

## Findings

**Marshal's factory access**

1. **Marshal's factory authority cannot be seen or set.** *(read)* The bridge
   stores, per project, a default of what Marshal's built-in session may do in
   the factory: read, create a draft, edit a draft, answer a question, approve
   and queue, and an approval authority of `none`, `user_directed` or
   `standing`. It also stores a per-session override (`web/bridge/client.go`,
   `MarshalFactoryAccess`). The default is read only. The Studio has no route
   call and no screen. A person who wants Marshal to hand plans to the factory
   has no way to allow it.
2. **The view is not in the contract.** *(read)* `MarshalAccessView` and
   `MarshalAccessLayer` are declared in `web/bridge/http.go`, so the Dart client
   has no type for them.
3. **The Studio does not know a project's id.** *(read)* The access routes are
   keyed by the daemon's opaque project id (`Workspace.ProjectID`), never a
   path. `ProjectStatus`, which `GET /api/projects` lists, carries only the
   root.
4. **A write names the version it read.** *(read)* `PUT
   /api/marshal/access/default` takes `{projectId, access, version}` and answers
   409 when the version is stale. Every field is a pointer: unset inherits, and
   an explicit false denies.

**One host, one project**

5. **The Overview's activity and spend read the first host.** *(read)*
   `main.dart` passes `readAudit` and `readUsage` as
   `hosts.hosts.first.client…`, whatever the switcher's scope. With two hosts,
   the activity feed and the spend rail describe one of them, and the screen
   does not say which.
6. **Library's Memory shows the first project.** *(read)* `_projectFor(host)`
   answers `projects.first.root`. The tab has no way to choose another project,
   and does not name the one it shows.

## Decisions

1. **The project default is edited on the project page's Defaults tab**, under
   a heading `What Marshal may do here`. It is the project's setting, and it
   sits beside the factory defaults it governs.
2. **Overrides are shown, not edited.** A Marshal task's detail shows the
   effective access and, for each field, whether it comes from the project or
   from the session. Editing a session override waits for
   `docs/external-agents/`, which changes how sessions run inside Marshal.
3. **Each field has three values: inherit, allow and deny.** Inherit shows what
   the layer beneath gives. The approval authority is a menu of its three
   values plus inherit.
4. **`GET /api/projects` lists each project's id.** The contract's
   `ProjectStatus` gains `id`, empty for a root that has none.
5. **The Overview reads the hosts in scope**: all of them under "All hosts",
   one under a host. Activity is merged newest first, with the host named on
   each line when there are several. Spend is summed. By project, each key is
   `<host> · <project>` when there are several hosts. A host that fails is
   named in a line under the card, and the rest still show.
6. **Memory names its project and can change it.** A project menu heads the
   tab, defaulting to the project last opened on that host, else the first. A
   host with no projects keeps today's planned tab.

## Non-goals

- Editing a session's or a worker's override (decision 2).
- The project selection route (`PUT /api/marshal/access/selection`), which
  resolves an ambiguous enrolment. Marshal's place does not show that state yet.
- Making skills or plugins per project.

## Contracts

```go
// web/bridge/contract/marshal_access.go (new) — moved from web/bridge/http.go
// and client.go, with their comments, and aliased back there:
//   MarshalFactoryAccess, MarshalAccessLayer, MarshalAccessView

// MarshalAccessDefaultWrite is PUT /api/marshal/access/default's body.
type MarshalAccessDefaultWrite struct {
	ProjectID string               `json:"projectId"`
	Access    MarshalFactoryAccess `json:"access"`
	Version   string               `json:"version"`
}

// web/bridge/contract/projects.go — ProjectStatus gains
//   ID string `json:"id,omitempty"` // the daemon's opaque project id
```

```dart
// app/lib/src/client/bridge_client.dart
//   Future<MarshalAccessView> marshalAccess({required String projectId,
//       String? sessionId});
//   Future<MarshalAccessView> putMarshalAccessDefault(
//       MarshalAccessDefaultWrite write);

// app/lib/src/model/marshal_access_model.dart (new)

/// One field of Marshal's factory access as a person sets it.
enum AccessChoice { inherit, allow, deny }

class MarshalAccessModel extends ChangeNotifier {
  MarshalAccessModel({
    required this.projectId,
    required Future<MarshalAccessView> Function() read,
    required Future<MarshalAccessView> Function(MarshalAccessDefaultWrite)
    write,
  });

  final String projectId;
  MarshalAccessView? get view;
  String? get failure;
  bool get stale;                     // the last write was refused as stale
  AccessChoice choiceOf(String field); // 'read', 'createDraft', …
  String effectiveWords(String field);
  Future<void> load();
  Future<void> set(String field, AccessChoice choice);
  Future<void> setAuthority(String? authority); // null inherits
}

// app/lib/src/model/overview_model.dart (or the shell's reads)
//   typedef HostReads = Map<String, Future<T> Function()>;
//   List<AuditEvent> mergeAudit(Map<String, List<AuditEvent>> byHost);
//   UsageReport mergeUsage(Map<String, UsageReport> byHost, {required String by});
```

## Task 1: Projects carry their id

**Goal.** The project list names each project's opaque id, and the Studio keeps
it.

**Files.** `web/bridge/contract/projects.go`, the handler that writes
`ProjectStatus` (`web/bridge/http.go`), its test, `app/lib/src/client/contract.g.dart`
(regenerated), `app/lib/src/model/fleet_store.dart`, `app/test/model/fleet_store_test.dart`

**Steps.**
1. Add `ID` (Contracts). The handler fills it from `Workspace.ProjectID`.
2. Regenerate the Dart module.
3. `FleetStore` gains `String? projectId(String host, String root)`.
4. Tests: `TestProjectsListTheirID` (a registered project has an id, and it
   matches `ProjectID`), and `'the store answers a project’s id'`.

**Verify.** `go test ./web/bridge ./web/bridge/contract/... -run 'TestProjects|TestDartContract' -count=1 && cd app && flutter test test/model/fleet_store_test.dart`

## Task 2: The access view is in the contract

**Goal.** The Dart client reads and writes a project's default access.

**Files.** `web/bridge/contract/marshal_access.go` (new), `web/bridge/http.go`,
`web/bridge/client.go`, `web/bridge/contract/factory_tags_test.go`,
`app/lib/src/client/contract.g.dart` (regenerated),
`app/lib/src/client/bridge_client.dart`, `app/test/client/bridge_client_test.dart`

**Steps.**
1. Move the three types and add the write body (Contracts). Alias them in the
   bridge, as `working_draft_types.go` does. The default route decodes into
   the contract's write type.
2. Add the types to the tag test, and regenerate.
3. Add the two client calls (Contracts).
4. Tests: `'access reads by project id'`, and `'a default write names its
   version'`.

**Verify.** `go test ./web/bridge/... -run 'TestMarshalAccess|TestDartContract|TestContract' -count=1 && cd app && flutter test test/client`

## Task 3: The project page sets what Marshal may do

**Goal.** A project's Defaults tab shows each access field with its effective
value, and sets the project's default.

**Files.** `app/lib/src/model/marshal_access_model.dart` (new),
`app/lib/src/ui/project/defaults_tab.dart`, `app/lib/src/ui/project/project_page.dart`,
`app/lib/main.dart`, `app/test/model/marshal_access_model_test.dart` (new),
`app/test/ui/project/marshal_access_test.dart` (new), `app/test/support/screens.dart`

**Steps.**
1. Write `MarshalAccessModel` (Contracts). `choiceOf` reads the default layer:
   null → inherit, true → allow, false → deny. `effectiveWords` reads the
   view's `effective`, as `Allowed` or `Not allowed`, and for the authority as
   `None`, `When you direct it` or `Standing`. `set` builds the whole layer with
   one field changed and writes it with the version read. A 409 sets `stale`
   and re-reads, keeping the person's choice for them to apply again.
2. The Defaults tab gains a section `What Marshal may do here`. It has one
   segmented control per field (`Inherit`, `Allow`, `Deny`) with the effective
   value beside it, and an authority menu. Field labels: `Read the factory`,
   `Create drafts`, `Edit drafts`, `Answer questions`, `Approve and queue`,
   `Approve on its own authority`. The section's description reads `Marshal's
   own conversation acts within these. Anything left to inherit is read only.`
3. When `editable` is false, the controls are disabled with a tooltip giving
   the view's state.
4. `main.dart` builds the model from the project's id (task 1). A project with
   no id shows `This project has no id on its host yet, so Marshal's access
   cannot be set.`
5. Register screen cases: loaded, stale, not editable, and no id.
6. Tests: one per choice for a boolean field, the authority menu, a stale
   write, and a disabled view.

**Verify.** `cd app && flutter analyze && flutter test test/model/marshal_access_model_test.dart test/ui/project test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart`

## Task 4: A Marshal task shows what it may do

**Goal.** A task in Marshal's place says what access it runs with, and where
each part comes from.

**Files.** `app/lib/src/ui/marshal/marshal_place.dart`, `app/lib/src/model/marshal_model.dart`,
`app/lib/main.dart`, `app/test/ui/marshal_access_task_test.dart` (new)

**Steps.**
1. A task's detail gains a collapsed `Factory access` row. Opening it reads
   `marshalAccess(projectId:, sessionId:)` for the task's project and session.
   It lists each field's effective value and its `source` (`project` or
   `session`).
2. When any field comes from the session, the row says `This session has its
   own access. It is set from the session, not here.`
3. A read that fails shows the failure in the row and leaves the rest of the
   task unchanged.
4. Tests: `'a task lists its effective access'`, `'a session override is named
   as one'`, and `'an unreadable access leaves the task drawn'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/marshal_access_task_test.dart test/states_test.dart`

## Task 5: The Overview reads every host in scope

**Goal.** Activity and spend describe the hosts the switcher names.

**Files.** `app/lib/main.dart`, `app/lib/src/ui/shell/shell.dart`,
`app/lib/src/model/overview_model.dart`, `app/test/model/overview_model_test.dart`,
`app/test/ui/overview_hosts_test.dart` (new)

**Steps.**
1. `readAudit` and `readUsage` become per-host: the shell passes the host
   names in scope and receives a map of answers or failures.
2. Write `mergeAudit` and `mergeUsage` (Contracts). Audit is sorted by `ts`,
   newest first, and capped at 20. Each event keeps its host, and a line names
   it when there are several hosts. Usage sums `totals`, and sums `series` by
   key for `day` and `role`. For `project` it prefixes the host when there are
   several.
3. The cards name failures: `<host> did not answer: <failure>` under the card,
   one line per host.
4. Tests: the two merges (including a project with the same name on two
   hosts), `'one host failing leaves the other’s activity'`, and `'a single host
   reads only that host'`.

**Verify.** `cd app && flutter analyze && flutter test test/model/overview_model_test.dart test/ui/overview_test.dart test/ui/overview_hosts_test.dart test/states_test.dart`

## Task 6: Memory chooses its project

**Goal.** Library's Memory names the project it shows, and a person can choose
another.

**Files.** `app/lib/main.dart`, `app/lib/src/ui/library/memory_tab.dart`,
`app/lib/src/model/library_model.dart`, `app/test/ui/memory_project_test.dart` (new), `app/test/support/screens.dart`

**Steps.**
1. `_projectFor(host)` answers the project last opened on that host
   (the `project.last` preference `ProjectMemory` keeps for the sidebar), else the
   first.
2. The tab heads its list with a menu of the host's projects. Choosing one
   swaps the `MemoryModel` (`ForProject` already keeps one per project) and
   loads it.
3. Tests: `'memory opens on the last project'`, `'choosing a project reads
   its memory'`, and `'the tab names its project'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/library_test.dart test/ui/memory_project_test.dart test/states_test.dart test/tooltips_test.dart`

## Final verification

1. `go vet ./... && CGO_ENABLED=1 go build ./...`
2. `scripts/test.sh` from the repository root.
3. `cd app && flutter analyze && flutter test`
4. Revert each of these alone and watch a named test fail: task 3's
   whole-layer write; task 5's per-host prefix; task 6's last-project default.
5. On a throwaway daemon: set `Create drafts` to `Allow` for a project, then
   read `GET /api/marshal/access?projectId=…` and confirm the default layer
   carries it. Record the answer in the PR.

## Integration notes

- The real-bridge plan's table gains `marshalAccess` and
  `putMarshalAccessDefault`. Cover them in its settings area.
- `docs/external-agents/` will decide how a session inside Marshal is
  identified. Task 4 reads the coordinator task's `sessionID` as it is today,
  and is the only part that depends on it.

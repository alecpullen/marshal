# Studio session access — implementation plan

**Spec:** `docs/studio-session-access/design.md`
**Base:** branch `main` at `1d9719589`, written 2026-12-13.

## Goal

A session the daemon binds to one of its projects may read the factory and
create drafts unless the project or that session turns draft creation off; a
session refused for lacking a capability is told which one and where a person
changes it; and the Studio's Library gains a Sessions tab where a person edits
the project default and each session's override.

## Non-goals

The spec's non-goals: editing a factory worker's own override from the Studio
screen, re-enrolment of a running session, sessions filing to the backlog, a
limit on drafts, a terminal screen, hiding tools, a whole-daemon switch, and
any change to external MCP clients' grants.

## Assumptions

- The daemon-side tasks run with a C toolchain available (`CGO_ENABLED=1`).
- The Studio tasks run on Linux, where the gallery goldens are pinned.
- The spec and this plan are committed with Task 1, as the repository's
  convention asks ("commit them with the work they describe").

## Contracts

Declarations more than one task uses. A task that uses one is briefed with its
own section and this one.

### Go — contract (`web/bridge/contract/marshalaccess.go`, new in Task 3)

Wire types only; the package declares no functions and no methods
(`web/bridge/contract/doc.go`). The JSON is what `web/bridge/client.go` and
`web/bridge/http.go` send today.

```go
// MarshalFactoryAccess is a built-in principal's factory authority, in the
// shape both the store and the connection status report it. Every field is a
// pointer because "unset" and an explicit false are different answers: an
// unset field inherits the layer beneath it, while an explicit false is a
// denial that stays one until it is reset.
type MarshalFactoryAccess struct {
	Read              *bool   `json:"read,omitempty"`
	CreateDraft       *bool   `json:"createDraft,omitempty"`
	EditDraft         *bool   `json:"editDraft,omitempty"`
	AnswerQuestion    *bool   `json:"answerQuestion,omitempty"`
	ApproveAndQueue   *bool   `json:"approveAndQueue,omitempty"`
	ApprovalAuthority *string `json:"approvalAuthority,omitempty"` // none, user_directed, standing
	Operate          *bool   `json:"operate,omitempty"`
	OperateAuthority *string `json:"operateAuthority,omitempty"` // none, user_directed, standing
}

// MarshalAccessLayer is one level's stored built-in access and the opaque
// version a write to it must name. A level is the project's defaults when it
// carries no session, and one session's (or worker's) override when it does.
type MarshalAccessLayer struct {
	Access  MarshalFactoryAccess `json:"access"`
	Version string               `json:"version"`
}

// MarshalAccessView is one session's Studio connection and effective built-in
// access, as the user-side surface reads it and as every write answers. State
// is connected, ambiguous, unavailable, unsupported or unauthorized.
type MarshalAccessView struct {
	State               string               `json:"state"`
	InstanceID          string               `json:"instanceId,omitempty"`
	Generation          string               `json:"generation,omitempty"`
	ProjectID           string               `json:"projectId,omitempty"`
	SessionID           string               `json:"sessionId,omitempty"`
	WorkerID            string               `json:"workerId,omitempty"`
	Candidates          []string             `json:"candidates,omitempty"`
	SelectedProjectID   string               `json:"selectedProjectId,omitempty"`
	SelectionVersion    string               `json:"selectionVersion,omitempty"`
	Default             MarshalAccessLayer   `json:"default"`
	Override            *MarshalAccessLayer  `json:"override,omitempty"`
	OverrideVersion     string               `json:"overrideVersion,omitempty"`
	Effective           MarshalFactoryAccess `json:"effective"`
	Source              map[string]string    `json:"source,omitempty"`
	Editable            bool                 `json:"editable"`
	CredentialIssuedAt    string `json:"credentialIssuedAt,omitempty"`
	CredentialPresentedAt string `json:"credentialPresentedAt,omitempty"`
}

// PutMarshalAccessDefaultRequest is the body of PUT /api/marshal/access/default.
type PutMarshalAccessDefaultRequest struct {
	ProjectID string               `json:"projectId"`
	Access    MarshalFactoryAccess `json:"access"`
	Version   string               `json:"version"`
}

// PutMarshalAccessOverrideRequest is the body of PUT /api/marshal/access/override.
type PutMarshalAccessOverrideRequest struct {
	ProjectID string               `json:"projectId"`
	SessionID string               `json:"sessionId"`
	WorkerID  string               `json:"workerId"`
	Access    MarshalFactoryAccess `json:"access"`
	Version   string               `json:"version"`
}

// PutMarshalSelectionRequest is the body of PUT /api/marshal/access/selection.
type PutMarshalSelectionRequest struct {
	SessionID string `json:"sessionId"`
	ProjectID string `json:"projectId"`
	Version   string `json:"version"`
}
```

### Go — bridge (Task 2 and Task 3)

```go
// errMarshalCapabilityDenied marks the one denial that names its reason: a
// verified built-in session whose effective access lacks the capability it
// asked for. It wraps errFactoryDenied, so every existing check for a denial
// still holds.
var errMarshalCapabilityDenied = errors.New("marshal capability denied")

// marshalCapabilityDeniedError carries the capability the session lacks.
type marshalCapabilityDeniedError struct{ capability string }

func (e marshalCapabilityDeniedError) Error() string {
	return errMarshalCapabilityDenied.Error() + ": " + e.capability
}

func (e marshalCapabilityDeniedError) Is(target error) bool {
	return target == errMarshalCapabilityDenied
}

func (e marshalCapabilityDeniedError) Unwrap() error { return errFactoryDenied }

// marshalCapabilityWords names a capability for the denial that may name it.
// The words are the bridge's own; nothing from the call is echoed.
func marshalCapabilityWords(capability string) string

// marshalDeniedCapability is the capability a capability denial carries, or
// "" for any other error.
func marshalDeniedCapability(err error) string

// The three methods the access types carried in the bridge, as functions,
// because a method cannot be declared on a type from another package.
func cloneMarshalFactoryAccess(a MarshalFactoryAccess) MarshalFactoryAccess
func marshalAuthorityFor(a MarshalFactoryAccess, capability string) *string
func priceMarshalAccessView(v *MarshalAccessView)
```

### Dart — client (`app/lib/src/client/bridge_client.dart`, Task 5)

```dart
Future<MarshalAccessView> marshalAccess({String? projectId, String? sessionId, String? workerId});
Future<MarshalAccessView> putMarshalAccessDefault(PutMarshalAccessDefaultRequest request);
Future<MarshalAccessView> putMarshalAccessOverride(PutMarshalAccessOverrideRequest request);
Future<MarshalAccessView> putMarshalSelection(PutMarshalSelectionRequest request);
Future<List<SessionSummary>> sessions(String cwd);
```

### Dart — model (`app/lib/src/model/session_access_model.dart`, Task 5)

```dart
class MarshalAccessSave {
  const MarshalAccessSave({required this.stored, required this.conflicted});
  final MarshalAccessView stored;
  final bool conflicted;
}

class SessionAccessModel extends SectionModel<ProjectStatus> {
  SessionAccessModel(BridgeClient bridge);
  SessionAccessModel.fixture(
    List<ProjectStatus> rows, {
    MarshalAccessView? projectView,
    Map<String, MarshalAccessView> sessionViews = const {},
    List<SessionSummary> sessions = const [],
  });
  static String? factoryId(ProjectStatus project);
  Future<MarshalAccessView> projectAccess(ProjectStatus project);
  Future<MarshalAccessView> sessionAccess(String sessionId);
  Future<List<SessionSummary>> sessionsOf(ProjectStatus project);
  Future<MarshalAccessSave> saveDefault(ProjectStatus project, MarshalAccessView view, MarshalFactoryAccess access);
  Future<MarshalAccessSave> saveOverride(String sessionId, MarshalAccessView view, MarshalFactoryAccess access);
  Future<MarshalAccessSave> selectProject(String sessionId, MarshalAccessView view, String projectId);
}
```

### Dart — kit (`app/lib/src/ui/kit/choice_row.dart`, Task 4)

```dart
enum Choice { inherit, on, off }

class ChoiceRow extends StatelessWidget {
  const ChoiceRow({
    super.key,
    required this.name,
    required this.description,
    required this.value,
    required this.choice,
    this.onChanged,
  });
  final String name;
  final String description;
  final String value; // the value in force and where it comes from
  final Choice choice;
  final ValueChanged<Choice>? onChanged; // null when it cannot be changed here
}
```

### Dart — screen (`app/lib/src/ui/library/sessions_tab.dart`, Task 6)

```dart
class SessionsTab extends StatelessWidget {
  const SessionsTab({super.key, required this.model, this.tabs, this.state});
  final SessionAccessModel model;
  final LibraryTabs? tabs;
  final StateKind? state;
}
```

## Task 1: The new default

**Goal.** With nothing stored, a session's effective access allows reading and
creating drafts and nothing else, and the tests that pinned the read-only
default pin the new one.

**Files.** `web/bridge/client.go`, `web/bridge/marshal_studio_access_test.go`,
`web/bridge/marshal_factory_access_test.go`,
`web/bridge/marshal_studio_integration_test.go`,
`web/bridge/coordinator_assignments_test.go`,
`docs/studio-session-access/design.md`, this plan.

**Steps.**

1. In `web/bridge/client.go`, in `marshalFactoryAccessDefault`, change
   `CreateDraft:       boolPtr(false),` to `CreateDraft:       boolPtr(true),`
   and the function's doc comment to: "marshalFactoryAccessDefault is the
   effective access of a verified built-in session nothing has been stored for:
   it may read the project's factory and create a draft for a person to review,
   and may change nothing else."

2. In `web/bridge/marshal_studio_access_test.go`:

   - In `TestMarshalStudioAccessInheritanceAndReset`, replace the comment
     "Nothing stored: the read-only default, and the project's absent layer"
     with "Nothing stored: the default lets a session read and create drafts,
     and the project's absent layer", and replace

     ```go
     	if !boolValue(view.Effective.Read) || boolValue(view.Effective.CreateDraft) || boolValue(view.Effective.EditDraft) {
     		t.Fatalf("the effective default is not read-only: %+v", view.Effective)
     	}
     ```

     with

     ```go
     	if !boolValue(view.Effective.Read) || !boolValue(view.Effective.CreateDraft) || boolValue(view.Effective.EditDraft) {
     		t.Fatalf("the effective default is not read plus draft creation: %+v", view.Effective)
     	}
     ```

   - In the same test, replace "resetting it returns the session\n\t// to the
     read-only default, and the version still moves." with "resetting it returns
     the session\n\t// to the built-in default, and the version still moves.",
     and replace

     ```go
     	if boolValue(reset.Effective.CreateDraft) || boolValue(reset.Effective.EditDraft) {
     		t.Fatalf("the default reset kept a grant: %+v", reset.Effective)
     	}
     ```

     with

     ```go
     	if !boolValue(reset.Effective.CreateDraft) || boolValue(reset.Effective.EditDraft) {
     		t.Fatalf("the default reset did not return to the built-in default: %+v", reset.Effective)
     	}
     ```

   - In `TestMarshalStudioAccessDisabledRead`, replace "the same view still
     reports the mutations as denied by the\n\t// read-only default beneath it."
     with "...denied by the\n\t// built-in default beneath it.", and replace

     ```go
     	if boolValue(view.Effective.CreateDraft) || boolValue(view.Effective.EditDraft) {
     		t.Fatalf("a read denial granted a mutation: %+v", view.Effective)
     	}
     ```

     with

     ```go
     	if boolValue(view.Effective.EditDraft) || boolValue(view.Effective.AnswerQuestion) {
     		t.Fatalf("a read denial granted a mutation beyond the default: %+v", view.Effective)
     	}
     ```

3. In `web/bridge/marshal_factory_access_test.go`, rename
   `TestMarshalFactoryAccessDefaultRead` to `TestMarshalFactoryAccessDefaultSubmits`
   and its doc comment to "proves that a verified built-in session with nothing
   stored may read and create drafts and nothing more, and that a binding the
   server has not established gets nothing rather than the default." In its
   body:

   - after the read check, add

     ```go
     	if err := a.AuthorizeMarshalCapability(binding, "app", factoryCapabilityCreateDraft); err != nil {
     		t.Fatalf("a verified session could not create a draft: %v", err)
     	}
     ```

   - in the denied-capabilities list, remove `factoryCapabilityCreateDraft, `
     so the list starts `factoryCapabilityEditDraft,`;
   - in the opaque-denial check, change
     `denied := a.AuthorizeMarshalCapability(binding, "app", factoryCapabilityCreateDraft)`
     to use `factoryCapabilityEditDraft`.

4. In `web/bridge/marshal_studio_integration_test.go`:

   - Replace the comment above `enrollStudioSession` (lines 208–209), "nil
     leaves the\n// project default in force, which is the read-only one.",
     with "nil leaves the\n// project default in force, which lets a session read
     and create drafts."
   - Replace

     ```go
     	readOnly := enrollStudioSession(t, b, Agent{ID: "a1", SessionID: "session-1"}, nil)
     ```

     with

     ```go
     	readOnly := enrollStudioSession(t, b, Agent{ID: "a1", SessionID: "session-1"}, &MarshalFactoryAccess{
     		Read: boolPtr(true), CreateDraft: boolPtr(false),
     	})
     ```

     so the session is read-only by an explicit off. Its refusal at line 291
     still expects `factoryCodeNotFound` after this task.
   - In the worker test (around line 606), replace the comment "Holding the
     read-only default, a reviewer-role\n// worker can neither approve nor
     draft." with "Holding the built-in default, a reviewer-role\n// worker can
     create a draft and can neither edit nor approve.", and replace

     ```go
     		if capability != factoryCapabilityRead {
     			t.Fatalf("a worker's role granted %v: %v", capability, caps)
     		}
     ```

     with

     ```go
     		if capability != factoryCapabilityRead && capability != factoryCapabilityCreateDraft {
     			t.Fatalf("a worker's role granted %v beyond the default: %v", capability, caps)
     		}
     ```

   - Replace

     ```go
     	if code, _ := worker.mustFail(t, factoryToolCreateDraft, b.handoffProposal("worker-create")); code != factoryCodeNotFound {
     		t.Fatalf("a reviewer-role worker's draft = %q, want %q", code, factoryCodeNotFound)
     	}
     ```

     with

     ```go
     	// The default lets the worker draft; editing a draft is still denied.
     	edit := b.handoffProposal("worker-edit")
     	edit["itemId"], edit["expectedVersion"] = externalItem, 1
     	if code, _ := worker.mustFail(t, factoryToolUpdateDraft, edit); code != factoryCodeNotFound {
     		t.Fatalf("a reviewer-role worker's edit = %q, want %q", code, factoryCodeNotFound)
     	}
     ```

5. In `web/bridge/coordinator_assignments_test.go`, add this test after
   `TestCoordinatorUnconfirmedAssignmentStaysPending` (line 311):

   ```go
   // TestCoordinatorWorkerAssignmentWaitsByDefault proves the built-in default
   // lets a coordinator assign a worker into a project it reads: the assignment
   // is stored pending, because the default does not let that session start
   // work. The empty layer inherits the default, whatever the fixture stored.
   func TestCoordinatorWorkerAssignmentWaitsByDefault(t *testing.T) {
   	fx := newAssignmentFixture(t)
   	fx.grant(fx.projectA, MarshalFactoryAccess{})
   	task := fx.createTask("req-default", fx.projectA)

   	out := fx.dispatch(task, contract.CoordinatorAssignRequest{
   		RequestID: "dispatch-default",
   		Targets:   []contract.CoordinatorAssignTarget{{ProjectID: fx.projectA, Instruction: "Ship the parser fix"}},
   	})
   	got := out.Assignments[0]
   	if got.State != contract.CoordinatorAssignmentPending {
   		t.Fatalf("assignment = %s, want pending: %s", got.State, got.Reason)
   	}
   	if got.Worker != nil {
   		t.Fatalf("a pending assignment carries a worker: %+v", got.Worker)
   	}
   }
   ```

6. This run is seeded with its plan and spec under `docs/marshal-factory/<item id>/`, where the item id is the one directory there. Create the two docs files from them first: `mkdir -p docs/studio-session-access/plans && cp docs/marshal-factory/<item id>/spec.md docs/studio-session-access/design.md && cp docs/marshal-factory/<item id>/plan.md docs/studio-session-access/plans/2026-12-13-studio-session-access-plan.md`. Then commit: `git add web/bridge/client.go web/bridge/marshal_studio_access_test.go web/bridge/marshal_factory_access_test.go web/bridge/marshal_studio_integration_test.go web/bridge/coordinator_assignments_test.go docs/studio-session-access/design.md docs/studio-session-access/plans/2026-12-13-studio-session-access-plan.md`
   and `git commit -m "studio-session-access: task 1 — the new default"`.

**Verify.** `go test ./web/bridge/ -run 'Marshal|Coordinator' -count=1`
passes. A failure that says a test expected `not_found` for a session lacking
draft creation with nothing stored is fixed by giving that session an explicit
off, as step 4 does; a refusal for any other reason keeps `not_found`.

## Task 2: The specific refusal

**Goal.** A session refused for lacking a capability receives the failure
`denied` with a message naming the capability and where a person changes it;
every other refusal is unchanged.

**Files.** `web/bridge/mcp_factory_auth.go`, `web/bridge/mcp_factory_tools.go`,
`web/bridge/marshal_factory_access_test.go`,
`web/bridge/marshal_studio_integration_test.go`.

**Steps.**

1. In `web/bridge/mcp_factory_auth.go`, after the `errFactoryDenied`
   declaration (line 66), add the declarations from the Contracts section:
   `errMarshalCapabilityDenied`, `marshalCapabilityDeniedError` with its
   `Error`, `Is` and `Unwrap` methods, and

   ```go
   func marshalCapabilityWords(capability string) string {
   	switch capability {
   	case factoryCapabilityRead:
   		return "reading its project"
   	case factoryCapabilityCreateDraft:
   		return "creating a draft in its project"
   	case factoryCapabilityEditDraft:
   		return "editing a draft in its project"
   	case factoryCapabilityAnswerQuestion:
   		return "answering a question in its project"
   	case factoryCapabilityApproveAndQueue:
   		return "approving and queueing in its project"
   	case factoryCapabilityOperate:
   		return "operating runs in its project"
   	default:
   		return "the " + capability + " capability"
   	}
   }
   ```

2. In the same file, in `admitMarshalLocked`, replace
   `return factoryPrincipal{}, errFactoryDenied` (the line after
   `if !marshalAccessAllows(status.Access, capability) {`) with
   `return factoryPrincipal{}, marshalCapabilityDeniedError{capability: capability}`.

3. In `web/bridge/mcp_factory_tools.go`, add above `factoryFailureOf`:

   ```go
   // marshalDeniedCapability is the capability a capability denial carries, or
   // "" for any other error.
   func marshalDeniedCapability(err error) string {
   	var denied marshalCapabilityDeniedError
   	if errors.As(err, &denied) {
   		return denied.capability
   	}
   	return ""
   }
   ```

   and in `factoryFailureOf`'s switch, insert this case before
   `case errors.Is(err, errFactoryDenied), errors.Is(err, ErrFactoryNotFound):`:

   ```go
   	case errors.Is(err, errMarshalCapabilityDenied):
   		return factoryToolFailure{
   			Code: factoryCodeDenied,
   			Message: "this session's Studio access does not allow " +
   				marshalCapabilityWords(marshalDeniedCapability(err)) +
   				"; a person can change it in the Studio's Library under Sessions",
   		}
   ```

4. In `web/bridge/marshal_factory_access_test.go`, in
   `TestMarshalFactoryAccessDefaultSubmits`, replace the opaque-denial check
   (the comment "The denial is the one opaque value..." and the three lines
   under it) with:

   ```go
   	// A session lacking a capability is told which one, in the bridge's own
   	// words, and where a person changes it; the error is still a denial.
   	denied := a.AuthorizeMarshalCapability(binding, "app", factoryCapabilityEditDraft)
   	if !errors.Is(denied, errFactoryDenied) || !errors.Is(denied, errMarshalCapabilityDenied) {
   		t.Fatalf("the denial = %v, want a capability denial that is still a denial", denied)
   	}
   	if got := marshalDeniedCapability(denied); got != factoryCapabilityEditDraft {
   		t.Fatalf("the denied capability = %q, want %q", got, factoryCapabilityEditDraft)
   	}
   	failure := factoryFailureOf(denied)
   	if failure.Code != factoryCodeDenied || failure.Message !=
   		"this session's Studio access does not allow editing a draft in its project; a person can change it in the Studio's Library under Sessions" {
   		t.Fatalf("the tool failure = %+v", failure)
   	}
   ```

5. In `web/bridge/marshal_studio_integration_test.go`, change the expected
   code from `factoryCodeNotFound` to `factoryCodeDenied` in three places:
   the read-only session's draft refusal (around line 291), the reviewer-role
   worker's approval refusal (around line 627) and its edit refusal (added in
   Task 1). Leave the cross-project refusals (around lines 360–380) expecting
   `factoryCodeNotFound`: they are refused for naming another project, not for
   lacking a capability.

6. Any other test in the package that expected `not_found` for a session
   lacking a capability is changed to expect `denied` the same way. Commit with
   `git commit -am "studio-session-access: task 2 — the specific refusal"`.

**Verify.** `go test ./web/bridge/ -run 'Marshal|Factory|Coordinator' -count=1`
passes.

## Task 3: The access types move into the contract

**Goal.** The three access types and the three write bodies are contract types
with their JSON unchanged, the Studio's Dart module has them, and the bridge
compiles and passes its tests against the contract's types.

**Files.** `web/bridge/contract/marshalaccess.go` (new),
`web/bridge/contract/fixture_test.go`, `test/contract/marshalaccess.json`
(new), `web/bridge/client.go`, `web/bridge/http.go`,
`web/bridge/factory_types.go`, `web/bridge/workspace.go`,
`app/lib/src/client/contract.g.dart` (generated).

*Parallel-safe with: Task 2* (no shared file; neither consumes the other's
output). Runs after Task 1, which edits `client.go`.

**Steps.**

1. Create `web/bridge/contract/marshalaccess.go` with `package contract` and
   the six types from the Contracts section, each with its doc comment.

2. In `web/bridge/client.go`:

   - add `"marshal/web/bridge/contract"` to the import block;
   - delete the `MarshalFactoryAccess` type declaration and its `authorityFor`
     and `clone` methods, with their doc comments;
   - add `type MarshalFactoryAccess = contract.MarshalFactoryAccess`;
   - add the two functions whose bodies are the deleted methods' bodies with
     `a` as the receiver:

     ```go
     // cloneMarshalFactoryAccess returns a copy that shares no storage with a.
     func cloneMarshalFactoryAccess(a MarshalFactoryAccess) MarshalFactoryAccess

     // marshalAuthorityFor is the authority this access carries for one
     // capability: the run controls' own, or approval's for every other.
     func marshalAuthorityFor(a MarshalFactoryAccess, capability string) *string
     ```

3. In `web/bridge/http.go`:

   - delete the `MarshalAccessLayer` and `MarshalAccessView` declarations and
     the `price` method, with their doc comments;
   - add `type MarshalAccessLayer = contract.MarshalAccessLayer` and
     `type MarshalAccessView = contract.MarshalAccessView`;
   - add `func priceMarshalAccessView(v *MarshalAccessView)` whose body is the
     deleted `price` method's;
   - replace `view.price()` with `priceMarshalAccessView(&view)` in
     `putMarshalAccessDefaultRoute` and `putMarshalAccessOverrideRoute`, and
     with `priceMarshalAccessView(view)` in `fillMarshalAccessLayers`, where
     `view` is already a pointer;
   - in the three routes, replace each anonymous `var body struct{...}` with
     `var body contract.PutMarshalAccessDefaultRequest`,
     `contract.PutMarshalAccessOverrideRequest` and
     `contract.PutMarshalSelectionRequest`. The field names are the same, so
     the rest of each route is unchanged.

4. In `web/bridge/factory_types.go` line 392, replace
   `access.authorityFor(capability)` with `marshalAuthorityFor(access, capability)`.

5. In `web/bridge/workspace.go`, replace the six access `clone()` calls with
   `cloneMarshalFactoryAccess(...)`: `r.Access.clone()` at lines 557, 565 and
   825, `access.clone()` at lines 818 and 1750, and `a.clone()` at line 1506.
   Leave the `clone()` calls on clients and notifications.

6. In `web/bridge/contract/fixture_test.go`, add `"marshalaccess.json",` after
   `"library.json",` in `fixtureFiles`, and these entries in `fixtureTypes`:

   ```go
   	// marshalaccess.go — a built-in session's Studio access, its layers, and
   	// the bodies that write them (docs/studio-session-access/design.md).
   	"MarshalFactoryAccess":            reflect.TypeOf(MarshalFactoryAccess{}),
   	"MarshalAccessLayer":             reflect.TypeOf(MarshalAccessLayer{}),
   	"MarshalAccessView":              reflect.TypeOf(MarshalAccessView{}),
   	"PutMarshalAccessDefaultRequest":  reflect.TypeOf(PutMarshalAccessDefaultRequest{}),
   	"PutMarshalAccessOverrideRequest": reflect.TypeOf(PutMarshalAccessOverrideRequest{}),
   	"PutMarshalSelectionRequest":     reflect.TypeOf(PutMarshalSelectionRequest{}),
   ```

7. Create `test/contract/marshalaccess.json`:

   ```json
   {
     "MarshalFactoryAccess": {
       "read": true,
       "createDraft": true,
       "editDraft": false,
       "answerQuestion": false,
       "approveAndQueue": false,
       "approvalAuthority": "none",
       "operate": false,
       "operateAuthority": "none"
     },
     "MarshalAccessLayer": {
       "access": {"read": true, "createDraft": false},
       "version": "v1"
     },
     "MarshalAccessView": {
       "state": "connected",
       "instanceId": "/run/user/501/marshal/daemon.sock",
       "generation": "4242:1700000000000",
       "projectId": "p-1",
       "sessionId": "s-1",
       "candidates": ["p-1"],
       "selectionVersion": "sel-1",
       "default": {"access": {}, "version": "d-1"},
       "overrideVersion": "o-1",
       "effective": {
         "read": true,
         "createDraft": true,
         "editDraft": false,
         "answerQuestion": false,
         "approveAndQueue": false,
         "approvalAuthority": "none",
         "operate": false,
         "operateAuthority": "none"
       },
       "source": {"project": "default"},
       "editable": true,
       "credentialIssuedAt": "2026-12-13T07:00:00Z"
     },
     "PutMarshalAccessDefaultRequest": {
       "projectId": "p-1",
       "access": {"createDraft": false},
       "version": "d-1"
     },
     "PutMarshalAccessOverrideRequest": {
       "projectId": "p-1",
       "sessionId": "s-1",
       "workerId": "",
       "access": {"createDraft": false},
       "version": "o-1"
     },
     "PutMarshalSelectionRequest": {
       "sessionId": "s-1",
       "projectId": "p-1",
       "version": "sel-1"
     }
   }
   ```

8. Regenerate the Dart module:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
   The generated names this plan relies on: `MarshalAccessView.default_` for
   the Go field `Default` (the generator's spelling for a reserved word, as
   `contract.g.dart` already does for `default`), and `ProjectStatus.mcpProjectID`.

9. Commit with
   `git commit -am "studio-session-access: task 3 — the access types join the contract"`.

**Verify.** All pass:

```
go build ./web/... ./cmd/webbridge
go test ./web/bridge/contract/... -count=1
go test ./web/bridge/ -run 'Marshal|Factory|Coordinator' -count=1
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -count=1
```

## Task 4: The kit's three-setting row

**Goal.** The kit has `ChoiceRow`, with its gallery entry, its goldens, its
design-system entry and its test, before any screen uses it.

**Files.** `app/lib/src/ui/kit/choice_row.dart` (new),
`app/lib/src/ui/kit/kit.dart`, `app/lib/src/ui/gallery/gallery.dart`,
`docs/studio-flutter/design-system.md`, `app/test/kit/choice_row_test.dart`
(new), `app/test/goldens/gallery_light.png` and `gallery_dark.png`
(regenerated).

*Parallel-safe with: Tasks 1–3* (a different tree).

**Steps.**

1. Create `app/lib/src/ui/kit/choice_row.dart`:

   ```dart
   import 'package:flutter/widgets.dart';

   import '../tokens.dart';
   import 'btn.dart';

   /// One setting with three states: inherit, on and off (design-system.md
   /// §10). A value that can inherit is never a two-state toggle.
   enum Choice { inherit, on, off }

   /// A row for one setting that inherits, is on or is off: its name, what it
   /// does, the value in force and where that value comes from, and the three
   /// choices as plain buttons. The current choice is the one [value] names;
   /// choosing it again changes nothing.
   class ChoiceRow extends StatelessWidget {
     const ChoiceRow({
       super.key,
       required this.name,
       required this.description,
       required this.value,
       required this.choice,
       this.onChanged,
     });

     final String name;
     final String description;

     /// The value in force, in words, with its source: "On, from the project
     /// default".
     final String value;
     final Choice choice;

     /// Null when the person cannot change the setting here.
     final ValueChanged<Choice>? onChanged;

     @override
     Widget build(BuildContext context) {
       final e = Ember.of(context);
       String label(Choice c) => switch (c) {
         Choice.inherit => 'Inherit',
         Choice.on => 'On',
         Choice.off => 'Off',
       };
       return Column(
         crossAxisAlignment: CrossAxisAlignment.stretch,
         children: [
           Text(name, style: e.body),
           const SizedBox(height: Space.s4),
           Text(description, style: e.small.tint(e.muted)),
           const SizedBox(height: Space.s4),
           Text(value, style: e.small),
           const SizedBox(height: Space.s8),
           Wrap(
             spacing: Space.s8,
             runSpacing: Space.s8,
             children: [
               for (final c in Choice.values)
                 Btn(
                   label(c),
                   onTap: onChanged == null || c == choice
                       ? null
                       : () => onChanged!(c),
                 ),
             ],
           ),
         ],
       );
     }
   }
   ```

2. In `app/lib/src/ui/kit/kit.dart`, add `export 'choice_row.dart';` between
   `export 'chart.dart';` and `export 'composer.dart';`.

3. In `app/lib/src/ui/gallery/gallery.dart`, add
   `..._section('ChoiceRow', _choiceRow()),` after the Segments entry (line
   92), and this method after `_segments()` (line 395):

   ```dart
     List<Widget> _choiceRow() => const [
       ChoiceRow(
         name: 'Create a draft',
         description: 'Draft a change for a person to review',
         value: 'On, from the built-in default',
         choice: Choice.inherit,
       ),
       ChoiceRow(
         name: 'Edit a draft',
         description: 'Change a draft before it is reviewed',
         value: 'Off, set here',
         choice: Choice.off,
       ),
       ChoiceRow(
         name: 'Answer a question',
         description: 'Answer an agent’s question',
         value: 'On, set here',
         choice: Choice.on,
       ),
     ];
   ```

4. In `docs/studio-flutter/design-system.md`, add this row to the §5 table
   after the `Pill` row:

   ```
   | `ChoiceRow` | A setting that inherits, is on or is off | Its name, what it does, the value in force and where that value comes from, then Inherit / On / Off as plain buttons. The current choice is the one the value names; choosing it again changes nothing. Never a two-state toggle for a value that can inherit |
   ```

   and this subsection in §10, after the `RankedList` subsection and before
   the `Chart` one:

   ```
   ### `ChoiceRow` (added for the Library's Sessions tab)

   What it is: one row for a setting with three states — inherit, on and off —
   with its name, what it does, the value in force and where that value comes
   from, and the three choices as plain buttons.

   When to use it: a setting a layer can leave unset, so that it inherits the
   value beneath it. So far only a session's Studio access, where a project
   default and a session's own override each replace only the fields they set.

   What it must not be used for:

   - A setting with two states, which is a `RowItem` whose value is On or Off.
   - A choice among more than three, or a choice that is navigation, which is
     `Tabs`.
   ```

5. Create `app/test/kit/choice_row_test.dart`:

   ```dart
   import 'package:flutter/widgets.dart';
   import 'package:flutter_test/flutter_test.dart';
   import 'package:marshal_app/src/ui/kit/kit.dart';

   import '../support/kit.dart';

   void main() {
     testWidgets('the row names the setting, its value and its three choices', (
       tester,
     ) async {
       await pumpKit(
         tester,
         const ChoiceRow(
           name: 'Create a draft',
           description: 'Draft a change for a person to review',
           value: 'On, from the project default',
           choice: Choice.inherit,
         ),
       );
       expect(find.text('Create a draft'), findsOneWidget);
       expect(find.text('On, from the project default'), findsOneWidget);
       expect(find.text('Inherit'), findsOneWidget);
       expect(find.text('On'), findsOneWidget);
       expect(find.text('Off'), findsOneWidget);
     });

     testWidgets('a choice is handed back; the current choice is not', (
       tester,
     ) async {
       final choices = <Choice>[];
       await pumpKit(
         tester,
         ChoiceRow(
           name: 'Read',
           description: 'Read the project’s work',
           value: 'On, from the built-in default',
           choice: Choice.inherit,
           onChanged: choices.add,
         ),
       );
       await tester.tap(find.text('On'));
       await tester.pumpAndSettle();
       await tester.tap(find.text('Inherit'));
       await tester.pumpAndSettle();
       expect(choices, [Choice.on]);
     });
   }
   ```

6. Regenerate the gallery goldens on Linux:
   `cd app && flutter test --update-goldens test/gallery_test.dart`.

7. Commit with
   `git commit -am "studio-session-access: task 4 — the kit's ChoiceRow"`. Add
   the new files with `git add` first.

**Verify.** `cd app && flutter test test/kit/choice_row_test.dart test/gallery_test.dart test/design_rules_test.dart test/tooltips_test.dart`
passes.

## Task 5: The Studio client methods and model

**Goal.** The client reads and writes the access routes and lists a project's
sessions, and `SessionAccessModel` gives the Sessions tab its projects, each
one's access and sessions, and saves that report a conflict.

**Files.** `app/lib/src/client/bridge_client.dart`,
`app/lib/src/model/session_access_model.dart` (new),
`app/test/model/session_access_model_test.dart` (new).

Depends on Task 3's generated types. *Parallel-safe with: Task 4.*

**Steps.**

1. In `app/lib/src/client/bridge_client.dart`, after `putFactoryGrant`, add:

   ```dart
     /// GET /api/marshal/access: a project's default layer, or with [sessionId]
     /// (and [workerId]) one session's override and connection state.
     Future<MarshalAccessView> marshalAccess({
       String? projectId,
       String? sessionId,
       String? workerId,
     }) => _objectOf('/api/marshal/access', MarshalAccessView.fromJson, query: {
       'projectId': ?projectId,
       'sessionId': ?sessionId,
       'workerId': ?workerId,
     });

     /// PUT /api/marshal/access/default: the whole project-default layer plus
     /// the version it was edited from. A 409 carries the layer that won.
     Future<MarshalAccessView> putMarshalAccessDefault(
       PutMarshalAccessDefaultRequest request,
     ) async {
       final response = await _send(
         Request(method: 'PUT', path: '/api/marshal/access/default', body: request),
       );
       return MarshalAccessView.fromJson(_object(response));
     }

     /// PUT /api/marshal/access/override: one session's (or worker's) override
     /// plus the version it was edited from. A 409 carries the layer that won.
     Future<MarshalAccessView> putMarshalAccessOverride(
       PutMarshalAccessOverrideRequest request,
     ) async {
       final response = await _send(
         Request(
           method: 'PUT',
           path: '/api/marshal/access/override',
           body: request,
         ),
       );
       return MarshalAccessView.fromJson(_object(response));
     }

     /// PUT /api/marshal/access/selection: the project a person chose for an
     /// ambiguous session. An empty projectId clears the choice.
     Future<MarshalAccessView> putMarshalSelection(
       PutMarshalSelectionRequest request,
     ) async {
       final response = await _send(
         Request(
           method: 'PUT',
           path: '/api/marshal/access/selection',
           body: request,
         ),
       );
       return MarshalAccessView.fromJson(_object(response));
     }

     /// GET /api/sessions?cwd=<root>: one project's sessions.
     Future<List<SessionSummary>> sessions(String cwd) async => (await _objectOf(
       '/api/sessions',
       SessionList.fromJson,
       query: {'cwd': cwd},
     )).sessions;
   ```

2. Create `app/lib/src/model/session_access_model.dart`:

   ```dart
   import 'package:flutter/foundation.dart';

   import '../client/bridge_client.dart';
   import '../client/contract.g.dart';
   import '../client/transport.dart' show BridgeFailure;
   import 'section_model.dart';

   export '../client/contract.g.dart'
       show MarshalAccessView, MarshalFactoryAccess, ProjectStatus, SessionSummary;

   /// What one save left behind: the view the bridge holds now, and whether
   /// the bridge refused the write because the layer changed underneath.
   class MarshalAccessSave {
     const MarshalAccessSave({
       required this.stored,
       required this.conflicted,
     });

     final MarshalAccessView stored;
     final bool conflicted;
   }

   /// The Sessions tab's projects, each one's default access and sessions, and
   /// each session's own override (docs/studio-session-access/design.md §4).
   class SessionAccessModel extends SectionModel<ProjectStatus> {
     SessionAccessModel(BridgeClient bridge)
       : _bridge = bridge,
         _fixture = null,
         _projectView = null,
         _sessionViews = const {},
         _sessions = const [];

     /// A section with rows and no bridge, for the gallery and the screens the
     /// enforcement tests pump. [projectView] and [sessionViews] are what the
     /// access reads answer; [sessions] is what every project's list answers.
     SessionAccessModel.fixture(
       List<ProjectStatus> rows, {
       MarshalAccessView? projectView,
       Map<String, MarshalAccessView> sessionViews = const {},
       List<SessionSummary> sessions = const [],
     }) : _bridge = null,
          _fixture = rows,
          _projectView = projectView,
          _sessionViews = sessionViews,
          _sessions = sessions;

     final BridgeClient? _bridge;
     final List<ProjectStatus>? _fixture;
     final MarshalAccessView? _projectView;
     final Map<String, MarshalAccessView> _sessionViews;
     final List<SessionSummary> _sessions;

     @override
     Future<List<ProjectStatus>> fetch() async =>
         _fixture ?? await _requireBridge().projects();

     @override
     Object keyOf(ProjectStatus project) => project.root;

     @override
     bool isNew(ProjectStatus project) => false;

     @override
     Future<ProjectStatus> persist(ProjectStatus project) =>
         throw StateError('a project is registered elsewhere, not here');

     /// The factory id the access routes key a project by, or null when the
     /// bridge reports none for it.
     static String? factoryId(ProjectStatus project) {
       final id = project.mcpProjectID;
       return id == null || id.isEmpty ? null : id;
     }

     /// GET /api/marshal/access?projectId=<id>: the project's default layer.
     Future<MarshalAccessView> projectAccess(ProjectStatus project) async {
       final id = factoryId(project);
       if (id == null) throw StateError('this project has no factory id');
       final fixture = _projectView;
       if (fixture != null) return fixture;
       return _requireBridge().marshalAccess(projectId: id);
     }

     /// GET /api/marshal/access?sessionId=<id>: one session's view.
     Future<MarshalAccessView> sessionAccess(String sessionId) async {
       final fixture = _sessionViews[sessionId];
       if (fixture != null) return fixture;
       return _requireBridge().marshalAccess(sessionId: sessionId);
     }

     /// GET /api/sessions?cwd=<root>: the project's sessions.
     Future<List<SessionSummary>> sessionsOf(ProjectStatus project) async =>
         _bridge == null ? _sessions : await _bridge!.sessions(project.root);

     /// PUT /api/marshal/access/default against the version the page read. A
     /// 409 means the layer changed underneath: the stored value is read again
     /// and reported beside the edit the person keeps.
     Future<MarshalAccessSave> saveDefault(
       ProjectStatus project,
       MarshalAccessView view,
       MarshalFactoryAccess access,
     ) async {
       final id = factoryId(project);
       if (id == null) throw StateError('this project has no factory id');
       final request = PutMarshalAccessDefaultRequest(
         projectId: id,
         access: access,
         version: view.default_.version,
       );
       return _save(
         () => _requireBridge().putMarshalAccessDefault(request),
         () => projectAccess(project),
       );
     }

     /// PUT /api/marshal/access/override for one session, against the version
     /// the page read. A 409 is handled as [saveDefault] handles it.
     Future<MarshalAccessSave> saveOverride(
       String sessionId,
       MarshalAccessView view,
       MarshalFactoryAccess access,
     ) async {
       final request = PutMarshalAccessOverrideRequest(
         projectId: view.projectId ?? '',
         sessionId: sessionId,
         workerId: '',
         access: access,
         version: view.overrideVersion ?? '',
       );
       return _save(
         () => _requireBridge().putMarshalAccessOverride(request),
         () => sessionAccess(sessionId),
       );
     }

     /// PUT /api/marshal/access/selection: the project a person chose for an
     /// ambiguous session. An empty [projectId] clears the choice.
     Future<MarshalAccessSave> selectProject(
       String sessionId,
       MarshalAccessView view,
       String projectId,
     ) async {
       final request = PutMarshalSelectionRequest(
         sessionId: sessionId,
         projectId: projectId,
         version: view.selectionVersion ?? '',
       );
       return _save(
         () => _requireBridge().putMarshalSelection(request),
         () => sessionAccess(sessionId),
       );
     }

     Future<MarshalAccessSave> _save(
       Future<MarshalAccessView> Function() write,
       Future<MarshalAccessView> Function() reread,
     ) async {
       try {
         return MarshalAccessSave(stored: await write(), conflicted: false);
       } on BridgeFailure catch (failure) {
         if (failure.status != 409) rethrow;
         return MarshalAccessSave(stored: await reread(), conflicted: true);
       }
     }

     BridgeClient _requireBridge() {
       final bridge = _bridge;
       if (bridge == null) {
         throw StateError('a fixture section has no bridge');
       }
       return bridge;
     }
   }
   ```

3. Create `app/test/model/session_access_model_test.dart`. Copy the
   `_Scripted` transport class from `app/test/ui/library_test.dart` lines
   16–30 into it (it keys replies by `'<method> <path>'` and records
   `requests`). Write three tests:

   - `a project without a factory id is refused`: `projectAccess` and
     `saveDefault` throw a `StateError` for a `ProjectStatus` with no
     `mcpProjectID`.
   - `a save sends the version it was read with`: the transport answers
     `GET /api/projects` with one project whose `mcpProjectId` is `p-1`,
     `GET /api/marshal/access` with a view whose `default` version is `v1`,
     and `PUT /api/marshal/access/default` with the same view. After
     `saveDefault`, the one PUT's body is a `PutMarshalAccessDefaultRequest`
     with `projectId == 'p-1'`, `version == 'v1'` and
     `access.createDraft == false`, and `conflicted` is false.
   - `a 409 answers the layer that won`: the PUT answers
     `Response(status: 409, body: jsonEncode({'error': 'version'}))` and the
     GET a view whose `default` version is `v2`. After `saveDefault`,
     `conflicted` is true and `stored.default_.version == 'v2'`.

4. Commit with
   `git commit -am "studio-session-access: task 5 — the client methods and model"`.
   Add the new files with `git add` first.

**Verify.** `cd app && flutter test test/model/session_access_model_test.dart`
passes.

## Task 6: The Sessions tab

**Goal.** The Library has a Sessions tab that lists the daemon's projects,
edits a project's default and a session's override through `ChoiceRow`s, saves
against the version it read, shows a conflict without losing the edit, and
handles every state the spec names.

**Files.** `app/lib/src/ui/library/sessions_tab.dart` (new),
`app/lib/src/ui/library/library_place.dart`, `app/lib/main.dart`,
`app/test/support/screens.dart`, `app/test/ui/library/sessions_tab_test.dart`
(new).

Depends on Tasks 4 and 5.

**Steps.**

1. In `app/lib/src/ui/library/library_place.dart`:

   - `_labels` becomes `['Skills', 'Plugins', 'MCP', 'Memory', 'Sessions']`;
   - `LibraryPlace` gains `required this.sessions` and
     `final LibraryTab sessions;`; its doc comments read "Skills, Plugins, MCP,
     Memory and Sessions" and "Sessions is 4";
   - the switch becomes `4 => widget.sessions(tabs, widget.state),` before the
     default case, which stays `widget.memory`.

2. In `app/lib/main.dart`:

   - import `package:marshal_app/src/ui/library/sessions_tab.dart` beside the
     `mcp_tab.dart` import;
   - in `_Library`, declare `final SessionAccessModel sessions;` beside
     `clients`, initialise `sessions = SessionAccessModel(client),` after
     `clients = ...`, and add `sessions` to every
     `<SectionModel<Object>>[skills, plugins, clients]` list in the class (the
     constructor's load loop and its dispose);
   - in `library()`, pass
     `sessions: (tabs, state) => SessionsTab(model: models.sessions, tabs: tabs, state: state),`
     after the `mcp:` argument.

3. Create `app/lib/src/ui/library/sessions_tab.dart`. It imports the kit,
   `../../model/session_access_model.dart`, `../automations/confirm_action.dart`
   only if it needs a confirmation (it does not), `../sections/section_page.dart`
   and `library_place.dart` — the imports `mcp_tab.dart` uses, minus the ones
   it does not need. Build it as `McpTab` is built (`mcp_tab.dart` lines 14–56):

   - `SessionsTab` builds a `SectionPage<ProjectStatus>` with `title: 'Sessions'`,
     `subtitle: 'What this daemon's own agent sessions may do'`, `model`,
     `tabs: tabs?.items`, `tabIndex: tabs?.index ?? 0`,
     `onTab: tabs?.onChanged`, `state`, `readOnly: true`, no `createLabel` and
     no `blank` (both are optional in `SectionPage`,
     `app/lib/src/ui/sections/section_page.dart` lines 14–38),
     `emptyMessage: 'A project this daemon holds appears here, with what its sessions may do.'`,
     `detailTitle: (project) => project.root`, and a `row` that is a `RowItem`
     with `name: project.root`, a `description` that is the project's trust
     word, and `value: 'Default access'`, handing `onTap` to the row.
   - `detail` opens `_ProjectPage(model: model, project: project)`, a
     `StatefulWidget` that loads `model.projectAccess(project)` and
     `model.sessionsOf(project)` in `initState`. While loading it shows
     `StateMessage.loading(lines: 3)`; on an error it shows the error through
     `StateMessage` (the constructors are in `app/lib/src/ui/kit/state_message.dart`)
     with the text `describeFailure` gives (`model/fleet_store.dart`).
   - The project page shows a `Label('Project default')`, then `_LayerEditor`
     over `view.default_` and `view.effective`, saving with
     `model.saveDefault(project, view, access)`. When `view.state ==
     'unsupported'` it shows instead "This bridge is not a daemon, so its
     sessions have no built-in access here." and no editor. Below the editor it
     shows a `Label('Sessions')` and one `RowItem` per session, `name` the
     title when it has one and otherwise the session id, `value` the state
     word, opening `_SessionPage(model: model, sessionId: ...)`. The page
     reads each listed session's view with `model.sessionAccess` to show its
     state; until that read answers, the row's value is empty.
   - `_SessionPage` loads `model.sessionAccess(sessionId)`. A `connected`
     session shows `_LayerEditor` over its own layer, saving with
     `model.saveOverride(sessionId, view, access)`, and a
     `Btn('Back to the project')` that returns to the project's page, as
     `_grantEditor`'s "Back to the client" does (`mcp_tab.dart`); the editor's
     rows show the
     effective value and its source, which is "from the built-in default" when
     the project default leaves the field unset, "from the project default"
     when the project default sets it and the session does not, and "set here"
     when the session's own layer sets it. An `ambiguous` session shows its
     candidate projects as `Btn`s, each calling
     `model.selectProject(sessionId, view, candidate)` and reloading; an
     `unavailable` or `unauthorized` session shows its state word and no editor.
     The state words: connected "Connected", unavailable "Unavailable",
     unauthorized "Another project", ambiguous "More than one project",
     unsupported "No Studio connection".
   - `_LayerEditor` is a `StatefulWidget` taking the stored layer
     (`MarshalAccessLayer`), the effective access, a `save` callback and the
     label of its save button. Its draft starts as a copy of the stored layer's
     set fields; an unset field stays unset. It shows one `ChoiceRow` per
     capability, in this order with these names and descriptions: read "Read"
     "Read the project's work"; createDraft "Create a draft" "Draft a change
     for a person to review"; editDraft "Edit a draft" "Change a draft before it
     is reviewed"; answerQuestion "Answer a question" "Answer an agent's
     question"; approveAndQueue "Approve and queue" "Approve a change and start
     the work"; operate "Operate" "Retry, stop or discard runs". Each row's
     `value` is "On" or "Off" from the effective access, then a comma and the
     source as `_SessionPage` names it. `Inherit` clears the field, `On` and
     `Off` set it. The approval and operate authority choices appear beside
     those two rows as `Btn`s, built and named as `_grantEditor` builds its
     authority buttons and `_authorityName` names them (`mcp_tab.dart`), and
     are written only when that capability is set on. A `Btn.primary('Save')` calls `save` with the draft; while
     saving it reads "Saving" and does nothing. When the save reports
     `conflicted`, the page shows "Someone else changed this. The stored value
     is shown; save again to replace it, or discard your edit." and a plain
     `Btn('Discard the edit')` that resets the draft from the stored layer; the
     person's choices stay on the rows until then.
   - Every colour, text role, spacing and radius comes from `Ember` and
     `Space` (`app/lib/src/ui/tokens.dart`); the file imports nothing from
     Material or Cupertino.

4. In `app/test/support/screens.dart`:

   - import `sessions_tab.dart` and `session_access_model.dart`;
   - in `_library` (line 817), build `final sessions = SessionAccessModel.fixture(`
     a `ProjectStatus` literal copied from the one at line 4376 with `root:
     '/home/u/marshal'` and `mcpProjectID: '111986a217d85cb5'`,
     `projectView:` a `MarshalAccessView(state: 'connected', projectId:
     '111986a217d85cb5', default_: MarshalAccessLayer(access:
     MarshalFactoryAccess(), version: 'v1'), effective: MarshalFactoryAccess(read: true,
     createDraft: true, editDraft: false, answerQuestion: false, approveAndQueue:
     false, approvalAuthority: 'none', operate: false, operateAuthority: 'none'),
     editable: true)`, and `sessions: const [SessionSummary(sessionId:
     'sess_1', title: 'A session')]`;
   - pass `sessions: (tabs, state) => SessionsTab(model: sessions, tabs: tabs, state: state),`
     to the `LibraryPlace` at line 871;
   - add a `ScreenCase` after the memory one (line 2493):
     `name: 'library · sessions', ready: () => _library(tab: 4), states: {for
     (final kind in requiredStates) kind: () => _library(tab: 4, state: kind)}`.

5. Create `app/test/ui/library/sessions_tab_test.dart`. Copy `_Scripted` from
   `app/test/ui/library_test.dart` lines 16–30 and the `pump` helper from its
   `main`. Write five `testWidgets`:

   - `a project default is saved with the version it was read with`: the
     transport answers `GET /api/projects` with one project (`root:
     '/home/u/marshal'`, `mcpProjectId: 'p-1'`), `GET /api/marshal/access` with
     a connected view whose `default` version is `v1`, `GET /api/sessions` with
     `{"sessions":[]}` and `PUT /api/marshal/access/default` with the same
     view. Pump `SessionsTab(model: SessionAccessModel(BridgeClient(transport)))`,
     tap the project row, tap `Off` on the "Create a draft" row, tap `Save`.
     Exactly one request went to `/api/marshal/access/default`, its body is a
     `PutMarshalAccessDefaultRequest` with `projectId == 'p-1'`, `version ==
     'v1'` and `access.createDraft == false`.
   - `a session's override is saved for that session`: the same, with
     `GET /api/sessions` listing one session and `PUT
     /api/marshal/access/override` answering a view. Tap the session row, tap
     `Off` on "Create a draft", tap `Save`. The one PUT's body has `sessionId`
     of that session and `version == view.overrideVersion`.
   - `a conflicting save keeps the edit and shows the stored value`: the PUT
     answers 409 and the GET a view whose `default` version is `v2`. After
     `Save`, the page shows "Someone else changed this", the "Create a draft"
     row still shows the person's choice, and tapping `Discard the edit`
     restores the stored value.
   - `an ambiguous session offers its candidate projects`: the session view is
     `state: 'ambiguous'` with `candidates: ['p-1', 'p-2']` and
     `selectionVersion: 'sel-1'`. The page shows both candidates as buttons;
     tapping one sends one PUT to `/api/marshal/access/selection` whose body
     has `projectId == 'p-1'` and `version == 'sel-1'`.
   - `a bridge that is not a daemon offers no editors`: the project view is
     `state: 'unsupported'`. The page shows "This bridge is not a daemon" and
     no `Save` button.

6. Commit with
   `git commit -am "studio-session-access: task 6 — the Sessions tab"`. Add the
   new files with `git add` first.

**Verify.** `cd app && flutter test test/ui/library/sessions_tab_test.dart test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart test/boundary_test.dart`
passes.

## Task 7: Final verification and integration notes

**Goal.** The whole change builds, is formatted and vetted, passes the
repository's suites, and does on this machine what the spec says.

**Files.** None, unless a check below fails.

**Steps.**

1. `gofmt -l web internal` prints nothing.
2. `go vet ./web/...`
3. `CGO_ENABLED=1 go build ./cmd/marshal ./cmd/webbridge`
4. `scripts/test.sh` — the packages the diff can affect, uncached.
5. `cd app && flutter analyze && flutter test`
6. The check on this machine is left to the person, after the change is merged
   and the daemon is rebuilt; a worker does not restart the daemon. Pick a
   project whose `GET /api/marshal/access?projectId=<mcpProjectId>` answers
   `"source":{"project":"default"}`. Start a session on it and call
   `factory_projects`: `capabilities` includes `createDraft`. In the Library,
   under Sessions, turn "Create a draft" off for that project and save; the next
   `factory_projects` omits it. Set the row back to `Inherit` and save; it
   returns.

**Verify.** Every command above succeeds.

## Integration notes

- Tasks 1–3 change the daemon; Tasks 4–6 change the Studio. Task 3
  regenerates `app/lib/src/client/contract.g.dart`, which Task 5 compiles
  against, so Task 5 waits for Task 3.
- A daemon already running keeps its stored layers; nothing migrates. The
  `marshal` project on this machine keeps its stored default, which already
  allows draft creation.
- The Studio served by a daemon without this build shows no Sessions tab; the
  tab appears after `scripts/dev-daemon.sh --studio` rebuilds the Studio.

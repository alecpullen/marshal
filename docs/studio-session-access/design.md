# Studio session access — design

## Context

A Marshal session that runs on a project the local daemon holds — a terminal
session, a fleet agent's session or a factory worker — is enrolled by that
daemon and given the Studio's tools over MCP, as `mcp.marshal-studio.<tool>`.
What it may do with them is its *access*: two stored layers, the project's
default and an optional override for one session or worker, resolved over a
built-in default (`resolveMarshalFactoryAccess`, `web/bridge/client.go`). A
field a layer leaves unset inherits the layer beneath it; an explicit off stays
an off until the layer is reset.

The built-in default is read-only (`marshalFactoryAccessDefault`). So on every
project with nothing stored, a session can read the factory and cannot draft a
change for a person to review, which is the one thing a person typically wants
from an agent on a daemon that runs a Studio. The daemon already serves routes
that read and write both layers (`marshalAccessRoutes`, `web/bridge/http.go`),
but nothing calls them: the Studio has no screen for them, and the three types
involved are not part of the Studio's contract.

The observation that prompted this design is recorded here because it is not
the problem this design solves. On the machine this was written on, the
project's stored default already allowed draft creation, and a session on it
still had no Studio tools. The daemon's record showed it connected with no live
enrollment: a daemon start ends every enrollment made before it, and a session
re-enrolls only at its start or when an attached client's credential is
refused. Access was not what stopped that session. Re-enrolment is a separate
design (see Non-goals).

Decisions taken with the person this design is for: the scope is access alone;
sessions filing to the backlog are not included; the new default lives in code,
with a stored off per project or per session; and there is no limit on drafts.

## Design

### 1. The default

`marshalFactoryAccessDefault` (`web/bridge/client.go`) returns:

| Field             | Value |
| ----------------- | ----- |
| read              | on    |
| createDraft       | on    |
| editDraft         | off   |
| answerQuestion    | off   |
| approveAndQueue   | off   |
| approvalAuthority | none  |
| operate           | off   |
| operateAuthority  | none  |

Nothing else in resolution changes. `resolveMarshalFactoryAccess` still
applies the project default, then the session's or worker's override, field by
field. The default applies to every binding the daemon verifies: a plain
project session, a fleet agent's session and a factory worker. A layer stored
before this change resolves exactly as it did, because a stored field, on or
off, still replaces the default.

Two effects follow from the default and are intended:

- `factory_projects` lists `createDraft` among the capabilities of a session
  with nothing stored (`factoryToolProjectsBuiltin`,
  `web/bridge/marshal_studio_tools.go`).
- A coordinator may assign a worker into another project it reads.
  `web/bridge/coordinator_assignments.go` refuses that assignment when the
  task's access lacks draft creation, which the read-only default always did.
  Starting the work now still needs the capability to approve.

### 2. Turning it off

No mechanism is added. Each of these uses routes and a stored format that exist
today:

- Off for a project: `PUT /api/marshal/access/default` with `createDraft`
  false.
- Off for one session or worker: `PUT /api/marshal/access/override` with
  `createDraft` false.
- Back to inheriting: write the same layer with nothing set.

### 3. What a refused call returns

A session's call is admitted in one place. `admitMarshalLocked`
(`web/bridge/mcp_factory_auth.go`) resolves the binding's access and returns
`errFactoryDenied` when `marshalAccessAllows` is false for the capability.
`factoryFailureOf` (`web/bridge/mcp_factory_tools.go`) maps that error, together
with an unknown item, to the failure `not_found` with the message "not found".
A session that lacks a capability is therefore told its target does not exist.

This design gives that one case its own answer:

- `admitMarshalLocked` returns a new error, `errMarshalCapabilityDenied`, when
  the resolved access lacks the capability. The error also matches
  `errFactoryDenied`, so every existing check for a denial still holds.
- `factoryFailureOf` tests the new error before `errFactoryDenied` and answers
  with the existing code `denied` and the message "this session's Studio access
  does not allow {words}; a person can change it in the Studio's Library under
  Sessions".
- `{words}` comes from a fixed table in the bridge, and no text from the call is
  echoed:

  | Capability      | Words                                  |
  | --------------- | -------------------------------------- |
  | read            | reading its project                    |
  | createDraft     | creating a draft in its project        |
  | editDraft       | editing a draft in its project         |
  | answerQuestion  | answering a question in its project    |
  | approveAndQueue | approving and queueing in its project |
  | operate         | operating runs in its project         |
  | any other       | the {capability constant} capability  |

Every other refusal keeps its current answer. A refusal for an external MCP
client is unchanged, and nothing in the new message says whether any other
project exists: the session is already bound to the one it names.

The tool list is unchanged. Every authenticated caller is still listed every
tool.

### 4. The Studio screen

A new tab in the Library, beside MCP, named **Sessions**, with the subtitle
"What this daemon's own agent sessions may do". It is a tab of its own because
the MCP page is built around one list of registered clients
(`app/lib/src/ui/library/mcp_tab.dart`).

**What it reads.** All of it already exists:

- The daemon's projects: `GET /api/projects`, which gives each root and its
  `mcpProjectId`.
- A project's sessions: `GET /api/sessions?cwd=<root>`. The `sessionId` values
  are the ids the access routes take.
- The access view: `GET /api/marshal/access?projectId=<id>` for a project, and
  with `sessionId` for a session.

**What it shows.** Rows are the daemon's projects. A project's page holds the
project default editor and the project's sessions, each named by its title when
it has one and otherwise by its id, with its connection state. A session's page
holds its own override editor, its effective access and a button back to the
project. This mirrors how a client's page leads to one project's grant today.

**The editor.** One row per capability: read, create a draft, edit a draft,
answer a question, approve and queue, operate. Each row has three settings:
inherit, on and off. The row shows the effective value and where it comes from,
for example "On, from the built-in default" or "Off, set here". The approval and
operate authority choices appear beside those two rows, as they do for a
client. The row is a kit piece: if the kit has no row with three settings, it is
added to the kit, with its gallery entry and golden, before the screen uses it.

**Saving.** A save writes the whole layer the page read, with the version it
read. When the daemon answers a conflict, the page shows the value that won and
keeps the person's edits, so they can be saved again or discarded.

**States.** The page handles loading, no projects and an error. When the bridge
is not a daemon, the page says sessions have no built-in access here and offers
no editors. A session shows its own state. A connected session has its
override editor. A session that is unavailable, unauthorized or ambiguous shows
that state and no editor, while the project default stays editable on the
project's page. An ambiguous session also offers a choice among its candidate
projects, written through `PUT /api/marshal/access/selection`.

**The contract.** `MarshalFactoryAccess`, `MarshalAccessLayer` and
`MarshalAccessView` move into `web/bridge/contract`, in a file of their own,
with their JSON unchanged. The bridge uses the contract's types. The Dart
module is regenerated with
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

### 5. Tests

Daemon:

- the default's eight fields;
- with nothing stored, the effective access allows reading and creating drafts
  and nothing else;
- an explicit off in the project default wins; an explicit off in a session's
  override wins; a worker's off applies to that worker and not to its session;
- a reset restores inheritance;
- a default stored before this change resolves as it did;
- a session refused for a capability gets `denied` and the new message; an
  unknown item still gets `not_found`; an external client's refusal is
  unchanged;
- a coordinator's worker assignment into a readable project is admitted under
  the default and refused with an explicit off;
- the access routes stay unreachable through `/mcp`;
- existing tests that assert the read-only default, or the old `not_found`
  answer for a session lacking a capability, are updated, including the worker
  that can neither approve nor draft, which becomes one that can neither edit
  nor approve.

Studio:

- the Sessions tab in each of its states, the three-setting rows and a save
  conflict;
- the screen is registered with fixture data for each state in
  `app/test/support/screens.dart`;
- the design-rules, tooltips, states and boundary tests pass, and the contract
  currency test passes after regeneration.

On this box: a session on a project with nothing stored lists draft creation in
`factory_projects`, and loses it after the project default is turned off.

## Decisions and trade-offs

- **The default in code, not stored or configured.** One function changes. A
  stored default per project would need a migration for projects already
  registered, and a config setting would add a key and a third layer. A switch
  for the whole daemon can be added later.
- **Workers are included.** A factory worker can create drafts unless it is
  turned off. A draft does nothing until a person approves it. A project
  default turns it off for every worker of that project, and a worker's own
  override turns it off for that worker.
- **Workers are not listed in the screen.** The agent list the Studio receives
  carries neither a factory item nor a session id, so listing workers would
  need a change to that list. A worker's own override stays writable through
  the route.
- **A tab of its own.** The MCP page is one list of clients; a second list
  inside it would rebuild that page.
- **Only one refusal becomes specific.** The bridge's other refusals are the
  same answer on purpose, so that a caller cannot learn which projects exist.
- **The tool list is not filtered.** `factory_projects` already reports what a
  session may do.

## Assumptions

- A person looks for this in the Library, where MCP clients' access is already
  edited.
- The tab is named Sessions.

## Non-goals

- Editing a factory worker's own override from the Studio screen.
- A running session getting its Studio tools back without a restart.
- Sessions filing entries to the backlog.
- A limit on drafts.
- A screen in the terminal app.
- Hiding tools a session may not call.
- A switch for the whole daemon.
- Any change to external MCP clients' grants.

## Open questions

None.

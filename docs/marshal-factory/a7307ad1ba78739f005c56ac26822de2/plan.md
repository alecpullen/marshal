# Studio: clone a new project with a stored credential

**Goal.** The *Add a project* sheet's Clone way lets a person pick one of the
host's stored credentials, sends it as `credRef` to `POST /api/projects/new`,
and says what to do when git refuses to authenticate.

**Spec.** None: a small change, decided in the thread.

**Key.** `new-project-clone-credential`.

**Needs.** None.

**Base.** `853bcd524`.

## Problem (why this is needed)

A clone made from *Add a project* → *Clone* runs with no credential at all:
`NewProjectModel.create()` sends `NewProjectRequest(kind, root, url, branch)`
and the sheet has no credential picker, so the bridge runs `git clone` with
`cred == nil` and the host's own environment (`hostGitEnv`). For a private
repository on a self-hosted Forgejo whose token was stored in Settings ›
Connections, git finds no helper for that host, `GIT_TERMINAL_PROMPT=0` stops
the prompt, and the sheet shows `git clone: fatal: could not read Username for
'https://…': terminal prompts disabled`. The bridge already supports the fix:
`POST /api/projects/new` resolves `credRef` and clones through the stored
credential's askpass.

## Non-goals

- No bridge change: `POST /api/projects/new` already resolves and uses
  `credRef`.
- No creating or editing a credential inside the sheet; Settings › Connections
  stays where credentials are made.
- No registering the clone's repository for issue intake (that stays *Connect a
  repository*).
- No change to blank or existing-folder creations, nor to the mirror-clone and
  push credential paths.
- No change to the username a PAT is presented with (`Credential.username()`,
  `web/bridge/credential.go:48`).

## Assumptions (checked on 853bcd524)

- `createProject` resolves `body.CredRef` with `DefaultOwnerID`
  (`web/bridge/newproject.go:247-256`) and `runHost` runs a clone that has a
  credential through `gitEnv(g.askpassBin, *run.cred)`, which cuts off the
  ambient git config; without one it keeps `hostGitEnv()`. `putCredential`
  stores `OwnerID: DefaultOwnerID` (`web/bridge/repos_http.go:111`), so a
  credential made in Settings resolves here.
- `GET /api/credentials` answers a JSON array of credentials without their
  values, each with `id`, `kind` and `set`
  (`app/lib/src/client/contract.g.dart:3222`); `BridgeClient.credentials()` is
  `app/lib/src/client/bridge_client.dart:1363`.
- `NewProjectModel` (`app/lib/src/model/new_project_model.dart`) holds the
  sheet's state for one host: `load()` at `:168` reads
  `GET /api/projects/new`, `selectHost` at `:202` clears `_projectsDir` and
  reloads, `create()` at `:262` builds `NewProjectRequest`. The contract type
  has `credRef` (`app/lib/src/client/contract.g.dart:27882`, serialised only
  when non-null).
- `ui/` never imports `client/` (`app/test/boundary_test.dart`); the model
  re-exports the contract types the sheet reads, as it already does for
  `CreationState` and `ProjectCreation` (`new_project_model.dart:11`).
- The sheet's host picker is the pattern for a choice: `Menu` + `MenuChoice` +
  `Btn(..., icon: Glyphs.chevron_down, onTap: ...)`
  (`app/lib/src/ui/shell/new_project_sheet.dart:100-122`). The credential
  wording `'${choice.kind}${choice.isSet ? '' : ' · its secret is missing'}'`
  is already used in `app/lib/src/ui/settings/connection_forms.dart:352`.
- `app/test/model/new_project_model_test.dart` drives a `FakeBridge` with
  `bridge.reply(method, uri, _json(...))`; an unanswered route answers `404`
  (`app/test/support/fake_bridge.dart:211`). `app/test/ui/shell/new_project_test.dart`
  drives the sheet through `ModelFixture` and `fakeServices(newProjectFor: ...)`.
  Only these two files construct `NewProjectModel`.

## Contracts — `app/lib/src/model/new_project_model.dart`

```dart
export '../client/contract.g.dart'
    show CreationState, ProjectCreation, Credential;

/// Every credential stored on the selected host, in the order the bridge
/// listed them. Empty before they are read, and when the host has none.
List<Credential> get credentials;

/// The credential a clone is asked to use, by id. Null means the host's own
/// git setup, which is the default.
String? get credential;

/// Why the host's credentials could not be read, or null when they were. The
/// projects folder still loads: a sheet with no credential list clones with
/// the host's own git, as it did before.
String? get credentialsFailure;

/// Points a clone at the credential [id] names, or at the host's own git
/// setup when [id] is null. An id the host's credentials do not name clears
/// the selection instead of sending a ref the bridge would refuse.
void selectCredential(String? id);

/// What to do about a clone git refused to authenticate, or null when the
/// failure is anything else. [credential] is the id the clone was given, or
/// null when it ran with the host's own git setup.
static String? authHint(String? failure, String? credential);
```

## Task 1: the model reads, remembers and sends the credential

**Goal.** `NewProjectModel` knows the selected host's credentials, holds one
selection for a clone, sends it as `credRef`, and can turn an auth refusal
into a sentence.

**Files.** `app/lib/src/model/new_project_model.dart`,
`app/test/model/new_project_model_test.dart`.

**Steps.**

1. Add `Credential` to the existing `export '../client/contract.g.dart' show …`
   line at the top of the file.
2. Add the fields `List<Credential> _credentials = const []`, `String? _credential`,
   `String? _credentialsFailure`, and the getters declared in Contracts.
3. In `load()`, after the `GET /api/projects/new` read has succeeded and the
   `asked == _host` check has passed, read `client.credentials()` for the same
   host in its own `try`/`catch`: on success set `_credentials` to the answer's
   list in order and `_credentialsFailure = null`; on failure leave
   `_credentials` empty and set `_credentialsFailure = describeFailure(error)`.
   A failure there must not set `_loadFailure` and must not clear
   `_projectsDir` — the projects folder is a separate read. Repeat the
   `asked == _host` check before assigning.
4. In `selectHost`, clear `_credentials`, `_credential` and
   `_credentialsFailure` beside the `_projectsDir` and `_failure` resets.
5. Add `selectCredential(String? id)`: keep `id` only when it equals the `id`
   of one of `_credentials`, else null; set `_failure = null`; `_notify()`.
6. In `create()`, add `credRef: _way == NewProjectWay.clone ? _credential : null`
   to the `NewProjectRequest`.
7. Add `static String? authHint(String? failure, String? credential)`. Return
   null when `failure` is null or contains none of `could not read Username`,
   `could not read Password`, `Authentication failed`,
   `Permission denied (publickey)`. Otherwise return, when `credential` is
   null:

   ```
   git had no credential for this repository: pick one under Credential, or add it in Settings › Connections.
   ```

   and when it is not null (the text is a contract the sheet test asserts):

   ```
   git refused the credential “[id]”: check it in Settings › Connections.
   ```

**Tests** (`app/test/model/new_project_model_test.dart`; add
`GET /api/credentials` → `_json([])` to the `setUp` fake so no existing test
starts reading a 404):

- `the host's credentials are read with its projects folder` — reply
  `GET /api/credentials` with a `vault` credential (`set: true`) and an `ssh`
  one (`set: false`); after `load()`, `model.credentials` has both in that
  order, `model.credential` is null and `model.credentialsFailure` is null.
- `a chosen credential is sent as the clone's credRef` — clone way, URL and
  name set, `selectCredential('forgejo')`, `create()`; `posted()['credRef']`
  is `'forgejo'`.
- `a clone with no credential sends no credRef` — the same flow with no
  selection; `posted().containsKey('credRef')` is false, so the host's own git
  stays the default.
- `selecting a credential the host does not have clears the selection` —
  `selectCredential('nope')` leaves `model.credential` null.
- `switching host forgets the credential and reads the new host's` — two fake
  bridges, `forgejo` selected on `local`, `selectHost('remote')`; `credential`
  is null and `credentials` is the remote host's list.
- `credentials that cannot be read leave the clone on the host's own git` —
  `GET /api/credentials` answered `502`; after `load()`,
  `projectsDir` is still `/home/u/projects`, `credentialsFailure` is non-null,
  `credentials` is empty and `problem` is null.
- `an auth refusal says what to do` — `authHint("git clone: fatal: could not
  read Username for 'https://git.example': terminal prompts disabled", null)`
  contains `git had no credential for this repository`;
  `authHint("git clone: fatal: Authentication failed for
  'https://git.example/acme/tool.git/'", 'forgejo')` contains `git refused the
  credential` and `forgejo`; `authHint('git clone: fatal: repository not
  found', null)` is null.

**Verify.**

```sh
cd app && dart format lib/src/model/new_project_model.dart test/model/new_project_model_test.dart \
  && flutter test test/model/new_project_model_test.dart
```

## Task 2: the sheet offers the credential and explains a refusal

**Goal.** The Clone form of *Add a project* shows a Credential choice fed from
the host, sends the chosen one, and tells a person what to do when git refused
to authenticate.

**Files.** `app/lib/src/ui/shell/new_project_sheet.dart`,
`app/test/ui/shell/new_project_test.dart`.

**Steps.**

1. Inside the Clone block (`if (way == NewProjectWay.clone) ...[`), after the
   Repository URL field, add a Credential choice built like the host picker: a
   `Text('Credential', style: e.small.tint(e.muted))`, then
   `Align(alignment: Alignment.centerLeft, child: Menu(choices: […], anchor: (context, toggle) => Btn(model.credential ?? "Host's own git", icon: Glyphs.chevron_down, onTap: working ? null : toggle)))`.
   The choices, in order: `MenuChoice("Host's own git", 'Clone with ${model.host}’s own SSH keys and credential helpers', onSelect: () => model.selectCredential(null))`,
   then for each `choice in model.credentials` a
   `MenuChoice(choice.id, '${choice.kind}${choice.set ? '' : ' · its secret is missing'}', onSelect: () => model.selectCredential(choice.id))`.
2. Below that choice, when `model.credentialsFailure` is non-null, show
   `Text('${model.host} did not list its credentials: ${model.credentialsFailure}. The clone uses its own git setup.', style: e.small.tint(e.muted))`.
3. Give `_explain` the chosen credential (`_explain(way, model.host, model.credential)`).
   Its clone arm reads, with a credential,
   `'$host clones with the credential $id: its own git config and SSH keys are not used.'`
   and without one keeps today's sentence unchanged.
4. Under the existing `failure` text, when
   `NewProjectModel.authHint(failure, model.credential)` is non-null, show it
   as a `Text` in `e.small.tint(e.muted)`.

**Tests** (`app/test/ui/shell/new_project_test.dart`; add
`GET /api/credentials` → `json([])` to every existing bridge fixture there that
the sheet reaches, so no existing test starts showing a credentials-failure
line):

- `the Clone form offers the host's credentials and sends the chosen one` —
  reply `GET /api/credentials` with one `vault` credential `forgejo`, `set:
  true`; open the sheet from the sidebar plus, choose Clone, type a URL, open
  the Credential menu, pick `forgejo`, press Clone; the POST body to
  `/api/projects/new` has `credRef` `'forgejo'`.
- `a clone that git could not authenticate says to pick a credential` — reply
  `POST /api/projects/new` with the cloning creation and
  `GET /api/projects/new/np-1` with `state: 'failed'` and
  `error: "git clone: fatal: could not read Username for
  'https://git.example': terminal prompts disabled"`; the sheet shows a line
  containing `git had no credential for this repository`.

**Verify.**

```sh
cd app && dart format lib/src/ui/shell/new_project_sheet.dart test/ui/shell/new_project_test.dart \
  && flutter test test/ui/shell/new_project_test.dart test/boundary_test.dart test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart
```

## Final verification

```sh
cd app && dart format --output=none --set-exit-if-changed lib test
cd app && flutter analyze
cd app && flutter test
```

`share/marshal/studio` is a build artifact (untracked): the Studio bundle is
rebuilt by the release build (`cd app && flutter build web --wasm
--web-content-hash --base-href / --no-web-resources-cdn --output
../share/marshal/studio`), so nothing under `share/` is edited or committed
here.

## Integration notes

- No Go file changes, so `go build`, `go vet` and the Go suites are untouched.
- After this merges, a private clone from *Add a project* uses whatever
  credential is stored for that host in Settings › Connections — a pasted
  token resolves through `vault:git/<id>`, an environment variable through the
  daemon user's environment, an SSH key through `GIT_SSH_COMMAND`. With the
  choice left on *Host's own git*, the clone behaves exactly as it does today.
- A credential whose secret is missing is offered but marked *its secret is
  missing*; the bridge then refuses the clone at resolve time and the sheet
  shows the bridge's words.

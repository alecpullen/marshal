# The factory takes work from the Studio

A plan to make a factory work item startable, runnable and recoverable from the
Studio, so the plans after it can be handed to the factory. The **Findings**
section is the spec.

- **Authored against**: `feat/studio-bots-settings` at `7f8cc423` (PR 216, which
  is `origin/main` at `58ca1a9a` plus that PR). Run it on `main` once 216 is
  merged.
- **Executed as**: one commit per task, `factory-ready: task N — <title>`, by
  any means except the factory, which this plan repairs.
- **Verification runs on Linux.** The first real run, at the end, needs a person.

## How the findings were gathered

On 2026-12-01, on a throwaway `webbridge` and `marshal` built from `7f8cc423`,
with their own home and state, a local bare repository, a stub GitHub API and a
stub model. The requests were the JSON the Studio's models build, posted with
`curl`, removing one blocker at a time. What was run and what was read are
marked.

Nothing past `publish` was observed: the stub's pull request does not carry the
identity `create_pr` confirms. Implementing and reviewing are covered by
`TestFactoryEndToEnd` with the production GitHub adapter, not by this probe.

## Findings

**Starting work**

1. **The host is refused.** *(run)* A browser Studio sends the page's hostname
   as `hostId`; the bridge accepts only `local`
   (`web/bridge/factory_store.go:416`). A host reached over SSH has the same
   fault: every bridge calls itself `local`, whatever the Studio calls it.
2. **There is no target branch field.** *(run)* `preflight` requires one
   (`web/bridge/factory_http.go`, "project root and target branch required").
   The sheet sends the project's factory default or nothing, and drops even that
   when a workspace is chosen (`handoff_model.dart`, `_targetBranch`).
3. **A model is sent where a profile is required.** *(run)* `_routing` sends
   `{"model": …}`. The bridge wants `{"profile": …}`.
4. **"Inherit" cannot inherit.** *(run)* With no model, the Studio sends
   `"implementerRouting": null`. Go's `json.RawMessage` keeps the four bytes
   `null`, so `len(...) == 0` is false in `factoryMergeDefaults` and
   `factoryApplyProjectAgentDefaults`, and the project's profile is never used.
   A project that names one is refused just as one that names none.
5. **The default profile is refused twice.** *(run)* `single` is synthesized in
   memory (`internal/app/config/routing.go`) and is in neither `config/get`'s
   `profiles` nor `AgentProfiles`. The bridge answers "unknown … profile", and
   `ValidateSessionRouting` (`internal/app/config/types.go:69`) would refuse the
   same name at spawn. `RoutingConfig` would also fail to synthesize it, because
   a session profile clears `ActivePreset`.
6. **A profile that binds only the implementer is refused** *(read)* for the
   reviewer. The agent falls back to the implementer's binding
   (`AgentProfile.EffectiveBinding`); `factoryValidateRoutes` does not.
7. **The repository is free text.** *(read)* `HandoffModel.repositories` is
   never given a value (`main.dart`, `handoffFor`), and the sheet does not know
   which repositories the factory can use.
8. **A draft that can never be approved can be created.** *(run)* With no
   expected checks and no acknowledgement, create answers 201 and approve 422.
9. **Planner authority does nothing.** *(read)* No wire field carries it, and
   the sheet promises it ("The planner decides … alone").
10. **The project's poll and wait settings are overridden** *(read)* by a
    hard-coded 30 and 900 seconds.
11. **"In a workspace" names a workspace that may not exist.** *(read)* With no
    project workspace it sends the literal name `workspace`. And when the
    project's factory defaults name one, "On this host" is always refused
    (`factoryResolveDefaults`).

**The credential**

12. **A pasted token cannot be stored.** *(run)* `marshal daemon install` writes
    no `--secrets`, so the backend is `env`, which is read-only: 409. The form
    offers it as "the easiest".
13. **An environment variable cannot reach the daemon.** *(read)* `daemonEnv`
    carries six fixed names. Together with 12, an installed daemon has no
    supported way to hold a forge token.

**Running**

14. **The factory cannot seed this repository.** *(run)* Starting a session
    appends `.marshal/` to a repository's tracked `.gitignore` unless a line
    there matches exactly. This repository ignores `.marshal/*`, so a session in
    a clone of it leaves ` M .gitignore`, and `Seed` refuses the checkout: "seed
    checkout is dirty or not at approved base".
15. **A refused seed blocks every later item.** *(run)* `Seed` refuses before it
    changes anything, but the effect is recorded `uncertain`. `recover`, `stop`
    and an attestation all left it there, and the next item stayed `queued`.

**Recovering**

16. **A failed item cannot be recovered from the Studio.** *(run)* The Studio
    sends `recover`, which answers 200 and ignores the model and rounds it
    carries: it only reconciles an uncertain effect. The command that clears a
    failed decision and grants rounds is `retry`, which the Studio never sends.
    `FactoryStore._command` also sends null routes, which `retry` refuses.
17. **Every decision is offered an answer.** *(read)* The bridge accepts `answer`
    only for `question`; the nine other kinds get a conflict. The recovery form is
    drawn only when there is no decision, and `factoryDecision` always sets one.
18. **Nothing in the Studio can attest** that a worker has stopped. *(read)*

## Decisions

1. **Every bridge is `local` to itself.** The Studio always sends `local`. Which
   daemon the work goes to is the client it posts through.
2. **The sheet sends the profile it shows.** An inherited route that the project
   stores is sent as stored; every other is `{"profile": name}`. The bridge also
   reads a JSON `null` route as unset, so an older Studio inherits correctly.
3. **An implicit default profile is valid by name**, in the agent and the
   bridge, and means what the agent already synthesizes. A default that is
   stored is used as stored, as today.
4. **An installed daemon stores secrets locally**, encrypted, with a key made at
   install beside the state directory and outside it. The `env/` references a
   user already has keep resolving.
5. **Marshal edits a tracked `.gitignore` only when git says it must**, and never
   in a checkout the bridge prepared.
6. **A seed that changed nothing is refused, not uncertain**, so it is retryable.
7. **`retry` is for a failure, `recover` for an unknown outcome.** The item's
   decision kind says which, and the screen offers only that one.
8. **Planner authority leaves the sheet.** A control with no effect is worse than
   none.

## Non-goals

- Working drafts (`DraftsModel` still has no caller). It is the first plan to
  give the repaired factory.
- The planner's conversation, which `docs/external-agents/` replaces. The sheet
  changes here apply to a capture-bound review unchanged.
- Answering a `delivery_decision` from the Studio.
- Resuming on its own after a forge outage. `retry` is enough to continue.
- A GitHub App, and forges other than GitHub.

## Contracts

```go
// internal/app/config/routing.go
//
// implicitDefaultProfile returns the profile RoutingConfig synthesizes for
// Profile.Default, and whether there is one: the default is not stored in
// AgentProfiles, and a preset for it can be determined.
func (c Config) implicitDefaultProfile() (*routing.AgentProfile, bool)

// web/bridge/factory_routing.go
//
// factoryUnsetRoute returns nil for a route that is absent or JSON null, and
// the route unchanged otherwise.
func factoryUnsetRoute(route json.RawMessage) json.RawMessage

// internal/daemon/daemon.go — Paths gains
//   SecretsKey string // <dir>/secrets.key
// UnitSpec gains
//   SecretsKey string // written as --secrets local --secrets-key-file <path>
```

```dart
// app/lib/src/model/handoff_choices.dart (new)

/// Whether a repository's credential can do what the factory needs.
enum RepositoryCredential { ready, none, missing, pushOnly }

/// One registered repository, as a handoff may choose it.
class HandoffRepository {
  const HandoffRepository({
    required this.id,
    required this.url,
    required this.branch,
    required this.forge,
    required this.credential,
  });

  final String id;
  final String url;

  /// The branch it was registered with, or empty.
  final String branch;
  final String forge;
  final RepositoryCredential credential;

  /// Why the factory cannot use it, in the sheet's words, or null.
  String? get problem;
}

/// What a host offers a handoff: its repositories and its model profiles.
class HandoffChoices {
  const HandoffChoices({
    this.repositories = const [],
    this.profiles = const [],
    this.defaultProfile = '',
    this.failure,
  });

  factory HandoffChoices.of({
    required List<Repo> repos,
    required List<Credential> credentials,
    required ModelsConfig models,
  });

  final List<HandoffRepository> repositories;

  /// The profiles a route may name, the default first.
  final List<String> profiles;
  final String defaultProfile;

  /// Why the host's choices could not be read, or null.
  final String? failure;
}

// app/lib/src/model/handoff_model.dart
//   HandoffField: `implementer` and `reviewer` are renamed 'Implementer profile'
//   and 'Reviewer profile'; `branch` ('Target branch') is added after
//   `repository`; `authority` is removed.
//   ProjectDefaults: `hostID`, `plannerAuthority`, `implementerModel`,
//   `reviewerModel` and `native` are removed; these are added:
//     final Object? implementerRouting;   // as the project stores it
//     final Object? reviewerRouting;
//     final String agentProfile;          // the project's own routing profile
//     final String factoryWorkspace;      // from factoryDefaults
//     final String agentWorkspace;        // from the project's settings
//     final int ciPollSeconds;            // 0 when the project states none
//     final int ciWaitSeconds;
//   HandoffModel: `hostID` and `repositories` are removed;
//     final HandoffChoices choices;       // required
//     List<String> get environmentOptions;

// app/lib/src/model/factory_store.dart — `recover` is replaced by
//   Future<FactoryItem> retry(String host, String id,
//       {required String reason, required int rounds, String? profile});
//   Future<FactoryItem> reconcile(String host, String id, {String? stoppedWorker});

// app/lib/src/model/work_item_model.dart — WorkItemView gains
//   final String decisionKind;      // '' when there is no decision
//   final String workerID;          // the last worker's agent id, or ''
```

## Task 1: A session leaves a covered `.gitignore` alone

**Goal.** Starting a session in a repository that already ignores Marshal's
config writes nothing to its `.gitignore`.

**Files.** `internal/app/config/gitignore.go`, `internal/app/config/gitignore_test.go`

**Steps.**
1. In `EnsureMarshalIgnored`, after the two early returns, run
   `git check-ignore -q --no-index .marshal/config.toml` in `workingDir`. Exit 0
   returns nil. Any other result, git missing included, falls through to the line
   scan that is there now. The probe is `config.toml` because the nested
   `.marshal/.gitignore` deliberately does not cover it, so a session's own
   nested file never answers for the repository.
2. Run it with a two-second timeout and a nil stdin.
3. Tests: `TestEnsureMarshalIgnoredHonoursAPatternGitAlreadyMatches` (a
   `.gitignore` of `.marshal/*` and `!.marshal/skills/` is byte-identical after),
   `TestEnsureMarshalIgnoredHonoursInfoExclude` (`.marshal/` in
   `.git/info/exclude`: no `.gitignore` is created), and
   `TestEnsureMarshalIgnoredIgnoresTheNestedFile` (only a `.marshal/.gitignore`
   without `config.toml`: the root entry is still written). Use a real
   `git init`.

**Verify.** `go test ./internal/app/config -run 'TestEnsureMarshal' -count=1`

## Task 2: A session may name the implicit default profile

**Goal.** A session whose routing names the default profile starts, on the
preset the agent would have used.

**Files.** `internal/app/config/routing.go`, `internal/app/config/types.go`,
`internal/app/config/session_routing_test.go` (new; the existing tests of
`ValidateSessionRouting` are in `budgets_test.go` and stay there)

**Steps.**
1. Add `implicitDefaultProfile` (Contracts). It returns false when
   `AgentProfiles` holds `Profile.Default`; otherwise it returns
   `synthesizeSingleModelProfile`'s answer.
2. `ValidateSessionRouting` accepts a profile that is in `AgentProfiles`, or that
   equals `Profile.Default` when `implicitDefaultProfile` has one.
3. In `RoutingConfig`, the block that applies `SessionRouting.Profile` keeps
   `ActivePreset` when the session profile equals `Profile.Default` and that
   profile is not stored. Every other session profile still clears it.
4. Tests: `TestSessionRoutingAcceptsTheImplicitDefault` (valid, and the resolved
   implementer preset is the active preset), `TestSessionRoutingUsesASolePreset`
   (no active preset, one preset), `TestSessionRoutingRefusesADefaultWithNoPreset`
   (two presets, no active one), and `TestSessionRoutingKeepsAStoredDefault` (a
   stored default named by the session uses its stored binding, not the active
   preset).

**Verify.** `go test ./internal/app/config ./internal/acp -run 'Routing' -count=1`

## Task 3: A prepared checkout seeds, and a refused seed is retryable

**Goal.** The bridge's checkouts stay clean when a session starts, and a seed
that changed nothing ends as a definite failure.

**Files.** `web/bridge/worktree.go`, `web/bridge/worktree_test.go`,
`web/bridge/factory_git.go`, `web/bridge/factory_git_test.go`,
`web/bridge/factory_effects.go`

**Steps.**
1. At the end of `cloneTree`, after the checkout, run
   `git check-ignore -q --no-index .marshal/config.toml` in the tree. When it
   fails, append `.marshal/` to `.git/info/exclude`. When it succeeds, write
   nothing: an exclude of the directory would stop `!.marshal/skills/` from
   re-including a repository's own skills. A failed append cleans up and returns
   an error, as a failed checkout does.
2. In `Seed`, wrap every error returned before `git switch -c` in
   `ErrFactoryRefused` (`fmt.Errorf("%w: …", ErrFactoryRefused)`). That includes
   the dirty-checkout error, the snapshot and preflight errors, and "branch
   already exists". Errors from the switch onwards are unchanged.
3. The dirty-checkout message names up to three of the paths `git status` listed
   and, when the head differs, both commits.
4. In `factoryEffects`' `seed` case, return the error as it is, prefixed
   `seed: `, when it is `ErrFactoryRefused`. Otherwise keep `ErrFactoryUncertain`.
5. Tests: `TestPrepareTreeExcludesMarshalWhenTheRepoDoesNot`,
   `TestPrepareTreeLeavesExcludeAloneWhenTheRepoIgnoresMarshal` (a tree whose
   `.gitignore` is `.marshal/*` and `!.marshal/skills/`: a new file under
   `.marshal/skills/` is still listed by `git status`),
   `TestFactorySeedRefusesADirtyCheckout` (the error is `ErrFactoryRefused` and
   names the path), and `TestFactoryRefusedSeedIsRetryable` (through the
   controller: the effect ends `completed` with an error, the decision is
   `worker_failed`, and a second item is dispatched once the first is stopped).

**Verify.** `go test ./web/bridge -run 'TestPrepareTree|TestFactorySeed|TestFactoryRefusedSeed|TestFactoryRecovery|TestFactoryEndToEnd' -count=1`

## Task 4: Routes inherit, and the default profile is one

**Goal.** A null route inherits, the implicit default validates, and a profile
that binds only the implementer serves the reviewer.

**Files.** `web/bridge/factory_routing.go`, `web/bridge/factory_defaults.go`,
`web/bridge/factory_routing_test.go`, `web/bridge/factory_defaults_test.go`

**Steps.**
1. Add `factoryUnsetRoute` (Contracts) and apply it to both routes as the first
   statement of `factoryResolveDefaults`. `req` is a copy, so the request the
   journal hashes for a replay is untouched. `factoryRouteSelectionOf` still
   refuses a null: a retry that says nothing must omit the field.
2. In `factoryValidateRoutes`, decode `activePreset` as well. A profile absent
   from `profiles` that equals `defaultProfile` resolves to `activePreset`, or
   to the only preset when there is exactly one and no active preset. Any other
   absent profile is still "unknown".
3. A role the profile does not bind uses the profile's `implementer` binding,
   before the "model preset unavailable" refusal. A selection override still
   wins over both.
4. Tests: `TestFactoryResolveDefaultsReadsANullRouteAsUnset` (a project profile
   is applied, and the request's own bytes are unchanged),
   `TestFactoryValidateRoutesAcceptsTheImplicitDefault`,
   `TestFactoryValidateRoutesRefusesAnImplicitDefaultWithNoPreset`,
   `TestFactoryValidateRoutesFallsBackToTheImplementer`. The existing
   `TestFactoryRouteSelectionRejectsANullRoute` passes unchanged.

**Verify.** `go test ./web/bridge -run 'TestFactoryValidateRoutes|TestFactoryRoute|TestFactoryResolve|TestFactoryDefaults|TestFactoryAgentRouting|TestProjectWithoutDefaults' -count=1`

## Task 5: An installed daemon can hold a token

**Goal.** `marshal daemon install` gives the daemon a writable secrets store, and
reinstalling keeps its key.

**Files.** `internal/daemon/daemon.go`, `internal/daemon/webargs_test.go`,
`internal/daemon/units_test.go`, `cmd/marshal/daemon.go`,
`cmd/marshal/daemon_test.go`, `web/bridge/secrets_local.go`,
`web/bridge/secrets_test.go`, `docs/dev-loop.md`

**Steps.**
1. `Paths` and `UnitSpec` gain `SecretsKey` (Contracts). `PathsFor` sets
   `filepath.Join(dir, "secrets.key")`, which is beside the state directory and
   not inside it, as `NewLocalProvider` requires. `Args` writes
   `--secrets local --secrets-key-file <path>` after `--projects-dir` when the
   unit has one.
2. `daemonUnitSpec` sets it from `PathsFor`. The install step, before it writes
   the unit, calls `bridge.GenerateKeyFile` when the file does not exist
   (`cmd/marshal` already imports `web/bridge`). An existing key is never
   replaced: that would orphan every stored secret. A key that exists and is
   readable by group or other fails the install and names the `chmod 600` to
   run. `uninstall` keeps it, as it keeps the data.
3. `localProvider.Get` answers a path under `env/` from the environment, as
   `envProvider` does, so a reference made under the old backend still resolves.
   `Put` refuses that prefix.
4. `docs/dev-loop.md` says where the key is, that a reinstall keeps it, and that
   a backup of the state directory does not carry it.
5. Tests: `TestArgsWriteTheSecretsKey`, `TestDaemonInstallMakesASecretsKey`
   (mode 0600, and the unit names it), `TestDaemonInstallKeepsAnExistingKey`
   (bytes unchanged), `TestDaemonInstallRefusesAReadableKey`,
   `TestLocalProviderReadsEnvReferences`, `TestLocalProviderRefusesToWriteEnv`.
   Update `TestThePlistNamesEverything` and `TestTheSystemdUnitNamesEverything`.

**Verify.** `go test ./internal/daemon ./cmd/marshal ./web/bridge -run 'TestArgs|TestDaemonInstall|TestThe|TestLocalProvider' -count=1`

## Task 6: The handoff states what the bridge needs

**Goal.** `HandoffModel.draft` is a request the bridge accepts, and everything
that would be refused is a blocker first.

**Files.** `app/lib/src/model/handoff_choices.dart` (new),
`app/lib/src/model/handoff_model.dart`, `app/lib/src/ui/factory/handoff_sheet.dart`,
`app/lib/main.dart`, `app/test/model/handoff_choices_test.dart` (new),
`app/test/model/handoff_model_test.dart`, and the tests that construct a
handoff: `app/test/ui/factory/{handoff_sheet,f6_2_e2e,planning}_test.dart`,
`app/test/ui/shell/handoff_passthrough_test.dart`

**Steps.**
1. Write `HandoffChoices` and `HandoffRepository` (Contracts). `of` joins each
   repository to its credential by `credRef`: none → `none`; `set` false →
   `missing`; kind `ssh` → `pushOnly`; `pat` or `vault` → `ready`; anything else
   → `none`. Profiles are `models.profiles`' names sorted, with the default
   first. A default that is not stored is listed only when `activePreset` is set
   or there is exactly one preset.
2. `HandoffRepository.problem` is, in order: forge not `github` → `The factory
   works on GitHub repositories only.`; `none` → `<id> has no credential. Add
   one in Settings, under Connections.`; `missing` → `<id>'s credential holds no
   secret. Set it in Settings, under Connections.`; `pushOnly` → `<id>'s
   credential can push but cannot open pull requests. Use a token.`
3. Change `ProjectDefaults` and `HandoffField` as Contracts says.
   `fromSettings` loses its `hostID` parameter and reads the stored routes, the
   project's own profile (`ProjectDraft.profileOf`, `project_model.dart`), both
   workspaces and both intervals. `maxRounds` defaults to 5, which is the
   bridge's own default.
4. Defaults for the new fields: `branch` is the project's target branch, else
   the chosen repository's `branch`, else empty. It follows the repository until
   the person types one. `implementer` is the profile the project's implementer
   route names, else `agentProfile`, else `choices.defaultProfile`; `reviewer`
   likewise.
5. The draft: `hostID` is the constant `local`; `targetBranch` is the branch
   field in every environment; an inherited route is the project's stored object
   when it stores one, and otherwise `{'profile': name}`; `ciPollSeconds` and
   `ciWaitSeconds` are the project's, where 0 lets the bridge default them.
6. `environmentOptions`: a factory workspace → only `In a workspace`; else an
   agent workspace → both; else only `On this host`. The workspace sent is the
   factory one, else the agent one, never a literal. The default is the first
   option.
7. Remove `HandoffAuthority` and its sentence from `consequence`.
8. `blockers` gains, after the ones there now: `choices.failure` worded `The
   host's repositories and models could not be read: <failure>`; the chosen
   repository not being registered → `<id> is not a connected repository.`; its
   `problem`; an empty branch → `Name the branch the pull request lands on.`; an
   empty profile for either role → `Choose a profile for the implementer.` /
   `… the reviewer.`; one that is not in `choices.profiles` → `The host has no
   profile named <name>.`; and no checks with no acknowledgement → `State the
   checks that must pass, or acknowledge that none is required.`
9. Tests, one behaviour each: the choices' join and each `problem`; the implicit
   default listed and left out; the branch following the repository until typed;
   the branch kept in a workspace; `hostId` being `local` for a host named
   anything; a stored route with overrides sent verbatim while inherited, and
   replaced by `{'profile'}` once overridden; the three environment cases; each
   new blocker. Tests that name a removed member are rewritten, not deleted.
10. Keep the tree compiling, and no more: the sheet loses its authority row and
    renames its two fields, `main.dart` passes `const HandoffChoices()` and drops
    the `hostID` arguments, and the other tests pass a `HandoffChoices` that
    makes their review approvable. Task 7 draws the choices.

**Verify.** `cd app && flutter analyze && flutter test test/model/handoff_choices_test.dart test/model/handoff_model_test.dart test/ui/factory test/ui/shell`

## Task 7: The sheet offers what the host has

**Goal.** The repository and both profiles are chosen from the host, the branch
is a field, and nothing on the sheet is inert.

**Files.** `app/lib/src/ui/factory/handoff_sheet.dart`, `app/lib/main.dart`,
`app/test/ui/factory/handoff_sheet_test.dart`, `app/test/ui/factory/f6_2_e2e_test.dart`,
`app/test/support/screens.dart`

**Steps.**
1. Repository, implementer and reviewer become `_menu` rows. A repository's
   explanation is its `problem`, or its URL when it has none. With no
   repositories, the row says `No repository is connected. Connect one in
   Settings, under Connections.` and draws no menu.
2. `Target branch` is a typed field after the repository. The environment row is
   a menu only when `environmentOptions` has two; with one it is text.
3. In `main.dart`'s `handoffFor`, read `client.repos()`, `client.credentials()`
   and `client.models()` together and build the choices. A failure builds
   `HandoffChoices(failure: describeFailure(error))`, so the sheet still opens
   and says why.
4. Tests: `'the repositories offered are the host’s'`, `'a repository the factory
   cannot use says why'`, `'a host with no repository says where to connect
   one'`, `'the profile chosen is the profile sent'`, `'an unreadable host opens
   the sheet and blocks it'`. The end-to-end test asserts the posted `hostId`,
   `targetBranch` and routes.

**Verify.** `cd app && flutter analyze && flutter test test/ui/factory test/ui/shell test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart test/boundary_test.dart`

## Task 8: One request, checked on both sides

**Goal.** The JSON the Studio posts is a file both languages test, so neither can
change it alone.

**Files.** `web/bridge/testdata/studio_factory_create.json` (new),
`web/bridge/studio_factory_create_test.go` (new),
`app/test/model/handoff_wire_test.dart` (new)

**Steps.**
1. The fixture is one `FactoryCreate` body as the Studio sends it: repository
   `alpha`, target branch `main`, native, profile `single` for both roles, no
   checks with the acknowledgement. `requestId` is `fixture-request` and
   `projectRoot` is `{{root}}`.
2. `handoff_wire_test.dart` reads it by the relative path
   `../web/bridge/testdata/studio_factory_create.json`, as
   `contract_fixture_test.dart` reads its fixtures. It builds a `HandoffModel`
   with those values, encodes `draft` with `jsonEncode`, sets the two
   placeholders, and expects deep equality with the file.
3. `TestStudioFactoryCreateIsAccepted` substitutes a registered, trusted root,
   posts the body to `POST /api/factory/items` on a server whose control agent
   serves a config with `defaultProfile: "single"`, an `activePreset`, and
   **no** stored profile, and whose repository `alpha` has a token credential.
   It expects 201 and an item in `draft`.
4. `TestStudioFactoryCreateIsApprovable` then sends the approve command the
   Studio's store builds and expects the item to leave `draft`.

**Verify.** `go test ./web/bridge -run TestStudioFactoryCreate -count=1 && cd app && flutter test test/model/handoff_wire_test.dart`

## Task 9: Retry and reconcile are two commands

**Goal.** The store sends the command each situation needs, in a shape the
bridge accepts.

**Files.** `app/lib/src/client/bridge_client.dart`,
`app/lib/src/model/factory_store.dart`, `app/lib/src/ui/shell/shell.dart`,
`app/test/model/factory_store_test.dart`, `app/test/ui/factory/item_asks_test.dart`

**Steps.**
1. `BridgeClient.factoryCommand` sends `command.toJson()` without
   `implementerRouting` and `reviewerRouting` when they are null. The generated
   type always writes them, and the bridge reads a null route as invalid.
2. Replace `recover` with `retry` and `reconcile` (Contracts). `retry` sends
   `kind: 'retry'`, the item's `decision.id`, the reason, the rounds and, when a
   profile is given, `{'profile': name}` for the implementer alone. It throws
   `StateError` when the item has no decision. `reconcile` sends
   `kind: 'recover'`; with `stoppedWorker` it also sends
   `confirmPreviousWorkerStopped: true` and the reason
   `The worker <id> has stopped`, because the bridge requires the worker's id in
   the reason.
3. `shell.dart`'s `onRecover` keeps compiling by calling `retry` with the
   choice's model as the profile, its rounds, and the reason `Continue`. Task 10
   gives it its final shape.
4. Tests: `'a retry names the decision and sends no null route'` (the body has
   neither route key), `'a retry with a profile sends it for the implementer'`,
   `'a retry without a decision is never sent'`, `'reconcile sends recover'`,
   `'an attestation names the worker'`. They replace the two `recover` tests in
   `item_asks_test.dart`.

**Verify.** `cd app && flutter analyze && flutter test test/model/factory_store_test.dart test/ui/factory/item_asks_test.dart`

## Task 10: An item says what it waits for, and takes it

**Goal.** A question can be answered, a failure retried and an unknown outcome
reconciled, each from the item's own ask.

**Files.** `app/lib/src/model/work_item_model.dart`,
`app/lib/src/ui/factory/item_asks.dart`, `app/lib/src/ui/factory/recovery_form.dart`,
`app/lib/src/ui/factory/work_item_screen.dart`, `app/lib/src/ui/shell/shell.dart`,
`app/test/model/work_item_model_test.dart`, `app/test/ui/factory/item_asks_test.dart`,
`app/test/support/screens.dart`

**Steps.**
1. `WorkItemView` gains `decisionKind` and `workerID` (Contracts).
2. `asksOf` builds its decision ask only for kind `question`. Every other kind
   builds an `AskKind.recovery` ask with id `<item>:recovery`, the decision's
   reason as its body, and no ask when the state is `stopping`:
   - `recovery` → title `What happened is not known`; actions `Check again`
     (primary) and `The worker has stopped`, the second only with a `workerID`.
   - `delivery_decision` → title `A change waits for a delivery choice`, the
     bridge's reason as its body alone, and three actions in order: `Finish
     here` (the one primary), `Keep going in a new pull request` and `Hand
     over to a new item`, the last two opening a sheet for an optional brief.
     Each sends the `delivery_choice` command
     (`web/bridge/factory_controller.go`).
   - any other → title `The work stopped`; action `Retry` (primary).
   The ask built today for `needs_input` with no decision stays.
3. `RecoveryForm` becomes the retry's fields: a profile menu whose first choice
   is `Keep the current profile`, `Extra rounds` starting at 1, and `Note`
   starting at `Continue`. The context choice goes: no command carries it.
   `RecoveryChoice` is `(profile, rounds, note)`. Rounds under 1 or an empty
   note disable it with a tooltip saying which.
4. `item_asks.dart` draws the form only for a retry. `Check again` calls
   `onReconcile()`. `The worker has stopped` opens a `ConfirmAction` whose loss
   reads `If it is still running, its work and the next attempt will collide.`,
   then calls `onReconcile(stopped: true)`.
5. `WorkItemScreen` replaces `onRecover` with `onRetryWork(RecoveryChoice)` and
   `onReconcile({bool stopped})`, which the shell passes to the store's `retry`
   and `reconcile` (`onRetry` is already the screen's re-read). The profiles come from the same host's
   `client.models()`, read once when the item's screen opens; an unreadable list
   offers `Keep the current profile` alone.
6. Tests: one per row of step 2; `'a retry sends its profile, rounds and note'`;
   `'a retry needs at least one round'`; `'an attestation confirms first'`;
   `'a failure is never offered an answer'`. Register a screen case for each
   kind.

**Verify.** `cd app && flutter analyze && flutter test test/model/work_item_model_test.dart test/ui/factory test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/ui/inbox_test.dart test/ui/inbox`

## Final verification

1. `go vet ./... && CGO_ENABLED=1 go build ./...`
2. `scripts/test.sh` from the repository root.
3. `cd app && flutter analyze && flutter test`
4. `cd app && flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio`
5. Revert each of these alone and watch a named test fail: task 1's
   `check-ignore`; task 3's refusal wrapping; task 4's null handling; task 5's
   keep-the-key rule; task 6's `local`; task 9's null stripping.

## Needs a person

The first real run. It uses a GitHub token and opens a pull request, so it is
the user's to start, on a repository they choose for it.

1. Rebuild and reinstall the daemon on the machine that will run the factory
   (`scripts/dev-daemon.sh --studio`, then `marshal daemon install`). Settings ›
   Secrets reports the `local` backend.
2. Settings › Connections: the repository, with a pasted token that has `repo`
   scope.
3. New › Work item with a one-line plan, for example a sentence added to a
   README. The sheet opens with no blocker but the checks.
4. Approve. Expect, in order: spawn, seed, publish, a draft pull request,
   implementation, review, ready.
5. Record in `docs/studio-flutter/findings/2026-12-01-factory-first-run.md` what
   each stage did, the cost, and anything that needed a hand. **The factory is
   ready when this run reaches `ready` with no API call made by hand.**

If it stops after `publish`, that part was not probed when this plan was
written. Stop and record it rather than working around it.

## Integration notes

- Tasks 1–5 are agent-side and bridge work and need a daemon reinstall. A Studio
  from tasks 6–10 against an older daemon still sends a valid request, but
  finding 14 stops it at `seed`.
- `docs/external-agents/` plan 1 is in flight and edits `internal/app` and
  `internal/acp`. Tasks 1 and 2 touch only `internal/app/config`.
- An item left `stopping` by finding 15 before this lands is not repaired by it.
  Start on a factory with no unfinished item.

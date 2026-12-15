# Settings saves what it shows

A plan to make Settings safe to edit and complete for what it already lists.
Routes, presets, webhooks, secrets and environments are shown, but are either
saved wrongly or cannot be changed at all. The **Findings** section is the spec.

- **Authored against**: `main` at `b7b238db`.
- **Executed as**: one commit per task, `settings-saves: task N — <title>`.
- **Verification runs on Linux.**

## How the findings were gathered

On 2026-12-03, by reading `main`. The client calls with no caller in the app
were found by searching `lib/` for each method of `bridge_client.dart`. Five
belong to Settings: `saveNotifications`, `setPresets`, `deleteSecret`,
`deleteEnvironment` and `networkRequests`.

## Findings

**Saving a role destroys routing**

1. **Changing one role's preset deletes every other profile and role.**
   *(read)* `ModelsModel.persist` sends `RoutingUpdate(profiles: {<default>:
   {<role>: <binding>}})` (`models_model.dart`, the `role` case). The agent's
   `SetRouting` replaces `cfg.AgentProfiles` with the map it receives
   (`internal/acp/config.go`, `SetRouting`, `cfg.AgentProfiles = profiles`). Its
   comment, "Omitted fields keep their values", holds for the three top-level
   fields only.
2. **A role cannot be put back on the active preset.** *(read)* The section
   offers "No preset: this role runs the active preset", which sends
   `Binding(preset: '')`. The agent refuses it: "set exactly one of preset or
   customAgent".
3. **Under the implicit default profile, the first edit changes other roles.**
   *(read)* With `single` synthesized (factory-ready finding 5), the write
   stores a `single` profile binding one role. The other roles then follow that
   binding (`AgentProfile.EffectiveBinding`) instead of the active preset they
   ran before.

**Shown, but not editable**

4. **Presets are read only.** *(read)* The `preset` case of `persist` does
   nothing, and `setPresets` has no caller. Adding a model means editing the
   config file.
5. **Webhooks cannot be added, changed or removed.** *(read)* `NotificationsModel.persist`
   returns its argument unchanged, and `saveNotifications` has no caller.
6. **A webhook with no events receives nothing**, *(read)* but the row says
   `Every event`. The notifier skips a webhook whose `Events` does not contain
   the event (`web/bridge/notify.go`, `containsString(h.Events, msg.Event)`).
7. **A secret cannot be deleted.** *(read)* `deleteSecret` has no caller.
8. **An environment cannot be deleted.** *(read)* `deleteEnvironment` has no
   caller. The bridge refuses to delete one that is in use
   (`templateInUse`).

**Wrong words**

9. **Access describes a token that no longer exists.** *(read)* Its first row
   says the Studio "holds a bearer token for its host". One-daemon removed
   bearer tokens, and nothing passes `tokenHeld`, so the row always says `No
   token`. A daemon's web listener is authenticated by the operator's proxy
   (one-daemon D10).

## Decisions

1. **The Studio writes routing as a whole document.** It reads `models()`
   immediately before a routing write, changes the one binding, and sends every
   profile. The agent's replace-all contract stays as it is, because the TUI
   and the bridge both rely on it. A read that fails sends nothing.
2. **"Active preset" removes the role's binding.** It does not send an empty
   one. A profile left with no bindings is sent empty, and the agent accepts
   that.
3. **The first edit under an implicit default writes the default out.** It
   stores a profile of that name with every role the section lists bound to
   what it runs now, then applies the edit. Nothing but the edited role moves.
4. **A preset that something names cannot be deleted.** The section lists what
   names it: profiles, roles and the active preset. A preset's provider is
   chosen from the configured providers.
5. **A webhook names its events.** A new one starts with every event ticked.
   Saving with none ticked is refused with `Choose at least one event, or remove
   the webhook.` An existing webhook with none is shown as `No events: nothing
   is sent`.
6. **Deleting asks first, and says what breaks.** A secret that a credential
   or a webhook names lists them in the confirmation. An environment's
   confirmation says the bridge refuses one in use, and the refusal is shown as
   given.
7. **The token row goes.** In its place, a row says how this Studio reaches its
   daemon: `Over the daemon's socket` in the native app, `Through the daemon's
   web listener` in a browser. Authentication is the operator's proxy.

## Non-goals

- Editing providers, which Connections already does.
- Environment pool sizing, certificate rotation, version diffs and the test
  shell. These are a later plan.
- `networkRequests`, which Network reads through `networkHosts` and
  `networkPending`. It stays unused and is listed in the real-bridge plan's
  table.
- Marshal's factory access and the single-host reads, which are the next plan.

## Contracts

```dart
// app/lib/src/model/models_model.dart

/// The routing document a role edit sends: every profile the host stores,
/// with [role] in [profile] bound to [preset], or unbound when [preset] is
/// empty. When [profile] is the implicit default it is written out first,
/// every role in [roles] bound to [activePreset].
RoutingUpdate routingAfterEdit(
  ModelsConfig config, {
  required String profile,
  required String role,
  required String preset,
  required List<String> roles,
});

/// What names [preset]: 'profile <name> role <role>' entries, and
/// 'the active preset'.
List<String> presetUsers(ModelsConfig config, String preset);

//   ModelRowKind gains `newPreset`. The section's create opens a preset form.

// app/lib/src/model/notifications_model.dart
//   NotifyRowKind gains `newWebhook`; persist writes the whole config through
//   saveNotifications; Future<void> remove(NotifyRow row);
//   static const events = ['needs_you', 'run_finished', 'budget',
//       'automation', 'watch_fired', 'network_block'];

// app/lib/src/model/secrets_model.dart
//   Future<void> remove(SecretRow row);
//   List<String> usersOf(SecretRow row);   // credentials and webhooks naming it

// app/lib/src/model/environments_model.dart
//   Future<void> remove(EnvironmentRow row);
```

## Task 1: A role edit keeps the rest of routing

**Goal.** Changing or clearing one role's preset changes that role and nothing
else, under a stored default profile and under the implicit one.

**Files.** `app/lib/src/model/models_model.dart`, `app/test/model/models_model_test.dart`
(new), `app/test/ui/settings_models_test.dart`, `internal/acp/config_test.go`

**Steps.**
1. Write the Go test first. `TestSetRoutingReplacesEveryProfile` pins the
   contract decision 1 relies on: two stored profiles, a write naming one, and
   the other is gone. It passes on `main`. Its comment says the Studio depends
   on this behaviour and sends the whole document.
2. Add `routingAfterEdit` (Contracts). It copies every stored profile and role,
   then sets or removes the one binding. A custom-agent binding is kept as a
   custom agent. The implicit default is the case where `defaultProfile` is not
   among `profiles`.
3. The `role` case of `persist` reads `client.models()`, builds the update with
   `routingAfterEdit`, sends it, then reads `models()` again and adopts the
   answer. The `roles` passed are the rows the section draws.
4. Tests: `'a role edit sends every other profile unchanged'`, `'a role edit
   keeps the profile’s other roles'`, `'active preset unbinds the role'`, `'the
   implicit default is written out with every role on the active preset'`,
   `'a custom agent binding survives an edit elsewhere'`, and `'a failed read
   sends nothing'`.

**Verify.** `go test ./internal/acp -run TestSetRouting -count=1 && cd app && flutter analyze && flutter test test/model/models_model_test.dart test/ui/settings_models_test.dart`

## Task 2: Presets can be added, changed and removed

**Goal.** Models and routing can create a preset, edit its provider, model and
limits, and delete one that nothing names.

**Files.** `app/lib/src/model/models_model.dart`, `app/lib/src/ui/settings/models_section.dart`,
`app/test/model/models_model_test.dart`, `app/test/ui/settings_models_test.dart`,
`app/test/support/screens.dart`

**Steps.**
1. The section's create (`New preset`) opens a form: name, provider (a menu of
   `config.providers`), model, and the optional context window, max output and
   tool calling. A name already used is refused before sending.
2. Saving sends `setPresets` with that one entry, which the agent merges. Then
   the section re-reads `models()`.
3. A preset's detail gains `Edit` and `Delete`. `Delete` is disabled with a
   tooltip listing `presetUsers` when there are any. Otherwise it opens a
   `ConfirmAction` whose loss reads `Roles that ran it fall back to the active
   preset.`, then sends `{name: null}`.
4. Register screen cases for the new-preset form, a preset that cannot be
   deleted, and one that can.
5. Tests: `'a new preset is sent and listed'`, `'a duplicate name is refused
   before sending'`, `'an edit sends only that preset'`, `'a named preset
   cannot be deleted and says by what'`, and `'deleting sends null'`.

**Verify.** `cd app && flutter analyze && flutter test test/model/models_model_test.dart test/ui/settings_models_test.dart test/states_test.dart test/tooltips_test.dart test/overflow_test.dart`

## Task 3: Webhooks can be added, changed and removed

**Goal.** Notifications edits its webhooks, and a webhook's events say what it
receives.

**Files.** `app/lib/src/model/notifications_model.dart`,
`app/lib/src/ui/settings/notifications_section.dart`,
`app/test/model/notifications_model_test.dart` (new),
`app/test/ui/settings_notifications_test.dart` (new), `app/test/support/screens.dart`

**Steps.**
1. `New webhook` opens a form: URL, one checkbox per event (Contracts, each
   with the words the section prints), and an optional signing secret chosen
   from the secrets backend's `vault:` references. A new form has every event
   ticked.
2. `persist` builds the whole `NotifyConfig`, with the edited webhook replaced
   or appended, and sends `saveNotifications`. The answer is adopted. The id of
   a new webhook is its URL's host plus a counter that makes it unique.
3. `remove` sends the config without it, after a `ConfirmAction` whose loss
   reads `Marshal stops posting to <url>.`
4. The row's description is the events' words. For none, it is `No events:
   nothing is sent`.
5. The bridge's 400 for a bad URL or an unknown event is shown as given, beside
   the field it names.
6. Tests: `'a new webhook posts every event by default'`, `'no events is
   refused'`, `'an edit sends the whole config'`, `'removing confirms, then
   sends the rest'`, `'a webhook with no events says it receives nothing'`.
   Register screen cases.

**Verify.** `cd app && flutter analyze && flutter test test/model/notifications_model_test.dart test/ui/settings_notifications_test.dart test/states_test.dart test/tooltips_test.dart`

## Task 4: Secrets and environments can be deleted

**Goal.** A secret and an environment can be deleted from their detail. Each
says what depends on it, and a refusal is shown as given.

**Files.** `app/lib/src/model/secrets_model.dart`, `app/lib/src/ui/settings/secrets_section.dart`,
`app/lib/src/model/environments_model.dart`, `app/lib/src/ui/settings/environments_section.dart`,
`app/test/ui/settings_secrets_test.dart`, `app/test/ui/settings_environments_test.dart`

**Steps.**
1. `SecretsModel.usersOf` finds the credentials whose `ref` names the secret
   (the comparison the model already makes for credentials) and the webhooks
   whose `secretRef` names it. The model reads `notifications()` for this.
2. A secret's detail gains `Delete`. Its `ConfirmAction` lists the users, and
   its loss reads `Anything that signs or signs in with it stops working.`.
   `remove` sends `deleteSecret`, then `removed(row)`. A read-only backend's
   detail draws no `Delete` and says why, as its save does now.
3. An environment's detail gains `Delete`, with a `ConfirmAction` whose loss
   reads `Its versions and its warm pool are removed. The bridge refuses this
   while an agent uses it.` A 409 is shown as the bridge's words.
4. Tests: `'deleting a secret lists what uses it'`, `'a read-only backend
   offers no delete'`, `'deleting an environment confirms'`, and `'an
   environment in use says so'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/settings_secrets_test.dart test/ui/settings_environments_test.dart test/tooltips_test.dart`

## Task 5: Access says how this Studio is reached

**Goal.** Access's first row states the connection, not a token.

**Files.** `app/lib/src/model/access_model.dart`, `app/lib/src/ui/settings/access_section.dart`,
`app/lib/main.dart`, `app/test/ui/settings_access_test.dart`

**Steps.**
1. Replace `tokenHeld` with `final bool viaWebListener`, which `main.dart` sets
   from `kIsWeb`.
2. The row becomes `Connection`: `Over the daemon's socket` or `Through the
   daemon's web listener`. The detail adds, for the web listener, `The proxy in
   front of the daemon decides who may use it. The daemon itself asks for no
   token.`
3. Tests: one per value. Update the fixture and its screen case.

**Verify.** `cd app && flutter analyze && flutter test test/ui/settings_access_test.dart test/gallery_test.dart`

## Final verification

1. `go vet ./... && CGO_ENABLED=1 go build ./...`
2. `scripts/test.sh` from the repository root.
3. `cd app && flutter analyze && flutter test`
4. Revert each of these alone and watch a named test fail: task 1's
   whole-document send; task 1's unbinding; task 2's users check; task 3's
   no-events refusal.
5. On a throwaway daemon with its own home and config: two profiles, an edit
   of one role from Settings, then `marshal` config shows both profiles
   unchanged except that role. Record the before and after in the PR.

## Integration notes

- The real-bridge plan's settings area (its task 6) covers these writes. If it
  has landed, add `setPresets`, `saveNotifications`, `deleteSecret` and
  `deleteEnvironment` to its live test rather than leaving them requests-only.
- `docs/external-agents/` changes no routing or preset code.

## Rulings (what of this plan is void, and why)

Recorded at execution, against `main` after `b7b238db`.

- **Tasks 1 and 2 are void.** The role/profile/preset routing surface this
  plan was written against no longer exists: `RoutingUpdate` carries only the
  four flat slots, `ModelsConfig` has no agent profiles, `ModelsModel.persist`
  has no `role` case, and the Studio lists no presets. That work belongs to
  Direct models 5 and 6 (#288, #292), not here.
- **Final verification items 4 and 5 are void** with it: there is no
  whole-document send, no unbinding, no users check on a preset, and no
  two-profile routing edit left to revert or to diff against a live daemon.
- **The `setPresets` note in the integration notes is void** for the same
  reason. `saveNotifications`, `deleteSecret` and `deleteEnvironment` are
  written by this plan's tasks 3 and 4 and belong in the real-bridge live test
  when it lands.
- **Task 4, step 2 is met, gated on the backend's name.** An earlier ruling
  dropped the read-only case on the ground that the wire has no such state;
  that ruling was wrong. `SecretsStatus.backend` reports the backend by name,
  and the contract documents the names (`env`, `local`, `openbao`). The
  environment backend answers both a put and a delete with
  `ErrSecretsReadOnly` (`web/bridge/secrets.go`), so `SecretsModel.readOnly`
  reads `backend == 'env'`, a stored reference on that backend draws no
  `Delete…`, and the detail says why in the Studio's own wording of that
  backend's rule, quoting the bridge's refusal it stands in for
  (`ErrSecretsReadOnly`). The named test is
  `'a read-only backend offers no delete'`. This plan earlier said "the
  bridge's own words"; the note is the Studio's paraphrase, and
  `SecretsModel.readOnlyNote`'s doc comment now says so.
- **Task 3, step 5 is met, beside the field.** `BridgeFailure` still carries
  no field name, but the bridge's refusals for the two mistakes this form can
  make begin with the field they name (`NotifyConfig.Validate`: "url must be an
  http or https URL", "unknown event %q"). The section claims those two
  refusals (`SectionPage.claimsRefusal`) and draws each beside its field:
  under the URL field, or under the events list. Every other refusal — a
  conflict, a transport failure — keeps the shared block above the edit, which
  is what words a stale save. Tests: `'a url refusal is drawn beside the
  address'`, `'an event refusal is drawn beside the events'`.
- **Task 3, step 2's id rule is void: the bridge assigns the id.** The plan
  said a new webhook's id is its URL host plus a uniqueness counter. At this
  head `blank()` sends `id: ''` and `notificationsPut` fills an empty id with
  `newAgentID()` (`web/bridge/notify.go`), the same authority that names agents
  and push devices. A client-side host+counter would collide across clients
  and would duplicate what the bridge already guarantees, so the Studio keeps
  sending the empty id and adopts what the bridge answers. Uniqueness and
  edit-preserves-id are pinned by tests: `'a new webhook sends no id and adopts
  the id the bridge assigns'` and `'an edit keeps the destination where the
  list had it'`.
- **Task 4, step 1 / decision 6: the delete confirmation refreshes its users.**
  `SecretsModel.usersOf` reads credentials and webhook references, which the
  models fetch once at construction; a webhook saved in Notifications later in
  the same session was otherwise absent from the loss words. The detail calls
  `SecretsModel.refreshUsers()` before showing the confirmation, so a
  destination saved or removed since startup is reflected. A refused read
  keeps what the screen already had rather than hiding the action. Test:
  `'a destination saved since startup is named before deletion'`.

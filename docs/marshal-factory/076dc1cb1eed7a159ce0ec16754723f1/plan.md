# Settings that read plainly

**Goal:** Secrets, Network, Audit, Connections and search say what is true in everyday words.

**Spec:** `docs/studio-plain-settings/feature-spec.md` (PS1–PS5)

**Factory key:** `studio-plain-settings`

**Needs:** none

**Base commit:** `3025179f255fb6ce59c35a7f0ba1f20fa61c8917`

**Non-goals:** any bridge change; layout; new shortcuts; the settings list.

**Assumptions, verified at the base:**

- `SecretsModel._rows` gives each secret "Written" or "Value not readable". `_useWords` gives "No credential names it" or "Used by credential …".
- `NetworkModel._rows` always puts the *Filter* row first, so `SectionPage`'s empty message never shows. `NetHosts.processMode` is true when the host's network proxy is off.
- `_rowDescription` in `audit_section.dart` builds the row's second line. `_RecordDetail` already shows *Route* and *Why it was refused*.
- `auditSurfaceWord` is also used by the filter and by the detail's *Where*. Those keep it.
- `palette_entries.dart` writes `⌘1`, `⌘2`, `⌘3` and `⌘N` on every platform. `shellShortcuts` binds them to the Command key alone. Only `⌘K` also has a Control form.
- `Connection.description` for a provider is `provider.type · provider.baseURL`.

Commit each task with the subject `studio-plain-settings: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```dart
// app/lib/src/model/network_model.dart, on NetworkModel
/// Whether this host records nothing because its network proxy is off.
bool get recordsNothing;

// app/lib/src/model/audit_log_model.dart
/// Where a change came from, as a sentence's start: "From the Studio".
String auditOriginWords(String surface);

// app/lib/src/model/connections_model.dart
/// A provider type in words; a type this build does not know is itself.
String providerTypeWords(String type);

// app/lib/src/ui/palette/palette_entries.dart
/// [keys] on a Mac, where the shell binds them, and null elsewhere.
String? macShortcut(String keys);
```

## Task 1: Secrets and connections

**Goal:** PS1, PS4.

**Files:** `app/lib/src/model/secrets_model.dart`, `app/lib/src/ui/settings/secrets_section.dart`, `app/lib/src/model/connections_model.dart`, `app/test/ui/settings_secrets_test.dart`, `app/test/model/connections_model_test.dart`, `app/test/ui/settings_connections_test.dart`, `app/test/live/settings_test.dart`

**Steps:**

1. In `_rows`, "Written" becomes "Just saved" and "Value not readable" becomes "Stored". In `_useWords`, "No credential names it" becomes "Not used by a credential".
2. The section's subtitle is "Values can be replaced, never read back".
3. `providerTypeWords` reads the names already in `providerTypes`. An empty type is `OpenAI-compatible`, which is what the config means by it, and `openai_codex` is `ChatGPT`. Use it in a provider's description and in its *Type* fact. The forms that send a type keep the raw value.
4. Update the tests that look for the old words.

**Tests:** `a stored secret does not read as a fault`; `a provider type this build does not know is shown as it is`.

**Verify:** run `app/test/ui/settings_secrets_test.dart`, `app/test/model/connections_model_test.dart` and `app/test/ui/settings_connections_test.dart`.

## Task 2: Network says why it is empty

**Goal:** PS2.

**Files:** `app/lib/src/model/network_model.dart`, `app/lib/src/ui/settings/network_section.dart`, `app/test/support/screens.dart`, new `app/test/ui/settings_network_test.dart`

**Steps:**

1. `_rows` leaves the *Filter* row out when there are no hosts and the filter shows everything. With a filter in force it stays, so it can be cleared.
2. `recordsNothing` is `_hosts?.processMode ?? false`.
3. The section rebuilds its empty message with the model, so wrap it in an `AnimatedBuilder` as `ConnectionsSection` does. The message is the spec's first sentence when `recordsNothing`, and its second otherwise.
4. `NetworkModel.fixture` gains `bool processMode = false` and passes it on, in place of the fixed `true`. Register both empty states in `screens.dart`.

**Tests:** `with the proxy off it says nothing is recorded`; `with the proxy on it says no agent has reached the network`; `the filter stays when it hides every host`.

**Verify:** run `app/test/ui/settings_network_test.dart`, `app/test/states_test.dart` and `app/test/model/network_ask_test.dart`.

## Task 3: Audit rows in words

**Goal:** PS3.

**Files:** `app/lib/src/model/audit_log_model.dart`, `app/lib/src/ui/settings/audit_section.dart`, `app/test/ui/settings/audit_section_test.dart`

**Steps:**

1. `auditOriginWords`: `web` → "From the Studio", `socket` → "From this computer", `mcp` → "From a connected program", anything else → "From somewhere unknown".
2. `_rowDescription` is, joined with " · " and leaving out empty parts: the origin; "Refused", or "Refused: " and the reason; the short form of the changes. It names no route.

**Tests:** `a row names no route`; `a refusal with no reason ends at the word`; `a refusal with a reason gives it`; `the detail still shows the route`. Change the two tests that expect `Web · POST /api/projects`.

**Verify:** run `app/test/ui/settings/audit_section_test.dart` and `app/test/model/audit_log_model_test.dart`.

## Task 4: Search shows keys that work

**Goal:** PS5.

**Files:** `app/lib/src/ui/palette/palette_entries.dart`, `app/test/ui/palette/palette_entries_test.dart`

**Steps:** `macShortcut` answers its argument when `defaultTargetPlatform` is macOS, and null otherwise. Wrap every `⌘` shortcut in the file in it.

**Tests:** `on a Mac the places show their keys`; `on Linux and Windows they show none`. Each sets `debugDefaultTargetPlatformOverride` and clears it before the test ends.

**Verify:** run `app/test/ui/palette` and `app/test/ui/shell/keys_test.dart`.

## Final verification

Run the whole of `app/test`, without the browser tests.

## Integration note

Only words and one hidden row change. If a gallery picture changes, a shared piece was altered by mistake.

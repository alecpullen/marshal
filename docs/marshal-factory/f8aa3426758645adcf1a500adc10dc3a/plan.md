# No number until it is known

**Goal:** *Connections* never shows half-read rows, and the *Backlog* tab shows no count before its list is read.

**Spec:** `docs/studio-loading-numbers/feature-spec.md` (LN1–LN3)

**Factory key:** `studio-loading-numbers`

**Needs:** none

**Base commit:** `3025179f255fb6ce59c35a7f0ba1f20fa61c8917`

**Non-goals:** loading anything earlier; a new loading look; any bridge change.

**Assumptions, verified at the base:**

- `ConnectionsModel.fetch` (`app/lib/src/model/connections_model.dart`) assigns `_repos`, then waits for credentials, models, templates and each sign-in, assigning each as it arrives. It clears `_signIns` part way.
- `_usageChanged` runs whenever a usage reading lands, and replaces the rows from whatever those fields hold. In the middle of a first load that is repositories with no credentials and no providers.
- `SectionPage` draws its loading rows while `items` is empty and `loading` is true.
- `BacklogModel.loaded` is false until the first read succeeds. `BacklogTab` starts that read when it is opened. `TabItem.count` may be null, and a null count draws no number.

Commit each task with the subject `studio-loading-numbers: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```dart
// app/lib/src/model/connections_model.dart
/// Whether a whole read has landed, so the rows may be rebuilt from what is
/// held. A fixture has one from the start.
bool _read = false;
```

## Task 1: Connections are drawn from a whole read

**Goal:** LN1, LN2.

**Files:** `app/lib/src/model/connections_model.dart`, `app/test/model/connections_model_test.dart`, `app/test/ui/settings_connections_test.dart`

**Steps:**

1. In `fetch`, gather every answer in local variables: repositories, credentials, models, templates, sign-ins and whether subscriptions are supported. Assign all the fields together after the last `await`, set `_read` to true, and return `_connections()`. There is no `await` between the first assignment and the return.
2. `_usageChanged` returns without replacing the rows while `_read` is false.
3. The fixture constructor sets `_read` to true.

**Tests**, in `connections_model_test.dart`, with a fake bridge whose credentials answer is held open:

- `a usage reading during the first load draws no rows`: items are empty and `loading` is true.
- `a usage reading during a refresh keeps the last whole rows`: every credential and provider is still there.
- `a refresh that fails half way keeps the last whole rows`: models fail after repositories changed, and the rows are the old ones with an error.

In `settings_connections_test.dart`: `no connection is said to need you while the page loads`.

**Verify:** run `app/test/model/connections_model_test.dart` and `app/test/ui/settings_connections_test.dart`.

## Task 2: The backlog tab has no count until it is read

**Goal:** LN3.

**Files:** `app/lib/src/ui/project/project_page.dart`, `app/test/ui/project/project_page_test.dart`

**Steps:** `_openBacklogCount` also answers null while `backlog.loaded` is false.

**Tests:**

- `the backlog tab has no number before its list is read`.
- `an empty backlog that was read says 0`.

**Verify:** run `app/test/ui/project/project_page_test.dart`.

## Final verification

Run the whole of `app/test`, without the browser tests.

## Integration note

Rows, words and routes are unchanged, so no gallery picture changes.

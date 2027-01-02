# Remove a project 2: the screens

**Goal:** a person removes a project from its own page, sees what that does first, and can add it back.
**Spec:** `docs/remove-project/feature-spec.md`; approved mockups `docs/remove-project/mockups/index.html`, whose words and order these screens follow.
**Factory key:** `remove-project-2`
**Needs:** `remove-project-1`
**Base commit:** `b0cc1b2114f1583ef85fe31c6ddade0d3a23d572`
**Non-goals:** no removal from the terminal's fleet screen or the tray; no way to delete files; no removal on several hosts at once.

**Assumptions, verified at the base:**

- `DefaultsTab` (`app/lib/src/ui/project/defaults_tab.dart`) draws the project's settings, and `ProjectPage` (`project_page.dart`) has a `•••` control in its header.
- `showNewProjectSheet` (`app/lib/src/ui/shell/new_project_sheet.dart`) and `NewProjectModel` (`app/lib/src/model/new_project_model.dart`) are *Add a project*, and read `newProjectOptions`.
- `FleetStore` already drops a project's row and agents on `project_removed`, and reads projects again on `project_added`.
- `route-parity.md` lists `DELETE /api/projects` as dropped. `audit_log_model.dart` already words it.
- `docs/studio-flutter/design-system.md` is normative: destructive actions are plain buttons that confirm, and the confirmation names what will be lost.

Commit each task with the subject `remove-project-2: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```dart
// app/lib/src/client/bridge_client.dart
Future<ProjectRemoval> projectRemoval(String root); // GET /api/projects/removal
Future<List<ProjectStatus>> removeProject(RemoveProjectRequest request); // DELETE /api/projects

// app/lib/src/model/remove_project_model.dart (new)
enum RemoveProjectState { loading, unread, ready, blocked, removing, failed, removed }

/// One project's removal: what it would do, and doing it. Foundation only.
class RemoveProjectModel extends ChangeNotifier {
  RemoveProjectState get state;
  ProjectRemoval? get removal;
  /// Whether its repository is disconnected too; false until chosen.
  bool get disconnect;
  set disconnect(bool value);
  /// Why the last try failed, in words a person can read.
  String? get failure;
  Future<void> load();
  Future<void> remove();
}

// app/lib/src/ui/project/remove_project_sheet.dart (new)
Future<void> showRemoveProjectSheet(
  BuildContext context,
  RemoveProjectModel model, {
  required String name,
  required void Function(String itemId) onOpenItem,
  required VoidCallback onRemoved,
});
```

## Task 1: Read and send it

**Goal:** the client and the model.
**Files:** `app/lib/src/client/bridge_client.dart`, `app/lib/src/model/remove_project_model.dart`, `app/lib/src/model/new_project_model.dart`, `app/test/client/client_calls.dart`, `app/test/client/requests_test.dart`, `web/bridge/testdata/studio_requests.json`, `docs/studio-flutter/route-parity.md`, new `app/test/model/remove_project_model_test.dart`, `app/test/model/new_project_model_test.dart`

**Steps:**

1. Add both client methods and their entries in the call list, the request test and the request fixture. In `route-parity.md`, give `DELETE /api/projects` its method name and add a row for the new route.
2. `load` answers `blocked` when `openItems` is not empty, and `unread` when the read fails. A 409 from `remove` carries a fresh `ProjectRemoval`: take it and go to `blocked`. Any other refusal is `failed`, with the choice kept.
3. A second call to `remove` while one is on its way does nothing.
4. `NewProjectModel` exposes `removed`, and `addBack(root)`, which adds that folder as *Existing folder* does and reports the same way.

**Tests:** one per state in step 2; the ignored second press; `disconnect` is false at first and is sent only when chosen; `addBack` sends the folder's own path.

**Verify:** the app's `test/model` and `test/client` tests, and `go test ./web/bridge -run StudioRequests`

## Task 2: The sheet

**Goal:** the confirmation in each of its states.
**Files:** `docs/studio-flutter/design-system.md`, `app/lib/src/ui/kit/` (a new `fact_list.dart`, exported by `kit.dart`), the gallery, new `app/test/kit/fact_list_test.dart`, `app/lib/src/ui/project/remove_project_sheet.dart`, `app/test/support/screens.dart`, new `app/test/ui/remove_project_sheet_test.dart`

**Steps:**

1. Extend the design system first with `FactList`: rows of a muted word and what it stands for, the word in a fixed column. Document it, add it to the gallery, and update the goldens on Linux. Use an existing kit piece for the tick box; if there is none, extend the kit the same way.
2. The sheet opens with `Sheet.showLive`. Its words:
   - Title: `Remove <name> from the Studio?`
   - Under it: `Everyone who uses this Studio stops seeing it. Adding it again brings back its work, threads and settings.`
   - Facts, each left out when it has nothing to say: `Stops` with the agents by name, or their number when there are more than two; `Hidden` with the finished work items and threads; `Ends` with `Access outside apps have to it. You give that again yourself`; `Stays` with `The folder, its branches and its open pull requests`.
   - The tick box, only when `repos` is not empty: `Also disconnect its repository`, and under it that the saved token is deleted, that nothing changes at the forge, and that adding the project back asks for a token again.
   - Buttons: `Remove from Studio`, plain, then `Cancel`. While it runs: `Removing…`, disabled, with no Cancel.
3. Blocked: title `<name> still has open work`, then `Finish or close these first. Closing one keeps its branch and pull request.`, then a row for each item with its title and where it stands, which opens the item. The only button is `Close`.
4. Failed: `Not removed.` and the reason, in the error colour above the buttons, with `Try again`.
5. Loading and unread use `StateMessage`. Register every state in `screens.dart`, wide and narrow.

**Tests:** each state's words; the box is absent without a repository; pressing an item opens it and closes the sheet; a press while removing does nothing.

**Verify:** the kit, gallery, states, tooltips, words, design rules and sheet tests

## Task 3: Where it is, and after

**Goal:** the two ways in, and what a person sees when it is done.
**Files:** `app/lib/src/ui/project/defaults_tab.dart`, `app/lib/src/ui/project/project_page.dart`, `app/lib/src/ui/shell/shell.dart`, `app/lib/src/ui/scope/services.dart`, `app/lib/main.dart`, `app/test/support/fake_services.dart`, `app/test/support/screens.dart`, and the project page's tests

**Steps:**

1. Add a last section to *Defaults*, `This project`, with one row: `Remove from Studio`, `Takes it off every page, for everyone. The folder and its files stay on this computer.`, and the plain button `Remove…`. On a narrow screen the button goes under the words.
2. Add `Remove from Studio…` last in the `•••` menu, on every tab.
3. An unsaved change on *Defaults* is asked about before the sheet opens, with the guard the page already has.
4. When the project is removed, go to *Work* and show the notice `Removed <name> from the Studio`. On a phone, go to the list of projects.
5. When another person removes the project whose page is open, that page says it is no longer in this Studio, and offers *Work*.

**Tests:** both ways open the sheet; the guard; the place and the notice afterwards; the page of a project removed elsewhere.

**Verify:** the project page, shell, states and tooltips tests

## Task 4: Add it back

**Goal:** a removed project is one press away.
**Files:** `app/lib/src/ui/shell/new_project_sheet.dart`, `docs/studio-flutter/new-project.md`, `app/test/support/screens.dart`, and the sheet's tests

**Steps:**

1. Above the three ways, when `removed` is not empty, draw the label `Removed before` and a row for each: its name, what comes back (`4 work items, 1 thread, its settings`, a zero left out), and `Add back`. Two with one name also show their folders. Then the label `Or a new one`.
2. Pressing a row adds it back and opens its page with the notice `<name> is back, with its work and settings`. A failure is shown where the sheet already shows one.
3. Describe it in `new-project.md`.

**Tests:** the list is absent when nothing was removed; two of the same name; adding back opens the project; a failure stays on the sheet.

**Verify:** the new project sheet, states and overflow tests

## Final verification

- Formatting, analysis and the app's whole test suite, and the gallery's goldens on Linux.
- Photograph every registered state, wide and phone, light and dark, and compare each with the mockups.

## Integration note

Read `docs/studio-flutter/design-system.md` before changing anything under `app/lib/src/ui/`.

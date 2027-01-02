# A project in the sidebar opens its page

**Goal:** pressing a project in the sidebar, or in the phone's Agents list, opens its project page.
**Spec:** `docs/studio-sidebar-project/feature-spec.md` (SP1–SP5)
**Factory key:** `studio-sidebar-project`
**Needs:** none
**Base commit:** `3025179f255fb6ce59c35a7f0ba1f20fa61c8917`
**Non-goals:** the project page's contents; the Agents column on a wide window; Work's filter sheet; any bridge change.

**Assumptions, verified at the base:**

- `_projectRow` in `app/lib/src/ui/shell/sidebar.dart` draws the desktop rows. Its `onTap` calls `onProjectFilter`, and its menu has *Project page* (`onOpenProjectPage(project.board)`) and *Agent*.
- `_project` in the same file draws the headings of the Agents list, both for the wide column (`column: true`) and for the phone (`projectsOnly: true`, built in `_tabPage` in `shell.dart`).
- `Shell._select` sends a project place without `conversation` to `onOpenProject`, which opens the project's last agent. So `Sidebar.onSelect` cannot open the page. `onOpenProjectPage` can, because the shell gives it `widget.onSelect` directly.
- `_floorProjectFilter` in `shell.dart` is also set by Work's own filter (`onSelectProject`) and read by Now, Work and `_newThread`. Only `_filterProject` belongs to the sidebar.
- `NavProject.active` is true only while the project's own page is open.

## Contracts

`onProjectFilter` and `projectFilter` are removed from `Sidebar`, `ShellSidebar` and `Shell`. One callback stays, with a new meaning:

```dart
// app/lib/src/ui/shell/sidebar.dart
/// Opens a project's own page: what pressing its row does. Null opens the
/// project's last agent through [onSelect] instead.
final void Function(Place place)? onOpenProjectPage;
```

## Task 1: The desktop row opens the page

**Goal:** SP1, SP2, SP3, SP5.
**Files:** `app/lib/src/ui/shell/sidebar.dart`, `app/lib/src/ui/shell/frame.dart`, `app/lib/src/ui/shell/shell.dart`, `app/lib/src/ui/gallery/gallery.dart`, `app/test/ui/shell/sidebar_test.dart`, `docs/studio-flutter/design-system.md`, `docs/studio-work-layout/feature-spec.md`

**Steps:**

1. In `_projectRow`, `onTap` calls `onOpenProjectPage(project.board)` when it is given, and opens the conversation otherwise. `selected` is `project.active` alone. The menu holds only *Agent*.
2. Remove `projectFilter` and `onProjectFilter` from the three widgets, and delete `_filterProject` from the shell. Keep `_floorProjectFilter` and every other use of it.
3. Keep the shell's `onOpenProjectPage` as `_leave(() => widget.onSelect(place))`, so an unsaved edit is still asked about first.
4. In the gallery's `NavRow` example, change the menu's *Project page* choice to *Agent*, with the description *Open this project’s last agent, or start one*.
5. In `design-system.md`, the **Expanded** bullet of the navigation section says: a press opens the project's page, and its menu opens its agent. In `docs/studio-work-layout/feature-spec.md`, replace S3's second and third sentences with the same, and name this spec.

**Tests**, in `sidebar_test.dart`:

- `a press on a project opens its page`: the callback gets `project.board`, and `onSelect` gets nothing.
- `a second press on a project opens its page again`: two presses give the same place twice.
- `a project row is filled only on its own page`: filled at the project's place, not at Work.
- `a project row's menu offers its agent alone`.
- `through the shell, a press reaches the project page and not its agent`: with a `Shell` given both `onSelect` and `onOpenProject`, only `onSelect` is called, with a project place whose `conversation` is false.

**Verify:** run `app/test/ui/shell/sidebar_test.dart`, `app/test/ui/shell_test.dart` and `app/test/ui/floor`.

## Task 2: The phone's list opens the page

**Goal:** SP4.
**Files:** `app/lib/src/ui/shell/sidebar.dart`, `app/lib/src/ui/shell/shell.dart`, `app/test/ui/shell/sidebar_test.dart`, `docs/studio-flutter/design-system.md`

**Steps:**

1. In `_project`, when `projectsOnly` is true and `onOpenProjectPage` is given, the heading's `onTap` calls it with `project.board`. Otherwise it opens the conversation as today. `onToggle` is unchanged.
2. `_tabPage` passes the phone's `Sidebar` the same `onOpenProjectPage` as the desktop sidebar's.
3. Say so in the design system where the phone's Agents tab is described.

**Tests**, in `sidebar_test.dart`:

- `on a phone, a project's name opens its page`.
- `on a phone, a project's chevron folds it and opens nothing`.
- `in the wide Agents column, a project's name still opens its agent`.

**Verify:** run `app/test/ui/shell/sidebar_test.dart` and `app/test/kit/nav_panel_test.dart`.

## Final verification

- The analyzer reports nothing in `app/`.
- The design rules, tooltips, states, boundary and words tests in `app/test/`, and everything under `app/test/ui/shell`.
- No gallery picture changes, because the menu in the `NavRow` example is closed.

## Integration note

No wire type or route changes. Existing links keep working.

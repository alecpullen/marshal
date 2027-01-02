# Studio redesign: architecture

Status: **proposed**, 2026-12-21, written against `main` at `f7444ecb0`.
Index and phases: [`README.md`](README.md). Product spec:
[`design.md`](design.md).

This is phase **R1**. It changes how the Studio is put together, and nothing
a person sees. It comes first because the new screens need three things the
current structure cannot give cheaply: a list and a detail pane that share one
URL, a phone tab bar beside a desktop sidebar, and a place to add a screen
without touching an 8,000-line file.

The app's four lanes stay as they are: `daemon/` and `menu/`, `client/`,
`model/`, and `ui/`. So do the rules `app/test/boundary_test.dart` enforces
(AGENTS.md).

## 1. What is there now

- **`lib/src/ui/shell/shell.dart` is 8,153 lines.** It holds:
  - `Shell`: the sidebar and the window.
  - `Studio`: the root.
  - Every place as a private class: `_ThreadPlace`, `_WorkItemPlace`,
    `_ProjectPlace`, `_MarshalRegion`, `_FloorItemHost`, `_RunPlace`,
    `_TypedPlace`, `_ComposerPlace`, and more.
- **`Studio` takes about 50 constructor parameters**, most of them nullable
  `xxxFor` factories: `composerFor`, `handoffFor`, `runFor`, `settingsFor`, and
  so on. A null factory leaves its place *planned*.
  - `lib/main.dart` (2,104 lines) builds every one.
  - Each new feature threads one more parameter through `Studio`, then
    `_StudioState`, then a place.
  - A place cannot be built, tested or previewed without the whole root.
- **Navigation is hand-rolled.**
  - `Place` (`model/place.dart`) is parsed from and printed to a path.
  - `_StudioState` holds the current place and pushes history entries with
    `SystemNavigator.routeInformationUpdated` and `selectMultiEntryHistory`.
  - It works, but each new shape costs code in the root: a selection inside a
    place, a sheet with its own URL, a nested route, a tab bar keeping each
    tab's stack.
- **Screens of 1,700–2,200 lines.** `floor_screen.dart`, `transcript.dart` and
  `thread_screen.dart` each build their layout in long `build` methods with
  inline helpers.

The model lane is in good shape and stays as it is. It has about 99
`ChangeNotifier` models and stores, the shape Flutter's architecture guide
recommends: a view model per screen over a repository the client lane fills.

## 2. The scope

**A1. `StudioScope`.** One `InheritedWidget` above the router carries the app's
services. A place reads what it needs with `StudioScope.of(context)` instead of
taking a parameter.

The about 50 factories are grouped into a handful of typed service objects,
each a plain Dart class in `model/` or `ui/`:

| Service | Holds today's |
|---|---|
| `FleetServices` | `store`, `threadStore`, `subagentStore`, `childThreadFor`, `deleteSessionFor`, `parkedTranscriptFor`, `shareFor`, `inspectorFor` |
| `FactoryServices` | `factory`, `queueFor`, `drainFor`, `observeDrain`, `pauseRunningWork`, `drainUpdates`, `handoffFor`, `draftsFor`, `planHandoffFor`, `sourceHandoffFor`, `backlogFor` |
| `AttentionServices` | `inbox`, `pulls`, `signals`, `plans`, `answerRunFor`, `runFor` |
| `ComposeServices` | `composerFor`, `newWorkFor`, `newProjectFor`, `memory` |
| `MarshalServices` | `marshalFor`, `canAskMarshal`, `canApproveMarshal`, `marshalAccessFor`, `rosterFor`, `ownerFor` |
| `PlaceServices` | `projectFor`, `automationsFor`, `libraryFor`, `settingsFor`, `read`, `readAudit`, `readAuditRecords`, `readUsage`, `onOpenAuditFor` |
| `Preferences` | `readPreference`, `writePreference`, `density` |

A service a host does not offer stays nullable. Its place still draws
*planned* (design system §7), as today.

`lib/main.dart` builds the services once and passes them to
`StudioScope`. The scope does not rebuild its dependants when a store changes:
places listen to their own stores with `ListenableBuilder`, as they do now.

**A2. Tests and the gallery build places directly.** A test wraps the place it
is testing in a `StudioScope` built from fakes (`test/support/scope.dart`),
instead of constructing `Studio`. `screens.dart` registers places this way.

## 3. Routing

**A3. Adopt `go_router`.** It earns its place:

- **Nested routes**, so a selected item is part of the URL under its list
  (`/now/<host>/<id>`), and the list and the pane share it.
- **`StatefulShellRoute`**, which keeps one navigator stack per branch. That
  gives the phone's tab bar, where each tab keeps its stack, and the desktop
  sidebar from the same route tree.
- **Redirects**, as pure functions, for the legacy routes (D4).
- **The browser's back and forward, and deep links on every platform**,
  without hand-written `SystemNavigator` calls.
- **Path URLs on the web.** The Studio is served at `/` (AGENTS.md), so
  `usePathUrlStrategy` replaces any hash.

It is a Flutter-team package (`flutter.dev` publisher), and its own
dependencies are small first-party ones (`collection`, `logging`, `meta`,
`flutter_web_plugins`).

### 3.1 The tree

```
StatefulShellRoute  (builds Shell: sidebar on wide, tab bar on narrow)
├─ /now                     NowPlace
│   └─ /now/:host/:id       NowPlace with the selection (pane on wide, item page on narrow)
│   └─ /now/triage          TriageDeck   (?at=<host>/<id>)
├─ /work                    WorkPlace    (?view=list|timeline|queue)
│   └─ /work/:host/:id      WorkItemPage (wide: pane beside the list; narrow: full page)
├─ /pulls                   PullsPlace
├─ /conversation…, /thread… ThreadPlace  (today's paths, unchanged)
└─ more                     MorePlace (phone only: Marshal, Library, Automations, Settings, hosts)
/marshal…, /project/:id, /run/…, /automations, /library, /settings…  (unchanged paths)
```

On wide windows, `/now/:host/:id` renders the list with the pane. On narrow
windows, it renders the item page above the list. The route is the same; the
shell chooses by width. So a link shared from a phone opens correctly on a
desktop, and the other way round.

### 3.2 Where it lives

The router config is `lib/src/ui/routing/`: `router.dart`, `routes.dart` and
`redirects.dart`. It is the only code that imports `package:go_router`.
`boundary_test.dart` gains that rule: `go_router` is allowed in `ui/routing/`
only, and nowhere in `model/` or `client/`.

`Place` stays in `model/` as the parsed shape of a location, so models can
name a destination without importing the router. `routes.dart` maps between
`Place` and paths. `Place`'s existing parse and print tests become the
redirect tests' fixtures.

### 3.3 Links that must keep working

**A4.** Every path `parsePlace` (`model/place.dart`) accepts today gets a
router test asserting the place it lands on. That covers `/`, `/floor`,
`/overview`, `/inbox`, `/conversation/…`, `/thread/…`, `/marshal/…`, `/run/…`,
`/project/…` and the legacy `#runs/<id>` hash. Each redirect added by D4 gets
one too, and `test/model/place_test.dart` keeps the parse and print cases. A
path that stops resolving fails the suite. (`route-parity.md` and its test pair
the bridge's HTTP routes with `BridgeClient`; they are not page URLs and do not
change here.)

## 4. Feature folders

**A5.** Each place gets its own folder under `lib/src/ui/`, holding its screen
and its private widgets. `shell/` keeps only the shell: the sidebar, the tab
bar, window chrome, and keys.

```
ui/
  routing/        router, routes, redirects
  shell/          Shell (sidebar | tab bar), keys, window host
  now/            NowPlace, groups, the detail pane's placement
  work/           WorkPlace (the Floor's list, Timeline, Queue)
  item/           WorkItemPage, the Why block, plan, agents, property column
  triage/         TriageDeck and its cards
  thread/ inspector/ pulls/ marshal/ project/ settings/ …   (as today)
  kit/            the design system's components (design.md §9.3)
```

**A6. Size limits.**
- A screen file stays under about 800 lines.
- A `build` method stays under about 80 lines.
- Repeated or nameable parts become private widget classes, never
  `Widget _buildX()` methods, so each one rebuilds on its own and appears in
  the inspector by name.

These are review rules, not tests.

## 5. State inside places

The models stay, and the pattern stays: a place owns its view model and
listens to it with `ListenableBuilder`. Three additions:

- **Selection lives in the URL** (`/now/:host/:id`). It is not a field in
  `_StudioState`, so restoring after a reload is free.
- **Each list remembers its scroll position** with a `PageStorageKey`, per
  branch, so going back to a list keeps your place (design.md acceptance 3).
- **Optimistic answers** keep today's rule: *sending* until the stream stops
  reporting the ask. The Inbox's answer state moves into `AttentionServices`,
  so Now, its detail pane and the Triage deck share one state per ask. An
  answer sent from one shows in the others.

## 6. Migration

Each step is one pull request that leaves `main` working, with the suite
(`flutter analyze`, `flutter test`, goldens on Linux) green.

1. **Scope.** Add `StudioScope` and the service classes. `main.dart` builds
   them, and `Studio` reads from the scope while keeping its parameters as
   deprecated pass-throughs. No visual change.
2. **Router, same places.**
   - Introduce `go_router` with the current places mapped one-to-one.
   - Delete the `SystemNavigator` history code from `_StudioState`.
   - Add the A4 route tests.
   - No visual change.
3. **Split the shell.** Move each place out of `shell.dart` into its folder,
   one place per pull request, reading the scope instead of parameters. Then
   delete `Studio`'s parameters.
4. **New places.** From here the product phases (R2 onward) add `now/`,
   `item/`, `triage/` and the redirects. Each new screen is registered in
   `screens.dart` with fixtures for every §7 state, and checked with
   `scripts/ui-shots.sh` at 1440 and 390 px.

Steps 1–3 are phase R1 and can run in parallel with R0, the design-system
changes. They change no pixel, so the goldens are their check.

## 7. Risks

- **Web history semantics.** `go_router` pushes a history entry on `go` and
  replaces on `replace`. The current code chooses carefully when to add an
  entry; for example, an answered ask's selection moving on must not add one.
  Each such call site in `_StudioState` (search `routeInformationUpdated`)
  keeps its push-or-replace choice in step 2, and each gets a test.
- **The tray.** The tray screen (`daemon/` and `menu/`) is not routed and stays
  outside the router.
- **The gallery.** `gallery_main.dart` builds specimens directly and does not
  need the router. Places in the gallery get the A2 scope.

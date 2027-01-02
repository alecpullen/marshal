# R1 — Structure: a scope, a router, and a shell in pieces

**Goal.** By the end, three things hold:
- The Studio's services reach the screens through one `StudioScope`.
- Its places are routed by `go_router`.
- `shell.dart` is split into one folder per place.

Nothing looks different. Every link that works today still works.

**Non-goals.**
- No new place.
- No change to any model's behaviour, and no new bridge route.
- No pixel change: this plan is checked by comparing renders byte for byte.

**Assumptions.** Written against `origin/main` `f7444ecb0`:
- `app/lib/src/ui/shell/shell.dart` is 8,125 lines.
- `class Studio` is at line 1000. Its constructor takes 50 named
  parameters, from `store` to `writePreference`.
- `_StudioState` is at 1347.
- `lib/main.dart` builds `Studio(` at line 365.
- `SystemNavigator.routeInformationUpdated` is called at shell.dart 2026 and
  2819, and `selectMultiEntryHistory` at 1990.
- `EmberApp` (`kit/ember_app.dart`) wraps a `MaterialApp(home:)`.

**Base:** `main`. **Spec:** [`../architecture.md`](../architecture.md) §1–§6.

## The no-change check (used by every task)

Before task 1, render every registered screen on the base commit:

```bash
UI_SHOTS_DIR=/tmp/r1-before UI_SHOTS_WIDTHS=1440,390 UI_SHOTS_CASES=all \
  scripts/ui-shots.sh
```

Render a second time into `/tmp/r1-before-2` and compare the two runs the
same way as below. A file that differs between two runs of the same commit
is not stable. List those files in task 1's report and leave them out of
every later comparison.

At the end of each task, render to `/tmp/r1-after` the same way, then run:

```bash
diff <(cd /tmp/r1-before && sha256sum *.png) <(cd /tmp/r1-after && sha256sum *.png)
```

Nothing should differ. If a file does differ, open both copies with
`image.view`, find what moved, and fix it before you commit. A diff that is
expected (there should be none) goes in the commit message with the reason.

## Contracts

```dart
// lib/src/ui/scope/studio_scope.dart

/// Everything a place needs from outside the UI. Built once in main.dart,
/// and with fakes in tests. architecture.md §1 maps each of Studio's old
/// parameters onto one of these.
class StudioServices {
  const StudioServices({required this.fleet, required this.factory,
      required this.attention, required this.compose, required this.marshal,
      required this.places, required this.preferences});
  final FleetServices fleet;
  final FactoryServices factory;
  final AttentionServices attention;
  final ComposeServices compose;
  final MarshalServices marshal;
  final PlaceServices places;
  final Preferences preferences;
}

class StudioScope extends InheritedWidget {
  const StudioScope({super.key, required this.services, required super.child});
  final StudioServices services;
  static StudioServices of(BuildContext context);
  @override
  bool updateShouldNotify(StudioScope old) => old.services != services;
}

// Each *Services class is a plain immutable holder of the callbacks and
// stores Studio takes today. Its fields keep their old names and types
// (e.g. FactoryServices.queueFor, .drainFor, .observeDrain, .runFor ...).
// Nothing is renamed in R1.

// lib/src/ui/routing/routes.dart
String locationOf(Place place); // == formatPlace(place)
Place placeOf(Uri uri);          // == parsePlace(uri.path + '#' + fragment)

// lib/src/ui/routing/router.dart
GoRouter studioRouter({required Place initial,
    required Widget Function(BuildContext, Place) buildPlace});

// kit/ember_app.dart
EmberApp.router({Key? key, required RouterConfig<Object> routerConfig,
    Brightness? brightness, String title = 'Marshal'});
```

## Task 1: The service objects and `StudioScope`

**Goal.** The seven service classes and `StudioScope` exist. `main.dart` and
the test support build them. `Studio` still takes its 50 parameters.

**Files.** `app/lib/src/ui/scope/studio_scope.dart` (new),
`app/lib/src/ui/scope/services.dart` (new), `app/test/support/fake_services.dart`
(new), `app/test/ui/scope/studio_scope_test.dart` (new).

**Steps.**
1. In `services.dart`, declare `FleetServices`, `FactoryServices`,
   `AttentionServices`, `ComposeServices`, `MarshalServices`, `PlaceServices`
   and `Preferences`.
   - Each one has `final` fields, copied with the same name, type and
     nullability from `Studio`'s fields.
   - Use the grouping in `architecture.md` §1's table. A parameter the
     table does not name goes in `PlaceServices`.
   - Every one of the 50 parameters appears exactly once.
2. In `studio_scope.dart`, declare `StudioServices` and `StudioScope` as in
   Contracts. `of` asserts when no scope is found, with the message "No
   StudioScope above this widget".
3. In `fake_services.dart`, write `StudioServices fakeServices({...})`. Every
   field defaults to null or to the inert value the screens registry uses
   today.

**Tests.** `studio_scope_test.dart`: *of returns the nearest services*; *of
without a scope asserts*; *every Studio parameter is in exactly one service*.
The last one reads `shell.dart` and `services.dart` as text, and compares
the parameter names in `Studio({...})` with the field names in
`services.dart`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/scope/`.

## Task 2: `Studio` reads the scope

**Goal.** `Studio` takes `services` (and `initialPlace`, `startPage`) instead
of 50 parameters, and its body reads `widget.services.<group>.<name>`.

**Files.** `app/lib/src/ui/shell/shell.dart`, `app/lib/main.dart`,
`app/test/support/screens.dart`, and every test that constructs `Studio(`.
List them with `grep -rln 'Studio(' app/test`.

**Steps.**
1. In `shell.dart`, change `Studio`'s constructor to
   `Studio({super.key, required this.services, required this.initialPlace, this.startPage})`.
   - Replace each `widget.<name>` in `_StudioState` with
     `widget.services.<group>.<name>`.
   - Wrap `_StudioState.build`'s result in
     `StudioScope(services: widget.services, child: …)`.
2. In `main.dart`, build the `StudioServices` from the values it passes
   today, and pass it.
3. In the tests, replace each `Studio(...)` with
   `Studio(services: fakeServices(<the same named values>), initialPlace: …)`.

This task is mechanical and spans `lib/` and `test/`. It is the one place
this plan allows that.

**Verify.** `flutter analyze && flutter test`. Then run the no-change check.

## Task 3: `go_router` and the routing folder

**Goal.** The package is added, routes map to places, and only `ui/routing/`
may import it.

**Files.** `app/pubspec.yaml`, `app/pubspec.lock`,
`app/lib/src/ui/routing/routes.dart`, `app/lib/src/ui/routing/router.dart`,
`app/lib/src/ui/routing/redirects.dart`, `app/test/boundary_test.dart`,
`app/test/ui/routing/routes_test.dart`.

**Steps.**
1. Run `flutter pub add go_router`, then `flutter pub get`.
2. In `routes.dart`, `locationOf` and `placeOf` call `formatPlace` and
   `parsePlace`.
3. In `router.dart`, `studioRouter` returns a `GoRouter`:
   - `initialLocation: locationOf(initial)`;
   - one catch-all `GoRoute(path: '/:rest(.*)')`;
   - its builder calls `buildPlace(context, placeOf(state.uri))`.

   The fine-grained tree of `architecture.md` §3.1 comes in R2 and R5. Here,
   one route keeps every place exactly as it is.
4. `redirects.dart` holds `String? legacyRedirect(Uri uri)`, which returns
   null for now. R2 fills it.
5. In `boundary_test.dart`, add *go_router only in ui/routing*. It scans
   `lib/` for `package:go_router` and allows it only under
   `lib/src/ui/routing/`.

**Tests.** `routes_test.dart` has one test per path `place_test.dart`
covers. Each asserts `placeOf(Uri.parse(locationOf(p))) == p` for its place.
Copy the cases from `test/model/place_test.dart`, and add `/`,
`/floor/<host>/<id>` and the `#runs/<id>` hash.

**Verify.** `flutter test test/boundary_test.dart test/ui/routing/`.

## Task 4: The app runs on the router

**Goal.** `main.dart` starts `EmberApp.router`. The place comes from the
URL, and the hand-written `SystemNavigator` calls are gone.

**Files.** `kit/ember_app.dart`, `app/lib/main.dart`,
`app/lib/src/ui/shell/shell.dart`, `app/lib/src/ui/routing/router.dart`,
`app/test/ui/shell_test.dart`, `app/test/ui/routing/router_test.dart` (new).

**Steps.**
1. Add `EmberApp.router`, which uses `MaterialApp.router(routerConfig:)` with
   the same theme and builder as `EmberApp`.
2. In `main.dart`:
   - call `usePathUrlStrategy()` from
     `package:flutter_web_plugins/url_strategy.dart` before `runApp`. It
     does nothing off the web, so it needs no platform split;
   - build `studioRouter(initial: …, buildPlace: (context, place) => Studio(services: …, initialPlace: place))`;
   - run `EmberApp.router`.
3. In `_StudioState`, there are two `SystemNavigator.routeInformationUpdated`
   calls (search for them):
   - Replace the one that pushes with `GoRouter.of(context).go(locationOf(place))`.
   - Replace the one that replaces with
     `GoRouter.of(context).replace(locationOf(place))`.
   - Keep the push-or-replace choice each call site makes today.

   Delete the `selectMultiEntryHistory` call, because the router owns the
   history. `_StudioState` follows the place it is given in
   `didUpdateWidget`, and no longer keeps its own copy as the source of
   truth.
4. Replace the `shell.dart` import of `flutter/services.dart` with whatever
   remains in use.

**Tests.** `router_test.dart`:
- *every place opens from its URL* pumps the router at each path from
  task 3's list, and finds the place's title.
- *back returns to the previous place* opens the Floor, then a work item,
  then pops.
- *an unknown path opens the start page*.

**Verify.** `flutter test`, then the no-change check.

## Tasks 5–9: `shell.dart` in folders (move only)

Each task moves code verbatim into a new file and adds the imports it needs.
Nothing is rewritten. Each task ends with `flutter analyze`, `flutter test`,
and the no-change check.

| Task | Moves | To |
|---|---|---|
| 5 | `_desktop`, `_sidebar`, `_appBar`, `_noticeLine` and the classes they alone use | `ui/shell/frame.dart` |
| 6 | `_buildFloor` and the Floor wiring around it; the method that builds `WorkItemScreen(` (with its `WorkItemView.of` and callbacks) as `WorkItemPlace` | `ui/places/work_place.dart`, `ui/places/work_item_place.dart` |
| 7 | `_marshal` and its helpers | `ui/places/marshal_place.dart` |
| 8 | `_conversation`, `_composer`, `_sidePanel` and `_inspector` | `ui/places/thread_place.dart` |
| 9 | `_typedPlace`, `_typedContent`, `_missing` and `_refusal` | `ui/places/place_content.dart` |

Each moved method becomes a `StatelessWidget` that reads `StudioScope.of`.
The services come from there, not as arguments. When a method reads
`_StudioState` fields, it receives them as constructor arguments (name each
one), and `_StudioState` passes them. `shell.dart` should end under 2,000
lines. Record its line count in task 9's commit message.

**Tests.** No new tests: these tasks change no behaviour. Existing tests
that import `shell.dart` for a moved class switch to the new file.

## Task 10: Final verification

```bash
cd app && dart format --set-exit-if-changed lib test && flutter analyze && flutter test
```

Run the no-change check one last time. Then open the web build
(`flutter build web --wasm --base-href / --no-web-resources-cdn --output ../share/marshal/studio`
then `scripts/dev-daemon.sh --studio`). By hand or with a browser tool,
confirm that:
- `/floor`, `/overview` and a `/conversation/…` link each open;
- the browser's back button returns;
- reloading keeps the place.

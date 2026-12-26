# The tray menu shows what needs you, usage and work: plan

**Goal:** the menu-bar item's menu says what needs the person, how much of each
provider is left and what is running, in an app that runs Marshal and in one
that connects to it elsewhere, and a click in it always lands.
**Spec:** [docs/tray-menu/feature-spec.md](../feature-spec.md)
**Factory key:** tray-menu
**Needs:** nothing.
**Base commit:** `21c94102b` (origin/main).

**Non-goals:** the Inference panel under the icon; answering or merging from the
menu; notifications; any change under `web/`, `cmd/` or `internal/`; any new
route or contract type.

**Assumptions**

- `tray_manager` 0.5.3 is the pinned plugin. Its `MenuItem.submenu`,
  `trayManager.setTitle` and the submenu click path work on macOS and Linux.
  `MenuItem.id` is a plain mutable `int`, and a click is looked up by that id
  in the menu that was set last, submenus included.
- `model/` may import only `package:flutter/foundation.dart` from Flutter
  (`app/test/boundary_test.dart`). `menu/` may import `model/`.
- `app/test/menu_model_test.dart` and `app/test/menu_connect_test.dart` hold
  the present layout. Task 3 changes the cases that name it.

## Contracts

`app/lib/src/model/now_data.dart` (new):

```dart
/// The factory's items and their statuses as Now draws them, over every host
/// [store] knows. The shell's Now badge and the tray's menu both read this, so
/// they never count different things. An absent [factory] is no items.
({FloorModel floor, Map<(String, String), FactoryItemStatus> statuses})
nowDataOf({
  required FleetStore store,
  required InboxModel inbox,
  FactoryStore? factory,
  int readyPulls = 0,
});
```

`app/lib/src/model/inference_model.dart` (one function moved out of
`InferenceProvider.notes`, whose output does not change):

```dart
/// "Purchased $4.20", or null for a balance that is as good as zero.
String? balanceWords(UsageBalance balance);
```

`app/lib/src/model/tray_glance.dart` (new; imports foundation and `model/`
only):

```dart
/// How many of what needs a person the menu lists before "N more…".
const trayNeedsShown = 10;

/// One thing that needs a person: its line and the place it opens.
@immutable
class TrayNeed {
  const TrayNeed({
    required this.host,
    required this.id,
    required this.label,
    required this.place,
  });
  final String host;
  final String id;
  final String label;
  final Place place;
}

/// One provider in use on one host, already worded.
@immutable
class TrayProviderLine {
  const TrayProviderLine({
    required this.id,
    required this.label,
    this.details = const [],
    this.full,
  });
  final String id;

  /// "OpenCode Go: 43% of the week, 4 working".
  final String label;

  /// The disabled lines it opens to.
  final List<String> details;

  /// What the icon says while it is at its limit ("Claude back 04:36"), or
  /// null when it is not.
  final String? full;
}

/// One host as the menu shows it.
@immutable
class TrayHostGlance {
  const TrayHostGlance({
    required this.name,
    required this.connected,
    required this.state,
    this.needs = const [],
    this.working = 0,
    this.waiting = 0,
    this.paused,
    this.providers = const [],
  });
  final String name;
  final bool connected;

  /// The reach in words: "connected", "stale", "unreachable", "signed out".
  final String state;
  final List<TrayNeed> needs;
  final int working;
  final int waiting;

  /// Whether the factory is paused; null when that is not known, or the host
  /// is not connected, and then no pause is offered.
  final bool? paused;

  /// Empty for a host that is not connected.
  final List<TrayProviderLine> providers;
}

/// A host as the caller knows it. A record, so `model/` needs nothing of
/// `menu/`.
typedef TrayHostState = ({String name, bool connected, String state});

/// Every host's glance, in [hosts]' order. [groups] is `nowGroups`' answer;
/// [orders] and [statuses] are what it was built from, for the queued count.
/// An entry on a host that [hosts] does not name is left out.
List<TrayHostGlance> trayGlances({
  required List<TrayHostState> hosts,
  required List<NowGroup> groups,
  required List<FloorOrderSummary> orders,
  required Map<(String, String), FactoryItemStatus> statuses,
  required List<InferenceProvider> Function(String host) providersOn,
  required FactoryHealth? Function(String host) healthOf,
  required DateTime now,
});

/// One provider's line and details (spec M3).
TrayProviderLine trayProviderLine(InferenceProvider provider, DateTime now);

/// When something resets (spec M4): "at 04:36", "Monday 11:00", "26 January".
/// [bare] drops the "at" of a clock time, for the words beside the icon.
String trayWhen(DateTime at, DateTime now, {bool bare = false});

/// [text] cut to [max] characters, the last one an ellipsis when it was cut.
String trayCut(String text, int max);
```

`app/lib/src/menu/model.dart` (changed):

```dart
/// TrayItem is one row. A row with [children] opens to them and is never
/// itself an action. Equal when every field is.
@immutable
class TrayItem {
  const TrayItem({
    required this.id,
    required this.label,
    this.enabled = true,
    this.checkbox = false,
    this.checked = false,
    this.children = const [],
    this.place,
  });
  final String id;
  final String label;
  final bool enabled;
  final bool checkbox;
  final bool checked;

  /// [TrayItem]s and [TraySeparator]s.
  final List<Object> children;

  /// Where in the Studio a click opens, or null for a row that is a command
  /// or a fact.
  final Place? place;
}

/// Two menus are equal when they would be drawn the same.
@immutable
class TrayMenu {
  const TrayMenu({
    required this.title,
    required this.entries,
    this.iconText = '',
  });
  final String title;
  final List<Object> entries;

  /// The words beside the icon; empty for none (spec M10).
  final String iconText;

  /// The entry with this id, at any depth, or null when there is none.
  TrayItem? item(String id);
}

/// The rows both modes share: what needs the person, what runs, the providers
/// and *Open Inference…*, ending without a separator (spec M1, M2, M3, M5, M9).
/// Empty for no hosts.
List<Object> glanceEntries(List<TrayHostGlance> glances);

/// *Pause factory* or *Resume factory* for each host that can be asked, and
/// under them the disabled [failure] line when there is one (spec M6).
List<TrayItem> pauseEntries(List<TrayHostGlance> glances, {String? failure});

/// The first full provider's words, in menu order, or empty (spec M10).
String trayIconText(List<TrayHostGlance> glances);

TrayMenu connectMenuFor({
  required List<TrayHostLine> hosts,
  required bool launchAtLogin,
  String? failure,
  List<TrayHostGlance> glances = const [],
  String? pauseFailure,
});

TrayMenu menuFor({
  required String appVersion,
  required bool logExists,
  required bool launchAtLogin,
  DaemonStatus? status,
  String? failure,
  bool marshalMissing = false,
  bool appImage = false,
  List<TrayHostGlance> glances = const [],
  String? pauseFailure,
});
```

`app/lib/src/menu/desktop.dart` (changed): `startTray` and `TrayApp` each gain
three optional named parameters. `app/lib/src/menu/desktop_stub.dart`'s
`startTray` gains the same three, typed `List<Object> Function()?`,
`void Function(Never place)?` and `Future<void> Function(String, bool)?`.

```dart
/// What the app holds about each host, read on every poll. It is the app's own
/// read: the tray opens no socket for it.
final List<TrayHostGlance> Function()? glances;

/// Opens a place in the Studio's window; the tray shows the window first.
final void Function(Place place)? openPlace;

/// Pauses or resumes a host's factory. It throws the reason when refused.
final Future<void> Function(String host, bool paused)? setPaused;
```

`app/lib/main.dart` (new function):

```dart
/// Every host as the tray's menu shows it, from what the Studio already holds.
List<TrayHostGlance> trayGlancesOf({
  required HostRegistry hosts,
  required FleetStore store,
  required InboxModel inbox,
  required FactoryStore factory,
  required InferenceModel inference,
});
```

## Task 1: The words the menu shows

**Goal:** `trayGlances` turns what the Studio holds into finished lines, and the
shell and the tray count Now's groups from one function.

**Files:** new `app/lib/src/model/now_data.dart`,
`app/lib/src/model/tray_glance.dart`, `app/test/model/tray_glance_test.dart`;
changed `app/lib/src/model/inference_model.dart`,
`app/lib/src/ui/shell/shell.dart`.

**Steps**

1. Move the body of `_nowData()` in `app/lib/src/ui/shell/shell.dart` into
   `nowDataOf`, reading its arguments where it read `widget.services`. Keep
   `_nowData()` as a one-line call that passes
   `widget.services.fleet.store`, `widget.services.attention.inbox`,
   `widget.services.factory.factory` and
   `widget.services.attention.pulls?.readyCount ?? 0`.
2. Move the balance wording inside `InferenceProvider.notes` (the loop over
   `balances`) into `balanceWords`, and call it there.
3. Write `trayCut` and `trayWhen`. `trayWhen` works in local time: under 24
   hours ahead, or already past, is `at HH:mm` (`HH:mm` when `bare`); under
   seven days is the weekday's full name and `HH:mm` (the name alone when
   `bare`); later is the day and the month's full name. Two digits for hours
   and minutes.
4. Write `trayProviderLine`. The headline takes the first case of spec M3 that
   applies: `provider.atLimit`; `lanes > 0`; `fullest != null`; `working > 0`;
   none. Busy lanes are `working` capped at `lanes`; slower is what is over.
   The percentage is `(used.clamp(0.0, 1.0) * 100).round()`. The window's label
   is lower-cased after "of the" in the headline and has its first letter
   capitalised in a detail. Details come in this order: windows, lanes,
   balances through `balanceWords`, "N working" when not zero, "Read at HH:mm"
   when `observedAt` is over `planUsageStaleAfter` before `now`, "The last read
   failed" when `error` is not empty. `full` is `<name> back <trayWhen bare>`
   when `atLimit` and `backAt` is known, `<name> full` when it is not known,
   and null otherwise.
5. Write `trayGlances`. For each host: `needs` are the entries of the groups
   `needsYou`, `stopped` and `ready`, in that order, whose `host` is this one.
   A need's label is `trayCut(title, 48)`, a colon and the reason: "stopped",
   "ready to merge", or `trayCut(sentence, 40)` without its final full stop. An
   empty sentence leaves out the colon too. Its place is
   `Place.now(host: entry.host, id: entry.id)`. `working` is the `running`
   group's count for the host. `waiting` counts the host's `orders` for which
   `floorWaitGroupOf(order, status: statuses[(order.host, order.item.id)], now:
   now)` is `FloorWaitGroup.queued`. A connected host's `paused` is
   `healthOf(name)?.pause?.paused ?? false` when its health is known, and null
   when it is not; its providers are `providersOn(name)` filtered by `inUse`. A
   host that is not connected keeps its needs and has no providers, no counts
   and a null `paused`.

**Tests** in `app/test/model/tray_glance_test.dart`; take items and orders from
`app/test/model/now_model_test.dart`'s helpers and `support.dart`, and build
`InferenceProvider` directly:

- `a provider with windows names its fullest one and its turns`: windows .09,
  .43 and .03, four working, gives "OpenCode Go: 43% of the week, 4 working".
- `an unmetered provider names its lanes and what runs slower`: two lanes, five
  working gives "Openscale: 2 of 2 lanes, 3 slower"; one working gives "1 of 2
  lanes" with nothing about slower.
- `a full provider says when it is back`: gives "full, back Monday 11:00" and
  `full` "Ollama Cloud back Monday"; with no reset it gives "full" and "Ollama
  Cloud full".
- `a provider with no reading says what runs on it`: "2 working", and "nothing
  running" at zero.
- `the details carry every window, the balance and an old reading's time`.
- `when a limit resets reads as a clock, a weekday or a date`: 3 hours, 2 days
  and 30 days ahead, and the first two with `bare`.
- `what needs a person covers needs, stopped and ready, in that order`.
- `a long title and sentence are cut`.
- `a need opens Now on its entry`.
- `queued orders are waiting and running ones are working`.
- `a host with no health offers no pause`: `paused` is null, false once health
  is known, and true with a pause set.
- `a host that is not connected keeps its needs and drops its providers`.
- `an entry on a host the app does not know is left out`.

**Verify**

```bash
cd app && flutter analyze && flutter test test/model/tray_glance_test.dart test/model/inference_model_test.dart test/model/now_model_test.dart test/boundary_test.dart test/ui/shell
```

All pass; the shell's tests show the badge did not change.

**Commit:** `tray-menu: task 1 — The words the menu shows`, trailer
`Plan-step: 1`.

## Task 2: Submenus, words beside the icon, and clicks that land

**Goal:** the menu as data can nest, the renderer draws it, and an item keeps
its number for as long as the app runs.

**Files:** `app/lib/src/menu/model.dart`, `app/lib/src/menu/render.dart`,
`app/test/menu_render_test.dart`, `app/test/menu/render_click_test.dart`.

**Steps**

1. In `model.dart` add `children`, `place` and value equality to `TrayItem`
   (`listEquals` for the children, from `package:flutter/foundation.dart`),
   equality to `TraySeparator`, and `iconText` and equality to `TrayMenu`.
   `TrayMenu.item` searches children depth first.
2. In `render.dart` keep the last menu that was set. `show` returns after
   `_ensureIcon()` when the new menu equals it. Record it only once
   `setContextMenu` has returned, so a refused menu is tried again.
3. Give every plugin item a stable number. The order matters: the number is
   assigned after the item is constructed, because the plugin's constructor
   takes its own.

   ```dart
   /// The numbers the plugin knows items by, kept for the life of the app: a
   /// click in a menu that was open across a rebuild is looked up in the new
   /// one, and the plugin gives every new item a new number of its own.
   final _numbers = <String, int>{};

   MenuItem _numbered(String key, MenuItem item) =>
       item..id = _numbers.putIfAbsent(key, () => 1024 + _numbers.length);
   ```

   An item's key is its `id`; a separator's is `separator:<parent id>:<index>`,
   with an empty parent at the top. Every item is numbered, separators
   included, so a generated number never meets an assigned one.
4. `_item` draws an entry with children as `MenuItem.submenu(key:, label:,
   submenu: Menu(items: …))` with its children drawn the same way, and gives it
   no click handler.
5. After the menu is set, call `trayManager.setTitle(menu.iconText)` when the
   text differs from the last one set; the first empty text is not sent. Catch
   `MissingPluginException` there and carry on, as the tooltip's call does.

**Tests**

In `menu_render_test.dart`:

- `an unchanged menu is not sent again`: two `show` calls with equal menus make
  one `setContextMenu` call, and a changed label makes a second.
- `a menu that was refused is sent again`: the first `setContextMenu` throws,
  and the same menu is sent on the next `show`.
- `an item keeps its number when the menu around it changes`: the number of
  `studio` in the sent arguments is the same after a row is added above it.
- `every number in a menu is different`, with submenus and separators.
- `a row with children is sent as a submenu`.
- `the words beside the icon are set once and cleared`: "Claude full", the same
  again, then empty makes two `setTitle` calls.
- `a platform with no words beside the icon still gets its menu`.

In `render_click_test.dart`:

- `a click in a menu that was open across a rebuild still lands`: show a menu,
  keep the number sent for an item inside a submenu, show a menu with another
  row, then deliver `onTrayMenuItemClick` with the kept number on the
  `tray_manager` channel; `onSelect` receives the item's id.

**Verify**

```bash
cd app && flutter analyze && flutter test test/menu_render_test.dart test/menu test/menu_model_test.dart test/menu_connect_test.dart test/boundary_test.dart
```

**Commit:** `tray-menu: task 2 — Submenus, words beside the icon, and clicks
that land`, trailer `Plan-step: 2`.

## Task 3: The new menu

**Goal:** `menuFor` and `connectMenuFor` return the menu of the spec.

**Files:** `app/lib/src/menu/model.dart`, `app/test/menu_model_test.dart`,
`app/test/menu_connect_test.dart`, new `app/test/menu_glance_test.dart`.

**Steps**

1. Write `glanceEntries`. For no hosts return an empty list. Otherwise:
   - The needs row, id `needs`: "1 thing needs you" or "N things need you" over
     all hosts, with up to `trayNeedsShown` children `need:<host>|<id>` that
     carry the need's place, and past that a last child `needs:more`, "N more…",
     with `Place.now(show: 'needs')`. With several hosts a child's label ends
     with ` (<host>)`. With none the row is disabled, "Nothing needs you".
   - The disabled row `work`, worded by spec M2 over the connected hosts.
   - When a host is connected, or there are several hosts: a separator and the
     providers. One host's providers follow directly. With several, each host
     first has a disabled row `host:<name>`: its name when it is connected,
     otherwise `<name>: <state>`. A provider is `provider:<host>|<id>` with its
     details as disabled children `provider:<host>|<id>:<index>`; one with no
     details is a disabled row.
   - Last the row `inference`, "Open Inference…", with
     `Place(PlaceKind.settings, section: 'inference')`.
2. Write `pauseEntries`: for each host whose `paused` is not null, id
   `pause:<name>` "Pause factory" or `resume:<name>` "Resume factory", with
   ` on <name>` when there are several hosts. A failure is one disabled row
   `pause-failure` under them, and it is shown even when no pause row is.
3. Write `trayIconText`: the first non-null `full` over the hosts' providers.
4. `menuFor` returns, in order: `glanceEntries`; a separator when that was not
   empty; `pauseEntries`; `install` when the service is not installed, or
   `start` when it is installed and stopped, under the present conditions; `studio`;
   `fleet`; the row `marshal`; a separator; `quit`. The row `marshal` is
   labelled by spec M7 and its children are: the present disabled `status` row
   with its text unchanged; a separator; `stop` while the service runs;
   `install` "Update Marshal Daemon…" in an AppImage with the service
   installed; `log`; `login`. `iconText` is `trayIconText(glances)`.
5. `connectMenuFor` returns `glanceEntries`, a separator when that was not
   empty, `pauseEntries`, `studio`, the row `marshal`, a separator and `quit`.
   The row is labelled by spec M8, or "Marshal: status unavailable" when
   `failure` is set and there are no hosts. Its children are the present
   disabled `status` row, the present host rows, with ids changed from
   `host:<name>` to `reach:<name>` because `host:<name>` is now a heading, a
   separator and `login`.
6. Delete the two comments that say *Open Studio* is the first item.

**Tests**

In `menu_model_test.dart`: `Open Studio is the first menu item` becomes `with
nothing known, the menu starts at Open Studio`. The other cases reach their
rows through `TrayMenu.item`, which now finds children, and keep their
assertions. Add:

- `start and install stay in the main menu, stop does not`: checks
  `menu.entries` directly for each of the three states.
- `the last row names the daemon's state in a few words`: one case for each of
  M7's seven labels.

In `menu_connect_test.dart`: read `reach:` where the cases read `host:`, and
drop the assertion that the first entry is `studio`. Add `the last row says
what the app is connected to`, with M8's four labels.

In the new `menu_glance_test.dart`:

- `one host's menu reads as the spec's example`: the labels of every entry, in
  order, are the spec's first block.
- `more than ten needs end in a line that opens Now`: twelve needs give ten
  lines and "2 more…".
- `nothing to do and nothing running say so`.
- `a paused factory says what is still finishing`.
- `several hosts are each named, and an unreachable one has one line`.
- `pause names its host only when there are several`.
- `a host whose pause is not known offers none`.
- `a refused pause is said under the pause row`.
- `the icon names the first full provider, and nothing when none is`.

**Verify**

```bash
cd app && flutter analyze && flutter test test/menu_model_test.dart test/menu_connect_test.dart test/menu_glance_test.dart test/menu_render_test.dart test/menu test/boundary_test.dart
```

**Commit:** `tray-menu: task 3 — The new menu`, trailer `Plan-step: 3`.

## Task 4: The app gives the tray what it knows

**Goal:** the running app shows the new menu, and its rows open and pause what
they name.

**Files:** `app/lib/src/menu/desktop.dart`, `app/lib/src/menu/desktop_stub.dart`,
`app/lib/main.dart`, `app/test/menu_connect_test.dart`,
`app/test/menu_glance_test.dart`, `app/README.md`,
`docs/distribution/d3-tray-app.md`, `AGENTS.md`.

**Steps**

1. Give `TrayApp` and `startTray` the three parameters. In `_show`, read
   `glances` inside a `try`; keep the last good answer in a field and use it
   when the read throws, logging the first of a run of failures with
   `cli.log`. Pass it and `_pauseFailure` to both menu builders. Keep the menu
   last built in `_menu`. The glances are read in both modes; `hosts` is still
   read in connect mode only.
2. In `_select`, before the `switch`: when `_menu?.item(id)?.place` is not
   null, await `window.show()`, call `openPlace` with it and return. An id that
   starts with `pause:` or `resume:` goes to a new method
   `Future<void> _setPaused(String host, bool paused)`, which clears
   `_pauseFailure`, awaits `setPaused`, sets `_pauseFailure` to "Could not
   pause: <reason>" or "Could not resume: <reason>" when it throws, logs that,
   and calls `refresh()` either way. It must not set `_failure`, which would
   make the menu say Marshal's status is unavailable.
3. In `main.dart` write `trayGlancesOf`: hosts from `hosts.hosts`, with
   `connected` true for `HostReach.live` and `state` from
   `TrayHostLine(name:, reach: _trayReach(host.reach)).words`; `nowDataOf` and
   `nowGroups` over the store, inbox and factory with `store.now`;
   `inference.providersOn`; `factory.healthOf`.
4. Pass to `startTray`: `glances: () => trayGlancesOf(…)`, `openPlace:
   sections.openFromNotification`, and `setPaused: (host, paused) => paused ?
   factory.pause(host) : factory.resume(host)`.
5. Documents. In `docs/distribution/d3-tray-app.md` replace the menu block in
   §4 with the spec's first menu block, followed by the text of its M1 to M12
   (the spec itself is not in the repository, so nothing may link to it), and
   add to the boundary rule: "The app also hands it finished lines about each host,
   from what the Studio in the same process holds; the tray opens nothing for
   them." Say the same in one sentence in `app/README.md`'s bullet that starts
   "The tray still learns everything from", and in `AGENTS.md` after "embeds no
   agent-side Go type".

**Tests**

In `menu_glance_test.dart`, over a `TrayApp` with a recording tray and window as
`menu_connect_test.dart` builds them:

- `choosing what needs you shows the window and opens it there`: the window is
  shown before `openPlace` is called, with the need's place.
- `Open Inference opens Settings on its Inference section`.
- `pause and resume ask the host they name`.
- `a refused pause is said in the menu and not as a lost daemon`: the menu has
  `pause-failure`, and the `status` row has no "status unavailable".
- `the next pause clears the last refusal`.
- `a failed read of the app's own state keeps the last menu`.

In `menu_connect_test.dart`:

- `a connect app shows a host's usage and runs no marshal command`.

**Verify**

```bash
cd app && flutter analyze && flutter test test/menu_model_test.dart test/menu_connect_test.dart test/menu_glance_test.dart test/menu_render_test.dart test/menu test/boundary_test.dart
cd app && flutter build web --wasm --web-content-hash --base-href / --no-web-resources-cdn --output "$(mktemp -d)/studio"
```

The web build proves the stub's signature still fits.

**Commit:** `tray-menu: task 4 — The app gives the tray what it knows`, trailer
`Plan-step: 4`.

## Final verification

```bash
cd app && dart format --output=none --set-exit-if-changed lib test
cd app && flutter analyze
cd app && flutter test
scripts/test.sh quick ./web/bridge
```

No golden changes: nothing under `app/lib/src/ui/kit/` is touched.

## Integration note

There is no migration, route or setting. The menu itself cannot be seen by a
test or on the build machine; a person checks it in the next Mac build: open it
on a right click and on a left click, open a provider, choose something that
needs them, pause and resume, and leave the menu open for ten seconds before
clicking. On Linux the same, in a session with AppIndicator support. The menu
in a build older than this one is unchanged.

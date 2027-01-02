import 'place.dart';

/// The phone's five tabs, in the order the tab bar draws them (Studio redesign
/// D15).
enum PhoneTab { now, work, marshal, chats, more }

/// Where a person is in each phone tab: each tab keeps its own stack of places,
/// so switching tabs and coming back finds the page that was left.
///
/// It is told every place the Studio shows ([visit]), whether a tap, a link or
/// Back brought it there, and answers where a tab tap goes and what Back
/// returns to. It holds places only; what is drawn keeps its own state.
class PhoneTabs {
  PhoneTab _current = PhoneTab.now;
  bool _visited = false;

  final Map<PhoneTab, List<Place>> _stacks = {
    for (final tab in PhoneTab.values) tab: [root(tab)],
  };

  /// The tab on screen.
  PhoneTab get current => _current;

  /// The page a tab opens at. Marshal's own page is its list of threads
  /// (marshal-page P5): the bare place is what the rule decides, and is never
  /// put in a stack.
  static Place root(PhoneTab tab) => switch (tab) {
    PhoneTab.now => const Place.now(),
    PhoneTab.work => const Place.floor(),
    PhoneTab.marshal => const Place.threads(),
    PhoneTab.chats => const Place(PlaceKind.chats),
    PhoneTab.more => const Place(PlaceKind.more),
  };

  /// Whether [place] is the Marshal page with nothing open: the bare place, or
  /// the list of threads, which is the tab's own page.
  static bool _marshalHome(Place place) =>
      place.kind == PlaceKind.marshal &&
      place.host == null &&
      place.id == null &&
      place.talk == null &&
      place.draft == null;

  /// What identifies a place's page: two places with the same key are one page
  /// showing something else (a view, a section, a filter), so its state stays.
  ///
  /// Now and Work are one page each whatever is selected: the selection is drawn
  /// over the list by the place itself.
  static Object pageOf(Place place) => switch (place.kind) {
    PlaceKind.thread || PlaceKind.run => (place.kind, place.host, place.id),
    PlaceKind.project => (place.kind, place.host, place.id, place.conversation),
    PlaceKind.overview || PlaceKind.inbox => PlaceKind.now,
    PlaceKind.marshal => (
      place.kind,
      place.host,
      place.id,
      place.talk,
      place.draft != null,
      place.threadList,
    ),
    _ => place.kind,
  };

  /// Whether [place] is one a tab opens at, with nothing pushed on it: the tab
  /// bar is drawn under it.
  static bool isRoot(Place place) => switch (place.kind) {
    PlaceKind.now => place.id == null && !place.showTriage,
    PlaceKind.floor => place.id == null,
    PlaceKind.marshal => _marshalHome(place),
    PlaceKind.overview ||
    PlaceKind.inbox ||
    PlaceKind.chats ||
    PlaceKind.more => true,
    _ => false,
  };

  /// The tab [place] is shown in. A thread, a run or a project is pushed on
  /// whichever tab the person is in; [workItem] sends a thread that opens the
  /// app to Work rather than Agents.
  PhoneTab _tabOf(Place place, {required bool workItem}) =>
      switch (place.kind) {
        PlaceKind.now || PlaceKind.overview || PlaceKind.inbox => PhoneTab.now,
        PlaceKind.floor => PhoneTab.work,
        PlaceKind.marshal => PhoneTab.marshal,
        PlaceKind.chats => PhoneTab.chats,
        PlaceKind.more ||
        PlaceKind.pulls ||
        PlaceKind.library ||
        PlaceKind.automations ||
        PlaceKind.settings => PhoneTab.more,
        PlaceKind.review => _visited ? _current : PhoneTab.now,
        PlaceKind.thread || PlaceKind.run || PlaceKind.project =>
          _visited ? _current : (workItem ? PhoneTab.work : PhoneTab.chats),
      };

  /// Records that [place] is on screen. Visiting the same place again changes
  /// nothing.
  void visit(Place place, {bool workItem = false}) {
    if (_visited && _stacks[_current]!.last == place) return;
    final tab = _tabOf(place, workItem: workItem);
    _visited = true;
    _current = tab;
    final stack = _stacks[tab]!;
    // Marshal's own page is its list, whatever opens there: the bare place
    // never enters a stack.
    if (tab == PhoneTab.marshal && _marshalHome(place)) {
      stack
        ..clear()
        ..add(root(PhoneTab.marshal));
      return;
    }
    // The tab's own root page, whatever it has selected or filtered to.
    if (isRoot(place) && pageOf(place) == pageOf(root(tab))) {
      stack
        ..clear()
        ..add(place);
      return;
    }
    final page = pageOf(place);
    // A page already in the stack is returned to, and what was above it is
    // closed. The root entry of Now and Work shares its page with the
    // selection pushed on it, so it is never replaced.
    for (var i = stack.length - 1; i > 0; i--) {
      if (pageOf(stack[i]) != page) continue;
      stack
        ..removeRange(i, stack.length)
        ..add(place);
      return;
    }
    stack.add(place);
  }

  /// The place Back returns to, or null on a tab's own page.
  Place? get back {
    final stack = _stacks[_current]!;
    // An open worker is closed first: its item is the same page without it.
    if (stack.last.worker != null) return stack.last.withWorker(null);
    return stack.length > 1 ? stack[stack.length - 2] : null;
  }

  /// Where a tap on [tab] goes: the page left there, or the tab's own page when
  /// it is already the tab on screen.
  ///
  /// Marshal's is the bare place when another tab is on screen, so what opens
  /// there is decided then (marshal-page P1 to P5): the last thread if it is
  /// recent, a new thread otherwise. Pressed again while on Marshal it opens
  /// the list.
  Place destination(PhoneTab tab) {
    if (tab == PhoneTab.marshal) {
      return tab == _current ? root(tab) : const Place.marshal();
    }
    return tab == _current ? root(tab) : _stacks[tab]!.last;
  }

  /// The tab and page of every place any stack holds: the pages that keep
  /// their state while another is on screen.
  Set<(PhoneTab, Object)> get pages => {
    for (final entry in _stacks.entries)
      for (final place in entry.value) (entry.key, pageOf(place)),
  };
}

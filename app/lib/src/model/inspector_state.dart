import 'package:flutter/foundation.dart';

import 'place.dart';
import 'thread_ref.dart';

/// The inspector's three widths (f4-inspector.md decision 3).
enum InspectorWidth {
  /// A rail at the right edge: the column is closed, and one control opens
  /// it again.
  collapsed,

  /// The column beside the conversation, `Layout.inspector` wide.
  docked,

  /// The column takes the window, and the conversation narrows to an
  /// outline of step headlines with the composer still at its foot.
  expanded,
}

/// An agent thread's inspector tabs, in order (f4-inspector.md decision 2).
///
/// The set is the thread kind's: F6 adds the work item's and the plan run's,
/// which is why a widget reads the set rather than assuming these five.
enum InspectorTab {
  overview,
  changes,
  files,
  terminal,
  preview,
  inspect,
  plan,
  agents,
  checks,
  pulls,
}

/// The tabs a thread kind shows, in order (f4-inspector.md decision 2, F6
/// decision 6).
///
/// A work item's are its own five: its plan, its workers, its checks, the
/// change on its branch and its pull requests. Every other kind keeps the
/// agent's set, which is what a thread without a work item is.
List<InspectorTab> tabsForThread(ThreadKind kind) => switch (kind) {
  ThreadKind.workItem => const [
    InspectorTab.plan,
    InspectorTab.agents,
    InspectorTab.checks,
    InspectorTab.changes,
    InspectorTab.pulls,
  ],
  ThreadKind.agent || ThreadKind.planRun => const [
    InspectorTab.overview,
    InspectorTab.changes,
    InspectorTab.files,
    InspectorTab.terminal,
    InspectorTab.preview,
    InspectorTab.inspect,
  ],
  ThreadKind.session => const [InspectorTab.overview, InspectorTab.inspect],
};

/// The tab a thread of [kind] opens on (D1): a work item opens on its
/// changes, as it always did, and every other kind on Overview. Overview is
/// only a tab of the agent's and the session's sets.
InspectorTab defaultTabFor(ThreadKind kind) =>
    kind == ThreadKind.workItem ? InspectorTab.changes : InspectorTab.overview;

/// [tab] for a thread of [kind]: [tab] when that kind has it, else the
/// kind's default. A stored or linked tab the kind has not is never shown or
/// written back.
InspectorTab tabForThread(ThreadKind kind, InspectorTab tab) =>
    tabsForThread(kind).contains(tab) ? tab : defaultTabFor(kind);

/// The inspector's view state: how wide it is, which tab is showing, whether
/// that tab is pinned, and the node it is following.
///
/// It is a [ChangeNotifier] and imports nothing from Flutter beyond
/// `foundation.dart`, so its rules are plain unit tests (model/README.md).
/// The width and the tab are part of the [Place], so a link restores them.
class InspectorState extends ChangeNotifier {
  InspectorState({
    this.width = InspectorWidth.docked,
    InspectorTab? tab,
    this.pinned = false,
    this.selectedNode,
    ThreadKind? kind,
  }) : kind = kind,
       tab = tab == null
           ? (kind == null ? InspectorTab.overview : defaultTabFor(kind))
           : (kind == null ? tab : tabForThread(kind, tab));

  /// The state a link names: the width and the tab in [place]'s query.
  ///
  /// [kind] is the thread's kind when the caller knows it: a tab the kind
  /// has not resolves to that kind's default, and a link without a tab opens
  /// on it.
  factory InspectorState.fromPlace(Place place, {ThreadKind? kind}) =>
      InspectorState(
        width: _widthNamed(place.query[linkWidthKey]) ?? InspectorWidth.docked,
        tab: _tabNamed(place.query[linkTabKey]),
        kind: kind,
      );

  /// `w`: the width a link carries.
  static const widthKey = linkWidthKey;

  /// `t`: the tab a link carries.
  static const tabKey = linkTabKey;

  /// How wide the column is.
  InspectorWidth width;

  /// The thread kind this state is for, when known: it chooses the default
  /// tab and keeps a link from carrying a tab the kind has not.
  ThreadKind? kind;

  /// Which tab shows.
  InspectorTab tab;

  /// A pinned tab ignores selection changes: it stays where the operator put
  /// it while the agent works.
  bool pinned;

  /// The node the inspector is following, or null while it follows the live
  /// end.
  String? selectedNode;

  /// Whether it is following the live end.
  bool get live => selectedNode == null;

  /// The next width: collapsed to docked, docked to expanded, expanded back
  /// to collapsed. `⌘\` cycles them.
  void cycleWidth() => setWidth(switch (width) {
    InspectorWidth.collapsed => InspectorWidth.docked,
    InspectorWidth.docked => InspectorWidth.expanded,
    InspectorWidth.expanded => InspectorWidth.collapsed,
  });

  void setWidth(InspectorWidth width) {
    if (this.width == width) return;
    this.width = width;
    notifyListeners();
  }

  void chooseTab(InspectorTab tab) {
    final next = kind == null ? tab : tabForThread(kind!, tab);
    if (this.tab == next) return;
    this.tab = next;
    notifyListeners();
  }

  /// Keeps this state on a tab [kind] has: a tab the kind has not resolves
  /// to that kind's default, while width, pin and selection are kept. The
  /// thread screen calls this with its own kind.
  void normalizeFor(ThreadKind kind, {bool notify = true}) {
    this.kind = kind;
    final next = tabForThread(kind, tab);
    if (next == tab) return;
    tab = next;
    if (notify) notifyListeners();
  }

  /// Follows [nodeId], switching to Inspect. A pinned tab ignores this.
  ///
  /// Null is [backToLive]: selecting nothing means following the agent again.
  void select(String? nodeId) {
    if (pinned) return;
    if (nodeId == null) {
      backToLive();
      return;
    }
    final next = kind == null
        ? InspectorTab.inspect
        : tabForThread(kind!, InspectorTab.inspect);
    if (selectedNode == nodeId && tab == next) return;
    selectedNode = nodeId;
    tab = next;
    notifyListeners();
  }

  /// Follows the live end again: no node selected, the tab unchanged.
  void backToLive() {
    if (selectedNode == null) return;
    selectedNode = null;
    notifyListeners();
  }

  void togglePinned() {
    pinned = !pinned;
    notifyListeners();
  }

  /// [place] with this state's width and tab in its query: what a link
  /// carries, and what [InspectorState.fromPlace] reads back.
  ///
  /// [kind] is the thread's kind when the caller knows it, else the kind the
  /// state was opened for; a tab the kind has not is written as that kind's
  /// default rather than as a tab the thread cannot show.
  Place applyTo(Place place, {ThreadKind? kind}) {
    final threadKind = kind ?? this.kind;
    final resolved = threadKind == null ? tab : tabForThread(threadKind, tab);
    return place.withQuery({
      linkWidthKey: width.name,
      linkTabKey: resolved.name,
    });
  }

  static InspectorWidth? _widthNamed(String? wire) {
    for (final width in InspectorWidth.values) {
      if (width.name == wire) return width;
    }
    return null;
  }

  static InspectorTab? _tabNamed(String? wire) {
    for (final tab in InspectorTab.values) {
      if (tab.name == wire) return tab;
    }
    return null;
  }
}

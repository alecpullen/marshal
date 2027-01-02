import 'dart:async';

import 'package:flutter/foundation.dart'
    show TargetPlatform, defaultTargetPlatform, kIsWeb, setEquals;
import 'package:flutter/services.dart' show Clipboard, ClipboardData;

import '../thread/link_scope.dart';
import '../../model/age.dart';
import '../../model/backlog_model.dart';
import '../../model/project_friction_model.dart';
import '../../model/project_recall_model.dart';
import '../../model/child_thread_model.dart';
import '../../model/drafts_model.dart';
import '../../model/factory_priority.dart';
import '../../model/factory_store.dart';
import '../../model/factory_usage_model.dart' show formatUsageMicroUSD;
import '../../model/floor_list_model.dart';
import '../../model/floor_model.dart';
import '../../model/floor_seen_model.dart' show snapshotOf;
import '../../model/floor_timeline_model.dart';
import '../../model/handoff_model.dart';
import '../../model/hosts_model.dart' show HostDrain;
import '../../model/marshal_access_model.dart';
import '../../model/marshal_asks.dart';
import '../../model/marshal_model.dart';
import '../../model/marshal_proposal.dart';
import '../../model/marshal_reference.dart';
import '../../model/new_work_model.dart';
import '../../model/now_data.dart';
import '../../model/now_model.dart'
    show
        FactoryItemStatus,
        NowEntry,
        NowGroupKind,
        nowGroups,
        nowModePreference;
import '../../model/fleet_store.dart';
import '../../model/inspector_state.dart';
import '../../model/nav_model.dart';
import '../../model/overview_model.dart'
    show FleetAudit, FleetUsage, SpendSummary, buildOverview;
import '../../model/phone_tabs.dart';
import '../../model/place.dart';
import '../../model/place_host.dart' show placeHost;
import '../../model/per_host.dart';
import '../../model/plan_handoff_model.dart';
import '../../model/plan_snapshot.dart';
import '../../model/inference_model.dart';
import '../../model/project_model.dart';
import '../../model/remove_project_model.dart';
import '../../model/rack_model.dart' show RackSlot;
import '../../model/queue_model.dart';
import '../../model/route_translation.dart';
import '../../model/selection.dart' show ProjectMemory, SharedPlace;
import '../../model/session_access_model.dart';
import '../../model/signals_store.dart';
import '../../model/pulls_model.dart';
import '../../model/stack_store.dart';
import '../../model/thread_ref.dart' as model;
import '../../model/thread_view_state.dart';
import '../../model/tui_command.dart';
import '../../model/worker_follow.dart';
import '../../model/work_item_model.dart'
    show
        WorkItemView,
        isHistoricalItem,
        retryAgentNames,
        retryModelChoices,
        threadOfItem;
import '../floor/floor_screen.dart';
import '../marshal/talk_page.dart';
import '../floor/worker_page.dart';
import '../factory/approve_together_sheet.dart';
import '../factory/edges_sheet.dart';
import '../factory/handoff_sheet.dart';
import '../factory/hold_sheets.dart';
import '../factory/item_asks.dart' show ItemAsks, WorkItemAskDraft, nowItemAsks;
import '../kit/kit.dart';
import '../now/now_asks.dart' show NowAskDesk;
import '../now/now_place.dart';
import '../palette/palette_entries.dart';
import '../project/project_page.dart';
import '../pulls/fix_control.dart';
import '../pulls/pulls_place.dart';
export '../places/work_place.dart'
    show fleetStateKind, floorStateKind, queueFailureState;
import '../factory/draft_review_screen.dart'
    show DraftReviewSteps, draftReviewTitle;
import '../places/review_place.dart';
import '../places/marshal_place.dart';
import '../places/more_place.dart';
import '../places/place_content.dart';
import '../places/thread_place.dart';
import '../places/work_item_place.dart';
import '../places/work_place.dart';
import '../routing/router.dart';
import '../routing/routes.dart';
import '../scope/studio_scope.dart';
import '../sections/unsaved_guard.dart';
import '../settings/settings_place.dart';
import '../marshal/talk_items.dart';
import '../marshal/talk_list.dart' show talksWaiting;
import '../places/talk_place.dart';
import '../shared/new_menu.dart';
import '../shared/item_link.dart';
import '../shared/phone_back.dart';
import '../new_work/project_composer.dart';
import 'new_project_sheet.dart';
import 'conversations.dart';
import '../inference/inference_button.dart';
import 'bar_fixed.dart';
import 'frame.dart';
import 'host_switcher.dart';
import 'keys.dart';
import 'phone_stage.dart';
import 'placeholder.dart';
import 'place_slide.dart';
import 'search_popover.dart';
import 'sidebar.dart';

/// Builds the handoff review for a plan (F6 decision 8), bound to the frozen
/// capture the review was opened from when the caller has one.
///
/// It names the host, the project and the title rather than a thread, because
/// a plan is handed off from two places: a planning thread, and the new-work
/// dialog's "Work item", which a project page or the Overview can open
/// without any thread of its own.
///
/// It is asynchronous because what the review inherits is the project's own
/// settings, read when the person hands the plan off (F6 decision 12).
typedef HandoffBuilder = Future<HandoffModel> Function(
  String host,
  String project,
  String title,
  String plan,
  String spec, {
  String? agentID,
  PlanSnapshot? snapshot,
  WorkingDraft? draft,
});

/// Builds one project's working drafts on [host] (F6 decision 10): the drafts
/// the composer's menu offers to reopen, and the store a review started from
/// the composer autosaves into.
typedef DraftsBuilder = DraftsModel Function(String host, String project);

/// Builds a planning thread's plan handoff: the plan it starts from, the files
/// it offers and the route that freezes them (external agents plan 5, task 7).
///
/// It is given the thread's newest answer rather than reading a store, so the
/// screen that draws the header and the model it opens cannot disagree about
/// what the agent last said. Null on a host with no factory.
typedef PlanHandoffBuilder = PlanHandoffModel Function(
  String host,
  model.ThreadRef thread,
  String? Function() lastAnswer,
);

/// Builds a per-host place for [host] (spec D1): Automations, Library and
/// Settings each read one bridge, so each is built from the host the
/// switcher's scope resolves to.
typedef HostPlaceBuilder = Widget? Function(
  String host,
  int section,
  StateKind? state,
);

/// One open thread's inspector: the view state the frame animates, what each
/// tab draws, and how to release both.
class ThreadInspector {
  const ThreadInspector({
    required this.state,
    required this.body,
    required this.start,
    this.files,
    this.dispose,
  });

  final InspectorState state;
  final Widget Function(InspectorTab tab) body;

  /// The file paths this thread's Files tab already knows, for the composer's
  /// "@" menu: the mention list reads the same model the tab draws, so a file
  /// a person can see in the inspector is one they can mention. Null on a
  /// build with no file model, which offers no mentions.
  final List<String> Function()? files;

  /// Starts the reads the tab models own. Called once, when the thread place
  /// opens: a tab that draws what its model holds has nothing to draw until
  /// the holder's own read runs.
  final VoidCallback start;

  /// Releases the tab models and the state. Called when the thread place
  /// closes.
  final VoidCallback? dispose;
}

/// Builds a thread's inspector, from the host's client. Null leaves a thread
/// without the panel, which is what every thread had before F9.
typedef InspectorBuilder = ThreadInspector Function(
  String host,
  model.ThreadRef thread,
  int subagentId,
);

/// Builds a subagent's own model for the screen that shows it (agent control,
/// decision 1): the parent's store it reads its state from, and the child's
/// own store its transcript is drawn from. Null leaves a child place drawn as
/// its parent's thread rather than offering a screen that cannot steer.
typedef ChildThreadBuilder = ChildThreadModel Function(
  model.ThreadRef thread,
  int subagentId,
  StackStore parent,
  StackStore child,
);

/// The Studio's frame (design-system.md §4): the sidebar, and the place's
/// content beside it. Below 760 it is a phone app: the content, with the tab
/// bar under a tab's own page (Studio redesign D15).
///
/// It takes data and callbacks and never a store: the same [NavModel] and
/// content make the same shell in a test as on screen (§5).
class Shell extends StatefulWidget {
  const Shell({
    super.key,
    required this.nav,
    required this.hosts,
    required this.place,
    required this.content,
    required this.onSelect,
    this.onReplace,
    this.state,
    this.now,
    this.onRetry,
    this.unsaved,
    this.notice,
    this.automationsFor,
    this.libraryFor,
    this.settingsFor,
    this.signals,
    this.onAddProject,
    this.onNew,
    this.onNewThread,
    this.onNewWorkItem,
    this.onOpenProject,
    this.onLeaveSettings,
    this.onAttachTui,
    this.onDismissNotice,
    this.searchFocus,
    this.initiallyExpanded,
    this.onHostScope,
    this.onNavigation,
    this.subagentStore,
    this.childThreadFor,
    this.inference,
    this.spendToday,
    this.spendTooltip,
    this.workItems = const [],
    this.workers = const [],
    this.onOpenWorkItem,
    this.tabs,
    this.itemPage = false,
    this.needsYou,
    this.missingItem = false,
    this.paletteDesk,
    this.projectFilter,
    this.onProjectFilter,
    this.hostLanes = const {},
    this.onWarm,
  });

  /// Reads a conversation's transcript ahead of its page (spec F5). Null reads
  /// none.
  final Future<void> Function(String host, String sessionId)? onWarm;

  /// Whether Work's address names an item no host holds: a phone then draws the
  /// list with its notice, and keeps the tab bar under it.
  final bool missingItem;

  /// Where the person is in each phone tab. The Studio keeps one so Android's
  /// Back reads the same stacks; a shell handed none keeps its own.
  final PhoneTabs? tabs;

  /// Whether [place] is a work item's page, named by its thread: a phone draws
  /// it over the tabs, with its own actions where the tab bar would be.
  final bool itemPage;

  /// How many entries Now's *Needs you* holds: the phone's badge. Null takes
  /// the sidebar's count.
  final int? needsYou;

  final NavModel nav;
  final List<HostView> hosts;
  final Place place;

  /// What the place draws: the Overview, the Inbox, or a place's promise.
  ///
  /// It is a builder rather than a widget because a place's own controls
  /// leave it too — the Overview's rows, the Inbox's asks — and they must
  /// ask the one guard through the same consultation the sidebar and the
  /// app bar use (design-system.md §9).
  final Widget Function(PlaceNavigation navigation) content;

  /// Opens a place.
  final void Function(Place place) onSelect;

  /// Opens a place in place of the one on screen, with no step in the history:
  /// what the Marshal page does when its bare place resolves to a thread.
  final void Function(Place place)? onReplace;

  /// The fleet's data state, when it is not ready (§7). The sidebar is still
  /// drawn; the content area says what the state is.
  final StateKind? state;

  /// What ages are measured against.
  final DateTime? now;

  /// Reads the fleet again, for the one action a state offers.
  final VoidCallback? onRetry;

  /// The guard that asks before the shell leaves a place holding unsaved
  /// edits (design-system.md §9, F7 decision 3).
  final UnsavedGuard? unsaved;

  /// What to say above the place, when the link that opened it names nothing
  /// this build knows (F8 decision 2): one line, and never a state of its
  /// own.
  final String? notice;

  /// Builds the Automations place for the host the switcher's scope resolves
  /// to (F7 decision 4, D1). Null leaves the place planned, so a host that
  /// wires no bridge never draws a section whose read could only fail.
  final HostPlaceBuilder? automationsFor;

  /// Builds the Library place for the resolved host (F7 decision 5).
  final HostPlaceBuilder? libraryFor;

  /// Builds the Settings place for the resolved host (F7 decision 7).
  final HostPlaceBuilder? settingsFor;

  /// Every host's tripped watches, blocked requests and held drafts (spec D4).
  /// Null leaves the Overview's Automations card with nothing to list, so a
  /// test or an embedded host that supplies none still builds.
  final SignalsStore? signals;

  /// Adds a project (new-project.md): the plus beside *Projects*. Null leaves
  /// the control out; the sheet is the Studio's, so the shell only offers the
  /// way into it.
  final VoidCallback? onAddProject;

  /// The place-level New (F9 B3): the narrow app bar's plus and the sidebar's
  /// plus both call it, so they start work the way the page headers do. Null
  /// leaves both out — there is no project to start work in.
  final VoidCallback? onNew;

  /// Opens a thread not started yet (marshal-threads T6). Null offers none.
  final VoidCallback? onNewThread;

  /// Opens the new work item sheet, leaving through the navigation it is
  /// given. Null leaves it out of the New menu and the palette.
  final void Function(PlaceNavigation navigation)? onNewWorkItem;

  /// A project selected in the sidebar opens the project's *conversation*
  /// (agent-first Studio, task 2), which is not the same action as opening
  /// its board: the board keeps `/project/<id>` and the links that name it
  /// (the Overview's project row, a deep link). Null leaves a sidebar project
  /// row opening the board, which is what a build with no composer wants.
  ///
  /// [host] is the daemon that owns the project, when the selection named one
  /// (remote-studio F06): a root two daemons list is a choice the caller makes
  /// before this call, never a guess made here.
  final void Function(String project, {String? host})? onOpenProject;

  /// Where Settings' Back row goes: the place Settings was opened from, named
  /// by the screen that knows it (F2: a section is a place, and the whole of
  /// Settings is one too). Null leaves the row without a destination of its
  /// own.
  final VoidCallback? onLeaveSettings;

  /// Copies a `marshal attach` / `marshal fleet` TUI command and shows notice
  /// feedback. When null, the panel's TUI shortcut copies directly to the
  /// system clipboard.
  final void Function(String command)? onAttachTui;

  /// Dismisses the top [notice] banner when tapped.
  final VoidCallback? onDismissNotice;

  /// The node the sidebar's search field draws its keyboard from, so `⌘K` can
  /// put the keyboard there from anywhere on a wide window. Null leaves the
  /// field its own node.
  final FocusNode? searchFocus;

  /// The project Now and Work show alone, and what a project's row does.
  final String? projectFilter;
  final void Function(String project)? onProjectFilter;

  /// Each host's lanes in use, "3/4" (studio-work-layout S4).
  final Map<String, String> hostLanes;

  /// Starts with the navigation panel expanded rather than slim.
  final bool? initiallyExpanded;

  /// Called when the host scope changes: the screen that reads the fleet's
  /// audit and usage reads them again for the newly selected hosts, so a scope
  /// narrowed to one daemon stops adding the others up (remote-studio F06).
  /// Null leaves the figures read over every host.
  final void Function(String? host)? onHostScope;

  /// Reports this shell's one way of leaving, once it is built, to the screen
  /// that handed it its places.
  ///
  /// Settings' sections are built by the composition root, not by the shell,
  /// so a section that opens work — Settings › Hosts' blocker rows — has no
  /// other way to reach the screen's own `_go` (durable restart, plan 6 task
  /// 2). What is reported is [_place]'s own navigation, guard included. Null
  /// leaves every such link drawn as a fact, because a link that goes nowhere
  /// is worse than one that was never offered.
  final void Function(void Function(Place place) go)? onNavigation;

  /// Builds the store a worker's child transcript is read into. It reads the
  /// child's stack and opens no session, so a child's transcript is a read and
  /// never a resume. Null leaves a child's row unopenable rather than guessing.
  final StackStore Function(model.ThreadRef thread, int subagentId)?
  subagentStore;

  /// Builds the model a subagent's own screen reads (agent control, decision
  /// 1). Null leaves a child place drawn as its parent's thread.
  final ChildThreadBuilder? childThreadFor;

  /// The providers the bar's gauge button opens; null draws none.
  final InferenceModel? inference;

  /// Today's spend across the hosts in scope ("$4.20 today"), with its cap in
  /// [spendTooltip]; null when nothing was read.
  final String? spendToday;
  final String? spendTooltip;

  /// The work orders the bar's search finds. The composition root already
  /// holds the Floor's model, so it passes these too.
  final List<FloorOrderSummary> workItems;

  /// The worker agents the bar's search finds.
  final List<RackSlot> workers;

  /// Opens a work item a search result names: the Floor's own card opener.
  final void Function(String host, String itemID)? onOpenWorkItem;

  /// The screen's one `NowAskDesk`, which the palette (R7) reads the selected
  /// item's actions from so a press is its own controller's — confirmation,
  /// form and refusal included. Null leaves the palette a desk of its own over
  /// the same ask rules.
  final NowAskDesk? paletteDesk;

  @override
  State<Shell> createState() => _ShellState();
}

class _ShellState extends State<Shell> {
  /// The host the tree shows, or null for every host.
  String? _host;

  /// The navigation panel is expanded on the wide layout, or open on the narrow
  /// one, where it is a drawer beneath the bar.
  late bool _panel = widget.initiallyExpanded ?? false;

  /// Whether the panel is open only because a wide window opens it by default
  /// (Studio redesign D5). On a narrow window the same flag is the drawer,
  /// which must not open by itself, so a default-open panel shows as the
  /// drawer being closed until the person asks for it.
  bool _byDefault = false;

  /// The bar's search: its field, and whether the
  /// narrow layout's search sheet is open.
  final _search = TextEditingController();
  bool _searchOpen = false;

  /// Whether the command palette (R7) is open over the place, and the node
  /// that held the keyboard before it opened, so closing it returns focus.
  bool _paletteOpen = false;
  FocusNode? _paletteReturn;

  /// Bumped whenever something other than closing the palette takes the
  /// keyboard (searching conversations, for one), so the pending focus
  /// restore from [_closePalette] does nothing.
  int _paletteRestoreToken = 0;

  DateTime get _now => widget.now ?? DateTime.now();

  /// What the pages on screen put in the bar.
  final _pageBar = PageBarController();

  /// The bar's fixed group, rebuilt only when what it says changes, so going
  /// from place to place leaves it, and its focus, alone.
  Widget? _fixed;
  Object? _fixedKey;

  late final PhoneTabs _ownTabs = PhoneTabs();
  PhoneTabs get _tabs => widget.tabs ?? _ownTabs;

  /// One key per page, so a page keeps its state when the window crosses the
  /// phone width and the frame around it changes shape.
  final _pageKeys = <(PhoneTab, Object), GlobalKey>{};

  (PhoneTab, Object) get _page =>
      (_tabs.current, PhoneTabs.pageOf(widget.place));

  @override
  void dispose() {
    _sheetSearchFocus.dispose();
    _search.dispose();
    _pageBar.dispose();
    super.dispose();
  }

  /// Opens the command palette over whatever place is showing (R7), as a
  /// modal route so it takes the keyboard from any field — the composer
  /// included — and the route it covers gets focus back when it closes. The
  /// entries are taken at this moment, so they list the place and item on
  /// screen.
  void _openPalette() {
    if (_paletteOpen) return;
    _paletteOpen = true;
    _paletteReturn = FocusManager.instance.primaryFocus;
    final entries = _paletteEntries(context);
    final navigator = Navigator.of(context);
    unawaited(
      navigator
          .push<void>(
            PageRouteBuilder<void>(
              opaque: false,
              barrierColor: null,
              transitionDuration: Duration.zero,
              reverseTransitionDuration: Duration.zero,
              // It fades in, and takes the keyboard from the first frame.
              pageBuilder: (routeContext, _, _) => Appear(
                child: CommandPalette(
                  entries: entries,
                  onClose: () => _closePalette(routeContext),
                  hint: 'Search places, items and actions',
                ),
              ),
            ),
          )
          .whenComplete(() {
            _paletteOpen = false;
          }),
    );
  }

  /// Closes the palette and gives the keyboard back to where it was.
  ///
  /// The palette closes before an entry runs, so the route popped here is
  /// always the palette itself even when its entry opens a sheet or dialog
  /// (R7: a destructive action still confirms). The focus restore waits a
  /// frame and does nothing when another surface now owns the keyboard: a
  /// sheet or dialog the entry pushed, or the bar's search field.
  void _closePalette([BuildContext? routeContext]) {
    if (!_paletteOpen) return;
    _paletteOpen = false;
    final navigator = Navigator.of(context);
    if (navigator.canPop()) navigator.pop();
    final back = _paletteReturn;
    _paletteReturn = null;
    final token = ++_paletteRestoreToken;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || token != _paletteRestoreToken) return;
      // A dialog or sheet pushed by the entry makes the shell's route stop
      // being current: it keeps its own focus.
      if (ModalRoute.of(context)?.isCurrent != true) return;
      if (back != null && back.context != null && !back.hasFocus) {
        back.requestFocus();
      }
    });
  }

  /// "Search conversations for …" (R7): puts the query into the bar's existing
  /// search and gives it the keyboard, opening the narrow sheet where the bar
  /// has only a search icon.
  void _searchConversations(String query) {
    _search.text = query;
    _search.selection = TextSelection.collapsed(offset: query.length);
    // The search field owns the keyboard now; the palette's restore must not
    // take it back (R7: the entry hands the query to the search to type on).
    _paletteRestoreToken++;
    unawaited(_openSearchSheet(context));
  }

  /// The palette's entries over the place now showing (R7): places, items and
  /// the selected item's actions, with the shell's own navigation.
  List<PaletteEntry> _paletteEntries(BuildContext context) {
    final services = StudioScope.of(context);
    return paletteEntries(
      context,
      services: services,
      current: widget.place,
      selected: paletteSelectedEntry(services, widget.place),
      go: (place) => unawaited(_leave(() => widget.onSelect(place))),
      openItem: (host, id) {
        if (widget.place.kind == PlaceKind.now) {
          unawaited(
            _leave(() => widget.onSelect(Place.now(host: host, id: id))),
          );
          return;
        }
        // On Work the screen's own selection keeps the view the person is on;
        // from any other place the item opens as a Work item, so choosing one
        // in the palette from Settings, a thread or a project still lands on
        // it (R7).
        if (widget.place.kind == PlaceKind.floor) {
          final open = widget.onOpenWorkItem;
          if (open != null) {
            open(host, id);
            return;
          }
        }
        unawaited(
          _leave(() => widget.onSelect(Place.work(host: host, id: id))),
        );
      },
      newWork: widget.onNew,
      newThread: widget.onNewThread,
      newWorkItem: _newWorkItem,
      searchConversations: _searchConversations,
      desk: widget.paletteDesk,
    );
  }

  /// Empties the search and closes the narrow search sheet, if it is open.
  void _closeSearch() {
    _search.clear();
    setState(() => _searchOpen = false);
  }

  /// Opens the narrow layout's search sheet.
  void _openSearch() => setState(() => _searchOpen = true);

  /// Whether the window is wide enough for the labelled sidebar to stand
  /// beside the page (Studio redesign D8): at or above `Layout.medium`. Between
  /// `Layout.narrow` and `Layout.medium` the sidebar is the rail, and below
  /// `Layout.narrow` there is none: the phone's tabs take its place.
  bool get _wide => MediaQuery.sizeOf(context).width >= Layout.medium;

  /// Whether the window is wide enough for the panel to stand beside the page.
  bool get _docked => MediaQuery.sizeOf(context).width >= Layout.narrow;

  /// The width the page has to itself: the window less the navigation panel
  /// standing beside it, which is what `ShellDesktop` hands the page and what
  /// `TalkPlaceHost` splits on. A phone has the whole window.
  double get _pageWidth {
    final window = MediaQuery.sizeOf(context).width;
    if (!_docked) return window;
    final labelled = _open && _wide;
    return window - (labelled ? Layout.sidebarLabelled : Layout.rail);
  }

  /// Whether Marshal's list has room beside its page.
  bool get _marshalSplit => SplitFrame.fits(_pageWidth);

  /// Whether the first place's panel has been settled; see
  /// [didChangeDependencies].
  bool _panelSettled = false;

  /// Settings opens with its sections named: entering it expands the panel
  /// on a wide window, whichever way it was left. The person may still
  /// collapse it there. A narrow window keeps its drawer closed until asked.
  void _expandForSettings() {
    if (widget.place.kind == PlaceKind.settings && _wide) _panel = true;
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    // The window's width is first readable here, so a Studio opened straight
    // into Settings expands here rather than in initState.
    if (_panelSettled) return;
    _panelSettled = true;
    // A wide window boots with the labelled sidebar; a caller that names the
    // state (a test, a deep link) keeps it. The person may still collapse it.
    _listPanel = widget.initiallyExpanded ?? false;
    if (widget.initiallyExpanded == null && _wide) {
      _panel = true;
      _byDefault = true;
    }
    _expandForSettings();
  }

  @override
  void didUpdateWidget(Shell old) {
    super.didUpdateWidget(old);
    if (old.place.kind != PlaceKind.settings) _expandForSettings();
  }

  @override
  void initState() {
    super.initState();
    // Settings' sections are built by the composition root, not here, so the
    // screen's one way of leaving is offered once for the builders it invokes
    // (durable restart, plan 6 task 2). It is the same navigation a place is
    // handed: the one guard is asked first, and then the screen opens the
    // place. A shell nobody asked reports nothing.
    final report = widget.onNavigation;
    if (report == null) return;
    report((place) => unawaited(_leave(() => widget.onSelect(place))));
  }

  @override
  Widget build(BuildContext context) {
    // A scope naming a host the fleet no longer lists reads as All hosts (see
    // [placeHost]); it is cleared here, before anything is drawn, so the
    // switcher's anchor and the places that read a host agree on the one they
    // show from this frame on.
    final host = _host;
    if (host != null && !widget.hosts.any((each) => each.name == host)) {
      _host = null;
    }
    final narrow = !_docked;
    _tabs.visit(widget.place, workItem: widget.itemPage);
    final Widget layout;
    if (narrow) {
      layout = _phone(context);
    } else {
      final labelled = _open && _wide;
      layout = ShellDesktop(
        panel: labelled,
        bar: _desktopBar(labelled),
        sidebar: _shellSidebar(expanded: labelled),
        content: TopBarScope(bar: _bar, child: _content()),
      );
    }
    final shell = Actions(
      actions: {
        FocusSearchIntent: CallbackAction<FocusSearchIntent>(
          onInvoke: (_) {
            unawaited(_openSearchSheet(context));
            return null;
          },
        ),
        OpenPaletteIntent: CallbackAction<OpenPaletteIntent>(
          onInvoke: (_) {
            _openPalette();
            return null;
          },
        ),
      },
      child: Focus(autofocus: true, child: layout),
    );
    final inference = widget.inference;
    if (inference == null || _wide) return shell;
    // A phone's pages draw their own headers, so the gauge button reaches
    // them as *New* does.
    return GaugeScope(
      button: (context, large) => InferenceButton(
        model: inference,
        large: large,
        iconOnly:
            widget.place.kind == PlaceKind.marshal ||
            (!large && _onConversation),
        onAllUsage: () => _openInference(0),
        onOrder: () => _openInference(1),
      ),
      child: shell,
    );
  }

  /// Whether the panel shows: open, and not merely the wide default seen from
  /// a narrow window.
  bool get _open => _onList ? _listPanel : _panel && !(_byDefault && !_wide);

  /// Whether the place draws a list column beside its page, where the
  /// navigation is the slim rail unless a person expands it there
  /// (studio-work-layout W9), a choice kept apart from the other places'.
  bool get _onList => switch (widget.place.kind) {
    PlaceKind.floor ||
    PlaceKind.chats ||
    PlaceKind.thread ||
    PlaceKind.marshal => true,
    PlaceKind.project => widget.place.conversation,
    _ => false,
  };

  /// Whether the place is a conversation: a thread, or a talk with Marshal.
  bool get _onConversation =>
      widget.place.kind == PlaceKind.thread ||
      (widget.place.kind == PlaceKind.marshal && widget.place.talk != null);

  bool _listPanel = false;

  void _togglePanel() => setState(() {
    if (_onList) {
      _listPanel = !_open;
      return;
    }
    _panel = !_open;
    _byDefault = false;
  });

  /// Whether the page on screen is one a tab opens at, or a project's composer:
  /// the tab bar is drawn under those, and every other page covers it. A thread
  /// covers it too, so its conversation keeps the height it had; the list of
  /// threads and an open one keep the tab bar with them.
  bool get _tabBarShown {
    final place = widget.place;
    return PhoneTabs.isRoot(place) ||
        widget.missingItem ||
        (place.kind == PlaceKind.project && place.conversation) ||
        (place.kind == PlaceKind.marshal &&
            (place.talk != null || place.threadList));
  }

  /// The place Back returns to from the page on screen, and what to call it.
  PhoneBack _phoneBack(Widget child, {required bool phone}) {
    final back = phone && !PhoneTabs.isRoot(widget.place) ? _tabs.back : null;
    return PhoneBack(
      label: switch (back?.kind) {
        PlaceKind.now => 'Now',
        PlaceKind.floor => 'Work',
        PlaceKind.pulls => 'PRs',
        PlaceKind.chats => 'Agents',
        PlaceKind.more => 'More',
        PlaceKind.marshal => 'Marshal',
        _ => 'Back',
      },
      onBack: back == null ? null : () => _leave(() => widget.onSelect(back)),
      child: child,
    );
  }

  /// The phone (Studio redesign D15): the page, and the tab bar under it.
  Widget _phone(BuildContext context) {
    final media = MediaQuery.of(context);
    // The keyboard takes the tab bar's room: a composer pads itself by it.
    final bar = _tabBarShown && media.viewInsets.bottom == 0;
    final needs =
        widget.needsYou ??
        widget.nav.fixed
            .where((place) => place.kind == PlaceKind.now)
            .firstOrNull
            ?.count;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        SizedBox(height: media.padding.top),
        Expanded(
          child: MediaQuery(
            data: media.removePadding(removeTop: true, removeBottom: bar),
            child: TopBarScope(bar: _bar, child: _content(phone: true)),
          ),
        ),
        if (bar)
          TabBarBottom(
            current: _tabs.current.index,
            onSelect: (index) => _leave(
              () => widget.onSelect(_tabs.destination(PhoneTab.values[index])),
            ),
            tabs: [
              BottomTab(
                'Now',
                Glyphs.clock,
                badge: needs == null || needs == 0 ? null : needs,
              ),
              const BottomTab('Work', Glyphs.square_grid_2x2),
              const BottomTab.drawn('Marshal', MarshalIcon.draw),
              const BottomTab('Agents', Glyphs.chat_bubble),
              const BottomTab('More', Glyphs.ellipsis),
            ],
          ),
      ],
    );
  }

  void _openFleetInTui() {
    final command = tuiFleetCommand(host: _host);
    final onAttach = widget.onAttachTui;
    if (onAttach != null) {
      onAttach(command);
    } else {
      unawaited(Clipboard.setData(ClipboardData(text: command)));
    }
  }

  Widget _shellSidebar({required bool expanded}) => ShellSidebar(
    nav: widget.nav,
    hosts: widget.hosts,
    place: widget.place,
    host: _host,
    onHost: _setHost,
    onSelect: (place) => _leave(() => _select(place)),
    onAddProject: widget.onAddProject,
    onOpenFleetInTui: _openFleetInTui,
    // Settings' Back row is a way out of a place like any other, so it asks
    // the one guard through [_leave] as the rows do (design-system.md §9).
    onLeaveSettings: widget.onLeaveSettings == null
        ? null
        : () => _leave(widget.onLeaveSettings!),
    now: widget.now,
    expanded: expanded,
    projectFilter: widget.projectFilter,
    onProjectFilter: widget.onProjectFilter == null
        ? null
        : (project) => _leave(() => widget.onProjectFilter!(project)),
    onOpenProjectPage: (place) => _leave(() => widget.onSelect(place)),
    lanes: widget.hostLanes,
    onWarm: widget.onWarm,
  );

  /// The place's content, handed the shell's one way of leaving: the sidebar,
  /// the app bar and whatever the place itself draws all come through
  /// [_leave], so no path can leave a dirty place without asking.
  Widget _place() {
    final navigation = _navigation;
    return LinkScope(open: navigation.go, child: widget.content(navigation));
  }

  PlaceNavigation get _navigation => PlaceNavigation(
    // A review opens over the page, so the page behind is not left and the
    // unsaved-edit guard is not asked.
    go: (place) => place.kind == PlaceKind.review
        ? widget.onSelect(place)
        : _leave(() => widget.onSelect(place)),
    replace: widget.onReplace,
    unsaved: widget.unsaved,
    host: _host,
  );

  VoidCallback? get _newWorkItem {
    final open = widget.onNewWorkItem;
    return open == null ? null : () => open(_navigation);
  }

  /// Opens what a sidebar row names.
  ///
  /// A *project* row is a selection of the project, so it opens the project's
  /// conversation (agent-first Studio, task 2); the board keeps the links that
  /// name it — `/project/<id>`, the Overview's project row, a legacy hash. A
  /// build with no composer wired leaves every row opening the place it names,
  /// which is what the shell did before the conversation existed.
  ///
  /// The selection carries the host that owns the project when the row names
  /// one (remote-studio F06). A root two daemons list is a choice the person
  /// makes: this opens the host-qualified choices rather than picking one of
  /// them, so nothing that writes happens on a guessed daemon.
  void _select(Place place) {
    final open = widget.onOpenProject;
    if (open != null &&
        place.kind == PlaceKind.project &&
        !place.conversation) {
      final hosts = _hostsOf(place.id!);
      if (place.host == null && hosts.length > 1) {
        widget.onSelect(Place.project(id: place.id!));
        return;
      }
      open(
        place.id!,
        host: place.host ?? (hosts.length == 1 ? hosts.single : null),
      );
      return;
    }
    widget.onSelect(place);
  }

  /// Every host that lists the project at [root], in the fleet's order.
  List<String> _hostsOf(String root) => [
    for (final host in widget.nav.projects)
      if (host.id == root)
        for (final name in host.hosts) name,
  ];

  /// Narrows the tree — and the host a per-host place reads — to [host], or
  /// to every host when it is null.
  ///
  /// The switcher is a way of leaving the place as much as the sidebar is, so
  /// it goes through [_leave] too (design-system.md §9, decision 3): a place
  /// holding an unsaved edit is asked about before the host changes under it.
  ///
  /// The screen above hears the change as well: the audit and usage figures it
  /// reads are scoped to the hosts this switcher names (remote-studio F06).
  ///
  /// A per-host place that pins a host of its own — the Overview's setup card,
  /// a composer's "Set up a model" — reads that host ahead of the switcher
  /// ([_hostPlace]), so choosing another one here moves the place with it.
  /// Without that the switcher would draw a host the page ignores until the
  /// person navigated away. A place that pins none keeps reading the scope:
  /// the switcher narrows what it shows, and does not rewrite the address.
  void _setHost(String? host) {
    // The scope the screen above reads is this place's scope: it changes only
    // once the leave is confirmed, or cancelling an unsaved-edit sheet would
    // leave the figures scoped to a host the place is not on.
    final place = widget.place;
    _leave(() {
      setState(() => _host = host);
      widget.onHostScope?.call(host);
      if (_perHost.contains(place.kind) && place.host != null) {
        if (place.host != host) widget.onSelect(place.withHost(host));
      }
    });
  }

  /// Whether a leave is being confirmed: two quick clicks must not stack two
  /// unsaved-edit sheets over one another.
  bool _leaving = false;

  /// Opens [place], after asking about an unsaved edit when there is one:
  /// the shell is where "leaving" happens, so it is where the one guard is
  /// consulted (design-system.md §9).
  Future<void> _leave(VoidCallback go) async {
    if (_leaving) return;
    final guard = widget.unsaved;
    if (guard != null && guard.hasUnsavedEdits) {
      _leaving = true;
      try {
        final leave = await guard.confirm(context);
        if (!leave || !mounted) return;
      } finally {
        _leaving = false;
      }
    }
    if (!mounted) return;
    go();
  }

  /// The one bar of a wide window (design-system.md §10): drawn once, above
  /// the navigation as well as the page, with the page's own parts taken from
  /// what the page on screen put in it.
  Widget _desktopBar(bool labelled) {
    final page = _page;
    return ListenableBuilder(
      listenable: _pageBar,
      builder: (context, _) => StudioBar(
        data: _barData(_pageBar.dataFor(page)),
        expanded: labelled,
        onToggle: _wide ? _togglePanel : null,
        brandWidth: labelled ? Layout.sidebarLabelled : Layout.rail,
        onSearch: _openPalette,
        searchShortcut: defaultTargetPlatform == TargetPlatform.macOS
            ? '\u2318K'
            : 'Ctrl K',
        fixed: _fixedGroup(context),
      ),
    );
  }

  /// The path, facts and actions the bar shows: the place's own name, and what
  /// its page added to it.
  PageBarData _barData(PageBarData? page) {
    final place = widget.place;
    final facts = page?.facts ?? const <Widget>[];
    final actions = page?.actions ?? const <Widget>[];
    switch (place.kind) {
      case PlaceKind.settings:
        final leave = widget.onLeaveSettings;
        // A section's own page — an agent's accounts — names the section it
        // was opened from, and that way back stays inside Settings.
        final section = page?.parentLabel;
        return PageBarData(
          parentLabel: section == null ? 'Settings' : 'Settings / $section',
          onParent: section != null
              ? page?.onParent
              : (leave == null ? null : () => _leave(leave)),
          title: section != null
              ? page!.title
              : SettingsSectionKind.values[sectionIndex(place)].label,
          facts: facts,
          actions: [...actions, ?_hostAction()],
        );
      case PlaceKind.library:
      case PlaceKind.automations:
        return PageBarData(
          title: placeTitle(place, widget.nav),
          facts: facts,
          actions: [...actions, ?_hostAction()],
        );
      case PlaceKind.chats:
      case PlaceKind.thread:
        // A transcript is read inside Agents (S5), which the first
        // part of its path goes back to.
        return PageBarData(
          parentLabel: page == null || place.kind == PlaceKind.chats
              ? null
              : 'Agents',
          onParent: () =>
              _leave(() => widget.onSelect(const Place(PlaceKind.chats))),
          title: page?.title ?? 'Agents',
          facts: facts,
          actions: actions,
        );
      // A thread and one not started are read inside Marshal, and an agent not
      // started inside Agents: the path says which (marshal-threads T6).
      case PlaceKind.marshal when place.talk != null:
        return PageBarData(
          parentLabel: place.documents ? 'Thread' : 'Marshal',
          onParent: () => _leave(
            () => widget.onSelect(
              place.documents
                  ? Place.talk(host: place.host, id: place.talk)
                  : const Place.threads(),
            ),
          ),
          title: place.talk!.isEmpty ? 'New thread' : page?.title ?? 'Thread',
          facts: facts,
          actions: actions,
        );
      case PlaceKind.project when place.conversation:
        return PageBarData(
          parentLabel: 'Agents',
          onParent: () =>
              _leave(() => widget.onSelect(const Place(PlaceKind.chats))),
          title: 'New agent',
          facts: facts,
          actions: actions,
        );
      case _:
        return PageBarData(
          parentLabel: page?.parentLabel,
          onParent: page?.onParent,
          views: page?.views,
          title: page?.title ?? placeTitle(place, widget.nav),
          facts: facts,
          actions: [...actions, ?_threadsButton()],
        );
    }
  }

  /// The host switcher of a place built per host, as one of its actions.
  Widget? _hostAction() {
    final host = placeHost(widget.hosts, widget.place.host ?? _host);
    if (host == null) return null;
    return HostSwitcher(
      hosts: widget.hosts,
      selected: host,
      onSelect: _setHost,
      now: _now,
    );
  }

  /// The number the navigation's *Now* row badges, which is how many Now's
  /// *Needs you* holds: the bar's tray says the same one.
  int get _needs =>
      widget.nav.fixed
          .where((place) => place.kind == PlaceKind.now)
          .firstOrNull
          ?.count ??
      0;

  void _openNeeds() =>
      _leave(() => widget.onSelect(const Place(PlaceKind.inbox)));

  void _barNewConversation() {
    final open = widget.onNew;
    if (open != null) _leave(open);
  }

  void _barNewThread() {
    final open = widget.onNewThread;
    if (open != null) _leave(open);
  }

  /// The *Threads* button: on Factory watch, where the list is not beside it
  /// (marshal-opens-on-watch W5, W7).
  Widget? _threadsButton() {
    final place = widget.place;
    if (place.kind != PlaceKind.marshal) return null;
    if (place.talk != null ||
        place.id != null ||
        place.draft != null ||
        place.threadList) {
      return null;
    }
    if (_marshalSplit) return null;
    final desk = StudioScope.maybeOf(context)?.talks;
    if (desk == null) return null;
    return ListenableBuilder(
      listenable: desk.threads,
      builder: (context, _) {
        final waiting = talksWaiting(desk.threads);
        return IconBtn(
          Glyphs.chat_bubble_2,
          tooltip: waiting > 0
              ? 'Threads · $waiting ${waiting == 1 ? 'waits' : 'wait'} for you'
              : 'Threads',
          count: waiting,
          onTap: () => _leave(() => widget.onSelect(const Place.threads())),
        );
      },
    );
  }

  /// The Marshal page's New when the list is not beside it: one tap starts a
  /// thread, with words where there is room for them and a plus on a thread
  /// (marshal-opens-on-watch W4, W7).
  NewDirect? _marshalNewDirect() {
    final place = widget.place;
    if (place.kind != PlaceKind.marshal) return null;
    if (StudioScope.maybeOf(context)?.talks == null) return null;
    if (_marshalSplit) return null;
    // A thread not started yet has no New.
    if (place.talk == '') return null;
    final words = place.talk == null && place.id == null;
    return NewDirect('New thread', onTap: _barNewThread, words: words);
  }

  /// The *Inference* page, at its Usage tab (0) or its Order tab (1).
  void _openInference(int tab) {
    widget.inference?.tab.value = tab;
    _leave(
      () => widget.onSelect(
        const Place(PlaceKind.settings, section: 'inference'),
      ),
    );
  }

  Widget _fixedGroup(BuildContext context) {
    final spend = StudioBar.showsSpend(context) ? widget.spendToday : null;
    final newLabel = StudioBar.showsNewLabel(context);
    final key = (
      widget.inference,
      spend,
      widget.spendTooltip,
      _needs,
      widget.onNew != null,
      widget.onNewThread != null,
      newStartsAgent(widget.place.kind),
      newLabel,
      StudioBar.showsWarning(context),
      StudioBar.showsWarningAndSpend(context),
    );
    if (key != _fixedKey) {
      _fixedKey = key;
      _fixed = BarFixedGroup(
        inference: widget.inference,
        words: StudioBar.showsWarning(context),
        both: StudioBar.showsWarningAndSpend(context),
        onAllUsage: () => _openInference(0),
        onOrder: () => _openInference(1),
        spend: spend,
        spendTooltip: widget.spendTooltip,
        needsYou: _needs,
        onNeedsYou: _openNeeds,
        onNewAgent: widget.onNew == null ? null : _barNewConversation,
        onNewThread: widget.onNewThread == null ? null : _barNewThread,
        agentFirst: newStartsAgent(widget.place.kind),
        newLabel: newLabel,
      );
    }
    return _fixed!;
  }

  /// What a page calls through [TopBarScope]. A wide window takes it into the
  /// shell's one bar. A phone's page draws its own, with the shell's chrome
  /// filled in: Back on a pushed page, the search icon and the place-level New.
  Widget _bar({
    required String title,
    String? parentLabel,
    VoidCallback? onParent,
    PageViews? views,
    String? subtitle,
    List<Widget> extras = const [],
    List<Widget> facts = const [],
    List<Widget> actions = const [],
  }) {
    if (MediaQuery.sizeOf(context).width >= Layout.narrow) {
      return Builder(
        builder: (context) => PageBarEntry(
          PageBarData(
            title: title,
            parentLabel: parentLabel,
            onParent: onParent,
            views: views,
            facts: [
              ...extras,
              if (subtitle != null)
                Text(
                  subtitle,
                  maxLines: 1,
                  style: Ember.of(context).small.tint(Ember.of(context).muted),
                ),
              ...facts,
            ],
            actions: actions,
          ),
        ),
      );
    }
    final choices = _newChoices();
    // A settings section's own page: its way back stays inside the section,
    // and the row leaves search and New to the section's page, so the title
    // has room to be read. A conversation's page leaves them out for the same
    // reason.
    final within = widget.place.kind == PlaceKind.settings ? onParent : null;
    final quiet = within != null || _onConversation;
    return TopBar(
      compact: true,
      leading: switch (!PhoneTabs.isRoot(widget.place) ? _tabs.back : null) {
        _ when within != null => IconBtn(
          Glyphs.chevron_left,
          tooltip: 'Back',
          onTap: within,
        ),
        final back? => IconBtn(
          Glyphs.chevron_left,
          tooltip: 'Back',
          onTap: () => _leave(() => widget.onSelect(back)),
        ),
        null => null,
      },
      search: quiet
          ? null
          : IconBtn(Glyphs.search, tooltip: 'Search', onTap: _openPalette),
      title: title,
      subtitle: subtitle,
      extras: extras,
      facts: facts,
      actions: [
        ...actions,
        if (!quiet && choices.isNotEmpty) NewButton(choices),
      ],
      trailing: [?_threadsButton()],
    );
  }

  final _sheetSearchFocus = FocusNode(debugLabel: 'Sheet search');

  /// Opens the narrow layout's search: the same popover in a `Sheet`.
  Future<void> _openSearchSheet(BuildContext context) async {
    if (_searchOpen) return;
    _openSearch();
    // The field takes the keyboard as the sheet opens, so a query handed in
    // (or `/`) is ready to type on.
    final focus = widget.searchFocus ?? _sheetSearchFocus;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) focus.requestFocus();
    });
    try {
      await Sheet.show<void>(
        context,
        Sheet(
          title: 'Search',
          // The sheet is a route of its own, which the shell's rebuilds do
          // not reach: it follows the field itself.
          child: ListenableBuilder(
            listenable: _search,
            builder: (context, _) => SearchPopover(
              controller: _search,
              focusNode: focus,
              query: _search.text,
              fixed: widget.nav.fixed,
              projects: widget.nav.projects,
              workItems: widget.workItems,
              workers: widget.workers,
              onQuery: (_) {},
              onSelect: (place) => _leave(() => _select(place)),
              onOpenWorkItem: widget.onOpenWorkItem ?? (_, _) {},
              onClose: () {
                _closeSearch();
                Navigator.of(context).maybePop();
              },
            ),
          ),
        ),
      );
    } finally {
      // A barrier tap or a back gesture dismisses the sheet without calling
      // the popover's onClose: clear the open flag here too, or the next tap
      // on the search icon returns at the guard forever.
      if (mounted && _searchOpen) _closeSearch();
    }
  }

  /// The place's content, or the state that stands in for it (§7).
  ///
  /// Each page is keyed by its tab and what it shows, so it keeps its state
  /// across tabs and across the phone width.
  Widget _content({bool phone = false}) {
    final page = _page;
    final live = _tabs.pages;
    _pageKeys.removeWhere((key, _) => key != page && !live.contains(key));
    final child = KeyedSubtree(
      key: _pageKeys.putIfAbsent(page, GlobalKey.new),
      child: _phoneBack(_contentOf(), phone: phone),
    );
    if (phone) {
      return PhoneStage(current: page, live: live, child: child);
    }
    return PlaceSlide(
      placeKey: widget.place.kind,
      rank: placeRank(widget.place.kind),
      child: PageBarScope(controller: _pageBar, page: page, child: child),
    );
  }

  Widget _contentOf() {
    final body = _body();
    final notice = widget.notice;
    // One line above the place, never a state of its own: the place it
    // opened is a real one, and the line says why it is not the one the link
    // named (F8 decision 2). The place keeps its key, so a notice coming or
    // going never builds it again.
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (notice != null) ...[
          ShellNoticeLine(notice: notice, onDismiss: widget.onDismissNotice),
          const Hairline(),
        ],
        Expanded(key: const ValueKey('body'), child: body),
      ],
    );
  }

  /// The three places F7 built read one bridge each, so each is built for the
  /// host the switcher's scope resolves to rather than for every host at once
  /// (spec D1).
  static const _perHost = {
    PlaceKind.automations,
    PlaceKind.library,
    PlaceKind.settings,
  };

  /// The place when it is one the shell builds per host: the switcher above
  /// it, naming the host it read, and the place itself.
  ///
  /// Every other place answers null, and [_body] draws it as it did. A place
  /// this shell has no builder for answers null too: a switcher above a place
  /// that reads nothing would change nothing, and the place it draws — the
  /// promise, or whatever the content builder draws — is drawn without it.
  Widget? _hostPlace() {
    final kind = widget.place.kind;
    if (!_perHost.contains(kind)) return null;
    final build = switch (kind) {
      PlaceKind.automations => widget.automationsFor,
      PlaceKind.library => widget.libraryFor,
      PlaceKind.settings => widget.settingsFor,
      _ => null,
    };
    if (build == null) return null;
    // No host is known only while the fleet lists none, and that is a fleet
    // state of its own (§7): the place is drawn as it was before the scope
    // reached it, without a switcher over an empty list.
    //
    // A place that names its host reads that host ahead of the switcher: the
    // Overview's setup card and a composer's "Set up a model" link both name
    // the host whose provider is missing, and a link into the wrong host's
    // Connections fixes nothing.
    final host = placeHost(widget.hosts, widget.place.host ?? _host);
    if (host == null) return null;
    // A builder that answers nothing for this host leaves the place to the
    // content builder, which is what drew it before the scope reached it.
    final place =
        build(host, sectionIndex(widget.place), widget.state) ?? _place();
    // A wide window's switcher is one of the bar's actions.
    if (_docked) return place;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          // The place's own page inset, so the switcher sits on the title's
          // left edge, with the vertical spacing the sidebar's switcher takes.
          padding: const EdgeInsets.fromLTRB(
            Layout.pageSide,
            Space.s12,
            Layout.pageSide,
            Space.s8,
          ),
          // Aligned left rather than stretched: the switcher is as wide as its
          // label, as it is in the sidebar.
          child: Align(
            alignment: Alignment.centerLeft,
            child: Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [
                HostSwitcher(
                  hosts: widget.hosts,
                  selected: host,
                  onSelect: _setHost,
                  now: _now,
                ),
                // The sidebar lists Settings' sections; a phone has none.
                if (kind == PlaceKind.settings) _sectionMenu(),
              ],
            ),
          ),
        ),
        Expanded(child: place),
      ],
    );
  }

  /// Settings' sections as one menu, for a phone.
  Widget _sectionMenu() {
    final open = sectionIndex(widget.place);
    return Menu(
      choices: [
        for (final (index, kind) in SettingsSectionKind.values.indexed)
          MenuChoice(
            kind.label,
            '',
            onSelect: () => _leave(
              () => widget.onSelect(
                Place(PlaceKind.settings, section: settingsSections[index]),
              ),
            ),
          ),
      ],
      anchor: (context, toggle) => Btn(
        '${SettingsSectionKind.values[open].label} \u25BE',
        onTap: toggle,
      ),
    );
  }

  Widget? _tabState() => switch (widget.state) {
    final state? => _stateMessage(state),
    null => null,
  };

  /// The phone's own tab pages, which the sidebar draws on a wide window.
  Widget? _tabPage() => switch (widget.place.kind) {
    PlaceKind.more => MorePlace(
      hosts: widget.hosts,
      host: _host,
      now: _now,
      onHost: _setHost,
      onOpenFleetInTui: _openFleetInTui,
      onSearch: _openPalette,
      stateMessage: _tabState(),
      onSelect: (place) => _leave(() => widget.onSelect(place)),
    ),
    PlaceKind.chats when !_docked => Sidebar(
      nav: widget.nav,
      hosts: widget.hosts,
      place: widget.place,
      host: _host,
      projectsOnly: true,
      onAddProject: widget.onAddProject,
      onNew: widget.onNew == null ? null : () => _leave(widget.onNew!),
      onWarm: widget.onWarm,
      stateMessage: _tabState(),
      onSelect: (place) => _leave(() => _select(place)),
    ),
    _ => null,
  };

  /// The place's content, with what a phone's New offers for the pages that
  /// draw their own header.
  Widget _body() {
    final content = _bodyContent();
    final choices = _docked ? const <MenuChoice>[] : _newChoices();
    final direct = _marshalNewDirect();
    if (choices.isEmpty && direct == null) return content;
    return NewScope(choices: choices, direct: direct, child: content);
  }

  List<MenuChoice> _newChoices() => phoneNewChoices(
    agentFirst: newStartsAgent(widget.place.kind),
    onThread: widget.onNewThread == null ? null : _barNewThread,
    onAgent: widget.onNew == null ? null : _barNewConversation,
    onWorkItem: _newWorkItem,
  );

  /// The place's content, without the notice.
  Widget _bodyContent() {
    final content = _tabPage() ?? _hostPlace() ?? _place();
    final state = widget.state;
    // A phone's Now draws its own states under its large title, and its Agents
    // and More are the navigation, which is drawn whatever the fleet says.
    if ((!_docked && widget.place.kind == PlaceKind.now) ||
        (!_docked && widget.place.kind == PlaceKind.chats) ||
        widget.place.kind == PlaceKind.more) {
      return content;
    }
    if (state == null || state == StateKind.stale) {
      // Stale keeps the last data and marks it: never present old data as
      // current, and never infer failure from a lost connection. The place is
      // the same child with and without the mark, so what is typed, open or
      // scrolled in it stays.
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (state == StateKind.stale)
            Padding(
              padding: const EdgeInsets.fromLTRB(
                Layout.pageSide,
                Layout.pageTop,
                Layout.pageSide,
                0,
              ),
              child: StateMessage.stale(
                age: _oldestContact(),
                detail:
                    'The fleet has not answered; this is what it last said.',
              ),
            ),
          Expanded(key: const ValueKey('place'), child: content),
        ],
      );
    }
    return PageBody(
      title: placeTitle(widget.place, widget.nav),
      children: [_stateMessage(state)],
    );
  }

  Widget _stateMessage(StateKind state) {
    final retry = StateAction(
      'Read the fleet again',
      onTap: widget.onRetry ?? () {},
    );
    return switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 4),
      StateKind.empty => StateMessage.empty(
        message:
            'No projects yet: a project appears here once a daemon reports '
            'one.',
        action: retry,
      ),
      StateKind.error => StateMessage.error(
        message: 'The fleet could not be read.',
        retry: retry,
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: widget.hosts.isEmpty ? 'The daemon' : widget.hosts.first.name,
        lastSeen: _oldestContact(),
        action: retry,
      ),
      // A refused token is why nothing is here, and no retry clears one: the
      // state names the host that refused and how to sign in again.
      StateKind.unauthorized => StateMessage.unauthorized(
        host: _refusingHost(),
      ),
      StateKind.stale => StateMessage.stale(age: _oldestContact()),
      StateKind.planned => StateMessage.planned(
        name: placeTitle(widget.place, widget.nav),
        note: 'Not built yet',
      ),
    };
  }

  /// How long ago the fleet last said anything: the age a stale row states.
  String _oldestContact() {
    DateTime? oldest;
    for (final host in widget.hosts) {
      final contact = host.lastContact;
      if (contact == null) continue;
      if (oldest == null || contact.isBefore(oldest)) oldest = contact;
    }
    return relativeAge(oldest ?? _now, _now);
  }

  /// The host the operator's proxy refused, for the state that says so.
  String _refusingHost() {
    for (final host in widget.hosts) {
      if (host.refused) return host.name;
    }
    return widget.hosts.isEmpty ? 'The daemon' : widget.hosts.first.name;
  }
}

/// The Studio: what the fleet holds, drawn at one place.
///
/// It is the one place that reads the stores, and it hands the shell data
/// (F2 decision 3): the sidebar, the Overview and the Inbox never touch a
/// store themselves.
class Studio extends StatefulWidget {
  const Studio({
    super.key,
    required this.services,
    required this.initialPlace,
    this.startPage,
    this.routed = false,
  });

  /// Whether the router built this screen for its address (architecture.md §3).
  /// A routed screen does not adopt a start page the router redirected away
  /// from (D4: `/overview` is Now).
  final bool routed;

  /// Everything a place needs from outside the UI (architecture.md §1).
  final StudioServices services;

  /// The place the screen opens at.
  final Place initialPlace;

  /// The place the page's own address names, when the app was started by
  /// opening a link (F8 decision 2). Null leaves [initialPlace] in charge: a
  /// test, and a window the tray opened, name their place.
  final StartPlace? startPage;

  @override
  State<Studio> createState() => _StudioState();
}

class _StudioState extends State<Studio> with WidgetsBindingObserver {
  late Place _current = widget.initialPlace;

  /// The place being shown. Overview and the Inbox are retired (Studio
  /// redesign D4, task 6): either opens Now, with `show=needs` for the
  /// Inbox, so the sidebar lights the Now row and the title says Now.
  Place get _place {
    final current = _current;
    if (current.kind == PlaceKind.overview) return const Place.now();
    if (current.kind == PlaceKind.inbox) return Place.now(show: 'needs');
    return current;
  }

  set _place(Place place) => _current = place;

  /// What this window remembers between visits: the project selected last and
  /// the thread read there last (agent-first Studio, task 2). A screen handed
  /// no store keeps its memory for this visit alone, which is what a test
  /// wants.
  late final ProjectMemory _memory =
      widget.services.compose.memory ?? ProjectMemory();

  /// The place the page's own address names, once this screen has written it
  /// (F8 decision 2). Null until then: a screen the page handed no place never
  /// writes one, so a test and the tray's window leave the address alone.
  Place? _written;

  /// The review open in a sheet over the page, or null when none is. It is
  /// never [_place]: the page behind the sheet stays what it was.
  final _review = ValueNotifier<Place?>(null);

  /// What the review sheet's header draws for the draft on screen, offered by
  /// the [ReviewPlace] that reads the store.
  final _reviewSteps = ValueNotifier<DraftReviewSteps?>(null);

  /// The route of the review sheet, so going elsewhere closes this sheet and
  /// any confirmation above it, and never a route that was below it.
  Route<dynamic>? _reviewRoute;

  /// Whether a review sheet is waiting for the next frame to open.
  bool _reviewOpening = false;

  /// Invalidates a sheet's completion handler when navigation closes the
  /// sheet rather than the sheet closing itself.
  int _reviewGeneration = 0;

  /// Incremented whenever the router delivers a different address, so an
  /// answer that arrives after the router has moved on can tell it is stale.
  int _routeGeneration = 0;

  /// What to say above the place when the link that opened this screen named
  /// nothing this build knows (F8 decision 2), or a TUI command was copied.
  String? _notice;
  String? _tuiNotice;
  Timer? _tuiNoticeTimer;

  /// Where the person is in each phone tab (Studio redesign D15): the shell's
  /// tab bar and Android's Back read the same stacks.
  final _phoneTabs = PhoneTabs();

  /// The Marshal page on screen, as the device remembers it (marshal-page P4),
  /// and the minute that keeps its time fresh while it stays there.
  Place? _marshalSeenPlace;
  Timer? _marshalSeenTick;

  /// What a person has typed on each item's asks, so the pane, the list's
  /// sheet and the item's page hold one answer.
  final _askDrafts = <String, WorkItemAskDraft>{};

  WorkItemAskDraft _askDraft(String host, String itemID) =>
      _askDrafts['$host/$itemID'] ??= WorkItemAskDraft();

  /// The Floor's open item, with the host it lives on: a reading id can exist on
  /// two hosts, so the selection names the pair (floor-attention D5, D6).
  ({String host, String id})? _floorSelection;
  String? _floorProjectFilter;
  String? _floorHostFilter;

  /// The device's choice of Now's view on a phone: 'list' or 'triage' (R6 T3),
  /// kept in the preference store.
  late String _nowMode =
      widget.services.preferences.readPreference?.call(nowModePreference) ==
          'triage'
      ? 'triage'
      : 'list';

  /// Which groups of the Floor's attention list a person has folded (D10). It
  /// is this device's, read from and kept in the preference store, so a reload
  /// opens on the same list.
  ///
  /// The folding choices this device kept, by group key. Empty when it kept
  /// none, which leaves every group to the default its width and grouping give
  /// it — only the screen knows the width, so it resolves them.
  late Map<String, bool> _floorFoldOverrides = _readFloorFolded();

  Map<String, bool> _readFloorFolded() => floorFoldedOf(
    widget.services.preferences.readPreference?.call(floorFoldedPreference),
  );

  /// What *Ask Marshal* and *Discuss with Marshal* are bringing to each host's
  /// conversation. It is kept here because the address carries an id and not
  /// prose; the conversation takes it once, and nothing here is sent.
  final _marshalAsks = MarshalAsks();

  /// The one `NowAskDesk` the Studio hands to Now, Work and the command palette
  /// (R7), so an action pressed from any of them is the same controller's —
  /// its confirmation, form and refusal included. It outlives a place change
  /// and is rebuilt with the screen, so a command in flight is never lost.
  late final _paletteDesk = NowAskDesk(
    onChanged: () {
      if (mounted) setState(() {});
    },
  );

  /// What each thread's screen keeps between visits: the density, the browse
  /// cursor, the folds and the draft a person chose, by host, thread and child
  /// (supervision D3: Back restores the parent's position, selection and
  /// drafts). It is the shell's because the place that draws it is rebuilt
  /// every time Back returns to it.
  final _threadViews = <String, ThreadViewState>{};

  /// The child each parent keeps open beside it, by host and thread, so Back
  /// from the child's own page puts the same child back beside the parent
  /// (supervision D3).
  final _sideChildren = <String, int>{};

  /// One thread's view state, by host, thread and child: a child's is its own,
  /// never its parent's, and a person's first visit takes the density they
  /// chose in Settings.
  ThreadViewState _threadView(
    String host,
    String id,
    int subagent,
    Density density,
  ) {
    final key = '$host/$id/$subagent';
    return _threadViews[key] ??= (ThreadViewState()..density = density);
  }

  /// Remembers the child open beside a parent, or forgets it when it closes.
  void _rememberSideChild(String host, String id, int? subagent) {
    final key = '$host/$id';
    if (subagent == null) {
      _sideChildren.remove(key);
    } else {
      _sideChildren[key] = subagent;
    }
  }

  /// The window the Floor's Timeline view draws (floor-attention D8), read
  /// from and kept in the preference store so a reload opens on the same one.
  late FloorRange _floorRange = floorRangeOf(
    widget.services.preferences.readPreference?.call(floorRangePreference),
  );

  /// The view the Floor is showing, as the screen last reported it. Only the
  /// Timeline reads every shown item's timeline (D8), so the reads follow this
  /// rather than running on every poll for every row.
  FloorView _floorView = FloorView.list;
  String? _floorQueueChain;

  /// The host scope the shell's switcher names, or null for every host: what
  /// the fleet-wide reads are scoped to (remote-studio F06). It is kept here
  /// because the readers live here, and a scope narrowed to one daemon must
  /// stop adding the others up.
  String? _scope;
  bool _read = false;
  String? _failure;
  int _readGeneration = 0;

  /// Whether the app has been in the background since the last resume, so a
  /// resume can tell a return from the background (a real reconnect) from a
  /// regained focus (an alt-tab, a browser tab clicked again), which must not
  /// redial anything.
  ///
  /// It is a flag rather than the last state seen: the framework synthesises
  /// the states in between, so `resumed` is preceded by `inactive` on a
  /// desktop restore and on the web as well as by a regained focus.
  bool _backgrounded = false;
  int _reportGeneration = 0;
  Set<String>? _reportHosts;

  /// The place the daemon remembers the person was in, offered as Continue to a
  /// device that has never opened that project (remote Studio plan 3, task 2).
  ///
  /// Null until the read answers, and when it answers nothing — no daemon, no
  /// operator record, or an older daemon without the routes. Nothing is then
  /// drawn, so the entry is exactly what it was before the record existed.
  SharedPlace? _continueAt;
  bool _continueRead = false;

  /// The place Settings was entered from, so its Back row returns there
  /// (F2: Settings is a place, and Back leaves it the way it was entered).
  Place? _beforeSettings;

  /// The audit feed the last read answered, each event with its source and
  /// read time: the Overview's activity feed. Empty when no read has
  /// succeeded.
  FleetAudit _audit = const FleetAudit();

  /// The spend figures' day series and role split, over the hosts the last
  /// read asked; null when no read has succeeded.
  FleetUsage? _spendByDay;
  FleetUsage? _spendByRole;

  /// The usage ledger read by project over the same hosts: what the projects
  /// table joins for its spend column. Null when no read has succeeded.
  FleetUsage? _spendByProject;

  /// The one guard every place leaving this screen consults: the shell asks
  /// it, and a place that edits watches the models it holds (F7 decision 3).
  final _unsaved = UnsavedGuard();

  /// The node the sidebar's search field draws its keyboard from. The screen
  /// owns it so `⌘K` can put the keyboard there from anywhere — including
  /// from inside another text field, which loses nothing typed by moving
  /// focus.
  final _searchFocus = FocusNode();

  /// The plan runs this screen opened, by agent id (F6 decision 11). A run is
  /// an agent's session, so the agent id is its identity.
  final _runs = <String, model.ThreadRef>{};

  /// The digest each run this screen opened carried, by agent id: a run a
  /// project page lists is drawn from the list's own digest rather than a
  /// second read.
  final _runDigests = <String, Map<String, dynamic>>{};

  /// One host's queue, built the first time the Floor shows it and kept for
  /// this screen's lifetime, as the sections' host-scoped models are. A
  /// disposed cache is never used again: the screen is gone with it.
  late final PerHost<QueueModel> _queues = PerHost<QueueModel>(
    (host) => widget.services.factory.queueFor!(host),
    dispose: (queue) => queue.dispose(),
  );

  /// The hosts whose queue has been read once. The read is kicked after the
  /// frame, so a queue that answers from inside a build cannot notify its
  /// listener mid-build, and a rebuild never starts a second one.
  final _queueReads = <String>{};

  /// [host]'s queue, or null when this build wires none. The first read is
  /// kicked once per host.
  QueueModel? _queueFor(String host) {
    if (widget.services.factory.queueFor == null) return null;
    final queue = _queues.of(host);
    if (_queueReads.add(host)) {
      scheduleMicrotask(() => unawaited(queue.refresh()));
    }
    return queue;
  }

  /// How often the Floor reads a host's daemon update again while it shows it
  /// (fast restart, R8). The model's own watch polls a pending operation at
  /// the same cadence; this is what lets the Floor see a restart the host
  /// began after its first read, which one read per host never would.
  static const _drainRefreshEvery = Duration(seconds: 15);

  /// When the Floor last read each host's daemon update, by host name. The
  /// read is kicked after the frame and again once the answer it holds is a
  /// refresh old, and never while a read is still out.
  final _drainKickedAt = <String, DateTime>{};

  /// Wakes the Floor once the hosts it shows are due a read again. The host's
  /// own answer is what moves the row: nothing is inferred here.
  Timer? _drainReread;

  /// [host]'s daemon update as the Studio last read it, kicking a read when
  /// nothing has been read for it or the last answer is a refresh old. Null in
  /// a build that cannot reach a host's drain.
  HostDrain? _drainOf(String host) {
    final observe = widget.services.factory.observeDrain;
    final drain = widget.services.factory.drainFor?.call(host);
    if (observe == null) return drain;
    final now = widget.services.fleet.store.now;
    final kicked = _drainKickedAt[host];
    if ((kicked == null || now.difference(kicked) >= _drainRefreshEvery) &&
        drain?.reading != true) {
      _drainKickedAt[host] = now;
      scheduleMicrotask(() => unawaited(observe(host)));
      _armDrainReread();
    }
    return drain;
  }

  /// Sets one wake-up for [_drainRefreshEvery] from now, so the hosts the
  /// Floor shows are read again even when nothing else tells it: a daemon that
  /// begins a restart says nothing to this app until it is asked.
  void _armDrainReread() {
    if (_drainReread != null || _drainKickedAt.isEmpty) return;
    _drainReread = Timer(_drainRefreshEvery, () {
      _drainReread = null;
      if (!mounted) return;
      setState(() {});
    });
  }

  /// Opens the approve-together sheet over one host's drafts (queue spec
  /// §5.3): every draft, or the group an ask named.
  ///
  /// [reviewed] confines the sheet to the exact set Marshal's proposal review
  /// approved (plan 06-proposals task 2): its host, its project, its ordered
  /// ids and the version each was read at. The sheet then offers that set
  /// alone — the host's other drafts are not its to approve — and rechecks it
  /// before anything is sent, refusing a set that changed. [recheck] answers
  /// what no longer matches in words; null reads this host's items again.
  ///
  /// Null [reviewed] is the Floor's ordinary host-wide sheet, which this
  /// leaves exactly as it was.
  /// Reads the reviewed set again before anything is sent (plan 06-proposals
  /// task 2 step 3): the host's items are read again, the operator's
  /// permission to approve in the reviewed project is read again, and the
  /// read's own freshness is named. Empty is the only answer an approval may
  /// be sent on; a refusal refreshes the review behind the sheet so the
  /// person reads the changed set.
  Future<List<String>> _recheckReviewedSet(
    String host,
    MarshalReviewedSet reviewed,
    FactoryStore factory,
  ) async {
    var canApprove = true;
    final read = widget.services.marshal.canApproveMarshal;
    final root = reviewed.projectRoot.trim();
    if (read != null && root.isNotEmpty) {
      try {
        canApprove = await read(host, root);
      } catch (_) {
        // A permission read that failed is not a denial this screen can
        // claim: the bridge remains the authority.
        canApprove = true;
      }
    }
    await factory.refresh(host);
    return reviewedSetChanges(
      reviewed,
      factory.items(host: host),
      canApprove: canApprove,
      readFailure: factory.failure(host),
    );
  }

  /// The set a Marshal review approved, on its way to the review page: the
  /// only drafts that may be approved together there, at the versions read.
  ({String host, String? submission, MarshalReviewedSet set})? _reviewed;

  /// Opens the review page on the first draft of a submission, or of a
  /// reviewed set: what every list that offers approval opens (issue drafts
  /// I1).
  Future<void> _reviewDrafts(
    String host,
    String? submissionID, {
    MarshalReviewedSet? reviewed,
    // The sheet reads the set again itself before anything is sent.
    Future<List<String>> Function()? recheck,
  }) async {
    final factory = widget.services.factory.factory;
    if (factory == null) return;
    if (reviewed != null) {
      final notice = reviewedSetOnHost(reviewed, host);
      if (notice != null) {
        setState(() => _notice = notice);
        return;
      }
    }
    final waiting = [
      for (final item in factory.items(host: host))
        if (item.state == 'draft') item,
    ];
    final named = reviewed != null
        ? [
            for (final id in reviewed.orderedIds)
              ...waiting.where((item) => item.id == id),
          ]
        : [
            for (final item in waiting)
              if (submissionID == null || item.submission?.id == submissionID)
                item,
          ];
    if (reviewed != null && named.isEmpty) {
      setState(() {
        _notice = 'The drafts you reviewed are no longer waiting approval.';
      });
      return;
    }
    _reviewed = reviewed == null
        ? null
        : (host: host, submission: submissionID, set: reviewed);
    final first = named.firstOrNull;
    _go(
      first == null
          ? const Place.review()
          : Place.review(host: host, id: first.id),
    );
  }

  /// Opens [place]'s review in the sheet over the page. [writeAddress] false
  /// when the router already wrote the address; otherwise opening pushes an
  /// entry and moving to another draft replaces it.
  void _showReview(Place place, {bool writeAddress = true}) {
    if (widget.services.factory.factory == null) return;
    final open = _review.value != null;
    if (open && _review.value == place) return;
    _review.value = place;
    _reviewSteps.value = null;
    if (writeAddress) _writeAddress(place, replace: open);
    if (!open) _scheduleReviewSheet();
  }

  /// Opens the review sheet after the frame that asked for it: a sheet is a
  /// route, and one cannot be pushed while the tree builds.
  void _scheduleReviewSheet() {
    if (_reviewOpening || _reviewRoute != null) return;
    _reviewOpening = true;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _reviewOpening = false;
      if (!mounted || _review.value == null || _reviewRoute != null) return;
      unawaited(_presentReviewSheet());
    });
  }

  Future<void> _presentReviewSheet() async {
    final generation = ++_reviewGeneration;
    _reviewRoute = null;
    final store = widget.services.factory.factory;
    if (store == null) return;
    await Sheet.showLive<void>(
      context,
      listenable: Listenable.merge([_review, _reviewSteps, store]),
      build: (context) => _reviewSheet(generation, store),
    );
    // Navigation closed the sheet and wrote the address of the place it went
    // to: this sheet's closing must not write over it.
    if (!mounted || generation != _reviewGeneration) return;
    _reviewRoute = null;
    _reviewSteps.value = null;
    if (_review.value == null) return;
    // The sheet closed by itself (Close, Escape, a click outside, or its own
    // last draft leaving): the page behind keeps its address.
    _review.value = null;
    _writeAddress(_place, replace: true);
  }

  /// Closes the review sheet and any confirmation above it, without writing
  /// the page's address: whatever is leaving writes its own. [deferred] is for
  /// a router rebuild, where opening or removing a route is not allowed while
  /// the tree builds.
  void _exitReview({bool deferred = false}) {
    if (_review.value == null && _reviewRoute == null && !_reviewOpening) {
      return;
    }
    if (deferred) {
      _reviewOpening = false;
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) _exitReview();
      });
      return;
    }
    _reviewGeneration++;
    _reviewOpening = false;
    _review.value = null;
    _reviewSteps.value = null;
    final route = _reviewRoute;
    _reviewRoute = null;
    if (route != null && route.isActive) {
      final navigator = Navigator.of(context, rootNavigator: true);
      navigator.popUntil((each) => identical(each, route) || each.isFirst);
      if (route.isActive) navigator.removeRoute(route);
    }
  }

  /// Closes the review sheet as its own Close does: the sheet's completion
  /// writes the page's address back.
  void _closeReviewSheet() {
    final route = _reviewRoute;
    if (route != null && route.isActive) {
      Navigator.of(context, rootNavigator: true).removeRoute(route);
    } else {
      Navigator.of(context, rootNavigator: true).maybePop();
    }
  }

  /// The review of a draft in a sheet (issue drafts I1 to I7): the review's
  /// own widgets, with the scopes the Thread tab and its links need, which
  /// the sheet route outside the shell does not inherit.
  Sheet _reviewSheet(int generation, FactoryStore store) {
    final place = _review.value ?? const Place.review();
    final navigation = PlaceNavigation(
      go: _go,
      replace: _replacePlace,
      unsaved: _unsaved,
      host: _scope,
    );
    return Sheet(
      title: draftReviewTitle,
      headerTrailing: _reviewSteps.value,
      scrollable: false,
      fullHeightNarrow: true,
      fullHeightWide: true,
      maxWidth: Layout.reviewSheet,
      child: _ReviewRouteProbe(
        onRoute: (route) {
          if (mounted && generation == _reviewGeneration) {
            _reviewRoute = route;
          }
        },
        child: StudioScope(
          services: widget.services,
          child: LinkScope(
            open: _go,
            factory: store,
            child: _reviewPlace(place, navigation),
          ),
        ),
      ),
    );
  }

  /// The review (issue drafts I1 to I7) over the shell's own stores.
  Widget _reviewPlace(Place place, PlaceNavigation navigation) {
    final factory = widget.services.factory.factory;
    if (factory == null) return const SizedBox.shrink();
    final talks = widget.services.talks;
    return ReviewPlace(
      factory: factory,
      host: place.host,
      id: place.id,
      steps: _reviewSteps,
      now: widget.services.fleet.store.now,
      onOpen: (draft) =>
          _showReview(Place.review(host: draft.host, id: draft.id)),
      onClose: _closeReviewSheet,
      approveBlocked: (host) =>
          (_queueFor(host)?.paused ?? false) ? pauseActionNote : null,
      reach: (host, {required held}) {
        final reach = widget.services.fleet.store.hosts
            .where((each) => each.name == host)
            .firstOrNull
            ?.reach
            .name;
        return switch (reach) {
          'unauthorized' => StateKind.unauthorized,
          _ when held => StateKind.stale,
          'unreachable' => StateKind.unavailable,
          _ => StateKind.error,
        };
      },
      askForChange: _askMarshalFor,
      conversationFor: talks == null
          ? null
          : (host, threadID) =>
                (context) => PageBarScope.muted(
                  child: TopBarScope(
                    bar: ({
                      required title,
                      parentLabel,
                      onParent,
                      views,
                      subtitle,
                      extras = const [],
                      facts = const [],
                      actions = const [],
                    }) => const SizedBox.shrink(),
                    child: TalkPage(
                      key: ValueKey('review-talk/$host/$threadID'),
                      desk: talks,
                      host: host,
                      id: threadID,
                      work: _talkWork(navigation),
                      onOpen: navigation.go,
                      asks: widget.services.attention.inbox.asks,
                      onAnswer: widget.services.attention.inbox.answer,
                      now: widget.services.fleet.store.now,
                    ),
                  ),
                ),
      togetherLabel: (host, waiting) {
        if (_queueFor(host) == null) return null;
        final reviewed = _reviewed;
        if (reviewed != null && reviewed.host == host) {
          final count = reviewed.set.orderedIds
              .where((id) => factory.byId(host, id)?.state == 'draft')
              .length;
          if (count > 0) {
            return 'Approve the $count reviewed '
                '${count == 1 ? 'draft' : 'drafts'} together';
          }
        }
        return waiting > 1 ? 'Approve $waiting drafts together' : null;
      },
      onTogether: (host, submissionID) async {
        final reviewed = _reviewed;
        final set = reviewed != null && reviewed.host == host ? reviewed : null;
        await _openApproveTogether(
          host,
          set == null ? submissionID : set.submission,
          reviewed: set?.set,
        );
        final id = place.id;
        if (mounted &&
            id != null &&
            _review.value == place &&
            factory.byId(host, id)?.state != 'draft') {
          _showReview(const Place.review());
        }
      },
    );
  }

  Future<void> _openApproveTogether(
    String host,
    String? submissionID, {
    MarshalReviewedSet? reviewed,
    Future<List<String>> Function()? recheck,
  }) async {
    final factory = widget.services.factory.factory;
    final queue = _queueFor(host);
    if (factory == null || queue == null) return;
    // A reviewed set belongs to one host: a set naming another host is not
    // this host's to approve, so nothing is opened for it.
    if (reviewed != null) {
      final notice = reviewedSetOnHost(reviewed, host);
      if (notice != null) {
        setState(() => _notice = notice);
        return;
      }
    }
    // The drafts as the store holds them now: the sheet asks again whenever
    // the factory changes, so what it lists is not what was there when it
    // opened.
    String titleOf(String id) {
      for (final item in factory.items(host: host)) {
        if (item.id == id) return _itemTitle(item.id, item.title);
      }
      return id;
    }

    List<ApproveDraft> draftsNow() {
      final items = factory.items(host: host);
      final drafts = [
        for (final item in items)
          if (item.state == 'draft')
            ApproveDraft(
              id: item.id,
              title: titleOf(item.id),
              needs: [
                for (final id in item.needs ?? const <String>[]) titleOf(id),
              ],
              notAlongside: [
                for (final id in item.notAlongside ?? const <String>[])
                  titleOf(id),
              ],
              // The submission is read field by field: the wire type belongs
              // to `client/`, which `ui/` never imports (`boundary_test.dart`).
              submission: item.submission == null
                  ? null
                  : ApproveSubmission(
                      id: item.submission!.id,
                      title: item.submission!.title,
                      position: item.submission!.position,
                      size: item.submission!.size,
                    ),
              // The draft's derived priority, read from the bridge's status when
              // it served one, else its own stored tier (factory queue priority
              // D2, D8). A draft's effective tier can still be inherited.
              priority: _priorityInfoOf(
                host,
                id: item.id,
                ownPriority: item.priority,
              ),
            ),
      ];
      if (reviewed == null) return drafts;
      // The reviewed set is the only set the Marshal sheet offers: the drafts
      // the review read, in the review's own order. The host's other drafts
      // are not its to approve.
      final byId = {for (final draft in drafts) draft.id: draft};
      return [for (final id in reviewed.orderedIds) ?byId[id]];
    }

    if (draftsNow().isEmpty) {
      // A reviewed set whose drafts have all left the read has nothing to
      // send, and the review behind the sheet says what changed.
      if (reviewed != null) {
        setState(() {
          _notice = 'The drafts you reviewed are no longer waiting approval.';
        });
      }
      return;
    }
    await showApproveTogetherSheet(
      context,
      listenable: factory,
      build: () => ApproveTogetherSheet(
        drafts: draftsNow(),
        // A reviewed set is approved at the versions the review read, never at
        // whatever version happens to be on hand.
        approve: reviewed == null
            ? queue.approveTogether
            : (ids) => queue.approveTogether(ids, versions: reviewed.versions),
        reviewed: reviewed,
        // Membership, versions, authority and freshness are read again before
        // anything is sent: a set that no longer matches is refused, and the
        // review left behind the sheet is what the person reads next.
        recheck: reviewed == null
            ? null
            : (recheck ?? () => _recheckReviewedSet(host, reviewed, factory)),
        onRefresh: () {
          unawaited(factory.refresh(host));
          final latest = _queueFor(host);
          if (latest != null) unawaited(latest.refresh());
        },
        initialSubmission: submissionID,
        // A submission that went wrong together is thrown away together
        // (factory-authoring 1 §4.3): the same all-or-nothing request the item
        // page's own action sends, and the Floor says how many went. A refusal
        // is rethrown to the sheet, which keeps the drafts and shows why.
        onDiscard: (ids, reason) async {
          final ended = await factory.discardMany(host, ids, reason: reason);
          if (!mounted || ended.isEmpty) return;
          setState(() {
            _notice = ended.length == 1
                ? 'Discarded 1 draft'
                : 'Discarded ${ended.length} drafts';
          });
        },
        // The edges sheet answers ids; a row shows the titles, so the draft
        // comes back with its edges in the words the list reads.
        onEditEdges: (id) async {
          final saved = await _editEdges(host, id);
          if (saved == null) return null;
          for (final draft in draftsNow()) {
            if (draft.id != id) continue;
            return ApproveDraft(
              id: draft.id,
              title: draft.title,
              needs: [for (final need in saved.needs) titleOf(need)],
              notAlongside: [
                for (final other in saved.notAlongside) titleOf(other),
              ],
              submission: draft.submission,
              priority: draft.priority,
            );
          }
          return null;
        },
        // A whole submission's unapproved drafts are moved to one tier in the
        // batch request (factory queue priority D5, D8). The factory store keeps
        // the answer and notifies the sheet; the queue is read again so a Floor
        // behind it shows the move.
        onSetSubmissionPriority: (ids, priority) async {
          try {
            await factory.setPriorityBatch(host, ids, priority);
            final latest = _queueFor(host);
            if (latest != null) unawaited(latest.refresh());
            return null;
          } catch (error) {
            return describeFailure(error);
          }
        },
      ),
    );
  }

  /// One item's derived priority from the bridge's status when it served one,
  /// else its own stored tier (factory queue priority D2). The donor title is
  /// resolved from the same list the sheet draws its rows from.
  PriorityInfo _priorityInfoOf(
    String host, {
    required String id,
    String? ownPriority,
  }) {
    final status = widget.services.factory.factory?.statusOf(host, id);
    final donor = (status?.inheritedFrom ?? '').trim();
    String? donorTitle;
    if (donor.isNotEmpty) {
      final other = widget.services.factory.factory?.byId(host, donor);
      final name = other?.title.trim() ?? '';
      donorTitle = name.isEmpty ? donor : name;
    }
    return PriorityInfo.fromWire(
      priority: status?.priority ?? ownPriority,
      effectivePriority: status?.effectivePriority,
      inheritedFrom: status?.inheritedFrom,
      inheritedFromTitle: donorTitle,
    );
  }

  /// Opens the edges sheet for one order (queue spec §5.1) and answers the
  /// edges it kept, or null when it was closed without saving. The candidates
  /// are the other orders of the same repository, because an edge never
  /// crosses repositories.
  Future<Edges?> _editEdges(String host, String itemID) async {
    final factory = widget.services.factory.factory;
    final queue = _queueFor(host);
    if (factory == null || queue == null) return null;
    final items = factory.items(host: host);
    String? title;
    var needs = const <String>[];
    var notAlongside = const <String>[];
    var started = true;
    var repository = '';
    for (final item in items) {
      if (item.id != itemID) continue;
      title = _itemTitle(item.id, item.title);
      needs = item.needs ?? const <String>[];
      notAlongside = item.notAlongside ?? const <String>[];
      // A draft has not started: its needs are still its own to set. An order
      // that left the plan stage already made its base from them.
      started = item.state != 'draft';
      repository = item.repoID.isNotEmpty ? item.repoID : item.projectRoot;
    }
    if (title == null) return null;
    final candidates = [
      for (final item in items)
        if (item.id != itemID &&
            !isHistoricalItem(item) &&
            (item.repoID.isNotEmpty ? item.repoID : item.projectRoot) ==
                repository)
          EdgeCandidate(id: item.id, title: _itemTitle(item.id, item.title)),
    ]..sort((a, b) => a.title.toLowerCase().compareTo(b.title.toLowerCase()));
    return showEdgesSheet(
      context,
      EdgesSheet(
        subject: EdgesSubject(
          id: itemID,
          title: title,
          needs: needs,
          notAlongside: notAlongside,
          started: started,
        ),
        candidates: candidates,
        onSave: (edges) async {
          try {
            await queue.setEdges(
              itemID,
              needs: edges.needs,
              notAlongside: edges.notAlongside,
            );
          } catch (error) {
            return describeFailure(error);
          }
          // The model keeps the bridge's refusal in its own words, which is
          // what the sheet shows under the list.
          return queue.failureOf(itemID);
        },
      ),
    );
  }

  /// A title to show for one order: its own, or its id when it has none.
  static String _itemTitle(String id, String title) {
    final name = title.trim();
    return name.isEmpty ? id : name;
  }

  @override
  void initState() {
    super.initState();
    // The app is watched on every platform: a phone is put down and picked up
    // again, and a desktop window is minimised, and what the background
    // dropped has to be dialled again (native apps 3, task 2).
    WidgetsBinding.instance.addObserver(this);
    // A host the fleet stops listing keeps no queue here: the store notifies
    // precisely when the registry adds or drops a host, so this is where the
    // cache is pruned rather than only on a screen-wide re-read.
    widget.services.fleet.store.addListener(_pruneQueues);
    if (_current.kind == PlaceKind.review) {
      _review.value = _current;
      _written = _current;
      _current = const Place.floor();
    }
    _adoptStartPage();
    if (_review.value != null) _scheduleReviewSheet();
    _reread();
  }

  /// Follows the place the router gives this screen (architecture.md §3): a
  /// Back, a Forward, a reload or a link each rebuilds the screen with the
  /// place its address names.
  @override
  void didUpdateWidget(Studio oldWidget) {
    super.didUpdateWidget(oldWidget);
    final next = widget.initialPlace;
    if (next == oldWidget.initialPlace) return;
    _routeGeneration++;
    // The open review already has the address the router just delivered.
    if (next.kind == PlaceKind.review) {
      if (_review.value == next) {
        _written = next;
        return;
      }
      // An address that names a review opens it over Work (RS6), the same as
      // one that started the Studio: the page behind it is the Floor, so
      // closing the sheet lands on Work rather than on whatever page the
      // person was on before the address arrived. That replaces the page on
      // screen, so the unsaved-edits guard is asked first.
      unawaited(_adoptRoutedReview(next));
      return;
    }
    final hadReview =
        _review.value != null || _reviewRoute != null || _reviewOpening;
    if (next == _place) {
      _written = next;
      if (hadReview) _exitReview(deferred: true);
      return;
    }
    if (hadReview) _exitReview(deferred: true);
    if (!_unsaved.hasUnsavedEdits) {
      _adoptPlace(next);
      return;
    }
    unawaited(_adoptRouted(next));
  }

  /// Opens the place the page's own address named when the screen started, and
  /// keeps the one line to show when the link was written for a Studio this
  /// build no longer has (F8 decision 2).
  ///
  /// A screen that was handed a place — a test, the tray — is followed the
  /// same way; the router owns the history either way (architecture.md §3).
  void _adoptStartPage() {
    final page = widget.startPage;
    if (page == null) return;
    // A redirected start page (D4: `/overview` is Now) is not adopted: the
    // router already opened the place it redirected to, and re-adopting here
    // would draw the old place. A later push builds this screen again, so
    // this is also what keeps a stale start page from overriding it.
    if (widget.routed && widget.initialPlace != page.place) return;
    _written = page.place;
    _notice = page.notice;
    if (page.place.kind == PlaceKind.review) {
      // A review opens over Work: the page behind it is the Floor.
      _place = const Place.floor();
      _floorSelection = null;
      _review.value = page.place;
      return;
    }
    _review.value = null;
    _place = page.place;
    _floorSelection = page.place.floorItem;
    _floorView = _workViewOf(page.place) ?? _floorView;
  }

  /// Opens a review address the router delivered, asking the unsaved guard
  /// first because the page behind the sheet is replaced by the Floor; a
  /// person who keeps editing stays put, and the address is put back to the
  /// place still on screen.
  Future<void> _adoptRoutedReview(Place next) async {
    final generation = _routeGeneration;
    // The router delivers the address while its screen builds, and the guard's
    // question and the sheet are routes of the navigator: neither is pushed
    // until the frame is over.
    await WidgetsBinding.instance.endOfFrame;
    // The awaits here outlast a frame and can outlast a person answering the
    // guard. A newer address the router delivered in that time has already
    // adopted itself, so this one is stale and must leave the screen alone.
    if (!mounted || generation != _routeGeneration) return;
    if (_unsaved.hasUnsavedEdits) {
      // The answer is asked without discarding, so a stale one throws nothing
      // away: only an answer the router has not moved past discards the edit.
      final leave = await _unsaved.ask(context);
      if (!mounted || generation != _routeGeneration) return;
      if (!leave) {
        _written = _place;
        openLocation(context, locationOf(_place), replace: true);
        return;
      }
      _unsaved.discardAll();
    }
    _written = next;
    setState(() {
      _place = const Place.floor();
      _floorSelection = null;
    });
    _showReview(next, writeAddress: false);
  }

  /// Makes [next] the place on screen without asking the guard: the address
  /// already names it.
  void _adoptPlace(Place next) {
    _written = next;
    setState(() {
      _notice = null;
      _place = next;
      _floorSelection = next.floorItem;
      _floorView = _workViewOf(next) ?? _floorView;
    });
  }

  /// Moves to the place a router navigation arrived at, asking the unsaved
  /// guard first; a person who keeps editing stays put, and the address is put
  /// back to the place still on screen.
  Future<void> _adoptRouted(Place next) async {
    if (!await _mayLeave()) {
      if (!mounted) return;
      _written = _place;
      openLocation(context, locationOf(_place), replace: true);
      return;
    }
    if (!mounted) return;
    _adoptPlace(next);
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    widget.services.fleet.store.removeListener(_pruneQueues);
    _tuiNoticeTimer?.cancel();
    _drainReread?.cancel();
    _marshalSeenTick?.cancel();
    _marshalSeenTick = null;
    _stampMarshal();
    _unsaved.dispose();
    for (final queue in _laneQueues) {
      queue.removeListener(_lanesChanged);
    }
    _searchFocus.dispose();
    _queues.dispose();
    // The views outlive no place: each is released once nothing draws it.
    for (final view in _threadViews.values) {
      view.dispose();
    }
    _threadViews.clear();
    _marshalAsks.dispose();
    for (final draft in _askDrafts.values) {
      draft.dispose();
    }
    _paletteDesk.dispose();
    _review.dispose();
    _reviewSteps.dispose();
    // The outline reader was built beside the factory store in main and has
    // no other owner, so it ends with the shell that reads it.
    widget.services.factory.outline?.dispose();
    super.dispose();
  }

  /// Remembers the Marshal page on screen now, or the one just left
  /// (marshal-page P2, P4). A place outside Marshal stamps the page left and
  /// remembers nothing of its own; the Marshal page stays fresh on a minute's
  /// tick for as long as it is on screen.
  void _marshalOn(Place place) {
    final desk = widget.services.talks;
    if (desk == null) return;
    // A hidden window is not showing the page, whatever it rebuilds behind the
    // scenes: a fleet or thread update must not restamp it as fresh while the
    // person is away (marshal-page P4). Returning from the background re-arms
    // it after clearing the flag.
    if (_backgrounded) return;
    if (place.kind != PlaceKind.marshal) {
      final left = _marshalSeenPlace;
      if (left == null) return;
      _marshalSeenPlace = null;
      _marshalSeenTick?.cancel();
      _marshalSeenTick = null;
      desk.returning.seen(left);
      return;
    }
    if (_marshalSeenPlace == place) return;
    _marshalSeenPlace = place;
    desk.returning.seen(place);
    _marshalSeenTick?.cancel();
    _marshalSeenTick = Timer.periodic(const Duration(minutes: 1), (_) {
      final at = _marshalSeenPlace;
      if (at != null) desk.returning.seen(at);
    });
  }

  /// Stamps the Marshal page the window was on when it was hidden.
  void _stampMarshal() {
    final at = _marshalSeenPlace;
    if (at != null) widget.services.talks?.returning.seen(at);
  }

  /// The app left the foreground, or came back to it.
  ///
  /// Coming back is the one that matters: an Android app in the background has
  /// its connections dropped under it, and the Studio must not sit on a stream
  /// that is no longer connected or on a Floor that is minutes old (native apps
  /// 3, task 2). The streams are dialled again, and the fleet is read once —
  /// nothing is reloaded, so the place, the drafts and the open session stay as
  /// they were.
  ///
  /// Only a return from the *background* counts. Every regained focus reports
  /// `inactive → resumed` — an alt-tab on a desktop, a return to a browser tab
  /// — and redialling every host's stream and re-reading the fleet on each of
  /// those would make an app that reconnects whenever a window is clicked.
  ///
  /// The backgrounding is remembered as a flag rather than read back from the
  /// state that arrived last, because the framework does not deliver only the
  /// states a device reports: `_generateStateTransitions` in
  /// `services/binding.dart` walks the intermediate states and notifies every
  /// observer of each one. A real return from the background on Android is
  /// dispatched `paused → resumed`, but on a desktop restore and on the web it
  /// is `hidden → inactive → resumed`, so the state before `resumed` is
  /// `inactive` — the very state a regained focus reports. A flag the walk
  /// cannot disturb is what tells the two apart.
  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state != AppLifecycleState.resumed) {
      // `paused` (Android, iOS) and `hidden` (the desktop and the web) are the
      // states that mean the screen stopped being used rather than merely
      // losing the keyboard, so those are the ones a resume answers.
      if (state == AppLifecycleState.paused ||
          state == AppLifecycleState.hidden) {
        _backgrounded = true;
        // The window is hidden: the Marshal page was left when it stopped
        // being seen (marshal-page P4). The minute tick stops too, so a hidden
        // window does not keep stamping the page as fresh.
        _stampMarshal();
        _marshalSeenPlace = null;
        _marshalSeenTick?.cancel();
        _marshalSeenTick = null;
      }
      return;
    }
    // `inactive` alone — a regained focus — leaves the flag clear, so nothing
    // is dialled when a window is clicked or a tab returned to.
    if (!_backgrounded) return;
    _backgrounded = false;
    // The Marshal page is on screen again: stamp it and start the tick again.
    _marshalOn(_place);
    unawaited(_resumed());
  }

  /// Reconnects what the background dropped, and reads the fleet once.
  Future<void> _resumed() async {
    try {
      await widget.services.places.onResumed?.call();
    } catch (_) {
      // A host that will not answer is the fleet's own state to report; a
      // failed reconnect is not an error to draw over the place the person
      // left open.
    }
    if (!mounted) return;
    await _reread();
  }

  /// Reads the place the daemon remembers the person was in (remote Studio plan
  /// 3, task 2), once per window.
  ///
  /// It is read after the fleet, because the daemon it is asked of is one the
  /// fleet names. A failure is not the screen's: the memory swallows it and
  /// answers nothing, so a daemon that keeps no operator record, an older
  /// daemon without the route, and an unreachable one all leave the entry
  /// exactly as it was.
  Future<void> _readContinue() async {
    if (_continueRead) return;
    _continueRead = true;
    final place = await _memory.continueTo();
    if (!mounted || place == null) return;
    setState(() => _continueAt = place);
  }

  Future<void> _reread() async {
    final generation = ++_readGeneration;
    String? failure;
    try {
      await widget.services.places.read?.call();
    } catch (error) {
      failure = describeFailure(error);
    }
    if (!mounted || generation != _readGeneration) return;
    // The fleet's shape has just been read: a host it no longer lists keeps no
    // queue here, so a screen left open for hours does not hold a model per
    // host that ever appeared.
    _pruneQueues();
    setState(() {
      _read = true;
      _failure = failure;
    });
    unawaited(_readContinue());
    _rereadReports();
  }

  /// Forgets the queue of every host the fleet no longer lists, and when its
  /// daemon update was last read: a host that left the fleet is read for
  /// nothing.
  void _pruneQueues() {
    if (_drainKickedAt.isNotEmpty) {
      final live = {
        for (final host in widget.services.fleet.store.hosts) host.name,
      };
      for (final name in _drainKickedAt.keys.toList(growable: false)) {
        if (!live.contains(name)) _drainKickedAt.remove(name);
      }
    }
    if (_queueReads.isEmpty) return;
    final live = {
      for (final host in widget.services.fleet.store.hosts) host.name,
    };
    for (final name in _queueReads.toList(growable: false)) {
      if (live.contains(name)) continue;
      _queueReads.remove(name);
      _queues.forget(name);
    }
  }

  /// The hosts the fleet-wide reads are scoped to (F06): the switcher's host
  /// when it names one this fleet lists, and every listed host otherwise — a
  /// remembered name discovery no longer finds is not an error, and reads as
  /// "All hosts" exactly as [placeHost] answers it.
  Set<String> _reportScope() {
    final hosts = widget.services.fleet.store.hosts;
    final scope = _scope;
    if (scope != null && hosts.any((host) => host.name == scope)) {
      return {scope};
    }
    return {for (final host in hosts) host.name};
  }

  /// Reads the fleet-wide figures again for the scope the switcher just chose,
  /// without rediscovering hosts: changing what is read is not a reason to read
  /// the fleet's own shape again (remote-studio F06).
  ///
  /// The reads are scoped to the hosts this screen is showing: the switcher's
  /// scope when it names one, and every host the fleet lists otherwise. A scope
  /// naming a host discovery no longer finds reads as "All hosts", exactly as
  /// [placeHost] does. Refreshes do not hold up the fleet or each other: each
  /// response belongs to the scope and refresh that started it.
  void _rereadReports() {
    final selected = _reportScope();
    final generation = ++_reportGeneration;
    if (!setEquals(_reportHosts, selected)) {
      setState(() {
        _reportHosts = selected;
        _audit = const FleetAudit();
        _spendByProject = null;
        _spendByDay = null;
        _spendByRole = null;
      });
    }

    final readAudit = widget.services.places.readAudit;
    if (readAudit != null) {
      unawaited(
        _readReport<FleetAudit>(
          generation,
          () => readAudit(selected),
          const FleetAudit(),
          (audit) => _audit = audit,
        ),
      );
    }
    final readUsage = widget.services.places.readUsage;
    if (readUsage == null) return;
    void usage(String by, void Function(FleetUsage?) apply) {
      unawaited(
        _readReport<FleetUsage?>(
          generation,
          () => readUsage(selected, by: by),
          null,
          apply,
        ),
      );
    }

    usage('project', (spend) => _spendByProject = spend);
    usage('day', (spend) => _spendByDay = spend);
    usage('role', (spend) => _spendByRole = spend);
  }

  Future<void> _readReport<T>(
    int generation,
    Future<T> Function() read,
    T fallback,
    void Function(T) apply,
  ) async {
    var value = fallback;
    try {
      value = await read();
    } catch (_) {
      // Optional reports may fail independently.
    }
    if (!mounted || generation != _reportGeneration) return;
    setState(() => apply(value));
  }

  @override
  Widget build(BuildContext context) {
    return StudioScope(
      services: widget.services,
      child: Announcer(
        messages: widget.services.factory.factory?.mergeAnnouncements,
        child: AnimatedBuilder(
          animation: Listenable.merge([
            widget.services.fleet.store,
            widget.services.attention.inbox,
            // A talk's address is known for one only once its list is read.
            if (widget.services.talks case final talks?) talks.threads,
            if (widget.services.factory.factory != null)
              widget.services.factory.factory!,
            if (widget.services.attention.pulls != null)
              widget.services.attention.pulls!,
            // Each host's daemon update is read and answered on the model, so the
            // Floor's restart row is drawn from what the host said last rather
            // than from what it said when the screen was built (fast restart, R8).
            if (widget.services.factory.drainUpdates != null)
              widget.services.factory.drainUpdates!,
            // Now's moved marks are latched on the seen model without Work
            // having been opened (W3), so Now redraws when a mark appears or
            // clears.
            if (widget.services.places.seen != null)
              widget.services.places.seen!,
          ]),
          builder: (context, _) {
            final store = widget.services.fleet.store;
            final place = _place;
            // One number for the sidebar's badge and the phone's tab.
            final needsYou = _needsYou();
            final nav = buildNavModel(
              place,
              store,
              pullsReady: widget.services.attention.pulls?.readyCount ?? 0,
              factory: widget.services.factory.factory,
              needsYou: needsYou,
            );
            final activeNotice = _tuiNotice ?? _notice;
            final itemPage = _isItemPage(place);
            // An old link to a work item's thread is Work with that item (W6).
            if (itemPage && !_phone) _moveToWork(place);
            _phoneTabs.visit(place, workItem: itemPage);
            // What the Marshal page shows is what the next visit opens on
            // (marshal-page P4), remembered after the frame so a build writes
            // nothing.
            WidgetsBinding.instance.addPostFrameCallback((_) {
              if (mounted) _marshalOn(place);
            });
            final shell = Shell(
              onWarm: widget.services.fleet.warm,
              projectFilter: _floorProjectFilter,
              onProjectFilter: _filterProject,
              hostLanes: _phone ? const {} : _hostLanes(store.hosts),
              tabs: _phoneTabs,
              itemPage: itemPage,
              needsYou: needsYou,
              missingItem: switch (place.floorItem) {
                final item? => _threadOn(item.host, item.id) == null,
                null => false,
              },
              nav: nav,
              hosts: store.hosts,
              place: place,
              state: place.kind == PlaceKind.floor ? null : _state(store),
              content: (navigation) => _content(place, nav, navigation),
              onSelect: _go,
              onReplace: _replacePlace,
              onRetry: _reread,
              now: store.now,
              unsaved: _unsaved,
              notice: activeNotice,
              onDismissNotice: activeNotice == null ? null : _dismissNotice,
              onAttachTui: _copyTuiCommand,
              inference: widget.services.attention.inference,
              spendToday: _spendTodayLabel(),
              spendTooltip: _spendTooltip(),
              automationsFor: widget.services.places.automationsFor,
              libraryFor: widget.services.places.libraryFor,
              settingsFor: widget.services.places.settingsFor,
              // The way out this screen offers the sections it hands the shell to
              // build (durable restart, plan 6 task 2).
              onNavigation: widget.services.places.onNavigation,
              signals: widget.services.attention.signals,
              subagentStore: widget.services.fleet.subagentStore,
              childThreadFor: widget.services.fleet.childThreadFor,
              onAddProject: widget.services.compose.newProjectFor == null
                  ? null
                  : () => unawaited(_openNewProject(context)),
              // The place-level New (F9 B3): the narrow app bar and the sidebar
              // start work the way the page headers do, through the same
              // resolution `⌘N` uses — but unguarded, because a tap does not take
              // the keyboard from a composer and a button that asked the key path
              // would do nothing while one held it.
              onNew: widget.services.compose.newWorkFor == null
                  ? null
                  : _newWork,
              onNewThread: widget.services.talks == null ? null : _newThread,
              onNewWorkItem: _canNewWorkItem
                  ? (navigation) => unawaited(
                      _openNewWorkItemSheet(navigation, selected: _openOrder()),
                    )
                  : null,
              // A project row is a project *selection*, so it opens the project's
              // conversation (agent-first Studio, task 2); a board link — the
              // Overview's row, `/project/<id>` — keeps opening the board.
              onOpenProject: widget.services.compose.newWorkFor == null
                  ? null
                  : _openProject,
              // The bar's search finds both places and work from every page: the
              // composition root hands it the store's items and workers, and a
              // work-item result opens the Floor's own inspector.
              workItems: _searchOrders(),
              workers: _searchWorkers(),
              onOpenWorkItem: _showFloorItem,
              paletteDesk: _paletteDesk,
              onLeaveSettings: _leaveSettings,
              searchFocus: _searchFocus,
              // A narrowed scope re-reads the fleet's figures for the hosts it now
              // names, so a total never adds up a host it stopped showing
              // (remote-studio F06).
              onHostScope: (host) {
                if (host == _scope) return;
                _scope = host;
                widget.services.attention.plans?.setHostScope(host ?? '');
                widget.services.attention.inference?.setHostScope(host ?? '');
                _rereadReports();
              },
            );
            // Android's back gesture goes back inside the Studio before it leaves
            // the app (native apps 3, task 2): an open Floor item, then Settings,
            // then any place that is not the Floor, and — with nothing behind —
            // the gesture is the platform's, so it closes the app. A browser's
            // Back already walks the places its address wrote, so this answers on
            // Android alone and elsewhere `canPop` is always true.
            final back = _backAction();
            return PopScope(
              canPop: back == null,
              onPopInvokedWithResult: (didPop, _) {
                if (didPop) return;
                unawaited(_back());
              },
              child: Shortcuts(
                shortcuts: shellShortcuts,
                child: Actions(
                  actions: {
                    NewWorkIntent: CallbackAction<NewWorkIntent>(
                      onInvoke: (_) {
                        _newWorkFromKeys();
                        return null;
                      },
                    ),
                    // A text field keeps its own keys, so `⌘1/⌘2/⌘3` typed into a
                    // composer are text rather than navigation, exactly as `⌘N` is
                    // (f9-parity decision 6). One guard, one spelling.
                    GoNowIntent: CallbackAction<GoNowIntent>(
                      onInvoke: (_) {
                        if (_editingText()) return null;
                        _go(const Place.now());
                        return null;
                      },
                    ),
                    GoFloorIntent: CallbackAction<GoFloorIntent>(
                      onInvoke: (_) {
                        if (_editingText()) return null;
                        _go(const Place.floor());
                        return null;
                      },
                    ),
                    GoInboxIntent: CallbackAction<GoInboxIntent>(
                      onInvoke: (_) {
                        if (_editingText()) return null;
                        _go(Place.now(show: 'needs'));
                        return null;
                      },
                    ),
                    GoPullsIntent: CallbackAction<GoPullsIntent>(
                      onInvoke: (_) {
                        if (_editingText()) return null;
                        _go(const Place(PlaceKind.pulls));
                        return null;
                      },
                    ),
                    // `⌘K` and the shell's autofocus moved into `Shell` itself,
                    // beside the sidebar search field they move the keyboard to,
                    // so this map carries the place keys alone.
                  },
                  child: shell,
                ),
              ),
            );
          },
        ),
      ),
    );
  }

  /// Closes the worker open on an item's page. The address is replaced rather
  /// than added to, so Back does not open the worker again.
  void _closeWorker() {
    if (_place.worker == null) return;
    _go(_place.withWorker(null));
  }

  /// What Android's back gesture does from this place, or null when there is
  /// nothing behind it and the gesture should leave the app.
  ///
  /// The order is the one a person expects: the item they opened closes, then
  /// Settings returns to the place it was entered from, then any place returns
  /// to the Floor. The Floor itself has nothing behind it.
  ///
  /// It answers on an Android *app* alone. `defaultTargetPlatform` follows the
  /// browser's operating system on the web, so an Android browser would
  /// otherwise have its own Back key pressed into service here — pushing a
  /// history entry to the Floor instead of leaving the page, which is what a
  /// browser's Back is for. A browser's Back walks the places its address
  /// wrote, so this leaves it alone.
  VoidCallback? _backAction() {
    if (kIsWeb) return null;
    if (defaultTargetPlatform != TargetPlatform.android) return null;
    if (_place.worker != null) return _closeWorker;
    // A phone goes back through its tab's pages, then to Now, then out.
    if (_phone) {
      if (!PhoneTabs.isRoot(_place)) {
        final back = _phoneTabs.back;
        if (back != null) return () => _go(back);
      }
      if (_place.kind != PlaceKind.now) return () => _go(const Place.now());
      return null;
    }
    if (_floorSelection != null) return () => _showFloorItem(null, null);
    if (_place.kind == PlaceKind.settings) return _leaveSettings;
    if (_place.kind != PlaceKind.floor) return () => _go(const Place.floor());
    return null;
  }

  /// Back: a way out of a place like any other, so it asks the one guard every
  /// other way out asks before it discards an edit (design-system.md §9).
  Future<void> _back() async {
    if (_backAction() == null) return;
    if (!await _mayLeave()) return;
    if (!mounted) return;
    _backAction()?.call();
  }

  /// Opens the Order tab of Inference settings, asking about an unsaved edit
  /// first as every other way out of the place does. The tab is set only once
  /// the person has agreed to leave.
  Future<void> _openInferenceOrder() async {
    if (!await _mayLeave()) return;
    if (!mounted) return;
    widget.services.attention.inference?.tab.value = 1;
    _go(const Place(PlaceKind.settings, section: 'inference'));
  }

  /// Opens [next] as the screen's place, whether a row, a control or a key
  /// asked for it: one path, so every entry point clears the notice and sets
  /// the place the same way (f9-parity decision 6).
  void _go(Place next) {
    if (next.kind == PlaceKind.review) {
      _showReview(next);
      return;
    }
    _exitReview();
    // Closing a worker replaces its address, so Back does not open it again.
    final closing = _place.worker != null && next == _place.withWorker(null);
    _remember(next);
    setState(() {
      // The notice was about the link that opened the screen, not about the
      // place the person has chosen since.
      _notice = null;
      // Entering Settings from elsewhere is remembered, so its Back row can
      // return there: a section is a place, and moving between them stays
      // inside Settings, where the way in has already been recorded.
      if (next.kind == PlaceKind.settings &&
          _place.kind != PlaceKind.settings) {
        _beforeSettings = _place;
      }
      // A place that is built per host reads the host it names, which
      // `_hostPlace` resolves ahead of the switcher's own choice, so the
      // Overview's setup card and a "Set up a model" link open the host they
      // name.
      _place = next;
      // A Floor link names the item it opens (floor-attention D10), and the
      // item it opens is the one the address names: a reload, Back and a
      // notification all land on the same ask.
      _floorSelection = next.floorItem;
      _floorView = _workViewOf(next) ?? _floorView;
    });
    _writeAddress(next, replace: closing);
  }

  /// The view a Work place names, as the screen's own enum: null when the place
  /// is not Work, so the view the person is on is kept. A Work place that names
  /// none is the list: `/work` is what Back returns to from `?view=factory`.
  /// Selecting an item keeps the view because the place it writes carries it
  /// (`_showFloorItem`), not because a missing one is ignored.
  FloorView? _workViewOf(Place place) {
    if (place.kind != PlaceKind.floor) return null;
    return switch (place.workView) {
      'factory' || 'timeline' => FloorView.factory,
      _ => FloorView.list,
    };
  }

  /// Writes the view the person moved Work to into the address, so a reload
  /// or a shared link opens on it (`/work?view=factory`).
  void _writeWorkView(FloorView view) {
    _floorView = view;
    if (_place.kind != PlaceKind.floor) return;
    final item = _place.floorItem;
    final next = Place.work(
      host: item?.host,
      id: item?.id,
      view: switch (view) {
        FloorView.list => null,
        FloorView.factory => 'factory',
      },
    );
    if (next == _place) return;
    setState(() => _place = next);
    _writeAddress(next, replace: true);
  }

  /// Opens [id] on [host] in the Floor's item surface, and names it in the
  /// address (floor-attention D10). Closing it clears both.
  ///
  /// It writes with a replace rather than a push, so Back leaves the Floor
  /// rather than closing the item the person just opened.
  void _showFloorItem(String? host, String? id) {
    setState(
      () => _floorSelection = id == null || id.isEmpty
          ? null
          : (host: host ?? floorLocalHost, id: id),
    );
    if (_place.kind != PlaceKind.floor) return;
    // The address names the selection as `/work/<host>/<id>` and keeps the view
    // the person is on.
    final next = Place.work(
      host: id == null || id.isEmpty ? null : (host ?? floorLocalHost),
      id: id == null || id.isEmpty ? null : id,
      view: _place.workView,
    );
    setState(() => _place = next);
    _writeAddress(next, replace: true);
  }

  /// The work orders the bar's search finds: every host's items, built from
  /// what the store holds rather than from the Floor's place, so the search
  /// works on every page.
  List<FloorOrderSummary> _searchOrders() => buildFloorModel(
    items: [
      if (widget.services.factory.factory != null)
        for (final host in widget.services.fleet.store.hosts)
          for (final item in widget.services.factory.factory!.items(
            host: host.name,
          ))
            (host: host.name, item: item),
    ],
    independentAgents: const [],
    hosts: const [],
    needsYouCount: 0,
    readyPullCount: 0,
    merges: widget.services.factory.factory?.mergePhases ?? const {},
    now: widget.services.fleet.store.now,
  ).allOrders;

  /// The item Work shows, which the bar's *New work item* starts from.
  FloorOrderSummary? _openOrder() {
    final open = _floorSelection;
    if (_place.kind != PlaceKind.floor || open == null) return null;
    for (final order in _searchOrders()) {
      if (order.host == open.host && order.item.id == open.id) return order;
    }
    return null;
  }

  /// The worker agents the bar's search finds: the store's agents whose host's
  /// factory says they work an item, from the rack the Floor's model builds,
  /// independent of the Floor's place.
  List<RackSlot> _searchWorkers() {
    final factory = widget.services.factory.factory;
    final workerIds = factory?.workerAgentIds ?? const <String>{};
    return buildFloorModel(
      items: [
        if (factory != null)
          for (final host in widget.services.fleet.store.hosts)
            for (final item in factory.items(host: host.name))
              (host: host.name, item: item),
      ],
      independentAgents: const [],
      workerAgents: [
        for (final host in widget.services.fleet.store.hosts)
          for (final agent in widget.services.fleet.store.agents(
            host: host.name,
          ))
            if (workerIds.contains(agent.id)) model.threadFor(host.name, agent),
      ],
      hosts: const [],
      needsYouCount: 0,
      readyPullCount: 0,
      now: widget.services.fleet.store.now,
    ).rack;
  }

  /// Opens Marshal on the item's host with the item in the composer, and sends
  /// nothing (factory-manager design D10).
  ///
  /// A conversation already open on that host is used as it is, because the
  /// person is asking inside it; otherwise a new draft is started, so asking
  /// about a second item never overwrites a task's composer. The text is kept
  /// here and handed to the Marshal region, which applies it to the composer
  /// the place names.
  void _askMarshalAbout(FloorOrderSummary order) {
    final host = order.host;
    final title = order.item.title.trim().isEmpty
        ? order.code
        : order.item.title.trim();
    final link = formatPlace(Place.floorWithItem(host, order.item.id));
    final text = MarshalModel.askAboutText(title: title, link: link);
    // The item is the typed reference: host-qualified, with the canonical
    // project id and the verified Floor link that opens it.
    final reference = MarshalReference(
      kind: MarshalReferenceKind.item,
      host: host,
      projectId: _canonicalProjectId(host, order.item.projectRoot),
      resourceId: order.item.id,
      name: title,
      source: Place.floorWithItem(host, order.item.id),
    );
    _openMarshalAbout(host: host, text: text, reference: reference);
  }

  /// What *Ask Marshal* does on the item [id]'s page, or null where no
  /// conversation could answer.
  VoidCallback? _askMarshalFor(String host, String id) {
    final marshal = widget.services.marshal;
    if (marshal.marshalFor == null) return null;
    for (final order in _searchOrders()) {
      if (order.host != host || order.item.id != id) continue;
      final may = marshal.canAskMarshal;
      if (may != null) {
        // Asked once per project; the action appears when the answer is yes.
        final key = (host, order.item.projectRoot);
        if (!_mayAsk.containsKey(key)) {
          _mayAsk[key] = false;
          unawaited(
            may(host, order.item.projectRoot).then((allowed) {
              if (mounted && allowed) setState(() => _mayAsk[key] = true);
            }),
          );
        }
        if (_mayAsk[key] != true) return null;
      }
      return () => _askMarshalAbout(order);
    }
    return null;
  }

  /// Whether Marshal may be asked about each host's project.
  final _mayAsk = <(String, String), bool>{};

  /// The canonical project id of [root] on [host], from the fleet's own
  /// project status, or empty when no project names one: a filesystem path
  /// is never a canonical project id, and a reference without one is refused
  /// rather than made up.
  String _canonicalProjectId(String host, String root) {
    for (final project in widget.services.fleet.store.projects(host: host)) {
      if (project.root != root) continue;
      final id = SessionAccessModel.factoryId(project);
      if (id != null && id.trim().isNotEmpty) return id.trim();
    }
    return '';
  }

  /// The canonical project id of the project whose registered repo is
  /// [repoID] on [host], from the fleet's own project status, or empty
  /// when no project names that repo: a repo id is not a canonical project
  /// id, and a reference without one is refused rather than made up.
  String _canonicalProjectIdForRepo(String host, String repoID) {
    final repo = repoID.trim();
    if (repo.isEmpty) return '';
    for (final project in widget.services.fleet.store.projects(host: host)) {
      if ((project.repoID ?? '').trim() != repo) continue;
      final id = SessionAccessModel.factoryId(project);
      if (id != null && id.trim().isNotEmpty) return id.trim();
    }
    return '';
  }

  /// Opens Marshal about one reference, on the host that holds it: a
  /// conversation on the wrong daemon could not answer for it (factory-manager
  /// D10). The words and the reference join whatever is in its composer, and
  /// nothing is sent.
  void _openMarshalAbout({
    required String host,
    required String text,
    required MarshalReference reference,
  }) {
    _marshalAsks.add(host, MarshalAsk(text: text, reference: reference));
    _go(Place.marshal(host: host));
  }

  /// Opens Marshal about one pull request: *Discuss with Marshal* offers it
  /// only for a source the session may read, and it sends nothing by itself.
  Future<void> _discussPull(PullView pull) async {
    if (widget.services.marshal.marshalFor == null) return;
    final host = pull.thread?.host ?? _soleHostOf(pull.projectRoot);
    if (host == null) return;
    final canAsk = widget.services.marshal.canAskMarshal;
    if (canAsk != null && !await canAsk(host, pull.projectRoot)) return;
    final title = '#${pull.number} ${pull.title}';
    // There is no per-pull-request place to link to, so the title names the
    // pull request by its number and no list link is passed off as its
    // source.
    final text = MarshalModel.askAboutText(title: title);
    final reference = MarshalReference(
      kind: MarshalReferenceKind.pullRequest,
      host: host,
      projectId: _canonicalProjectId(host, pull.projectRoot),
      resourceId: pull.id,
      name: title,
    );
    _openMarshalAbout(host: host, text: text, reference: reference);
  }

  /// Remembers the thread a thread place shows, and its project, so selecting
  /// that project again resumes it (agent-first Studio, task 2).
  ///
  /// Only a thread the fleet lists and that is not closed is remembered: a
  /// stale entry would open a conversation that no longer exists, where the
  /// honest place is a focused draft.
  void _remember(Place place) {
    if (place.kind != PlaceKind.thread) return;
    final thread = _threadRef(place);
    if (thread == null || thread.closed) return;
    _memory
      ..rememberProject(thread.host, thread.project)
      ..rememberThread(thread.host, thread.project, thread.id);
    _rememberForOperator(
      host: thread.host,
      project: thread.project,
      thread: thread.id,
      title: thread.title,
    );
  }

  /// Records the place on the daemon as well as this device (remote Studio plan
  /// 3, task 2), so a second device is offered it as Continue.
  ///
  /// It is best-effort on purpose: the device's own memory is what opens the
  /// place on a reload, and a daemon that keeps no operator record — or cannot
  /// answer — costs the second device a suggestion rather than this one its
  /// history. `rememberDestination` already swallows the failure; the unawaited
  /// call says the screen does not wait for it.
  void _rememberForOperator({
    required String host,
    required String project,
    required String thread,
    String kind = 'session',
    String title = '',
  }) {
    unawaited(
      _memory.rememberDestination(
        host: host,
        project: project,
        thread: thread,
        kind: kind,
        title: title,
      ),
    );
  }

  /// Opens a project selected in the sidebar (agent-first Studio, task 2).
  ///
  /// The project's conversation is what a selection opens: the thread the
  /// person last read there when the fleet still lists it and it has not
  /// closed, and a focused draft otherwise. The board is never what a
  /// selection opens — it keeps its own links (`/project/<id>`, the Overview's
  /// project row).
  ///
  /// [host] is the daemon the selection named, when it named one: the
  /// conversation, its memory and the thread it resumes are that host's alone
  /// (remote-studio F06). A selection that named none falls back to the sole
  /// host that lists the project.
  void _openProject(String root, {String? host}) {
    final resolved = host ?? _soleHostOf(root) ?? _hostOfProject(root);
    _rememberIn(resolved, root);
  }

  /// Opens [root]'s conversation on [host]: the thread remembered there, or a
  /// focused draft.
  void _rememberIn(String host, String root) {
    _memory.rememberProject(host, root);
    final remembered = _memory.threadFor(host, root);
    if (remembered != null) {
      final thread = _threadOn(host, remembered);
      if (thread != null && !thread.closed) {
        _go(Place(PlaceKind.thread, host: host, id: thread.id));
        return;
      }
      // It closed, or no host lists it any more: a focused draft is the
      // honest place, and the stale id is forgotten so it is not resumed
      // again.
      _memory.forgetThread(host, root);
    }
    _go(Place.conversation(host: host, id: root));
  }

  /// Settings' Back row: the place Settings was opened from, or the Factory
  /// Floor when nothing was — a link that names Settings has no place before it
  /// to return to.
  void _leaveSettings() => _go(_beforeSettings ?? const Place.floor());

  void _copyTuiCommand(String command) {
    unawaited(Clipboard.setData(ClipboardData(text: command)));
    _tuiNoticeTimer?.cancel();
    setState(() => _tuiNotice = 'Copied for TUI: $command');
    _tuiNoticeTimer = Timer(const Duration(seconds: 6), () {
      if (!mounted) return;
      setState(() => _tuiNotice = null);
    });
  }

  void _dismissNotice() {
    _tuiNoticeTimer?.cancel();
    setState(() {
      _notice = null;
      _tuiNotice = null;
    });
  }

  /// Writes [place] into the page's address as a new history entry, so Back
  /// returns to the place before it (F8 decision 2). A push, not a replace:
  /// the place a person opens is a page they can go back from.
  ///
  /// A place the address already names is not written again, and a screen
  /// outside a router — a test that pumps the Studio directly — writes
  /// nothing.
  void _writeAddress(Place place, {bool replace = false}) {
    if (!replace && _written == place) return;
    _written = place;
    openLocation(context, locationOf(place), replace: replace);
  }

  /// Whether the place on screen may be left: yes when nothing is being
  /// edited, and otherwise whatever the person says to the one guard every
  /// place leaving this screen asks (F7 decision 3).
  Future<bool> _mayLeave() async {
    if (!_unsaved.hasUnsavedEdits) return true;
    return _unsaved.confirm(context);
  }

  /// The shell's state, from what the store holds.
  /// How long ago the oldest stale host last answered ("4m"), or null when no
  /// host is stale: the age Now's stale banner states.
  String? _staleAge(FleetStore store) {
    DateTime? oldest;
    for (final host in store.hosts) {
      if (host.reach.name != 'stale') continue;
      final at = host.lastContact;
      if (at == null) continue;
      if (oldest == null || at.isBefore(oldest)) oldest = at;
    }
    return oldest == null ? null : relativeAge(oldest, store.now);
  }

  /// A work item's asks, wired to the factory store the way the item's page
  /// wires them (`WorkItemPlace`), for Now's pane and rows. Both draw them
  /// from one `ItemAskController`, so a press does what the page's does.
  ItemAsks _nowItemAsks(
    FactoryStore store,
    WorkItemView view, {
    required Future<void> Function(Future<Object?> Function() action) command,
    String? error,
  }) {
    final talks = widget.services.talks;
    final inside = (_place.talk ?? '').trim();
    return nowItemAsks(
      store,
      view,
      context: context,
      now: widget.services.fleet.store.now,
      command: command,
      error: error,
      planChangeThreadTitle: (threadID) =>
          talks?.threads.entry(null, threadID)?.thread.title,
      onOpenPlanChangeThread: (threadID) {
        final host = talks?.threads.entry(null, threadID)?.host ?? view.host;
        _go(Place.talk(host: host, id: threadID));
      },
      insideThreadID: inside.isEmpty ? null : inside,
      onReview: () => _go(Place.review(host: view.host, id: view.id)),
    );
  }

  StateKind? _state(FleetStore store) {
    final hosts = store.hosts;
    final anyAgents = store.agents().isNotEmpty;
    if (!anyAgents &&
        hosts.isNotEmpty &&
        hosts.every(
          (host) =>
              host.reach.name == 'connecting' &&
              store.failure(host.name) == null,
        )) {
      return StateKind.loading;
    }
    return fleetStateKind(
      read: _read,
      failed: _failure != null,
      anyAgents: anyAgents,
      hosts: hosts,
    );
  }

  /// What the place draws. A place whose screen a later step of F2 brings
  /// says so (design-system.md §7).
  ///
  /// The Overview and the Inbox leave through the shell's guarded navigation,
  /// never by setting the place here: a row or an ask can no more leave a
  /// dirty place without asking than the sidebar can.
  Widget _content(Place place, NavModel nav, PlaceNavigation navigation) {
    if (!_phone && place.kind == PlaceKind.chats) {
      return _conversations(nav, navigation, null);
    }
    // A thread opened from anywhere is shown in Conversations (S5); a work
    // item's is Work's (W6), which the address is moved to.
    if (!_phone && place.kind == PlaceKind.thread) {
      final page = _placeContent(place, nav, navigation);
      if (_threadRef(place)?.kind == model.ThreadKind.workItem) return page;
      return _conversations(nav, navigation, page);
    }
    // An agent not started is one of the list's own, beside the rest
    // (marshal-threads T10).
    if (!_phone && place.kind == PlaceKind.project && place.conversation) {
      return _conversations(
        nav,
        navigation,
        _placeContent(place, nav, navigation),
      );
    }
    return _placeContent(place, nav, navigation);
  }

  /// Rewrites the address of a talk's agent as the talk's, after the frame:
  /// an ask of its opens the thread it is asked in, never a second view of it
  /// (marshal-threads T15).
  bool _movedToTalk(Place place) {
    if (place.kind != PlaceKind.thread) return false;
    final talk = widget.services.talks?.threads.entries
        .where(
          (each) =>
              each.thread.sessionID == place.id &&
              (place.host == null || each.host == place.host),
        )
        .firstOrNull;
    if (talk == null) {
      final watchHost = widget.services.talks?.threads.watchHostOf(place.id!);
      if (watchHost == null) return false;
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted || _place != place) return;
        final next = Place.marshal(host: watchHost);
        setState(() => _place = next);
        _writeAddress(next, replace: true);
      });
      return true;
    }
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || _place != place) return;
      final next = Place.talk(host: talk.host, id: talk.thread.id);
      setState(() => _place = next);
      _writeAddress(next, replace: true);
    });
    return true;
  }

  /// Whether [place] is the bare Marshal place, which opens on what the person
  /// was doing (marshal-page P1 to P4).
  bool _marshalBare(Place place) =>
      place.kind == PlaceKind.marshal &&
      place.host == null &&
      place.id == null &&
      place.talk == null &&
      place.draft == null &&
      !place.threadList;

  /// Opens [next] in place of the place on screen, with no step in the
  /// history: what the bare Marshal place resolves to when the page is loaded.
  void _replacePlace(Place next) {
    if (!mounted || _place == next) return;
    setState(() => _place = next);
    _writeAddress(next, replace: true);
  }

  /// Rewrites the bare Marshal place as what opens there, after the frame: the
  /// last thread if it is recent, a new thread otherwise (marshal-page P1 to
  /// P4). The address is replaced rather than added to, so Back does not land
  /// on the bare place.
  ///
  /// While the threads that decide it are still being read it leaves the place
  /// as it is: [TalkPlaceHost] draws the list until the threads arrive.
  bool _movedToMarshal(Place place) {
    if (!_marshalBare(place)) return false;
    final desk = widget.services.talks;
    if (desk == null) return false;
    final next = desk.returning.destination();
    if (next == null) return false;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || _place != place) return;
      _replacePlace(next);
    });
    return true;
  }

  Widget _placeContent(Place place, NavModel nav, PlaceNavigation navigation) {
    if (_movedToTalk(place)) return const SizedBox.shrink();
    if (_movedToMarshal(place)) return const SizedBox.shrink();
    if (place.kind == PlaceKind.floor) {
      return WorkPlace(
        navigation: navigation,
        itemPageFor: (host, id) => _itemPageFor(host, id, navigation),
        draftFor: _askDraft,
        audit: _audit,
        spendByProject: _spendByProject,
        spendByDay: _spendByDay,
        spendByRole: _spendByRole,
        floorHostFilter: _floorHostFilter,
        floorProjectFilter: _floorProjectFilter,
        floorSelection: _floorSelection,
        floorQueueChain: _floorQueueChain,
        floorRange: _floorRange,
        floorView: _floorView,
        floorFoldOverrides: _floorFoldOverrides,
        read: _read,
        failure: _failure,
        floorItem: _place.floorItem,
        // The same ask rules Now answers through, so a row's action and the
        // pane's card on Work do what they do on the item's page.
        itemAsksFor: widget.services.factory.factory == null
            ? null
            : (view, {required command, error}) => _nowItemAsks(
                widget.services.factory.factory!,
                view,
                command: command,
                error: error,
              ),
        desk: _paletteDesk,
        queueFor: _queueFor,
        drainOf: _drainOf,
        threadOn: _threadOn,
        showFloorItem: _showFloorItem,
        go: _go,
        reread: _reread,
        copyTui: _copyTuiCommand,
        openApproveTogether: (host, submissionID) =>
            unawaited(_reviewDrafts(host, submissionID)),
        onNewWorkOrder: (floorModel) => unawaited(
          _openNewWorkItemSheet(navigation, selected: floorModel.selectedOrder),
        ),
        onFolded: (overrides) {
          setState(() => _floorFoldOverrides = overrides);
          widget.services.preferences.writePreference?.call(
            floorFoldedPreference,
            floorFoldedValue(overrides),
          );
        },
        onTimelineRange: (range) {
          setState(() => _floorRange = range);
          widget.services.preferences.writePreference?.call(
            floorRangePreference,
            range.name,
          );
        },
        onViewChanged: _writeWorkView,
        onQueueChainChanged: (id) => _floorQueueChain = id,
        onSelectProject: (project) =>
            setState(() => _floorProjectFilter = project),
        onSelectHost: (host) => setState(() {
          _floorHostFilter = _floorHostFilter == host ? null : host;
        }),
      );
    }
    if (place.kind == PlaceKind.marshal) {
      Widget watch(Place at) => MarshalPlaceHost(
        place: at,
        nav: nav,
        navigation: navigation,
        asks: _marshalAsks,
        openApproveTogether: _reviewDrafts,
        queueFor: _queueFor,
        canonicalProjectId: _canonicalProjectId,
        canonicalProjectIdForRepo: _canonicalProjectIdForRepo,
        soleHostOf: _soleHostOf,
      );
      final desk = widget.services.talks;
      if (desk == null) return watch(place);
      // While the threads that decide what the bare place opens on are read,
      // the list is the page, beside the loading message where it has room.
      final shown = _marshalBare(place) ? const Place.threads() : place;
      return TalkPlaceHost(
        place: shown,
        desk: desk,
        navigation: navigation,
        watch: watch,
        work: _talkWork(navigation),
      );
    }
    if (place.kind == PlaceKind.now ||
        place.kind == PlaceKind.overview ||
        place.kind == PlaceKind.inbox) {
      // Overview and the Inbox are retired (Studio redesign D4, task 6): an old
      // link parsed into either opens Now, with `show=needs` for the Inbox.
      final nowPlace = place.kind == PlaceKind.now
          ? place
          : place.kind == PlaceKind.inbox
          ? Place.now(show: 'needs')
          : const Place.now();
      final store = widget.services.fleet.store;
      final inbox = widget.services.attention.inbox;
      final factory = widget.services.factory.factory;
      final (:floor, :statuses) = _nowData();
      // Now shows what moved whether or not Work was opened since the Studio
      // started (W3): after the frame, when the orders changed, latch the
      // marks against the stored stamps without stamping them.
      _noticeNowMoves(floor.allOrders);
      final overview = buildOverview(
        store,
        inbox,
        audit: _audit,
        pulls: widget.services.attention.pulls?.views ?? const [],
        usageByProject: _spendByProject,
        usageByDay: _spendByDay,
        usageByRole: _spendByRole,
      );
      final spend = overview.spend;
      return NowPlace(
        asks: inbox.asks,
        orders: floor.allOrders,
        statuses: statuses,
        now: store.now,
        host: nowPlace.host,
        id: nowPlace.id,
        showNeeds: nowPlace.showNeeds,
        triage: nowPlace.showTriage,
        onTriage: () => navigation.go(const Place.now(show: 'triage')),
        mode: _nowMode,
        onMode: (mode) {
          setState(() => _nowMode = mode);
          widget.services.preferences.writePreference?.call(
            nowModePreference,
            mode,
          );
        },
        spendToday: spend == null
            ? null
            : '\$${spend.spentUSD.toStringAsFixed(2)} today',
        state: _state(store),
        staleAge: _staleAge(store),
        outlines: widget.services.factory.outline,
        moved: widget.services.places.seen == null
            ? null
            : (entry) {
                final item = entry.item;
                return item == null
                    ? null
                    : widget.services.places.seen!.movedFor(
                        entry.host,
                        item.item.id,
                      );
              },
        onSelect: (entry) {
          // Opening an item clears its *Moved* mark, here as on Work.
          widget.services.places.seen?.markSeen(
            entry.host,
            entry.item?.item.id ?? entry.id,
          );
          navigation.go(Place.now(host: entry.host, id: entry.id));
        },
        onAnswer: (ask, action, {reply, answers}) =>
            inbox.answer(ask, action, reply: reply, answers: answers),
        itemAsksFor: factory == null
            ? null
            : (view, {required command, error}) =>
                  _nowItemAsks(factory, view, command: command, error: error),
        desk: _paletteDesk,
        holdFor: factory == null
            ? null
            : (host, id) => HoldCommands.of(factory, host, id),
        onOpenItem: (host, itemID) =>
            navigation.go(itemLink(context, host, itemID)),
        projectFilter: _floorProjectFilter,
        onClearProject: () => setState(() => _floorProjectFilter = null),
        onClose: () => navigation.go(const Place.now()),
        modelFor: (entry) {
          final order = entry.order;
          if (order == null) return null;
          final route = statuses[(order.host, order.item.id)]?.route;
          final model = route?.model.trim() ?? '';
          return model.isEmpty ? null : model;
        },
        onNewWork: _canNewWorkItem
            ? () => unawaited(_openNewWorkItemSheet(navigation))
            : null,
        onRetry: _reread,
        // *Open full page ↗* opens today's work-item page, and *All activity
        // →* the same page's whole history.
        onOpenFullPage: (entry) => navigation.go(_entryLink(entry)),
        onOpenActivity: (entry) => navigation.go(_entryLink(entry)),
        itemPageFor: (host, id) => _itemPageFor(host, id, navigation),
        draftFor: _askDraft,
        downHosts: [
          for (final host in store.hosts)
            if (!host.live && host.reach.name != 'connecting') host.name,
        ],
        spendFor: (entry) {
          final order = entry.order;
          if (order == null) return null;
          final usage = factory?.usageOf(order.host, order.item.id);
          final totals = usage?.totals;
          if (totals == null) return null;
          if (totals.costMicroUSD == 0 && (totals.unpricedTurns ?? 0) > 0) {
            return 'Unpriced';
          }
          return formatUsageMicroUSD(totals.costMicroUSD);
        },
      );
    }
    if (place.kind == PlaceKind.pulls) {
      final pulls = widget.services.attention.pulls;
      // A host with no pull model has no index to draw: the place says which
      // phase wires it rather than drawing an empty list (§7).
      if (pulls == null) return plannedPlace(place, nav);
      return PullsPlace(
        groups: pulls.groups,
        now: widget.services.fleet.store.now,
        onRetry: _reread,
        actionsFor: (context, pull) => pullCardActions(
          context,
          pull: pull,
          model: pulls,
          // Reviewing and opening the source land on the thread: its review
          // head is where a pull request is read (decision 13).
          review: _openThread(navigation, pull),
          openSource: _openThread(navigation, pull),
        ),
        // Discuss with Marshal is offered only once the session's read on the
        // pull request's project is known, so a source that cannot be read
        // offers no action.
        canDiscuss:
            widget.services.marshal.marshalFor == null ||
                widget.services.marshal.canAskMarshal == null
            ? null
            : (pull) async {
                final host = pull.thread?.host ?? _soleHostOf(pull.projectRoot);
                if (host == null) return false;
                return widget.services.marshal.canAskMarshal!(
                  host,
                  pull.projectRoot,
                );
              },
        onDiscuss: widget.services.marshal.marshalFor == null
            ? null
            : (context, pull) => unawaited(_discussPull(pull)),
      );
    }
    if (place.kind == PlaceKind.project && place.conversation) {
      return ConversationPlace(
        place: place,
        nav: nav,
        navigation: navigation,
        memory: _memory,
        continueAt: _continueAt,
        hostsOf: _hostsOf,
        hostOfProject: _hostOfProject,
        openContinue: _openContinue,
        openNewProject: _openNewProject,
        reread: _reread,
        rememberForOperator: _rememberForOperator,
        openNewWorkItem: _openNewWorkItem,
      );
    }
    if (place.kind == PlaceKind.project) {
      final root = place.id;
      final build = widget.services.places.projectFor;
      // A host that wires no settings leaves the place planned rather than
      // drawing an editor whose Save could only fail.
      if (root == null || build == null) return plannedPlace(place, nav);
      // A board link that names no host and a root two daemons list is a
      // choice, offered before the board — which writes — is drawn
      // (remote-studio F06).
      final named = place.host;
      if (named == null) {
        final hosts = _hostsOf(root);
        if (hosts.length > 1) {
          return HostChoice(
            root: root,
            hosts: hosts,
            subtitle: 'Choose the host whose project this is.',
            onOpen: (host) =>
                navigation.go(Place.project(host: host, id: root)),
          );
        }
      }
      final host = named ?? _hostOfProject(root);
      return _ProjectPlace(
        key: ValueKey('project/$host/$root'),
        root: root,
        host: host,
        build: build,
        initialTab: switch (place.query['tab']) {
          'backlog' => 1,
          'automations' => 2,
          'defaults' => 3,
          'health' => 4,
          _ => 0,
        },
        marshalAccess: widget.services.marshal.marshalAccessFor,
        backlog: widget.services.factory.backlogFor,
        recallFor: widget.services.factory.recallFor,
        frictionFor: widget.services.factory.frictionFor,
        factory: widget.services.factory.factory,
        store: widget.services.fleet.store,
        guard: navigation.unsaved,
        now: widget.services.fleet.store.now,
        onOpenItem: (item) =>
            navigation.go(Place(PlaceKind.thread, host: host, id: item.id)),
        onOpenAgent: (agent) =>
            navigation.go(Place(PlaceKind.thread, host: host, id: agent.id)),
        onOpenSession: (session) => navigation.go(
          Place(PlaceKind.thread, host: session.host, id: session.id),
        ),
        onOpenRun: (run) => _openRun(navigation, host, run),
        // The tab a row names, or the place's first tab when it names none.
        onOpenAutomations: (tab) => navigation.go(
          tab == null
              ? const Place(PlaceKind.automations)
              : Place(PlaceKind.automations, section: automationsSections[tab]),
        ),
        // The page's New opens that project's conversation, which is the same
        // entry the sidebar's New and `⌘N` reach (agent-first Studio, task 2).
        onNewWork: widget.services.compose.newWorkFor == null
            ? null
            : () => navigation.go(Place.conversation(host: host, id: root)),
        // A backlog entry's Start creates a working draft, and opening that
        // draft's review is what Start ends in (queue spec §6.3): the same
        // review a draft reopened from the composer's Drafts menu opens.
        // A host that can review but keeps no drafts cannot reopen one: the
        // review would start a second draft beside the entry it was opened
        // from, which is the duplicate this path exists to remove. The entry
        // is not offered rather than offered and then refused.
        onOpenDraft:
            widget.services.factory.handoffFor == null ||
                widget.services.factory.draftsFor == null
            ? null
            : (draft) =>
                  unawaited(_openDraftReview(navigation, host, root, draft)),
        // Removing a project (docs/remove-project/feature-spec.md): the
        // confirmation, and where a person lands once it is done.
        removeProjectFor: widget.services.compose.removeProjectFor,
        onRemoved: (name) {
          navigation.go(
            _phone ? const Place(PlaceKind.chats) : const Place.floor(),
          );
          if (mounted) {
            setState(() => _notice = 'Removed $name from the Studio.');
          }
        },
        onOpenWork: () => navigation.go(const Place.floor()),
      );
    }
    if (place.kind == PlaceKind.run) {
      return TypedPlaceBuilder(place: place, nav: nav, navigation: navigation);
    }
    if (place.kind == PlaceKind.thread) {
      final build = widget.services.fleet.threadStore;
      final thread = _threadRef(place);
      final factory = widget.services.factory.factory;
      // A factory worker's own address opens its page, which asks where the
      // worker can be read: a session read of one that is not running is
      // refused.
      final worker = place.subagent == null ? _workerAt(place) : null;
      if (worker != null) return _workerPlace(worker, navigation);
      if (thread != null && thread.kind == model.ThreadKind.planRun) {
        final digest = _runDigests[thread.id];
        final build = widget.services.attention.runFor;
        if (build != null || digest != null) {
          final answerRun = widget.services.attention.answerRunFor;
          return RunPlace(
            key: ValueKey('run/${thread.host}/${thread.id}'),
            thread: thread,
            run: build?.call(thread.host, thread.id),
            digest: digest,
            answer: answerRun == null
                ? null
                : (words) => answerRun(thread.host, thread.id, words),
            roster: widget.services.marshal.rosterFor == null
                ? null
                : () => widget.services.marshal.rosterFor!(
                    thread.host,
                    thread.id,
                  ),
            now: widget.services.fleet.store.now,
          );
        }
      }
      if (thread != null &&
          factory != null &&
          thread.kind == model.ThreadKind.workItem) {
        return _workItemPlace(thread, factory, navigation);
      }
      if (build != null && thread != null) {
        return _threadPlace(place, thread, build, navigation);
      }
      // A link that named a thread and no host — a legacy `/thread/<id>`, or
      // the Svelte Studio's `#planner/<id>` and `#runs/<id>` — can name work
      // no fleet list carries any more. It is opened as what exactly one host
      // says it is, and nothing is opened when several or none say anything: a
      // legacy link is resolved, never guessed at (plan 3.1).
      if (widget.services.marshal.ownerFor != null && place.id != null) {
        return TypedPlaceBuilder(
          place: place,
          nav: nav,
          navigation: navigation,
        );
      }
      return plannedPlace(place, nav);
    }
    return plannedPlace(place, nav);
  }

  /// What a thread shows its work items with: what Now draws and answers
  /// with, the one ask desk included.
  TalkWork? _talkWork(PlaceNavigation navigation) {
    final factory = widget.services.factory.factory;
    if (factory == null) return null;
    final inbox = widget.services.attention.inbox;
    final (:floor, :statuses) = _nowData();
    return TalkWork(
      desk: _paletteDesk,
      itemAsksFor: (view, {required command, error}) =>
          _nowItemAsks(factory, view, command: command, error: error),
      orders: [...floor.allOrders, ...floor.pausedOrders],
      statuses: statuses,
      asks: inbox.asks,
      now: widget.services.fleet.store.now,
      onAnswer: (ask, action, {reply, answers}) =>
          inbox.answer(ask, action, reply: reply, answers: answers),
      holdFor: (host, id) => HoldCommands.of(factory, host, id),
      draftFor: _askDraft,
      openItem: (host, id) => navigation.go(itemLink(context, host, id)),
    );
  }

  /// The orders Now last noticed its moved marks against (W3): a rebuild that
  /// changed nothing compares them no more, and a changed list notices once.
  String? _noticedOrders;

  /// Calls [FloorSeenModel.notice] after the frame for Now's orders, once per
  /// change: it latches marks and notifies, which must not happen during a
  /// build. A look at Work in progress is left alone by the model.
  void _noticeNowMoves(List<FloorOrderSummary> orders) {
    final seen = widget.services.places.seen;
    if (seen == null) return;
    final signature = [
      for (final order in orders)
        '${order.host}/${order.item.id}:${snapshotOf(order)}',
    ].join('\n');
    if (signature == _noticedOrders) return;
    _noticedOrders = signature;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      seen.notice(orders);
    });
  }

  /// The factory worker a thread's address names, and the host whose daemon
  /// holds its item; null for any other thread.
  ({String host, FactoryWorkerRecord record})? _workerAt(Place place) {
    final factory = widget.services.factory.factory;
    final id = place.id;
    if (factory == null || id == null) return null;
    final named = place.host;
    for (final host in named != null ? [named] : _namesEveryHost()) {
      final record = factoryWorkerIn(factory.items(host: host), id);
      if (record != null) return (host: host, record: record);
    }
    return null;
  }

  /// One worker's page, reached by its own address: Back leads to its item.
  Widget _workerPlace(
    ({String host, FactoryWorkerRecord record}) found,
    PlaceNavigation navigation,
  ) {
    final (:host, :record) = found;
    final item = record.item;
    final agentID = record.worker.agentID;
    final build = widget.services.fleet.threadStore;
    final title = item.title.trim().isEmpty ? item.id : item.title.trim();
    return Column(
      key: ValueKey('worker-place/$host/$agentID'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (MediaQuery.sizeOf(context).width >= Layout.narrow)
          Align(
            alignment: Alignment.centerLeft,
            child: BackLink(
              title,
              onTap: () => navigation.go(itemLink(context, host, item.id)),
            ),
          ),
        Expanded(
          child: WorkerPage(
            host: host,
            id: agentID,
            view: _threadView(
              host,
              agentID,
              0,
              widget.services.preferences.density,
            ),
            density: widget.services.preferences.density,
            now: widget.services.fleet.store.now,
            factory: widget.services.factory.factory,
            parkedTranscriptFor: widget.services.fleet.parkedTranscriptFor,
            live: build == null
                ? null
                : (thread, view, emptyMessage) => _threadPlace(
                    Place(PlaceKind.thread, host: thread.host, id: thread.id),
                    thread,
                    build,
                    navigation,
                    view: view,
                    emptyMessage: emptyMessage,
                  ),
            onOpenChanges: (host, itemID) =>
                navigation.go(itemLink(context, host, itemID)),
          ),
        ),
      ],
    );
  }

  /// One conversation's screen, with everything the shell gives a thread.
  Widget _threadPlace(
    Place place,
    model.ThreadRef thread,
    StackStore Function(model.ThreadRef thread) build,
    PlaceNavigation navigation, {
    ThreadViewState? view,
    String? emptyMessage,
  }) {
    return ThreadPlace(
      // A child is its own screen inside the parent's place, so the key
      // names it: opening one builds its stores, and Back returns to the
      // parent's (agent control, decision 1).
      key: ValueKey('${thread.host}/${thread.id}/${place.subagent ?? 0}'),
      emptyMessage: emptyMessage,
      thread: thread,
      buildStore: build,
      subagent: place.subagent,
      // The view state is the shell's, by host, thread and child, so Back
      // to the parent's place restores the position, selection and draft
      // the person left there (supervision D3).
      view:
          view ??
          _threadView(
            thread.host,
            thread.id,
            place.subagent ?? 0,
            widget.services.preferences.density,
          ),
      // The child the parent kept open beside it, restored when Back
      // returns to the parent's place (supervision D3).
      sideChild: place.subagent == null
          ? _sideChildren['${thread.host}/${thread.id}']
          : null,
      onSideChild: (subagent) =>
          _rememberSideChild(thread.host, thread.id, subagent),
      childStoreFor: widget.services.fleet.subagentStore,
      childThreadFor: widget.services.fleet.childThreadFor,
      // Deleting the conversation, and leaving for its project once it is
      // gone (agent control, decision 5).
      deleteSessionFor: widget.services.fleet.deleteSessionFor,
      onSessionDeleted: (deletedHost, deletedID) =>
          widget.services.fleet.store.forgetSession(deletedHost, deletedID),
      onNotice: (words) => setState(() => _notice = words),
      held: widget.services.fleet.store.holdOf(thread.host, thread.id).held,
      holdBy: widget.services.fleet.store.holdOf(thread.host, thread.id).by,
      // The screen decides whether that is Hold or Resume, and hands the
      // value back: a terminal's hold shows Hold, and pressing it takes the
      // person's own hold rather than releasing one nobody made (agent
      // control, decision 6).
      onHold: (on) =>
          widget.services.fleet.store.setHold(thread.host, thread.id, on: on),
      composerFor: widget.services.compose.composerFor,
      agentOptionsFor: widget.services.compose.agentOptionsFor,
      density: widget.services.preferences.density,
      // The thread's own ⌘N opens the Studio's one dialog, naming the
      // thread's host and project; the dialog may then move to another
      // host (spec D10, P8 plan 2 decision 6).
      shareFor: widget.services.fleet.shareFor,
      hooksFor: widget.services.fleet.hooksFor,
      inspectorFor: widget.services.fleet.inspectorFor,
      // The handoff this thread is the source of (agent-first Studio,
      // tasks 7-8): what its work was handed to, and the result reported
      // back here. Null leaves the band off rather than drawing one that
      // could not be read.
      sourceHandoffFor: widget.services.factory.sourceHandoffFor,
      // The plan a planning thread hands off (external agents plan 5,
      // task 7), and the review it ends in. Null leaves the header's
      // control faint with the reason, rather than offering a handoff
      // that could not be carried out.
      handoffFor: widget.services.factory.handoffFor,
      planHandoffFor: widget.services.factory.planHandoffFor,
      onOpen: navigation.go,
      // The thread's New buttons open the Studio's one dialog; its own ⌘N
      // does too, but behind the shell's guard against a composer that has
      // the keyboard (F9 decision 6). The dialog opens on this thread's
      // host and may move to another (spec D10, P8 plan 2 decision 6).
      onNewWork: widget.services.compose.newWorkFor == null ? null : _newWork,
      onNewWorkFromKeys: widget.services.compose.newWorkFor == null
          ? null
          : _newWorkFromKeys,
      asks: [
        for (final ask in widget.services.attention.inbox.asks)
          if (ask.thread?.host == thread.host && ask.thread?.id == thread.id)
            ask,
      ],
      onAnswer: widget.services.attention.inbox.answer,
      now: widget.services.fleet.store.now,
      pulls: widget.services.attention.pulls,
    );
  }

  /// The factory's items and their statuses, as Now draws them.
  ({FloorModel floor, Map<(String, String), FactoryItemStatus> statuses})
  _nowData() => nowDataOf(
    store: widget.services.fleet.store,
    inbox: widget.services.attention.inbox,
    factory: widget.services.factory.factory,
    readyPulls: widget.services.attention.pulls?.readyCount ?? 0,
  );

  /// How many entries Now's *Needs you* holds, for the phone's badge.
  int _needsYou() {
    final (:floor, :statuses) = _nowData();
    return nowGroups(
          asks: widget.services.attention.inbox.asks,
          orders: floor.allOrders,
          statuses: statuses,
          now: widget.services.fleet.store.now,
        )
        .where((g) => g.kind == NowGroupKind.needsYou)
        .fold(0, (total, group) => total + group.entries.length);
  }

  /// Today's spend, from the figures Now's and Work's pages read.
  SpendSummary? _spendToday() => buildOverview(
    widget.services.fleet.store,
    widget.services.attention.inbox,
    audit: _audit,
    pulls: widget.services.attention.pulls?.views ?? const [],
    usageByProject: _spendByProject,
    usageByDay: _spendByDay,
    usageByRole: _spendByRole,
  ).spend;

  String? _spendTodayLabel() => switch (_spendToday()) {
    final spend? when spend.spentUSD > 0 =>
      '\$${spend.spentUSD.toStringAsFixed(2)} today',
    _ => null,
  };

  String? _spendTooltip() {
    final spend = _spendToday();
    if (spend == null) return null;
    final spent = '\$${spend.spentUSD.toStringAsFixed(2)}';
    return spend.capUSD > 0
        ? 'Daily spend: $spent of \$${spend.capUSD.toStringAsFixed(2)}'
        : 'Daily spend: $spent';
  }

  /// Whether the window is a phone's.
  bool get _phone => MediaQuery.sizeOf(context).width < Layout.narrow;

  /// Rewrites a work item's thread address as Work's, after the frame.
  void _moveToWork(Place place) {
    final host = place.host ?? floorLocalHost;
    final id = place.id;
    if (id == null) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || _place != place) return;
      final next = Place.work(host: host, id: id);
      setState(() {
        _place = next;
        _floorSelection = next.floorItem;
        _floorView = FloorView.list;
      });
      _writeAddress(next, replace: true);
    });
  }

  /// Whether [place] is a work item's page named by its thread.
  bool _isItemPage(Place place) =>
      place.kind == PlaceKind.thread &&
      _threadRef(place)?.kind == model.ThreadKind.workItem;

  /// Where a Now entry opens in full: a work item on Work (N1), an agent's
  /// ask on its thread.
  Place _entryLink(NowEntry entry) {
    final item = entry.order?.item.id;
    if (item != null) return itemLink(context, entry.host, item);
    return Place(
      PlaceKind.thread,
      host: entry.host,
      id: entry.ask?.thread?.id ?? entry.id,
    );
  }

  /// A project's row was pressed (S3): Now and Work show it alone, and a
  /// second press shows every project again.
  void _filterProject(String project) {
    setState(
      () =>
          _floorProjectFilter = _floorProjectFilter == project ? null : project,
    );
    if (_place.kind != PlaceKind.now && _place.kind != PlaceKind.floor) {
      _go(const Place.floor());
    }
  }

  /// Each host's lanes in use (S4), from the queue Work's header reads. A
  /// host whose queue has not answered, or runs no lanes, is left out.
  Map<String, String> _hostLanes(Iterable<HostView> hosts) {
    final lanes = <String, String>{};
    for (final host in hosts) {
      if (!host.live) continue;
      final queue = _queueFor(host.name);
      if (queue == null) continue;
      if (_laneQueues.add(queue)) queue.addListener(_lanesChanged);
      if (queue.lanes > 0) lanes[host.name] = '${queue.held}/${queue.lanes}';
    }
    return lanes;
  }

  /// The queues the sidebar's lane counts are listened from.
  final _laneQueues = <QueueModel>{};

  void _lanesChanged() {
    if (mounted) setState(() {});
  }

  /// The Conversations list beside [page] on a wide window (S5).
  Widget _conversations(
    NavModel nav,
    PlaceNavigation navigation,
    Widget? page,
  ) {
    final list = Sidebar(
      nav: nav,
      hosts: widget.services.fleet.store.hosts,
      place: _place,
      column: true,
      closed: _closedProjects,
      openEarlier: _earlierProjects,
      onAddProject: widget.services.compose.newProjectFor == null
          ? null
          : () => unawaited(_openNewProject(context)),
      onNew: widget.services.compose.newWorkFor == null ? null : _newWork,
      onNewThread: widget.services.talks == null ? null : _newThread,
      onWarm: widget.services.fleet.warm,
      onSelect: navigation.go,
    );
    return ConversationsFrame(
      list: list,
      page: page,
      pageKey: page == null ? null : (_place.host, _place.id),
    );
  }

  final _closedProjects = <String>{};
  final _earlierProjects = <String>{};

  /// A work item's page: what its thread's place draws, and what a phone draws
  /// for a selected entry of Now and Work (D18).
  Widget _workItemPlace(
    model.ThreadRef thread,
    FactoryStore factory,
    PlaceNavigation navigation,
  ) {
    return WorkItemPlace(
      key: ValueKey('work-item/${thread.host}/${thread.id}'),
      thread: thread,
      factory: factory,
      pulls: widget.services.attention.pulls,
      threadStore: widget.services.fleet.threadStore,
      askDraft: _askDraft(thread.host, thread.id),
      desk: _paletteDesk,
      composerFor: widget.services.compose.composerFor,
      now: widget.services.fleet.store.now,
      density: widget.services.preferences.density,
      parkedTranscriptFor: widget.services.fleet.parkedTranscriptFor,
      // The Order tab of Settings › Inference, as the page's own *Order*
      // route opens it.
      onOpenOrder: () => unawaited(_openInferenceOrder()),
      // A plan change a thread proposed names that thread and opens it, as
      // Now's card does: the same thread lookup and the same move.
      planChangeThreadTitle: (threadID) =>
          widget.services.talks?.threads.entry(null, threadID)?.thread.title,
      onOpenPlanChangeThread: (threadID) {
        final talks = widget.services.talks;
        final host = talks?.threads.entry(null, threadID)?.host ?? thread.host;
        _go(Place.talk(host: host, id: threadID));
      },
      onRetry: () => unawaited(factory.refresh(thread.host)),
      // A worker's request is answered here as it is in Needs you: the
      // inbox owns the ask, and the item's status is asked for again once
      // an answer lands, so the card leaves when the bridge says so.
      inbox: widget.services.attention.inbox,
      // The queue's `ask` is the bridge's answer about the fleet, which no
      // stream carries to it, so the list's row is read again too.
      onWorkerAsked: () {
        unawaited(factory.refresh(thread.host));
        final queue = _queueFor(thread.host);
        if (queue != null) unawaited(queue.refresh());
      },
      // A priority change moves the order in the host's queue too, so the
      // Floor's queue view is read again when one is present (factory queue
      // priority D8).
      onPriorityChanged: () {
        final queue = _queueFor(thread.host);
        if (queue != null) unawaited(queue.refresh());
      },
      threadPlaceFor: (threadRef, build, view, emptyMessage) => ThreadPlace(
        key: ValueKey('worker/${threadRef.id}'),
        thread: threadRef,
        buildStore: build,
        view: view,
        emptyMessage: emptyMessage,
        composerFor: widget.services.compose.composerFor,
        agentOptionsFor: widget.services.compose.agentOptionsFor,
        hooksFor: widget.services.fleet.hooksFor,
        shareFor: widget.services.fleet.shareFor,
        now: widget.services.fleet.store.now,
        density: widget.services.preferences.density,
        pulls: widget.services.attention.pulls,
      ),
      // A need, and a merge that waits for one, open another item's
      // thread: the item's screen is where a person decides about it.
      onOpenItem: (id) => navigation.go(itemLink(context, thread.host, id)),
      // The models a retry may route to are the host's, read once when
      // the item's screen opens (factory decision 7).
      readModels: () => retryModelChoices(
        widget.services.attention.inbox.client(thread.host),
      ),
      readAgents: () =>
          retryAgentNames(widget.services.attention.inbox.client(thread.host)),
      // What the order needs, and what it may not run alongside (queue
      // spec §5.1): the edges are set in their own sheet.
      onSetEdges: widget.services.factory.queueFor == null
          ? null
          : () => unawaited(_editEdges(thread.host, thread.id)),
      // What changed about this item, read from the audit log rather than
      // guessed (who-did-what D5, plan 3 task 3). Null leaves the action
      // off a build whose root wires no audit section.
      onOpenAudit: widget.services.places.onOpenAuditFor == null
          ? null
          : () =>
                widget.services.places.onOpenAuditFor!(thread.host, thread.id),
      backlog: widget.services.factory.backlogFor,
      // Ask Marshal (factory-manager design D10): offered only when the host
      // serves Marshal and the session may read the item's project.
      onAskMarshal: _askMarshalFor(thread.host, thread.id),
      // A phone's page has its own Back.
      onOpenWork: _phone ? null : () => navigation.go(const Place.floor()),
      // The item is in no list once it is discarded, so the page gives way
      // to the Floor and says how many drafts went with it.
      // The open worker is part of the place, so Back closes it.
      worker: _place.worker,
      onWorker: (agentID) => agentID == null
          ? _closeWorker()
          : navigation.go(_place.withWorker(agentID)),
      onDiscarded: (count) {
        navigation.go(const Place.floor());
        setState(() {
          _notice = count == 1
              ? 'Discarded 1 draft'
              : 'Discarded $count drafts';
        });
      },
    );
  }

  /// The page of the work item [id] on [host], or null when the factory holds
  /// no such item.
  Widget? _itemPageFor(String host, String id, PlaceNavigation navigation) {
    final factory = widget.services.factory.factory;
    final thread = _threadOn(host, id);
    if (factory == null || thread?.kind != model.ThreadKind.workItem) {
      return null;
    }
    return _workItemPlace(thread!, factory, navigation);
  }

  /// The thread a place names: a work item the factory reports, or an agent the
  /// fleet lists. A work item is looked up first, because its ids are their own
  /// namespace and no agent can share one.
  model.ThreadRef? _threadRef(Place place) {
    final id = place.id;
    if (id == null) return null;
    final host = place.host;
    // A link that named no host — one written for the one-bridge Studio (F8
    // decision 2) — is answered by whichever host lists the thread. The
    // screen's own bookkeeping is asked first: a run this screen opened is not
    // in the fleet's lists.
    if (host != null) return _threadOn(host, id);
    for (final candidate in _namesEveryHost()) {
      final thread = _threadOn(candidate, id);
      if (thread != null) return thread;
    }
    return null;
  }

  /// Every host the fleet reports, in discovery order.
  Iterable<String> _namesEveryHost() => [
    for (final host in widget.services.fleet.store.hosts) host.name,
  ];

  /// The thread [id] on [host], when that host lists it.
  model.ThreadRef? _threadOn(String host, String id) {
    final run = _runs[id];
    if (run != null && run.host == host) return run;
    final item = widget.services.factory.factory?.byId(host, id);
    if (item != null) {
      return threadOfItem(
        host,
        item,
        held: widget.services.factory.factory?.isHeld(host, id) ?? false,
        hold: widget.services.factory.factory?.holdOf(host, id),
      );
    }
    // A session the bridge's index lists is a thread of its own (P7). The two
    // cannot collide: the index leaves out the sessions agents run in, so an
    // agent's id and a session's name the same thread only by impossible
    // accident.
    final session = widget.services.fleet.store.session(host, id);
    if (session != null) {
      return model.threadOfSession(host, session.root, session.row);
    }
    for (final agent in widget.services.fleet.store.agents(host: host)) {
      // A planning thread is one of the fleet's agents (external agents plan
      // 5): it is listed, resumed and steered as every other, and its thread is
      // this one.
      if (agent.id == id) return model.threadFor(host, agent);
    }
    return null;
  }

  /// Opens the thread a pull request came from, when the fleet still lists it.
  /// Null leaves the card's button disabled rather than opening nothing.
  VoidCallback? _openThread(PlaceNavigation navigation, PullView pull) {
    final thread = pull.thread;
    if (thread == null) return null;
    return () => navigation.go(
      Place(PlaceKind.thread, host: thread.host, id: thread.id),
    );
  }

  /// Every host that lists the project at [root], in the fleet's order
  /// (remote-studio F06).
  List<String> _hostsOf(String root) => [
    for (final host in widget.services.fleet.store.hosts)
      if (widget.services.fleet.store
          .projects(host: host.name)
          .any((project) => project.root == root))
        host.name,
  ];

  /// The one host that lists the project at [root], or null when none or
  /// several do (remote-studio F06): several is a choice the person makes, not
  /// an answer this screen may pick.
  String? _soleHostOf(String root) {
    final hosts = _hostsOf(root);
    return hosts.length == 1 ? hosts.single : null;
  }

  /// The host whose fleet lists [root]. A project place carries no host of its
  /// own, and its page's model needs one client; a project no host lists yet
  /// is read from the first host there is.
  String _hostOfProject(String root) {
    for (final host in widget.services.fleet.store.hosts) {
      for (final project in widget.services.fleet.store.projects(
        host: host.name,
      )) {
        if (project.root == root) return host.name;
      }
    }
    final hosts = widget.services.fleet.store.hosts;
    return hosts.isEmpty ? 'local' : hosts.first.name;
  }

  /// A project to start new work in when the place names none: the first the
  /// fleet lists, with the host that lists it.
  ///
  /// The Overview is every host's, so it has no project of its own. The
  /// dialog's Project chip then offers the rest of that host's projects, which
  /// makes this a starting point rather than a restriction. Null means no host
  /// reports a project, and a spawn would have nowhere to run.
  (String, String)? _firstProject() {
    for (final host in widget.services.fleet.store.hosts) {
      final projects = widget.services.fleet.store.projects(host: host.name);
      if (projects.isEmpty) continue;
      return (host.name, projects.first.root);
    }
    return null;
  }

  /// The host a project added from the sidebar starts on: the place's own,
  /// else the one that lists the first project, else the first host there is.
  /// Null only when the fleet lists no host at all.
  String? _hostForNewProject() {
    final place = _place;
    if (place.kind == PlaceKind.thread) {
      final thread = _threadRef(place);
      if (thread != null) return thread.host;
    }
    if (place.kind == PlaceKind.project) {
      final root = place.id;
      if (root != null) return _hostOfProject(root);
    }
    final first = _firstProject();
    if (first != null) return first.$1;
    final hosts = widget.services.fleet.store.hosts;
    return hosts.isEmpty ? null : hosts.first.name;
  }

  /// Opens the sheet that makes a project (new-project.md), on the host the
  /// place belongs to; the sheet can move it to another. Once the host has
  /// registered the project, its snapshot is read and the project's
  /// conversation opens — the new project is where the next work goes.
  Future<void> _openNewProject(BuildContext context) async {
    final build = widget.services.compose.newProjectFor;
    if (build == null) return;
    final host = _hostForNewProject();
    if (host == null) return;
    final model = build(host);
    ({String host, String root})? made;
    await showNewProjectSheet(
      context,
      model,
      onCreated: (host, root) => made = (host: host, root: root),
    );
    final restored = model.restoredRoot;
    model.dispose();
    final project = made;
    if (project == null) return;
    await widget.services.fleet.store.refresh(project.host);
    if (!mounted) return;
    _memory.rememberProject(project.host, project.root);
    if (restored != null &&
        _cleanedRoot(restored) == _cleanedRoot(project.root)) {
      _go(Place.project(host: project.host, id: project.root));
      if (mounted) {
        setState(
          () => _notice =
              '${_projectNameOf(project.root)} is back, with its work and '
              'settings',
        );
      }
      return;
    }
    _go(Place.conversation(host: project.host, id: project.root));
  }

  /// A folder path without its trailing separators, so a removed root stored
  /// with one still matches the cleaned root the host registered.
  static String _cleanedRoot(String root) =>
      root.replaceAll(RegExp(r'/+$'), '');

  /// A project folder's own name: the last segment of its path.
  static String _projectNameOf(String root) {
    final parts = root
        .replaceAll(RegExp(r'/+$'), '')
        .split('/')
        .where((part) => part.isNotEmpty)
        .toList();
    return parts.isEmpty ? root : parts.last;
  }

  /// Whether a text field has the keyboard, so that a key the shell would
  /// otherwise act on belongs to the field instead.
  ///
  /// A text field keeps its own keys. In this Flutter the field's focus node
  /// is attached by a Focus widget inside EditableText, so the field is an
  /// ancestor of the focused context rather than that context's own widget.
  /// `⌘N` and `⌘1/⌘2/⌘3` all ask here, so a composer that has the keyboard is
  /// not navigated away from mid-sentence.
  bool _editingText() {
    final focused = FocusManager.instance.primaryFocus?.context;
    return focused != null &&
        focused.findAncestorWidgetOfExactType<EditableText>() != null;
  }

  /// ⌘N from anywhere (f9-parity decision 6): a key press does nothing at all
  /// while a text field has the keyboard, so typing a `⌘N` into a composer is
  /// not a key press, and otherwise opens the new-work dialog ([_newWork]).
  ///
  /// The guard belongs to the key path alone. A pointer tap does not take the
  /// keyboard from a composer, so a New button that asked here would be dead
  /// while a field held the keyboard: every button calls [_newWork] directly.
  void _newWorkFromKeys() {
    if (_editingText()) return;
    if (newStartsAgent(_place.kind) || widget.services.talks == null) {
      if (widget.services.compose.newWorkFor != null) _newWork();
    } else {
      _newThread();
    }
  }

  /// Opens a thread not started yet, on the project being looked at when
  /// there is one (marshal-threads T6, T8).
  void _newThread() {
    final filter = _floorProjectFilter;
    if (_place.kind == PlaceKind.floor && filter != null) {
      widget.services.talks?.viewing(null, filter);
    }
    _go(const Place.talk());
  }

  /// Opens the new-work composer (agent-first Studio, task 2): the sidebar's
  /// New, the narrow app bar's plus and `⌘N` all land on the same entry.
  ///
  /// The project in view — the thread's, the project place's — is the one it
  /// opens; a global screen names none, so the entry resolves it: the last
  /// project selected, a selector when several could be meant, or Connect
  /// repository when no host lists one.
  void _newWork() {
    final place = _place;
    String? host;
    String? project;
    if (place.kind == PlaceKind.thread) {
      final thread = _threadRef(place);
      host = thread?.host;
      project = thread?.project;
    } else if (place.kind == PlaceKind.project) {
      final root = place.id;
      if (root != null) {
        host = place.host ?? _hostOfProject(root);
        project = root;
      }
    }
    _go(
      project == null
          ? const Place.conversation()
          : Place.conversation(host: host, id: project),
    );
  }

  /// Opens the place the daemon remembers the person was in (remote Studio plan
  /// 3, task 2): a session or an agent is the thread its id names, a run is the
  /// typed place its id names, and a destination that names a project but no
  /// work in it opens that project's conversation.
  void _openContinue(SharedPlace place) {
    final host = place.host.isEmpty ? null : place.host;
    if (place.id.isEmpty) {
      _go(Place.conversation(host: host, id: place.project));
      return;
    }
    _go(switch (place.kind) {
      'run' => Place.run(host: host, id: place.id),
      _ => Place(PlaceKind.thread, host: host, id: place.id),
    });
  }

  /// Opens the handoff review with [prompt] as the plan's starting text, and
  /// the item approving it creates (F6 decision 9).
  ///
  /// The dialog's "Work item" is the same review a planning thread hands off
  /// to, opened without a capture: the text the person typed is the plan, and
  /// nothing has frozen it.
  Future<void> _openNewWorkItem(
    PlaceNavigation navigation,
    String host,
    String project,
    String prompt, {
    WorkingDraft? draft,
  }) async {
    // A draft the menu reopened brings its own title, plan and spec; a prompt
    // typed here brings the text that is the plan.
    await _openReview(
      navigation,
      host,
      project,
      draft?.content.title ?? _titleOf(prompt),
      draft?.content.plan ?? prompt,
      draft?.content.spec ?? '',
      draft: draft,
    );
  }

  /// Opens the review of a working draft a backlog entry was started as (queue
  /// spec §6.3): a draft is an unfinished handoff, so its review is the handoff
  /// sheet with the draft's own title, plan and spec — the same sheet the
  /// composer's Drafts menu opens a draft into.
  ///
  /// The draft the entry listed is read by its id and handed to the review, so
  /// the store this review autosaves into adopts that version rather than
  /// starting a second one beside it; and the store is disposed only after the
  /// sheet's last edit has been written, so a kept draft is not lost to a
  /// timer that fires after its owner is gone.
  ///
  /// Nothing is created here: the draft already exists, and the review decides
  /// what handing it on does.
  Future<void> _openDraftReview(
    PlaceNavigation navigation,
    String host,
    String project,
    DraftVersion listed,
  ) async {
    // The full version, not the menu's summary: its title, plan and spec are
    // what the review shows, and handing it to the builder is what makes the
    // review's edits go back to this draft.
    final read = widget.services.factory.draftsFor;
    if (read == null) {
      // Without a drafts builder the review could not adopt the version the
      // entry named, so opening one would edit a second draft beside it. The
      // caller does not offer the entry in that case; this keeps the same
      // promise for a partial host that reaches here anyway.
      return;
    }
    final WorkingDraft draft;
    final reader = read(host, project);
    try {
      draft = await reader.read(listed.id);
    } catch (_) {
      // A draft that cannot be read is not opened: the entry said the bridge
      // had it, and a sheet built from nothing would offer a second copy.
      return;
    } finally {
      reader.dispose();
    }
    if (!mounted) return;
    await _openReview(
      navigation,
      host,
      project,
      draft.content.title,
      draft.content.plan,
      draft.content.spec,
      draft: draft,
    );
  }

  /// Opens one review and, once it closes, the place its item belongs.
  ///
  /// Both ways in — the composer's prompt, and a draft a menu or a backlog
  /// entry listed — end here, because the ordering below is what keeps the
  /// review's work: the sheet's last write is flushed while its store is still
  /// alive, and the store is disposed only after that write has landed. Keeping
  /// it in one place is what stops an edit being lost to a timer that fires
  /// after its owner is gone.
  Future<void> _openReview(
    PlaceNavigation navigation,
    String host,
    String project,
    String title,
    String plan,
    String spec, {
    WorkingDraft? draft,
  }) async {
    final build = widget.services.factory.handoffFor;
    if (build == null) return;
    final model = await build(host, project, title, plan, spec, draft: draft);
    // The project's settings are read before the sheet opens, so the place may
    // be gone by now; the review is disposed rather than opened on a dead
    // context.
    if (!mounted) {
      model.drafts?.dispose();
      model.dispose();
      return;
    }
    final item = await showHandoffSheet(context, model);
    // The form flushes as it closes, and the store is disposed only after that
    // write has landed: a draft disposed mid-save would lose the last edit.
    await model.flush();
    final drafts = model.drafts;
    // What approving produced: the created item's id, or the one a kept draft
    // converted into — a conversion answers an id, not a whole item.
    final opened = item ?? model.approvedItemID;
    model.dispose();
    drafts?.dispose();
    if (opened != null) {
      navigation.go(Place(PlaceKind.thread, host: host, id: opened));
    }
  }

  /// The title a work item started from a prompt takes: its first line, so the
  /// board reads as the person wrote it rather than as "Work item" repeated.
  static String _titleOf(String prompt) {
    final line = prompt.trim().split('\n').first.trim();
    if (line.isEmpty) return 'Work item';
    return line.length <= 72 ? line : '${line.substring(0, 71)}…';
  }

  /// Opens a run a project page listed (F6 decision 12): remembers it as a
  /// plan-run thread and the digest the list carried, so its place draws the
  /// run's lanes rather than the agent's transcript.
  void _openRun(PlaceNavigation navigation, String host, ProjectRun run) {
    setState(() {
      _runs[run.agentID] = model.ThreadRef(
        host: host,
        id: run.agentID,
        project: run.project,
        title: run.name.isEmpty ? 'Plan run' : run.name,
        kind: model.ThreadKind.planRun,
        status: run.status,
        headline: run.headline,
        lastActive: run.at,
      );
      final digest = run.digest;
      if (digest != null) _runDigests[run.agentID] = digest;
    });
    navigation.go(Place(PlaceKind.thread, host: host, id: run.agentID));
  }

  /// Whether a work item can be started: through the composer, or straight
  /// into the handoff review.
  bool get _canNewWorkItem =>
      widget.services.compose.newWorkFor != null ||
      widget.services.factory.handoffFor != null;

  /// The one way *New work item* opens, wherever it is asked for: the work
  /// item form in a sheet. It is for the project of the [selected] or open
  /// item, else the last project, else the first one.
  Future<void> _openNewWorkItemSheet(
    PlaceNavigation navigation, {
    FloorOrderSummary? selected,
  }) async {
    final open = selected == null ? _threadRef(_place) : null;
    String? host = selected?.host ?? open?.host;
    String? project = selected?.item.projectRoot ?? open?.project;
    // A project's own page names the project its New starts in.
    if (selected == null && _place.kind == PlaceKind.project) {
      final root = _place.id;
      if (root != null) {
        host = _place.host ?? _hostOfProject(root);
        project = root;
      }
    }
    if (host == null || project == null || project.isEmpty) {
      final last = _memory.lastProject;
      if (last != null) {
        host = last.host;
        project = last.project;
      }
    }
    if (host == null || project == null) {
      final first = _firstProject();
      host = first?.$1;
      project = first?.$2;
    }
    if (host == null || project == null) {
      navigation.go(const Place.conversation());
      return;
    }

    final buildNewWork = widget.services.compose.newWorkFor;
    if (buildNewWork != null) {
      final composerModel = buildNewWork(host, project)
        ..selectKind(NewWorkKind.workItem);
      await Sheet.show<void>(
        context,
        Sheet(
          title: 'New work item',
          child: ProjectComposer(
            model: composerModel,
            project: project,
            host: host,
            inSheet: true,
            // A host that cannot run a model is one step from being able to:
            // the link closes this sheet and opens Connections on the host the
            // order would start on, which is the one whose provider is missing
            // — Settings' own first section is Hosts, which fixes nothing here.
            onSetUpModel: () {
              Navigator.of(context).maybePop();
              _go(
                Place(
                  PlaceKind.settings,
                  section: 'connections',
                  host: composerModel.host,
                ),
              );
            },
            onStarted: (agentId) {
              Navigator.of(context).maybePop();
              final targetHost = composerModel.host;
              final targetProject =
                  composerModel.choices['Project'] ?? project!;
              _memory
                ..rememberProject(targetHost, targetProject)
                ..rememberThread(targetHost, targetProject, agentId);
              // The same place, kept on the daemon for a second device (plan
              // 3, task 2): a work order started here is what a phone is
              // offered as Continue.
              _rememberForOperator(
                host: targetHost,
                project: targetProject,
                thread: agentId,
              );
              navigation.go(
                Place(PlaceKind.thread, host: targetHost, id: agentId),
              );
            },
            onWorkItem: (prompt) {
              Navigator.of(context).maybePop();
              final targetHost = composerModel.host;
              final targetProject =
                  composerModel.choices['Project'] ?? project!;
              unawaited(
                _openNewWorkItem(navigation, targetHost, targetProject, prompt),
              );
            },
          ),
        ),
      );
      composerModel.dispose();
      return;
    }

    await _openNewWorkItem(navigation, host, project, '');
  }
}

/// Whether a composer's drafts must be rebuilt because the scope moved: the
/// drafts belong to one project on one host, so either chip moving means the
/// list on screen is another project's — or, for the same root, another
/// daemon's, which holds different drafts.
///
/// It is a value rather than an inline comparison so the host half of the rule
/// is pinned by a test: leaving the host out keeps a previous host's drafts in
/// the menu, and a draft read from it cannot be saved on the host a sheet would
/// then be built for.
bool draftsScopeMoved({
  required String? builtRoot,
  required String? builtHost,
  required String project,
  required String host,
}) => project != builtRoot || host != builtHost;

/// Hands the route it is drawn in to [onRoute], so the shell can close the
/// review's own sheet and any confirmation above it, and no route below.
class _ReviewRouteProbe extends StatefulWidget {
  const _ReviewRouteProbe({required this.onRoute, required this.child});

  final void Function(Route<dynamic>? route) onRoute;
  final Widget child;

  @override
  State<_ReviewRouteProbe> createState() => _ReviewRouteProbeState();
}

class _ReviewRouteProbeState extends State<_ReviewRouteProbe> {
  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    widget.onRoute(ModalRoute.of(context));
  }

  @override
  Widget build(BuildContext context) => widget.child;
}

/// What the shell hands the place it draws: its one way of leaving, which
/// asks the unsaved-edit guard first, and the guard itself, so a place that
/// edits watches the models it holds while it is mounted.
class PlaceNavigation {
  const PlaceNavigation({
    required this.go,
    this.replace,
    required this.unsaved,
    this.host,
  });

  /// Opens a place, after asking about an unsaved edit when there is one.
  final void Function(Place place) go;

  /// Opens a place in place of the one on screen, with no step in the history:
  /// what the Marshal page does when the bare place resolves to a thread. Null
  /// where nothing can replace the address, as in a fixture.
  final void Function(Place place)? replace;

  /// The shell's one guard. A place watches the models it is editing when it
  /// mounts and drops them when it goes.
  final UnsavedGuard? unsaved;

  /// The host the sidebar's switcher has in scope, or null for every host.
  ///
  /// A place that reads one bridge — Marshal's tasks are host-local — resolves
  /// its host from this before falling back to the first host that answers, so
  /// the sidebar's choice is honoured without every place plumbing a
  /// switcher of its own.
  final String? host;
}

/// The review a planning thread hands off to: the capture the person just
/// reviewed, the plan and specification it froze, and the planning thread it
/// belongs to (external agents plan 5, task 7).
///
/// It is a named function beside the place rather than three arguments written
/// inline, because this binding is the whole of "the draft is built from the
/// capture": a screen that passed no snapshot would still open a review, and
/// only a test that reads these arguments can tell the difference.
Future<HandoffModel> reviewForPlan(
  HandoffBuilder build,
  model.ThreadRef thread,
  PlanHandoffModel plan,
  PlanSnapshot snapshot,
) => build(
  thread.host,
  thread.project,
  thread.title,
  // The review is bound to the snapshot, so these two are what it displays as
  // the plan and the specification: the bytes the bridge froze, never the
  // field's later text.
  snapshot.plan,
  snapshot.spec,
  // The route a capture-bound handoff posts to is the agent's, which is the
  // planning thread's own id.
  agentID: plan.agentID,
  snapshot: snapshot,
);

/// One project's place (F6 decision 12): its work, its automations, its
/// defaults and its health.
///
/// It owns the page's model, built from the app's seam and disposed when the
/// place goes, and it reads the board's items from the one factory store that
/// polls them (F6 decision 14) rather than fetching a list of its own.
class _ProjectPlace extends StatefulWidget {
  const _ProjectPlace({
    super.key,
    required this.root,
    required this.host,
    required this.build,
    required this.store,
    this.marshalAccess,
    this.backlog,
    this.recallFor,
    this.frictionFor,
    this.factory,
    this.guard,
    this.now,
    this.onOpenItem,
    this.onOpenAgent,
    this.onOpenSession,
    this.onOpenRun,
    this.onOpenAutomations,
    this.onNewWork,
    this.onOpenDraft,
    this.removeProjectFor,
    this.onRemoved,
    this.onOpenWork,
    this.initialTab = 0,
  });

  final String root;
  final String host;
  final ProjectModel Function(String host, String root) build;

  /// Builds one removal model for this project. Null leaves both ways to
  /// remove it off the page.
  final RemoveProjectModel Function(String host, String root)? removeProjectFor;

  /// Told the project's name once it has been removed from this Studio.
  final void Function(String name)? onRemoved;

  /// Opens Work, offered when the project was removed elsewhere while its page
  /// is open.
  final VoidCallback? onOpenWork;

  /// Builds what Marshal's own session may do in this project's factory. Null
  /// leaves the Defaults tab's section of that name out.
  final MarshalAccessModel Function(String host, String root)? marshalAccess;

  /// Builds the project's backlog (queue spec §8). Null leaves the Backlog tab
  /// saying the bridge holds none.
  final BacklogModel Function(String host, String root)? backlog;

  /// Builds the project's read-only Recall model (ML-08). Null leaves
  /// "Search past work" off the page.
  final ProjectRecallModel Function(String host, String root)? recallFor;

  /// Builds the project's harness friction review model (ML-09). Null leaves
  /// "Review harness friction" off the page.
  final ProjectFrictionModel Function(String host, String root)? frictionFor;

  final FleetStore store;
  final FactoryStore? factory;
  final UnsavedGuard? guard;
  final DateTime? now;
  final void Function(WorkItemView item)? onOpenItem;
  final void Function(model.ThreadRef agent)? onOpenAgent;
  final void Function(model.ThreadRef session)? onOpenSession;
  final void Function(ProjectRun run)? onOpenRun;
  final void Function(int? tab)? onOpenAutomations;

  /// Opens the Studio's new-work dialog for this project: the page's "New".
  final VoidCallback? onNewWork;

  /// Opens the working draft a backlog entry was started as, the way the
  /// composer's Drafts menu opens one (queue spec §6.3). Null leaves the
  /// entry's sheet saying where the draft went.
  final void Function(DraftVersion draft)? onOpenDraft;

  /// The tab the page opens on: Work is 0, Backlog 1, Automations 2,
  /// Defaults 3, Health 4.
  final int initialTab;

  @override
  State<_ProjectPlace> createState() => _ProjectPlaceState();
}

class _ProjectPlaceState extends State<_ProjectPlace> {
  /// The page's model: built once for this project, and disposed with it.
  late final ProjectModel _model = widget.build(widget.host, widget.root);

  /// The project's backlog, built once with the page and disposed with it.
  late final BacklogModel? _backlog = widget.backlog?.call(
    widget.host,
    widget.root,
  );

  /// What Marshal may do in this project's factory, built with the page and
  /// rebuilt when the id its host reports for the project changes.
  ///
  /// The route is keyed by that id, and a host can answer the projects list
  /// after the page is built (or mint the id later), so a model built with
  /// none would say "no id yet" for the page's whole life.
  MarshalAccessModel? _access;
  String _accessId = '';

  /// The repository the evidence beside the editor was last read for.
  String _repo = '';

  @override
  void initState() {
    super.initState();
    widget.factory?.addListener(_changed);
    widget.store.addListener(_changed);
    // The project's own settings are where its intake repository is, and that
    // is what the evidence offered beside the editor is filtered by.
    _model.addListener(_repositoryChanged);
    _syncAccess();
  }

  @override
  void dispose() {
    widget.store.removeListener(_changed);
    widget.factory?.removeListener(_changed);
    _model.removeListener(_repositoryChanged);
    _backlog?.dispose();
    _access?.dispose();
    _model.dispose();
    super.dispose();
  }

  /// Builds the access model with the project's id as the store holds it now,
  /// and rebuilds it when that id changes.
  void _syncAccess() {
    final build = widget.marshalAccess;
    if (build == null) return;
    final id = widget.store.projectId(widget.host, widget.root) ?? '';
    if (_access != null && id == _accessId) return;
    final held = _access;
    _access = build(widget.host, widget.root);
    _accessId = id;
    held?.dispose();
  }

  /// Rebuilds when the project names another repository.
  ///
  /// Only that changes what the place hands the page: the page reads its own
  /// model and draws itself, so a draft edit needs no rebuild here. It also
  /// keeps the first read's notice — which the page posts while the place is
  /// mounting — from rebuilding the tree mid-build, when nothing has changed
  /// yet.
  void _repositoryChanged() {
    if (!mounted || _model.repoID == _repo) return;
    _repo = _model.repoID;
    setState(() {});
  }

  void _changed() {
    if (!mounted) return;
    _syncAccess();
    setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final factory = widget.factory;
    // The board draws views of the items the one factory store holds (F6
    // decision 14).
    final items = [
      for (final item
          in factory?.items(host: widget.host, projectRoot: widget.root) ??
              const [])
        WorkItemView.of(
          widget.host,
          item,
          held: factory?.isHeld(widget.host, item.id) ?? false,
          hold: factory?.holdOf(widget.host, item.id),
          merge: factory?.mergePhaseFor(widget.host, item.id),
          whole: factory?.isFull(widget.host, item.id) ?? false,
        ),
    ];
    // A factory worker is not an independent agent (F6 decision 13).
    final workers = factory?.workerAgentIds ?? const <String>{};
    final agents = [
      for (final agent in widget.store.agents(host: widget.host))
        if (agent.project == widget.root && !workers.contains(agent.id))
          model.threadFor(widget.host, agent),
    ];
    return ProjectPage(
      model: _model,
      initialTab: widget.initialTab,
      hostLabel: widget.host,
      recallFor: widget.recallFor,
      frictionFor: widget.frictionFor,
      items: items,
      agents: agents,
      sessions: _sessions(),
      sessionsError: widget.store.sessionsError(widget.host, widget.root),
      guard: widget.guard,
      now: widget.now,
      onOpenItem: widget.onOpenItem,
      onOpenAgent: widget.onOpenAgent,
      onOpenSession: widget.onOpenSession,
      onOpenRun: widget.onOpenRun,
      onOpenAutomations: widget.onOpenAutomations,
      onRetrySessions: () => unawaited(
        widget.store.refreshSessions(widget.host, root: widget.root),
      ),
      onNewWork: widget.onNewWork,
      backlog: _backlog,
      access: _access,
      onOpenDraft: widget.onOpenDraft,
      removeProjectFor: widget.removeProjectFor == null
          ? null
          : () => widget.removeProjectFor!(widget.host, widget.root),
      onRemoved: widget.onRemoved,
      onOpenWork: widget.onOpenWork,
      removed:
          widget.store.projectsKnown(widget.host) &&
          widget.store
              .projects(host: widget.host)
              .every((project) => project.root != widget.root),
      observedChecks:
          factory?.observedChecks(
            projectRoot: widget.root,
            // Evidence comes from the same project *and* repository (F6
            // decision 12), so the project's intake repository filters it; a
            // project that names none filters by nothing.
            repoID: _model.repoID,
          ) ??
          const [],
    );
  }

  /// This project's sessions on this host: open first, then closed, each part
  /// newest first, and a tie broken by id as the sidebar breaks one
  /// (P7 decision 8).
  List<model.ThreadRef> _sessions() {
    final sessions = [
      for (final hosted in widget.store.sessions(host: widget.host))
        if (hosted.root == widget.root)
          model.threadOfSession(hosted.host, hosted.root, hosted.row),
    ];
    sessions.sort((a, b) {
      if (a.closed != b.closed) return a.closed ? 1 : -1;
      final byTime = b.lastActive.compareTo(a.lastActive);
      return byTime != 0 ? byTime : a.id.compareTo(b.id);
    });
    return sessions;
  }
}

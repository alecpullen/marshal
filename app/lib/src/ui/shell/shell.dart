import 'dart:async';

import 'package:flutter/foundation.dart'
    show TargetPlatform, defaultTargetPlatform, kIsWeb, setEquals;
import 'package:flutter/services.dart'
    show Clipboard, ClipboardData, SystemNavigator;

import '../../model/age.dart';
import '../../model/backlog_model.dart';
import '../../model/child_thread_model.dart';
import '../../model/composer_model.dart';
import '../../model/drafts_model.dart';
import '../../model/factory_priority.dart';
import '../../model/factory_store.dart';
import '../../model/factory_usage_model.dart';
import '../../model/floor_list_model.dart';
import '../../model/floor_model.dart';
import '../../model/floor_seen_model.dart';
import '../../model/floor_timeline_model.dart';
import '../../model/handoff_model.dart';
import '../../model/hosts_model.dart' show HostDrain;
import '../../model/marshal_access_model.dart';
import '../../model/marshal_activity.dart' show MarshalAuditSource;
import '../../model/marshal_cards.dart';
import '../../model/marshal_model.dart';
import '../../model/marshal_proposal.dart';
import '../../model/marshal_reference.dart';
import '../../model/marshal_supervisor.dart';
import '../../model/marshal_blocker.dart' show buildMarshalBlocker;
import '../../model/marshal_work.dart'
    show
        MarshalReadiness,
        MarshalSubmissionLink,
        MarshalWork,
        MarshalWorkItem,
        MarshalWorkWorker;
import '../../model/model_choices.dart';
import '../../model/new_project_model.dart';
import '../../model/new_work_model.dart';
import '../../model/fleet_store.dart';
import '../../model/inbox_model.dart';
import '../../model/inbox_model.dart' as inbox;
import '../../model/inspector_state.dart';
import '../../model/nav_model.dart';
import '../../model/overview_model.dart'
    show FleetAudit, FleetUsage, buildOverview;
import '../../model/place.dart';
import '../../model/place_host.dart'
    show OwnerRead, OwnerResolution, OwnerState, placeHost, resolveOwner;
import '../../model/per_host.dart';
import '../../model/plan_handoff_model.dart';
import '../../model/plan_progress.dart';
import '../../model/provider_usage_model.dart';
import '../../model/plan_snapshot.dart';
import '../../model/project_model.dart';
import '../../model/rack_model.dart' show RackSlot;
import '../../model/queue_model.dart';
import '../../model/route_translation.dart';
import '../../model/selection.dart' show ProjectMemory, SharedPlace;
import '../../model/session_access_model.dart';
import '../../model/session_overview.dart';
import '../../model/signals_store.dart';
import '../../model/source_state.dart';
import '../../model/pulls_model.dart';
import '../../model/revision_model.dart';
import '../../model/run_model.dart';
import '../../model/parked_transcript_store.dart';
import '../../model/share_model.dart';
import '../../model/stack_store.dart';
import '../../model/thread_ref.dart' as model;
import '../../model/thread_view_state.dart';
import '../../model/tui_command.dart';
import '../../model/work_item_model.dart'
    show
        WorkItemView,
        WorkItemWorker,
        WorkerState,
        isHistoricalItem,
        retryModelChoices,
        roleWords,
        statusOfItem,
        steerWorker,
        threadOfItem,
        workerStateOf;
import '../floor/floor_item_view.dart';
import '../floor/floor_queue.dart' show FloorQueueView;
import '../floor/floor_screen.dart';
import '../floor/parked_transcript_body.dart';
import '../floor/transcript_modal.dart';
import '../inbox/answerable_ask.dart';
import '../inbox/inbox.dart' show Inbox;
import '../factory/approve_together_sheet.dart';
import '../factory/edges_sheet.dart';
import '../factory/handoff_sheet.dart';
import '../factory/revision_sheet.dart';
import '../factory/run_screen.dart';
import '../factory/stop_confirm.dart';
import '../factory/work_item_screen.dart';
import '../kit/kit.dart';
import '../marshal/conversation_card.dart';
import '../marshal/blocker_detail.dart';
import '../marshal/marshal_place.dart';
import '../marshal/reference_picker.dart';
import '../marshal/supervisor_overview.dart' show SupervisorCurrentTask;
import '../marshal/supervisor_panel.dart' show SupervisorPanelMemory;
import '../marshal/worker_detail.dart';
import '../overview/overview.dart' show Overview;
import '../project/project_page.dart';
import '../pulls/fix_control.dart';
import '../pulls/merge_control.dart';
import '../pulls/send_back_control.dart';
import '../pulls/pulls_place.dart';
import '../sections/unsaved_guard.dart';
import '../new_work/project_composer.dart';
import '../thread/child_panel.dart';
import '../thread/plan_handoff_sheet.dart';
import '../thread/share_sheet.dart';
import '../thread/thread_composer.dart';
import '../thread/thread_screen.dart';
import '../thread/transcript.dart' show Transcript;
import 'new_project_sheet.dart';
import 'host_switcher.dart';
import 'keys.dart';
import 'placeholder.dart';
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
/// content beside it. Below 760 the navigation becomes a panel over the
/// content, opened from the app bar the narrow layout needs.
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
    this.onOpenProject,
    this.onLeaveSettings,
    this.onAttachTui,
    this.onDismissNotice,
    this.searchFocus,
    this.initiallyExpanded = false,
    this.onHostScope,
    this.onNavigation,
    this.subagentStore,
    this.childThreadFor,
    this.usage,
    this.workItems = const [],
    this.workers = const [],
    this.onOpenWorkItem,
  });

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

  /// The node the bar's search field draws its keyboard from, so `⌘K` can put
  /// the keyboard there from anywhere. Null leaves the field its own node.
  final FocusNode? searchFocus;

  /// The usage indicator the bar's `status` slot shows (design-system.md §5).
  /// Null leaves the slot to the needs-you tray alone.
  final Widget? usage;

  /// The work orders the bar's search finds. The composition root already
  /// holds the Floor's model, so it passes these too.
  final List<FloorOrderSummary> workItems;

  /// The worker agents the bar's search finds.
  final List<RackSlot> workers;

  /// Opens a work item a search result names: the Floor's own card opener.
  final void Function(String host, String itemID)? onOpenWorkItem;

  /// Starts with the navigation panel expanded rather than slim.
  final bool initiallyExpanded;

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

  @override
  State<Shell> createState() => _ShellState();
}

class _ShellState extends State<Shell> {
  /// The host the tree shows, or null for every host.
  String? _host;

  /// The navigation panel is expanded on the wide layout, or open on the narrow
  /// one, where it is a drawer beneath the bar.
  late bool _panel = widget.initiallyExpanded;

  /// The bar's search: its field, what was typed in it, and whether the
  /// narrow layout's search sheet is open.
  final _search = TextEditingController();
  String _searchQuery = '';
  bool _searchOpen = false;

  DateTime get _now => widget.now ?? DateTime.now();

  @override
  void dispose() {
    _search.dispose();
    super.dispose();
  }

  /// Empties the search and closes the narrow search sheet, if it is open.
  void _closeSearch() {
    _search.clear();
    setState(() {
      _searchQuery = '';
      _searchOpen = false;
    });
  }

  /// Opens the narrow layout's search sheet.
  void _openSearch() => setState(() => _searchOpen = true);

  /// Whether the window is wide enough for the panel to stand beside the page
  /// rather than be a drawer over it.
  bool get _wide => MediaQuery.sizeOf(context).width >= Layout.narrow;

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
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final layout = narrow
        ? Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // The open drawer sits beneath the compact bar (design-system.md
              // §5): no page body stands above it to supply one, so the shell
              // draws the bar for the place the drawer covers.
              if (_panel) _bar(title: placeTitle(widget.place, widget.nav)),
              Expanded(
                child: _panel
                    ? _sidebar(expanded: true, docked: false)
                    : TopBarScope(bar: _bar, child: _content()),
              ),
            ],
          )
        : _desktop();
    return Actions(
      actions: {
        FocusSearchIntent: CallbackAction<FocusSearchIntent>(
          onInvoke: (_) {
            widget.searchFocus?.requestFocus();
            return null;
          },
        ),
      },
      child: Focus(autofocus: true, child: layout),
    );
  }

  /// The wide layout: the one navigation panel, slim or expanded, beside the
  /// page. The toggle changes the panel in place; there is no second column.
  Widget _desktop() {
    return Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _sidebar(expanded: _panel, docked: true, onToggle: _togglePanel),
        Expanded(
          child: LayoutBuilder(
            builder: (context, constraints) {
              final media = MediaQuery.of(context);
              // Docking the expanded panel can make the page narrow enough to
              // need compact controls and a sheet inspector.
              return MediaQuery(
                data: _panel
                    ? media.copyWith(
                        size: Size(constraints.maxWidth, media.size.height),
                      )
                    : media,
                child: TopBarScope(bar: _bar, child: _content()),
              );
            },
          ),
        ),
      ],
    );
  }

  String get _panelTooltip =>
      _panel ? 'Close the navigation' : 'Projects and threads';

  void _togglePanel() => setState(() => _panel = !_panel);

  void _closeNarrowPanel() {
    if (_panel && MediaQuery.sizeOf(context).width < Layout.narrow) {
      setState(() => _panel = false);
    }
  }

  void _openFleetInTui() {
    _closeNarrowPanel();
    final command = tuiFleetCommand(host: _host);
    final onAttach = widget.onAttachTui;
    if (onAttach != null) {
      onAttach(command);
    } else {
      unawaited(Clipboard.setData(ClipboardData(text: command)));
    }
  }

  Widget _sidebar({
    required bool expanded,
    required bool docked,
    VoidCallback? onToggle,
  }) => Sidebar(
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
    docked: docked,
    onToggle: onToggle,
  );

  /// The place's content, handed the shell's one way of leaving: the sidebar,
  /// the app bar and whatever the place itself draws all come through
  /// [_leave], so no path can leave a dirty place without asking.
  Widget _place() => widget.content(
    PlaceNavigation(
      go: (place) => _leave(() => widget.onSelect(place)),
      unsaved: widget.unsaved,
      host: _host,
    ),
  );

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
    _closeNarrowPanel();
    go();
  }

  /// The one bar above the page, with the shell's own chrome filled in
  /// (design-system.md §5): the drawer toggle on the narrow bar, the search
  /// field (wide) or its icon (narrow), the usage indicator and the
  /// needs-you tray, and the place-level New.
  ///
  /// A page that draws a `PageBody`, the `FloorScreen` or a `ThreadHeader`
  /// calls it through the scope it reads from [TopBarScope].
  TopBar _bar({
    required String title,
    String? subtitle,
    List<Widget> extras = const [],
    List<Widget> facts = const [],
    List<Widget> actions = const [],
    TelemetryUsage? usage,
  }) {
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final tray = IconBtn(
      Glyphs.tray,
      tooltip: 'Needs you',
      onTap: () => _leave(() => widget.onSelect(const Place(PlaceKind.inbox))),
    );
    // A page that already supplies a primary "New" action of its own — the
    // Overview's New, the Project page's New, a PageBody page passing
    // `Btn.primary('New', …)` — keeps its own actions; the shell adds the
    // place-level New only where the bar has none. The Floor's "New work item"
    // is a different action, so the place-level New stays beside it.
    bool hasOwnNew(List<Widget> supplied) => supplied.any(
      (action) =>
          (action is Btn && action.primary && action.label == 'New') ||
          (action is Row &&
              action.children.any(
                (c) => c is Btn && c.primary && c.label == 'New',
              )),
    );
    return TopBar(
      compact: narrow,
      leading: narrow
          ? IconBtn(
              _panel ? Glyphs.xmark : Glyphs.sidebar_left,
              tooltip: _panelTooltip,
              onTap: _togglePanel,
            )
          : null,
      search: narrow
          ? IconBtn(
              Glyphs.search,
              tooltip: 'Search',
              onTap: () => _openSearchSheet(context),
            )
          : _searchPopover(),
      status: Row(
        mainAxisSize: MainAxisSize.min,
        children: [tray, ?widget.usage],
      ),
      title: title,
      subtitle: subtitle,
      extras: extras,
      facts: facts,
      usage: usage,
      actions: [
        ...actions,
        if (widget.onNew != null && !hasOwnNew(actions))
          IconBtn(
            Glyphs.plus,
            tooltip: 'New',
            onTap: () => _leave(widget.onNew!),
          ),
      ],
    );
  }

  /// The wide bar's search: one field with its popover below it.
  Widget _searchPopover() => SearchPopover(
    controller: _search,
    focusNode: widget.searchFocus,
    query: _searchQuery,
    fixed: widget.nav.fixed,
    projects: widget.nav.projects,
    workItems: widget.workItems,
    workers: widget.workers,
    onQuery: (text) => setState(() => _searchQuery = text),
    onSelect: (place) => _leave(() => _select(place)),
    onOpenWorkItem: widget.onOpenWorkItem ?? (_, _) {},
    onClose: _closeSearch,
  );

  /// Opens the narrow layout's search: the same popover in a `Sheet`.
  Future<void> _openSearchSheet(BuildContext context) async {
    if (_searchOpen) return;
    _openSearch();
    try {
      await Sheet.show<void>(
        context,
        Sheet(
          title: 'Search',
          child: SearchPopover(
            controller: _search,
            focusNode: widget.searchFocus,
            query: _searchQuery,
            fixed: widget.nav.fixed,
            projects: widget.nav.projects,
            workItems: widget.workItems,
            workers: widget.workers,
            onQuery: (text) => setState(() => _searchQuery = text),
            onSelect: (place) => _leave(() => _select(place)),
            onOpenWorkItem: widget.onOpenWorkItem ?? (_, _) {},
            onClose: () {
              _closeSearch();
              Navigator.of(context).maybePop();
            },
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
  Widget _content() {
    final body = _body();
    final notice = widget.notice;
    if (notice == null) return body;
    // One line above the place, never a state of its own: the place it
    // opened is a real one, and the line says why it is not the one the link
    // named (F8 decision 2).
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _noticeLine(notice),
        const Hairline(),
        Expanded(child: body),
      ],
    );
  }

  /// The line a link from the old Studio or a TUI handoff confirmation shows.
  Widget _noticeLine(String notice) {
    final e = Ember.of(context);
    final dismiss = widget.onDismissNotice;
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Space.s12,
        Layout.pageSide,
        Space.s12,
      ),
      child: Row(
        children: [
          Expanded(child: Text(notice, style: e.small.tint(e.muted))),
          if (dismiss != null) ...[
            const SizedBox(width: Space.s8),
            IconBtn(Glyphs.xmark, tooltip: 'Dismiss', onTap: dismiss),
          ],
        ],
      ),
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
            child: HostSwitcher(
              hosts: widget.hosts,
              selected: host,
              onSelect: _setHost,
              now: _now,
            ),
          ),
        ),
        Expanded(child: place),
      ],
    );
  }

  /// The place's content, without the notice.
  Widget _body() {
    final content = _hostPlace() ?? _place();
    final state = widget.state;
    if (state == null) return content;
    if (state == StateKind.stale) {
      // Stale keeps the last data and marks it: never present old data as
      // current, and never infer failure from a lost connection.
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Layout.pageSide,
              Layout.pageTop,
              Layout.pageSide,
              0,
            ),
            child: StateMessage.stale(
              age: _oldestContact(),
              detail: 'The fleet has not answered; this is what it last said.',
            ),
          ),
          Expanded(child: content),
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

/// The shell's state, from what the fleet holds (§7).
///
/// A host whose token the bridge refused is `unauthorized`, never
/// `unavailable`: the two look the same from the page — nothing arrives — but
/// only one of them is about reachability, and sending a reader to check the
/// network when they need to sign in is the wrong answer to give.
StateKind? fleetStateKind({
  required bool read,
  required bool failed,
  required bool anyAgents,
  required List<HostView> hosts,
}) {
  if (!read) return StateKind.loading;
  if (hosts.isEmpty) return failed ? StateKind.error : StateKind.empty;
  if (!anyAgents && hosts.every((host) => !host.live)) {
    // Nothing is showing, so the page says why. A refusal is the one cause a
    // reader can act on, so it is named ahead of the silence beside it.
    return hosts.any((host) => host.refused)
        ? StateKind.unauthorized
        : StateKind.unavailable;
  }
  if (hosts.any((host) => !host.live)) return StateKind.stale;
  return null;
}

/// The Floor's state and the words that go with it, from what the fleet says
/// ([fleet], [fleetFailure]) and what the factory's own list read said.
///
/// Orders that were read stay on screen: a failed refresh over them is `stale`,
/// so the data is kept and marked, never wiped. A first read that failed has no
/// orders to keep, and says so as one `error` with its sentence. It is never
/// `empty` and never `stale`, because the floor was not found empty: it was not
/// read, and a stale mark with nothing under it claims data that was never
/// there.
///
/// A [factory] of null is a Floor with no factory list to read, or a fleet not
/// read yet: the fleet's own answer stands.
(StateKind?, String?) floorStateKind({
  required StateKind? fleet,
  required String? fleetFailure,
  required FactoryStore? factory,
  required List<HostView> hosts,
  required bool hasOrders,
}) {
  if (factory == null || hosts.isEmpty) return (fleet, fleetFailure);
  final refused = hosts.where((host) => host.refused).firstOrNull;
  if (!hasOrders && fleet == StateKind.unauthorized) {
    return (fleet, refused?.name);
  }
  final failure = hosts
      .map((host) => factory.failure(host.name))
      .nonNulls
      .firstOrNull;
  if (hasOrders) {
    // A host can answer the order list before its fleet stream connects.
    if (failure != null ||
        hosts.any((host) => !host.live && host.reach.name != 'connecting')) {
      return (StateKind.stale, failure);
    }
    return (null, null);
  }
  if (hosts.any(
    (host) =>
        !host.refused &&
        !factory.loaded(host.name) &&
        factory.failure(host.name) == null,
  )) {
    return (StateKind.loading, null);
  }
  if (failure != null) {
    if (hosts.any((host) => factory.loaded(host.name))) {
      // Read before and empty, and the refresh failed: what was read stands.
      return (StateKind.stale, failure);
    }
    // Nothing was ever read. A host the fleet knows is away says so as such;
    // anything else is the read's own failure, as an error.
    final away = fleet == StateKind.unavailable;
    return (away ? fleet : StateKind.error, failure);
  }
  if (hosts.every((host) => host.live || host.reach.name == 'connecting')) {
    return (null, null);
  }
  return (fleet, null);
}

/// What a queue read that failed before anything was read says, in the design
/// system's states (§7): a host the fleet cannot reach, or a bridge that
/// cannot serve the queue at all, is `unavailable`; a token the host refuses is
/// `unauthorized`; anything else is an error this Studio cannot explain.
///
/// A live bridge with no queue route answers 404, which is the same fact from
/// the reader's side as a host that is away: this daemon offers no queue here.
StateKind queueFailureState({
  required String? reach,
  required bool unavailable,
}) {
  if (unavailable) return StateKind.unavailable;
  return switch (reach) {
    'unreachable' => StateKind.unavailable,
    'unauthorized' => StateKind.unauthorized,
    _ => StateKind.error,
  };
}

/// The Studio: what the fleet holds, drawn at one place.
///
/// It is the one place that reads the stores, and it hands the shell data
/// (F2 decision 3): the sidebar, the Overview and the Inbox never touch a
/// store themselves.
class Studio extends StatefulWidget {
  const Studio({
    super.key,
    required this.store,
    required this.inbox,
    this.pulls,
    this.factory,
    this.drainFor,
    this.observeDrain,
    this.pauseRunningWork,
    this.drainUpdates,
    this.queueFor,
    this.read,
    this.readAudit,
    this.readAuditRecords,
    this.readUsage,
    this.threadStore,
    this.subagentStore,
    this.childThreadFor,
    this.deleteSessionFor,
    this.parkedTranscriptFor,
    this.composerFor,
    this.newWorkFor,
    this.marshalFor,
    this.canAskMarshal,
    this.canApproveMarshal,
    this.memory,
    this.shareFor,
    this.inspectorFor,
    this.newProjectFor,
    this.handoffFor,
    this.draftsFor,
    this.planHandoffFor,
    this.sourceHandoffFor,
    this.runFor,
    this.answerRunFor,
    this.rosterFor,
    this.ownerFor,
    this.projectFor,
    this.marshalAccessFor,
    this.backlogFor,
    this.automationsFor,
    this.libraryFor,
    this.settingsFor,
    this.onNavigation,
    this.onOpenAuditFor,
    this.signals,
    this.plans,
    this.density = Density.comfortable,
    this.initialPlace = const Place.floor(),
    this.startPage,
    this.onResumed,
    this.seen,
    this.readPreference,
    this.writePreference,
  });

  final FleetStore store;
  final InboxModel inbox;

  /// The pull requests: their place, their ready count in the sidebar, and
  /// the one click a failing card offers. Null leaves the place planned, so a
  /// host that wires no bridge never draws one as working.
  final PullsModel? pulls;

  /// The work items, when the app holds them: a work item is a thread of its
  /// own kind, with its stage, its activity and its five tabs (F6 decisions
  /// 13 and 14). Null leaves a work item's place unbuilt rather than drawing
  /// an empty thread.
  final FactoryStore? factory;

  /// Each host's daemon update as the Studio last read it (fast restart, R8):
  /// the Floor's restart row says what the host's drain is moving to, how it
  /// ends and what it waits on. Null leaves the Floor drawing today's rows.
  final HostDrain Function(String host)? drainFor;

  /// Reads [host]'s daemon update, so the restart row is what the host says
  /// now rather than what it said last. Null reads nothing.
  final Future<void> Function(String host)? observeDrain;

  /// Asks [host]'s drain to pause the running Factory worker turns it waits
  /// for (fast restart, R5). Null leaves the restart row without the offer.
  final Future<void> Function(String host)? pauseRunningWork;

  /// What tells the Studio each host's daemon update was read again (fast
  /// restart, R8): the model that holds them announces every answer, and the
  /// Floor draws the row from what it last answered. Null leaves the Floor
  /// showing the snapshot it was built with until something else rebuilds it.
  final Listenable? drainUpdates;

  /// Builds one host's queue: the lanes, the ranked waiting list and the edges
  /// the Floor's Queue view draws and its ranking and approval actions write
  /// (queue spec §8). It is built per host and kept for the screen's lifetime,
  /// as the other host-scoped models are. Null leaves the queue view a promise
  /// rather than a read this build could not make.
  final QueueModel Function(String host)? queueFor;

  /// Reads the fleet: discovery when the app starts, and again when a person
  /// asks.
  final Future<void> Function()? read;

  /// Reconnects what the platform dropped while the app was in the background,
  /// when the app comes back to the foreground (native apps 3, task 2): the
  /// composition root has the hosts, so restarting their event streams is its
  /// to do. The fleet's own read follows here, once. Null leaves the return
  /// from the background a plain re-read.
  final Future<void> Function()? onResumed;

  /// Reads the audit tail of every host in [hosts], each event with its source
  /// and read time, for the Overview's activity feed (remote-studio F06). A
  /// host that cannot answer is recorded rather than dropped, so the feed says
  /// what it is missing. Null leaves the feed empty rather than promising one.
  final Future<FleetAudit> Function(Set<String> hosts)? readAudit;

  /// Reads the who-did-what audit log of every host in [hosts], one bounded
  /// page per host, each record with the daemon the fleet proved for it: the
  /// supervisor's Activity view draws it beside its own rows (supervisor
  /// design D2). A host that cannot answer is kept as a source that could
  /// not be read, so the view marks its history incomplete. Null leaves the
  /// Activity view with the assignment, item and pull rows alone.
  final Future<List<MarshalAuditSource>> Function(Set<String> hosts)?
  readAuditRecords;

  /// Reads the usage report the Overview's spend rail draws over [hosts],
  /// grouped by [by]: the day series for its spark and the role series for its
  /// split, each summing every source once and naming the ones that failed.
  /// Null leaves the rail with today's spend alone.
  final Future<FleetUsage> Function(Set<String> hosts, {String by})? readUsage;

  /// Builds the store a thread place reads its session into. Null draws a
  /// thread place as planned: a test or an embedded host that supplies none
  /// gets the promise, never a socket.
  final StackStore Function(model.ThreadRef thread)? threadStore;

  /// Builds the store a worker's child transcript is read into, by the child's
  /// own id. It reads the child's stack and opens no session: opening a child
  /// is a read, and never resumes the worker behind it.
  final StackStore Function(model.ThreadRef thread, int subagentId)?
  subagentStore;

  /// Builds the model a subagent's own screen reads (agent control, decision
  /// 1). Null leaves a child place drawn as its parent's thread.
  final ChildThreadBuilder? childThreadFor;

  /// Deletes one conversation on its host (agent control, decision 5). Null
  /// leaves every thread without the action rather than offering one that
  /// goes nowhere.
  final Future<void> Function(String host, String sessionID)? deleteSessionFor;

  /// Builds the read of a factory worker's stored transcript, for a worker
  /// with no running agent. The bridge answers it without starting anything,
  /// so a parked worker's transcript opens where its session read is refused.
  /// Null leaves such a worker with the unavailable state.
  final ParkedTranscriptStore Function(String host, String agentId)?
  parkedTranscriptFor;

  /// Builds a thread place's composer. Null leaves the thread without one.
  final ComposerModel Function(model.ThreadRef thread, ThreadViewState view)?
  composerFor;

  /// Builds the new-work composer's model for one host and project root. Null
  /// leaves `⌘N`, every "New" and every project selection without a
  /// conversation.
  ///
  /// It is keyed by the project, not by a thread: the Overview and a project
  /// page start work too, and neither has a thread to start it from. Those
  /// entry points are the design's (design.md, "Starting work", and the mock's
  /// `Btn('New', primary: true, icon: plus)` in both page headers).
  final NewWorkModel Function(String host, String project)? newWorkFor;

  /// Builds Marshal's model for one host (agent-first Studio, task 5): its
  /// tasks, the drafts New opened, and the read-only attention result. Null
  /// leaves the destination planned, so a build with no bridge never draws a
  /// read that could only fail.
  ///
  /// It is keyed by the host because a task is host-local: the same task id on
  /// another daemon names a different task.
  final MarshalModel Function(String host)? marshalFor;

  /// Whether the session reading the Floor may read one project's factory work,
  /// which is what offers *Ask Marshal* on an item (factory-manager design D10).
  ///
  /// It is the project's Marshal access `read`, which `GET /api/marshal/access`
  /// answers. Null — an app that wires no access read — leaves the action out:
  /// a conversation that could not read the work could not answer, and a
  /// control that opens one would be a promise it cannot keep.
  final Future<bool> Function(String host, String projectRoot)? canAskMarshal;

  /// Whether this session may approve work in one project's factory, read
  /// again for every proposal review and every recheck of a reviewed set
  /// (supervisor design D4, plan 06-proposals task 1 step 9 and task 2 step
  /// 3): the project's Marshal access `approveAndQueue`, which GET
  /// /api/marshal/access answers. Null leaves the bridge the authority.
  final Future<bool> Function(String host, String projectRoot)?
  canApproveMarshal;

  /// Where this window remembers the project it selected last and the thread
  /// it read there (agent-first Studio, task 2). Null keeps a memory this
  /// window holds alone, which is what a test and a build with no preference
  /// store want.
  final ProjectMemory? memory;

  /// Builds the Add a project sheet's model, starting on one host
  /// (new-project.md). Null leaves the sidebar's plus out: a Studio that wires
  /// no bridge cannot make a project.
  final NewProjectModel Function(String host)? newProjectFor;

  /// Builds a thread's Share model, from the host's client (F7 decision 7).
  /// Null leaves the header's Share disabled: a control that cannot work is
  /// shown as unavailable, never as working.
  final ShareModel Function(String host, String agentId)? shareFor;

  /// Builds a thread's inspector, from the host's client (F9 decision 4).
  /// Null leaves a thread without the panel, which is what every thread had
  /// before F9.
  final InspectorBuilder? inspectorFor;

  /// Builds the handoff review for a plan (F6 decision 8). Null leaves the one
  /// action that hands a plan off out, rather than offering a sheet that
  /// cannot create an item.
  ///
  /// It is asynchronous because what the review inherits is the project's own
  /// settings, read when the person hands the plan off (F6 decision 12).
  final HandoffBuilder? handoffFor;

  /// Builds one project's working drafts (F6 decision 10): the store a review
  /// started from the composer autosaves into, and the list its Drafts menu
  /// reopens. Null leaves the review unsaved and the menu out, which is what a
  /// host that keeps no drafts looks like.
  final DraftsBuilder? draftsFor;

  /// Builds the plan a planning thread hands off (external agents plan 5,
  /// task 7): the text it begins as, the files it may carry and the route that
  /// freezes them. Null leaves the header's control faint with "This host has
  /// no factory", so a host that wired no capture offers no handoff that could
  /// only fail.
  final PlanHandoffBuilder? planHandoffFor;

  /// Builds the handoff one project thread is the source of (agent-first Studio,
  /// tasks 7-8), for the band its transcript draws above the conversation. Null
  /// leaves the band off: a host this build wired no route for draws no handoff
  /// rather than one that could only fail.
  final SourceHandoffModel? Function(String host, model.ThreadRef thread)?
  sourceHandoffFor;

  /// Builds a plan run's model for one agent (F6 decision 11). Null leaves a
  /// plan run's place unbuilt rather than drawing an empty run.
  final RunModel Function(String host, String agentID)? runFor;

  /// Answers the question a run stopped on (F6 decision 11). Null leaves a
  /// run's question as a fact: no action is offered that could not be taken.
  final Future<void> Function(String host, String agentID, String answer)?
  answerRunFor;

  /// Reads a session's roster, so a plan run's lanes name the roles they drew
  /// and the models behind them (GET /api/sessions/{id}/roster). Null leaves
  /// the lanes without a roles strip rather than drawing bindings nobody read.
  final Future<Roster> Function(String host, String agentID)? rosterFor;

  /// Reads whether one host holds the planner or plan run a typed link names
  /// (plan 3.1). It is what lets a fresh window open work its fleet lists do
  /// not carry: a planner is not an agent and a run outlives its agent's row,
  /// so the only way to find either is to ask the hosts for the id.
  ///
  /// Null leaves a typed destination planned rather than guessed at: a link
  /// this build cannot read is never drawn as a screen that would be empty.
  final Future<OwnerRead> Function(String host, Place place)? ownerFor;

  /// Builds a project's page model for one host and root (F6 decision 12).
  /// Null leaves the project place planned, so a host that wires no settings
  /// never draws an editor that cannot save.
  final ProjectModel Function(String host, String root)? projectFor;

  /// Builds what Marshal's own session may do in one project's factory, for
  /// the Defaults tab's section of that name. Null leaves the section out, so
  /// a host that wires no access never draws controls whose read could only
  /// fail.
  final MarshalAccessModel Function(String host, String root)? marshalAccessFor;

  /// Builds a project's backlog for one host and root (queue spec §8). Null
  /// leaves the Backlog tab saying the bridge holds none, so a host that wires
  /// no backlog never draws a list whose read could only fail.
  final BacklogModel Function(String host, String root)? backlogFor;

  /// Builds the Automations place for one host at one of its sections (F7
  /// decision 4, D1). Null leaves the place planned, so a host that wires no
  /// bridge never draws a section whose read could only fail; the builder
  /// itself answers null while no host has answered yet.
  final HostPlaceBuilder? automationsFor;

  /// Builds the Library place for one host at one of its sections (F7
  /// decision 5).
  final HostPlaceBuilder? libraryFor;

  /// Builds the Settings place for one host at one of its sections (F7
  /// decision 7).
  final HostPlaceBuilder? settingsFor;

  /// Where this screen opens a place, offered to content the composition root
  /// builds itself: Settings' sections are built by `main.dart`, not by the
  /// shell, so a blocker there can only reach this screen's `_go` through the
  /// shell that invokes the builder (durable restart, plan 6 task 2). Null
  /// leaves every such link drawn as a fact rather than as one that goes
  /// nowhere.
  final void Function(void Function(Place place) go)? onNavigation;

  /// Opens Settings' Audit section filtered to one work item: an item's page
  /// asks what changed about it (who-did-what D5, plan 3 task 3). It sets the
  /// filter before it navigates, so the section opens on the item's records
  /// rather than on the whole log. Null leaves the item page's action off a
  /// build whose root wires no audit section.
  final void Function(String host, String itemID)? onOpenAuditFor;

  /// Every host's tripped watches, blocked requests and held drafts (spec D4).
  /// Null leaves the Overview's Automations card with nothing to list, so a
  /// test or an embedded host that supplies none still builds.
  final SignalsStore? signals;

  /// The plan-usage readings, when this build reads them (usage UI design
  /// §2.6): the Floor's top bar indicator and the popover it opens. Null
  /// draws no indicator and reads nothing.
  final ProviderUsageModel? plans;

  /// The density a thread opens at, as Settings' General section set it: what
  /// General picks is what a transcript starts as. A thread's own switch still
  /// overrides it for that thread, which is the only place it can be changed.
  final Density density;

  /// The place a deep link names.
  final Place initialPlace;

  /// What the person last saw of each Floor item (spec B.2). Null draws no
  /// `Moved` marks.
  final FloorSeenModel? seen;

  /// Reads this device's own preferences, or null where the build keeps none
  /// (a test, and a desktop without its config dir). The Floor keeps its
  /// grouping and its folded groups here (floor-attention D4, D10).
  final String? Function(String key)? readPreference;

  /// Keeps one of this device's preferences.
  final void Function(String key, String value)? writePreference;

  /// The place the page's own address names, when the app was started by
  /// opening a link (F8 decision 2). Null leaves [initialPlace] in charge: a
  /// test, and a window the tray opened, name their place.
  final StartPlace? startPage;

  @override
  State<Studio> createState() => _StudioState();
}

class _StudioState extends State<Studio> with WidgetsBindingObserver {
  late Place _place = widget.initialPlace;

  /// What this window remembers between visits: the project selected last and
  /// the thread read there last (agent-first Studio, task 2). A screen handed
  /// no store keeps its memory for this visit alone, which is what a test
  /// wants.
  late final ProjectMemory _memory = widget.memory ?? ProjectMemory();

  /// The place the page's own address names, once this screen has written it
  /// (F8 decision 2). Null until then: a screen the page handed no place never
  /// writes one, so a test and the tray's window leave the address alone.
  Place? _written;

  /// What to say above the place when the link that opened this screen named
  /// nothing this build knows (F8 decision 2), or a TUI command was copied.
  String? _notice;
  String? _tuiNotice;
  Timer? _tuiNoticeTimer;

  /// The Floor's open item, with the host it lives on: a reading id can exist on
  /// two hosts, so the selection names the pair (floor-attention D5, D6).
  ({String host, String id})? _floorSelection;
  String? _floorProjectFilter;
  String? _floorHostFilter;

  /// How the Floor's attention list groups its rows (floor-attention D4) and
  /// which groups a person has folded (D10). Both are this device's, read from
  /// and kept in the preference store, so a reload opens on the same list.
  late FloorGrouping _floorGrouping = floorGroupingOf(
    widget.readPreference?.call(floorGroupingPreference),
  );

  /// The folding choices this device kept, by group key. Empty when it kept
  /// none, which leaves every group to the default its width and grouping give
  /// it — only the screen knows the width, so it resolves them.
  late Map<String, bool> _floorFoldOverrides = _readFloorFolded();

  Map<String, bool> _readFloorFolded() =>
      floorFoldedOf(widget.readPreference?.call(floorFoldedPreference));

  /// Whether a work item is pinned to the side (floor-attention D6), as this
  /// device last chose. It is not offered below `Layout.medium`, where the
  /// Floor has no side to pin to, so a pinned preference opens as a modal
  /// there and becomes a panel again when the window widens.
  late bool _floorPinned =
      widget.readPreference?.call(floorPinnedPreference) == 'true';

  /// The text *Ask Marshal* put in a draft's composer, by draft or task id
  /// (factory-manager design D10). It is kept here rather than in the place
  /// because the address carries an id, not prose; the Marshal region applies
  /// it to its own model and sends nothing.
  final _marshalAbout = <String, String>{};

  /// The typed reference *Ask Marshal* or *Discuss with Marshal* attaches
  /// with that draft or task (supervisor design D3). It is context, never
  /// consent: the region attaches it to the model at attach and send, and
  /// nothing here is sent by opening a conversation.
  final _marshalReferences = <String, MarshalReference>{};

  /// The host the sidebar's switcher has in scope, as the supervisor's
  /// selected hosts read it when the scope is derived.
  String? _sidebarHost;

  /// The supervisor factory for the scope, kept while its stores and selected
  /// host are the same so a rebuild does not recreate the supervisor.
  MarshalSupervisor Function(MarshalModel model)? _supervisorFactory;
  Object? _supervisorFactoryKey;

  /// The supervisor panel's tab and Activity row focus for each conversation,
  /// kept by this screen so returning after a place change reopens the tab and
  /// returns focus to the initiating row (supervisor design D1).
  final _marshalPanelMemories = <String, SupervisorPanelMemory>{};

  SupervisorPanelMemory _marshalPanelMemory(Place place, String host) {
    final key = '$host\u0000${place.id ?? ''}\u0000${place.draft ?? ''}';
    return _marshalPanelMemories.putIfAbsent(key, SupervisorPanelMemory.new);
  }

  /// How many drafts *Ask Marshal* has opened, so each has its own id: a reused
  /// draft id would replay whatever task it first created.
  int _askMarshalDrafts = 0;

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
    widget.readPreference?.call(floorRangePreference),
  );

  /// The view the Floor is showing, as the screen last reported it. Only the
  /// Timeline reads every shown item's timeline (D8), so the reads follow this
  /// rather than running on every poll for every row.
  FloorView _floorView = FloorView.list;
  FloorQueueView _floorQueueView = FloorQueueView.waiting;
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

  /// Each host's accessible who-did-what audit records the last read
  /// answered: the supervisor's Activity view. Empty when no read has
  /// succeeded.
  List<MarshalAuditSource> _auditRecords = const [];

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

  /// The node the bar's search field draws its keyboard from. The screen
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
    (host) => widget.queueFor!(host),
    dispose: (queue) => queue.dispose(),
  );

  /// The hosts whose queue has been read once. The read is kicked after the
  /// frame, so a queue that answers from inside a build cannot notify its
  /// listener mid-build, and a rebuild never starts a second one.
  final _queueReads = <String>{};

  /// The host whose queue the Floor reads: the host it is filtered to, else the
  /// first host the fleet lists, which is the order the switcher shows.
  String? _floorQueueHost(FleetStore store) {
    final filter = _floorHostFilter;
    if (filter != null) return filter;
    final hosts = store.hosts;
    return hosts.isEmpty ? null : hosts.first.name;
  }

  /// The hosts whose factory health this Floor shows (legibility spec D8): the
  /// ones holding an item it draws, in the store's host order, or the queue's
  /// host when none does.
  ///
  /// It follows the items on screen and not the whole fleet, so a host filter
  /// narrows the health block with the lanes it sits above. A host that holds an
  /// item but is no longer listed still counts: the item is on screen, so its
  /// daemon's troubles are too.
  ///
  /// It takes the hosts and not the items because `ui/` never names a
  /// `client/` type: the caller's item list is the contract's, and this only
  /// needs the names out of it.
  List<String> _floorHealthHosts(
    FleetStore store,
    Iterable<String> holding,
    String? queueHost,
  ) {
    final held = holding.toSet();
    final hosts = <String>[
      for (final host in store.hosts)
        if (held.contains(host.name)) host.name,
    ];
    for (final name in held) {
      if (!hosts.contains(name)) hosts.add(name);
    }
    if (hosts.isEmpty && queueHost != null) hosts.add(queueHost);
    return hosts;
  }

  /// [host]'s queue, or null when this build wires none. The first read is
  /// kicked once per host.
  QueueModel? _queueFor(String host) {
    if (widget.queueFor == null) return null;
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
    final observe = widget.observeDrain;
    final drain = widget.drainFor?.call(host);
    if (observe == null) return drain;
    final now = widget.store.now;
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

  /// What the Floor's queue view says about its read, in the design system's
  /// states: loading before the first answer, empty when the host holds
  /// nothing, stale when a later read failed and the last rows are still
  /// drawn, and the failure itself — unavailable, signed out or an error —
  /// when nothing was ever read.
  StateKind? _queueStateOf(QueueModel? queue, FleetStore store, String? host) {
    if (queue == null) return null;
    if (queue.failure == null) {
      if (!queue.loaded) return StateKind.loading;
      return queue.rows.isEmpty ? StateKind.empty : null;
    }
    if (queue.loaded) return StateKind.stale;
    final reach = host == null
        ? null
        : store.hosts
              .where((held) => held.name == host)
              .map((held) => held.reach.name)
              .firstOrNull;
    return queueFailureState(reach: reach, unavailable: queue.unavailable);
  }

  /// What the queue's state says, in words: the bridge's own when a read
  /// failed, and that nothing is queued when the queue is empty.
  String? _queueDetailOf(QueueModel? queue) {
    if (queue == null) return null;
    final failure = queue.failure;
    if (failure != null) return failure;
    if (queue.loaded && queue.rows.isEmpty) return 'Nothing is queued';
    return null;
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
    final read = widget.canApproveMarshal;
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

  Future<void> _openApproveTogether(
    String host,
    String? submissionID, {
    MarshalReviewedSet? reviewed,
    Future<List<String>> Function()? recheck,
  }) async {
    final factory = widget.factory;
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
    final status = widget.factory?.statusOf(host, id);
    final donor = (status?.inheritedFrom ?? '').trim();
    String? donorTitle;
    if (donor.isNotEmpty) {
      final other = widget.factory?.byId(host, donor);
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
    final factory = widget.factory;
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
    // A page with an address keeps one history entry per place the person
    // opens, so Back walks them rather than leaving the Studio, and the
    // address's own arrivals are this screen's to open (F8 decision 2).
    //
    // Only a page that was handed the address it opened at does either: a
    // test, and a window the tray opened, have none to keep, and must not
    // touch the platform's navigation at all.
    if (widget.startPage != null) {
      unawaited(SystemNavigator.selectMultiEntryHistory());
    }
    // The app is watched on every platform: a phone is put down and picked up
    // again, and a desktop window is minimised, and what the background
    // dropped has to be dialled again (native apps 3, task 2). It is
    // registered outside the `startPage` guard above because the lifecycle is
    // the app's, not a page's.
    WidgetsBinding.instance.addObserver(this);
    // A host the fleet stops listing keeps no queue here: the store notifies
    // precisely when the registry adds or drops a host, so this is where the
    // cache is pruned rather than only on a screen-wide re-read.
    widget.store.addListener(_pruneQueues);
    _followPage();
    _reread();
  }

  /// Opens the place the page's own address names, and writes that place back
  /// as this build's path for it (F8 decision 2), so a reload and Back land on
  /// it.
  ///
  /// The entry the page opened on is always replaced: a hash written for the
  /// Svelte Studio, and a bare `/` that names the overview only by being the
  /// root, are both addresses this screen would not be given on the way back —
  /// `/` is the root route, which the surrounding app answers itself — so the
  /// address must name the place the way this build writes it.
  ///
  /// A screen that was handed a place — a test, the tray — is left alone: only
  /// a page that named no place is followed.
  void _followPage() {
    final page = widget.startPage;
    if (page == null) return;
    _place = page.place;
    // The address names this place once it is written below, so the first
    // navigation after it is a push rather than a second write of the same.
    _written = page.place;
    _notice = page.notice;
    SystemNavigator.routeInformationUpdated(
      uri: Uri.parse(formatPlace(page.place)),
      replace: true,
    );
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    widget.store.removeListener(_pruneQueues);
    _tuiNoticeTimer?.cancel();
    _drainReread?.cancel();
    _unsaved.dispose();
    _searchFocus.dispose();
    _queues.dispose();
    // The views outlive no place: each is released once nothing draws it.
    for (final view in _threadViews.values) {
      view.dispose();
    }
    _threadViews.clear();
    for (final memory in _marshalPanelMemories.values) {
      memory.dispose();
    }
    _marshalPanelMemories.clear();
    super.dispose();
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
      }
      return;
    }
    // `inactive` alone — a regained focus — leaves the flag clear, so nothing
    // is dialled when a window is clicked or a tab returned to.
    if (!_backgrounded) return;
    _backgrounded = false;
    unawaited(_resumed());
  }

  /// Reconnects what the background dropped, and reads the fleet once.
  Future<void> _resumed() async {
    try {
      await widget.onResumed?.call();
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
      await widget.read?.call();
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
      final live = {for (final host in widget.store.hosts) host.name};
      for (final name in _drainKickedAt.keys.toList(growable: false)) {
        if (!live.contains(name)) _drainKickedAt.remove(name);
      }
    }
    if (_queueReads.isEmpty) return;
    final live = {for (final host in widget.store.hosts) host.name};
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
    final hosts = widget.store.hosts;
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
        _auditRecords = const [];
        _spendByProject = null;
        _spendByDay = null;
        _spendByRole = null;
      });
    }

    final readAudit = widget.readAudit;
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
    final readAuditRecords = widget.readAuditRecords;
    if (readAuditRecords != null) {
      unawaited(
        _readReport<List<MarshalAuditSource>>(
          generation,
          () => readAuditRecords(selected),
          const [],
          (records) => _auditRecords = records,
        ),
      );
    }
    final readUsage = widget.readUsage;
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
    return AnimatedBuilder(
      animation: Listenable.merge([
        widget.store,
        widget.inbox,
        if (widget.factory != null) widget.factory!,
        if (widget.pulls != null) widget.pulls!,
        // Each host's daemon update is read and answered on the model, so the
        // Floor's restart row is drawn from what the host said last rather
        // than from what it said when the screen was built (fast restart, R8).
        if (widget.drainUpdates != null) widget.drainUpdates!,
        if (_place.kind == PlaceKind.overview && widget.signals != null)
          widget.signals!,
      ]),
      builder: (context, _) {
        final store = widget.store;
        final place = _place;
        final nav = buildNavModel(
          place,
          store,
          pullsReady: widget.pulls?.readyCount ?? 0,
          factory: widget.factory,
        );
        final activeNotice = _tuiNotice ?? _notice;
        final shell = Shell(
          nav: nav,
          hosts: store.hosts,
          place: place,
          state: place.kind == PlaceKind.floor ? null : _state(store),
          content: (navigation) => _content(place, nav, navigation),
          onSelect: _go,
          onRetry: _reread,
          now: store.now,
          unsaved: _unsaved,
          notice: activeNotice,
          onDismissNotice: activeNotice == null ? null : _dismissNotice,
          onAttachTui: _copyTuiCommand,
          automationsFor: widget.automationsFor,
          libraryFor: widget.libraryFor,
          settingsFor: widget.settingsFor,
          // The way out this screen offers the sections it hands the shell to
          // build (durable restart, plan 6 task 2).
          onNavigation: widget.onNavigation,
          signals: widget.signals,
          subagentStore: widget.subagentStore,
          childThreadFor: widget.childThreadFor,
          onAddProject: widget.newProjectFor == null
              ? null
              : () => unawaited(_openNewProject(context)),
          // The place-level New (F9 B3): the narrow app bar and the sidebar
          // start work the way the page headers do, through the same
          // resolution `⌘N` uses — but unguarded, because a tap does not take
          // the keyboard from a composer and a button that asked the key path
          // would do nothing while one held it.
          onNew: widget.newWorkFor == null ? null : _newWork,
          // A project row is a project *selection*, so it opens the project's
          // conversation (agent-first Studio, task 2); a board link — the
          // Overview's row, `/project/<id>` — keeps opening the board.
          onOpenProject: widget.newWorkFor == null ? null : _openProject,
          // The bar's search finds both places and work from every page: the
          // composition root hands it the store's items and workers, and a
          // work-item result opens the Floor's own inspector.
          workItems: _searchOrders(),
          workers: _searchWorkers(),
          onOpenWorkItem: _showFloorItem,
          onLeaveSettings: _leaveSettings,
          searchFocus: _searchFocus,
          // A narrowed scope re-reads the fleet's figures for the hosts it now
          // names, so a total never adds up a host it stopped showing
          // (remote-studio F06).
          onHostScope: (host) {
            if (host == _scope) return;
            _scope = host;
            widget.plans?.setHostScope(host ?? '');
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
                GoFloorIntent: CallbackAction<GoFloorIntent>(
                  onInvoke: (_) {
                    if (_editingText()) return null;
                    _go(const Place.floor());
                    return null;
                  },
                ),
                GoOverviewIntent: CallbackAction<GoOverviewIntent>(
                  onInvoke: (_) {
                    if (_editingText()) return null;
                    _go(const Place.overview());
                    return null;
                  },
                ),
                GoInboxIntent: CallbackAction<GoInboxIntent>(
                  onInvoke: (_) {
                    if (_editingText()) return null;
                    _go(const Place(PlaceKind.inbox));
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
                // beside the bar's search field they move the keyboard to,
                // so this map carries the place keys alone.
              },
              child: shell,
            ),
          ),
        );
      },
    );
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

  /// Opens [next] as the screen's place, whether a row, a control or a key
  /// asked for it: one path, so every entry point clears the notice and sets
  /// the place the same way (f9-parity decision 6).
  void _go(Place next) {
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
    });
    _writeAddress(next);
  }

  /// The work orders the bar's search finds: every host's items, built from
  /// what the store holds rather than from the Floor's place, so the search
  /// works on every page.
  List<FloorOrderSummary> _searchOrders() => buildFloorModel(
    items: [
      if (widget.factory != null)
        for (final host in widget.store.hosts)
          for (final item in widget.factory!.items(host: host.name))
            (host: host.name, item: item),
    ],
    independentAgents: const [],
    hosts: const [],
    needsYouCount: 0,
    readyPullCount: 0,
    now: widget.store.now,
  ).allOrders;

  /// The worker agents the bar's search finds: the store's agents whose host's
  /// factory says they work an item, from the rack the Floor's model builds,
  /// independent of the Floor's place.
  List<RackSlot> _searchWorkers() {
    final workerIds = widget.factory?.workerAgentIds ?? const <String>{};
    return buildFloorModel(
      items: [
        if (widget.factory != null)
          for (final host in widget.store.hosts)
            for (final item in widget.factory!.items(host: host.name))
              (host: host.name, item: item),
      ],
      independentAgents: const [],
      workerAgents: [
        for (final host in widget.store.hosts)
          for (final agent in widget.store.agents(host: host.name))
            if (workerIds.contains(agent.id)) model.threadFor(host.name, agent),
      ],
      hosts: const [],
      needsYouCount: 0,
      readyPullCount: 0,
      now: widget.store.now,
    ).rack;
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
    final query = {..._place.query};
    if (id == null || id.isEmpty) {
      query.remove(linkItemKey);
    } else {
      final link = Place.floorWithItem(host ?? floorLocalHost, id);
      query[linkItemKey] = link.query[linkItemKey]!;
    }
    final next = _place.withQuery(Map<String, String>.unmodifiable(query));
    setState(() => _place = next);
    _writeAddress(next, replace: true);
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

  /// The canonical project id of [root] on [host], from the fleet's own
  /// project status, or empty when no project names one: a filesystem path
  /// is never a canonical project id, and a reference without one is refused
  /// rather than made up.
  String _canonicalProjectId(String host, String root) {
    for (final project in widget.store.projects(host: host)) {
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
    for (final project in widget.store.projects(host: host)) {
      if ((project.repoID ?? '').trim() != repo) continue;
      final id = SessionAccessModel.factoryId(project);
      if (id != null && id.trim().isNotEmpty) return id.trim();
    }
    return '';
  }

  /// Opens Marshal about one reference: a conversation already open on that
  /// host is used as it is (its scope is checked by the region, which opens
  /// a new draft when the reference is outside it), and otherwise a new draft
  /// starts on the item's host.
  ///
  /// The text and the reference are kept here and handed to the region,
  /// which applies them to the composer the place names and sends nothing.
  void _openMarshalAbout({
    required String host,
    required String text,
    required MarshalReference reference,
  }) {
    final open = _place.kind == PlaceKind.marshal && _place.host == host
        ? _place.id
        : null;
    if (open != null) {
      _marshalAbout[open] = text;
      _marshalReferences[open] = reference;
      _go(Place.marshal(host: host, id: open));
      return;
    }
    final draft = 'marshal-about-${++_askMarshalDrafts}';
    _marshalAbout[draft] = text;
    _marshalReferences[draft] = reference;
    // The item's host travels with the draft: on a fleet-wide Floor the
    // selected scope (or the first live host) is not necessarily the host
    // that holds the item, and a conversation opened on the wrong daemon
    // could not answer for it (factory-manager D10).
    _go(Place.marshalDraft(draft, host: host));
  }

  /// Opens Marshal about one pull request: *Discuss with Marshal* offers it
  /// only for a source the session may read, and it sends nothing by itself.
  Future<void> _discussPull(PullView pull) async {
    if (widget.marshalFor == null) return;
    final host = pull.thread?.host ?? _soleHostOf(pull.projectRoot);
    if (host == null) return;
    final canAsk = widget.canAskMarshal;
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

  /// Reads every shown item's timeline for the Floor's Timeline view (D8),
  /// grouped by host so each host's store reads its own.
  ///
  /// It runs only while that view is the one on screen: the list and the queue
  /// never ask for every item's timeline, and a store poll then refreshes only
  /// what is still shown.
  Future<void> _readFloorTimelines(FloorModel model, DateTime now) async {
    final factory = widget.factory;
    if (factory == null || _floorView != FloorView.timeline) return;
    final since = floorRangeSince(_floorRange, now);
    // Every row the axis can draw, whatever the model's own set reaches back
    // to: a merge older than the range is off the axis and is not read — plus
    // every owned item, which the health line's twelve-hour sum is gated on
    // (D9) and which includes a merge earlier today that no 12 h axis draws.
    final byHost = <String, List<String>>{};
    for (final order in floorTimelineReads(
      model.timelineOrders,
      model.allOrders,
      _floorRange,
      now,
    )) {
      byHost.putIfAbsent(order.host, () => []).add(order.item.id);
    }
    // Clear first: a host the new range leaves with no rows must stop polling
    // the selection the old range installed, rather than refresh it for the
    // rest of the session.
    factory.hideAllTimelines();
    for (final entry in byHost.entries) {
      await factory.readTimelines(entry.key, entry.value, since);
    }
  }

  /// Stops the Timeline view's reads when the person leaves it. Each host's
  /// cached timelines stay, so returning to the view draws at once.
  ///
  /// Every selection is dropped, not just the shown hosts' ones: a host can
  /// hold a selection the current range no longer draws, and leaving the view
  /// is the moment nothing shows it any more.
  void _hideFloorTimelines() {
    widget.factory?.hideAllTimelines();
  }

  /// What the Timeline view says about its own read (D8, §7): loading before
  /// the first answer, empty when there is nothing to trace, stale when a
  /// refresh failed over an older answer, unavailable when the host serves no
  /// timeline route at all, and error when the first read failed.
  StateKind? _floorTimelineState(FloorModel model, DateTime now) {
    final factory = widget.factory;
    final orders = floorTimelineOrders(model.timelineOrders, _floorRange, now);
    if (factory == null || orders.isEmpty) return null;
    var read = 0;
    var failed = 0;
    var stale = 0;
    var unavailable = 0;
    for (final order in orders) {
      final id = order.item.id;
      final timeline = factory.timelineOf(order.host, id);
      if (timeline != null) {
        read++;
        // A bridge without the route answers no window at all.
        if (timeline.until.trim().isEmpty) unavailable++;
      }
      if (factory.timelineFailure(order.host, id) != null) {
        failed++;
        if (timeline != null) stale++;
      }
    }
    if (read == 0) {
      if (failed > 0) return StateKind.error;
      return _floorView == FloorView.timeline ? StateKind.loading : null;
    }
    if (unavailable == orders.length) return StateKind.unavailable;
    if (stale > 0) return StateKind.stale;
    return null;
  }

  /// The Timeline view's words: the first read that failed, in the bridge's
  /// own words, or null when nothing failed.
  String? _floorTimelineDetail(FloorModel model, DateTime now) {
    final factory = widget.factory;
    if (factory == null) return null;
    for (final order in floorTimelineOrders(
      model.timelineOrders,
      _floorRange,
      now,
    )) {
      final why = factory.timelineFailure(order.host, order.item.id);
      if (why != null) return 'The item timeline could not be read: $why';
    }
    return null;
  }

  /// What the Floor says about an item a link named that its host does not hold,
  /// or null when the link named one it does, or named none at all
  /// (floor-attention D10).
  ///
  /// [items] is every (host, id) the store holds, not the Floor's filtered view:
  /// a project or host filter hides an item from the list without removing it
  /// from the host, so asking the filtered model would report a live item as
  /// gone.
  String? _missingFloorItem(Iterable<(String, String)> items) {
    final wanted = _place.floorItem;
    if (wanted == null) return null;
    for (final (host, id) in items) {
      if (host == wanted.host && id == wanted.id) return null;
    }
    return 'That work item is no longer on this host';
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
  /// A place the address already names is not written again, and a screen the
  /// page handed no address writes nothing at all — a test and the tray's
  /// window have no page to name.
  void _writeAddress(Place place, {bool replace = false}) {
    if (widget.startPage == null) return;
    if (!replace && _written == place) return;
    _written = place;
    SystemNavigator.routeInformationUpdated(
      uri: Uri.parse(formatPlace(place)),
      replace: replace,
    );
  }

  /// Opens the place the address has arrived at: Back, Forward and a reload
  /// all come through here, so each lands on the place the address names
  /// (F8 decision 2).
  ///
  /// The address names it already, so nothing is written back. A place with an
  /// unsaved edit asks first, through the guard a click asks; a person who
  /// keeps editing stays put, and the address that moved on is put back to the
  /// place still on screen, replacing the entry that arrived.
  @override
  Future<bool> didPushRouteInformation(
    RouteInformation routeInformation,
  ) async {
    // The whole address is read, not just its path: a place carries its
    // inspector keys in the query and a link written for the old Studio in the
    // fragment, and both are how the entry names what it opens.
    final uri = routeInformation.uri;
    final place = startPlace(
      path: uri.hasQuery ? '${uri.path}?${uri.query}' : uri.path,
      hash: uri.fragment.isEmpty ? '' : '#${uri.fragment}',
    ).place;
    if (place != _place && !await _mayLeave()) {
      _writeAddress(_place, replace: true);
      return true;
    }
    if (!mounted) return true;
    _written = place;
    _go(place);
    return true;
  }

  /// Whether the place on screen may be left: yes when nothing is being
  /// edited, and otherwise whatever the person says to the one guard every
  /// place leaving this screen asks (F7 decision 3).
  Future<bool> _mayLeave() async {
    if (!_unsaved.hasUnsavedEdits) return true;
    return _unsaved.confirm(context);
  }

  /// The shell's state, from what the store holds.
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
    if (place.kind == PlaceKind.floor) {
      return _buildFloor(navigation);
    }
    if (place.kind == PlaceKind.marshal) {
      return _marshal(place, nav, navigation);
    }
    if (place.kind == PlaceKind.overview) {
      final overview = Overview(
        overview: buildOverview(
          widget.store,
          widget.inbox,
          audit: _audit,
          pulls: widget.pulls?.views ?? const [],
          usageByProject: _spendByProject,
          usageByDay: _spendByDay,
          usageByRole: _spendByRole,
        ),
        now: widget.store.now,
        hosts: widget.store.hosts,
        automations: widget.signals?.tripped ?? const [],
        manyHosts: widget.signals?.manyHosts ?? false,
        pulls: widget.pulls?.views ?? const [],
        state: _state(widget.store),
        onSelect: navigation.go,
        onAnswer: widget.inbox.answer,
        onRetry: _reread,
        // The Overview's "New" (design.md, "Starting work") opens the
        // conversation entry, which resolves the project: the last one
        // selected, a selector when several could be meant, or Connect
        // repository when none is (agent-first Studio, task 2).
        onNewWork: widget.newWorkFor == null ? null : _newWork,
      );
      return overview;
    }
    if (place.kind == PlaceKind.inbox) {
      return Inbox(
        asks: widget.inbox.asks,
        pulls: widget.pulls?.views ?? const [],
        now: widget.store.now,
        state: _state(widget.store),
        sources: sourceStates(widget.store, factory: widget.factory),
        onSelect: navigation.go,
        onAnswer: widget.inbox.answer,
        onRetry: _reread,
      );
    }
    if (place.kind == PlaceKind.pulls) {
      final pulls = widget.pulls;
      // A host with no pull model has no index to draw: the place says which
      // phase wires it rather than drawing an empty list (§7).
      if (pulls == null) return plannedPlace(place, nav);
      return PullsPlace(
        groups: pulls.groups,
        now: widget.store.now,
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
        canDiscuss: widget.marshalFor == null || widget.canAskMarshal == null
            ? null
            : (pull) async {
                final host = pull.thread?.host ?? _soleHostOf(pull.projectRoot);
                if (host == null) return false;
                return widget.canAskMarshal!(host, pull.projectRoot);
              },
        onDiscuss: widget.marshalFor == null
            ? null
            : (context, pull) => unawaited(_discussPull(pull)),
      );
    }
    if (place.kind == PlaceKind.project && place.conversation) {
      return _conversation(place, nav, navigation);
    }
    if (place.kind == PlaceKind.project) {
      final root = place.id;
      final build = widget.projectFor;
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
          return _HostChoice(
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
        marshalAccess: widget.marshalAccessFor,
        backlog: widget.backlogFor,
        factory: widget.factory,
        store: widget.store,
        guard: navigation.unsaved,
        now: widget.store.now,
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
        onNewWork: widget.newWorkFor == null
            ? null
            : () => navigation.go(Place.conversation(host: host, id: root)),
        // A backlog entry's Start creates a working draft, and opening that
        // draft's review is what Start ends in (queue spec §6.3): the same
        // review a draft reopened from the composer's Drafts menu opens.
        // A host that can review but keeps no drafts cannot reopen one: the
        // review would start a second draft beside the entry it was opened
        // from, which is the duplicate this path exists to remove. The entry
        // is not offered rather than offered and then refused.
        onOpenDraft: widget.handoffFor == null || widget.draftsFor == null
            ? null
            : (draft) =>
                  unawaited(_openDraftReview(navigation, host, root, draft)),
      );
    }
    if (place.kind == PlaceKind.run) {
      return _typedPlace(place, nav, navigation);
    }
    if (place.kind == PlaceKind.thread) {
      final build = widget.threadStore;
      final thread = _threadRef(place);
      final factory = widget.factory;
      if (thread != null && thread.kind == model.ThreadKind.planRun) {
        final digest = _runDigests[thread.id];
        final build = widget.runFor;
        if (build != null || digest != null) {
          final answerRun = widget.answerRunFor;
          return _RunPlace(
            key: ValueKey('run/${thread.host}/${thread.id}'),
            thread: thread,
            run: build?.call(thread.host, thread.id),
            digest: digest,
            answer: answerRun == null
                ? null
                : (words) => answerRun(thread.host, thread.id, words),
            roster: widget.rosterFor == null
                ? null
                : () => widget.rosterFor!(thread.host, thread.id),
            now: widget.store.now,
          );
        }
      }
      if (thread != null &&
          factory != null &&
          thread.kind == model.ThreadKind.workItem) {
        return _WorkItemPlace(
          key: ValueKey('work-item/${thread.host}/${thread.id}'),
          thread: thread,
          factory: factory,
          pulls: widget.pulls,
          threadStore: build,
          composerFor: widget.composerFor,
          now: widget.store.now,
          density: widget.density,
          onRetry: () => unawaited(factory.refresh(thread.host)),
          // A worker's request is answered here as it is in Needs you: the
          // inbox owns the ask, and the item's status is asked for again once
          // an answer lands, so the card leaves when the bridge says so.
          inbox: widget.inbox,
          onWorkerAsked: () => unawaited(factory.refresh(thread.host)),
          // A priority change moves the order in the host's queue too, so the
          // Floor's queue view is read again when one is present (factory queue
          // priority D8).
          onPriorityChanged: () {
            final queue = _queueFor(thread.host);
            if (queue != null) unawaited(queue.refresh());
          },
          // A need, and a merge that waits for one, open another item's
          // thread: the item's screen is where a person decides about it.
          onOpenItem: (id) =>
              navigation.go(Place(PlaceKind.thread, host: thread.host, id: id)),
          // The models a retry may route to are the host's, read once when
          // the item's screen opens (factory decision 7).
          readModels: () => retryModelChoices(widget.inbox.client(thread.host)),
          // What the order needs, and what it may not run alongside (queue
          // spec §5.1): the edges are set in their own sheet.
          onSetEdges: widget.queueFor == null
              ? null
              : () => unawaited(_editEdges(thread.host, thread.id)),
          // What changed about this item, read from the audit log rather than
          // guessed (who-did-what D5, plan 3 task 3). Null leaves the action
          // off a build whose root wires no audit section.
          onOpenAudit: widget.onOpenAuditFor == null
              ? null
              : () => widget.onOpenAuditFor!(thread.host, thread.id),
          backlog: widget.backlogFor,
          // The item is in no list once it is discarded, so the page gives way
          // to the Floor and says how many drafts went with it.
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
      if (build != null && thread != null) {
        return _ThreadPlace(
          // A child is its own screen inside the parent's place, so the key
          // names it: opening one builds its stores, and Back returns to the
          // parent's (agent control, decision 1).
          key: ValueKey('${thread.host}/${thread.id}/${place.subagent ?? 0}'),
          thread: thread,
          buildStore: build,
          subagent: place.subagent,
          // The view state is the shell's, by host, thread and child, so Back
          // to the parent's place restores the position, selection and draft
          // the person left there (supervision D3).
          view: _threadView(
            thread.host,
            thread.id,
            place.subagent ?? 0,
            widget.density,
          ),
          // The child the parent kept open beside it, restored when Back
          // returns to the parent's place (supervision D3).
          sideChild: place.subagent == null
              ? _sideChildren['${thread.host}/${thread.id}']
              : null,
          onSideChild: (subagent) =>
              _rememberSideChild(thread.host, thread.id, subagent),
          childStoreFor: widget.subagentStore,
          childThreadFor: widget.childThreadFor,
          // Deleting the conversation, and leaving for its project once it is
          // gone (agent control, decision 5).
          deleteSessionFor: widget.deleteSessionFor,
          onSessionDeleted: (deletedHost, deletedID) =>
              widget.store.forgetSession(deletedHost, deletedID),
          onNotice: (words) => setState(() => _notice = words),
          held: widget.store.holdOf(thread.host, thread.id).held,
          holdBy: widget.store.holdOf(thread.host, thread.id).by,
          // The screen decides whether that is Hold or Resume, and hands the
          // value back: a terminal's hold shows Hold, and pressing it takes the
          // person's own hold rather than releasing one nobody made (agent
          // control, decision 6).
          onHold: (on) => widget.store.setHold(thread.host, thread.id, on: on),
          composerFor: widget.composerFor,
          density: widget.density,
          // The thread's own ⌘N opens the Studio's one dialog, naming the
          // thread's host and project; the dialog may then move to another
          // host (spec D10, P8 plan 2 decision 6).
          shareFor: widget.shareFor,
          inspectorFor: widget.inspectorFor,
          // The handoff this thread is the source of (agent-first Studio,
          // tasks 7-8): what its work was handed to, and the result reported
          // back here. Null leaves the band off rather than drawing one that
          // could not be read.
          sourceHandoffFor: widget.sourceHandoffFor,
          // The plan a planning thread hands off (external agents plan 5,
          // task 7), and the review it ends in. Null leaves the header's
          // control faint with the reason, rather than offering a handoff
          // that could not be carried out.
          handoffFor: widget.handoffFor,
          planHandoffFor: widget.planHandoffFor,
          onOpen: navigation.go,
          // The thread's New buttons open the Studio's one dialog; its own ⌘N
          // does too, but behind the shell's guard against a composer that has
          // the keyboard (F9 decision 6). The dialog opens on this thread's
          // host and may move to another (spec D10, P8 plan 2 decision 6).
          onNewWork: widget.newWorkFor == null ? null : _newWork,
          onNewWorkFromKeys: widget.newWorkFor == null
              ? null
              : _newWorkFromKeys,
          asks: [
            for (final ask in widget.inbox.asks)
              if (ask.thread?.host == thread.host &&
                  ask.thread?.id == thread.id)
                ask,
          ],
          onAnswer: widget.inbox.answer,
          now: widget.store.now,
          pulls: widget.pulls,
        );
      }
      // A link that named a thread and no host — a legacy `/thread/<id>`, or
      // the Svelte Studio's `#planner/<id>` and `#runs/<id>` — can name work
      // no fleet list carries any more. It is opened as what exactly one host
      // says it is, and nothing is opened when several or none say anything: a
      // legacy link is resolved, never guessed at (plan 3.1).
      if (widget.ownerFor != null && place.id != null) {
        return _typedPlace(place, nav, navigation);
      }
      return plannedPlace(place, nav);
    }
    return plannedPlace(place, nav);
  }

  /// A typed destination (plan 3.1): a plan run that a link names by its id,
  /// and that no fleet list carries.
  ///
  /// A run outlives the agent row a fresh window never read, so the only way to
  /// open one is to read the id from the hosts that may hold it. The four
  /// answers are drawn as four different things — the work, that no host holds
  /// it, that a host refused the read, or that no host answered — because a
  /// person acts differently on each.
  Widget _typedPlace(Place place, NavModel nav, PlaceNavigation navigation) {
    final read = widget.ownerFor;
    final id = place.id;
    if (read == null || id == null) return plannedPlace(place, nav);
    final named = place.host;
    return _TypedPlace(
      key: ValueKey('${place.kind.name}/$id/${named ?? ''}'),
      place: place,
      hosts: named != null
          ? [named]
          : [for (final host in widget.store.hosts) host.name],
      read: read,
      now: widget.store.now,
      build: (host, found) =>
          _typedContent(place, host, found, nav, navigation),
    );
  }

  /// The screen a typed destination opens, once one host holds it.
  ///
  /// A run draws the digest the read carried, so it needs no second fetch of
  /// what was just read. Recent work is runs only: the planner that used to
  /// stand beside them was removed upstream.
  Widget _typedContent(
    Place place,
    String host,
    OwnerRead found,
    NavModel nav,
    PlaceNavigation navigation,
  ) {
    final id = place.id;
    if (id == null) return plannedPlace(place, nav);
    // A link that named no kind — a legacy `/thread/<id>` — is opened as what
    // the host said it is, which is the only thing that makes such a link
    // resolvable at all without guessing.
    final kind = found.kind ?? place.kind;
    if (kind != PlaceKind.run) return plannedPlace(place, nav);
    final digest = found.digest;
    final build = widget.runFor;
    if (digest == null && build == null) return plannedPlace(place, nav);
    final answerRun = widget.answerRunFor;
    return _RunPlace(
      key: ValueKey('run/$host/$id'),
      thread: model.ThreadRef(
        host: host,
        id: id,
        project: found.project,
        title: found.title.isEmpty ? 'Plan run' : found.title,
        kind: model.ThreadKind.planRun,
        status: found.live
            ? model.ThreadStatus.running
            : model.ThreadStatus.idle,
        headline: '',
        lastActive: widget.store.now,
      ),
      run: build?.call(host, id),
      digest: digest,
      answer: answerRun == null ? null : (words) => answerRun(host, id, words),
      roster: widget.rosterFor == null
          ? null
          : () => widget.rosterFor!(host, id),
      now: widget.store.now,
    );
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
    for (final host in widget.store.hosts) host.name,
  ];

  /// The thread [id] on [host], when that host lists it.
  model.ThreadRef? _threadOn(String host, String id) {
    final run = _runs[id];
    if (run != null && run.host == host) return run;
    final item = widget.factory?.byId(host, id);
    if (item != null) {
      return threadOfItem(
        host,
        item,
        held: widget.factory?.isHeld(host, id) ?? false,
        hold: widget.factory?.holdOf(host, id),
      );
    }
    // A session the bridge's index lists is a thread of its own (P7). The two
    // cannot collide: the index leaves out the sessions agents run in, so an
    // agent's id and a session's name the same thread only by impossible
    // accident.
    final session = widget.store.session(host, id);
    if (session != null) {
      return model.threadOfSession(host, session.root, session.row);
    }
    for (final agent in widget.store.agents(host: host)) {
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
    for (final host in widget.store.hosts)
      if (widget.store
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
    for (final host in widget.store.hosts) {
      for (final project in widget.store.projects(host: host.name)) {
        if (project.root == root) return host.name;
      }
    }
    final hosts = widget.store.hosts;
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
    for (final host in widget.store.hosts) {
      final projects = widget.store.projects(host: host.name);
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
    final hosts = widget.store.hosts;
    return hosts.isEmpty ? null : hosts.first.name;
  }

  /// Opens the sheet that makes a project (new-project.md), on the host the
  /// place belongs to; the sheet can move it to another. Once the host has
  /// registered the project, its snapshot is read and the project's
  /// conversation opens — the new project is where the next work goes.
  Future<void> _openNewProject(BuildContext context) async {
    final build = widget.newProjectFor;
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
    model.dispose();
    final project = made;
    if (project == null) return;
    await widget.store.refresh(project.host);
    if (!mounted) return;
    _memory.rememberProject(project.host, project.root);
    _go(Place.conversation(host: project.host, id: project.root));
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
    _newWork();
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

  /// Marshal's destination (agent-first Studio, task 5): the host-local
  /// conversation, its recent tasks and New, and the read-only attention
  /// result.
  ///
  /// The host is the link's own when it names one — a task lives on one daemon,
  /// so the same id elsewhere is a different task — and the sidebar's switcher
  /// scope otherwise. Neither is invented: a fleet that lists no host leaves
  /// the place planned rather than reading a daemon nobody named.
  Widget _marshal(Place place, NavModel nav, PlaceNavigation navigation) {
    final build = widget.marshalFor;
    if (build == null) return plannedPlace(place, nav);
    final host = place.host ?? placeHost(widget.store.hosts, navigation.host);
    if (host == null) return plannedPlace(place, nav);
    return _MarshalRegion(
      key: ValueKey('marshal/$host'),
      host: host,
      taskId: place.id,
      draft: place.draft,
      about: _marshalAbout[place.draft ?? place.id],
      reference: _marshalReferences[place.draft ?? place.id],
      build: build,
      canApprove: widget.canApproveMarshal,
      supervisorFor: _supervisorFor(navigation),
      panelMemory: _marshalPanelMemory(place, host),
      threadStore: widget.threadStore,
      composerFor: widget.composerFor,
      childStoreFor: widget.subagentStore,
      childThreadFor: widget.childThreadFor,
      navigation: navigation,
      now: widget.store.now,
      more: _marshalMoreReferences,
      inbox: widget.inbox,
      factory: widget.factory,
      pulls: widget.pulls,
      audit: _auditRecords,
      identityOf: _marshalIdentityOf,
      onDiscuss: (item) {
        final itemHost = item.host.trim().isEmpty ? host : item.host.trim();
        _openMarshalAbout(
          host: itemHost,
          text: MarshalModel.askAboutText(title: item.title),
          reference: MarshalReference(
            kind: MarshalReferenceKind.item,
            host: itemHost,
            projectId: item.projectId,
            resourceId: item.id,
            name: item.title,
          ),
        );
      },
      // The review's approval is the one action that leaves Marshal for the
      // Floor's sheet, confined to the exact set the review approved: it
      // never widens to the host's other drafts (plan 06-proposals task 2).
      onApproveProposal: (proposal, set) => unawaited(
        _openApproveTogether(
          proposal.host.trim().isEmpty ? host : proposal.host.trim(),
          proposal.submissionId,
          reviewed: set,
        ),
      ),
    );
  }

  /// The scoped supervisor for one host's conversation (supervisor design
  /// D1-D2), built from the stores that already read each host: the project
  /// store, the fleet's asks, the pull requests and each host's queue. Null
  /// when this build wires no project or pull store, so the panel falls back
  /// to what the conversation alone read rather than a snapshot that could
  /// only be empty.
  MarshalSupervisor Function(MarshalModel model)? _supervisorFor(
    PlaceNavigation navigation,
  ) {
    _sidebarHost = navigation.host;
    final factory = widget.factory;
    final pulls = widget.pulls;
    if (factory == null || pulls == null) return null;
    final key = (factory, pulls, widget.inbox, navigation.host);
    if (_supervisorFactoryKey == key && _supervisorFactory != null) {
      return _supervisorFactory;
    }
    _supervisorFactoryKey = key;
    return _supervisorFactory = (model) => MarshalSupervisor(
      model: model,
      factory: factory,
      fleet: widget.store,
      inbox: widget.inbox,
      pulls: pulls,
      queues: const [],
      queuesFor: _supervisorQueues,
      identityOf: _marshalIdentityOf,
      bindings: _marshalBindings,
      selectedHosts: () {
        final host = _sidebarHost;
        return host == null
            ? [for (final host in widget.store.hosts) host.name]
            : [host];
      },
      now: () => widget.store.now,
    );
  }

  /// Each host's queue as the supervisor reads its lanes: the Floor's own
  /// queue model, read through its own route. Empty when this build wires no
  /// queue.
  List<SupervisorQueue> _supervisorQueues() {
    if (widget.queueFor == null) return const [];
    final queues = <SupervisorQueue>[];
    for (final host in widget.store.hosts) {
      final queue = _queueFor(host.name);
      if (queue == null) continue;
      queues.add(SupervisorQueue(host: host.name, queue: queue));
    }
    return queues;
  }

  /// The operator's readable project bindings, each by its owner and the
  /// project's canonical id: what a scope resolves against, so a project the
  /// daemon did not mint an id for is left out rather than guessed.
  List<MarshalBinding> _marshalBindings() {
    final bindings = <MarshalBinding>[];
    for (final host in widget.store.hosts) {
      for (final project in widget.store.projects(host: host.name)) {
        final id = SessionAccessModel.factoryId(project);
        if (id == null || id.trim().isEmpty) continue;
        bindings.add(
          MarshalBinding(
            host: host.name,
            projectId: id.trim(),
            projectRoot: project.root,
            readable: project.available,
            reason: project.error,
          ),
        );
      }
    }
    return bindings;
  }

  /// Which daemon one host alias reaches, as the supervisor proves it: an
  /// alias is transport, and one that cannot be proven stays unproven rather
  /// than widening to every host.
  Future<MarshalDaemonIdentity> _marshalIdentityOf(String host) async {
    try {
      final info = await widget.inbox.client(host).daemon();
      final instance = (info.instanceID ?? '').trim();
      if (instance.isEmpty) {
        return MarshalDaemonIdentity.unproven('$host did not name its daemon');
      }
      return MarshalDaemonIdentity(instance);
    } catch (error) {
      return MarshalDaemonIdentity.unproven(describeFailure(error));
    }
  }

  /// The further references the picker offers from the authorized reads
  /// this screen already holds: the host's pending intake submissions,
  /// resolved through the project whose registered repo they name, and the
  /// pull requests' checks on the host that holds each pull request
  /// (supervisor design D3). The picker still offers only references the
  /// conversation's scope already allows; nothing here fetches, grants or
  /// widens a scope.
  List<MarshalReference> _marshalMoreReferences() {
    final references = <MarshalReference>[];
    for (final host in widget.store.hosts) {
      for (final item in widget.store.inbox(host: host.name)) {
        final submission = item.submission;
        if (submission == null) continue;
        final id = submission.id.trim();
        if (id.isEmpty) continue;
        final projectId = _canonicalProjectIdForRepo(
          host.name,
          submission.repoID,
        );
        if (projectId.isEmpty) continue;
        references.add(
          MarshalReference(
            kind: MarshalReferenceKind.submission,
            host: host.name,
            projectId: projectId,
            resourceId: id,
            name: submission.title,
          ),
        );
      }
    }
    // A check is named by its pull request's record id and the check's own
    // name: two pull requests in one project can carry the same check name,
    // so the record id keeps their typed identities apart.
    for (final pull in widget.pulls?.views ?? const <PullView>[]) {
      final host = pull.thread?.host ?? _soleHostOf(pull.projectRoot);
      if (host == null) continue;
      final projectId = _canonicalProjectId(host, pull.projectRoot);
      if (projectId.isEmpty) continue;
      for (final check in pull.checks) {
        final name = check.name.trim();
        if (name.isEmpty) continue;
        // A check name is arbitrary forge text, not a daemon-minted id, so it
        // is made safe before it becomes part of the identifier: a hidden
        // link or a credential is omitted, exactly as it is in the label.
        final shown = safeMarshalReferenceName(name);
        if (shown.isEmpty) continue;
        references.add(
          MarshalReference(
            kind: MarshalReferenceKind.check,
            host: host,
            projectId: projectId,
            resourceId: '${pull.id}/$shown',
            name: '#${pull.number} $name',
          ),
        );
      }
    }
    return references;
  }

  /// A project's conversation (agent-first Studio, task 2): the composer for
  /// the project a selection, New or a link names, or the entry that resolves
  /// one.
  ///
  /// A conversation that names a root and no host, when two daemons list it,
  /// offers the two host-qualified choices first (remote-studio F06): the
  /// composer writes, and where it writes is not a guess.
  Widget _conversation(Place place, NavModel nav, PlaceNavigation navigation) {
    final build = widget.newWorkFor;
    if (build == null) return plannedPlace(place, nav);
    final root = place.id;
    if (root != null) {
      final named = place.host;
      if (named == null) {
        final hosts = _hostsOf(root);
        if (hosts.length > 1) {
          return _HostChoice(
            root: root,
            hosts: hosts,
            subtitle: 'Choose the host this conversation runs on.',
            onOpen: (host) =>
                navigation.go(Place.conversation(host: host, id: root)),
          );
        }
      }
      return _composer(named ?? _hostOfProject(root), root, build, navigation);
    }
    // The entry with no project named: the one selected last when the fleet
    // still serves it, a selector when several could be meant, and Connect
    // repository when none is.
    final candidates = [
      for (final host in widget.store.hosts)
        for (final project in widget.store.projects(host: host.name))
          (host: host.name, root: project.root),
    ];
    final last = _memory.lastProject;
    if (last != null) {
      for (final candidate in candidates) {
        if (candidate.host == last.host && candidate.root == last.project) {
          return _composer(candidate.host, candidate.root, build, navigation);
        }
      }
    }
    // A device that has never opened this project is offered the place the
    // daemon remembers the person was in (remote Studio plan 3, task 2), above
    // the projects it would otherwise have to choose between. It is offered
    // even when one project could be opened directly: resuming the thread the
    // person was reading is not the same as starting a new one in its project.
    final resume = _continueAt;
    if (resume != null && last == null) {
      return _ConversationEntry(
        candidates: candidates,
        continueTo: resume,
        onContinue: () => _openContinue(resume),
        onOpen: (host, root) =>
            navigation.go(Place.conversation(host: host, id: root)),
        onAddProject: widget.newProjectFor == null
            ? null
            : () => unawaited(_openNewProject(context)),
        onRetry: _reread,
      );
    }
    if (candidates.length == 1) {
      return _composer(
        candidates.single.host,
        candidates.single.root,
        build,
        navigation,
      );
    }
    return _ConversationEntry(
      candidates: candidates,
      onOpen: (host, root) =>
          navigation.go(Place.conversation(host: host, id: root)),
      onAddProject: widget.newProjectFor == null
          ? null
          : () => unawaited(_openNewProject(context)),
      onRetry: _reread,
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

  /// One project's composer, and the place each answer opens.
  ///
  /// A started agent is remembered as the project's thread, so selecting that
  /// project again resumes it; a "Work item" opens the handoff review, which is
  /// what the new-work dialog did. A planning thread is an agent that plans
  /// (external agents plan 5), so it opens the way a spawned agent's does.
  Widget _composer(
    String host,
    String root,
    NewWorkModel Function(String host, String project) build,
    PlaceNavigation navigation,
  ) => _ComposerPlace(
    key: ValueKey('conversation/$host/$root'),
    host: host,
    project: root,
    build: build,
    draftsFor: widget.draftsFor,
    now: widget.store.now,
    onStarted: (host, root, agentId) {
      _memory
        ..rememberProject(host, root)
        ..rememberThread(host, root, agentId);
      // The daemon keeps the same place, so a device that has never opened
      // this project is offered the thread the person just started (plan 3,
      // task 2). A thread the fleet does not list yet cannot be remembered by
      // navigation, so it is recorded here, where it is known.
      _rememberForOperator(host: host, project: root, thread: agentId);
      navigation.go(Place(PlaceKind.thread, host: host, id: agentId));
    },
    onWorkItem: (host, root, prompt) =>
        _openNewWorkItem(navigation, host, root, prompt),
    onSetUpModel: (host) => navigation.go(
      Place(PlaceKind.settings, section: 'connections', host: host),
    ),
    onOpenDraft: (host, root, draft) => _openNewWorkItem(
      navigation,
      host,
      root,
      draft.content.plan,
      draft: draft,
    ),
    onOpenProject: (host, root) =>
        navigation.go(Place.conversation(host: host, id: root)),
  );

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
    final read = widget.draftsFor;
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
    final build = widget.handoffFor;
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

  String _floorStaleAge(FleetStore store) {
    DateTime? oldest;
    for (final host in store.hosts) {
      final contact = host.lastContact;
      if (contact == null) continue;
      if (oldest == null || contact.isBefore(oldest)) oldest = contact;
    }
    return relativeAge(oldest ?? store.now, store.now);
  }

  (StateKind?, String?) _floorState(
    FleetStore store, {
    required String? hostFilter,
    required bool hasOrders,
  }) {
    final hosts = [
      for (final host in store.hosts)
        if (hostFilter == null || host.name == hostFilter) host,
    ];
    final fleet = fleetStateKind(
      read: _read,
      failed: _failure != null,
      anyAgents: store.agents(host: hostFilter).isNotEmpty,
      hosts: hosts,
    );
    return floorStateKind(
      fleet: fleet,
      fleetFailure: _failure,
      factory: _read ? widget.factory : null,
      hosts: hosts,
      hasOrders: hasOrders,
    );
  }

  Widget _buildFloor(PlaceNavigation navigation) {
    final store = widget.store;
    final overview = buildOverview(
      store,
      widget.inbox,
      audit: _audit,
      pulls: widget.pulls?.views ?? const [],
      usageByProject: _spendByProject,
      usageByDay: _spendByDay,
      usageByRole: _spendByRole,
    );
    final hostFilter = _floorHostFilter;
    final allItems = [
      if (widget.factory != null)
        for (final host in store.hosts)
          for (final item in widget.factory!.items(host: host.name))
            (host: host.name, item: item),
    ];
    // What the Floor draws, which the host filter narrows and the project filter
    // narrows again. [allItems] stays whole for the one question that must not
    // be answered from a filtered view: whether an item a link named exists on
    // its host at all.
    final items = [
      for (final entry in allItems)
        if (hostFilter == null || entry.host == hostFilter) entry,
    ];
    // The items the Studio could not decode, one row each beside the readable
    // orders (self-resolving stops 8).
    final unreadable = [
      if (widget.factory != null)
        for (final host in store.hosts)
          if (hostFilter == null || host.name == hostFilter)
            for (final item in widget.factory!.unreadable(host.name))
              FloorUnreadableRow(
                host: host.name,
                id: item.id,
                title: item.title,
                error: item.error,
              ),
    ];
    // Whether the link that opened the Floor named an item its host does not
    // hold, asked of everything the store has rather than of the filtered view
    // (floor-attention D10).
    final missing = _missingFloorItem([
      for (final entry in allItems) (entry.host, entry.item.id),
      for (final entry in unreadable) (entry.host, entry.id),
    ]);
    final workerIds = widget.factory?.workerAgentIds ?? const <String>{};
    final independentAgents = [
      for (final host in store.hosts)
        if (hostFilter == null || host.name == hostFilter)
          for (final agent in store.agents(host: host.name))
            if (!workerIds.contains(agent.id))
              model.threadFor(host.name, agent),
    ];
    // The agents that are factory workers carry what each is doing and its
    // todos; the item's plan-task count is the bridge's read of the
    // implementer's commits against the plan's own headings.
    final workerAgents = [
      for (final host in store.hosts)
        if (hostFilter == null || host.name == hostFilter)
          for (final agent in store.agents(host: host.name))
            if (workerIds.contains(agent.id)) model.threadFor(host.name, agent),
    ];
    final planProgress = <(String, String), PlanTaskProgress>{
      for (final entry in items)
        (entry.host, entry.item.id): ?planTaskProgressOf(
          entry.item,
          widget.factory?.progressOf(entry.host, entry.item.id),
        ),
    };
    final queueHost = _floorQueueHost(store);
    final queue = queueHost == null ? null : _queueFor(queueHost);

    // The host's pause (factory-pause): the queue carries the flag and the
    // health record carries who set it and why, so a floor that read neither
    // reports no pause rather than inventing one.
    final pause = queueHost == null
        ? null
        : widget.factory?.healthOf(queueHost)?.pause;

    // The factory's own troubles, above the assembly line (legibility spec D8).
    // They belong to the hosts this Floor is showing, in the store's host
    // order; when more than one is shown each row says which host it is about,
    // because "Scheduler" alone would not.
    final healthHosts = _floorHealthHosts(store, [
      for (final entry in items) entry.host,
    ], queueHost);
    final health = <HealthRow>[
      for (final name in healthHosts)
        for (final row in factoryHealthRows(
          name,
          widget.factory?.healthOf(name),
          store.now,
          drain: _drainOf(name),
          // The Factory's own workers, so the restart row offers to pause only
          // the turns a yield stops (fast restart, R5).
          workerAgents: widget.factory?.workerAgentIds ?? const {},
        ))
          healthHosts.length > 1
              ? HealthRow(
                  '$name · ${row.name}',
                  row.description,
                  value: row.value,
                  host: row.host,
                  pause: row.pause,
                )
              : row,
    ];

    // The model and the screen are rebuilt whenever the queue answers: its
    // rows, its lanes and how much it holds are the scheduler's, so a read, a
    // move or an approval changes what the view draws.
    Widget floor() {
      // Who has each item's next move, as the bridge derived it (floor-attention
      // D2): the list never infers a party, or a time, from history prose. The
      // same map gives the Floor's order summaries their priority (factory
      // queue priority D2), so the model reads it before the list is built.
      final statuses = {
        for (final entry in items)
          (entry.host, entry.item.id): ?widget.factory?.statusOf(
            entry.host,
            entry.item.id,
          ),
      };
      final floorModel = buildFloorModel(
        items: items,
        independentAgents: independentAgents,
        workerAgents: workerAgents,
        planProgress: planProgress,
        hosts: overview.capacity,
        needsYouCount: widget.inbox.asks.length,
        readyPullCount: widget.pulls?.readyCount ?? 0,
        spend: overview.spend,
        projectFilter: _floorProjectFilter,
        selectedItemId: _floorSelection?.id,
        selectedItemHost: _floorSelection?.host,
        queueRows: queue?.rows ?? const [],
        lanes: queue?.lanes ?? 0,
        held: queue?.held ?? 0,
        queueHost: queueHost,
        queueNext: queue != null && queue.nextKnown ? queue.next : null,
        queueFree: queue?.free ?? 0,
        health: health,
        now: store.now,
        heldItems: widget.factory?.heldItems ?? const {},
        pausedItems: widget.factory?.pausedItems ?? const {},
        // The hosts whose restart is a hand-over: the items they hold say the
        // restart will not interrupt their worker (fast restart, R3/R8).
        handoverHosts: {
          for (final name in healthHosts)
            if (_drainOf(name)?.status?.kind == 'handover') name,
        },
        holds: widget.factory?.holds ?? const {},
        unreadable: unreadable,
        statuses: statuses,
        // The lanes the home stores per host and each host's last capacity
        // report: the Floor's rack groups by host when the factory runs
        // more than one (multi-host factory design H9, decision 1).
        hostCapacities: widget.factory?.hostCapacities ?? const [],
        hostLanes: widget.factory?.hostLanes ?? const {},
        // Each host the home last reported unreachable, with when it last
        // knew it so: the rack says why the host's items wait (multi-host
        // factory design H7, H9).
        hostUnreachable: widget.factory?.hostUnreachable ?? const {},
        paused: (queue?.paused ?? false) || pause != null,
        pausedBy: pause?.by ?? '',
        pausedReason: pause?.reason ?? '',
      );
      final (state, detail) = _floorState(
        store,
        hostFilter: hostFilter,
        hasOrders:
            floorModel.allOrders.isNotEmpty || floorModel.unreadable.isNotEmpty,
      );
      // The Timeline view's rows (D8) and the health line's lost time (D9),
      // both read from the timelines the store already holds. Nothing is
      // fetched here: the view's own opening is what asks for them.
      final timelineGroups = floorTimelineRows(
        floorModel.timelineOrders,
        (host, id) => widget.factory?.timelineOf(host, id),
        _floorRange,
        store.now,
        _showFloorItem,
        // The same statuses the list is built from, so a programme's rows are
        // in the same oldest-wait-first order as the list beside them.
        statuses: statuses,
      );
      final lostRecent = floorLostInTwelveHours(
        floorModel.allOrders,
        (host, id) => widget.factory?.timelineOf(host, id),
      );
      return FloorScreen(
        model: floorModel,
        now: store.now,
        seen: widget.seen,
        usage: widget.plans,
        showQueue: _floorView == FloorView.queue,
        showTimeline: _floorView == FloorView.timeline,
        initialQueueView: _floorQueueView,
        queueChainItem: _floorQueueChain,
        onQueueChainChanged: (id) => _floorQueueChain = id,
        onQueueViewChanged: (view) => _floorQueueView = view,
        state: state,
        stateDetail: detail,
        staleAge: state == StateKind.stale ? _floorStaleAge(store) : null,
        // The attention list's three groupings, its folded groups and its one
        // health line (D3, D4, D9).
        groups: floorListGroups(
          floorModel.allOrders,
          statuses,
          _floorGrouping,
          store.now,
          unreadable: floorModel.unreadable,
        ),
        grouping: _floorGrouping,
        foldOverrides: _floorFoldOverrides,
        health: floorHealthLine(
          scheduler: queueHost == null
              ? null
              : widget.factory?.healthOf(queueHost)?.scheduler,
          orders: floorModel.allOrders,
          statuses: statuses,
          lanes: queue?.lanes ?? 0,
          held: queue?.held ?? 0,
          idleSlots: queue?.idleSlots ?? 0,
          lostRecent: lostRecent ?? Duration.zero,
          lostRecentKnown: lostRecent != null,
        ),
        onGrouping: (grouping) {
          setState(() => _floorGrouping = grouping);
          widget.writePreference?.call(floorGroupingPreference, grouping.name);
        },
        onFolded: (overrides) {
          setState(() => _floorFoldOverrides = overrides);
          widget.writePreference?.call(
            floorFoldedPreference,
            floorFoldedValue(overrides),
          );
        },
        // The Timeline view (D8): its rows, its window and its read, which
        // starts when the view opens and stops when the person leaves it.
        timelineGroups: timelineGroups,
        timelineRange: _floorRange,
        onTimelineRange: (range) {
          setState(() => _floorRange = range);
          widget.writePreference?.call(floorRangePreference, range.name);
          unawaited(_readFloorTimelines(floorModel, store.now));
        },
        timelineState: _floorTimelineState(floorModel, store.now),
        timelineDetail: _floorTimelineDetail(floorModel, store.now),
        timelineStaleAge: _floorStaleAge(store),
        onRetryTimeline: () =>
            unawaited(_readFloorTimelines(floorModel, store.now)),
        onViewChanged: (view) {
          _floorView = view;
          // The Timeline draws items merged on earlier days, which the hot
          // list leaves out once they are archived (spec D3): it asks the
          // bridge for closed items while it is the one shown.
          widget.factory?.includeClosed(view == FloorView.timeline);
          if (view == FloorView.timeline) {
            unawaited(_readFloorTimelines(floorModel, store.now));
          } else {
            _hideFloorTimelines();
          }
        },
        onRetry: () {
          unawaited(_reread());
          if (detail != null) unawaited(widget.factory?.refresh(hostFilter));
        },
        // The restart row is a link to the host's Daemon update, and the
        // pause it offers is the host's own route (fast restart, R5/R8).
        onOpenHostUpdate: (host) =>
            _go(Place(PlaceKind.settings, section: 'hosts', host: host)),
        onPauseRunningWork: widget.pauseRunningWork == null
            ? null
            : (pause) => widget.pauseRunningWork!(pause.host),
        queueState: _queueStateOf(queue, store, queueHost),
        queueDetail: _queueDetailOf(queue),
        onMoveQueueRow: queue == null
            ? null
            : (itemID, {before, after}) =>
                  unawaited(queue.move(itemID, before: before, after: after)),
        onSetQueuePriority: queue == null
            ? null
            : (itemID, priority) =>
                  unawaited(queue.setPriority(itemID, priority)),
        onMoveQueueRowTop: queue == null
            ? null
            : (itemID) => unawaited(queue.moveToTop(itemID)),
        onMoveQueueRowBottom: queue == null
            ? null
            : (itemID) => unawaited(queue.moveToBottom(itemID)),
        queueMoveFailure: queue?.moveFailure,
        onRetryQueue: queue == null ? null : () => unawaited(queue.refresh()),
        onApproveTogether: queue == null || widget.factory == null
            ? null
            : (submissionID) =>
                  unawaited(_openApproveTogether(queue.host, submissionID)),
        // Changing the models on the work in flight (factory-model-routes) is a
        // host's own operation, so it is offered only when the floor reads one
        // host's queue and has a factory to send it with.
        onChangeModels: queue == null || widget.factory == null
            ? null
            : (roles) =>
                  widget.factory!.repointRoutes(queue.host, roles: roles),
        readModels: queue == null
            ? null
            : () => retryModelChoices(widget.inbox.client(queue.host)),
        // Pausing is the host's decision, so it goes to the host whose queue
        // this floor reads, and the queue is read again afterwards: its flag is
        // what the banner is drawn from (factory-pause).
        onPause: queue == null || widget.factory == null
            ? null
            : (reason) async {
                await widget.factory!.pause(queue.host, reason: reason);
                await queue.refresh();
              },
        onResume: queue == null || widget.factory == null
            ? null
            : (reason) async {
                await widget.factory!.resume(queue.host, reason: reason);
                await queue.refresh();
              },
        onNewWorkOrder: (widget.newWorkFor != null || widget.handoffFor != null)
            ? () => unawaited(_openFloorNewWorkOrder(navigation, floorModel))
            : null,
        onSelectOrder: (host, id) => _showFloorItem(host, id),
        onSelectProject: (project) =>
            setState(() => _floorProjectFilter = project),
        onSelectHost: (host) => setState(() {
          _floorHostFilter = _floorHostFilter == host ? null : host;
        }),
        onAttachTui: _copyTuiCommand,
        onOpenTranscript: (host, id) => unawaited(
          _openFloorTranscriptModal(
            context,
            navigation,
            host: host,
            id: id,
            // A worker's slot names its agent, not its item, so the order
            // the slot belongs to says whether the host its work runs on is
            // unreachable: the popup then shows the last transcript the
            // home can read and says it is stale (multi-host factory
            // design H9, decision 3), as the item's modal passes it.
            unreachableHost: _floorUnreachableHost(floorModel, host, id),
          ),
        ),
        // A child row opens its own transcript in the same popup, through a
        // store that reads the child's stack and opens no session.
        onOpenSubagent: (host, agentId, subagentId) => unawaited(
          _openSubagentTranscript(
            context,
            navigation,
            host: host,
            agentId: agentId,
            subagentId: subagentId,
          ),
        ),
        // The one item surface (floor-attention D5, D6): the same content as a
        // modal, as a pinned panel and as the phone's sheet. The host builds
        // it, because the store and the commands are the shell's; the screen
        // decides where it opens.
        itemBuilder:
            (
              order, {
              required status,
              required pinned,
              required twoColumns,
              required scrollToAsk,
              required showTitle,
              required onOpenItem,
              onTogglePin,
              onClose,
            }) => _FloorItemHost(
              key: ValueKey('floor-item/${order.host}/${order.item.id}'),
              order: order,
              status: status,
              now: store.now,
              pinned: pinned,
              twoColumns: twoColumns,
              scrollToAsk: scrollToAsk,
              showTitle: showTitle,
              onOpenItem: onOpenItem,
              onTogglePin: onTogglePin,
              onClose: onClose,
              factory: widget.factory,
              inbox: widget.inbox,
              // The queue is read again once a worker's request is answered: its
              // `ask` is the bridge's answer about the fleet, which no stream
              // carries to it.
              onWorkerAsked: () =>
                  unawaited(queue?.refresh() ?? Future.value()),
              onPriorityChanged: () =>
                  unawaited(queue?.refresh() ?? Future.value()),
              readModels: () =>
                  retryModelChoices(widget.inbox.client(order.host)),
              steerWorker: (sessionId, text) =>
                  steerWorker(widget.inbox.client(order.host), sessionId, text),
              onAttachTui: _copyTuiCommand,
              onOpenTranscript: () {
                final worker = order.item.workers.isEmpty
                    ? null
                    : order.item.workers.first;
                final id = worker == null || worker.agentID.trim().isEmpty
                    ? order.item.id
                    : worker.agentID;
                final orderTitle = order.item.title.trim().isEmpty
                    ? order.code
                    : order.item.title.trim();
                unawaited(
                  _openFloorTranscriptModal(
                    context,
                    navigation,
                    host: order.host,
                    id: id,
                    title: orderTitle,
                    subtitle: '${order.workHost} · ${order.code}',
                    // A host the home cannot reach has no session anything
                    // can read now: the popup shows the last transcript the
                    // home can read and says it is stale (multi-host
                    // factory design H9, decision 3).
                    unreachableHost:
                        order.unreachableSince != null &&
                            order.placedHost.isNotEmpty
                        ? order.placedHost
                        : null,
                  ),
                );
              },
              // The full page keeps the tabs the item's own screen draws: the
              // plan, the specification, the settings and the diff (D5).
              onOpenFullPage: () => navigation.go(
                Place(PlaceKind.thread, host: order.host, id: order.item.id),
              ),
              // Ask Marshal (factory-manager design D10): the conversation,
              // opened on this item, sending nothing. It is offered only when
              // the host serves Marshal's destination and the session may read
              // the item's project.
              onAskMarshal: widget.marshalFor == null
                  ? null
                  : () => _askMarshalAbout(order),
              canAskMarshal: widget.canAskMarshal == null
                  ? null
                  : () => widget.canAskMarshal!(
                      order.host,
                      order.item.projectRoot,
                    ),
            ),
        pinned: _floorPinned,
        onPinned: (pinned) {
          setState(() => _floorPinned = pinned);
          widget.writePreference?.call(
            floorPinnedPreference,
            pinned ? 'true' : 'false',
          );
        },
        onCloseOrder: () => _showFloorItem(null, null),
        // The item a link named is not on this floor: say so once, rather than
        // opening nothing (floor-attention D10).
        missingItem: missing,
        // And the item it named is opened, as a row's tap opens one. A Floor
        // reached another way names none, so it opens nothing.
        linkedItem: missing == null ? _place.floorItem : null,
      );
    }

    if (queue == null) return floor();
    return AnimatedBuilder(animation: queue, builder: (context, _) => floor());
  }

  model.ThreadRef _resolveFloorThread(
    String host,
    String id, {
    String? title,
    String? subtitle,
    model.ThreadStatus? status,
  }) {
    final direct = _threadOn(host, id);
    if (direct != null) {
      return model.ThreadRef(
        host: direct.host,
        id: direct.id,
        project: direct.project,
        title: title ?? direct.title,
        kind: direct.kind,
        status: status ?? direct.status,
        headline: subtitle ?? direct.headline,
        stepsDone: direct.stepsDone,
        lastActive: direct.lastActive,
        planning: direct.planning,
        closed: direct.closed,
        messageCount: direct.messageCount,
      );
    }

    final factory = widget.factory;
    if (factory != null) {
      for (final item in factory.items(host: host)) {
        for (final worker in item.workers) {
          if (worker.agentID != id && worker.sessionID != id) continue;
          final itemTitle = item.title.trim().isNotEmpty
              ? item.title.trim()
              : item.id;
          final workerStatus = switch (workerStateOf(item, worker)) {
            WorkerState.working => model.ThreadStatus.running,
            WorkerState.failed => model.ThreadStatus.failed,
            WorkerState.finished => model.ThreadStatus.ready,
            WorkerState.parked => model.ThreadStatus.idle,
            WorkerState.unknown => statusOfItem(item),
          };
          final resolvedId = worker.sessionID.isNotEmpty
              ? worker.sessionID
              : worker.agentID;
          // The worker's session lives on the host its item was placed on,
          // not on the daemon that holds the item's record: opening it goes
          // there through the relay (multi-host factory design H9, decision
          // 3).
          final placedHost = (item.placement?.name ?? '').trim();
          return model.ThreadRef(
            host: placedHost.isEmpty ? host : placedHost,
            id: resolvedId,
            project: item.projectRoot,
            title: title ?? '${roleWords(worker.role)} · $itemTitle',
            kind: model.ThreadKind.agent,
            status: status ?? workerStatus,
            headline: subtitle ?? itemTitle,
            lastActive: widget.store.now,
          );
        }
      }
    }

    return model.ThreadRef(
      host: host,
      id: id,
      project: '',
      title: title ?? id,
      kind: model.ThreadKind.agent,
      status: status ?? model.ThreadStatus.idle,
      headline: subtitle ?? '',
      lastActive: widget.store.now,
    );
  }

  Future<void> _openFloorTranscriptModal(
    BuildContext context,
    PlaceNavigation navigation, {
    required String host,
    required String id,
    String? title,
    String? subtitle,
    model.ThreadStatus? status,
    int? subagentId,
    String? unreachableHost,
  }) async {
    // What the modal shows is read again each time the fleet or the factory
    // changes: it is a route, outside this screen's subtree, so a status read
    // once would still say "running" — and the composer would still offer
    // Stop — after the worker had finished (design-system.md §9).
    final openedAs = _resolveFloorThread(host, id).status;
    model.ThreadRef resolve() {
      // The status the caller named — the floor's node — is what the person
      // clicked, so it holds until the thread's own status moves on from the
      // one it had when the modal opened.
      final moved = _resolveFloorThread(host, id).status != openedAs;
      return _resolveFloorThread(
        host,
        id,
        title: title,
        subtitle: subtitle,
        status: moved ? null : status,
      );
    }

    final opened = resolve();
    final modalTitle = title ?? (opened.title.isNotEmpty ? opened.title : id);
    final modalSubtitle =
        subtitle ??
        (opened.headline.isNotEmpty
            ? '$host · ${opened.headline}'
            : '$host · ${opened.id}');
    final attach = tuiAttachFor(
      agentId: id,
      host: host,
      hostIsProfile: _hostIsProfile(host),
    );
    final childStore = widget.subagentStore;
    Widget liveBody(model.ThreadRef thread) => _TranscriptModalBody(
      thread: thread,
      now: widget.store.now,
      density: widget.density,
      // A child's transcript is read with its own id, through a store that
      // opens no session: opening a child is a read, and never resumes the
      // worker behind it.
      threadStore: subagentId == null
          ? widget.threadStore
          : childStore == null
          ? null
          : (thread) => childStore(thread, subagentId),
      // A child has no conversation of its own: the popup reads its transcript,
      // and the worker's own composer is not borrowed for it.
      composerFor: subagentId == null ? widget.composerFor : null,
      // A child row in the worker's popup opens the child's own popup, by the
      // same id the rack uses: both name the numeric subagent id the roster
      // and the card's row carry (D3). A child's own popup opens none.
      onOpenSubagent: subagentId != null
          ? null
          : (childId) => unawaited(
              _openSubagentTranscript(
                context,
                navigation,
                host: host,
                agentId: id,
                subagentId: childId,
              ),
            ),
    );
    // A factory worker with no running agent has no session the bridge will
    // read, so its stored transcript is read another way (and starts nothing).
    // A worker the bridge finds running after all falls back to [liveBody]. A
    // child's transcript is always the live read of its own stack.
    final parkedFor = widget.parkedTranscriptFor;
    final worker = _factoryWorkerOn(host, id);
    // A worker the item's record cannot place — no effect read yet — keeps the
    // session read, as one that is working does.
    //
    // An unreachable host's worker has no session anything can read now, so it
    // shows the last transcript the home can read and says it is stale
    // (multi-host factory design H9, decision 3).
    final stored =
        unreachableHost != null ||
        (subagentId == null &&
            worker != null &&
            (worker.state == WorkerState.parked ||
                worker.state == WorkerState.finished ||
                worker.state == WorkerState.failed));
    final factory = widget.factory;
    await Sheet.showLive<void>(
      context,
      listenable: Listenable.merge([widget.store, ?factory]),
      build: (sheetContext) {
        final thread = resolve();
        return buildTranscriptModalSheet(
          title: modalTitle,
          subtitle: modalSubtitle,
          status: _modalStatus(thread.status),
          attach: attach,
          onCopyTui: () => _copyTuiCommand(attach.command),
          // A child has no place of its own to open full page: the worker's
          // thread is where that work lives, and the child is a read of it.
          onOpenFullPage: subagentId != null
              ? null
              : () {
                  Navigator.of(context).maybePop();
                  navigation.go(Place(PlaceKind.thread, host: host, id: id));
                },
          onClose: () => Navigator.of(context).maybePop(),
          transcript: !stored
              ? liveBody(thread)
              : parkedFor == null
              ? Center(
                  child: StateMessage.unreadable(
                    what: 'The saved transcript',
                    reason: 'This Studio cannot read a parked worker.',
                  ),
                )
              : _ParkedModalTranscript(
                  build: () => parkedFor(host, worker?.agentID ?? id),
                  density: widget.density,
                  now: widget.store.now,
                  host: host,
                  unreachableHost: unreachableHost,
                  live: () => liveBody(resolve()),
                ),
        );
      },
    );
  }

  /// Opens one of a worker's children in the same popup the worker's transcript
  /// uses, titled by the worker's role and the child's label. It reads the
  /// child's stack and opens nothing else: a read never resumes the worker.
  Future<void> _openSubagentTranscript(
    BuildContext context,
    PlaceNavigation navigation, {
    required String host,
    required String agentId,
    required int subagentId,
  }) async {
    final worker = _factoryWorkerOn(host, agentId);
    final role = _roleWord(worker?.role ?? '');
    await _openFloorTranscriptModal(
      context,
      navigation,
      host: host,
      id: agentId,
      title: '$role · ${_subagentLabelOf(host, agentId, subagentId)}',
      subagentId: subagentId,
    );
  }

  /// What a session called one of its children, or "Subagent {id}" when it
  /// named none. The popup is titled by the same words the card's row shows.
  String _subagentLabelOf(String host, String agentId, int subagentId) {
    for (final agent in widget.store.agents(host: host)) {
      if (agent.id != agentId) continue;
      final children = agent.subagents;
      if (children == null) continue;
      for (final child in children) {
        if (child.id != subagentId) continue;
        final label = (child.label ?? '').trim();
        return label.isEmpty ? 'Subagent $subagentId' : label;
      }
    }
    return 'Subagent $subagentId';
  }

  /// A factory role in the design's words: "implementer" is an Implementer.
  static String _roleWord(String role) {
    final trimmed = role.trim();
    if (trimmed.isEmpty) return 'Worker';
    return '${trimmed[0].toUpperCase()}${trimmed.substring(1).toLowerCase()}';
  }

  /// The factory worker whose agent or session is [id] on [host], the state its
  /// item's record supports, and the role its slot is named by; null for
  /// anything that is not one.
  ({String agentID, WorkerState state, String role})? _factoryWorkerOn(
    String host,
    String id,
  ) {
    final factory = widget.factory;
    if (factory == null) return null;
    for (final item in factory.items(host: host)) {
      for (final worker in item.workers) {
        if (worker.agentID == id || worker.sessionID == id) {
          return (
            agentID: worker.agentID,
            state: workerStateOf(item, worker),
            role: worker.role,
          );
        }
      }
    }
    return null;
  }

  /// The host the order a worker's slot names runs on, when the home cannot
  /// reach it now, or null when it can or the slot names no order: the list's
  /// transcript popup opens the last transcript the home can read and says it
  /// is stale, exactly as the item's modal does (multi-host factory design
  /// H9, decision 3).
  String? _floorUnreachableHost(FloorModel model, String host, String id) {
    for (final order in model.allOrders) {
      if (order.host != host) continue;
      if (order.item.id != id &&
          !order.item.workers.any(
            (worker) => worker.agentID == id || worker.sessionID == id,
          )) {
        continue;
      }
      if (order.unreachableSince != null && order.placedHost.isNotEmpty) {
        return order.placedHost;
      }
      return null;
    }
    return null;
  }

  /// Whether [host] is a fleet.toml profile this client can name with
  /// `--host`: an SSH destination the daemon itself reported for it (D6).
  ///
  /// A browser names its home daemon by the page's hostname, which is no
  /// profile anywhere, so that host is never one here (F11).
  bool _hostIsProfile(String host) {
    final label = host.trim();
    if (label.isEmpty || label == 'local') return false;
    for (final view in widget.store.hosts) {
      if (view.name != label) continue;
      return (view.destination ?? '').trim().isNotEmpty;
    }
    return false;
  }

  Future<void> _openFloorNewWorkOrder(
    PlaceNavigation navigation,
    FloorModel floorModel,
  ) async {
    final selected = floorModel.selectedOrder;
    String? host = selected?.host;
    String? project = selected?.item.projectRoot;
    if (host == null || project == null) {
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

    final buildNewWork = widget.newWorkFor;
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

/// One project's conversation (agent-first Studio, task 2): the composer, and
/// the model behind it.
///
/// It owns the model it was built with, so leaving the conversation lets the
/// lists it read alone rather than leaving a reader running — the same
/// ownership [`_ProjectPlace`] takes.
class _ComposerPlace extends StatefulWidget {
  const _ComposerPlace({
    super.key,
    required this.host,
    required this.project,
    required this.build,
    this.draftsFor,
    this.now,
    this.onStarted,
    this.onWorkItem,
    this.onOpenDraft,
    this.onOpenProject,
    this.onSetUpModel,
  });

  final String host;
  final String project;
  final NewWorkModel Function(String host, String project) build;

  /// Builds the project's working drafts, so the composer's menu can offer
  /// them and the review it opens can autosave into them. Null leaves the menu
  /// out rather than listing drafts this build cannot read.
  final DraftsBuilder? draftsFor;

  /// The clock a draft's saved time is read against, as the Studio's store
  /// names it.
  final DateTime? now;

  /// What Send started, on the host and project the model names *now* — the
  /// Host and Project chips may have moved them since the place opened. A
  /// planning thread arrives here too: it is an agent that plans.
  final void Function(String host, String project, String agentId)? onStarted;

  /// What Send started as a work item: the handoff review, whose closing
  /// answer may keep a draft this composer's menu should then list.
  final Future<void> Function(String host, String project, String prompt)?
  onWorkItem;

  /// Opens a draft the menu listed, and completes when its review has closed,
  /// so the menu can reread the drafts that review wrote.
  final Future<void> Function(String host, String project, WorkingDraft draft)?
  onOpenDraft;
  final void Function(String host, String project)? onOpenProject;

  /// Opens the place that finishes what the host still needs — Connections,
  /// for a model — on the host the composer would start on. Null leaves the
  /// link off.
  final void Function(String host)? onSetUpModel;

  @override
  State<_ComposerPlace> createState() => _ComposerPlaceState();
}

class _ComposerPlaceState extends State<_ComposerPlace> {
  /// The composer's model: built once for this place, and disposed with it.
  late final NewWorkModel _model = widget.build(widget.host, widget.project);

  /// The project's working drafts, built once and reloaded when either chip
  /// moves: a draft never moves between projects, and a draft listed by one
  /// host is not on another.
  DraftsModel? _drafts;
  String? _draftsRoot;
  String? _draftsHost;

  @override
  void initState() {
    super.initState();
    _model.addListener(_projectChanged);
    _buildDrafts();
  }

  @override
  void dispose() {
    _model.removeListener(_projectChanged);
    _drafts?.removeListener(_draftsChanged);
    _drafts?.dispose();
    _model.dispose();
    super.dispose();
  }

  /// The project the composer would start in now, as its chip names it.
  String get _project => _model.choices['Project'] ?? widget.project;

  /// Follows the Project and Host chips: the drafts of the project the composer
  /// moved to are what its menu lists, and the host that lists them is the one
  /// they are read from. A host change moves the drafts too — the same root on
  /// another daemon holds other drafts.
  void _projectChanged() {
    if (widget.draftsFor == null) return;
    if (!draftsScopeMoved(
      builtRoot: _draftsRoot,
      builtHost: _draftsHost,
      project: _project,
      host: _model.host,
    )) {
      return;
    }
    setState(_buildDrafts);
  }

  /// Builds the drafts of the project the composer names now, and reads them,
  /// so the menu offers what the bridge holds rather than what this build
  /// remembered.
  void _buildDrafts() {
    final build = widget.draftsFor;
    if (build == null) return;
    final root = _project;
    final previous = _drafts;
    previous?.removeListener(_draftsChanged);
    previous?.dispose();
    final drafts = build(_model.host, root);
    _drafts = drafts;
    _draftsRoot = root;
    _draftsHost = _model.host;
    // The list is what the bridge answers, so the place has to hear it arrive:
    // `load()` notifying its own listeners cannot rebuild a widget that never
    // subscribed, which would leave the menu showing the empty list the first
    // build captured until some unrelated rebuild re-read it.
    drafts.addListener(_draftsChanged);
    unawaited(drafts.load());
  }

  /// Draws what the drafts now hold: the list a read returned, or the failure
  /// that explains why it is empty.
  void _draftsChanged() {
    if (!mounted) return;
    setState(() {});
  }

  /// Opens one draft the menu listed: its full state is read by id, so the
  /// sheet shows the version the bridge holds rather than the summary the menu
  /// was built from.
  Future<void> _openDraft(DraftVersion version) async {
    final drafts = _drafts;
    if (drafts == null) return;
    final root = _draftsRoot ?? widget.project;
    // The host the list was read from, not the one a chip names by now: the
    // draft lives on the bridge that listed it, and the sheet built for it must
    // autosave there.
    final host = _draftsHost ?? widget.host;
    final WorkingDraft draft;
    try {
      draft = await drafts.read(version.id);
    } catch (_) {
      // A draft that cannot be read is not opened: the menu said the bridge
      // had it, and a sheet built from nothing would offer a second copy.
      return;
    }
    if (!mounted) return;
    final open = widget.onOpenDraft;
    if (open == null) return;
    await open(host, root, draft);
    if (!mounted) return;
    await _reloadDrafts();
  }

  /// A work item started from the composer, then closed with "Keep as a
  /// draft": the draft is written by the review's own store, so this menu has
  /// to reread the bridge to offer it without leaving the composer.
  Future<void> _openWorkItem(String prompt) async {
    final open = widget.onWorkItem;
    if (open == null) return;
    await open(_model.host, _project, prompt);
    if (!mounted) return;
    await _reloadDrafts();
  }

  /// Reads the project's drafts again, so what a review wrote appears in the
  /// menu it was opened from — and what it converted stops being offered.
  Future<void> _reloadDrafts() async {
    final drafts = _drafts;
    if (drafts == null) return;
    await drafts.load();
  }

  @override
  Widget build(BuildContext context) => ProjectComposer(
    model: _model,
    project: widget.project,
    host: widget.host,
    now: widget.now,
    drafts: _drafts?.drafts ?? const [],
    onOpenDraft: _drafts == null
        ? null
        : (draft) => unawaited(_openDraft(draft)),
    onStarted: (agentId) =>
        widget.onStarted?.call(_model.host, _project, agentId),
    onWorkItem: (prompt) => unawaited(_openWorkItem(prompt)),
    // The host the chips name now, which is the one Start would run on.
    onSetUpModel: widget.onSetUpModel == null
        ? null
        : () => widget.onSetUpModel!(_model.host),
  );
}

/// The conversation entry with no project to open (agent-first Studio, task
/// 2): every project a host lists, so a person chooses one, and Add a project
/// when no host lists any.
///
/// It is what the last project selected being gone leaves, and what New from a
/// global screen opens when several projects could be meant.
/// The host-qualified choices for one project root (remote-studio F06).
///
/// It is what a link written for the one-bridge Studio — `/project/<root>`, a
/// bookmark from before hosts had names — opens when two daemons list that
/// root: the two choices, named, before any surface that writes. Nothing here
/// is guessed from the fleet's order, because the wrong daemon's settings are
/// not an answer.
class _HostChoice extends StatelessWidget {
  const _HostChoice({
    required this.root,
    required this.hosts,
    required this.subtitle,
    required this.onOpen,
  });

  final String root;
  final List<String> hosts;
  final String subtitle;
  final void Function(String host) onOpen;

  @override
  Widget build(BuildContext context) {
    return PageBody(
      title: projectName(root),
      subtitle: subtitle,
      children: [
        const Label('Hosts'),
        const SizedBox(height: Space.s8),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            for (final host in hosts)
              Btn(
                '${projectName(root)} on $host',
                icon: Glyphs.square_stack,
                onTap: () => onOpen(host),
              ),
          ],
        ),
      ],
    );
  }
}

class _ConversationEntry extends StatelessWidget {
  const _ConversationEntry({
    required this.candidates,
    required this.onOpen,
    this.onAddProject,
    this.onRetry,
    this.continueTo,
    this.onContinue,
  });

  /// Each project to choose from, with the host that serves it: a name is not
  /// an identity, so a project live on two hosts is two rows.
  final List<({String host, String root})> candidates;

  final void Function(String host, String root) onOpen;
  final VoidCallback? onAddProject;
  final VoidCallback? onRetry;

  /// The place the daemon remembers the person was in, when this device has
  /// never opened that project (remote Studio plan 3, task 2). Null draws no
  /// Continue row at all, so a fresh daemon and an old one look the same.
  final SharedPlace? continueTo;

  /// Opens [continueTo]. Null leaves the row out.
  final VoidCallback? onContinue;

  /// What the Continue row is called: the work by its own title, and the host
  /// that holds it — a destination is a place on one daemon.
  String get _continueLabel {
    final place = continueTo!;
    final title = place.title.trim();
    final name = title.isNotEmpty
        ? title
        : place.project.isEmpty
        ? place.id
        : projectName(place.project);
    final host = place.host.trim();
    return host.isEmpty ? 'Continue: $name' : 'Continue: $name on $host';
  }

  @override
  Widget build(BuildContext context) {
    final retry = StateAction('Read the fleet again', onTap: onRetry ?? () {});
    final resume = continueTo;
    final open = onContinue;
    final continueRow = resume == null || open == null
        ? const <Widget>[]
        : <Widget>[
            const Label('Continue'),
            const SizedBox(height: Space.s8),
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [
                Btn.primary(
                  _continueLabel,
                  icon: Glyphs.arrow_right,
                  onTap: open,
                ),
              ],
            ),
            const SizedBox(height: Space.s16),
          ];
    if (candidates.isEmpty) {
      final add = onAddProject;
      return PageBody(
        title: 'Start a new agent',
        children: [
          ...continueRow,
          add == null
              ? StateMessage.empty(
                  message:
                      'No project yet: a project appears here once a daemon '
                      'reports one.',
                  action: retry,
                )
              : StateMessage.empty(
                  message:
                      'No project yet: add a blank project, a clone, or a folder '
                      'already on a host to start work in it.',
                  action: StateAction('Add a project', onTap: add),
                ),
        ],
      );
    }
    return PageBody(
      title: 'Start a new agent',
      subtitle: 'Choose the project this conversation belongs to.',
      children: [
        ...continueRow,
        const Label('Projects'),
        const SizedBox(height: Space.s8),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            for (final candidate in candidates)
              Btn(
                '${projectName(candidate.root)} on ${candidate.host}',
                icon: Glyphs.folder,
                onTap: () => onOpen(candidate.host, candidate.root),
              ),
          ],
        ),
      ],
    );
  }
}

/// One thread place: the store and the view state a thread's screen owns,
/// started when the place opens and stopped when it closes.
class _ThreadPlace extends StatefulWidget {
  const _ThreadPlace({
    super.key,
    required this.thread,
    required this.buildStore,
    required this.view,
    this.subagent,
    this.sideChild,
    this.onSideChild,
    this.childStoreFor,
    this.childThreadFor,
    this.composerFor,
    this.shareFor,
    this.inspectorFor,
    this.sourceHandoffFor,
    this.onOpen,
    this.onNewWork,
    this.onNewWorkFromKeys,
    this.asks = const [],
    this.onAnswer,
    this.now,
    this.pulls,
    this.density = Density.comfortable,
    this.handoffFor,
    this.planHandoffFor,
    this.deleteSessionFor,
    this.onSessionDeleted,
    this.onNotice,
    this.held = false,
    this.holdBy = '',
    this.onHold,
  });

  final model.ThreadRef thread;
  final StackStore Function(model.ThreadRef thread) buildStore;

  /// The view state this thread's screen draws: the shell's, so the position,
  /// selection and draft outlive the place a Back returned from (supervision
  /// D3).
  final ThreadViewState view;

  /// The child open beside this parent, as the shell remembers it. Null leaves
  /// the parent's conversation the whole window.
  final int? sideChild;

  /// Remembers the child open beside this parent, or forgets it when it closes.
  final void Function(int? subagent)? onSideChild;

  /// Deletes this conversation on its host (agent control, decision 5). Null
  /// leaves the screen without the action.
  final Future<void> Function(String host, String sessionID)? deleteSessionFor;

  /// Called once the conversation is deleted, so the fleet stops listing it.
  final void Function(String host, String sessionID)? onSessionDeleted;

  /// What the shell says after leaving: `Conversation deleted`.
  final void Function(String notice)? onNotice;

  /// Whether the bridge is holding this thread now, and who holds it (agent
  /// control, decision 6). The store's own hold delta is the only source.
  final bool held;
  final String holdBy;

  /// Sets the person's hold on the thread (agent control, decision 6). The
  /// screen chooses Hold or Resume and passes the value, so the label and what
  /// is sent cannot disagree. Null on a host with no route to hold it.
  final Future<void> Function(bool on)? onHold;

  /// The subagent this place shows instead of the parent's conversation, or
  /// null for the parent's own thread (agent control, decision 1).
  final int? subagent;

  /// Builds the child's own store, by the child's id. Null leaves a child
  /// place reading the parent's transcript.
  final StackStore Function(model.ThreadRef thread, int subagentId)?
  childStoreFor;

  /// Builds the child's model: its label, its state and its two controls.
  /// Null leaves a child place drawn as its parent's thread.
  final ChildThreadBuilder? childThreadFor;

  final ComposerModel Function(model.ThreadRef thread, ThreadViewState view)?
  composerFor;

  /// Builds the handoff this thread is the source of (agent-first Studio,
  /// tasks 7-8), once, when the place opens. Null leaves the band off.
  final SourceHandoffModel? Function(String host, model.ThreadRef thread)?
  sourceHandoffFor;

  /// Opens a place: the handoff's task, or one assignment's thread. Null leaves
  /// those links out rather than drawing one that goes nowhere.
  final void Function(Place place)? onOpen;

  /// What this thread opens as, from Settings' General section: the density a
  /// transcript starts at. The thread's own switch still overrides it, for
  /// this thread alone.
  final Density density;

  /// Builds this thread's Share model, once, when the place opens. Null
  /// leaves the header's Share disabled.
  final ShareModel Function(String host, String agentId)? shareFor;

  /// Builds this thread's inspector, once, when the place opens: the panel
  /// beside the transcript (F9 decision 4). Null leaves the thread without
  /// one, as every thread was before F9.
  final InspectorBuilder? inspectorFor;

  /// Opens the Studio's one new-work dialog for this thread's host and
  /// project: the thread's empty transcript and outline ask for it. Null
  /// leaves those actions without a dialog.
  final VoidCallback? onNewWork;

  /// What this thread's own `⌘N` asks for: the same dialog, behind the
  /// shell's guard against a composer that holds the keyboard (F9 decision 6).
  /// Null falls back to [onNewWork].
  final VoidCallback? onNewWorkFromKeys;
  final List<inbox.Ask> asks;
  final AnswerAsk? onAnswer;
  final DateTime? now;

  /// The pull requests this thread shipped: the review head or the failing
  /// card at the top of its conversation (F5 decision 13).
  final PullsModel? pulls;

  /// Builds the handoff review for a plan (F6 decision 8). Null leaves a
  /// planning thread's handoff without the review it ends in.
  final HandoffBuilder? handoffFor;

  /// Builds a planning thread's plan handoff (external agents plan 5, task 7).
  /// Null leaves the header's control faint, saying the host has no factory.
  final PlanHandoffBuilder? planHandoffFor;

  @override
  State<_ThreadPlace> createState() => _ThreadPlaceState();
}

class _ThreadPlaceState extends State<_ThreadPlace> {
  /// The parent's transcript: the thread's own store, and the tree a child's
  /// state is read from (agent control, decision 2).
  late final StackStore _parentStore = widget.buildStore(widget.thread);

  /// The transcript this place draws: the parent's, or the named child's.
  late final StackStore _store = switch (widget.subagent) {
    null => _parentStore,
    final id => widget.childStoreFor?.call(widget.thread, id) ?? _parentStore,
  };

  /// The child's model, built once: it holds the label, the state and the two
  /// controls its screen offers.
  late final ChildThreadModel? _child = switch (widget.subagent) {
    null => null,
    final id => widget.childThreadFor?.call(
      widget.thread,
      id,
      _parentStore,
      _store,
    ),
  };

  /// The view state this thread's screen draws: the shell's, so Back to the
  /// parent's place returns to the position, selection and draft the person
  /// left there (supervision D3). It is never disposed here for the same
  /// reason: the shell releases it.
  late final ThreadViewState _view = widget.view;

  /// The child open beside this parent (supervision D3): one at a time, so a
  /// second selection releases the first child's own store and model before
  /// the next is built.
  _SideChild? _side;

  /// The inspector this thread's tabs read, built once so a rebuild does not
  /// rebuild five models (F9 decision 4).
  late final ThreadInspector? _inspector = widget.inspectorFor?.call(
    widget.thread.host,
    widget.thread,
    widget.subagent ?? 0,
  );
  ComposerModel? _composer;
  ShareModel? _share;

  /// The handoff this thread is the source of (agent-first Studio, tasks 7-8),
  /// read once when the place opens. Its own read is what draws the band, and it
  /// keeps each composer's draft because the band is the transcript's, not a
  /// second screen's.
  SourceHandoffModel? _handoff;

  /// The plan this thread hands to the factory (external agents plan 5, task
  /// 7), built the first time its control is pressed and kept for as long as
  /// the place is. Closing either sheet loses nothing: the plan, the
  /// specification and the selection are the model's.
  PlanHandoffModel? _planHandoff;

  @override
  void initState() {
    super.initState();
    _store.start();
    // The holder owns its five models, so it starts their first read: nothing
    // else would, and Changes would draw loading forever.
    _inspector?.start();
    _composer = widget.composerFor?.call(widget.thread, _view);
    // The composer's "@" menu searches the same files this thread's inspector
    // draws, so a mention is a path the person can see and the agent can open.
    _composer?.setFiles(_inspector?.files);
    _share = widget.shareFor?.call(widget.thread.host, widget.thread.id);
    // The handoff this thread is the source of: read once here, and its answer
    // is what the transcript's band draws. A thread nothing was handed off from
    // reads an empty view, which draws no band at all.
    _handoff = widget.sourceHandoffFor?.call(widget.thread.host, widget.thread);
    _handoff?.addListener(_handoffChanged);
    unawaited(_handoff?.start());
    // A thread opened while its agent is mid-turn offers Steer and Stop from
    // the first frame, from the fleet's own report of the agent.
    _composer?.setRunning(_turnRunning);
    // The composer's chip names the session's own access, which only a read
    // reports: the first frame draws the composer's default until it lands.
    final composer = _composer;
    if (composer != null) unawaited(composer.refreshAccess());
    // A child the person had open beside this parent, restored by the shell
    // when Back returns from the child's own page (supervision D3): one
    // selected child, lazily obtained, and never the routed page's own.
    final side = widget.sideChild;
    if (side != null && widget.subagent == null) _side = _buildSide(side);
  }

  @override
  void didUpdateWidget(_ThreadPlace old) {
    super.didUpdateWidget(old);
    // The fleet's report of the agent is the session's own state: a turn that
    // ended (ready, idle or failed) confirms a requested stop, and one that is
    // running, or parked on a person, keeps Steer and Stop.
    if (old.thread.status != widget.thread.status) {
      _composer?.setRunning(_turnRunning);
      // The chip is read again at a turn boundary: the mode a session commits
      // is announced as it happens, but the Studio's one place to re-read it
      // without a subscription is here, so a chip can be stale until the turn
      // ends (best-effort, per the plan's non-goal on switching mode).
      final composer = _composer;
      if (composer != null) unawaited(composer.refreshAccess());
    }
  }

  /// Whether the thread's agent is mid-turn, as the fleet reports it. A
  /// pending request means the turn is parked on a person, not finished.
  bool get _turnRunning =>
      widget.thread.status == model.ThreadStatus.running ||
      widget.thread.status == model.ThreadStatus.needsYou;

  /// The handoff's own read answered: its band is drawn from the view state the
  /// transcript already reads, so switching density or scrolling keeps it.
  void _handoffChanged() {
    final handoff = _handoff;
    if (!mounted || handoff == null) return;
    setState(() => _view.handoff = handoff.handoff);
  }

  /// Deletes this conversation, then leaves for its project (agent control,
  /// decision 5).
  ///
  /// The delete is the bridge's, so a failure is thrown back to the screen that
  /// asked, which shows the bridge's own words. A success is not undone by the
  /// fleet: the thread is dropped from it before the next index read, and the
  /// shell says so where the person lands.
  Future<void> _deleteConversation() async {
    final delete = widget.deleteSessionFor;
    if (delete == null) return;
    await delete(widget.thread.host, widget.thread.id);
    widget.onSessionDeleted?.call(widget.thread.host, widget.thread.id);
    widget.onOpen?.call(
      Place(
        PlaceKind.project,
        host: widget.thread.host,
        id: widget.thread.project,
      ),
    );
    widget.onNotice?.call('Conversation deleted');
  }

  @override
  void dispose() {
    // The inspector's tab models and its state outlive no thread: they are
    // released before the store the screen was reading.
    _inspector?.dispose?.call();
    // The child beside the parent listens to the parent's store, so it is
    // released before the stores it reads (supervision D3). Its own store
    // stops following and is disposed; the parent's is borrowed, never
    // disposed here.
    _releaseSide();
    // The child's model listens to the parent's store, so it is released
    // before the stores it reads.
    _child?.dispose();
    _store
      ..stop()
      ..dispose();
    if (!identical(_parentStore, _store)) {
      _parentStore
        ..stop()
        ..dispose();
    }
    // The view state is the shell's, which releases it: the parent's place
    // must find it when Back returns (supervision D3).
    _composer?.dispose();
    _share?.dispose();
    _planHandoff?.dispose();
    _handoff?.removeListener(_handoffChanged);
    _handoff?.dispose();
    super.dispose();
  }

  /// Builds the one child open beside this parent: its borrowed store, its
  /// model and its own view state. Null when the host builds no child model,
  /// which is a place that offers no child to open in the first place.
  ///
  /// The child's view is its own: it starts at the parent's density, and its
  /// cursor, folds and following belong to this child alone (supervision D3).
  _SideChild? _buildSide(int id) {
    final buildModel = widget.childThreadFor;
    if (buildModel == null) return null;
    final thread = widget.thread;
    final owned = widget.childStoreFor?.call(thread, id);
    final store = owned ?? _parentStore;
    final view = ThreadViewState()..density = _view.density;
    final model = buildModel(thread, id, _parentStore, store);
    // A child's own store follows the child's own stream; the parent's is
    // already started, and starting it again opens nothing.
    owned?.start();
    return _SideChild(
      key: '${thread.host}/${thread.id}/$id',
      id: id,
      store: store,
      model: model,
      view: view,
      ownsStore: owned != null,
    );
  }

  /// Releases the child beside the parent: its model stops listening to the
  /// parent's tree, and its own store stops following and is disposed. A
  /// switch, a close and navigation all come here, and a late answer for the
  /// child before it can never draw on this screen: the disposed store drops
  /// it and the model's listener is gone (supervision D3).
  void _releaseSide() {
    _side?.release();
    _side = null;
  }

  /// Closes the child beside the parent: the person asked for the parent's
  /// conversation alone, or pressed Escape. The shell forgets the selection,
  /// so a later Back does not reopen it.
  void _closeSide() {
    if (_side == null) return;
    setState(_releaseSide);
    widget.onSideChild?.call(null);
  }

  /// Opens one child beside the parent (supervision D3): a roster row and a
  /// row that started a child both come here. One child at a time — an A→B
  /// switch releases A's own store and model first — and the shell remembers
  /// the selection, so Back from the child's own page restores it.
  ///
  /// Below the medium width there is no column for a child: it is one sheet,
  /// and the parent's conversation stays the one screen.
  Future<void> _openSubagent(int id) async {
    if (widget.subagent != null) return;
    if (MediaQuery.sizeOf(context).width < Layout.medium) {
      await _openSubagentSheet(id);
      return;
    }
    setState(() {
      _releaseSide();
      _side = _buildSide(id);
    });
    if (_side != null) widget.onSideChild?.call(id);
  }

  /// The child as one sheet, below the medium width (supervision D3): the
  /// sheet is the only place a child is drawn, so two are never open, and
  /// everything the child owns is released when the sheet closes.
  Future<void> _openSubagentSheet(int id) async {
    final side = _buildSide(id);
    if (side == null) return;
    try {
      await Sheet.show<void>(
        context,
        Sheet(
          title: 'Subagent',
          child: SizedBox(
            width: Layout.inspector,
            height: Layout.inspector,
            child: Builder(
              builder: (sheetContext) => _sidePanel(
                side,
                onExpand: () => _expandSide(side, sheetContext),
              ),
            ),
          ),
        ),
      );
    } finally {
      side.release();
    }
  }

  /// Expands the child to its own routed page with the parent's breadcrumb
  /// (supervision D3): `Place.withSubagent` is that page, and a sheet the
  /// child was read in is closed first so the child it expanded is not left
  /// covered by itself.
  void _expandSide(_SideChild side, [BuildContext? sheetContext]) {
    if (sheetContext != null && Navigator.of(sheetContext).canPop()) {
      Navigator.of(sheetContext).maybePop();
    }
    widget.onOpen?.call(
      Place.withSubagent(
        host: widget.thread.host,
        id: widget.thread.id,
        subagent: side.id,
      ),
    );
  }

  /// The child panel beside the parent: its own plan, its own messages and
  /// its two controls, `Expand` opening the routed page and `Close` giving
  /// the parent's conversation the whole window back (supervision D3).
  Widget _sidePanel(
    _SideChild side, {
    VoidCallback? onExpand,
    VoidCallback? onClose,
  }) => ChildPanel(
    key: ValueKey('child-panel/${side.key}'),
    child: side.model,
    thread: widget.thread,
    view: side.view,
    now: widget.now,
    onExpand: onExpand,
    onClose: onClose,
  );

  /// The plan handoff this thread collects, built on its first press: a thread
  /// that is not planning never builds one, so no diff is read for it.
  PlanHandoffModel? get _plan {
    if (!widget.thread.planning) return null;
    return _planHandoff ??= widget.planHandoffFor?.call(
      widget.thread.host,
      widget.thread,
      () => finalAnswerOf(_store),
    );
  }

  /// Hands the plan this thread wrote to the factory: the sheet collects it,
  /// freezes it, and opens the review of what was frozen. The item the handoff
  /// created is opened, and this thread stays as it is — it can be handed off
  /// again.
  Future<void> _handToFactory(BuildContext context) async {
    final plan = _plan;
    final handoff = widget.handoffFor;
    if (plan == null || handoff == null) return;
    final item = await showPlanHandoffSheet(
      context,
      plan,
      host: widget.thread.host,
      review: (snapshot) =>
          reviewForPlan(handoff, widget.thread, plan, snapshot),
    );
    if (item == null || !context.mounted) return;
    widget.onOpen?.call(
      Place(PlaceKind.thread, host: widget.thread.host, id: item),
    );
  }

  @override
  Widget build(BuildContext context) {
    final composer = _composer;
    return ThreadScreen(
      thread: widget.thread,
      store: _store,
      view: _view,
      asks: widget.asks,
      onAnswer: widget.onAnswer,
      now: widget.now,
      // The child this screen shows, when the place names one (agent control,
      // decision 1): its breadcrumb, its state and its controls read the
      // parent's tree, and Back returns to the place that started it.
      child: _child,
      parentTitle: widget.thread.title,
      onBack: _child == null
          ? null
          : () => widget.onOpen?.call(
              Place(
                PlaceKind.thread,
                host: widget.thread.host,
                id: widget.thread.id,
              ),
            ),
      onOpenSubagent: widget.childThreadFor == null
          ? null
          : (subagentId) => unawaited(_openSubagent(subagentId)),
      // The child open beside the parent (supervision D3): its own plan,
      // messages and controls in the column beside the conversation, with
      // Expand opening its own routed page. Below the medium width the host
      // gives it the sheet instead, so no column is drawn there.
      side: _side == null
          ? null
          : _sidePanel(
              _side!,
              onExpand: widget.onOpen == null
                  ? null
                  : () => _expandSide(_side!),
              onClose: _closeSide,
            ),
      onCloseSubagent: _side == null ? null : _closeSide,
      // The hold the bridge reports, and the person's own toggle (agent
      // control, decision 6).
      held: widget.held,
      holdBy: widget.holdBy,
      onHold: widget.onHold,
      // Deleting is the shell's: it deletes on the host, drops the thread from
      // the fleet, and leaves for the project (agent control, decision 5).
      onDelete: widget.deleteSessionFor == null ? null : _deleteConversation,
      pull: _pull,
      pullActions: _pullActions(context),
      onMerge: _mergeFor(context),
      onSendBack: _pull == null || widget.pulls == null
          ? null
          : () => _sendBack(context),
      onNewWork: widget.onNewWork,
      onNewWorkFromKeys: widget.onNewWorkFromKeys,
      // The panel beside the transcript, when a host built one (F9
      // decision 4). Null leaves the screen as it was before F9.
      inspector: _inspector?.state,
      inspectorBody: _inspector?.body,
      // Share mints this thread's status link on the host's client. Null
      // leaves the header's Share disabled (F7 decision 7).
      onShare: _share == null
          ? null
          : () => unawaited(showShareSheet(context, _share!)),
      // Stop ends the turn through the composer's own route. Hold is not
      // passed: no bridge route holds an agent, so the header would offer an
      // item that cannot work (f9-parity.md decision 2).
      onStop: _composer == null ? null : () => unawaited(_composer!.stop()),
      // The plan's handoff (external agents plan 5, task 7). Null on a host
      // with no factory, which the header's control says rather than hiding;
      // the screen computes the other reasons from the thread and its
      // transcript.
      onHandToFactory: widget.planHandoffFor == null
          ? null
          : () => unawaited(_handToFactory(context)),
      // The handoff's own links: the coordinated task it opened, one
      // assignment's thread, and the scoped retry a failed row offers. Null
      // leaves each out rather than drawing one that goes nowhere.
      onOpenHandoff: widget.onOpen,
      onOpenAssignment: widget.onOpen,
      onRetryAssignment: _handoff == null
          ? null
          : (id) => _handoff!.retryAssignment(id),
      composer: composer == null
          ? null
          : ThreadComposer(
              model: composer,
              view: _view,
              // A draft a drain kept or queued names its host, and the receipt
              // opens that host's own update (durable restart, plan 6 task 3).
              // Null on a build with nowhere to send the link.
              onOpenHost: widget.onOpen,
            ),
    );
  }

  /// The pull request this thread shipped, when it shipped one: the newest, so
  /// a reopened pull request is the one at the head.
  PullView? get _pull => widget.pulls?.forThread(widget.thread).firstOrNull;

  /// The failing card's actions: the one click, the caret and the rest.
  PrActions? _pullActions(BuildContext context) {
    final pull = _pull;
    final pulls = widget.pulls;
    if (pull == null || pulls == null) return null;
    return pullCardActions(context, pull: pull, model: pulls);
  }

  /// Merges the pull request, after the confirmation that names it.
  ///
  /// A factory item's merge is not offered: it needs the reviewed identity a
  /// pull record does not carry (F6). The review head draws it disabled.
  VoidCallback? _mergeFor(BuildContext context) {
    final pull = _pull;
    final pulls = widget.pulls;
    if (pull == null || pulls == null || pull.fromFactoryItem) return null;
    return () => unawaited(confirmMerge(context, pull: pull, model: pulls));
  }

  /// Sends the pull request back to this thread's own agent (decision 13).
  Future<void> _sendBack(BuildContext context) {
    final pull = _pull;
    final pulls = widget.pulls;
    if (pull == null || pulls == null) return Future.value();
    return sendBackToAgent(context, pull: pull, model: pulls);
  }
}

/// What the shell hands the place it draws: its one way of leaving, which
/// asks the unsaved-edit guard first, and the guard itself, so a place that
/// edits watches the models it holds while it is mounted.
class PlaceNavigation {
  const PlaceNavigation({required this.go, required this.unsaved, this.host});

  /// Opens a place, after asking about an unsaved edit when there is one.
  final void Function(Place place) go;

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

/// Marshal's destination, mounted for one host (agent-first Studio, task 5).
///
/// It owns the host's [MarshalModel] and the session the open task's
/// transcript and composer read: the same [StackStore] and [ComposerModel] a
/// thread place builds, so Marshal talks to its conversation with the thread's
/// transcript and the thread's composer rather than a second pair of them.
class _MarshalRegion extends StatefulWidget {
  const _MarshalRegion({
    super.key,
    required this.host,
    required this.taskId,
    required this.draft,
    required this.build,
    required this.navigation,
    this.supervisorFor,
    this.threadStore,
    this.composerFor,
    this.childStoreFor,
    this.childThreadFor,
    this.about,
    this.reference,
    this.canApprove,
    this.now,
    this.more,
    this.inbox,
    this.factory,
    this.pulls,
    this.audit = const [],
    this.identityOf,
    this.onDiscuss,
    this.onApproveProposal,
    this.panelMemory,
  });

  final String host;

  /// The task the link names, or null for the host's last one.
  final String? taskId;

  /// The draft New opened and the link named, or null.
  final String? draft;

  /// The text the composer starts with, when the place was opened with one:
  /// the Floor's *Ask Marshal* asks about an item, and puts the item in the
  /// box (factory-manager design D10). Null is an ordinary open.
  final String? about;

  /// The typed reference *Ask Marshal* or *Discuss with Marshal* attaches
  /// with that text (supervisor design D3). It is checked against the open
  /// task's scope, or the draft's picked targets: a compatible conversation
  /// receives it, and an incompatible scope opens a new draft on this daemon
  /// and leaves the previous draft intact.
  final MarshalReference? reference;

  final MarshalModel Function(String host) build;

  /// Whether this session may approve work in one project's factory: the
  /// project's Marshal access `approveAndQueue` (design D4). Null leaves the
  /// bridge the authority.
  final Future<bool> Function(String host, String projectRoot)? canApprove;

  /// Builds the scoped supervisor over the host's model (supervisor design
  /// D1-D2). Null leaves the panel on what the conversation alone read.
  final MarshalSupervisor Function(MarshalModel model)? supervisorFor;

  /// Further already-authorized references the screen read from other
  /// sources: the host's pending intake submissions and the pull requests'
  /// checks (supervisor design D3). Null offers only the model's own.
  final List<MarshalReference> Function()? more;

  /// The fleet's asks, which own an exact answer in the Overview.
  final InboxModel? inbox;

  /// The work items, for their priority and PR evidence in the Work view.
  final FactoryStore? factory;

  /// The pull requests, for their observations in the Activity view.
  final PullsModel? pulls;

  /// Each host's accessible who-did-what audit records the last read
  /// answered, for the Activity view.
  final List<MarshalAuditSource> audit;

  /// Reads which daemon one host alias reaches.
  final MarshalIdentityOf? identityOf;

  /// Opens Marshal about one work item (*Discuss with Marshal*).
  final void Function(MarshalWorkItem item)? onDiscuss;

  /// Confirms one reviewed proposal: opens the approval for exactly the set
  /// the review approved, never for a wider one (plan 06-proposals task 2).
  final void Function(MarshalProposal proposal, MarshalReviewedSet set)?
  onApproveProposal;

  /// The panel's tab and Activity row focus kept by the shell, so returning
  /// after a place change reopens the tab and returns focus to the row it
  /// opened from (supervisor design D1).
  final SupervisorPanelMemory? panelMemory;

  final PlaceNavigation navigation;

  /// Builds the store a task's transcript reads, as a thread place does. Null
  /// leaves the conversation area saying the bridge is not wired.
  final StackStore Function(model.ThreadRef thread)? threadStore;

  /// Builds the composer that drives the task's coordinator session.
  final ComposerModel Function(model.ThreadRef thread, ThreadViewState view)?
  composerFor;

  /// Builds one investigative child's own store, by its id. Null leaves the
  /// child reading the parent's transcript.
  final StackStore Function(model.ThreadRef thread, int subagentId)?
  childStoreFor;

  /// Builds one investigative child's model, with its label, actual state and
  /// its own labelled controls. Null leaves the child unselectable rather than
  /// drawing a panel that cannot steer it.
  final ChildThreadBuilder? childThreadFor;

  final DateTime? now;

  @override
  State<_MarshalRegion> createState() => _MarshalRegionState();
}

class _MarshalRegionState extends State<_MarshalRegion> {
  /// The host's tasks, drafts and attention result: one per mounted host, so
  /// switching places inside it keeps each view's draft.
  late final MarshalModel _model = widget.build(widget.host);

  /// The scoped supervisor over [_model], disposed with this region: its
  /// listeners follow the stores the Studio already reads, and are removed
  /// when the destination goes (supervisor design D1-D2). It is adopted again
  /// only when the shell's supervisor factory changes — same stores and host
  /// keep it, because its closures read the current lists at each derive.
  MarshalSupervisor? _supervisor;

  /// The open task's session, rebuilt when the task changes.
  StackStore? _store;
  ComposerModel? _composer;
  ThreadViewState? _view;
  String? _sessionId;

  /// The open task's thread reference, rebuilt with the session: what an
  /// investigative child builds its own store and model from.
  model.ThreadRef? _thread;

  /// The one investigative child selected from the current-task slot
  /// (supervisor design D3): its id, its own model and view and the store it
  /// owns. Null leaves the coordinator's conversation alone.
  int? _childId;
  ChildThreadModel? _childModel;
  StackStore? _childOwnedStore;
  ThreadViewState? _childView;

  /// Selects one investigative child from the current-task slot. Only the
  /// roster's drillable children reach here, and one at a time: a second
  /// selection releases the first child's own store, model and view first.
  void _openChild(int id) {
    final parent = _store;
    final thread = _thread;
    final build = widget.childThreadFor;
    if (parent == null || thread == null || build == null) return;
    if (_childId == id) return;
    _releaseChild();
    final owned = widget.childStoreFor?.call(thread, id);
    final store = owned ?? parent;
    owned?.start();
    final view = ThreadViewState()
      ..density = _view?.density ?? Density.comfortable;
    setState(() {
      _childId = id;
      _childOwnedStore = owned;
      _childView = view;
      _childModel = build(thread, id, parent, store);
    });
  }

  /// Closes the investigative child beside the coordinator's conversation.
  void _closeChild() {
    if (_childId == null) return;
    setState(_releaseChild);
  }

  /// Releases the child's own store, model and view. The parent's store is
  /// borrowed, never disposed here.
  void _releaseChild() {
    _childModel?.dispose();
    _childOwnedStore
      ?..stop()
      ..dispose();
    _childView?.dispose();
    _childId = null;
    _childModel = null;
    _childOwnedStore = null;
    _childView = null;
  }

  /// The delivered [ChildPanel] for the selected investigative child, or null
  /// when none is selected: its own plan, transcript and labelled controls,
  /// with Expand opening its routed page and Close returning to Marshal.
  Widget? _childPanel() {
    final child = _childModel;
    final thread = _thread;
    final id = _childId;
    final view = _childView;
    if (child == null || thread == null || id == null || view == null) {
      return null;
    }
    return ChildPanel(
      key: ValueKey('marshal-child/${thread.host}/${thread.id}/$id'),
      child: child,
      thread: thread,
      view: view,
      now: widget.now,
      onExpand: () => widget.navigation.go(
        Place.withSubagent(host: thread.host, id: thread.id, subagent: id),
      ),
      onClose: _closeChild,
    );
  }

  /// The conversation cards resolved for the open task's transcript
  /// (plan 08-conversation-cards task 2): each keyed to the transcript
  /// node its evidence belongs to. They are resolved again whenever the
  /// transcript or the fresh factory read moves, and a slower resolution
  /// never replaces a newer one.
  MarshalCards _cards = MarshalCards.empty;
  int _cardsSeq = 0;

  /// The transcript node each attached reference was shown beside: the node a
  /// card's *Discuss* attached it at. A reference attached with no message
  /// (Ask Marshal, the picker) is shown once at the handoff boundary.
  final _referenceNodes = <String, String>{};

  /// Resolves the conversation cards from what the app already holds: the
  /// completed `factory_submit_plans` calls the transcript carries, as
  /// lookup hints validated against the fresh authorized factory read on its
  /// owning host and the supervisor's scope. Nothing here dispatches: the
  /// result is descriptors a screen draws.
  void _resolveCards() {
    final store = _store;
    final snapshot = _supervisor?.snapshot;
    final task = _model.task;
    final seq = ++_cardsSeq;
    if (store == null || snapshot == null || task == null) {
      if (_cards.isNotEmpty) setState(() => _cards = MarshalCards.empty);
      return;
    }
    final submits = <MarshalCardSubmit>[];
    for (final node in store.nodes) {
      final tool = node.tool;
      if (tool == null) continue;
      for (final call in tool.calls ?? const <WireCall>[]) {
        final submit = MarshalCardSubmit.fromCallOutput(
          nodeId: node.id,
          callId: call.callID ?? '',
          toolName: tool.name,
          output: call.output,
          failed: call.failed ?? false,
          // The call's own answer time, not the item's last change: a receipt
          // is dated when the call answered.
          at: call.at == null
              ? null
              : DateTime.fromMillisecondsSinceEpoch(call.at!, isUtc: true),
        );
        if (submit != null) submits.add(submit);
      }
    }
    // Explicit typed references attached to this conversation, shown once at
    // the message they were attached at — or at the handoff boundary when
    // they were attached with no message.
    final references = <MarshalCardReference>[];
    for (final reference in _model.references) {
      references.add(
        MarshalCardReference(
          nodeId:
              _referenceNodes[reference.key] ??
              Transcript.handoffBoundaryNodeId,
          reference: reference,
        ),
      );
    }
    // The current handoff, shown once at the handoff boundary.
    final handoff = _model.handoff;
    final handoffs = <MarshalCardHandoff>[
      if (handoff != null)
        MarshalCardHandoff(
          nodeId: Transcript.handoffBoundaryNodeId,
          handoff: handoff,
        ),
    ];
    // Verified submission links: a typed submission reference resolved to the
    // proven daemon from the snapshot's own scope entries.
    final links = _linkedSubmissions(snapshot.scope);
    final factory = widget.factory;
    final fresh = factory?.items() ?? const [];
    unawaited(
      buildMarshalCards(
        taskId: task.id,
        scope: snapshot.scope,
        fresh: fresh,
        identityOf: widget.identityOf,
        references: references,
        handoffs: handoffs,
        submits: submits,
        links: links,
        observedAt: widget.now,
      ).then(
        (cards) {
          if (!mounted || seq != _cardsSeq) return;
          setState(() => _cards = cards);
        },
        onError: (Object _) {
          if (!mounted || seq != _cardsSeq) return;
          setState(() => _cards = MarshalCards.empty);
        },
      ),
    );
  }

  /// The accessory drawn above one transcript row: the cards resolved for
  /// that original transcript evidence, or null when it has none.
  Widget? _accessoryFor(String nodeId) {
    final cards = _cards.cardsAt(nodeId);
    if (cards.isEmpty) return null;
    return ConversationCards(
      cards: cards,
      now: widget.now,
      onOpen: widget.navigation.go,
      onDiscuss: _discussCard,
    );
  }

  /// The submissions this conversation attached explicitly: a typed identity
  /// resolved to the proven daemon from the snapshot's scope entries.
  Iterable<MarshalSubmissionLink> _linkedSubmissions(MarshalScope scope) sync* {
    for (final reference in _model.references) {
      if (reference.kind != MarshalReferenceKind.submission) continue;
      final projectId = reference.projectId.trim();
      final id = reference.resourceId.trim();
      if (projectId.isEmpty || id.isEmpty) continue;
      final host = reference.host.trim();
      for (final entry in scope.entries) {
        if (entry.projectId != projectId) continue;
        if (host.isNotEmpty && entry.host != host) continue;
        yield MarshalSubmissionLink(
          instance: entry.instance,
          projectId: projectId,
          id: id,
        );
        break;
      }
    }
  }

  /// Adds one card as a removable reference to the coordinator's draft, and
  /// sends nothing: the same route the panel's *Discuss with Marshal* uses.
  void _discussCard(MarshalCard card) {
    final reference = _referenceOfCard(card);
    if (reference == null || !reference.isValid) return;
    if (_model.attachReference(reference)) {
      if (card.key.nodeId.isNotEmpty) {
        _referenceNodes[reference.key] = card.key.nodeId;
      }
      setState(() {});
      // The reference is shown once at the message it was attached at: the
      // mesh is resolved again from the evidence now attached.
      _resolveCards();
    }
  }

  /// The typed reference one card names, built from the identities the card
  /// validated against the store: never from the call's own link.
  MarshalReference? _referenceOfCard(MarshalCard card) {
    final host = card.host.trim().isEmpty ? widget.host : card.host.trim();
    final projectId = card.projectId.trim();
    if (projectId.isEmpty) return null;
    switch (card.kind) {
      case MarshalCardKind.submission:
        if (card.submissionId.trim().isEmpty) return null;
        return MarshalReference(
          kind: MarshalReferenceKind.submission,
          host: host,
          projectId: projectId,
          resourceId: card.submissionId,
          name: card.title,
        );
      case MarshalCardKind.pull:
        if (card.pullId.trim().isEmpty) return null;
        return MarshalReference(
          kind: MarshalReferenceKind.pullRequest,
          host: host,
          projectId: projectId,
          resourceId: card.pullId,
          name: card.title,
        );
      case MarshalCardKind.worker:
        if (card.workerSession.trim().isEmpty) return null;
        return MarshalReference(
          kind: MarshalReferenceKind.workerSession,
          host: host,
          projectId: projectId,
          resourceId: card.workerSession,
          name: card.title,
        );
      case MarshalCardKind.blocker:
      case MarshalCardKind.work:
        if (card.itemId.trim().isEmpty) return null;
        return MarshalReference(
          kind: MarshalReferenceKind.item,
          host: host,
          projectId: projectId,
          resourceId: card.itemId,
          name: card.title,
        );
    }
  }

  /// A session replaced during a build, released once the frame is done: a
  /// store is never disposed while a row it built may still be listening.
  void Function()? _releaseAfterFrame;

  @override
  void initState() {
    super.initState();
    _follow();
    _adoptSupervisor();
    _applyAbout();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _resolveCards();
    });
  }

  void _adoptSupervisor() {
    _supervisor = widget.supervisorFor?.call(_model);
    _supervisor?.addListener(_supervisorMoved);
    _supervisor?.start();
  }

  /// The supervisor's snapshot moved: the cards are resolved again from the
  /// fresh authorized read and the scope it now holds.
  void _supervisorMoved() {
    if (mounted) _resolveCards();
  }

  @override
  void didUpdateWidget(_MarshalRegion old) {
    super.didUpdateWidget(old);
    if (old.supervisorFor != widget.supervisorFor) {
      _supervisor?.removeListener(_supervisorMoved);
      _supervisor?.dispose();
      _adoptSupervisor();
      _resolveCards();
    }
    if (old.taskId != widget.taskId || old.draft != widget.draft) _follow();
    if (old.about != widget.about ||
        old.reference != widget.reference ||
        old.taskId != widget.taskId ||
        old.draft != widget.draft) {
      _applyAbout();
    }
    if (old.factory != widget.factory) _resolveCards();
  }

  /// Puts the text and the typed reference the place was opened with in the
  /// composer it names, with the cursor after it, and sends nothing
  /// (factory-manager design D10, supervisor design D3): a person's question
  /// is the first turn Marshal sees, not this.
  void _applyAbout() {
    final about = widget.about;
    final reference = widget.reference;
    if ((about == null || about.isEmpty) && reference == null) return;
    if (widget.draft != null) {
      _applyAboutNow();
      return;
    }
    final id = widget.taskId;
    if (id == null || _model.task?.id == id) {
      _applyAboutNow();
      return;
    }
    // A task's recorded scope decides whether the reference is compatible,
    // so it is checked once the task itself has loaded.
    unawaited(_whenTask(id));
  }

  Future<void> _whenTask(String id) async {
    if (_model.task?.id != id) await _model.open(taskId: id);
    if (!mounted || widget.taskId != id) return;
    _applyAboutNow();
  }

  void _applyAboutNow() {
    final about = widget.about;
    final reference = widget.reference;
    if ((about == null || about.isEmpty) && reference == null) return;
    // A reference without a canonical project id is malformed: the attach is
    // refused, and the text still opens the conversation without a chip.
    if (reference != null &&
        reference.isValid &&
        !_model.allowsReference(reference)) {
      _newDraftFor(reference, about);
      return;
    }
    if (about != null && about.isNotEmpty) {
      _model.prefillComposer(
        text: about,
        taskId: widget.taskId,
        draft: widget.draft,
      );
    }
    if (reference != null && reference.isValid) {
      _model.attachReference(reference);
    }
  }

  /// A reference the open task's recorded scope does not allow: a new draft
  /// is offered on this daemon, carrying the reference's target, and the
  /// previous conversation's text and chips stay exactly as they were.
  ///
  /// The target is named by its canonical project id, and its display name
  /// comes from the catalogue when the fleet already listed it — never the
  /// reference's own name, which is an item's or pull request's title.
  void _newDraftFor(MarshalReference reference, String? about) {
    final host = reference.host.trim().isEmpty
        ? widget.host
        : reference.host.trim();
    final draft = _model.newDraft();
    if (reference.kind != MarshalReferenceKind.host &&
        reference.projectId.isNotEmpty) {
      _model.retainTargets([
        MarshalTarget(
          host: host == widget.host ? '' : host,
          projectId: reference.projectId,
          projectName: _projectNameFor(host, reference.projectId),
        ),
      ]);
    }
    _model.open(draft: draft);
    if (about != null && about.isNotEmpty) {
      _model.prefillComposer(text: about, draft: draft);
    }
    _model.attachReference(reference);
    widget.navigation.go(Place.marshalDraft(draft, host: host));
  }

  /// What the fleet's catalogue calls [projectId] on [host], or empty when
  /// it names none: the target then shows its canonical id rather than an
  /// unrelated title.
  String _projectNameFor(String host, String projectId) {
    for (final target in _model.availableTargets) {
      final owner = target.host.trim().isEmpty
          ? widget.host
          : target.host.trim();
      if (owner != host || target.projectId != projectId) continue;
      return target.projectName;
    }
    return '';
  }

  @override
  void dispose() {
    _supervisor?.removeListener(_supervisorMoved);
    _supervisor?.dispose();
    _releaseChild();
    _releaseSession();
    _model.dispose();
    super.dispose();
  }

  /// Follows the place: opens the task or draft it names, or the task this
  /// host last held when it names none.
  void _follow() {
    final draft = widget.draft;
    if (draft != null) {
      if (_model.draftId != draft) unawaited(_model.open(draft: draft));
      return;
    }
    if (widget.taskId != null && _model.task?.id == widget.taskId) return;
    unawaited(_model.open(taskId: widget.taskId));
  }

  /// The session the open task's transcript and composer read.
  ///
  /// It is the thread's: a [StackStore] over the coordinator session, and a
  /// [ComposerModel] on the same session. Rebuilding one is what a task switch
  /// costs, and the previous one is released after the frame rather than
  /// during it.
  void _session() {
    final task = _model.task;
    final id = task?.sessionId;
    if (id == _sessionId) return;
    _releaseAfterFrame?.call();
    _releaseAfterFrame = null;
    // Another task never inherits the child selected in the one it replaced.
    _releaseChild();
    final previousStore = _store;
    final previousComposer = _composer;
    _store = null;
    _composer = null;
    _view = null;
    _sessionId = id;
    _thread = null;
    final current = task;
    if (current != null) {
      _view = _model.viewFor(MarshalModel.viewKeyForTask(current.id));
      final thread = model.ThreadRef(
        host: widget.host,
        id: current.sessionId,
        project: '',
        title: current.name,
        kind: model.ThreadKind.agent,
        status: model.ThreadStatus.idle,
        headline: '',
        lastActive: current.updatedAt,
      );
      _thread = thread;
      final buildStore = widget.threadStore;
      final store = buildStore?.call(thread);
      if (store != null) {
        _store = store;
        // The coordinator's last message is the Work view's preview, so a
        // message that arrives redraws the destination (plan 06-proposals
        // task 1 step 10).
        store.addListener(_transcriptChanged);
        // A build must not start a stream. Starting one here is a side effect
        // during the frame, and a stream that answers before the frame ends
        // notifies listeners of the widgets this build is replacing. The new
        // store begins on the next frame, once that build is done.
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (mounted && identical(_store, store)) store.start();
        });
      }
      final composerFor = widget.composerFor;
      final view = _view;
      if (composerFor != null && view != null) {
        _composer = composerFor(thread, view);
      }
    }
    if (previousStore == null && previousComposer == null) return;
    _releaseAfterFrame = () {
      previousStore
        ?..removeListener(_transcriptChanged)
        ..stop()
        ..dispose();
      previousComposer?.dispose();
      _releaseAfterFrame = null;
    };
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final release = _releaseAfterFrame;
      _releaseAfterFrame = null;
      release?.call();
    });
  }

  void _transcriptChanged() {
    if (!mounted) return;
    setState(() {});
    _resolveCards();
  }

  /// The coordinator's own last message for the open task, when it wrote one:
  /// discussion material for the Work view, never an actionable proposal
  /// (supervisor design D3; plan 06-proposals task 1 step 10).
  MarshalProposalPreview? _proposalPreview() {
    final store = _store;
    if (store == null) return null;
    var text = '';
    for (final node in store.nodes) {
      final message = node.message;
      if (message == null) continue;
      if (message.role.trim().toLowerCase() != 'assistant') continue;
      final content = message.content.trim();
      if (content.isNotEmpty) text = content;
    }
    if (text.isEmpty) return null;
    return MarshalProposalPreview(
      host: widget.host,
      text: text,
      note:
          'The coordinator wrote this in its conversation and has not '
          'submitted it as drafts, so this is discussion material only: '
          'nothing here can be approved.',
    );
  }

  void _releaseSession() {
    _store
      ?..removeListener(_transcriptChanged)
      ..stop()
      ..dispose();
    _store = null;
    _composer?.dispose();
    _composer = null;
    _view = null;
    _sessionId = null;
  }

  /// The destination's data state, in §7's vocabulary. A read this build could
  /// not refresh is stale rather than failed: the last answer is still what the
  /// screen shows, marked with its age.
  ///
  /// A task or draft keeps its conversation area when an auxiliary read —
  /// the attention result, the assignments or the permissions — fails: the
  /// failure is said in the panel or header, and the transcript and draft
  /// stay readable and usable.
  StateKind? get _stateKind {
    final kind = switch (_model.status) {
      MarshalStatus.loading => StateKind.loading,
      MarshalStatus.empty => StateKind.empty,
      MarshalStatus.unauthorized => StateKind.unauthorized,
      MarshalStatus.unavailable => StateKind.unavailable,
      MarshalStatus.error => StateKind.error,
      MarshalStatus.ready => null,
    };
    if (_model.task != null || _model.draftId != null) {
      if (kind == StateKind.error ||
          kind == StateKind.unavailable ||
          kind == StateKind.unauthorized) {
        return null;
      }
    }
    return kind;
  }

  @override
  Widget build(BuildContext context) {
    _session();
    final store = _store;
    final view = _view;
    final composer = _composer;
    final overview = store == null
        ? null
        : SessionOverview.fromStack(
            store,
            thread: _thread,
            historical: _model.task?.state == MarshalTaskState.stopped,
          );
    final pending =
        _model.read?.entries
            .where((entry) => entry.kind == MarshalEntryKind.ask)
            .length ??
        0;
    final connection = switch (store?.status) {
      null => null,
      StackStatus.ready => null,
      StackStatus.loading => 'Connecting to the session…',
      StackStatus.error =>
        store?.failure ?? 'The connection to the session was lost.',
      StackStatus.unsupported => null,
      StackStatus.gone => null,
    };
    return AnimatedBuilder(
      animation: _model,
      builder: (context, _) => MarshalPlace(
        model: _model,
        host: widget.host,
        state: _stateKind,
        now: widget.now,
        more: widget.more,
        preview: _proposalPreview(),
        overview: overview,
        pending: pending,
        connection: connection,
        session: store == null ? null : (store.sessionId, store.subagentId),
        // The thread's transcript, when the shell may build one; the screen
        // says which state it is in when it may not.
        transcript: store == null || view == null
            ? null
            : Transcript(
                store: store,
                view: view,
                now: widget.now,
                // The cards resolved for the transcript's own evidence:
                // drawn above the row they were attached to, never moved
                // to a parent message or inferred from time proximity.
                accessory: _accessoryFor,
              ),
        composer: composer == null || view == null
            ? null
            : ThreadComposer(
                model: composer,
                view: view,
                // The receipt names the host the task's composer posts to, and
                // opens that host's update (durable restart, plan 6 task 3).
                onOpenHost: widget.navigation.go,
                // The reference slot: visible removable chips and the exact
                // bounded block a send carries, cleared only after it is
                // acknowledged.
                referenceSlot: MarshalReferenceBar(
                  model: _model,
                  more: widget.more,
                ),
                referenceBlock: () => _model.referencePreview,
                onReferenceSent: _model.clearReferences,
              ),
        onOpen: widget.navigation.go,
        onRetry: () {
          unawaited(_model.refresh());
          unawaited(_supervisor?.refresh());
        },
        // The task's own Stop, distinct from the composer's turn Stop: it stops
        // at the scope the task names and shows pending until the daemon answers.
        onStop: _model.canStop ? () => unawaited(_model.stopTask()) : null,
        stopping: _model.stopping,
        supervisor: _supervisor,
        inbox: widget.inbox,
        // The reserved current-task slot: the open task's own plan and
        // investigative agents from its already-authorized transcript, never
        // an invented task. Selecting a drillable child opens the delivered
        // child panel beside the coordinator's conversation (supervisor D3).
        current: store == null
            ? null
            : SupervisorCurrentTask(
                store: store,
                task: _model.task,
                onOpenChild: widget.childThreadFor == null ? null : _openChild,
              ),
        factory: widget.factory,
        pulls: widget.pulls,
        audit: widget.audit,
        identityOf: widget.identityOf,
        onDiscuss: widget.onDiscuss,
        onApproveProposal: widget.onApproveProposal,
        canApprove: widget.canApprove,
        blockerDetail: _blockerDetail,
        workerDetail: _workerDetail,
        panelMemory: widget.panelMemory,
        child: _childPanel(),
      ),
    );
  }

  /// One blocked item's detail, presented through the panel's Work route
  /// (plan 08-conversation-cards task 2): the same [BlockerDetail] the
  /// blocker route draws, keyed to the item and the work it reads.
  Widget _blockerDetail(
    BuildContext context,
    MarshalWork work,
    MarshalWorkItem item,
  ) => BlockerDetail(
    blocker: buildMarshalBlocker(
      work: work,
      item: item,
      pulls: widget.pulls?.views ?? const [],
      factory: widget.factory,
      host: widget.host,
      now: widget.now,
    ),
    onDiscuss: widget.onDiscuss == null ? null : () => widget.onDiscuss!(item),
  );

  /// One item's worker detail, presented through the same route: the
  /// read-only [WorkerDetail] keyed to the worker the item names. Opening
  /// it never sends worker input, and it reads the stored transcript where
  /// no live store is wired.
  Widget _workerDetail(
    BuildContext context,
    MarshalWork work,
    MarshalWorkItem item,
  ) {
    final worker = item.worker;
    if (worker == null) return const SizedBox.shrink();
    final alias = item.host.trim().isEmpty ? widget.host : item.host.trim();
    return WorkerDetail(
      worker: MarshalWorkerRef(
        host: alias,
        agentId: worker.agentId,
        sessionId: worker.sessionId,
        role: worker.role,
        itemId: item.id,
        itemTitle: item.title,
        projectRoot: item.projectRoot,
        availability: _workerAvailability(item, worker),
        stale: worker.stale,
      ),
      factory: widget.factory,
      now: widget.now,
      onOpenConversation: (worker) => widget.navigation.go(
        Place(PlaceKind.thread, host: worker.host, id: worker.conversationId),
      ),
      onDiscuss: widget.onDiscuss == null
          ? null
          : (worker) => widget.onDiscuss!(item),
    );
  }

  /// Where a worker's transcript can be read now, from the item's own
  /// evidence rather than treating "not parked" as running: durable completion
  /// says it finished, a failed stop state says it failed, and a parked or
  /// stale worker is never live.
  MarshalWorkerAvailability _workerAvailability(
    MarshalWorkItem item,
    MarshalWorkWorker worker,
  ) {
    final stop = (item.completion?.stopState ?? '').trim().toLowerCase();
    if (stop == 'failed') return MarshalWorkerAvailability.failed;
    if (item.completed ||
        item.readiness == MarshalReadiness.completed ||
        item.state == 'closed') {
      return MarshalWorkerAvailability.finished;
    }
    if (worker.parked) return MarshalWorkerAvailability.parked;
    if (!worker.stale && item.readiness == MarshalReadiness.workerStarted) {
      return MarshalWorkerAvailability.live;
    }
    return MarshalWorkerAvailability.unknown;
  }
}

/// One work item's place: the item as the factory store holds it, with the
/// asks it waits on and the pull requests it reached.
///
/// The place keeps the item current — the store polls — so a stage, an ask and
/// a card move without the person leaving the thread.
class _WorkItemPlace extends StatefulWidget {
  const _WorkItemPlace({
    super.key,
    required this.thread,
    required this.factory,
    this.pulls,
    this.threadStore,
    this.composerFor,
    this.now,
    this.density = Density.comfortable,
    this.onRetry,
    this.onOpenItem,
    this.readModels,
    this.onSetEdges,
    this.onOpenAudit,
    this.backlog,
    this.onDiscarded,
    this.inbox,
    this.onWorkerAsked,
    this.onPriorityChanged,
  });

  final model.ThreadRef thread;
  final FactoryStore factory;
  final PullsModel? pulls;

  /// Opens Settings' Audit section filtered to this item: what changed about
  /// it, read from the log rather than guessed (who-did-what D5, plan 3 task
  /// 3). Null leaves the action off a build that wires no log.
  final VoidCallback? onOpenAudit;

  /// Opens another work item's thread, on this host: what a need and a merge
  /// that waits for one do (factory-queue decision 6).
  final void Function(String itemID)? onOpenItem;

  /// Builds the item's project's backlog (queue spec §6.4). Null leaves a
  /// finding as a fact, with no action that could only fail.
  final BacklogModel Function(String host, String root)? backlog;

  /// What a finished discard does next: the shell leaves the item's page for
  /// the Floor and says how many drafts went (factory-authoring 1 §4.3). The
  /// item's own widget cannot navigate — the place and the notice are the
  /// page's — so the count is handed out and the page takes it from there.
  final void Function(int count)? onDiscarded;

  /// Reads PLACEHOLDER, once, when the screen opens:
  /// what a retry may route the implementer to. Null leaves the current
  /// profile the retry's only choice (factory decision 7).
  final Future<List<ModelChoice>> Function()? readModels;

  /// Opens the edges sheet for this order (queue spec §5.1). Null leaves the
  /// action off a build that reads no queue, rather than offering a sheet that
  /// could not save.
  final VoidCallback? onSetEdges;

  /// The transcript a worker's conversation is read from, and its composer:
  /// F3's screen, embedded (F6 decision 6).
  final StackStore Function(model.ThreadRef thread)? threadStore;
  final ComposerModel Function(model.ThreadRef thread, ThreadViewState view)?
  composerFor;
  final DateTime? now;

  /// The density the item's worker transcript opens at, passed on from the
  /// Studio: what Settings' General section chose.
  final Density density;

  final VoidCallback? onRetry;

  /// The inbox, which owns the ask a worker's request is and posts its answer:
  /// the same card answers here as in Needs you, with the same sending and
  /// failure states. Null leaves the request unanswerable here rather than
  /// drawing a control that could only fail.
  final InboxModel? inbox;

  /// Asks again what the host's items are doing, after a worker's request was
  /// answered: the card leaves when the bridge stops reporting it, not before.
  final VoidCallback? onWorkerAsked;

  /// Called once the item's priority moved, so the host's queue view can be
  /// read again (factory queue priority D8).
  final VoidCallback? onPriorityChanged;

  @override
  State<_WorkItemPlace> createState() => _WorkItemPlaceState();
}

class _WorkItemPlaceState extends State<_WorkItemPlace> {
  /// The requests this item's workers are parked on, as asks a person answers
  /// here (factory reliability finding 7).
  ///
  /// The work item model already carries them from the bridge's derived
  /// status, with the role and the session an answer names; the inbox knows how
  /// to answer one, and refuses a request it cannot name a session for.
  List<WorkerAskView> _workerAsks(String host, WorkItemView view) {
    final inbox = widget.inbox;
    if (inbox == null) return const [];
    final asks = <WorkerAskView>[];
    for (final worker in view.workerAsks) {
      final ask = inbox.workerAskFor(
        host,
        worker.request,
        sessionId: worker.sessionID,
      );
      if (ask != null) asks.add((role: worker.role, ask: ask));
    }
    return asks;
  }

  /// The bridge's refusal of the last action, in its own words: a conflict is
  /// not an error the person made, and the action stays available.
  String? _error;

  /// The worker whose conversation is open in the centre, or null while the
  /// item's activity is.
  WorkItemWorker? _worker;

  /// Each worker's own screen state, by session id: the worker is a thread
  /// this page draws in its centre, so its transcript keeps the position,
  /// folds and draft the person chose there, and a different worker does not
  /// inherit them. It opens at the Studio's configured density.
  final _workerViews = <String, ThreadViewState>{};

  ThreadViewState _workerViewFor(String sessionID) =>
      _workerViews[sessionID] ??= (ThreadViewState()..density = widget.density);

  /// The host's models, for a retry's picker. Read once when the item's screen
  /// opens: the list is a property of the host, not of the item, so a poll
  /// never reads it again (factory decision 7).
  List<ModelChoice> _models = const [];

  /// The item's project's backlog, built when the screen first draws, and the
  /// root it was built for: an item never moves between projects, so it is
  /// built once.
  BacklogModel? _backlog;
  String? _backlogRoot;

  /// The backlog a finding on this item can be sent to, or null when the host
  /// wired none.
  BacklogModel? _backlogFor(String host, String root) {
    final build = widget.backlog;
    if (build == null) return null;
    if (_backlog == null || _backlogRoot != root) {
      _backlog?.dispose();
      _backlog = build(host, root);
      _backlogRoot = root;
    }
    return _backlog;
  }

  /// The last observed item state and merge batch state, so completing a merge
  /// triggers an immediate pull-request refresh rather than leaving PrCard
  /// showing the pull request as open until the next pulls poll.
  String? _lastItemState;
  String? _lastBatchState;

  @override
  void initState() {
    super.initState();
    // The list holds summaries. The item's own page reads its rounds, plan and
    // journal, so it holds the item open: the store fetches the whole record
    // and keeps it current while this page is up.
    widget.factory.open(widget.thread.host, widget.thread.id);
    _syncTrackedItem();
    widget.factory.addListener(_factoryChanged);
    widget.pulls?.addListener(_changed);
    final read = widget.readModels;
    if (read != null) {
      // The pickers are a convenience: a list that did not arrive leaves the
      // refs they hold rather than reaching the zone as an uncaught error.
      unawaited(
        read().then<void>((models) {
          if (mounted) setState(() => _models = models);
        }, onError: (Object _) {}),
      );
    }
  }

  @override
  void didUpdateWidget(_WorkItemPlace oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!identical(oldWidget.factory, widget.factory)) {
      oldWidget.factory.removeListener(_factoryChanged);
      widget.factory.addListener(_factoryChanged);
    }
    if (!identical(oldWidget.pulls, widget.pulls)) {
      oldWidget.pulls?.removeListener(_changed);
      widget.pulls?.addListener(_changed);
    }
    if (oldWidget.thread.host != widget.thread.host ||
        oldWidget.thread.id != widget.thread.id ||
        !identical(oldWidget.factory, widget.factory)) {
      oldWidget.factory.close(oldWidget.thread.host, oldWidget.thread.id);
      widget.factory.open(widget.thread.host, widget.thread.id);
      _syncTrackedItem();
    }
  }

  @override
  void dispose() {
    widget.factory.close(widget.thread.host, widget.thread.id);
    widget.factory.removeListener(_factoryChanged);
    widget.pulls?.removeListener(_changed);
    _backlog?.dispose();
    for (final view in _workerViews.values) {
      view.dispose();
    }
    _workerViews.clear();
    super.dispose();
  }

  void _syncTrackedItem() {
    final item = widget.factory.byId(widget.thread.host, widget.thread.id);
    _lastItemState = item?.state;
    _lastBatchState = item?.completion?.batch?.state;
  }

  void _factoryChanged() {
    final item = widget.factory.byId(widget.thread.host, widget.thread.id);
    final state = item?.state;
    final batchState = item?.completion?.batch?.state;
    final mergeFinished =
        (batchState == 'complete' && _lastBatchState != 'complete') ||
        (state == 'closed' && _lastItemState != 'closed');
    _lastItemState = state;
    _lastBatchState = batchState;
    if (mergeFinished) {
      unawaited(widget.pulls?.refresh(widget.thread.host));
    }
    _changed();
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final host = widget.thread.host;
    final item = widget.factory.byId(host, widget.thread.id);
    // The page reads what a summary leaves out, so it draws once the item's
    // whole record has arrived: loading until then, and the bridge's words if
    // it could not be read.
    if (item == null || !widget.factory.isFull(host, widget.thread.id)) {
      return _missing(context, host);
    }
    final pulls = widget.pulls?.forThread(widget.thread) ?? const <PullView>[];
    // The host's items go with the item, so a need's state and "Needed by" are
    // read from the items themselves rather than guessed (factory-queue
    // decision 7).
    final store = widget.factory;
    final view = WorkItemView.of(
      host,
      item,
      items: widget.factory.items(host: host),
      held: widget.factory.isHeld(host, item.id),
      hold: widget.factory.holdOf(host, item.id),
      // The bridge's derived status is what a stop card explains itself from
      // (factory-legibility D1, D3).
      status: store.statusOf(host, item.id),
    );
    final worker = _worker;
    final build = widget.threadStore;
    final usageData = store.usageOf(host, item.id);
    final usageReadAt = store.usageReadAt(host, item.id);
    final usageIsStale = store.usageIsStale(host, item.id);
    final usage = store.usageIsUnavailable(host, item.id)
        ? const FactoryUsageView.unavailable()
        : usageData == null
        ? switch (store.usageFailure(host, item.id)) {
            final failure? => FactoryUsageView.error(failure),
            null => const FactoryUsageView.loading(),
          }
        : FactoryUsageView.of(
            usageData,
            stale: usageIsStale,
            staleAge: usageIsStale && usageReadAt != null
                ? relativeAge(usageReadAt, widget.now ?? DateTime.now())
                : null,
          );
    return WorkItemScreen(
      center: worker == null || build == null
          ? null
          : _ThreadPlace(
              key: ValueKey('worker/${worker.sessionID}'),
              thread: model.ThreadRef(
                host: host,
                id: worker.sessionID,
                project: item.projectRoot,
                title: worker.words,
                kind: model.ThreadKind.agent,
                status: model.ThreadStatus.running,
                headline: '',
                lastActive: widget.now ?? DateTime.now(),
              ),
              buildStore: build,
              view: _workerViewFor(worker.sessionID),
              composerFor: widget.composerFor,
              now: widget.now,
              density: widget.density,
              pulls: widget.pulls,
            ),
      onBack: () => setState(() => _worker = null),
      onOpenWorker: (opened) => setState(() => _worker = opened),
      onSetEdges: widget.onSetEdges,
      onOpenAudit: widget.onOpenAudit,
      onProposeChange: build == null
          ? null
          : () => unawaited(_propose(context, host, view)),
      // The plan change waiting for the person (plan change review plan,
      // task 3): one card's three commands, each naming the exact proposal,
      // version and candidate the person read, so a stale one is refused and
      // the card says so in the bridge's words.
      onAuthorizePlanChange: view.planChange == null
          ? null
          : (routing, strategy) => store.authorizeRevision(
              host,
              item.id,
              proposalId: view.planChange!.id,
              proposalVersion: view.planChange!.version,
              baseRevision: view.planChange!.baseRevision,
              baseHash: view.planChange!.baseHash,
              candidateHash: view.planChange!.candidateHash,
              routing: routing,
              strategy: strategy,
            ),
      onRejectPlanChange: view.planChange == null
          ? null
          : () => store.rejectRevision(
              host,
              item.id,
              proposalId: view.planChange!.id,
              proposalVersion: view.planChange!.version,
            ),
      onWithdrawPlanChange: view.planChange == null
          ? null
          : () => store.withdrawRevision(
              host,
              item.id,
              proposalId: view.planChange!.id,
              proposalVersion: view.planChange!.version,
            ),
      // A proposal written against a revision that has moved is proposed again
      // against the revision approved now, carrying the same text: the bridge
      // refuses the old one rather than rebasing it silently.
      onReproposePlanChange: view.planChange == null
          ? null
          : () => _propose(
              context,
              host,
              view,
              proposed: view.planChange!.proposed,
            ),
      // The files this draft was built from, re-read at the refs it recorded
      // (factory-authoring 4 D2). Only a draft with a recorded source offers it,
      // which the tab decides from the item it draws.
      onRefreshSources: item.state == 'draft'
          ? () => store.refreshSources(host, item.id)
          : null,
      // A review finding can be sent to the item's project backlog (queue spec
      // §6.4). Null when the host wired no backlog: the finding stays a fact.
      onAddToBacklog: switch (_backlogFor(host, item.projectRoot)) {
        null => null,
        final backlog => (finding, index) async {
          final entry = await backlog.addFinding(
            itemID: view.id,
            itemTitle: view.title,
            // The round the review came from, so the entry's link names it
            // (queue spec §6.1).
            round: finding.round,
            index: index,
            title: finding.title,
            notes: finding.detail,
          );
          if (entry == null) {
            return (
              words: backlog.failure ?? 'The finding was not added.',
              ok: false,
            );
          }
          return (words: 'In the backlog: ${entry.title}', ok: true);
        },
      },

      item: view,
      // A worker's request is answered where the item is shown: the bridge's
      // status names each parked worker, and the inbox owns the ask (factory
      // reliability finding 7).
      workerAsks: _workerAsks(host, view),
      onAnswerWorkerAsk: widget.inbox == null
          ? null
          : (ask, action, {reply, answers}) {
              unawaited(
                widget.inbox!
                    .answer(ask, action, reply: reply, answers: answers)
                    .whenComplete(() => widget.onWorkerAsked?.call()),
              );
            },
      now: widget.now,
      pulls: pulls,
      conflict: _error ?? store.conflictOf(host, item.id),
      outcome: store.outcomeOf(host, item.id),
      usage: usage,
      onRetryUsage: () async => store.rereadUsage(host, item.id),
      onRetry: widget.onRetry,
      onOpenItem: widget.onOpenItem,
      onSetPriority: (priority) => _command(() async {
        await store.setPriority(host, item.id, priority);
        widget.onPriorityChanged?.call();
        return null;
      }),
      onDropNeed: (needID) =>
          _command(() => store.dropNeed(host, item.id, needID)),
      onApprove: () => _command(() => store.approve(host, item.id)),
      onAnswer: (answer) => _command(
        () => store.answerDecision(
          host,
          item.id,
          decisionID: view.decisionID,
          answer: answer,
        ),
      ),
      // A refused acceptance is the card's to show, in the bridge's own words and
      // with the reason the person typed still in the sheet, so it is thrown to
      // the card rather than swallowed into this screen's banner (design C5).
      onAccept: (reason) =>
          store.accept(host, item.id, view.decisionID, reason),
      // An adoption's refusal is the bridge's own answer too: it re-reads the
      // pull request, so its words belong beside the reason the person kept.
      onAdoptHead: (reason) =>
          store.adoptHead(host, item.id, view.decisionID, reason),
      // The deliberate soft-start override (blast radius design D3): the item
      // starts on the blocking need's current published head, and its ready
      // gate still waits for the need.
      onSoftStart: () => store.softStart(host, item.id),
      // A stop's refusal is the bridge's own answer too — the worker is in the
      // middle of a turn — so it is thrown to the card that sent it.
      onStopWorker: () => store.stopWorker(host, item.id, view.decisionID),
      // A delivery choice's refusal is the bridge's own answer too: it is
      // thrown to the card or the sheet that sent it, which keeps the brief.
      onDeliveryChoice: (choice, brief) => store.deliveryChoice(
        host,
        item.id,
        view.decisionID,
        choice,
        brief: brief,
      ),
      onRetryWork: (choice) => _command(
        () => store.retry(
          host,
          item.id,
          reason: choice.note,
          rounds: choice.rounds,
          merges: choice.merges,
          implementerRoute: choice.route.isEmpty ? null : choice.route,
        ),
      ),
      onReconcile: ({bool stopped = false}) => _command(
        () => store.reconcile(
          host,
          item.id,
          stoppedWorker: stopped ? view.workerID : null,
        ),
      ),
      models: _models,
      onComplete: () => _command(() => store.complete(host, item.id)),
      onMergeAndComplete: (runChoice) => _merge(host, item.id, runChoice),
      onReopen: () => _command(() => store.reopen(host, item.id)),
      onStop: () => _command(() => store.stopItem(host, item.id)),
      // A discard ends the draft and everything that needs it in one request,
      // then leaves for the Floor: the item is in no list any more, so its own
      // page is the one place it cannot stay (factory-authoring 1 §4.3).
      onDiscard: (ids, reason) => _discard(host, item.id, ids, reason),
      dependents: [
        for (final each in store.liveDependentsOf(host, {item.id}))
          (
            id: each.id,
            title: each.title.trim().isEmpty ? each.id : each.title.trim(),
            isDraft: each.state == 'draft',
          ),
      ],
      pullActionsFor: widget.pulls == null
          ? null
          : (context, pull) =>
                pullCardActions(context, pull: pull, model: widget.pulls!),
    );
  }

  /// Opens the plan-revision sheet: the approved plan against the proposed
  /// one, and the one action that sends it (F6 decision 6).
  ///
  /// [proposed] pre-fills the field with a change that was written before —
  /// what a proposal refused for naming a revision that has moved is answered
  /// with, since the same text is proposed again against the revision approved
  /// now (plan change review plan, task 3).
  Future<void> _propose(
    BuildContext context,
    String host,
    WorkItemView view, {
    String? proposed,
  }) async {
    final profiles = await widget.factory.verificationProfiles(
      host,
      view.projectRoot,
    );
    if (!context.mounted) return;
    final model = RevisionModel(
      approved: view.plan,
      spec: view.spec,
      baseRevision: view.revision,
      baseHash: view.baseHash,
      activeCriteria: view.acceptanceCriteria,
      profiles: profiles,
      submit: (plan) async {
        await widget.factory.proposeRevision(
          host,
          view.id,
          plan: plan,
          spec: view.spec,
          baseRevision: view.revision,
          baseHash: view.baseHash,
        );
      },
      submitWithCriteria: (plan, criteria) async {
        await widget.factory.proposeRevision(
          host,
          view.id,
          plan: plan,
          spec: view.spec,
          baseRevision: view.revision,
          baseHash: view.baseHash,
          acceptanceCriteria: criteria,
        );
      },
    );
    if (proposed != null) model.change(proposed);
    await showRevisionSheet(context, model);
    model.dispose();
  }

  /// Runs one command, keeping the bridge's refusal for the thread to say and
  /// leaving the action where it was, so the person can decide again.
  Future<void> _command(Future<Object?> Function() action) async {
    try {
      await action();
      if (mounted) setState(() => _error = null);
    } catch (error) {
      if (mounted) setState(() => _error = describeFailure(error));
    }
  }

  /// Merges the reviewed pull request and completes the item. The identity is
  /// the item's own record of the reviewed pull request, resolved inside the
  /// store, so nothing the surface assembled can be merged (F6 decision 5).
  /// [runChoice] is the answer the item page's confirmation collected about a
  /// run that is still working; it is empty when nothing was in a turn.
  Future<void> _merge(String host, String id, String runChoice) async {
    await _command(
      () => widget.factory.mergeAndComplete(host, id, runChoice: runChoice),
    );
  }

  /// Discards [ids] and reports how many went (factory-authoring 1 §4.3). One
  /// item is the single-item command; more than one is the all-or-nothing
  /// request, because a chain that needs each other only goes together.
  ///
  /// The page navigates and says how many, through [onDiscarded]: the place
  /// and the notice belong to the shell, not to the item's own widget.
  Future<void> _discard(
    String host,
    String id,
    List<String> ids,
    String reason,
  ) async {
    try {
      if (ids.length == 1) {
        await widget.factory.discard(host, id, reason: reason);
      } else {
        await widget.factory.discardMany(host, ids, reason: reason);
      }
      if (!mounted) return;
      setState(() => _error = null);
      widget.onDiscarded?.call(ids.length);
    } catch (error) {
      if (mounted) setState(() => _error = describeFailure(error));
    }
  }

  /// The item until the store has it: loading while the first read is in
  /// flight, and the bridge's own words when the read failed (§7).
  Widget _missing(BuildContext context, String host) {
    final retry = StateAction(
      'Read the factory again',
      onTap: () {
        widget.onRetry?.call();
        widget.factory.reread(host, widget.thread.id);
      },
    );
    final failure =
        widget.factory.failure(host) ??
        widget.factory.detailFailure(host, widget.thread.id);
    return PageBody(
      title: widget.thread.title,
      children: [
        if (failure == null)
          const StateMessage.loading(lines: 4)
        else
          StateMessage.error(
            message: 'The work item could not be read.',
            retry: retry,
          ),
      ],
    );
  }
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
  });

  final String root;
  final String host;
  final ProjectModel Function(String host, String root) build;

  /// Builds what Marshal's own session may do in this project's factory. Null
  /// leaves the Defaults tab's section of that name out.
  final MarshalAccessModel Function(String host, String root)? marshalAccess;

  /// Builds the project's backlog (queue spec §8). Null leaves the Backlog tab
  /// saying the bridge holds none.
  final BacklogModel Function(String host, String root)? backlog;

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

/// A typed destination's place (plan 3.1): a planner or a plan run a link
/// names, which the fleet's lists do not carry.
///
/// It reads every host that may hold the id and draws one of five things: a
/// quiet placeholder while the read is in flight, the work, or that no host
/// holds it, that a host refused the read, or that no host answered. It is
/// never drawn as an empty screen, and never as another place's content: a
/// fresh window that cannot find the work says so where the work would be.
class _TypedPlace extends StatefulWidget {
  const _TypedPlace({
    super.key,
    required this.place,
    required this.hosts,
    required this.read,
    required this.build,
    this.now,
  });

  final Place place;

  /// The hosts to ask: the one the link named, or every host the fleet reports.
  final List<String> hosts;

  /// Reads one host's answer for this place's id.
  final Future<OwnerRead> Function(String host, Place place) read;

  /// Draws the screen once exactly one host holds it.
  final Widget Function(String host, OwnerRead found) build;

  final DateTime? now;

  @override
  State<_TypedPlace> createState() => _TypedPlaceState();
}

class _TypedPlaceState extends State<_TypedPlace> {
  OwnerResolution? _resolution;
  bool _reading = true;

  @override
  void initState() {
    super.initState();
    unawaited(_resolve());
  }

  /// Asks every candidate host, then lets the fleet's answers decide.
  ///
  /// A read that throws is one host not answering, never the end of the
  /// attempt: the other hosts are still asked, which is what makes a link to
  /// an offline daemon say "offline" rather than "missing".
  Future<void> _resolve() async {
    final id = widget.place.id;
    if (id == null) {
      if (mounted) setState(() => _reading = false);
      return;
    }
    final reads = <String, OwnerRead>{};
    for (final host in widget.hosts) {
      try {
        reads[host] = await widget.read(host, widget.place);
      } catch (_) {
        reads[host] = const OwnerRead.unreachable();
      }
    }
    if (!mounted) return;
    setState(() {
      _resolution = resolveOwner(id, reads, named: widget.place.host);
      _reading = false;
    });
  }

  @override
  Widget build(BuildContext context) {
    final resolution = _resolution;
    if (_reading || resolution == null) {
      return const Padding(
        padding: EdgeInsets.all(Layout.pageSide),
        child: StateMessage.loading(),
      );
    }
    final host = resolution.host;
    final found = resolution.read;
    if (resolution.state == OwnerState.found && host != null && found != null) {
      return widget.build(host, found);
    }
    return Padding(
      padding: const EdgeInsets.all(Layout.pageSide),
      child: _refusal(resolution),
    );
  }

  /// What to say when the read found no one owner. Each answer is its own
  /// state: absence, a refusal and a silence are acted on differently, and a
  /// collision is a choice rather than a guess.
  Widget _refusal(OwnerResolution resolution) {
    final what = widget.place.kind == PlaceKind.run ? 'run' : 'planner';
    final retry = StateAction(
      'Read it again',
      onTap: () => setState(() {
        _reading = true;
        _resolution = null;
        unawaited(_resolve());
      }),
    );
    return switch (resolution.state) {
      OwnerState.inaccessible => const StateMessage.unauthorized(),
      OwnerState.offline => StateMessage.unavailable(
        host: widget.place.host ?? widget.hosts.join(', '),
        action: retry,
      ),
      OwnerState.ambiguous => StateMessage.error(
        message:
            'More than one host holds work with that id, so opening one of '
            'them would be a guess.',
        retry: retry,
      ),
      _ => StateMessage.error(
        message: 'No host in this fleet lists that $what.',
        retry: retry,
      ),
    };
  }
}

/// One plan run's place (F6 decision 11): the run's tasks as lanes, graph or
/// timeline, with the live step beneath and the question it stopped on pinned
/// above.
///
/// It takes either a model the app built ([run]) or the digest a project page
/// listed ([digest]), which it owns and disposes when the place goes.
class _RunPlace extends StatefulWidget {
  const _RunPlace({
    super.key,
    required this.thread,
    this.run,
    this.digest,
    this.answer,
    this.roster,
    this.now,
  }) : assert(
         run != null || digest != null,
         'a run place needs a model or a digest',
       );

  final model.ThreadRef thread;
  final RunModel? run;
  final Map<String, dynamic>? digest;

  /// Answers the question the run stopped on, when the app can post one.
  final Future<void> Function(String answer)? answer;

  /// Reads the session's roster, so the lanes name the roles they drew.
  final Future<Roster> Function()? roster;
  final DateTime? now;

  @override
  State<_RunPlace> createState() => _RunPlaceState();
}

class _RunPlaceState extends State<_RunPlace> {
  /// The model this place draws: the one it was given, or the one it built
  /// from the digest. It disposes only what it built.
  late final RunModel _model =
      widget.run ??
      RunModel.fromDigest(
        widget.thread.id,
        widget.digest!,
        answer: widget.answer,
        roster: widget.roster,
      );

  bool get _owned => widget.run == null;

  @override
  void dispose() {
    if (_owned) _model.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) =>
      RunScreen(model: _model, now: widget.now);
}

class _FloorItemHost extends StatefulWidget {
  const _FloorItemHost({
    super.key,
    required this.order,
    required this.status,
    required this.now,
    required this.pinned,
    required this.twoColumns,
    required this.scrollToAsk,
    required this.showTitle,
    this.onOpenItem,
    this.onTogglePin,
    this.onClose,
    this.factory,
    this.inbox,
    this.onWorkerAsked,
    this.onPriorityChanged,
    required this.readModels,
    required this.steerWorker,
    required this.onAttachTui,
    required this.onOpenTranscript,
    required this.onOpenFullPage,
    this.onAskMarshal,
    this.canAskMarshal,
  });

  final FloorOrderSummary order;

  /// Who has the item's next move, as the Floor's list worked it out.
  final FloorWaitGroup status;
  final DateTime now;

  /// How the Floor is showing it: pinned to the side, in two columns, opened at
  /// its ask, with its title in the sheet's row rather than its own header.
  final bool pinned;
  final bool twoColumns;
  final bool scrollToAsk;
  final bool showTitle;

  /// Opens another item in the same view: a need or a dependent.
  final void Function(String host, String id)? onOpenItem;
  final VoidCallback? onTogglePin;
  final VoidCallback? onClose;
  final FactoryStore? factory;

  /// The inbox a worker's request is answered through, as an agent's is.
  final InboxModel? inbox;

  /// Called once a worker's request was answered, so the queue that reported it
  /// is read again.
  final VoidCallback? onWorkerAsked;

  /// Called once the item's priority moved, so the host's queue view can be
  /// read again (factory queue priority D8).
  final VoidCallback? onPriorityChanged;
  final Future<List<ModelChoice>> Function() readModels;
  final Future<void> Function(String sessionId, String text) steerWorker;
  final void Function(String command) onAttachTui;
  final VoidCallback onOpenTranscript;

  /// Opens the full work item page, which keeps the plan, specification,
  /// settings and diff tabs the item's own screen draws (D5).
  final VoidCallback onOpenFullPage;

  /// Opens Marshal's conversation on this host about the item (factory-manager
  /// design D10). Null when the host serves no Marshal destination.
  final VoidCallback? onAskMarshal;

  /// Whether the session reading the Floor may read the item's project, which
  /// is what *Ask Marshal* is offered on: a conversation that could not read
  /// the work could not answer. Null — an app that wires no access read — hides
  /// the action.
  final Future<bool> Function()? canAskMarshal;

  @override
  State<_FloorItemHost> createState() => _FloorItemHostState();
}

class _FloorItemHostState extends State<_FloorItemHost> {
  String? _error;
  List<ModelChoice> _models = const [];

  /// Whether this session may read the item's project, so *Ask Marshal* is
  /// offered (factory-manager design D10). It starts false and the read is
  /// asked once: an action that appears a moment late is better than one that
  /// opens a conversation which cannot answer.
  bool _canAskMarshal = false;

  @override
  void initState() {
    super.initState();
    // The Floor lists summaries; the inspector shows more of the order than a
    // card does, so the order it shows is held open and read whole.
    widget.factory?.open(widget.order.host, widget.order.item.id);
    if (widget.factory != null) {
      // A model list that did not arrive leaves the pickers with the refs they
      // hold; it is not the inspector's own error to draw.
      unawaited(
        widget.readModels().then<void>((models) {
          if (mounted) setState(() => _models = models);
        }, onError: (Object _) {}),
      );
    }
    final canAsk = widget.canAskMarshal;
    if (canAsk != null) {
      unawaited(
        canAsk().then((allowed) {
          if (mounted && allowed) setState(() => _canAskMarshal = true);
        }),
      );
    }
  }

  @override
  void didUpdateWidget(_FloorItemHost oldWidget) {
    super.didUpdateWidget(oldWidget);
    final was = (oldWidget.order.host, oldWidget.order.item.id);
    final now = (widget.order.host, widget.order.item.id);
    if (was != now || !identical(oldWidget.factory, widget.factory)) {
      oldWidget.factory?.close(was.$1, was.$2);
      widget.factory?.open(now.$1, now.$2);
    }
  }

  @override
  void dispose() {
    widget.factory?.close(widget.order.host, widget.order.item.id);
    super.dispose();
  }

  Future<void> _command(Future<Object?> Function() action) async {
    try {
      await action();
      if (mounted) setState(() => _error = null);
    } catch (error) {
      if (mounted) setState(() => _error = describeFailure(error));
    }
  }

  /// The ask's Stop, through the sheet the work item page puts in front of the
  /// same control: the two surfaces draw one button, so they must not differ in
  /// what a tap costs.
  Future<void> _confirmStop(FactoryStore store) async {
    final host = widget.order.host;
    final id = widget.order.item.id;
    if (!await confirmStopWork(context)) return;
    if (!mounted) return;
    await _command(() => store.stopItem(host, id));
  }

  Future<void> _propose(
    BuildContext context,
    String host,
    WorkItemView view, {
    String? proposed,
  }) async {
    final store = widget.factory;
    if (store == null) return;
    final profiles = await store.verificationProfiles(host, view.projectRoot);
    if (!context.mounted) return;
    final model = RevisionModel(
      approved: view.plan,
      spec: view.spec,
      baseRevision: view.revision,
      baseHash: view.baseHash,
      activeCriteria: view.acceptanceCriteria,
      profiles: profiles,
      submit: (plan) async {
        await store.proposeRevision(
          host,
          view.id,
          plan: plan,
          spec: view.spec,
          baseRevision: view.revision,
          baseHash: view.baseHash,
        );
      },
      submitWithCriteria: (plan, criteria) async {
        await store.proposeRevision(
          host,
          view.id,
          plan: plan,
          spec: view.spec,
          baseRevision: view.revision,
          baseHash: view.baseHash,
          acceptanceCriteria: criteria,
        );
      },
    );
    // The same change carried again, as the work item page's propose does: a
    // proposal written against a revision that has moved is proposed again
    // against the revision approved now rather than silently rebased
    // (studio polish 4, R18).
    if (proposed != null) model.change(proposed);
    await showRevisionSheet(context, model);
    model.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final order = widget.order;
    final host = order.host;
    final item = order.item;
    final store = widget.factory;
    final view = WorkItemView.of(
      host,
      item,
      // The host's items go with the item, so a need's state and "Needed by"
      // are read from the items themselves rather than guessed — the same
      // argument the work item page makes for the same view
      // (factory-queue decision 7).
      items: store?.items(host: host) ?? const [],
      held: order.held,
      hold: order.hold,
      // The bridge's derived status is what a stop card explains itself from
      // (factory-legibility D1, D3).
      status: store?.statusOf(host, item.id),
      // The Floor lists summaries: the round list is built once the whole
      // record has loaded, and the line above it reads before then.
      whole: store?.isFull(host, item.id) ?? false,
    );
    final inbox = widget.inbox;
    final workerAsk = order.workerAsk;
    // The request's card follows the inbox, which keeps its sending and its
    // failure: the Floor shows what the answer did, in the bridge's words.
    // The answer names the worker's own session, from the item's worker
    // record: a request's id is unique only within its session.
    final sessionId = workerAsk == null ? '' : workerSessionOf(item, workerAsk);
    if (inbox == null || workerAsk == null || sessionId.isEmpty) {
      return _inspector(context, view, null);
    }
    return ListenableBuilder(
      listenable: inbox,
      builder: (context, _) => _inspector(
        context,
        view,
        inbox.workerAskFor(host, workerAsk, sessionId: sessionId),
      ),
    );
  }

  Widget _inspector(
    BuildContext context,
    WorkItemView view,
    inbox.Ask? workerAsk,
  ) {
    final order = widget.order;
    final host = order.host;
    final item = order.item;
    final store = widget.factory;
    final inbox = widget.inbox;
    // The item's worker, for the transcript and the TUI handoff: the item's own
    // record names it, and a view that names none falls back to no control
    // rather than to an item id that is not a session.
    final worker = item.workers.isEmpty ? null : item.workers.first;
    final attachId = worker == null
        ? ''
        : (worker.agentID.trim().isEmpty
              ? worker.sessionID.trim()
              : worker.agentID.trim());
    final attachCommand = attachId.isEmpty
        ? null
        : tuiAttachCommand(agentId: attachId, host: host);
    return FloorItemView(
      order: order,
      status: widget.status,
      now: widget.now,
      pinned: widget.pinned,
      twoColumns: widget.twoColumns,
      scrollToAsk: widget.scrollToAsk,
      showTitle: widget.showTitle,
      itemView: view,
      // The item's own twelve hours (D7), from the read the store made when
      // this item opened. Null until it answers, which leaves the section out
      // rather than drawing an empty track.
      timeline: _itemTimeline(store, host, item.id),
      models: _models,
      workerAsk: workerAsk,
      workerAskRole: order.workerAsk?.role ?? '',
      attachCommand: attachCommand,
      // Moving an item between hosts is the home's operator's decision,
      // offered only when the item can move and another host admits it
      // (multi-host factory design H5, decision 5, H9). The bridge refuses a
      // target that is unreachable, whose report is stale, or that is below
      // its disk or memory floor, so those are left out here too.
      moveTargets: factoryItemCanMove(item)
          ? factoryMoveTargets(
              item: item,
              hostCapacities: store?.hostCapacities ?? const [],
              hostUnreachable: store?.hostUnreachable ?? const {},
              now: widget.now,
              memoryFloor:
                  store?.hostSettingsOf(host)?.settings.memoryFloor ?? 0,
            )
          : const [],
      onMove: store == null
          ? null
          : (target) => _command(() => store.move(host, item.id, target)),
      onOpenItem: widget.onOpenItem,
      onSetPriority: store == null
          ? null
          : (priority) => _command(() async {
              await store.setPriority(host, item.id, priority);
              widget.onPriorityChanged?.call();
              return null;
            }),
      onTogglePin: widget.onTogglePin,
      onClose: widget.onClose,
      onAnswerWorkerAsk: inbox == null
          ? null
          : (ask, action, {reply, answers}) {
              unawaited(
                inbox
                    .answer(ask, action, reply: reply, answers: answers)
                    .whenComplete(() => widget.onWorkerAsked?.call()),
              );
            },
      conflict: _error ?? store?.conflictOf(host, item.id),
      outcome: store?.outcomeOf(host, item.id),
      onAttachTui: widget.onAttachTui,
      onOpenTranscript: widget.onOpenTranscript,
      onOpenFullPage: widget.onOpenFullPage,
      // Ask Marshal is offered only once the session's read on the item's
      // project is known, so a conversation that could not answer is never an
      // action (factory-manager design D10).
      onAskMarshal: _canAskMarshal ? widget.onAskMarshal : null,
      onApprove: store == null
          ? null
          : () => _command(() => store.approve(host, item.id)),
      onAnswer: store == null
          ? null
          : (answer) => _command(
              () => store.answerDecision(
                host,
                item.id,
                decisionID: view.decisionID,
                answer: answer,
              ),
            ),
      // The Floor answers the same stop as the work item's screen, and a refusal
      // is the card's to show, so it is thrown rather than caught here (C5).
      onAccept: store == null
          ? null
          : (reason) => store.accept(host, item.id, view.decisionID, reason),
      onAdoptHead: store == null
          ? null
          : (reason) => store.adoptHead(host, item.id, view.decisionID, reason),
      onSoftStart: store == null
          ? null
          : () => _command(() => store.softStart(host, item.id)),
      onStopWorker: store == null
          ? null
          : () => store.stopWorker(host, item.id, view.decisionID),
      // The ask's own Stop: the page's stop of the item (a convergence ask draws
      // it), wired here so the control a person sees does what it says. It
      // takes the page's confirmation: one tap must not end a run (§9).
      onStop: store == null ? null : () => _confirmStop(store),
      onDropNeed: store == null
          ? null
          : (needID) => _command(() => store.dropNeed(host, item.id, needID)),
      onDeliveryChoice: store == null
          ? null
          : (choice, brief) => store.deliveryChoice(
              host,
              item.id,
              view.decisionID,
              choice,
              brief: brief,
            ),
      onRetryWork: store == null
          ? null
          : (choice) => _command(
              () => store.retry(
                host,
                item.id,
                reason: choice.note,
                rounds: choice.rounds,
                merges: choice.merges,
                implementerRoute: choice.route.isEmpty ? null : choice.route,
              ),
            ),
      onReconcile: store == null
          ? null
          : ({bool stopped = false}) => _command(
              () => store.reconcile(
                host,
                item.id,
                stoppedWorker: stopped ? view.workerID : null,
              ),
            ),
      onComplete: store == null
          ? null
          : () => _command(() => store.complete(host, item.id)),
      onMergeAndComplete: store == null
          ? null
          : (runChoice) => _command(
              () => store.mergeAndComplete(host, item.id, runChoice: runChoice),
            ),
      onReopen: store == null
          ? null
          : () => _command(() => store.reopen(host, item.id)),
      onProposeChange: store == null
          ? null
          : () => unawaited(_propose(context, host, view)),
      // The plan change waiting for the person (studio polish 4, R18): the
      // same four commands the work item page wires to its card, each naming
      // the exact proposal, version and candidate the person read so a stale
      // one is refused and the card says so in the bridge's words.
      onAuthorizePlanChange: store == null || view.planChange == null
          ? null
          : (routing, strategy) => store.authorizeRevision(
              host,
              item.id,
              proposalId: view.planChange!.id,
              proposalVersion: view.planChange!.version,
              baseRevision: view.planChange!.baseRevision,
              baseHash: view.planChange!.baseHash,
              candidateHash: view.planChange!.candidateHash,
              routing: routing,
              strategy: strategy,
            ),
      onRejectPlanChange: store == null || view.planChange == null
          ? null
          : () => store.rejectRevision(
              host,
              item.id,
              proposalId: view.planChange!.id,
              proposalVersion: view.planChange!.version,
            ),
      onWithdrawPlanChange: store == null || view.planChange == null
          ? null
          : () => store.withdrawRevision(
              host,
              item.id,
              proposalId: view.planChange!.id,
              proposalVersion: view.planChange!.version,
            ),
      // A proposal written against a revision that has moved is proposed again
      // against the revision approved now, carrying the same text.
      onReproposePlanChange: store == null || view.planChange == null
          ? null
          : () => _propose(
              context,
              host,
              view,
              proposed: view.planChange!.proposed,
            ),
    );
  }

  /// The item's own timeline as the item view draws it (D7): the twelve hours
  /// the store read when this item opened, or null until that read answers or
  /// when the bridge serves no timeline route (its window is empty).
  FloorItemTimeline? _itemTimeline(
    FactoryStore? store,
    String host,
    String id,
  ) {
    final timeline = store?.timelineOf(host, id);
    if (timeline == null) return null;
    var since = DateTime.tryParse(timeline.since);
    final until = DateTime.tryParse(timeline.until);
    if (since == null || until == null) return null;
    // An incremental refresh keeps the range's first left edge while its right
    // one moves, so a held timeline's window grows past the twelve hours the
    // heading names. The track is drawn over the trailing twelve, which is
    // what the person is being shown, and the chips clip to the same window.
    const window = Duration(hours: 12);
    final trailing = until.subtract(window);
    if (since.isBefore(trailing)) since = trailing;
    return FloorItemTimeline(
      since: since,
      until: until,
      spans: floorTimelineSpans(timeline, widget.now),
      totals: floorTimelineTotals(timeline, window: window),
    );
  }
}

Status _modalStatus(model.ThreadStatus status) => switch (status) {
  model.ThreadStatus.needsYou => Status.needsYou,
  model.ThreadStatus.running => Status.running,
  model.ThreadStatus.ready => Status.ready,
  model.ThreadStatus.failed => Status.failed,
  model.ThreadStatus.idle => Status.idle,
};

/// Owns the read of a parked worker's stored transcript for the life of the
/// modal.
class _ParkedModalTranscript extends StatefulWidget {
  const _ParkedModalTranscript({
    required this.build,
    required this.density,
    required this.now,
    required this.host,
    required this.live,
    this.unreachableHost,
  });

  final ParkedTranscriptStore Function() build;
  final Density density;
  final DateTime now;
  final String host;
  final Widget Function() live;

  /// The host the home cannot reach, when that is why the stored transcript
  /// is shown: it is the last the home can read, and it is stale (multi-host
  /// factory design H9, decision 3).
  final String? unreachableHost;

  @override
  State<_ParkedModalTranscript> createState() => _ParkedModalTranscriptState();
}

class _ParkedModalTranscriptState extends State<_ParkedModalTranscript> {
  late final ParkedTranscriptStore _store = widget.build();

  @override
  void dispose() {
    _store.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => ParkedTranscriptBody(
    store: _store,
    density: widget.density,
    now: widget.now,
    host: widget.host,
    live: widget.live,
    unreachableHost: widget.unreachableHost,
  );
}

class _TranscriptModalBody extends StatefulWidget {
  const _TranscriptModalBody({
    required this.thread,
    required this.now,
    required this.density,
    this.threadStore,
    this.composerFor,
    this.onOpenSubagent,
  });

  final model.ThreadRef thread;
  final DateTime now;
  final Density density;
  final StackStore Function(model.ThreadRef thread)? threadStore;
  final ComposerModel Function(model.ThreadRef thread, ThreadViewState view)?
  composerFor;

  /// Opens one of the worker's children in the transcript popup, by its own
  /// id. Null leaves a child row a fact. A child's own transcript never
  /// opens a child of its own here.
  final void Function(int subagentId)? onOpenSubagent;

  @override
  State<_TranscriptModalBody> createState() => _TranscriptModalBodyState();
}

class _TranscriptModalBodyState extends State<_TranscriptModalBody> {
  StackStore? _store;
  late final ThreadViewState _view = ThreadViewState()
    ..density = widget.density;
  ComposerModel? _composer;

  bool get _turnRunning =>
      widget.thread.status == model.ThreadStatus.running ||
      widget.thread.status == model.ThreadStatus.needsYou;

  @override
  void initState() {
    super.initState();
    final buildStore = widget.threadStore;
    if (buildStore != null) {
      final store = buildStore(widget.thread)..start();
      _store = store;
      _composer = widget.composerFor?.call(widget.thread, _view);
      _composer?.setRunning(_turnRunning);
      final composer = _composer;
      if (composer != null) unawaited(composer.refreshAccess());
    }
  }

  @override
  void didUpdateWidget(_TranscriptModalBody old) {
    super.didUpdateWidget(old);
    if (old.thread.status != widget.thread.status) {
      _composer?.setRunning(_turnRunning);
    }
  }

  @override
  void dispose() {
    _store
      ?..stop()
      ..dispose();
    _view.dispose();
    _composer?.dispose();
    super.dispose();
  }

  /// Moves the transcript's browse cursor to a plan step's first recorded
  /// beat and unfolds what the person folded away: the transcript's own cursor
  /// and folds, never an opened detail or another tab (D2).
  void _openTask(String ref) {
    final store = _store;
    if (store == null || store.node(ref) == null) return;
    bool unfoldTo(String parentId) {
      final node = store.node(parentId);
      if (node == null) return false;
      final children = node.children ?? const <String>[];
      if (children.contains(ref)) {
        if (_view.folded(parentId)) _view.toggleFold(parentId);
        return true;
      }
      for (final child in children) {
        if (unfoldTo(child)) {
          if (_view.folded(parentId)) _view.toggleFold(parentId);
          return true;
        }
      }
      return false;
    }

    for (final root in store.roots) {
      if (root == ref) break;
      if (unfoldTo(root)) break;
    }
    _view.cursor = ref;
  }

  @override
  Widget build(BuildContext context) {
    final store = _store;
    if (store == null) {
      return Center(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(Space.s16),
          child: StateMessage.unavailable(host: widget.thread.host),
        ),
      );
    }
    final composer = _composer;
    // The same overview, plan and transcript components a session's screen
    // draws: the projection is rebuilt whenever the store moves, so a worker
    // finishing with the popup open stops saying it runs, and its plan and
    // children are read from its own stack.
    return ListenableBuilder(
      listenable: store,
      builder: (context, _) => TranscriptBody(
        overview: SessionOverview.fromStack(
          store,
          thread: widget.thread,
          historical: widget.thread.closed,
        ),
        session: (store.sessionId, store.subagentId),
        status: widget.thread.closed ? null : widget.thread.status,
        now: widget.now,
        onOpenTask: _openTask,
        onOpenSubagent: widget.onOpenSubagent,
        transcript: Transcript(store: store, view: _view, now: widget.now),
        composer: composer == null
            ? null
            : ThreadComposer(model: composer, view: _view),
      ),
    );
  }
}

/// One child open beside its parent (supervision D3): the child's own store,
/// its model and the view state a person chose there, keyed by host, parent and
/// child so a switch releases the last one before the next is built.
///
/// The store is borrowed from the host that builds it; when the host builds
/// none, it is the parent's own, which is never disposed here. [release]
/// stops and disposes only a store this child owns, and drops the model's
/// listener on the parent's tree, so a late answer for the child before it can
/// never draw on the screen it was released from.
class _SideChild {
  _SideChild({
    required this.key,
    required this.id,
    required this.store,
    required this.model,
    required this.view,
    required this.ownsStore,
  });

  /// The host, parent and child this child is, as one key.
  final String key;

  /// The child's own numeric id, as the roster and the starting row name it.
  final int id;

  /// The child's transcript: its own store, or the parent's when the host
  /// builds none.
  final StackStore store;

  /// The child's model: its label, its state and its two controls.
  final ChildThreadModel model;

  /// The child's own view: its density, folds, cursor and following.
  final ThreadViewState view;

  /// Whether [store] is this child's own, so it is stopped and disposed on
  /// release. The parent's store is borrowed, and never disposed here.
  final bool ownsStore;

  /// Releases what this child owns and nothing it borrows.
  void release() {
    model.dispose();
    if (ownsStore) {
      store
        ..stop()
        ..dispose();
    }
    view.dispose();
  }
}

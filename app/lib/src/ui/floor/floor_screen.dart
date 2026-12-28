import 'dart:async';

import 'package:flutter/foundation.dart' show listEquals;
import 'package:flutter/scheduler.dart';

import '../../model/age.dart';
import '../../model/factory_priority.dart';
import '../../model/factory_store.dart' show RouteChangeReport;
import '../../model/floor_list_model.dart';
import '../../model/stack_merge.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/floor_model.dart';
import '../../model/floor_seen_model.dart';
import '../../model/floor_timeline_model.dart';
import '../../model/model_choices.dart' show ModelChoice, RouteRole, RouteSpec;
import '../../model/overview_model.dart' show HostCapacity;
import '../../model/inference_model.dart';
import '../../model/provider_words.dart';
import '../../model/rack_model.dart'
    show RackChildTint, RackSlot, parkedGroupKey, rackFolded, workerRackKey;
import '../../model/thread_ref.dart';
import '../../model/tui_command.dart';
import '../../model/work_item_outline.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../factory/hold_sheets.dart';
import '../factory/priority_control.dart';
import '../factory/route_change_sheet.dart';
import '../kit/kit.dart';
import '../shared/new_menu.dart';
import '../shared/phone_back.dart';
import 'floor_health.dart';
import 'floor_item_view.dart';
import 'floor_list.dart';
import 'floor_plan_changes.dart';
import 'floor_factory_view.dart';
import 'floor_graph.dart';
import 'floor_timeline.dart';

/// Work's two pages: the list, and the factory as a whole.
enum FloorView { list, factory }

/// The responsive Factory Floor control plane screen (factory-floor.md §3–§4).
/// The key the column's Workers section keeps its fold under, with the list's
/// groups.
const floorWorkersGroupKey = 'workers';

class FloorScreen extends StatefulWidget {
  const FloorScreen({
    super.key,
    required this.model,
    required this.now,
    this.seen,
    this.state,
    this.stateDetail,
    this.staleAge,
    this.onRetry,
    this.onOpenHostUpdate,
    this.onPauseRunningWork,
    this.onNewWorkOrder,
    this.onSelectOrder,
    this.onSelectProject,
    this.onSelectHost,
    this.hostFilter,
    this.onAttachTui,
    this.onOpenTranscript,
    this.onOpenSubagent,
    this.openChildren = const {},
    this.itemBuilder,
    this.pinned = false,
    this.onPinned,
    this.onCloseOrder,
    this.missingItem,
    this.linkedItem,
    this.rowActions,
    this.allActions,
    this.rowMenu,
    this.holdFor,
    this.itemPageFor,
    this.initialPicked,
    this.initialPickFailures = const {},
    this.initialPickResult,
    this.initialSet,
    this.factoryView = false,
    this.groups,
    this.outlines,
    this.foldOverrides,
    this.queueChainItem,
    this.health = const FloorHealthLine(
      scheduler: 'unknown',
      lostNow: 0,
      lanesBusy: 0,
      lanes: 0,
      lostRecent: Duration.zero,
    ),
    this.onFolded,
    this.queueState,
    this.queueDetail,
    this.queueStaleAge,
    this.onMoveQueueRow,
    this.onSetQueuePriority,
    this.onMoveQueueRowTop,
    this.onMoveQueueRowBottom,
    this.queueMoveFailure,
    this.onRetryQueue,
    this.onApproveTogether,
    this.timelineGroups = const [],
    this.timelineItems = const {},
    this.onTimelineItems,
    this.timelineRange = FloorRange.twelveHours,
    this.onTimelineRange,
    this.timelineState,
    this.timelineDetail,
    this.timelineStaleAge,
    this.onRetryTimeline,
    this.onViewChanged,
    this.onQueueChainChanged,
    this.inference,
    this.onOpenInference,
    this.onChangeModels,
    this.models = const [],
    this.readModels,
    this.onPause,
    this.onResume,
    this.onOpenFullPage,
    this.planChangeThreadTitle,
    this.onOpenPlanChangeThread,
    this.stackMergeFor,
    this.stackProgressFor,
  });

  /// Builds the stack sheet's model for a host and item, so the Work list's
  /// stack box opens the same sheet as the item's page.
  final StackMergeModel? Function(String host, String itemID)? stackMergeFor;

  /// Where a running stack stands for a row's item, from the host's statuses.
  final StackProgress? Function(FloorListRow row)? stackProgressFor;

  /// The title of a thread that proposed a plan change, by its id, for the
  /// item's plan-change card. Null leaves the card naming it "a thread".
  final String? Function(String threadID)? planChangeThreadTitle;

  /// Opens a proposing thread's screen. Null leaves the card's name plain text.
  final void Function(String threadID)? onOpenPlanChangeThread;

  /// The providers, for the line saying one is paused. Null draws none.
  final InferenceModel? inference;

  /// Opens the *Inference* page at a tab: 0 is Usage.
  final ValueChanged<int>? onOpenInference;

  final FloorModel model;
  final DateTime now;

  /// What the person last saw of each item (spec B.2). Null draws no marks.
  final FloorSeenModel? seen;
  final StateKind? state;
  final String? stateDetail;
  final String? staleAge;
  final VoidCallback? onRetry;

  /// Opens [host]'s Daemon update: the one place the restart row's host is read
  /// and its drain controlled (fast restart, R8). Null leaves the row a fact
  /// rather than a link.
  final void Function(String host)? onOpenHostUpdate;

  /// Asks [pause]'s host to pause the running Factory worker turns its drain
  /// waits for (fast restart, R5). Null leaves the restart row without the
  /// offer — a build that cannot reach a host's drain offers none.
  final Future<void> Function(HealthPause pause)? onPauseRunningWork;

  final VoidCallback? onNewWorkOrder;
  final void Function(String host, String itemId)? onSelectOrder;
  final void Function(String? project)? onSelectProject;

  /// Chooses which host's orders the floor shows, or every host when it is
  /// null (remote-studio F06): two daemons can hold work whose project roots
  /// look the same, and the floor says which one it is showing.
  final void Function(String? host)? onSelectHost;

  /// The host whose orders are showing, or null for every host. The narrow
  /// layout names it on the switcher, so the selection is never invisible.
  final String? hostFilter;
  final void Function(String command)? onAttachTui;
  final void Function(String host, String id)? onOpenTranscript;

  /// Opens one of a worker's children, by its own session id, in the same
  /// popup a worker's transcript uses. Null leaves the rows facts rather than
  /// buttons.
  final void Function(String host, String agentId, int subagentId)?
  onOpenSubagent;

  /// Builds one item's view (floor-attention D5, D6). The screen decides where
  /// the item opens — a modal, a pinned panel or the phone's sheet — and the
  /// host supplies the store and the commands.
  final FloorItemWidgetBuilder? itemBuilder;

  /// Whether the item is pinned to the side (D6), as the person last chose. It
  /// is not offered below `Layout.medium`, where a narrower Floor has no side
  /// to pin to, so a pinned preference opens as a modal there.
  final bool pinned;

  /// Keeps the person's pinning choice.
  final ValueChanged<bool>? onPinned;

  /// Clears the Floor's selection: the sheet closed, or the panel's own Close.
  final VoidCallback? onCloseOrder;

  /// Opens an item's full page (R7: Enter on the selected row). Null leaves
  /// Enter doing nothing on Work.
  final void Function(String host, String itemId)? onOpenFullPage;

  /// A one-line notice about the item a link named, drawn above the list
  /// (floor-attention D10): "That work item is no longer on this host". Null
  /// when the link named one that is here, or named none.
  final String? missingItem;

  /// The item the address names, when it names one (`/floor?item=<id>`): the
  /// Floor opens it without a tap. Null when the person reached the Floor
  /// another way, which opens nothing — a Floor holds a selection whether or
  /// not anyone asked for one.
  final ({String host, String id})? linkedItem;

  /// A list row's inline actions, built from the one set of ask rules the
  /// item's page, the Inbox and Now use. Null draws each row's own action as
  /// one button that opens the item.
  final List<AskAction> Function(BuildContext context, FloorListRow row)?
  rowActions;

  /// Whether the screen opens on the factory view rather than the list.
  /// Every action a row admits, for a phone's long press.
  final List<AskAction> Function(BuildContext context, FloorListRow row)?
  allActions;

  /// A list row's menu.
  final List<MenuChoice> Function(BuildContext context, FloorListRow row)?
  rowMenu;

  /// An item's hold commands, for *Select* on a row and the bar's *Hold…* and
  /// *Release…* (W4). Null leaves rows without selection.
  final HoldCommands? Function(String host, String itemID)? holdFor;

  /// A work item's own page: beside the list at or above [Layout.medium]
  /// (studio-work-layout W1), in the list's place between there and
  /// [Layout.narrow], and over it on a phone (D18). Null keeps the older item
  /// sheet and pinned panel, as a caller that builds no pages does.
  final Widget? Function(String host, String itemID)? itemPageFor;

  /// The rows a fixture opens with picked, for drawing the several-at-once
  /// bar and a failed row without a tap (W4). Null opens with selection off.
  final Set<(String, String)>? initialPicked;

  /// Why each row in [initialPicked] failed, drawn in the row (W4).
  final Map<(String, String), String> initialPickFailures;

  /// What the last bulk action said, drawn in the bar (W4).
  final String? initialPickResult;

  /// The set a fixture opens the list filtered to, as if its tag had been
  /// pressed. Null opens it unfiltered.
  final FloorSet? initialSet;

  /// Whether the screen opens on Factory view rather than the list.
  final bool factoryView;

  /// The attention list's groups, worked out by `floorListGroups` from the
  /// orders and the bridge's statuses (floor-attention D3, D4). Null asks the
  /// screen to project groups from the order summaries alone.
  final List<FloorListGroup>? groups;

  /// Reads the overviews a row's outline adds; null draws no outline.
  final OutlineReader? outlines;

  /// The groups a person has folded or unfolded, by group key. It holds only
  /// what they chose, so a group they have not touched keeps the default its
  /// width and grouping give it (D10).
  final Map<String, bool>? foldOverrides;

  /// The Floor's one health line (D9).
  final FloorHealthLine health;

  /// Keeps a person's folding choice, once they have folded or unfolded a
  /// group. Only the groups they touched are kept.
  final void Function(Map<String, bool> overrides)? onFolded;

  /// The item whose chain the queue page's order graph highlights (wide) or
  /// draws (narrow), or null for none (factory queue page D3). A fixture
  /// seeds it; a person sets it by tapping a node or, on a phone, a queue row.
  final String? queueChainItem;

  /// The queue read's own state: loading, empty, stale, error, unavailable or
  /// unauthorized. Null draws it.
  final StateKind? queueState;

  /// What the queue's state says, in words.
  final String? queueDetail;

  /// How old the queue read is, when it is stale.
  final String? queueStaleAge;

  /// Ranks an order beside a neighbour — `QueueModel.move`.
  final void Function(String itemID, {String? before, String? after})?
  onMoveQueueRow;

  /// Moves an order into a priority tier — `QueueModel.setPriority` (factory
  /// queue priority D5, D8). Null leaves the queue's priority pickers off.
  final void Function(String itemID, FactoryPriority priority)?
  onSetQueuePriority;

  /// Moves an order to the top or bottom of its effective tier — the queue
  /// row menu's Move to top and Move to bottom (factory queue page D2).
  final void Function(String itemID)? onMoveQueueRowTop;
  final void Function(String itemID)? onMoveQueueRowBottom;

  /// Why the last [onMoveQueueRow] was refused, said above the queue.
  final String? queueMoveFailure;

  /// Reads the queue again.
  final VoidCallback? onRetryQueue;

  /// Opens the approve-together sheet: every draft, or one submission's group
  /// when one is named. Null leaves the entry and the ask off rather than
  /// drawing a control that would do nothing.
  final void Function(String? submissionID)? onApproveTogether;

  /// The Timeline view's rows (floor-attention D8): one group per programme,
  /// worked out by `floorTimelineRows` from the orders and the timelines the
  /// store holds. Empty draws the view's empty state.
  final List<(String programme, List<FloorTimelineRow> rows)> timelineGroups;

  /// The items whose timelines Factory view draws, by host and id. While the
  /// view is open an id that was not there before calls [onTimelineItems].
  final Set<(String, String)> timelineItems;

  /// Reads the timelines again because an item joined [timelineItems]. Null
  /// reads nothing, as a fixture does.
  final VoidCallback? onTimelineItems;

  /// The window the Timeline view is drawn over, kept by the caller so a
  /// reload does not reset it.
  final FloorRange timelineRange;

  /// Chooses the Timeline's window. Null leaves the control inert, as a caller
  /// that keeps no preference does.
  final void Function(FloorRange range)? onTimelineRange;

  /// The Timeline read's own state: loading, empty, stale, error, unavailable
  /// or unauthorized. Null draws the view.
  final StateKind? timelineState;

  /// What the Timeline's state says, in words.
  final String? timelineDetail;

  /// How old the Timeline read is, when it is stale.
  final String? timelineStaleAge;

  /// Reads the timelines again.
  final VoidCallback? onRetryTimeline;

  /// Says which view the person is on, so a host can read the timelines only
  /// while they are shown (D8) and stop when they leave.
  final void Function(FloorView view)? onViewChanged;
  final ValueChanged<String?>? onQueueChainChanged;

  /// Re-points the named model routes on the work in flight
  /// (factory-model-routes), answered as what the change did. Null leaves the
  /// action off: a floor with nowhere to send one offers none.
  final Future<RouteChangeReport> Function(Map<RouteRole, RouteSpec> roles)?
  onChangeModels;

  /// The models the host serves, for the change-models sheet's pickers. Empty
  /// leaves each role's field the way to name one, which is what an unreadable
  /// list is worth.
  final List<ModelChoice> models;

  /// Reads the models the host serves when they were not supplied, for the
  /// change-models sheet's pickers: a floor is built before a host's models are
  /// read, so they are read when the sheet opens rather than on every rebuild.
  final Future<List<ModelChoice>> Function()? readModels;

  /// Halts the factory with the person's reason (factory-pause). Null leaves
  /// the control off: a floor with nowhere to send one offers none.
  final Future<void> Function(String reason)? onPause;

  /// Ends the pause, with the person's reason when they gave one.
  final Future<void> Function(String reason)? onResume;

  /// The workers whose children start open, by `host/agentId`. Empty draws
  /// every card closed, which is the screen's own default: a caller that knows
  /// which worker a person came for can open it from the start.
  final Set<String> openChildren;

  @override
  State<FloorScreen> createState() => _FloorScreenState();
}

class _FloorScreenState extends State<FloorScreen> {
  /// Whether the person is picking several rows to hold or release together
  /// (W4), the rows picked, why any failed and what the last bulk action said.
  late bool _selecting = widget.initialPicked != null;
  late final Set<(String, String)> _picked = {...?widget.initialPicked};
  late final Map<(String, String), String> _pickFailures = {
    ...widget.initialPickFailures,
  };
  late String? _pickResult = widget.initialPickResult;

  /// The set the list is filtered to, or null for every item. It stays while
  /// an item is opened and is dropped when the set has no open item left.
  late FloorSet? _set = widget.initialSet;

  /// Which of Work's two pages (work-one-list N7) the person is on. On a phone
  /// Factory view is pushed over the list, and the same value says it is open.
  late FloorView _shownView = widget.factoryView
      ? FloorView.factory
      : FloorView.list;

  /// The item the detail pane shows, by host and id. The address is its source
  /// when the screen has one (a link names the item, and a tap writes it
  /// there); the screen keeps it itself so a tap opens the pane either way.
  late (String, String)? _detailTarget = widget.linkedItem == null
      ? null
      : (widget.linkedItem!.host, widget.linkedItem!.id);
  late String? _queueChainItem = widget.queueChainItem;

  /// Which workers' children are open, by host and agent id. It is the
  /// screen's state, not the card's, so a disclosure stays open across the
  /// rebuilds a live floor makes, and for as long as the Floor is shown.
  late final _openChildren = <String>{...widget.openChildren};

  /// The folding choices a person has made here, by group key. Only the groups
  /// they touched are held: every other group keeps taking the default its
  /// width and grouping give it (D10), so a tap never freezes the rest.
  late Map<String, bool> _foldOverrides = {...?widget.foldOverrides};

  final _bodyScroll = ScrollController();
  final _viewportKey = GlobalKey();
  final _rowKeys = <(String, String), GlobalKey>{};
  bool _restoreAnchorQueued = false;
  final _viewOffsets = <FloorView, double>{};

  FloorView get _scrollView => _shownView;

  /// Whether a look is running: started on a post-frame callback and ended
  /// when the Floor is left or the document goes behind.
  bool _looking = false;

  /// Whether a look step is already queued for the next frame.
  bool _lookQueued = false;

  void _rememberViewOffset() {
    if (_bodyScroll.hasClients) _viewOffsets[_scrollView] = _bodyScroll.offset;
  }

  void _restoreViewOffset() {
    final view = _scrollView;
    SchedulerBinding.instance.addPostFrameCallback((_) {
      if (!mounted || view != _scrollView || !_bodyScroll.hasClients) return;
      final position = _bodyScroll.position;
      final offset = (_viewOffsets[view] ?? position.minScrollExtent)
          .clamp(position.minScrollExtent, position.maxScrollExtent)
          .toDouble();
      if (offset != position.pixels) _bodyScroll.jumpTo(offset);
    });
  }

  Key _rowKey(FloorListRow row) =>
      _rowKeys.putIfAbsent((row.order.host, row.order.item.id), GlobalKey.new);

  static List<(String, String, String)>? _placement(FloorScreen screen) {
    final groups = screen.groups;
    if (groups == null) return null;
    return [
      for (final group in groups)
        for (final row in group.rows)
          (group.key, row.order.host, row.order.item.id),
    ];
  }

  /// Preserve a visible row's position during live changes to the same list.
  /// A scroll gesture or a deliberate view/filter change owns the viewport.
  void _keepVisibleRow(FloorScreen previous) {
    if (_restoreAnchorQueued ||
        _shownView != FloorView.list ||
        widget.hostFilter != previous.hostFilter ||
        widget.model.projectFilter != previous.model.projectFilter ||
        !_bodyScroll.hasClients) {
      return;
    }
    final beforePlacement = _placement(previous);
    if (beforePlacement != null &&
        listEquals(beforePlacement, _placement(widget))) {
      return;
    }
    final position = _bodyScroll.position;
    final oldOffset = position.pixels;
    if (position.isScrollingNotifier.value ||
        oldOffset <= position.minScrollExtent) {
      return;
    }
    final viewport = _viewportKey.currentContext?.findRenderObject();
    if (viewport is! RenderBox || !viewport.hasSize) return;

    final width = viewport.size.width;
    final visible = <(GlobalKey, double)>[];
    for (final key in _rowKeys.values) {
      final box = key.currentContext?.findRenderObject();
      if (box is! RenderBox || !box.hasSize) continue;
      final top = box.localToGlobal(Offset.zero, ancestor: viewport).dy;
      if (top < viewport.size.height && top + box.size.height > 0) {
        visible.add((key, top));
      }
    }
    if (visible.isEmpty) return;
    visible.sort((a, b) => a.$2.compareTo(b.$2));

    _restoreAnchorQueued = true;
    SchedulerBinding.instance.addPostFrameCallback((_) {
      _restoreAnchorQueued = false;
      if (!mounted ||
          !_bodyScroll.hasClients ||
          _shownView != FloorView.list ||
          _bodyScroll.position != position ||
          position.isScrollingNotifier.value ||
          position.pixels != oldOffset) {
        return;
      }
      final viewport = _viewportKey.currentContext?.findRenderObject();
      if (viewport is! RenderBox ||
          !viewport.hasSize ||
          viewport.size.width != width) {
        return;
      }
      for (final (key, before) in visible) {
        final row = key.currentContext?.findRenderObject();
        if (row is! RenderBox || !row.hasSize) continue;
        final after = row.localToGlobal(Offset.zero, ancestor: viewport).dy;
        final next = (oldOffset + after - before)
            .clamp(position.minScrollExtent, position.maxScrollExtent)
            .toDouble();
        if (next != oldOffset) _bodyScroll.jumpTo(next);
        break;
      }
    });
  }

  @override
  void initState() {
    super.initState();
    widget.seen?.addListener(_onSeen);
    // A Floor a link opened on an item opens that item once it is laid out
    // (floor-attention D10). A Floor reached another way opens nothing.
    if (widget.linkedItem != null) _openLinkedItem();
    widget.inference?.addListener(_inferenceChanged);
    if (_shownView == FloorView.factory) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        widget.onViewChanged?.call(FloorView.factory);
      });
    }
  }

  void _inferenceChanged() {
    if (mounted) setState(() {});
  }

  /// The seen model changed: a mark appeared or cleared, or the document
  /// went behind or came back. A document that went behind ends the look; a
  /// foreground one starts or keeps it (spec B.2).
  void _onSeen() {
    if (!mounted || widget.seen == null) return;
    final seen = widget.seen!;
    if (!seen.foreground && _looking) {
      seen.endLook();
      _looking = false;
    }
    setState(() {});
    if (seen.foreground) _scheduleLook();
  }

  /// Queues one look step for the next frame. The first call starts a look
  /// (compare and latch), later ones witness it (stamp silently). The flag
  /// coalesces several rebuilds into one step.
  void _scheduleLook() {
    final seen = widget.seen;
    if (_lookQueued || seen == null || !seen.foreground) return;
    _lookQueued = true;
    SchedulerBinding.instance.addPostFrameCallback((_) {
      _lookQueued = false;
      if (!mounted) return;
      final seen = widget.seen;
      if (seen == null || !seen.foreground) return;
      if (_looking) {
        seen.witness(widget.model.allOrders);
      } else {
        _looking = true;
        seen.beginLook(widget.model.allOrders);
      }
    });
    SchedulerBinding.instance.ensureVisualUpdate();
  }

  /// Folds or unfolds one group, keeping the choice for the caller's own store.
  void _toggleGroup(String key, Set<String> current) {
    final next = {..._foldOverrides, key: !current.contains(key)};
    setState(() => _foldOverrides = next);
    widget.onFolded?.call(next);
  }

  static String _openKey(String host, String agentId) => '$host/$agentId';

  /// Which parts of the worker rack are folded, kept in the same choices the
  /// attention list's groups are.
  ///
  /// The worker rack itself is open on Work until a person folds it (Studio
  /// redesign D14): it is the one place the workers are, and Now has none. Its
  /// parked group stays closed until opened.
  Set<String> get _rackFolded => {
    if (_foldOverrides[workerRackKey] ?? false) workerRackKey,
    if (rackFolded(_foldOverrides, parkedGroupKey)) parkedGroupKey,
  };

  /// What the floor draws now, for the sheet an order opens: a sheet lives in
  /// the navigator's overlay, outside this screen's subtree, so it cannot
  /// follow a rebuild of the screen by itself. It listens here instead, and
  /// reads its order by id from the model this holds (never from the order
  /// that was tapped).
  late final ValueNotifier<_FloorView> _view = ValueNotifier(
    _FloorView(widget.model, widget.now),
  );
  bool _viewUpdateQueued = false;

  /// Whether the item's sheet is open, and which item it is showing: a need
  /// swaps the sheet to another item without closing it (D5), so the sheet
  /// reads its target here rather than from what was tapped.
  bool _sheetOpen = false;
  (String, String)? _sheetTarget;

  /// The width the frame was last laid out at: a selection that arrives from a
  /// link (not a tap) has to know whether there is a side to pin to before it
  /// can say where the item opens (D6).
  double _width = 0;
  bool _sheetSyncQueued = false;

  /// Whether the item opens in the detail pane: the caller gave one, and a link
  /// that named an item this host does not have opens nothing (D10).
  ///
  /// A person who pinned the item to the side (D6) chose that panel, so on a
  /// window wide enough to hold it the pinned panel is what opens and the pane
  /// stays out of its way: two panels for one item would be one too many.
  bool get _detailOn => widget.itemPageFor != null;

  /// Whether the item is the pinned panel: pinned, and wide enough that the
  /// Floor has a side.
  bool get _panelShows =>
      widget.pinned &&
      _width >= Layout.medium &&
      widget.itemBuilder != null &&
      // A link that named an item this host does not have opens nothing: the
      // notice above the list says so (D10).
      widget.missingItem == null;

  /// Opens the item a link named, once it has been laid out: a place that says
  /// `/floor?item=<id>` selects an item without a tap, and it must open the
  /// same as one a row opened (D10).
  ///
  /// Only a link opens an item this way. A Floor that merely holds a selection
  /// — every Floor with orders has one, because a list opens on something —
  /// draws its list and waits for the person, exactly as it did before item
  /// links existed.
  void _openLinkedItem() {
    // A link that named an item this host does not have opens nothing: the
    // notice above the list says so (D10).
    final link = widget.linkedItem;
    if (link == null || widget.missingItem != null) return;
    widget.seen?.markSeen(link.host, link.id);
    // The detail pane draws from the address itself: there is no sheet to open.
    if (_detailOn) return;
    // The newest link wins: an address that names another item while the sheet
    // is open moves the sheet to it, rather than being dropped and then
    // rewritten away when the sheet closes.
    if (_sheetOpen) {
      if (_sheetTarget == (link.host, link.id)) return;
      _sheetTarget = (link.host, link.id);
      _publishView();
      return;
    }
    if (_sheetSyncQueued) return;
    if (_panelShows || widget.itemBuilder == null) return;
    _sheetSyncQueued = true;
    SchedulerBinding.instance.addPostFrameCallback((_) {
      _sheetSyncQueued = false;
      if (!mounted || _sheetOpen) return;
      final target = _orderIn(widget.model, link.host, link.id);
      if (target == null || _panelShows) return;
      unawaited(_openItemSheet(target));
    });
    SchedulerBinding.instance.ensureVisualUpdate();
  }

  @override
  void didUpdateWidget(FloorScreen oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.seen != widget.seen) {
      oldWidget.seen?.removeListener(_onSeen);
      widget.seen?.addListener(_onSeen);
    }
    if (!identical(oldWidget.groups, widget.groups) ||
        !identical(oldWidget.model, widget.model)) {
      _keepVisibleRow(oldWidget);
    }
    if (!identical(oldWidget.model, widget.model) ||
        oldWidget.now != widget.now) {
      _publishView();
    }
    if (!identical(oldWidget.model, widget.model)) {
      _scheduleLook();
      final keep = _set;
      if (keep != null) {
        final sets = floorSetsOf([
          ...widget.model.allOrders,
          ...widget.model.pausedOrders,
        ]);
        _set = sets
            .where((each) => each.host == keep.host && each.id == keep.id)
            .firstOrNull;
      }
    }
    if (!identical(oldWidget.inference, widget.inference)) {
      oldWidget.inference?.removeListener(_inferenceChanged);
      widget.inference?.addListener(_inferenceChanged);
    }
    if (oldWidget.linkedItem != widget.linkedItem) {
      final link = widget.linkedItem;
      _detailTarget = link == null ? null : (link.host, link.id);
      _openLinkedItem();
    }
    // The address names the page too (`/work?view=factory`): Back and a link
    // move the screen to it.
    if (oldWidget.factoryView != widget.factoryView) {
      final next = widget.factoryView ? FloorView.factory : FloorView.list;
      if (next != _shownView) {
        _rememberViewOffset();
        _shownView = next;
        _restoreViewOffset();
        // The host reads the timeline only while Factory view is open, so an
        // address-driven move must tell it too, not only a tap. Told between
        // frames: the host writes the canonical address back for an old link
        // (`?view=timeline`), which dirties the ancestor building this screen.
        SchedulerBinding.instance.addPostFrameCallback((_) {
          if (!mounted || _shownView != next) return;
          widget.onViewChanged?.call(next);
        });
      }
    }
    if (_shownView == FloorView.factory &&
        widget.timelineItems.any(
          (id) => !oldWidget.timelineItems.contains(id),
        )) {
      SchedulerBinding.instance.addPostFrameCallback((_) {
        if (!mounted || _shownView != FloorView.factory) return;
        widget.onTimelineItems?.call();
      });
      SchedulerBinding.instance.ensureVisualUpdate();
    }
    // Pop out returns the item to a modal (D6). The selection is kept, so the
    // item must not vanish when its panel closes: the screen opens the sheet for
    // the item it was showing.
    if (oldWidget.pinned && !widget.pinned) _openSelectedAsSheet();
  }

  /// Opens the item the floor has selected as a modal, which is where **Pop out**
  /// puts it (D6). Never inside the build that turned pinning off: a route is
  /// pushed between frames.
  void _openSelectedAsSheet() {
    if (_detailOn) return;
    if (_sheetOpen || _sheetSyncQueued || widget.itemBuilder == null) return;
    final order = widget.model.selectedOrder;
    if (order == null || widget.missingItem != null) return;
    _sheetSyncQueued = true;
    SchedulerBinding.instance.addPostFrameCallback((_) {
      _sheetSyncQueued = false;
      if (!mounted || _sheetOpen) return;
      final target = _orderIn(widget.model, order.host, order.item.id);
      if (target == null) return;
      unawaited(_openItemSheet(target));
    });
    SchedulerBinding.instance.ensureVisualUpdate();
  }

  /// Hands the sheet the floor as it is now. Never inside the build that
  /// found the change: the sheet is not this screen's descendant, and the
  /// framework refuses to dirty it from here.
  void _publishView() {
    if (_viewUpdateQueued) return;
    _viewUpdateQueued = true;
    SchedulerBinding.instance.addPostFrameCallback((_) {
      _viewUpdateQueued = false;
      if (!mounted) return;
      _view.value = _FloorView(widget.model, widget.now);
    });
    SchedulerBinding.instance.ensureVisualUpdate();
  }

  @override
  void dispose() {
    widget.seen?.removeListener(_onSeen);
    if (_looking) widget.seen?.endLook();
    widget.inference?.removeListener(_inferenceChanged);
    _view.dispose();
    _bodyScroll.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    _scheduleLook();
    final model = widget.model;
    final state = widget.state;

    return Surface.flush(
      level: SurfaceLevel.bg,
      bordered: false,
      radius: Radii.bar,
      child: LayoutBuilder(
        builder: (context, constraints) {
          final width = constraints.maxWidth;
          // An open sheet reads the width from here to decide whether it
          // offers Pin and two columns, so crossing `Layout.medium` republishes
          // what it draws rather than leaving those decisions at the old width
          // (D6). Only a bucket change matters: a drag inside one changes
          // neither answer.
          final bucketChanged =
              (_width >= Layout.medium) != (width >= Layout.medium);
          _width = width;
          if (bucketChanged && _sheetOpen) _publishView();
          final isNarrow = width < Layout.narrow;
          final isWide = width >= Layout.medium;
          final isEmpty =
              state == StateKind.empty ||
              (state == null &&
                  model.allOrders.isEmpty &&
                  model.pausedOrders.isEmpty &&
                  model.unreadable.isEmpty);

          // A read that gave no orders to count has no attention line to
          // give: "Nothing on the floor" would claim the floor was read and
          // found empty, beside a message saying it could not be read.
          final unread = _isUnread(state);
          final bar = _bar(
            context,
            model,
            showPrimaryAction: !isEmpty,
            showAttention: !unread,
          );

          // A paused factory says so under its header, on every branch that has
          // read the factory: a host that could not be read is not reported as
          // paused (factory-pause §4).
          final banner =
              model.paused &&
                  (state == null ||
                      state == StateKind.stale ||
                      state == StateKind.empty)
              ? _pauseBanner(model)
              : null;
          // Below `Layout.narrow` the banner is page content and scrolls with
          // the rest: the compact bar above it plus a fixed banner, the health
          // line and the view tabs would exceed a phone at a doubled text scale
          // and overflow instead of scrolling (legibility spec D8).
          final top = banner == null || isNarrow
              ? bar
              : Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [bar, banner],
                );

          if (state == StateKind.loading ||
              state == StateKind.error ||
              state == StateKind.unavailable ||
              state == StateKind.unauthorized ||
              state == StateKind.planned) {
            if (MediaQuery.sizeOf(context).width < Layout.narrow) {
              return _phonePage(
                context,
                model,
                sets: const [],
                chosenSet: null,
                children: [
                  _healthLine(),
                  Padding(
                    padding: const EdgeInsets.all(Space.s16),
                    child: _stateMessage(state!, model),
                  ),
                ],
              );
            }
            if (_columnOn) {
              return _column(
                context,
                model,
                width: width,
                children: const [],
                state: _stateMessage(state!, model),
              );
            }
            return Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                bar,
                _healthLine(),
                Expanded(child: _centeredState(_stateMessage(state!, model))),
              ],
            );
          }

          final emptyMessage = _stateMessage(StateKind.empty, model);

          // The rack is drawn whenever it has something in it — a lane or a
          // worker — and an idle floor with neither says so by drawing none
          // (the empty floor test has always required this).
          final hasRack = model.rack.isNotEmpty || model.lanes.isNotEmpty;
          final rack = !isEmpty || hasRack
              ? _workerRack(model, openSheet: !isWide && !_detailOn)
              : null;
          // The attention list (floor-attention D1): every open work item and
          // today's merges, grouped by who has the next move. The assembly
          // line's stations survive as the Stage grouping, so no bay and no
          // order card is drawn here any more.
          //
          // The folded groups are the width's own defaults until a person
          // folds one, which is why the screen, not the caller, resolves them.
          //
          // A caller that wired no bridge statuses still sees its items: the
          // groups then fall back to the thread statuses the model already
          // carries, with no age on any row — the same fallback `floorListGroups`
          // applies to a row whose item the bridge did not name.
          final allGroups =
              widget.groups ??
              floorListGroups(
                [...model.allOrders, ...model.pausedOrders],
                const {},
                FloorGrouping.waitingOn,
                widget.now,
                unreadable: model.unreadable,
              );
          final approvalRows = {
            if (widget.onApproveTogether != null)
              for (final order in _draftsOf(model)) (order.host, order.item.id),
          };
          final withoutApprovals = approvalRows.isEmpty
              ? allGroups
              : [
                  for (final group in allGroups)
                    ?group.withoutApprovalRows(approvalRows),
                ];
          final sets = floorSetsOf([...model.allOrders, ...model.pausedOrders]);
          final chosenSet = _set == null
              ? null
              : sets
                    .where(
                      (each) => each.host == _set!.host && each.id == _set!.id,
                    )
                    .firstOrNull;
          // When the queue's read failed the run order is unknown: the rows
          // stay, with no numbers and no handles, and the notice says so.
          final queueUnread =
              widget.queueState == StateKind.error ||
              widget.queueState == StateKind.unavailable;
          var ordered = withoutApprovals;
          if (!queueUnread) {
            ordered = floorGroupsInRunOrder(withoutApprovals, model);
          }
          final groups = chosenSet == null
              ? ordered
              : floorGroupsOfSet(ordered, chosenSet);
          // The queue's real order, before a set filter cuts rows out: a row's
          // *Move up* and *Move down* step to its tier's neighbour in the queue
          // itself, not in whatever subset is on screen (N5).
          final queueRows = [
            for (final group in ordered)
              for (final row in group.rows)
                if (row.queue?.number != null) row,
          ]..sort((a, b) => a.queue!.number!.compareTo(b.queue!.number!));
          final rowIDs = {
            for (final group in groups)
              for (final row in group.rows) (row.order.host, row.order.item.id),
          };
          _rowKeys.removeWhere((id, _) => !rowIDs.contains(id));
          final folded = resolvedFloorFolded(
            groups,
            narrow: isNarrow,
            overrides: _foldOverrides,
          );
          final phone = MediaQuery.sizeOf(context).width < Layout.narrow;
          _keepOffset(phone);
          final column = !phone && _columnOn;
          // The phone's list speaks the same groups as the wide column (W1):
          // Needs you, Stopped, Running, Ready to merge, Queued, then the
          // folded ones. The keys are the same, so folding choices hold.
          final drawnGroups = floorColumnGroups(groups);
          final list = _floorList(
            model,
            isWide: isWide,
            isNarrow: isNarrow,
            groups: phone ? drawnGroups : groups,
            sets: sets,
            chosenSet: chosenSet,
            folded: folded,
            phone: phone,
            queueRows: queueRows,
          );
          // What the floor says above its two views: the factory's own
          // troubles, then any submission of drafts waiting for one person's
          // approval, then the assembly line and the queue.
          //
          // Health is page content and scrolls with the rest: as a fixed
          // sibling of the line it would steal height from a rack that cannot
          // shrink, and at a doubled text scale that overflows instead of
          // scrolling (legibility spec D8).
          final header = <Widget>[
            if (isNarrow && banner != null) ...[
              banner,
              const SizedBox(height: Space.s16),
            ],
            // A link that named an item this host does not have says so, in one
            // line, rather than opening nothing and saying nothing (D10).
            if (widget.missingItem != null) ...[
              Notice(text: widget.missingItem!),
              const SizedBox(height: Space.s8),
            ],
            if (model.health.isNotEmpty) ...[
              _healthSection(model),
              const SizedBox(height: Space.s16),
            ],
            if (_modelsOutcome case final report?) ...[
              // What a bulk model change did, said where the person sent it
              // (§7). It is one fact about the floor, so it sits above the
              // line rather than on any one order.
              RouteChangeOutcome(
                report: report,
                onRetry: widget.onChangeModels == null
                    ? null
                    : () => unawaited(_openChangeModels(model)),
                onClose: () => setState(() => _modelsOutcome = null),
              ),
              const SizedBox(height: Space.s16),
            ],
            if (_shownView == FloorView.list) ...[
              for (final ask in _submissionAsks(model)) ...[
                ask,
                const SizedBox(height: Space.s12),
              ],
              if (_planChangesOf(model) case final waiting
                  when waiting.isNotEmpty) ...[
                PlanChangesCard(
                  orders: waiting,
                  now: widget.now,
                  // Reviewing starts nothing, so a paused factory allows it.
                  onOpen: (order) => _selectOrder(
                    order,
                    openSheet: !_panelShows && !_detailOn,
                    scrollToAsk: true,
                  ),
                ),
                const SizedBox(height: Space.s12),
              ],
            ],
          ];
          // The view's own content. The list draws its empty state in place,
          // while Factory view draws its own states (D8, §7).
          final body = switch (_shownView) {
            FloorView.list => isEmpty ? _emptyBody(emptyMessage) : list,
            FloorView.factory => _factoryView(model),
          };
          // The list sits closer to its header than Factory view does.
          final gap = _shownView == FloorView.list ? Space.s12 : Space.s16;
          final floorBody = isWide
              ? Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Expanded(
                      child: SingleChildScrollView(
                        key: _viewportKey,
                        controller: _bodyScroll,
                        child: Padding(
                          padding: const EdgeInsets.all(Space.s16),
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              ...header,
                              SizedBox(height: gap),
                              body,
                            ],
                          ),
                        ),
                      ),
                    ),
                    if (rack != null) _rackStrip(rack, constraints),
                  ],
                )
              : SingleChildScrollView(
                  key: _viewportKey,
                  controller: _bodyScroll,
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Padding(
                        padding: const EdgeInsets.all(Space.s16),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            ...header,
                            SizedBox(height: gap),
                            body,
                          ],
                        ),
                      ),
                      ?rack,
                    ],
                  ),
                );

          if (column) {
            final listed = floorColumnGroups(groups);
            return _column(
              context,
              model,
              width: width,
              groups: listed,
              sets: sets,
              chosenSet: chosenSet,
              banner: banner,
              empty: isEmpty ? emptyMessage : null,
              children: header,
              queueRows: queueRows,
            );
          }

          if (phone) {
            return _phone(
              context,
              model,
              groups: groups,
              sets: sets,
              chosenSet: chosenSet,
              header: header,
              body: isEmpty ? _emptyBody(emptyMessage) : list,
              hasRack: rack != null,
            );
          }

          final selectedOrder = model.selectedOrder;
          // The item is pinned to the side (D6) only where there is a side to
          // pin to: at `Layout.medium` and up, on a Floor that was given
          // something to build the item with. The same inspector follows
          // a selection from the List, Timeline or Queue.
          final showPinnedPanel =
              isWide &&
              widget.pinned &&
              selectedOrder != null &&
              widget.itemBuilder != null &&
              // A link that named a missing item opens nothing (D10).
              widget.missingItem == null;

          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              top,
              _healthLine(),
              if (_shownView == FloorView.list) _chipsLine(model, chosenSet),
              if (state == StateKind.stale)
                Padding(
                  padding: const EdgeInsets.fromLTRB(
                    Space.s16,
                    Space.s8,
                    Space.s16,
                    0,
                  ),
                  child: Row(
                    children: [
                      Expanded(
                        child: StateMessage.stale(
                          age: widget.staleAge ?? '1m',
                          detail: widget.stateDetail,
                        ),
                      ),
                      if (widget.onRetry != null) ...[
                        const SizedBox(width: Space.s12),
                        Btn('Try again', onTap: widget.onRetry),
                      ],
                    ],
                  ),
                ),
              Expanded(
                child: showPinnedPanel
                    ? Row(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          Expanded(child: floorBody),
                          const Hairline.vertical(),
                          SizedBox(
                            width: Layout.inspectorFloor,
                            child: _pinnedPanel(selectedOrder),
                          ),
                        ],
                      )
                    : floorBody,
              ),
            ],
          );
        },
      ),
    );
  }

  /// Whether the list is the column beside an item's page (W1), or — between
  /// [Layout.narrow] and [Layout.medium] — alone until a row is opened (W10).
  /// Factory view keeps the whole page (W7).
  bool get _columnOn => _detailOn && _shownView == FloorView.list;

  /// The item the page beside the list draws when the address names none: the
  /// first of the first group that holds one, kept once drawn so a new order
  /// never swaps the page under the person (W5).
  (String, String)? _drawn;

  (String, String)? _firstOf(List<FloorListGroup> groups, Set<String> folded) {
    for (final openOnly in const [true, false]) {
      for (final group in groups) {
        if (openOnly && folded.contains(group.key)) continue;
        for (final row in group.rows) {
          return (row.order.host, row.order.item.id);
        }
      }
    }
    return null;
  }

  Widget _column(
    BuildContext context,
    FloorModel model, {
    required double width,
    required List<Widget> children,
    List<FloorListGroup> groups = const [],
    List<FloorSet> sets = const [],
    FloorSet? chosenSet,
    Widget? banner,
    Widget? empty,
    Widget? state,
    List<FloorListRow>? queueRows,
  }) {
    final split = SplitFrame.fits(width);
    final folded = floorColumnFolded(groups, _foldOverrides);
    var target = _detailTarget;
    if (split && target == null) {
      final drawn = _drawn;
      target = drawn != null && widget.itemPageFor!(drawn.$1, drawn.$2) != null
          ? drawn
          : _firstOf(groups, folded);
      _drawn = target;
    } else if (split) {
      _drawn = target;
    }
    final page = target == null
        ? null
        : widget.itemPageFor!(target.$1, target.$2);
    final open = groups.fold(
      0,
      (total, group) =>
          total +
          group.rows.where((row) => row.group != FloorWaitGroup.merged).length,
    );
    final scope = TopBarScope.maybeOf(context);
    // The bar says where this is: Work, and the item whose page is drawn.
    final shown = page == null
        ? null
        : model.allOrders
              .followedBy(model.pausedOrders)
              .where((o) => (o.host, o.item.id) == target)
              .firstOrNull;
    final place = scope?.bar(
      title: shown != null ? shown.item.title : 'Work',
      parentLabel: shown == null ? null : 'Work',
      // The path back closes the page the person opened.
      onParent: shown != null && _detailTarget != null
          ? () {
              setState(() => _detailTarget = null);
              widget.onCloseOrder?.call();
            }
          : null,
      actions: _barActions(model),
      // A place's facts say something of the place: with an item open the
      // path names the item, and the count would read as the item's.
      facts: [
        if (state == null && shown == null)
          Text(
            '$open open',
            style: Ember.of(context).small.tint(Ember.of(context).muted),
          ),
      ],
    );
    // The page's own bar entries would take the place of the path.
    Widget quiet(Widget child) => PageBarScope.muted(child: child);
    // Between the two widths an opened item takes the page; the bar's *Work*
    // is the way back.
    if (!split && page != null) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          ?place,
          Expanded(
            child: FadeOnChange(on: target, child: quiet(page)),
          ),
        ],
      );
    }
    // The workers are under the list and not in it, so they stay where they
    // are however long it is and whatever it says (W8).
    final list = LayoutBuilder(
      builder: (context, column) => Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _columnHeader(
            context,
            model,
            count: state == null ? open : null,
            sets: sets,
            chosenSet: chosenSet,
          ),
          ?_columnFacts(model, chosenSet),
          if (widget.state == StateKind.stale)
            Padding(
              padding: const EdgeInsets.fromLTRB(
                Space.s16,
                0,
                Space.s16,
                Space.s8,
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  StateMessage.stale(
                    age: widget.staleAge ?? '1m',
                    detail: widget.stateDetail,
                  ),
                  if (widget.onRetry != null)
                    Btn('Try again', onTap: widget.onRetry),
                ],
              ),
            ),
          Expanded(
            child: SingleChildScrollView(
              key: _viewportKey,
              controller: _bodyScroll,
              child: Padding(
                padding: const EdgeInsets.fromLTRB(
                  Space.s8,
                  0,
                  Space.s8,
                  Space.s16,
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    ?banner,
                    ...children,
                    if (state != null && !split) state,
                    if (empty != null && !split)
                      Padding(
                        padding: const EdgeInsets.all(Space.s16),
                        child: empty,
                      ),
                    if (state == null && empty == null)
                      _floorList(
                        model,
                        isWide: split,
                        isNarrow: false,
                        groups: groups,
                        sets: sets,
                        chosenSet: chosenSet,
                        folded: folded,
                        phone: false,
                        column: true,
                        shown: target,
                        queueRows: queueRows,
                      ),
                  ],
                ),
              ),
            ),
          ),
          ConstrainedBox(
            constraints: BoxConstraints(maxHeight: column.maxHeight * 0.5),
            child: _workersGroup(model),
          ),
        ],
      ),
    );
    final blank = state ?? empty;
    final body = !split
        ? list
        : SplitFrame(
            list: list,
            // The page of another item fades in; the list stays as it is.
            page: FadeOnChange(
              on: target ?? 'none',
              child: blank != null
                  ? _centeredState(blank)
                  : quiet(
                      page ??
                          _centeredState(_stateMessage(StateKind.empty, model)),
                    ),
            ),
          );
    if (place == null) return body;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        place,
        Expanded(child: body),
      ],
    );
  }

  /// The list's head: how many items are open and the one filter, with *New*
  /// and the floor's more actions when no shell bar stands above.
  Widget _columnHeader(
    BuildContext context,
    FloorModel model, {
    int? count,
    List<FloorSet> sets = const [],
    FloorSet? chosenSet,
  }) {
    final underBar = _underBar(context);
    final filter = _filterMenu(model, sets, chosenSet);
    final newWork = widget.onNewWorkOrder;
    final choices = <MenuChoice>[
      if (!underBar)
        MenuChoice(
          'Factory view',
          'The timeline and what waits for what',
          onSelect: () => _showView(FloorView.factory),
        ),
      ..._floorChoices(model),
    ];
    final more = Menu(
      choices: choices,
      anchor: (context, toggle) => IconBtn(
        Glyphs.ellipsis,
        tooltip: 'More floor actions',
        onTap: toggle,
      ),
    );
    return ListHeader(
      title: count == null ? 'Work' : '$count open',
      actions: [
        ?filter,
        if (!underBar && newWork != null)
          IconBtn(Glyphs.plus, tooltip: 'New work item', onTap: newWork),
        if (!underBar && choices.isNotEmpty) more,
      ],
    );
  }

  bool _underBar(BuildContext context) =>
      TopBarScope.maybeOf(context) != null &&
      MediaQuery.sizeOf(context).width >= Layout.narrow;

  /// The factory's state under the list's head (W7): whether it runs, its
  /// lanes, today's spend, and the filters in force, each with the way out of
  /// it. Null when there is nothing to say.
  Widget? _columnFacts(FloorModel model, FloorSet? chosenSet) {
    final e = Ember.of(context);
    final spend = model.spend;
    final underBar = _underBar(context);
    final facts = <Widget>[
      FloorHealthBar(health: widget.health),
      ..._pausedLines(model),
      if (!underBar && spend != null && spend.spentUSD > 0)
        Text(
          '\$${spend.spentUSD.toStringAsFixed(2)} today',
          style: e.monoSmall.tint(e.muted),
        ),
      ..._filterChips(model, set: chosenSet),
    ];
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.s16, 0, Space.s16, Space.s4),
      child: Wrap(
        spacing: Space.s12,
        runSpacing: Space.s4,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: facts,
      ),
    );
  }

  /// The workers at the foot of the column (W8): folded until asked for, with
  /// how many are running on the label. While the factory has not been read
  /// they are said to be unknown rather than none.
  Widget _workersGroup(FloorModel model) {
    final unread = _isUnread(widget.state);
    final folded = _foldOverrides[floorWorkersGroupKey] ?? true;
    return _workerRack(
      model,
      openSheet: false,
      pinHeader: true,
      unread: unread,
      open: !folded,
      summary: unread ? '' : model.rackSummary.line,
      onToggle: () => _toggleGroup(floorWorkersGroupKey, {
        if (folded) floorWorkersGroupKey,
      }),
    );
  }

  /// Whether the last build was a phone's, so the scroll offset is carried
  /// across the width change.
  bool? _wasPhone;

  void _keepOffset(bool phone) {
    final was = _wasPhone;
    _wasPhone = phone;
    if (was == null || was == phone || !_bodyScroll.hasClients) return;
    final at = _bodyScroll.positions.first.pixels;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || !_bodyScroll.hasClients) return;
      final position = _bodyScroll.positions.last;
      position.jumpTo(at.clamp(0, position.maxScrollExtent));
    });
  }

  /// Work's phone page: the large title, its buttons, and [children] under it.
  Widget _phonePage(
    BuildContext context,
    FloorModel model, {
    required List<FloorSet> sets,
    required FloorSet? chosenSet,
    required List<Widget> children,
  }) {
    final newWork = widget.onNewWorkOrder;
    final alone = NewScope.maybeOf(context) == null;
    final controls = _floorChoices(model);
    final choices = <MenuChoice>[
      MenuChoice(
        'Filter',
        'Narrow the list to a set, project or host',
        onSelect: () =>
            unawaited(_openPhoneFilters(context, model, sets, chosenSet)),
      ),
      MenuChoice(
        'Factory view',
        'The timeline and what waits for what',
        onSelect: () => _showView(FloorView.factory),
      ),
      if (controls.isNotEmpty)
        MenuChoice(
          'Factory controls',
          'Review drafts, change models, pause or resume',
          onSelect: () => unawaited(_openPhoneControls(context, model)),
        ),
    ];
    return LargeTitleScaffold(
      title: 'Work',
      controller: _bodyScroll,
      scrollKey: _viewportKey,
      actions: [
        Menu(
          choices: choices,
          anchor: (context, toggle) => TitleButton(
            Glyphs.ellipsis,
            tooltip: 'More floor actions',
            onTap: toggle,
          ),
        ),
        if (alone && newWork != null)
          NewButton([newWorkItemChoice(newWork)], large: true),
      ],
      slivers: [
        SliverToBoxAdapter(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: children,
          ),
        ),
      ],
    );
  }

  Future<void> _openPhoneFilters(
    BuildContext context,
    FloorModel model,
    List<FloorSet> sets,
    FloorSet? chosenSet,
  ) => Sheet.show<void>(
    context,
    Sheet(
      title: 'Filters',
      child: Builder(
        builder: (sheet) {
          void pick(VoidCallback choose) {
            Navigator.pop(sheet);
            choose();
          }

          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              if (sets.isNotEmpty) ...[
                const Label('Sets'),
                const SizedBox(height: Space.s8),
                Rows([
                  RowItem(
                    name: 'All items',
                    description: '',
                    selected: chosenSet == null,
                    onTap: () => pick(() => setState(() => _set = null)),
                  ),
                  for (final set in sets)
                    RowItem(
                      name: set.title,
                      description: set.words,
                      selected:
                          chosenSet?.host == set.host &&
                          chosenSet?.id == set.id,
                      onTap: () => pick(() => setState(() => _set = set)),
                    ),
                ]),
                const SizedBox(height: Space.s16),
              ],
              if (widget.onSelectHost != null && model.hosts.length > 1) ...[
                const Label('Host'),
                const SizedBox(height: Space.s8),
                Rows([
                  RowItem(
                    name: 'All hosts',
                    description: '',
                    selected: widget.hostFilter == null,
                    onTap: () => pick(() => widget.onSelectHost?.call(null)),
                  ),
                  for (final each in model.hosts)
                    RowItem(
                      name: each.host,
                      description: '',
                      selected: each.host == widget.hostFilter,
                      onTap: () =>
                          pick(() => widget.onSelectHost?.call(each.host)),
                    ),
                ]),
                const SizedBox(height: Space.s16),
              ],
              if (widget.onSelectProject != null &&
                  model.projects.length > 1) ...[
                const Label('Project'),
                const SizedBox(height: Space.s8),
                Rows([
                  RowItem(
                    name: 'All projects',
                    description: '',
                    selected: model.projectFilter == null,
                    onTap: () => pick(() => widget.onSelectProject?.call(null)),
                  ),
                  for (final name in model.projects)
                    RowItem(
                      name: name,
                      description: '',
                      selected: name == model.projectFilter,
                      onTap: () =>
                          pick(() => widget.onSelectProject?.call(name)),
                    ),
                ]),
              ],
            ],
          );
        },
      ),
    ),
  );

  Future<void> _openPhoneControls(BuildContext context, FloorModel model) =>
      Sheet.show<void>(
        context,
        Sheet(
          title: 'Factory controls',
          child: Builder(
            builder: (sheet) => Rows([
              for (final choice in _floorChoices(model))
                RowItem(
                  name: choice.name,
                  description: choice.explanation,
                  onTap: () {
                    Navigator.pop(sheet);
                    choice.onSelect?.call();
                  },
                ),
            ]),
          ),
        ),
      );

  /// Work on a phone (Studio redesign D16): the title, the list under it and
  /// the workers in one line at its foot. Factory view is pushed over it, and a
  /// selected item's page covers it while the list stays mounted underneath.
  Widget _phone(
    BuildContext context,
    FloorModel model, {
    required List<FloorListGroup> groups,
    required List<FloorSet> sets,
    required FloorSet? chosenSet,
    required List<Widget> header,
    required Widget body,
    required bool hasRack,
  }) {
    final e = Ember.of(context);
    final state = widget.state;
    final spend = model.spend;
    final needs = needsYouOf(model.allOrders);
    final open = groups.fold(
      0,
      (total, group) =>
          total +
          group.rows.where((row) => row.group != FloorWaitGroup.merged).length,
    );
    var said = '$open open';
    if (needs > 0) {
      said += ' \u00B7 $needs ${needs == 1 ? 'needs' : 'need'} you';
    }
    const inset = EdgeInsets.symmetric(horizontal: Space.s16);
    final chips = _filterChips(model, set: chosenSet);
    final list = _phonePage(
      context,
      model,
      sets: sets,
      chosenSet: chosenSet,
      children: [
        Padding(
          padding: inset,
          child: Row(
            children: [
              Expanded(child: Text(said, style: e.small.tint(e.muted))),
              if (spend != null && spend.spentUSD > 0)
                Text(
                  '\$${spend.spentUSD.toStringAsFixed(2)} today',
                  style: e.mono.tint(e.muted),
                ),
            ],
          ),
        ),
        if (chips.isNotEmpty)
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Space.s16,
              Space.s8,
              Space.s16,
              0,
            ),
            child: Wrap(
              spacing: Space.s12,
              runSpacing: Space.s4,
              children: chips,
            ),
          ),
        _healthLine(),
        if (state == StateKind.stale)
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Space.s16,
              Space.s8,
              Space.s16,
              0,
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                StateMessage.stale(
                  age: widget.staleAge ?? '1m',
                  detail: widget.stateDetail,
                ),
                if (widget.onRetry != null)
                  Btn('Try again', onTap: widget.onRetry),
              ],
            ),
          ),
        if (header.isNotEmpty)
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Space.s16,
              Space.s12,
              Space.s16,
              0,
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: header,
            ),
          ),
        body,
        if (hasRack) _rackLine(context, model),
        const SizedBox(height: Space.s32),
      ],
    );

    final factory = _shownView == FloorView.factory
        ? PhoneBack(
            label: 'Work',
            onBack: () => _showView(FloorView.list),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Padding(
                  padding: const EdgeInsets.symmetric(horizontal: Space.s8),
                  child: Row(
                    children: [
                      BackLink('Work', onTap: () => _showView(FloorView.list)),
                      const Spacer(),
                    ],
                  ),
                ),
                Expanded(
                  child: SingleChildScrollView(
                    padding: const EdgeInsets.all(Space.s16),
                    child: _factoryView(model),
                  ),
                ),
              ],
            ),
          )
        : null;
    final page = _phoneItemPage(context);
    return Stack(
      fit: StackFit.expand,
      children: [
        Offstage(offstage: page != null || factory != null, child: list),
        ?factory,
        ?page,
      ],
    );
  }

  Widget? _phoneItemPage(BuildContext context) {
    final target = _detailTarget;
    if (!_detailOn || target == null) return null;
    final page = widget.itemPageFor?.call(target.$1, target.$2);
    if (page == null) return null;
    return PhoneBack(
      label: 'Work',
      onBack: () {
        setState(() => _detailTarget = null);
        widget.onCloseOrder?.call();
      },
      child: page,
    );
  }

  /// The worker rack as one line: a phone has no room for it, so a tap opens
  /// it in a sheet.
  Widget _rackLine(BuildContext context, FloorModel model) => Padding(
    padding: const EdgeInsets.fromLTRB(Space.s16, Space.s16, Space.s16, 0),
    child: Rows([
      RowItem(
        name: 'Workers',
        description: model.rackSummary.line,
        onTap: () => unawaited(_openRack(context)),
      ),
    ]),
  );

  Future<void> _openRack(BuildContext context) async {
    _publishView();
    // Its own flag: a lane tapped in it opens the item's sheet as it closes.
    _rackSheetOpen = true;
    await Sheet.showLive<void>(
      context,
      listenable: _view,
      build: (context) => Sheet(
        title: 'Workers',
        fullHeightNarrow: true,
        child: _workerRack(
          _view.value.model,
          openSheet: !_detailOn,
          inSheet: true,
        ),
      ),
    );
    _rackSheetOpen = false;
  }

  bool _rackSheetOpen = false;

  Widget _centeredState(Widget child) => LayoutBuilder(
    builder: (context, box) => SingleChildScrollView(
      child: ConstrainedBox(
        constraints: BoxConstraints(minHeight: box.maxHeight),
        child: Center(
          child: Padding(
            padding: const EdgeInsets.all(Space.s24),
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: Layout.reading),
              child: child,
            ),
          ),
        ),
      ),
    ),
  );

  StateMessage _stateMessage(StateKind state, FloorModel model) {
    final retry = StateAction('Try again', onTap: widget.onRetry ?? () {});
    final defaultHost = model.hosts.isNotEmpty
        ? model.hosts.first.host
        : 'local';
    return switch (state) {
      StateKind.loading => const StateMessage.loading(
        shape: LoadingShape.rows,
        lines: 4,
      ),
      StateKind.empty => StateMessage.empty(
        message: widget.stateDetail ?? 'No active work items.',
        action: StateAction(
          widget.onNewWorkOrder != null ? 'New work item' : 'Try again',
          onTap: widget.onNewWorkOrder ?? widget.onRetry ?? () {},
        ),
      ),
      StateKind.stale => StateMessage.stale(
        age: widget.staleAge ?? '1m',
        detail: widget.stateDetail,
      ),
      StateKind.error => StateMessage.error(
        message: widget.stateDetail ?? 'Work could not be read.',
        retry: retry,
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: defaultHost,
        lastSeen: widget.staleAge,
        action: widget.onRetry != null ? retry : null,
      ),
      StateKind.unauthorized => StateMessage.unauthorized(
        host: widget.stateDetail,
      ),
      StateKind.planned => const StateMessage.planned(
        name: 'Work',
        note: 'Not built yet.',
      ),
    };
  }

  /// The Floor's one health line (D9), drawn under the telemetry bar in every
  /// state the screen can be in — including an empty floor and a failed read,
  /// where "is the factory running" is exactly what a person wants to know.
  /// The list does not draw it, so it is never missing because no rows exist.
  Widget _healthLine() => Padding(
    padding: const EdgeInsets.fromLTRB(Space.s16, Space.s8, Space.s16, 0),
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        FloorHealthBar(health: widget.health),
        ..._pausedLines(widget.model),
      ],
    ),
  );

  /// One line for each provider that is paused, above the list, with the way
  /// to see it.
  List<Widget> _pausedLines(FloorModel model) {
    final inference = widget.inference;
    if (inference == null) return const [];
    final open = widget.onOpenInference;
    return [
      for (final host in model.hosts)
        if (widget.hostFilter == null || widget.hostFilter == host.host)
          for (final line in inference.pausedLines(host.host))
            Padding(
              padding: const EdgeInsets.only(top: Space.s4),
              child: AttentionLine(
                line,
                action: 'See',
                onAction: open == null ? null : () => open(0),
              ),
            ),
    ];
  }

  /// The factory's own troubles, drawn under the telemetry bar (legibility spec
  /// D8): nothing at all when there are no rows, because a healthy factory has
  /// nothing to say and a bridge that does not report health is not shown as
  /// either health or trouble.
  Widget _healthSection(FloorModel model) {
    if (model.health.isEmpty) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.s16, Space.s12, Space.s16, 0),
      child: FloorHealthCards(
        rows: model.health,
        onOpenHostUpdate: widget.onOpenHostUpdate,
        onPause: widget.onPauseRunningWork == null ? null : _pauseRunningWork,
        onOpenItem: widget.onSelectOrder,
      ),
    );
  }

  /// Asks the host's drain to pause the Factory worker turns it waits for,
  /// after a sheet that says what it does and names how many turns stop (fast
  /// restart, R5/R8).
  ///
  /// A host that reports its update without letting this Studio ask is shown
  /// the command to run there instead, as the Daemon update panel does — the
  /// sheet never offers an action the host would refuse.
  Future<void> _pauseRunningWork(HealthPause pause) async {
    final ask = widget.onPauseRunningWork;
    if (ask == null) return;
    final turns = pause.turns;
    final turnWord = turns == 1 ? 'turn' : 'turns';
    final confirmed = await Sheet.show<bool>(
      context,
      Sheet(
        title: pause.permitted
            ? 'Pause $turns running $turnWord on ${pause.host}?'
            : 'Pause the running work on ${pause.host}',
        actions: [Btn('Cancel', onTap: () => Navigator.maybePop(context))],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (pause.permitted) ...[
              Text(
                'Each of the $turns worker $turnWord stops after its current '
                'tool call and carries on with the same step on the new build. '
                'No round is spent.',
              ),
              const SizedBox(height: Space.s16),
              Align(
                alignment: Alignment.centerLeft,
                child: Btn.primary(
                  'Pause $turns $turnWord',
                  onTap: () => Navigator.maybePop(context, true),
                ),
              ),
            ] else ...[
              Text(
                'This host reports its update but does not let this Studio ask '
                'for a yield. Run this on ${pause.host}:',
              ),
              const SizedBox(height: Space.s8),
              Text(
                'marshal daemon restart --yield-drain ${pause.drainId}',
                style: Ember.of(context).mono,
              ),
            ],
          ],
        ),
      ),
    );
    if (confirmed != true) return;
    await ask(pause);
  }

  /// Whether [state] says the orders were not read: loading, an error, an
  /// unreachable or refusing host, or a floor not built. The orders in the
  /// model then say nothing about the floor, so nothing counts them.
  static bool _isUnread(StateKind? state) =>
      state == StateKind.loading ||
      state == StateKind.error ||
      state == StateKind.unavailable ||
      state == StateKind.unauthorized ||
      state == StateKind.planned;

  /// The one bar above the Floor: the compact bar below `Layout.narrow`, the
  /// wide one above it, with the shell's own chrome when the screen is under
  /// a [TopBarScope]. With no scope — the Floor's own widget tests and the
  /// gallery — the screen is the whole window and draws the bar itself.
  Widget _bar(
    BuildContext context,
    FloorModel model, {
    required bool showPrimaryAction,
    bool showAttention = true,
  }) {
    // The list's own header says Work, with its count and grouping; the bar
    // repeats it only where it has no header beside it (Factory view) or
    // is the compact bar, which has no room for a header of its own.
    final compact = MediaQuery.sizeOf(context).width < Layout.narrow;
    final title = _shownView == FloorView.factory
        ? 'Factory view'
        : (_shownView == FloorView.list && !compact ? '' : 'Work');
    // N9: the attention line ("N running · N queued") is not repeated over
    // Factory view, whichever bar draws it.
    final subtitle = showAttention && _shownView != FloorView.factory
        ? attentionLine(model.allOrders)
        : null;
    final extras = [
      for (final h in model.hosts)
        HostChip(
          label: '${h.host} ${h.threads}',
          status: _hostStatus(h),
          tooltip: _hostTooltip(
            h,
            lanes: h.host == model.queueHost ? model.lanes.length : null,
            held: h.host == model.queueHost ? model.held : null,
          ),
          // A chip already showing narrows back to every host: the bar is the
          // host selection here, and it must offer the way back
          // (remote-studio F06).
          // Under the bar the filter is the one way to narrow.
          onTap: widget.onSelectHost != null && !_underBar(context)
              ? () => widget.onSelectHost!(
                  widget.hostFilter == h.host ? null : h.host,
                )
              : null,
        ),
    ];
    final facts = const <Widget>[];
    final actions = <Widget>[
      if (showPrimaryAction) ?_workOrderAction(model),
      ?_factoryViewButton(),
    ];
    final scope = TopBarScope.maybeOf(context);
    // Under the shell's one bar, *New* is the bar's, as are the spend and the
    // plan usage. The views, the filter and the factory's controls are the
    // page's, and are the same ones the list puts there.
    if (scope != null && !compact) {
      final factory = _shownView == FloorView.factory;
      return scope.bar(
        title: factory ? 'Factory view' : 'Work',
        parentLabel: factory ? 'Work' : null,
        onParent: factory ? () => _showView(FloorView.list) : null,
        // N9: the attention line ("N running") is not repeated over Factory
        // view.
        subtitle: factory ? null : subtitle,
        extras: extras,
        actions: _barActions(model),
      );
    }
    final bar = scope != null
        ? scope.bar(
            title: title,
            subtitle: subtitle,
            extras: extras,
            facts: facts,
            actions: actions,
          )
        : TopBar(
            compact: MediaQuery.sizeOf(context).width < Layout.narrow,
            title: title,
            subtitle: subtitle,
            extras: extras,
            facts: facts,
            actions: actions,
          );
    return bar;
  }

  /// The top bar's work-order actions: the primary button that starts one,
  /// and the menu beside it for the actions that are not the one primary —
  /// approving drafts together, re-pointing the models on the work already in
  /// flight, and pausing or resuming the factory.
  Widget? _workOrderAction(FloorModel model) {
    final newWork = widget.onNewWorkOrder;
    final primary = newWork == null
        ? null
        : Btn.primary('New work item', onTap: newWork);
    final choices = _floorChoices(model);
    if (choices.isEmpty) return primary;
    final menu = Menu(
      choices: choices,
      anchor: (context, toggle) => IconBtn(
        Glyphs.chevron_down,
        tooltip: 'More floor actions',
        onTap: toggle,
      ),
    );
    if (primary == null) return menu;
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        primary,
        const SizedBox(width: Space.s8),
        menu,
      ],
    );
  }

  /// The page's actions in the bar: what it is narrowed to, and the factory's
  /// controls. Approving drafts is left to the list's own ask while one ask
  /// covers them all; the queue draws none.
  List<Widget> _barActions(FloorModel model) {
    final choices = _floorChoices(
      model,
      approve: _submissionAsks(model).length >= 2,
    );
    return [
      ?_factoryViewButton(),
      if (choices.isNotEmpty)
        Menu(
          icon: true,
          choices: choices,
          anchor: (context, toggle) => IconBtn(
            Glyphs.slider_horizontal_3,
            tooltip: 'Factory controls',
            onTap: toggle,
          ),
        ),
    ];
  }

  /// The factory's controls: what is done to the floor as a whole.
  List<MenuChoice> _floorChoices(FloorModel model, {bool approve = true}) {
    final together = widget.onApproveTogether;
    final changeModels = widget.onChangeModels;
    final pause = widget.onPause;
    final resume = widget.onResume;
    final choices = <MenuChoice>[
      if (approve && together != null && _draftsOf(model).length >= 2)
        MenuChoice(
          'Review drafts',
          'Read the waiting drafts, and approve them one by one or together',
          onSelect: () => together(null),
        ),
      if (changeModels != null && model.changeableItems > 0)
        MenuChoice(
          'Change models…',
          'Re-point a model on every work item already in flight, without '
              'cancelling a turn',
          onSelect: () => unawaited(_openChangeModels(model)),
        ),
      // A paused floor offers resuming here and in the banner above it, which
      // is the one thing a paused host needs a person to do (factory-pause).
      if (model.paused && resume != null)
        MenuChoice(
          'Resume the factory',
          'Admit new work again; work already in flight is not affected',
          onSelect: () => unawaited(_openPauseSheet(model)),
        ),
      if (!model.paused && pause != null)
        MenuChoice(
          'Pause the factory',
          'Start no new step until a person resumes it; running turns settle',
          onSelect: () => unawaited(_openPauseSheet(model)),
        ),
    ];
    return choices;
  }

  /// Opens the change-models sheet (factory-model-routes) over the floor's own
  /// routes and items, and keeps what it answers so the floor reports it.
  ///
  /// The result is a fact about the floor, not one order's, so it is drawn
  /// above the assembly line rather than on a card.
  Future<void> _openChangeModels(FloorModel model) async {
    final send = widget.onChangeModels;
    if (send == null) return;
    // The host's models are read when the sheet opens, not on every rebuild of
    // the floor: a picker with nothing in it still lets a person type a ref.
    var models = widget.models;
    if (models.isEmpty && widget.readModels != null) {
      try {
        models = await widget.readModels!();
      } catch (_) {
        models = const [];
      }
    }
    if (!mounted) return;
    final report = await showRouteChangeSheet(
      context,
      RouteChangeSheet(
        current: model.routesInForce,
        itemCount: model.changeableItems,
        models: models,
        onSubmit: send,
      ),
    );
    if (report == null || !mounted) return;
    // A change the bridge refused somewhere is said where the person can act on
    // it, which is the floor they just left (§7), and it stays until dismissed.
    setState(() => _modelsOutcome = report);
  }

  /// What the last change-models action did, or null before one answered.
  RouteChangeReport? _modelsOutcome;

  /// Opens the pause or the resume sheet (factory-pause): one field for the
  /// person's reason and one action, which confirms with or without words.
  Future<void> _openPauseSheet(FloorModel model) async {
    final paused = model.paused;
    final send = paused ? widget.onResume : widget.onPause;
    if (send == null) return;
    await Sheet.show<void>(
      context,
      Sheet(
        title: paused
            ? _FactoryPauseSheet.resumeTitle
            : _FactoryPauseSheet.pauseTitle,
        child: _FactoryPauseSheet(paused: paused, send: send),
      ),
    );
  }

  /// The standing banner a paused floor draws: who halted the factory and why,
  /// and the one control that ends it.
  ///
  /// It is page-level chrome rather than a row of the line, because a paused
  /// host is a fact about every order: nothing new starts anywhere until it is
  /// lifted (factory-pause §4).
  Widget _pauseBanner(FloorModel model) {
    final e = Ember.of(context);
    final resume = widget.onResume;
    final copy = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text('The factory is paused', style: e.bodyStrong),
        const SizedBox(height: Space.s2),
        Text(
          model.pauseWords ?? 'Paused by operator',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s2),
        Text(
          'Work already running finishes its turn. Nothing new '
          'starts until you resume it.',
          style: e.small.tint(e.muted),
        ),
      ],
    );
    final resumeButton = resume == null
        ? null
        : Btn('Resume', onTap: () => unawaited(_openPauseSheet(model)));
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Space.s16,
        Space.s8,
        Space.s16,
        Space.s8,
      ),
      child: Box(
        tone: BoxTone.attention,
        child: LayoutBuilder(
          builder: (context, box) {
            // A narrow banner gives the copy the full width and puts Resume
            // under it: beside the copy the button squeezes the words into a
            // tall column that overflows a phone at a doubled text scale
            // (legibility D10).
            if (box.maxWidth < Layout.narrow) {
              return Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  copy,
                  if (resumeButton != null) ...[
                    const SizedBox(height: Space.s8),
                    Align(alignment: Alignment.centerLeft, child: resumeButton),
                  ],
                ],
              );
            }
            return Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Expanded(child: copy),
                if (resumeButton != null) ...[
                  const SizedBox(width: Space.s12),
                  resumeButton,
                ],
              ],
            );
          },
        ),
      ),
    );
  }

  /// The drafts of the host whose queue the Floor reads: the orders still
  /// waiting for an approval. They are the ones "Approve drafts together"
  /// covers, so the entry and the sheet count the same set.
  List<FloorOrderSummary> _draftsOf(FloorModel model) {
    final host = model.queueHost;
    return [
      for (final order in model.allOrders)
        if (order.item.state == 'draft' && (host == null || order.host == host))
          order,
    ];
  }

  /// The orders whose plan change waits for the person, on the host
  /// [_draftsOf] reads, oldest first.
  List<FloorOrderSummary> _planChangesOf(FloorModel model) {
    final host = model.queueHost;
    return planChangesOldestFirst([
      for (final order in model.allOrders)
        if (order.planChange != null && (host == null || order.host == host))
          order,
    ]);
  }

  /// One ask per submission of drafts (queue spec §5.4, §8), plus one ask for
  /// any drafts made on their own without a submission: the plans the person
  /// can still approve.
  List<Widget> _submissionAsks(FloorModel model) {
    final approve = widget.onApproveTogether;
    if (approve == null) return const [];
    final groups = <String, ({String title, int count, String? at})>{};
    var unsubmittedCount = 0;
    String? oldestUnsubmittedAt;
    for (final order in _draftsOf(model)) {
      final at = order.item.createdAt;
      final submission = order.item.submission;
      if (submission == null) {
        unsubmittedCount++;
        oldestUnsubmittedAt = _olderAt(oldestUnsubmittedAt, at);
        continue;
      }
      final held = groups[submission.id];
      groups[submission.id] = (
        title: submission.title,
        count: (held?.count ?? 0) + 1,
        at: _olderAt(held?.at, at),
      );
    }
    return [
      for (final MapEntry(key: id, value: group) in groups.entries)
        AskCard(
          kind: AskKind.approval,
          title:
              '${group.title}: ${group.count == 1 ? '1 plan' : '${group.count} plans'} '
              'to approve',
          waiting: _ageOf(group.at),
          waitingSince: null,
          // Reading a draft starts nothing, so a paused factory still opens
          // it; the review page says why it cannot be approved.
          actions: [
            AskAction(
              'Review the plans',
              primary: true,
              onTap: () => approve(id),
            ),
          ],
        ),
      if (unsubmittedCount > 0)
        AskCard(
          kind: AskKind.approval,
          title: unsubmittedCount == 1
              ? '1 draft to approve'
              : '$unsubmittedCount drafts to approve',
          waiting: _ageOf(oldestUnsubmittedAt),
          waitingSince: null,
          actions: [
            AskAction(
              unsubmittedCount == 1 ? 'Review the draft' : 'Review the drafts',
              primary: true,
              onTap: () => approve(null),
            ),
          ],
        ),
    ];
  }

  /// The earlier of [oldest] and [candidate], ignoring empty timestamps.
  static String? _olderAt(String? oldest, String candidate) {
    if (candidate.isEmpty) return oldest;
    if (oldest == null || oldest.isEmpty || candidate.compareTo(oldest) < 0) {
      return candidate;
    }
    return oldest;
  }

  /// How long a submission has waited, in the design system's words: from the
  /// oldest of its drafts' creation, or "now" when no time could be read.
  String _ageOf(String? at) {
    final parsed = at == null ? null : DateTime.tryParse(at);
    if (parsed == null) return 'now';
    return relativeAge(parsed, widget.now);
  }

  /// The one filter: the sets first, then projects and hosts, as a menu on an
  /// icon button. Null when there is nothing to filter by.
  Widget? _filterMenu(
    FloorModel model,
    List<FloorSet> sets,
    FloorSet? chosenSet,
  ) {
    final project = model.projectFilter;
    final host = widget.hostFilter;
    final byProject = widget.onSelectProject;
    final byHost = widget.onSelectHost;
    final projects =
        byProject != null && (model.projects.length > 1 || project != null);
    final hosts = byHost != null && (model.hosts.length > 1 || host != null);
    final choices = <MenuChoice>[
      for (final set in sets)
        MenuChoice(
          set.title,
          set.words,
          selected: chosenSet?.host == set.host && chosenSet?.id == set.id,
          onSelect: () => setState(
            () => _set = chosenSet?.host == set.host && chosenSet?.id == set.id
                ? null
                : set,
          ),
        ),
      if (projects) ...[
        MenuChoice(
          'All projects',
          'Show work items from every project',
          selected: project == null,
          onSelect: () => byProject(null),
        ),
        for (final name in model.projects)
          MenuChoice(
            name,
            'Show only work items in $name',
            selected: name == project,
            onSelect: () => byProject(name),
          ),
      ],
      if (hosts) ...[
        MenuChoice(
          'All hosts',
          'Show work items from every host',
          selected: host == null,
          onSelect: () => byHost(null),
        ),
        for (final each in model.hosts)
          MenuChoice(
            'Host ${each.host}',
            _hostTooltip(
              each,
              lanes: each.host == model.queueHost ? model.lanes.length : null,
              held: each.host == model.queueHost ? model.held : null,
            ),
            selected: each.host == host,
            onSelect: () => byHost(each.host),
          ),
      ],
    ];
    if (choices.isEmpty) return null;
    return Menu(
      icon: true,
      choices: choices,
      anchor: (context, toggle) => IconBtn(
        Glyphs.line_horizontal_3_decrease,
        tooltip: 'Filter',
        onTap: toggle,
      ),
    );
  }

  /// The line of filter chips for a page that has to say its filters itself:
  /// empty when none is on.
  Widget _chipsLine(FloorModel model, FloorSet? chosenSet) {
    final chips = _filterChips(model, set: chosenSet);
    if (chips.isEmpty) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.s16, 0, Space.s16, Space.s4),
      child: Wrap(spacing: Space.s12, runSpacing: Space.s4, children: chips),
    );
  }

  /// The filters in force, each with the way out of it, for a page that has to
  /// say them itself.
  List<Widget> _filterChips(FloorModel model, {FloorSet? set}) {
    final host = widget.hostFilter;
    final project = model.projectFilter;
    Widget chip(String words, String tooltip, VoidCallback? clear) => Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Flexible(child: Pill(words)),
        if (clear != null)
          IconBtn(Glyphs.xmark, tooltip: tooltip, onTap: clear),
      ],
    );
    return [
      if (set != null)
        chip(
          '${set.title} \u00B7 ${set.words}',
          'Show every item',
          () => setState(() => _set = null),
        ),
      if (host != null)
        chip(
          'Host: $host',
          'Show every host',
          widget.onSelectHost == null ? null : () => widget.onSelectHost!(null),
        ),
      if (project != null)
        chip(
          'Project: $project',
          'Show every project',
          widget.onSelectProject == null
              ? null
              : () => widget.onSelectProject!(null),
        ),
    ];
  }

  /// The bar's Factory view button: a selected Btn on a wide window and an
  /// IconBtn below `Layout.medium`, both saying the same words.
  Widget? _factoryViewButton() {
    final factory = _shownView == FloorView.factory;
    final wide = MediaQuery.sizeOf(context).width >= Layout.medium;
    void toggle() => _showView(factory ? FloorView.list : FloorView.factory);
    if (wide) {
      return Btn('Factory view', selected: factory, onTap: toggle);
    }
    return IconBtn(
      Glyphs.rectangle_on_rectangle,
      tooltip: 'Factory view',
      onTap: toggle,
    );
  }

  /// Moves between the list and Factory view, telling the host so it can start
  /// or stop the timeline reads.
  void _showView(FloorView view) {
    if (view == _shownView) return;
    _rememberViewOffset();
    setState(() => _shownView = view);
    _restoreViewOffset();
    widget.onViewChanged?.call(view);
  }

  /// The list head's actions when the list draws its own head: the filter and
  /// the floor's more menu, with Factory view when there is no shell bar.
  Widget? _listHeadActions(
    FloorModel model,
    List<FloorSet> sets,
    FloorSet? chosenSet,
  ) {
    final filter = _filterMenu(model, sets, chosenSet);
    final choices = <MenuChoice>[
      if (!_underBar(context))
        MenuChoice(
          _shownView == FloorView.factory ? 'Work' : 'Factory view',
          'The timeline and what waits for what',
          onSelect: () => _showView(
            _shownView == FloorView.factory
                ? FloorView.list
                : FloorView.factory,
          ),
        ),
      ..._floorChoices(model),
    ];
    if (filter == null && choices.isEmpty) return null;
    if (_underBar(context) || choices.isEmpty) return filter;
    final more = Menu(
      choices: choices,
      anchor: (context, toggle) =>
          IconBtn(Glyphs.ellipsis, tooltip: 'More list actions', onTap: toggle),
    );
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        ?filter,
        const SizedBox(width: Space.s4),
        more,
      ],
    );
  }

  /// The factory view: the timeline and the graph, each with its own states.
  Widget _factoryView(FloorModel model) => FloorFactoryView(
    timeline: _timelineSection(model, showRange: false),
    graph: FloorGraph(
      model: model,
      state: widget.queueState,
      stateDetail: widget.queueDetail,
      staleAge: widget.queueStaleAge ?? widget.staleAge,
      onRetry: widget.onRetryQueue ?? widget.onRetry,
      onOpenOrder: widget.onSelectOrder == null
          ? null
          : (host, id) => _openOrderFor(model, host, id),
      chainItem: _queueChainItem,
      onSelectChainItem: _selectChainItem,
    ),
    range: widget.timelineRange,
    onRange: (range) {
      widget.onTimelineRange?.call(range);
    },
  );

  /// The Timeline view (D8): every item's time over the chosen window, grouped
  /// by programme.
  Widget _timelineSection(FloorModel model, {bool showRange = true}) =>
      FloorTimeline(
        groups: widget.timelineGroups,
        range: widget.timelineRange,
        now: widget.now,
        state: widget.timelineState,
        stateDetail: widget.timelineDetail,
        staleAge: widget.timelineStaleAge,
        onRange: widget.onTimelineRange,
        onRetry: widget.onRetryTimeline,
        onNewWorkOrder: widget.onNewWorkOrder,
        host: model.queueHost,
        showRange: showRange,
      );

  void _selectChainItem(String? id) {
    setState(() => _queueChainItem = id);
    widget.onQueueChainChanged?.call(id);
  }

  void _openOrderFor(FloorModel model, String host, String id) {
    final order = _orderIn(model, host, id);
    if (order == null) {
      widget.onSelectProject?.call(null);
      widget.onSelectOrder?.call(host, id);
    } else {
      _selectOrder(order, openSheet: !_panelShows && !_detailOn);
    }
  }

  /// Enters selection with [row] picked: the row's *Select* menu choice (W4).
  void _startSelecting(FloorListRow row) {
    setState(() {
      _selecting = true;
      _picked
        ..clear()
        ..add((row.order.host, row.order.item.id));
      _pickFailures.clear();
      _pickResult = null;
    });
  }

  /// Picks or unpicks [row], while several are being chosen.
  void _togglePick(FloorListRow row) {
    final key = (row.order.host, row.order.item.id);
    setState(() {
      if (!_picked.remove(key)) _picked.add(key);
      _pickFailures.remove(key);
    });
  }

  /// Leaves selection, clearing the picked rows and what the last bulk action
  /// said.
  void _endSelecting() {
    setState(() {
      _selecting = false;
      _picked.clear();
      _pickFailures.clear();
      _pickResult = null;
    });
  }

  /// The picked rows, in the list's own order.
  List<FloorListRow> _pickedRows(List<FloorListGroup> groups) => [
    for (final group in groups)
      for (final row in group.rows)
        if (_picked.contains((row.order.host, row.order.item.id))) row,
  ];

  /// Whether [ask] is offered for every picked row, and why not when it is
  /// not (W4 step 2): each selected item's status must offer `hold`, or each
  /// must offer `release_hold`.
  ({bool enabled, String? reason}) _bulkOffer(
    List<FloorListRow> rows,
    HoldAsk ask,
  ) {
    final holdFor = widget.holdFor;
    if (holdFor == null) {
      return (enabled: false, reason: 'Holding is not available here');
    }
    if (rows.isEmpty) {
      return (enabled: false, reason: 'Select an item first');
    }
    for (final row in rows) {
      final commands = holdFor(row.order.host, row.order.item.id);
      if (commands == null) {
        return (
          enabled: false,
          reason: 'Holding is not available for this item',
        );
      }
      final subject = commands.read();
      final hold = subject.hold;
      String? refused;
      if (ask == HoldAsk.take) {
        if (hold != null) {
          refused = '${hold.holder} already holds this item';
        } else if (!subject.canHold) {
          refused = 'The factory does not offer a hold on this item';
        }
      } else {
        if (hold == null) {
          refused = 'Nobody holds this item now';
        } else {
          refused = hold.holdNote('release_hold');
        }
      }
      if (refused != null) {
        return (
          enabled: false,
          reason: rows.length > 1 ? '${subject.title}: $refused' : refused,
        );
      }
    }
    return (enabled: true, reason: null);
  }

  /// Opens the one form for [rows] and applies its answer to each item, in
  /// list order (W4). The failed rows stay picked, each with its reason.
  Future<void> _runBulk(List<FloorListRow> rows, HoldAsk ask) async {
    final holdFor = widget.holdFor;
    if (holdFor == null) return;
    final commands = <HoldCommands>[];
    for (final row in rows) {
      final each = holdFor(row.order.host, row.order.item.id);
      if (each != null) commands.add(each);
    }
    if (commands.isEmpty) return;
    final results = await showHoldSheet(
      context,
      ask,
      commands,
      now: () => widget.now,
    );
    if (!mounted || results.isEmpty) return;
    final failed = <(String, String), String>{};
    var done = 0;
    for (final result in results) {
      final failure = result.failure;
      if (failure == null) {
        done++;
      } else {
        failed[(result.host, result.itemID)] = failure;
      }
    }
    setState(() {
      _picked
        ..clear()
        ..addAll(failed.keys);
      _pickFailures
        ..clear()
        ..addAll(failed);
      _pickResult =
          '${ask == HoldAsk.take ? 'Held' : 'Released'} $done of '
          '${results.length}';
    });
  }

  /// The bar over the list while several rows are chosen (W4): the count, the
  /// actions that can act on all of them, and *Done*.
  Widget _selectionBar(List<FloorListGroup> groups) {
    final e = Ember.of(context);
    final rows = _pickedRows(groups);
    final hold = _bulkOffer(rows, HoldAsk.take);
    final release = _bulkOffer(rows, HoldAsk.release);
    Widget action(
      String label,
      HoldAsk ask,
      ({bool enabled, String? reason}) offer,
    ) {
      return Btn(
        label,
        onTap: offer.enabled ? () => unawaited(_runBulk(rows, ask)) : null,
        reason: offer.enabled ? null : (offer.reason ?? 'Not offered'),
      );
    }

    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.s12, Space.s8, Space.s12, 0),
      child: Wrap(
        spacing: Space.s8,
        runSpacing: Space.s8,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          Text('${rows.length} selected', style: e.bodyStrong),
          action(holdLabel, HoldAsk.take, hold),
          action(releaseLabel, HoldAsk.release, release),
          Btn('Done', onTap: _endSelecting),
          if (_pickResult case final result?)
            Text(result, style: e.small.tint(e.muted)),
        ],
      ),
    );
  }

  /// The attention list, with the worker rack folded into it below
  /// `Layout.narrow` (D10) and left under it at every other width.
  Widget _floorList(
    FloorModel model, {
    required bool isWide,
    required bool isNarrow,
    required Set<String> folded,
    required List<FloorListGroup> groups,
    List<FloorSet> sets = const [],
    FloorSet? chosenSet,
    required bool phone,
    bool column = false,
    (String, String)? shown,
    List<FloorListRow>? queueRows,
  }) {
    final numbered =
        queueRows ??
        ([
          for (final group in groups)
            for (final row in group.rows)
              if (row.queue?.number != null) row,
        ]..sort((a, b) => a.queue!.number!.compareTo(b.queue!.number!)));
    final hasQueueMenu =
        widget.onSetQueuePriority != null ||
        widget.onMoveQueueRowTop != null ||
        widget.onMoveQueueRowBottom != null ||
        widget.onMoveQueueRow != null ||
        widget.onSelectOrder != null;
    // The item opens as a modal unless it is pinned and the window is wide
    // enough to have a side to pin to (D5, D6). Below `Layout.medium` a pinned
    // preference opens as a modal too, because there is no side.
    final openSheet = !_detailOn && !(widget.pinned && isWide);
    final target = column ? shown : _detailTarget;
    return FloorList(
      column: column,
      outlines: widget.outlines,
      selected: _detailOn && target != null
          ? (host: target.$1, id: target.$2)
          : null,
      actionsFor: widget.rowActions,
      phone: phone,
      allActionsFor:
          widget.allActions == null && widget.holdFor == null && !hasQueueMenu
          ? null
          : (context, row) => [
              ...?widget.allActions?.call(context, row),
              for (final choice in _queueChoices(model, row, numbered))
                if (choice.onSelect != null)
                  AskAction(choice.name, onTap: choice.onSelect),
              if (widget.holdFor != null && !_selecting)
                AskAction('Select', onTap: () => _startSelecting(row)),
            ],
      menuFor: widget.rowMenu == null && widget.holdFor == null && !hasQueueMenu
          ? null
          : (context, row) => [
              ..._queueChoices(model, row, numbered),
              ...?widget.rowMenu?.call(context, row),
              if (widget.holdFor != null && !_selecting)
                MenuChoice(
                  'Select',
                  'Choose several items to hold or release together',
                  onSelect: () => _startSelecting(row),
                ),
            ],
      selecting: _selecting,
      picked: _picked,
      onPick: _togglePick,
      pickFailure: (row) => _pickFailures[(row.order.host, row.order.item.id)],
      stackMergeFor: widget.stackMergeFor,
      stackProgressFor: widget.stackProgressFor,
      selectionBar: _selecting ? _selectionBar(groups) : null,
      motionScope: (model.projectFilter, model.hosts.join(','), widget.state),
      still: widget.state == StateKind.stale,
      groups: groups,
      sets: sets,
      onSet: (set) => setState(() => _set = set),
      onMoveQueueRow: widget.onMoveQueueRow,
      queueNotice: _queueNotice(model),
      headAction: _listHeadActions(model, sets, chosenSet),
      rowKey: _rowKey,
      folded: folded,
      onOpen: (row) =>
          _selectOrder(row.order, openSheet: openSheet, scrollToAsk: true),
      // The row's one action opens the item at its ask; it never answers from
      // the row (D3: the AskCard stays the only way an ask is shown).
      onAct: (row) =>
          _selectOrder(row.order, openSheet: openSheet, scrollToAsk: true),
      onToggleGroup: (key) => _toggleGroup(key, folded),
      // A floor showing more than one host names each row's, so two daemons
      // whose project roots read the same are never confused (F06).
      showHosts: model.hosts.length > 1,
      moved: widget.seen == null
          ? null
          : (row) => widget.seen!.movedFor(row.order.host, row.order.item.id),
      // The column's page is already on screen.
      onOpenFullPage: widget.onOpenFullPage == null || (column && isWide)
          ? null
          : (row) => widget.onOpenFullPage!(row.order.host, row.order.item.id),
      onCloseDetail: () {
        if (_detailOn) setState(() => _detailTarget = null);
        widget.onCloseOrder?.call();
      },
    );
  }

  /// What an idle floor draws where the rows would be.
  Widget _emptyBody(Widget message) =>
      Padding(padding: const EdgeInsets.all(Space.s24), child: message);

  /// The worker rack, kept to a share of the floor: a worker's open children
  /// list scrolls inside the strip rather than pushing the lanes off the
  /// screen. A closed rack is the height it always was.
  Widget _rackStrip(Widget rack, BoxConstraints constraints) => ConstrainedBox(
    constraints: BoxConstraints(maxHeight: constraints.maxHeight * 0.5),
    child: SingleChildScrollView(child: rack),
  );

  /// The queue's choices for a row that has a place in the queue: its
  /// priorities, its moves, and an open control for each item it waits for.
  List<MenuChoice> _queueChoices(
    FloorModel model,
    FloorListRow row,
    List<FloorListRow> numbered,
  ) {
    final place = row.queue;
    if (place == null) return const [];
    final id = row.order.item.id;
    final host = row.order.host;
    final tier = place.tier.label.toLowerCase();
    final out = <MenuChoice>[];
    final setPriority = widget.onSetQueuePriority;
    if (setPriority != null) {
      out.addAll(
        priorityChoices(row.priority, (picked) => setPriority(id, picked)),
      );
    }
    final move = widget.onMoveQueueRow;
    if (move != null && place.number != null) {
      final sameTier = [
        for (final each in numbered)
          if (each.order.host == host && each.queue!.tier == place.tier) each,
      ];
      final index = sameTier.indexWhere((each) => each.order.item.id == id);
      if (index > 0) {
        final prev = sameTier[index - 1];
        out.add(
          MenuChoice(
            'Move up',
            'Moves up one place in its $tier tier',
            onSelect: () => move(id, before: prev.order.item.id),
          ),
        );
      }
      if (index >= 0 && index < sameTier.length - 1) {
        final next = sameTier[index + 1];
        out.add(
          MenuChoice(
            'Move down',
            'Moves down one place in its $tier tier',
            onSelect: () => move(id, after: next.order.item.id),
          ),
        );
      }
    }
    final top = widget.onMoveQueueRowTop;
    if (top != null) {
      out.add(
        MenuChoice(
          'Move to top',
          'Moves to the top of its $tier tier',
          onSelect: () => top(id),
        ),
      );
    }
    final bottom = widget.onMoveQueueRowBottom;
    if (bottom != null) {
      out.add(
        MenuChoice(
          'Move to bottom',
          'Moves to the bottom of its $tier tier',
          onSelect: () => bottom(id),
        ),
      );
    }
    if (widget.onSelectOrder != null) {
      for (final on in place.waitsOn) {
        out.add(
          MenuChoice(
            'Open ${on.title}',
            'Opens the work item it waits for',
            onSelect: () => _openWaiting(model, host, on.itemID),
          ),
        );
      }
    }
    return out;
  }

  void _openWaiting(FloorModel model, String host, String id) {
    final order = _orderIn(model, host, id);
    if (order == null) {
      widget.onSelectProject?.call(null);
      widget.onSelectOrder?.call(host, id);
    } else {
      _selectOrder(order, openSheet: !_panelShows && !_detailOn);
    }
  }

  /// What the list says under its Queued heading: a refused move in the
  /// bridge's words, or that the run order could not be read.
  Widget? _queueNotice(FloorModel model) {
    final failure = widget.queueMoveFailure;
    if (failure != null) {
      return Box(
        tone: BoxTone.failing,
        child: Text(
          'The work item was not moved: ${describeFailure(failure)}',
          style: Ember.of(context).body,
        ),
      );
    }
    final unread =
        widget.queueState == StateKind.error ||
        widget.queueState == StateKind.unavailable;
    if (!unread) return null;
    return Wrap(
      spacing: Space.s8,
      runSpacing: Space.s8,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        Text(
          'The run order could not be read',
          style: Ember.of(context).small.tint(Ember.of(context).warn),
        ),
        if (widget.onRetryQueue != null || widget.onRetry != null)
          Btn('Try again', onTap: widget.onRetryQueue ?? widget.onRetry),
      ],
    );
  }

  /// [inSheet] draws the rack open, with a filled lane closing the sheet as it
  /// selects its item.
  Widget _workerRack(
    FloorModel model, {
    bool openSheet = false,
    bool inSheet = false,
    bool? open,
    String? summary,
    VoidCallback? onToggle,
    bool pinHeader = false,
    bool unread = false,
  }) {
    return WorkerRack(
      pinHeader: pinHeader,
      empty: !unread
          ? 'No active workers'
          : widget.state == StateKind.loading
          ? 'Reading the workers'
          : 'The workers could not be read',
      label: 'Workers',
      summary: summary ?? model.rackSummary.line,
      open: open ?? (inSheet || !_rackFolded.contains(workerRackKey)),
      onToggle:
          onToggle ??
          (inSheet ? null : () => _toggleGroup(workerRackKey, _rackFolded)),
      parkedOpen: !_rackFolded.contains(parkedGroupKey),
      onToggleParked: () => _toggleGroup(parkedGroupKey, _rackFolded),
      hint: 'Select a worker to inspect its transcript or copy the TUI command',
      groups: unread
          ? const []
          : _rackGroups(model, openSheet: openSheet, inSheet: inSheet),
    );
  }

  /// The rack's groups: one per host when the factory runs several (multi-host
  /// factory design H9), else one unnamed group of the host's lanes and
  /// workers.
  List<RackGroupData> _rackGroups(
    FloorModel model, {
    required bool openSheet,
    required bool inSheet,
  }) {
    final workers = model.rack;
    final used = <RackSlot>{};
    RackSlot? workerIn(FloorLaneSlot lane) {
      for (final slot in workers) {
        if (slot.parked) continue;
        if (slot.host == lane.host && slot.itemId == lane.itemID) return slot;
      }
      return null;
    }

    List<RackSlotData> slotsFor(List<FloorLaneSlot> lanes, String? host) {
      final out = <RackSlotData>[];
      for (final lane in lanes) {
        final worker = workerIn(lane);
        if (worker != null) {
          used.add(worker);
          out.add(
            _workerSlot(
              worker,
              openSheet: openSheet,
              inSheet: inSheet,
              laneNumber: lane.number,
              laneTitle: lane.title,
            ),
          );
        } else {
          out.add(
            _laneSlot(model, lane, openSheet: openSheet, inSheet: inSheet),
          );
        }
      }
      for (final worker in workers) {
        if (used.contains(worker)) continue;
        if (host != null && worker.host != host) continue;
        used.add(worker);
        out.add(_workerSlot(worker, openSheet: openSheet, inSheet: inSheet));
      }
      return out;
    }

    if (model.hostRacks.isNotEmpty) {
      return [
        for (final rack in model.hostRacks)
          () {
            final name = rack.host.trim().isEmpty ? 'This host' : rack.host;
            final count = rack.lanes.length;
            final lanes = count == 1 ? '1 lane' : '$count lanes';
            final facts = !rack.hasLanes
                ? 'no lanes set'
                : rack.held == 0
                ? '$lanes · none held'
                : '$lanes · ${rack.held} held';
            final since = rack.unreachableSince;
            return RackGroupData(
              name: name,
              facts: facts,
              notes: [
                since != null
                    ? 'Unreachable since ${exactTimeLabel(since)}: its items wait, and no effect is sent to it'
                    : 'Reachable',
                rack.capacityWords,
              ],
              lost: since != null,
              slots: slotsFor(rack.lanes, rack.host),
            );
          }(),
      ];
    }
    return [RackGroupData(slots: slotsFor(model.lanes, null))];
  }

  RackSlotData _laneSlot(
    FloorModel model,
    FloorLaneSlot lane, {
    required bool openSheet,
    required bool inSheet,
  }) {
    final order = model.allOrders
        .followedBy(model.pausedOrders)
        .where((o) => o.host == lane.host && o.item.id == lane.itemID)
        .firstOrNull;
    final needsPerson =
        lane.filled &&
        order != null &&
        (order.status == ThreadStatus.needsYou ||
            order.item.decision != null ||
            order.workerAsk != null ||
            order.planChange != null);
    final title = lane.filled
        ? (lane.title ?? lane.itemID ?? 'Lane ${lane.number}')
        : 'Free';
    final words = !lane.filled
        ? ''
        : needsPerson
        ? 'Holds its lane, waiting for you'
        : lane.step.trim();
    final since = lane.heldSince;
    final tooltip = lane.filled
        ? 'Lane ${lane.number} · ${lane.title ?? lane.itemID}'
              '${since == null ? '' : ' · held since ${exactTimeLabel(since)}'}'
        : 'Lane ${lane.number} · empty';
    return RackSlotData(
      slotCode: 'L${lane.number}',
      laneNumber: lane.number,
      lane: true,
      host: lane.host,
      role: title,
      detail: words,
      status: !lane.filled
          ? Status.idle
          : needsPerson
          ? Status.needsYou
          : Status.running,
      stateWord: lane.filled ? '' : 'Free',
      tooltip: tooltip,
      age: lane.filled ? lane.heldFor : '',
      onTap: lane.filled && widget.onSelectOrder != null
          ? () {
              if (inSheet) Navigator.of(context).pop();
              _selectLane(model, lane, openSheet: openSheet);
            }
          : null,
    );
  }

  RackSlotData _workerSlot(
    RackSlot slot, {
    required bool openSheet,
    required bool inSheet,
    int? laneNumber,
    String? laneTitle,
  }) {
    final isLane = laneNumber != null;
    final route = slot.route.trim();
    final provider = route.isEmpty ? '' : providerOfModel(route);
    final providerName = provider.isEmpty ? '' : providerDisplayName(provider);
    final title = isLane
        ? (laneTitle?.trim().isNotEmpty == true
              ? laneTitle!.trim()
              : slot.detail.trim().isNotEmpty
              ? slot.detail.trim()
              : slot.role)
        : slot.role;
    final words = isLane
        ? [
            slot.role,
            if (providerName.isNotEmpty) providerName,
          ].where((part) => part.trim().isNotEmpty).join(' · ')
        : slot.detail;
    return RackSlotData(
      slotCode: isLane ? 'L$laneNumber' : slot.slotCode,
      laneNumber: laneNumber,
      host: slot.host,
      role: title,
      detail: words,
      parked: slot.parked,
      status: slot.parked && slot.itemNeedsYou
          ? Status.needsYou
          : _status(slot.status),
      tooltip: _slotTooltip(slot),
      summary: slot.summary,
      route: slot.route,
      childrenLine: slot.childrenLine,
      children: _childrenOf(slot),
      childrenOpen: _openChildren.contains(_openKey(slot.host, slot.agentId)),
      onToggleChildren: () {
        final key = _openKey(slot.host, slot.agentId);
        setState(() {
          if (!_openChildren.remove(key)) _openChildren.add(key);
        });
        if (_rackSheetOpen) _publishView();
      },
      age: slot.parked || slot.activityAt == null
          ? ''
          : relativeAge(slot.activityAt!, widget.now),
      progress: [
        for (final row in slot.progress)
          RackProgressData(label: row.label, total: row.total, done: row.done),
      ],
      onTap: widget.onOpenTranscript != null
          ? () => widget.onOpenTranscript!(slot.host, slot.agentId)
          : widget.onAttachTui != null
          ? () => widget.onAttachTui!(
              tuiAttachCommand(agentId: slot.agentId, host: slot.host),
            )
          : null,
    );
  }

  /// What a worker's slot says on hover: who it is and where, what it is doing
  /// in full, and the todo in progress. A parked worker says so.
  String _slotTooltip(RackSlot slot) {
    final parts = [
      '${slot.role} on ${slot.host} · ${slot.detail}',
      if (slot.parked)
        'parked: its transcript is saved and its work item resumes it'
      else if (slot.summary.isNotEmpty)
        slot.summary,
      if (slot.route.isNotEmpty) 'Model: ${slot.route}',
      if (slot.todoCurrent.isNotEmpty) 'Todo: ${slot.todoCurrent}',
    ];
    return parts.join(' · ');
  }

  /// A worker's children as the card's rows draw them. A row opens its own
  /// transcript only where the agent kept the child's state and this screen has
  /// somewhere to open it; every other row is a fact whose tooltip says why.
  List<RackChildData> _childrenOf(RackSlot slot) {
    final open = widget.onOpenSubagent;
    return [
      for (final child in slot.children)
        RackChildData(
          label: child.label,
          statusWord: child.statusWord,
          tone: _childTone(child.tint),
          route: child.route,
          headline: child.headline,
          integration: child.integration,
          tooltip: child.drillable
              ? "Open ${child.label}'s transcript"
              : "This subagent's transcript is no longer kept",
          onTap: child.drillable && open != null
              ? () => open(slot.host, slot.agentId, child.id)
              : null,
        ),
    ];
  }

  /// The model's tint role in the kit's words. The kit does not import the
  /// model, so the two vocabularies meet here.
  static RackChildTone _childTone(RackChildTint tint) => switch (tint) {
    RackChildTint.running => RackChildTone.running,
    RackChildTint.done => RackChildTone.done,
    RackChildTint.error => RackChildTone.error,
    RackChildTint.muted => RackChildTone.muted,
  };

  /// Selects [order], and opens it where it is not already a pinned panel
  /// (D5, D6). [scrollToAsk] opens it at its ask, which is what a row's action
  /// button promises (D3).
  void _selectOrder(
    FloorOrderSummary order, {
    required bool openSheet,
    bool scrollToAsk = false,
  }) {
    widget.seen?.markSeen(order.host, order.item.id);
    // An item opened from Factory view is shown in the list (W6), whether the
    // list sits beside the page or the item opens as a sheet.
    if (_shownView != FloorView.list) {
      _showView(FloorView.list);
    }
    if (_detailOn) _detailTarget = (order.host, order.item.id);
    widget.onSelectOrder?.call(order.host, order.item.id);
    if (_detailOn && mounted) setState(() {});
    if (!openSheet || widget.itemBuilder == null) return;
    unawaited(_openItemSheet(order, scrollToAsk: scrollToAsk));
  }

  /// The item as a panel beside the list (D6): the same content as the modal,
  /// in one column, at the width the inspector took.
  Widget _pinnedPanel(FloorOrderSummary order) {
    final builder = widget.itemBuilder;
    if (builder == null) return const SizedBox.shrink();
    return SingleChildScrollView(
      child: Padding(
        padding: const EdgeInsets.all(Space.s16),
        child: builder(
          order,
          status: _groupOf(order),
          pinned: true,
          twoColumns: false,
          scrollToAsk: false,
          showTitle: true,
          onOpenItem: _openItemFromItem,
          // Pop out returns the item to a modal, which the screen opens for
          // the selection it keeps.
          onTogglePin: () => widget.onPinned?.call(false),
          onClose: () => widget.onCloseOrder?.call(),
          planChangeThreadTitle: widget.planChangeThreadTitle,
          onOpenPlanChangeThread: widget.onOpenPlanChangeThread,
        ),
      ),
    );
  }

  /// Opens another item in the same surface (D5's needs and needed by): the
  /// selection moves, and the panel or the sheet follows it.
  void _openItemFromItem(String host, String id) {
    widget.seen?.markSeen(host, id);
    widget.onSelectOrder?.call(host, id);
    _sheetTarget = (host, id);
  }

  /// Who has [order]'s next move, as plan 3's rows worked it out, so the item
  /// says the same thing its row does.
  FloorWaitGroup _groupOf(FloorOrderSummary order) {
    for (final group in widget.groups ?? const <FloorListGroup>[]) {
      for (final row in group.rows) {
        if (row.order.host == order.host &&
            row.order.item.id == order.item.id) {
          return row.group;
        }
      }
    }
    return floorWaitGroupOf(order, now: widget.now) ?? FloorWaitGroup.queued;
  }

  /// Opens the item as a modal at `Layout.medium` and up, and as the phone's
  /// full-height sheet below `Layout.narrow` (D5, D10).
  ///
  /// The sheet is live — `Sheet.showLive` — because an item holds state a
  /// store changes: answering an ask, a worker moving, the item closing. It
  /// reads the item by id from the floor as that floor is now, so what happens
  /// to the item after the person opened it shows in the sheet they are
  /// looking at.
  Future<void> _openItemSheet(
    FloorOrderSummary order, {
    bool scrollToAsk = false,
  }) async {
    if (_sheetOpen) return;
    _sheetOpen = true;
    _sheetTarget = (order.host, order.item.id);
    final host = order.host;
    final id = order.item.id;
    // Pinning from the sheet keeps the item: it is a panel now, so the sheet
    // closing is not the person closing the item.
    var pinned = false;
    await Sheet.showLive<void>(
      context,
      listenable: _view,
      build: (context) => _itemSheet(
        host: host,
        id: id,
        scrollToAsk: scrollToAsk,
        onPinned: () => pinned = true,
      ),
    );
    _sheetOpen = false;
    _sheetTarget = null;
    if (!mounted || pinned) return;
    widget.onCloseOrder?.call();
  }

  /// The sheet's content: the item view, or — once the item has left the floor
  /// — what became of it and the way out.
  Sheet _itemSheet({
    required String host,
    required String id,
    required bool scrollToAsk,
    required VoidCallback onPinned,
  }) {
    final view = _view.value;
    final target = _sheetTarget ?? (host, id);
    final order = _orderIn(view.model, target.$1, target.$2);
    if (order == null) {
      // The name the sheet titles and words the departure with is the target's
      // own: a need swaps the target without reopening the sheet, so the item
      // that opened it is not necessarily the one that left.
      final departed = view.model.departed[target];
      final name = departed != null && departed.title.trim().isNotEmpty
          ? departed.title.trim()
          : target.$2;
      return Sheet(
        title: name,
        child: Padding(
          padding: const EdgeInsets.all(Space.s16),
          child: StateMessage.empty(
            message: departureWords(name, departed),
            action: StateAction(
              'Close',
              onTap: () => Navigator.of(context).pop(),
            ),
          ),
        ),
      );
    }
    // The same width the panel decision uses: the Floor's own laid-out width, so
    // Pin is offered exactly where there is a side to pin to.
    final width = _width > 0 ? _width : MediaQuery.sizeOf(context).width;
    // The pin is offered only where there is a side to pin to (D6). It sits
    // beside the sheet's own Close, which is what D5's header asks for.
    final canPin = width >= Layout.medium;
    final title = order.item.title.trim().isEmpty
        ? order.code
        : order.item.title.trim();
    return Sheet(
      title: title,
      fullHeightNarrow: true,
      headerTrailing: canPin
          ? FloorPinButton(
              pinned: false,
              onTap: () {
                onPinned();
                widget.onPinned?.call(true);
                Navigator.of(context).pop();
              },
            )
          : null,
      child: widget.itemBuilder!(
        order,
        status: _groupOf(order),
        pinned: false,
        twoColumns: canPin,
        scrollToAsk: scrollToAsk,
        showTitle: false,
        onOpenItem: _openItemFromItem,
        onTogglePin: null,
        onClose: null,
        planChangeThreadTitle: widget.planChangeThreadTitle,
        onOpenPlanChangeThread: widget.onOpenPlanChangeThread,
      ),
    );
  }

  static FloorOrderSummary? _orderIn(FloorModel model, String host, String id) {
    for (final order in model.allOrders) {
      if (order.host == host && order.item.id == id) return order;
    }
    return null;
  }

  /// A filled lane's tap: the order it holds, as a card's tap selects it.
  /// An order the floor does not list (filtered out) is only selected.
  void _selectLane(
    FloorModel model,
    FloorLaneSlot lane, {
    required bool openSheet,
  }) {
    for (final order in model.allOrders) {
      if (order.host == lane.host && order.item.id == lane.itemID) {
        _selectOrder(order, openSheet: openSheet);
        return;
      }
    }
    widget.onSelectOrder?.call(lane.host, lane.itemID!);
  }
}

/// What the floor draws at one moment: its model and the time it was read.
@immutable
class _FloorView {
  const _FloorView(this.model, this.now);

  final FloorModel model;
  final DateTime now;
}

Status _status(ThreadStatus s) => switch (s) {
  ThreadStatus.needsYou => Status.needsYou,
  ThreadStatus.running => Status.running,
  ThreadStatus.ready => Status.ready,
  ThreadStatus.failed => Status.failed,
  ThreadStatus.idle => Status.idle,
};

Status _hostStatus(HostCapacity host) => switch (host.reach.name) {
  'unreachable' || 'unauthorized' => Status.failed,
  'stale' || 'connecting' => host.needsYou > 0 ? Status.needsYou : Status.idle,
  _ =>
    host.needsYou > 0
        ? Status.needsYou
        : (host.threads > 0 ? Status.running : Status.ready),
};

String _hostTooltip(HostCapacity host, {int? lanes, int? held}) {
  final reachWord = switch (host.reach.name) {
    'live' => 'live',
    'stale' => 'stale',
    'unreachable' => 'unreachable',
    'unauthorized' => 'signed out',
    'connecting' => 'connecting',
    _ => host.reach.name,
  };
  final threads = host.threads == 1 ? '1 agent' : '${host.threads} agents';
  final needs = host.needsYou > 0 ? ', ${host.needsYou} needs you' : '';
  final laneWords = lanes == null
      ? ''
      : ', $lanes ${lanes == 1 ? 'lane' : 'lanes'}'
            '${held != null && held > 0 ? ' ($held held)' : ''}';
  return '${host.host} ($reachWord): $threads$needs$laneWords';
}

/// The note a work-starting action carries while the factory is paused (§9):
/// the control stays where it is and says why it cannot start work.
const pauseActionNote =
    'The factory is paused, so no new work starts until you resume it';

/// Asks why the factory is being paused or resumed (factory-pause): one field,
/// and one action that confirms with or without words.
///
/// A pause needs no reason to be taken — the bridge journals whatever is typed
/// and never blocks on it — so unlike `ReasonSheet` the confirm is offered with
/// an empty field. A refusal is the bridge's own answer, said here where the
/// person acted (§7), and the action is offered again.
class _FactoryPauseSheet extends StatefulWidget {
  const _FactoryPauseSheet({required this.paused, required this.send});

  /// The sheet's title when it halts the factory, and when it resumes one.
  static const String pauseTitle = 'Pause the factory';
  static const String resumeTitle = 'Resume the factory';

  /// Whether this sheet ends a pause rather than starting one.
  final bool paused;

  /// Sends the decision with the person's reason. Throwing says the bridge
  /// refused it, in its own words.
  final Future<void> Function(String reason) send;

  @override
  State<_FactoryPauseSheet> createState() => _FactoryPauseSheetState();
}

class _FactoryPauseSheetState extends State<_FactoryPauseSheet> {
  final _reason = TextEditingController();
  bool _sending = false;
  String? _failure;

  @override
  void dispose() {
    _reason.dispose();
    super.dispose();
  }

  Future<void> _send() async {
    if (_sending) return;
    setState(() {
      _sending = true;
      _failure = null;
    });
    try {
      await widget.send(_reason.text.trim());
      if (!mounted) return;
      Navigator.of(context).maybePop();
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _failure = describeFailure(error);
        _sending = false;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final paused = widget.paused;
    final label = paused
        ? _FactoryPauseSheet.resumeTitle
        : _FactoryPauseSheet.pauseTitle;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          paused
              ? 'The factory starts admitting steps again as soon as you '
                    'resume it. A turn already running is not affected.'
              : 'No new step starts while the factory is paused. Work already '
                    'in flight finishes its turn, and what is queued waits '
                    'until you resume it.',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s12),
        Field(
          label: 'Reason',
          controller: _reason,
          hint: paused ? 'Why you are resuming it' : 'Why you are pausing it',
          enabled: !_sending,
          onChanged: (_) => setState(() {}),
          onSubmitted: (_) => _send(),
        ),
        if (_failure case final failure?) ...[
          const SizedBox(height: Space.s12),
          StateMessage.error(
            message: failure,
            retry: StateAction('Try again', onTap: _send),
          ),
        ],
        const SizedBox(height: Space.s16),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn.primary(
              _sending ? 'Sending…' : label,
              onTap: _sending ? null : _send,
            ),
            Btn('Cancel', onTap: () => Navigator.of(context).maybePop()),
          ],
        ),
      ],
    );
  }
}

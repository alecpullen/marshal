import '../../model/floor_list_model.dart';
import '../../model/floor_model.dart' show FloorOrderSummary;
import '../../model/inbox_model.dart' as inbox;
import '../../model/now_model.dart';
import '../factory/hold_sheets.dart';
import '../factory/item_asks.dart' show WorkItemAskDraft;
import '../kit/kit.dart';
import '../now/now_asks.dart';
import '../now/now_detail.dart';
import 'floor_wait.dart';

/// What Work's screen draws its rows' actions and its detail pane from.
class WorkDeskTools {
  const WorkDeskTools({
    required this.rowActions,
    required this.allActions,
    required this.menu,
    required this.detail,
  });

  /// Every action a row admits, for a phone's long press.
  final List<AskAction> Function(BuildContext context, FloorListRow row)
  allActions;
  final List<MenuChoice> Function(BuildContext context, FloorListRow row) menu;

  /// A row's inline actions, from the ask rules Now and the item's page use.
  final List<AskAction> Function(BuildContext context, FloorListRow row)
  rowActions;

  /// The detail pane for [row]'s item: `NowDetail`, the pane Now draws.
  final Widget Function(
    BuildContext context,
    FloorListRow row, {
    required double width,
    required VoidCallback onClose,
  })
  detail;
}

/// Work's ask rules (Studio redesign D14): the same [NowAskDesk] Now draws its
/// row actions and its pane from, kept in a state of its own so a typed
/// answer, a form, a confirmation, a command in flight or a refusal outlives a
/// poll and the pane swapping to another row.
///
/// Every action it builds goes through the item's `ItemAskController` or the
/// inbox's `AnswerableAsk`, with the confirmation, the form, the pending state
/// and the visible refusal they have. Nothing here posts an answer itself, and
/// a press that posted nothing selects, advances and hides nothing.
class WorkDesk extends StatefulWidget {
  const WorkDesk({
    super.key,
    required this.orders,
    required this.statuses,
    required this.asks,
    required this.now,
    required this.builder,
    this.itemAsksFor,
    this.onAnswer,
    this.onSelect,
    this.onOpenFullPage,
    this.onOpenItem,
    this.modelFor,
    this.spendFor,
    this.draftFor,
    this.holdFor,
    this.selected = false,
    this.desk,
  });

  /// What a person has typed on an item's asks, kept by the Studio.
  final WorkItemAskDraft Function(String host, String itemID)? draftFor;

  /// An item's hold commands, for *Hold…* on its row. Null draws none.
  final HoldCommands? Function(String host, String itemID)? holdFor;

  /// Whether an item is selected, whose page a phone shows over the list.
  final bool selected;

  /// Every order Work lists, and the bridge's status for each host and item.
  final List<FloorOrderSummary> orders;
  final Map<(String, String), FactoryItemStatus> statuses;

  /// The Inbox's asks, so an item waiting on a person answers through the same
  /// card the Inbox draws.
  final List<inbox.Ask> asks;

  final DateTime now;

  /// A work item's asks, wired to the factory store as the item's page wires
  /// them. Null leaves the item's decisions to its page: a row's action opens
  /// the pane, and the pane offers *Open full page*.
  final NowItemAsks? itemAsksFor;

  final NowAnswer? onAnswer;

  /// Selects an item: what *Answer* does on a row whose pane collects the
  /// answer.
  final void Function(String host, String id)? onSelect;

  /// Opens the item's page (*Open full page ↗*, *All activity →*).
  final void Function(String host, String id)? onOpenFullPage;

  /// Opens another work item on the host.
  final void Function(String host, String itemID)? onOpenItem;

  /// The model the item's worker runs, when known.
  final String? Function(NowEntry entry)? modelFor;

  /// Today's spend for one item, formatted, when known.
  final String? Function(NowEntry entry)? spendFor;

  /// The screen's one `NowAskDesk` (R7): the shell's palette reads the selected
  /// item's actions from the same controllers. Null creates one of Work's own.
  final NowAskDesk? desk;

  final Widget Function(BuildContext context, WorkDeskTools tools) builder;

  @override
  State<WorkDesk> createState() => _WorkDeskState();
}

class _WorkDeskState extends State<WorkDesk> {
  NowAskDesk? _ownDesk;
  NowAskDesk get _desk =>
      widget.desk ?? (_ownDesk ??= NowAskDesk(onChanged: _changed));

  @override
  void dispose() {
    _ownDesk?.dispose();
    super.dispose();
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  /// The entry Now's pane draws for [row]: the same shape a Now row has, in the
  /// group the row's party puts it in.
  NowEntry _entryOf(FloorListRow row) {
    final kind = row.stopped
        ? NowGroupKind.stopped
        : switch (row.group) {
            FloorWaitGroup.you => NowGroupKind.needsYou,
            // A paused item is shown as an item that is not running: it is not
            // a stop to explain, so the pane has no "Why it stopped".
            FloorWaitGroup.working ||
            FloorWaitGroup.checks ||
            FloorWaitGroup.paused ||
            FloorWaitGroup.queued => NowGroupKind.running,
            FloorWaitGroup.ready => NowGroupKind.ready,
            FloorWaitGroup.held => NowGroupKind.held,
            FloorWaitGroup.merged => NowGroupKind.doneToday,
          };
    inbox.Ask? ask;
    if (kind == NowGroupKind.needsYou || kind == NowGroupKind.stopped) {
      for (final each in widget.asks) {
        if (askIsSubject(each, row.order)) {
          ask = each;
          break;
        }
      }
    }
    return nowEntryOfOrder(
      row.order,
      kind: kind,
      sentence: row.nowLine,
      ask: ask,
    );
  }

  void _select(NowEntry entry) => widget.onSelect?.call(entry.host, entry.id);

  List<AskAction> _rowActions(BuildContext context, FloorListRow row) {
    // A merged item has nothing left to do from a row.
    if (row.group == FloorWaitGroup.merged ||
        row.group == FloorWaitGroup.held) {
      return const [];
    }
    _configure();
    final entry = _entryOf(row);
    final built = _desk.rowActions(context, entry);
    if (built.isNotEmpty) return built;
    // An item whose move is a person's but whose asks the pane does not carry
    // (a plan to review, say) offers *Open*, which opens the item: its label
    // says no more than that.
    final label = row.action;
    if (label == null) return const [];
    return [AskAction('Open', primary: true, onTap: () => _select(entry))];
  }

  Widget _detail(
    BuildContext context,
    FloorListRow row, {
    required double width,
    required VoidCallback onClose,
  }) {
    _configure();
    final entry = _entryOf(row);
    final asked = _desk.card(context, entry);
    final open = widget.onOpenFullPage;
    // The header's word says who has the item's move; a question or an
    // approval keeps its own.
    final named = entry.ask != null && entry.kind == NowGroupKind.needsYou;
    return NowDetail(
      key: ValueKey('${entry.host}/${entry.id}'),
      entry: entry,
      now: widget.now,
      view: _desk.viewFor(entry),
      model: widget.modelFor?.call(entry),
      spend: widget.spendFor?.call(entry),
      card: asked.card,
      cardHasReason: asked.hasReason,
      width: width,
      onClose: onClose,
      onOpenFullPage: open == null
          ? null
          : () => open(entry.host, row.order.item.id),
      onOpenActivity: open == null
          ? null
          : () => open(entry.host, row.order.item.id),
      label: named ? null : (row.stopped ? 'Stopped' : waitWord(row.group)),
      tone: named
          ? null
          : (row.stopped ? Status.failed : waitStatus(row.group)),
    );
  }

  List<AskAction> _allActions(BuildContext context, FloorListRow row) {
    if (row.group == FloorWaitGroup.merged) return const [];
    _configure();
    return _desk.allActions(context, _entryOf(row));
  }

  List<MenuChoice> _menu(BuildContext context, FloorListRow row) {
    if (row.group == FloorWaitGroup.merged) return const [];
    _configure();
    return _desk.menu(context, _entryOf(row));
  }

  void _configure() => _desk.configure(
    phone: MediaQuery.sizeOf(context).width < Layout.narrow ? context : null,
    pageOpen: widget.selected,
    draftFor: widget.draftFor,
    holdFor: widget.holdFor,
    itemAsksFor: widget.itemAsksFor,
    orders: widget.orders,
    statuses: widget.statuses,
    now: widget.now,
    onAnswer: widget.onAnswer,
    onSelect: _select,
    onOpenFullPage: widget.onOpenFullPage == null
        ? null
        : (entry) => widget.onOpenFullPage!(entry.host, entry.id),
    onOpenItem: widget.onOpenItem,
  );

  @override
  Widget build(BuildContext context) {
    _configure();
    return widget.builder(
      context,
      WorkDeskTools(
        rowActions: _rowActions,
        allActions: _allActions,
        menu: _menu,
        detail: _detail,
      ),
    );
  }
}

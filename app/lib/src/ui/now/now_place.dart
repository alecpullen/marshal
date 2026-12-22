import 'dart:async';

import '../../model/fleet_store.dart' show describeFailure;
import '../../model/floor_model.dart' show FloorOrderSummary;
import '../../model/inbox_model.dart' as inbox;
import '../../model/now_model.dart';
import '../../model/work_item_model.dart' show WorkItemView;
import '../factory/item_asks.dart';
import '../inbox/answerable_ask.dart';
import '../kit/kit.dart';
import 'now_detail.dart';
import 'now_list.dart';

/// Posts an answer and says when it has been sent: the signature of
/// `InboxModel.answer`, whose future the place waits on before it moves the
/// selection on.
typedef NowAnswer = Future<void> Function(
  inbox.Ask ask,
  inbox.AskAction action, {
  String? reply,
  List<String>? answers,
});

/// Builds a work item's asks for [view], wired to the factory store the way
/// the item's page wires them. [command] runs one store command, keeping the
/// bridge's refusal; [error] is the last such refusal for this item, to be
/// drawn beside the card.
typedef NowItemAsks = ItemAsks Function(
  WorkItemView view, {
  required Future<void> Function(Future<Object?> Function() action) command,
  String? error,
});

/// Now (Studio redesign D3, D8, D10): the start page list and its states,
/// with the selected entry's detail beside it at or above `Layout.medium` and
/// as a sheet from the right edge below it.
///
/// The groups come from the same pure model the tests pin (`nowGroups`) and the
/// item's data from `WorkItemView.of`: the screen draws what it is given and
/// never reads a store itself.
class NowPlace extends StatefulWidget {
  const NowPlace({
    super.key,
    required this.asks,
    required this.orders,
    required this.statuses,
    required this.now,
    this.host,
    this.id,
    this.showNeeds = false,
    this.spendToday,
    this.state,
    this.staleAge,
    this.onSelect,
    this.onAnswer,
    this.itemAsksFor,
    this.onNewWork,
    this.onRetry,
    this.onOpenFullPage,
    this.onOpenActivity,
    this.onOpenItem,
    this.onClose,
    this.modelFor,
    this.spendFor,
  });

  /// The Inbox model's queue (every ask a person can answer).
  final List<inbox.Ask> asks;

  /// The Floor's orders.
  final List<FloorOrderSummary> orders;

  /// The bridge's derived status for each host and item.
  final Map<(String, String), FactoryItemStatus> statuses;

  /// What a relative age is measured against.
  final DateTime now;

  /// The selected row's host and id, from `/now/<host>/<id>`, or null.
  final String? host;
  final String? id;

  /// Whether `/now?show=needs` asks for *Needs you* alone.
  final bool showNeeds;

  /// Today's spend, formatted ("$4.20 today"), or null when no host reported
  /// one.
  final String? spendToday;

  /// The fleet's data state, when it is not ready (§7).
  final StateKind? state;

  /// How long ago the fleet last answered, when [state] is stale: "4m".
  final String? staleAge;

  final ValueChanged<NowEntry>? onSelect;

  /// Posts an inbox ask's answer. Null leaves such asks unanswerable here,
  /// with no control drawn that could only fail.
  final NowAnswer? onAnswer;

  /// A work item's asks (a stopped item's retry, a decision, a completion),
  /// built as the item's page builds them. Null leaves those to the item's
  /// page: their row action opens the pane, and the pane's offers *Open full
  /// page*.
  final NowItemAsks? itemAsksFor;

  final VoidCallback? onNewWork;
  final VoidCallback? onRetry;

  /// Opens the selected entry's work-item page (*Open full page ↗*).
  final ValueChanged<NowEntry>? onOpenFullPage;

  /// Opens the selected entry's whole activity (*All activity →*).
  final ValueChanged<NowEntry>? onOpenActivity;

  /// Opens another work item on the entry's host: what an open action that
  /// names an item does.
  final void Function(String host, String itemID)? onOpenItem;

  /// Closes the pane when it covers the list (below `Layout.medium`).
  final VoidCallback? onClose;

  /// The model to show in the detail pane's properties, when known.
  final String? Function(NowEntry entry)? modelFor;

  /// Today's spend for one item, formatted ("$0.62"), when known.
  final String? Function(NowEntry entry)? spendFor;

  @override
  State<NowPlace> createState() => _NowPlaceState();
}

class _NowPlaceState extends State<NowPlace> {
  /// One controller per work item whose asks Now answers, so a typed answer,
  /// a form, a confirmation, a command in flight or a refusal outlives a poll
  /// and the pane swapping to another row. They are the item page's own
  /// [ItemAskController]: the one builder of an item's ask actions.
  final _controllers = <String, ItemAskController>{};

  /// The bridge's refusal of the last command, per item.
  final _errors = <String, String>{};

  @override
  void dispose() {
    for (final controller in _controllers.values) {
      controller.dispose();
    }
    super.dispose();
  }

  static String _key(NowEntry entry) => '${entry.host}/${entry.id}';

  /// The groups of Now as the place draws them: the empty state shows
  /// running and ready work only (§5.4).
  List<NowGroup> _groups() {
    final all = nowGroups(
      asks: widget.asks,
      orders: widget.orders,
      statuses: widget.statuses,
      now: widget.now,
    );
    if (widget.state != StateKind.empty) return all;
    return [
      for (final group in all)
        if (group.kind == NowGroupKind.running ||
            group.kind == NowGroupKind.ready)
          group,
    ];
  }

  /// The controller for [entry]'s item, bound to the item as it is now, or
  /// null when the entry is not a work item with asks to answer here.
  ItemAskController? _controllerFor(NowEntry entry) {
    final build = widget.itemAsksFor;
    final view = _viewFor(entry);
    if (build == null || view == null || view.asks.isEmpty) return null;
    final key = _key(entry);
    final controller = _controllers.putIfAbsent(key, () {
      final made = ItemAskController();
      made.addListener(_changed);
      return made;
    });
    // The pane is where a confirmation, a form or a refusal is drawn: an
    // action pressed on a row selects it.
    controller.onNeedsCard = () => _select(entry);
    final config = build(
      view,
      command: (action) => _command(key, action),
      error: _errors[key],
    );
    controller.bind(
      ItemAsks(
        controller: controller,
        reason: entry.kind == NowGroupKind.stopped
            ? AskReason(
                status: Status.failed,
                heading: 'Why it stopped',
                sentence: _cause(entry, view),
              )
            : null,
        item: view,
        now: widget.now,
        conflict: config.conflict,
        outcome: config.outcome,
        models: config.models,
        onApprove: config.onApprove,
        onAnswer: config.onAnswer,
        onRetryWork: config.onRetryWork,
        onReconcile: config.onReconcile,
        onComplete: config.onComplete,
        onMergeAndComplete: config.onMergeAndComplete,
        onReopen: config.onReopen,
        onProposeChange: config.onProposeChange,
        onDropNeed: config.onDropNeed,
        onStop: config.onStop,
        onAccept: config.onAccept,
        onAdoptHead: config.onAdoptHead,
        onStopWorker: config.onStopWorker,
        onDeliveryChoice: config.onDeliveryChoice,
        onOpenItem: config.onOpenItem,
      ),
    );
    return controller;
  }

  static String _cause(NowEntry entry, WorkItemView view) {
    final reason = view.decisionReason.trim();
    return reason.isNotEmpty ? reason : entry.sentence;
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  void _select(NowEntry entry) => widget.onSelect?.call(entry);

  /// Runs one store command, keeping the bridge's refusal to say beside the
  /// card, and leaving the action where it was so the person can decide again.
  Future<void> _command(String key, Future<Object?> Function() action) async {
    try {
      await action();
      if (mounted) setState(() => _errors.remove(key));
    } catch (error) {
      if (mounted) setState(() => _errors[key] = describeFailure(error));
    }
  }

  /// A row's inline actions (D6), drawn from the ask rules the item's page and
  /// the Inbox use. A work item's asks come from its [ItemAskController]; an
  /// inbox ask with one or two plain choices posts them; anything that needs
  /// more (several questions, a typed answer, an item's own decision) offers
  /// *Answer*, which selects the row, where the pane collects it. A tap never
  /// does less than its label says.
  List<AskAction> _rowActions(BuildContext context, NowEntry entry) {
    final controller = _controllerFor(entry);
    if (controller != null) {
      final first = controller.item.asks.first;
      final built = controller.rowActions(context, first);
      return built.isEmpty ? [_answerAction(entry)] : built;
    }
    final ask = entry.ask;
    if (ask == null) return const [];
    // A stopped item whose asks are not wired here is answered on its page
    // and in the pane, which opens it: *Answer* selects the row.
    if (entry.kind == NowGroupKind.stopped) return [_answerAction(entry)];
    if (entry.kind != NowGroupKind.needsYou) return const [];
    final actions = ask.actions;
    final sending = ask.state == inbox.AskState.sending;
    final failed = ask.state == inbox.AskState.failed;
    final inline =
        !ask.answeredInThread &&
        ask.questions.length < 2 &&
        !failed &&
        actions.isNotEmpty &&
        actions.length <= 2 &&
        actions.every(
          (action) =>
              action.kind == inbox.AskActionKind.option ||
              action.kind == inbox.AskActionKind.decline ||
              action.kind == inbox.AskActionKind.retry ||
              action.kind == inbox.AskActionKind.dismiss ||
              action.kind == inbox.AskActionKind.overrideBudget,
        );
    if (!inline) {
      final onlyOpen =
          actions.isNotEmpty &&
          actions.every((action) => action.kind == inbox.AskActionKind.open);
      return [_answerAction(entry, label: onlyOpen ? 'Open' : 'Answer')];
    }
    final post = widget.onAnswer;
    return [
      for (final action in actions)
        AskAction(
          action.label,
          primary: action.primary,
          note: action.note,
          onTap: post == null || sending
              ? null
              : () => unawaited(post(ask, action)),
        ),
    ];
  }

  AskAction _answerAction(NowEntry entry, {String label = 'Answer'}) =>
      AskAction(label, primary: true, onTap: () => _select(entry));

  /// The ask and its answers for the pane: the item's own cards for a work
  /// item, or the inbox's `AnswerableAsk`, which keeps the reply field, the
  /// questions' fields, the failure and *Try again*.
  ({Widget? card, bool hasReason}) _card(
    BuildContext context,
    NowEntry entry,
    List<NowGroup> groups,
  ) {
    final controller = _controllerFor(entry);
    if (controller != null) {
      final reasoned = entry.kind == NowGroupKind.stopped;
      return (
        card: ListenableBuilder(
          listenable: controller,
          builder: (context, _) => controller.view(context),
        ),
        hasReason: reasoned && controller.absorbsReason(),
      );
    }
    final ask = entry.ask;
    if (ask == null || entry.kind == NowGroupKind.stopped) {
      return (card: null, hasReason: false);
    }
    final open = widget.onOpenFullPage;
    final openItem = widget.onOpenItem;
    return (
      card: AnswerableAsk(
        key: ValueKey('now-ask-${ask.key}'),
        ask: ask,
        placement: AskPlacement.detail,
        now: widget.now,
        showHeader: false,
        onAnswer: widget.onAnswer == null
            ? null
            : (ask, action, {reply, answers}) => unawaited(
                _answered(
                  widget.onAnswer!(ask, action, reply: reply, answers: answers),
                  entry,
                  groups,
                ),
              ),
        onOpenSource: open == null ? null : () => open(entry),
        onOpenItem: openItem == null
            ? null
            : (itemID) => openItem(entry.host, itemID),
      ),
      hasReason: false,
    );
  }

  /// After an answer is sent: select the next entry, but only when it went
  /// through. A refusal leaves the pane on its ask, with the reason and *Try
  /// again* where the answer was given.
  Future<void> _answered(
    Future<void> sent,
    NowEntry entry,
    List<NowGroup> groups,
  ) async {
    try {
      await sent;
    } catch (_) {
      return;
    }
    // The inbox reports the outcome by rebuilding the screen with the ask's new
    // state, which is the frame after the answer completes: wait for it, so a
    // refusal is read as a refusal and not as the ask still waiting.
    await WidgetsBinding.instance.endOfFrame;
    if (!mounted) return;
    // A refusal leaves the ask in the queue as failed: the card says why and
    // offers *Try again*, and nothing is selected away from it.
    final key = entry.ask?.key;
    for (final ask in widget.asks) {
      if (ask.key == key && ask.state == inbox.AskState.failed) return;
    }
    if (widget.host != entry.host || widget.id != entry.id) return;
    _selectNext(groups, entry);
  }

  @override
  Widget build(BuildContext context) {
    final state = widget.state;
    if (state != null && state != StateKind.stale && state != StateKind.empty) {
      return PageBody(title: 'Now', children: [_stateMessage(state)]);
    }
    final groups = _groups();
    final list = NowList(
      groups: groups,
      now: widget.now,
      selectedHost: widget.host,
      selectedId: widget.id,
      showNeeds: widget.showNeeds,
      empty: state == StateKind.empty,
      staleAge: state == StateKind.stale
          ? (widget.staleAge ?? 'a while')
          : null,
      spendToday: widget.spendToday,
      onSelect: widget.onSelect,
      actionsFor: _rowActions,
      onNewWork: widget.onNewWork,
    );
    final selected = _selected(groups);
    if (selected == null) return list;
    final asked = _card(context, selected, groups);
    final detail = NowDetail(
      key: ValueKey('${selected.host}/${selected.id}'),
      entry: selected,
      now: widget.now,
      view: _viewFor(selected),
      model: widget.modelFor?.call(selected),
      spend: widget.spendFor?.call(selected),
      card: asked.card,
      cardHasReason: asked.hasReason,
      onOpenFullPage: widget.onOpenFullPage == null
          ? null
          : () => widget.onOpenFullPage!(selected),
      onOpenActivity: widget.onOpenActivity == null
          ? null
          : () => widget.onOpenActivity!(selected),
    );
    return LayoutBuilder(
      builder: (context, constraints) {
        if (constraints.maxWidth >= Layout.medium) {
          return Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Expanded(child: list),
              AnimatedSwitcher(
                duration: Motion.of(context, Motion.fast),
                child: detail,
              ),
            ],
          );
        }
        // Below `Layout.medium` the pane covers the list from the right edge
        // (the whole width on a phone), with its own close; the pane brings
        // the fill, so the list never shows through its header.
        final width = constraints.maxWidth < Layout.inspector
            ? constraints.maxWidth
            : Layout.inspector;
        return Stack(
          children: [
            Positioned.fill(child: list),
            Positioned(
              top: 0,
              bottom: 0,
              right: 0,
              child: NowDetail(
                key: ValueKey('${selected.host}/${selected.id}'),
                entry: selected,
                now: widget.now,
                view: _viewFor(selected),
                model: widget.modelFor?.call(selected),
                spend: widget.spendFor?.call(selected),
                card: asked.card,
                cardHasReason: asked.hasReason,
                width: width,
                onClose: widget.onClose,
                onOpenFullPage: widget.onOpenFullPage == null
                    ? null
                    : () => widget.onOpenFullPage!(selected),
                onOpenActivity: widget.onOpenActivity == null
                    ? null
                    : () => widget.onOpenActivity!(selected),
              ),
            ),
          ],
        );
      },
    );
  }

  /// The entry the URL selects, when it is among [groups].
  NowEntry? _selected(List<NowGroup> groups) {
    final host = widget.host;
    final id = widget.id;
    if (host == null || id == null) return null;
    for (final group in groups) {
      for (final entry in group.entries) {
        if (entry.host == host && entry.id == id) return entry;
      }
    }
    return null;
  }

  /// The item's data, as `WorkItemView.of` builds it for the work-item
  /// screen: from the stopped or running order, or the order an ask's thread
  /// names.
  WorkItemView? _viewFor(NowEntry entry) {
    final order = entry.order ?? _orderForAsk(entry.ask);
    if (order == null) return null;
    final status = widget.statuses[(order.host, order.item.id)];
    return WorkItemView.of(
      order.host,
      order.item,
      items: [for (final each in widget.orders) each.item],
      held: status?.held != null,
      hold: status?.held,
      status: status,
      now: widget.now,
    );
  }

  /// The order whose item an ask's thread is, when the fleet lists it.
  FloorOrderSummary? _orderForAsk(inbox.Ask? ask) {
    final thread = ask?.thread;
    if (thread == null) return null;
    for (final order in widget.orders) {
      if (order.item.id == thread.id) return order;
    }
    return null;
  }

  /// Selects the next entry in the same group, or the next group's first
  /// entry when that group is empty, after an answer is sent.
  void _selectNext(List<NowGroup> groups, NowEntry selected) {
    final select = widget.onSelect;
    if (select == null) return;
    var groupIndex = -1;
    var entryIndex = -1;
    for (var g = 0; g < groups.length && groupIndex < 0; g++) {
      for (var e = 0; e < groups[g].entries.length; e++) {
        final entry = groups[g].entries[e];
        if (entry.host == selected.host && entry.id == selected.id) {
          groupIndex = g;
          entryIndex = e;
          break;
        }
      }
    }
    if (groupIndex < 0) return;
    final group = groups[groupIndex].entries;
    if (entryIndex + 1 < group.length) {
      select(group[entryIndex + 1]);
      return;
    }
    for (var g = groupIndex + 1; g < groups.length; g++) {
      if (groups[g].entries.isNotEmpty) {
        select(groups[g].entries.first);
        return;
      }
    }
  }

  Widget _stateMessage(StateKind state) {
    final retry = StateAction(
      'Read the fleet again',
      onTap: widget.onRetry ?? () {},
    );
    return switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 4),
      // Empty and stale draw through NowList, which keeps the list under
      // their message; build never reaches this method with either.
      StateKind.empty || StateKind.stale => const SizedBox.shrink(),
      StateKind.error => StateMessage.error(
        message: 'Now could not be read.',
        retry: retry,
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: 'The daemon',
        action: retry,
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.planned => const StateMessage.planned(
        name: 'Now',
        note: 'Not built yet',
      ),
    };
  }
}

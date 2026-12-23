import 'dart:async';

import '../../model/fleet_store.dart' show describeFailure;
import '../../model/floor_model.dart' show FloorOrderSummary;
import '../../model/inbox_model.dart' as inbox;
import '../../model/now_model.dart';
import '../../model/work_item_model.dart' show WorkItemView;
import '../factory/item_asks.dart';
import '../inbox/answerable_ask.dart';
import '../kit/kit.dart';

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

/// The ask rules behind a row's actions and a detail pane's card, shared by
/// Now and Work so that neither draws a second implementation of them.
///
/// It holds one [ItemAskController] per work item whose asks it answers, so a
/// typed answer, a form, a confirmation, a command in flight or a refusal
/// outlives a poll and the pane swapping to another row, and the bridge's
/// refusal of the last command per item. The owner calls [configure] on every
/// build, with what the screen was given, and [dispose] once.
///
/// An action built here does what its label says: it goes through the item's
/// controller (or the inbox's `AnswerableAsk`), with its confirmation, its form,
/// its pending state and its visible refusal. A press that posted nothing
/// advances nothing.
class NowAskDesk {
  NowAskDesk({required this.onChanged});

  /// Tells the owner to draw again: a controller changed, or a command ended.
  final VoidCallback onChanged;

  final _controllers = <String, ItemAskController>{};

  /// The bridge's refusal of the last command, per item.
  final _errors = <String, String>{};

  NowItemAsks? _itemAsksFor;
  List<FloorOrderSummary> _orders = const [];
  Map<(String, String), FactoryItemStatus> _statuses = const {};
  DateTime _now = DateTime.fromMillisecondsSinceEpoch(0);
  NowAnswer? _onAnswer;
  ValueChanged<NowEntry>? _onSelect;
  ValueChanged<NowEntry>? _onOpenFullPage;
  void Function(String host, String itemID)? _onOpenItem;

  /// Gives the desk what the screen has now. [onSelect] is what *Answer* does
  /// on a row whose pane collects the answer: it selects the row.
  void configure({
    required NowItemAsks? itemAsksFor,
    required List<FloorOrderSummary> orders,
    required Map<(String, String), FactoryItemStatus> statuses,
    required DateTime now,
    NowAnswer? onAnswer,
    ValueChanged<NowEntry>? onSelect,
    ValueChanged<NowEntry>? onOpenFullPage,
    void Function(String host, String itemID)? onOpenItem,
  }) {
    _itemAsksFor = itemAsksFor;
    _orders = orders;
    _statuses = statuses;
    _now = now;
    _onAnswer = onAnswer;
    _onSelect = onSelect;
    _onOpenFullPage = onOpenFullPage;
    _onOpenItem = onOpenItem;
  }

  void dispose() {
    for (final controller in _controllers.values) {
      controller.dispose();
    }
    _controllers.clear();
  }

  static String _key(NowEntry entry) => '${entry.host}/${entry.id}';

  /// The item's data, as `WorkItemView.of` builds it for the work-item
  /// screen: from the stopped or running order, or the order an ask's thread
  /// names.
  WorkItemView? viewFor(NowEntry entry) {
    final order = entry.order ?? _orderForAsk(entry.ask);
    if (order == null) return null;
    final status = _statuses[(order.host, order.item.id)];
    return WorkItemView.of(
      order.host,
      order.item,
      items: [for (final each in _orders) each.item],
      held: status?.held != null,
      hold: status?.held,
      status: status,
      now: _now,
    );
  }

  /// The order whose item an ask's thread is, when the fleet lists it.
  FloorOrderSummary? _orderForAsk(inbox.Ask? ask) {
    final thread = ask?.thread;
    if (thread == null) return null;
    for (final order in _orders) {
      if (order.item.id == thread.id) return order;
    }
    return null;
  }

  /// The controller for [entry]'s item, bound to the item as it is now, or
  /// null when the entry is not a work item with asks to answer here.
  ItemAskController? controllerFor(NowEntry entry) {
    final build = _itemAsksFor;
    final view = viewFor(entry);
    if (build == null || view == null || view.asks.isEmpty) return null;
    final key = _key(entry);
    final controller = _controllers.putIfAbsent(key, () {
      final made = ItemAskController();
      made.addListener(onChanged);
      return made;
    });
    // The pane is where a confirmation, a form or a refusal is drawn: an
    // action pressed on a row selects it.
    controller.onNeedsCard = () => _onSelect?.call(entry);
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
        now: _now,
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
        onResume: config.onResume,
        onClose: config.onClose,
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

  /// Runs one store command, keeping the bridge's refusal to say beside the
  /// card, and leaving the action where it was so the person can decide again.
  Future<void> _command(String key, Future<Object?> Function() action) async {
    try {
      await action();
      _errors.remove(key);
    } catch (error) {
      _errors[key] = describeFailure(error);
    }
    onChanged();
  }

  /// A row's inline actions (D6), drawn from the ask rules the item's page and
  /// the Inbox use. A work item's asks come from its [ItemAskController]; an
  /// inbox ask with one or two plain choices posts them; anything that needs
  /// more (several questions, a typed answer, an item's own decision) offers
  /// *Answer*, which selects the row, where the pane collects it. A tap never
  /// does less than its label says.
  List<AskAction> rowActions(BuildContext context, NowEntry entry) {
    final controller = controllerFor(entry);
    if (controller != null) {
      final first = controller.item.asks.first;
      final built = controller.rowActions(context, first);
      return built.isEmpty ? [answerAction(entry)] : built;
    }
    final ask = entry.ask;
    if (ask == null) return const [];
    // A stopped item whose asks are not wired here is answered on its page
    // and in the pane, which opens it: *Answer* selects the row.
    if (entry.kind == NowGroupKind.stopped) return [answerAction(entry)];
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
      return [answerAction(entry, label: onlyOpen ? 'Open' : 'Answer')];
    }
    final post = _onAnswer;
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

  /// Every action [entry] admits right now, for the palette (R7): the item's
  /// own asks through its [ItemAskController] (every action, not only the two
  /// a row draws), or the inbox ask's own actions as its card offers them —
  /// all of them, not only the one or two a row has room for.
  ///
  /// An action that needs words or collected fields (a reply, a multi-question
  /// answer) selects the row, where the pane's card collects them, rather than
  /// posting an empty answer. Everything else presses the same answer path the
  /// card does.
  List<AskAction> allActions(BuildContext context, NowEntry entry) {
    final controller = controllerFor(entry);
    if (controller != null) {
      final all = controller.allActions(context);
      return all.isEmpty ? [answerAction(entry)] : all;
    }
    final ask = entry.ask;
    if (ask == null || entry.kind != NowGroupKind.needsYou) {
      return rowActions(context, entry);
    }
    final sending = ask.state == inbox.AskState.sending;
    final offered = ask.answeredInThread
        ? [
            for (final action in ask.actions)
              if (action.kind == inbox.AskActionKind.open) action,
          ]
        : ask.actions;
    if (offered.isEmpty) return [answerAction(entry)];
    return [
      for (final action in offered)
        AskAction(
          action.label,
          primary: action.primary,
          note: action.note,
          onTap: sending ? null : _allActionTap(entry, ask, action),
        ),
    ];
  }

  /// What one inbox ask action does when the palette runs it: an `open` opens
  /// what it names, a reply or a multi-question answer selects the row so the
  /// pane collects it, and every other action posts through the one answer
  /// path the card uses.
  VoidCallback? _allActionTap(
    NowEntry entry,
    inbox.Ask ask,
    inbox.AskAction action,
  ) {
    switch (action.kind) {
      case inbox.AskActionKind.open:
        final opens = action.opens;
        if (opens != null && opens.isNotEmpty) {
          final openItem = _onOpenItem;
          return openItem == null ? null : () => openItem(entry.host, opens);
        }
        final openPage = _onOpenFullPage;
        return openPage == null ? null : () => openPage(entry);
      case inbox.AskActionKind.reply:
      case inbox.AskActionKind.answer:
        final select = _onSelect;
        return select == null ? null : () => select(entry);
      case inbox.AskActionKind.option:
      case inbox.AskActionKind.decline:
      case inbox.AskActionKind.retry:
      case inbox.AskActionKind.dismiss:
      case inbox.AskActionKind.overrideBudget:
        final post = _onAnswer;
        if (post == null) return null;
        return () => unawaited(post(ask, action));
    }
  }

  /// *Answer*: it selects the row, where the pane collects the answer.
  AskAction answerAction(NowEntry entry, {String label = 'Answer'}) =>
      AskAction(label, primary: true, onTap: () => _onSelect?.call(entry));

  /// The ask and its answers for the pane: the item's own cards for a work
  /// item, or the inbox's `AnswerableAsk`, which keeps the reply field, the
  /// questions' fields, the failure and *Try again*.
  ///
  /// [afterAnswer] is handed an inbox answer's future when one is posted, so
  /// the caller can act on its outcome (Now selects the next entry once it went
  /// through). Null just posts it.
  ({Widget? card, bool hasReason}) card(
    BuildContext context,
    NowEntry entry, {
    Future<void> Function(Future<void> sent)? afterAnswer,
  }) {
    final controller = controllerFor(entry);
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
    final open = _onOpenFullPage;
    final openItem = _onOpenItem;
    final post = _onAnswer;
    return (
      card: AnswerableAsk(
        key: ValueKey('now-ask-${ask.key}'),
        ask: ask,
        placement: AskPlacement.detail,
        now: _now,
        showHeader: false,
        onAnswer: post == null
            ? null
            : (ask, action, {reply, answers}) {
                final sent = post(ask, action, reply: reply, answers: answers);
                unawaited(
                  afterAnswer == null ? _ignore(sent) : afterAnswer(sent),
                );
              },
        onOpenSource: open == null ? null : () => open(entry),
        onOpenItem: openItem == null
            ? null
            : (itemID) => openItem(entry.host, itemID),
      ),
      hasReason: false,
    );
  }

  static Future<void> _ignore(Future<void> sent) async {
    try {
      await sent;
    } catch (_) {
      // The inbox card draws the refusal and offers *Try again*.
    }
  }
}

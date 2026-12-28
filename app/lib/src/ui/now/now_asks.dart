import 'dart:async';

import '../../model/fleet_store.dart' show describeFailure;
import '../../model/floor_model.dart' show FloorOrderSummary;
import '../../model/inbox_model.dart' as inbox;
import '../../model/now_model.dart';
import '../../model/work_item_model.dart' show WorkItemView;
import '../factory/hold_sheets.dart';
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

/// An item's own page while it is mounted: the place its controller draws a
/// confirmation, a form or a refusal when the page is what the person sees.
class ItemPageHold {
  const ItemPageHold({required this.onScreen, required this.show});

  /// Whether the page is on screen, not kept offstage behind another.
  final bool Function() onScreen;

  /// Scrolls to the page's card.
  final VoidCallback show;
}

/// The ask rules behind a row's actions and a detail pane's card, shared by
/// Now, Work, the palette and an item's page, so that none draws a second
/// implementation of them.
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

  /// One controller per work item, by host and item.
  final _controllers = <String, ItemAskController>{};

  /// The pages showing each item.
  final _pages = <String, Set<ItemPageHold>>{};

  /// The bridge's refusal of the last command, per item.
  final _errors = <String, String>{};

  NowItemAsks? _itemAsksFor;
  HoldCommands? Function(String host, String itemID)? _holdFor;
  List<FloorOrderSummary> _orders = const [];
  Map<(String, String), FactoryItemStatus> _statuses = const {};
  List<inbox.Ask> _asks = const [];
  DateTime _now = DateTime.fromMillisecondsSinceEpoch(0);
  NowAnswer? _onAnswer;
  BuildContext? _phone;
  bool _pageOpen = false;

  /// Redraws an open card sheet, which is outside the list's tree.
  final _ticks = ValueNotifier(0);
  bool _cardOpen = false;
  bool _disposed = false;
  WorkItemAskDraft Function(String host, String itemID)? _draftFor;

  /// Each item's entry as last built, for what a failed command shows.
  final _entries = <String, NowEntry>{};
  ValueChanged<NowEntry>? _onSelect;
  ValueChanged<NowEntry>? _onOpenFullPage;
  void Function(String host, String itemID)? _onOpenItem;

  /// The controller of [itemID] for its own page, which binds it while it is
  /// on screen: what a row or the palette starts, the page shows. The page
  /// calls [detach] when it goes, and never disposes the controller.
  ItemAskController attach(
    String host,
    String itemID,
    ItemPageHold page, {
    WorkItemAskDraft? draft,
  }) {
    final key = _key(host, itemID);
    (_pages[key] ??= {}).add(page);
    return _controllerOf(host, itemID, draft: draft);
  }

  void detach(String host, String itemID, ItemPageHold page) =>
      _pages[_key(host, itemID)]?.remove(page);

  ItemPageHold? _shownPage(String key) =>
      _pages[key]?.where((page) => page.onScreen()).firstOrNull;

  ItemAskController _controllerOf(
    String host,
    String itemID, {
    WorkItemAskDraft? draft,
  }) {
    final key = _key(host, itemID);
    return _controllers.putIfAbsent(key, () {
      final made = ItemAskController(
        draft: draft ?? _draftFor?.call(host, itemID),
      );
      made.addListener(onChanged);
      made.onNeedsCard = () => _needsCard(key);
      return made;
    });
  }

  /// The page on screen draws what an action left to read. Without one, the
  /// pane does, so the row is selected, or on a phone the card opens over the
  /// list.
  void _needsCard(String key) {
    final page = _shownPage(key);
    if (page != null) return page.show();
    final entry = _entries[key];
    if (entry == null) return;
    if (_phone == null) {
      _onSelect?.call(entry);
    } else {
      unawaited(_showCard(entry));
    }
  }

  /// Gives the desk what the screen has now. [onSelect] is what *Answer* does
  /// on a row whose pane collects the answer: it selects the row.
  void configure({
    required NowItemAsks? itemAsksFor,
    required List<FloorOrderSummary> orders,
    required Map<(String, String), FactoryItemStatus> statuses,
    List<inbox.Ask> asks = const [],
    required DateTime now,
    NowAnswer? onAnswer,
    ValueChanged<NowEntry>? onSelect,
    ValueChanged<NowEntry>? onOpenFullPage,
    void Function(String host, String itemID)? onOpenItem,
    BuildContext? phone,
    bool pageOpen = false,
    WorkItemAskDraft Function(String host, String itemID)? draftFor,
    HoldCommands? Function(String host, String itemID)? holdFor,
  }) {
    _holdFor = holdFor;
    _phone = phone;
    _pageOpen = pageOpen;
    // After the frame: an open sheet reads what this build bound.
    if (_cardOpen) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!_disposed) _ticks.value++;
      });
    }
    _draftFor = draftFor;
    _itemAsksFor = itemAsksFor;
    _orders = orders;
    _statuses = statuses;
    _asks = asks;
    _now = now;
    _onAnswer = onAnswer;
    _onSelect = onSelect;
    _onOpenFullPage = onOpenFullPage;
    _onOpenItem = onOpenItem;
  }

  void dispose() {
    _disposed = true;
    _ticks.dispose();
    for (final controller in _controllers.values) {
      controller.dispose();
    }
    _controllers.clear();
  }

  /// A phone's place for what a row's action left to read: the item's own card,
  /// with its confirmation, form or refusal, over the list.
  Future<void> _showCard(NowEntry entry) async {
    final context = _phone;
    // The selected entry's page draws its card already, and an action that
    // opened a sheet of its own keeps it.
    if (context == null || _cardOpen || _pageOpen || !context.mounted) return;
    if (!(ModalRoute.of(context)?.isCurrent ?? true)) return;
    final controller = controllerFor(entry);
    if (controller == null) return _onSelect?.call(entry);
    _cardOpen = true;
    await Sheet.showLive<void>(
      context,
      listenable: Listenable.merge([controller, _ticks]),
      build: (context) =>
          Sheet(title: entry.title, child: controller.view(context)),
    );
    _cardOpen = false;
  }

  static String _key(String host, String itemID) => '$host/$itemID';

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
      merge: order.merge,
      statusOf: (id) => _statuses[(order.host, id)],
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
    final key = _key(entry.host, view.id);
    _entries[key] = entry;
    final controller = _controllerOf(entry.host, view.id);
    // The page on screen has bound it to what it holds: a second binding
    // would take its callbacks away.
    if (controller.isBound && _shownPage(key) != null) {
      return controller.item.asks.isEmpty ? null : controller;
    }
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
        drawsPlanChange: config.drawsPlanChange,
        onAuthorizePlanChange: config.onAuthorizePlanChange,
        onRejectPlanChange: config.onRejectPlanChange,
        onWithdrawPlanChange: config.onWithdrawPlanChange,
        onReproposePlanChange: config.onReproposePlanChange,
        planChangeThreadTitle: config.planChangeThreadTitle,
        onOpenPlanChangeThread: config.onOpenPlanChangeThread,
        insideThreadID: config.insideThreadID,
        onReview: config.onReview,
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
        stackMergeFor: config.stackMergeFor,
        stackProgress: config.stackProgress,
        onStopStack: config.onStopStack,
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
      // A phone's list has nowhere to say it: the card does.
      final entry = _entries[key];
      if (entry != null) unawaited(_showCard(entry));
    }
    onChanged();
  }

  /// What a deck card offers for [entry]: its choices, the primary first, and
  /// what *Answer in words* does, or null when no typed answer is taken.
  ({List<AskAction> choices, VoidCallback? words}) deckActions(
    BuildContext context,
    NowEntry entry,
  ) {
    if (entry.kind == NowGroupKind.held) {
      return (choices: const [], words: null);
    }
    final controller = controllerFor(entry);
    if (controller != null) {
      final all = _primaryFirst(controller.allActions(context));
      if (all.length <= 4) return (choices: all, words: null);
      final openPage = _onOpenFullPage;
      return (
        choices: [
          ...all.take(3),
          AskAction(
            'More choices',
            onTap: openPage == null ? null : () => openPage(entry),
          ),
        ],
        words: null,
      );
    }
    final ask = entry.ask;
    if (ask == null) return (choices: const [], words: null);
    if (ask.questions.length > 1) {
      return (
        choices: [
          AskAction('Answer', primary: true, onTap: _openAskCard(entry)),
        ],
        words: null,
      );
    }
    final offered = ask.answeredInThread
        ? [
            for (final action in ask.actions)
              if (action.kind == inbox.AskActionKind.open) action,
          ]
        : ask.actions;
    final sending = ask.state == inbox.AskState.sending;
    var hasWords = false;
    final choices = <AskAction>[];
    for (final action in offered) {
      if (action.kind == inbox.AskActionKind.reply ||
          action.kind == inbox.AskActionKind.answer) {
        hasWords = true;
        continue;
      }
      choices.add(
        AskAction(
          action.label,
          primary: action.primary,
          note: action.note,
          needsTap: _needsTap(ask, action),
          onTap: sending ? null : _allActionTap(entry, ask, action),
        ),
      );
    }
    return (
      choices: _primaryFirst(choices),
      words: hasWords ? _openAskCard(entry) : null,
    );
  }

  static List<AskAction> _primaryFirst(List<AskAction> actions) {
    final at = actions.indexWhere((action) => action.primary);
    if (at <= 0) return actions;
    return [
      actions[at],
      for (var i = 0; i < actions.length; i++)
        if (i != at) actions[i],
    ];
  }

  VoidCallback? _openAskCard(NowEntry entry) {
    final ask = entry.ask;
    if (ask == null) return null;
    return () => unawaited(_showAskCard(entry, ask.key));
  }

  inbox.Ask? _askByKey(String key) {
    for (final ask in _asks) {
      if (ask.key == key) return ask;
    }
    return null;
  }

  /// Opens an inbox ask's card in a sheet, live: what *Answer in words* and a
  /// several-question *Answer* do on a deck card.
  Future<void> _showAskCard(NowEntry entry, String key) async {
    final context = _phone;
    if (context == null || _cardOpen || _pageOpen || !context.mounted) return;
    if (!(ModalRoute.of(context)?.isCurrent ?? true)) return;
    _cardOpen = true;
    await Sheet.showLive<void>(
      context,
      listenable: _ticks,
      build: (sheetContext) {
        final ask = _askByKey(key);
        if (ask == null) {
          return Sheet(
            title: entry.title,
            child: const StateMessage.empty(
              message: 'That is no longer waiting on anyone.',
            ),
          );
        }
        return Sheet(
          title: entry.title,
          child: _answerableAsk(
            sheetContext,
            entry,
            ask,
            replyOpen: true,
            afterAnswer: (sent) async {
              try {
                await sent;
              } catch (_) {
                // A refusal is drawn on the card, which stays open.
              }
              WidgetsBinding.instance.addPostFrameCallback((_) {
                if (_disposed) return;
                final current = _askByKey(key);
                if (current?.state == inbox.AskState.failed) return;
                if (context.mounted) {
                  Navigator.of(context, rootNavigator: true).maybePop();
                }
              });
            },
          ),
        );
      },
    );
    _cardOpen = false;
  }

  /// A row's inline actions (D6), drawn from the ask rules the item's page and
  /// the Inbox use. A work item's asks come from its [ItemAskController]; an
  /// inbox ask with one or two plain choices posts them; anything that needs
  /// more (several questions, a typed answer, an item's own decision) offers
  /// *Answer*, which selects the row, where the pane collects it. A tap never
  /// does less than its label says.
  List<AskAction> rowActions(BuildContext context, NowEntry entry) {
    // A held item is its holder's: a row offers nothing on it (factory hold
    // D8), and its page says who has it.
    if (entry.kind == NowGroupKind.held || entry.merge != null) {
      return const [];
    }
    final controller = controllerFor(entry);
    if (controller != null) {
      final first = controller.item.asks.first;
      var built = controller.rowActions(context, first);
      if (built.isEmpty && _phone != null) {
        built = controller.choiceActions(context, first);
      }
      return built.isEmpty ? [answerAction(entry)] : built;
    }
    final ask = entry.ask;
    if (ask == null) return const [];
    // A stopped item whose asks are not wired here is answered on its page
    // and in the pane, which opens it: *Answer* selects the row.
    if (entry.kind == NowGroupKind.stopped) return [answerAction(entry)];
    if (entry.kind != NowGroupKind.needsYou) return const [];
    final actions = ask.actions;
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
    return [for (final action in actions) _posted(ask, action)];
  }

  /// Only answering a question, asking again or opening can be swiped
  /// through: allowing, declining or spending needs a tap (D17).
  static bool _needsTap(inbox.Ask ask, inbox.AskAction action) =>
      !(action.kind == inbox.AskActionKind.retry ||
          action.kind == inbox.AskActionKind.open ||
          (ask.kind == inbox.AskKind.question &&
              action.kind == inbox.AskActionKind.option));

  /// An inbox ask's action, posted as its card posts it.
  AskAction _posted(inbox.Ask ask, inbox.AskAction action) {
    final post = _onAnswer;
    return AskAction(
      action.label,
      primary: action.primary,
      note: action.note,
      needsTap: _needsTap(ask, action),
      onTap: post == null || ask.state == inbox.AskState.sending
          ? null
          : () => unawaited(post(ask, action)),
    );
  }

  /// Every action [entry] admits right now, for the palette (R7) and a phone
  /// row's long press: the item's own asks through its [ItemAskController] (every action, not only the two
  /// a row draws), or the inbox ask's own actions as its card offers them —
  /// all of them, not only the one or two a row has room for.
  ///
  /// An action that needs words or collected fields (a reply, a multi-question
  /// answer) selects the row, where the pane's card collects them, rather than
  /// posting an empty answer. Everything else presses the same answer path the
  /// card does.
  List<AskAction> allActions(BuildContext context, NowEntry entry) {
    if (entry.kind == NowGroupKind.held) return const [];
    final hold = _holdTap(context, entry);
    return [
      if (entry.merge == null) ..._askActions(context, entry),
      if (hold != null) AskAction(holdLabel, onTap: hold),
    ];
  }

  /// A row's menu: what may be done to the item whatever it is waiting on.
  List<MenuChoice> menu(BuildContext context, NowEntry entry) {
    final hold = _holdTap(context, entry);
    return [if (hold != null) MenuChoice(holdLabel, holdTip, onSelect: hold)];
  }

  /// Opens the *Hold…* sheet for [entry]'s item, or null when its status does
  /// not list a hold.
  VoidCallback? _holdTap(BuildContext context, NowEntry entry) {
    final view = viewFor(entry);
    if (view == null || !view.canHold) return null;
    final commands = _holdFor?.call(entry.host, view.id);
    if (commands == null) return null;
    final at = _now;
    return () => unawaited(
      showHoldSheet(context, HoldAsk.take, [commands], now: () => at),
    );
  }

  List<AskAction> _askActions(BuildContext context, NowEntry entry) {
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
          needsTap: _needsTap(ask, action),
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
    if (entry.kind == NowGroupKind.held) {
      return (card: null, hasReason: false);
    }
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
    return (
      card: _answerableAsk(context, entry, ask, afterAnswer: afterAnswer),
      hasReason: false,
    );
  }

  Widget _answerableAsk(
    BuildContext context,
    NowEntry entry,
    inbox.Ask ask, {
    Future<void> Function(Future<void> sent)? afterAnswer,
    bool replyOpen = false,
  }) {
    final open = _onOpenFullPage;
    final openItem = _onOpenItem;
    final post = _onAnswer;
    return AnswerableAsk(
      key: ValueKey('now-ask-${ask.key}'),
      ask: ask,
      placement: AskPlacement.detail,
      now: _now,
      showHeader: false,
      replyOpen: replyOpen,
      onAnswer: post == null
          ? null
          : (asked, action, {reply, answers}) {
              final sent = post(asked, action, reply: reply, answers: answers);
              unawaited(
                afterAnswer == null ? _ignore(sent) : afterAnswer(sent),
              );
            },
      onOpenSource: open == null ? null : () => open(entry),
      onOpenItem: openItem == null
          ? null
          : (itemID) => openItem(entry.host, itemID),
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

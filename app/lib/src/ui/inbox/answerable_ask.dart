import '../../model/age.dart';
import '../../model/inbox_model.dart' as model;
import '../../model/local_time.dart' show exactTimeLabel;
import '../../model/work_item_model.dart' show roleWords;
import '../kit/kit.dart';

/// Posts an answer: the action, with the reply's words or one answer per
/// question when the ask needs them. The signature of InboxModel.answer.
typedef AnswerAsk = void Function(
  model.Ask ask,
  model.AskAction action, {
  String? reply,
  List<String>? answers,
});

/// One ask a person can answer where it is drawn: the AskCard, a reply
/// field, one field per question of a multi-question ask, and the failure
/// with Try again. Needs you, the Overview and a thread's pinned ask all
/// draw this.
///
/// Answering it is one action wherever the card is drawn (design-system.md
/// §5): a reply opens its field here, a collected answer posts one answer per
/// question, and a failure says why and offers the same answer again. What
/// the card itself offers differs by place, and only there: the Overview has
/// no room for a request that asks several questions, so it sends the person
/// to Needs you, and a work item's ask is answered in the item's own thread.
class AnswerableAsk extends StatefulWidget {
  const AnswerableAsk({
    super.key,
    required this.ask,
    required this.placement,
    required this.now,
    this.onAnswer,
    this.onOpenSource,
    this.onOpenInbox,
    this.onOpenItem,
    this.showHeader = true,
    this.replyOpen = false,
    this.namesHost = true,
  });

  /// Whether a phone's card names the ask's host over itself. A screen that
  /// knows there is only one host leaves it out.
  final bool namesHost;

  final model.Ask ask;
  final AskPlacement placement;
  final DateTime now;
  final AnswerAsk? onAnswer;
  final VoidCallback? onOpenSource;

  /// Opens one work item by its id: what an open action that names another
  /// item leads to, such as a finish whose merge waits on a need (factory
  /// reliability 10). Null falls back to [onOpenSource], which is the ask's
  /// own source.
  final void Function(String itemID)? onOpenItem;

  /// The Overview's way out for an ask it has no room to collect: a
  /// multi-question ask offers Open Needs you instead of its fields.
  final VoidCallback? onOpenInbox;

  /// Whether the card draws its own title line; a pane that names the ask in
  /// its header leaves it out (see [AskCard.showHeader]).
  final bool showHeader;

  /// Opens the reply field at once, for a caller that asked for words.
  final bool replyOpen;

  @override
  State<AnswerableAsk> createState() => _AnswerableAskState();
}

class _AnswerableAskState extends State<AnswerableAsk> {
  /// Whether this card's reply field is open. One card answers one ask, so
  /// the field, its draft and the last answer are the card's own.
  bool _replying = false;
  final _reply = TextEditingController();

  /// The answer being collected for each question of a multi-question ask,
  /// by question index.
  final _answers = <int, TextEditingController>{};

  /// The chosen option indexes of each question, by question index. For a
  /// question offering answers, the last index is "Something else".
  final _chosen = <int, Set<int>>{};

  /// Whether "Something else" is open for each question, by question index.
  final _other = <int, bool>{};

  /// The node each question's "Your answer" field takes its keyboard from, by
  /// question index. Choosing "Something else" puts the keyboard in that
  /// question's field, which `autofocus` cannot do when another question's
  /// field already holds it.
  final _answerFocus = <int, FocusNode>{};

  /// The action this ask was last answered with, so a failure's retry posts
  /// the same one rather than guessing.
  model.AskAction? _lastAction;

  /// The words of the last free reply, so a failure's retry sends them again.
  String? _lastReplyText;

  /// Whether an answer this card sent is still in flight. It guards a second
  /// tap before the ask's own state catches up.
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    _replying =
        widget.replyOpen &&
        widget.ask.actions.any(
          (action) => action.kind == model.AskActionKind.reply,
        );
  }

  @override
  void didUpdateWidget(AnswerableAsk oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.ask.key != widget.ask.key) {
      _resetForAsk();
      return;
    }
    if (widget.ask.state != model.AskState.sending) _busy = false;
  }

  /// A different ask: nothing the previous one collected may be drawn as
  /// this one's choice or posted as its answer. A card can be handed a new
  /// ask where it stands (a work item's next parked request), and its state
  /// is keyed by question index, so it is cleared rather than left behind.
  void _resetForAsk() {
    _chosen.clear();
    _other.clear();
    for (final controller in _answers.values) {
      controller.clear();
    }
    _lastAction = null;
    _lastReplyText = null;
    _busy = false;
    _reply.clear();
    _replying =
        widget.replyOpen &&
        widget.ask.actions.any(
          (action) => action.kind == model.AskActionKind.reply,
        );
  }

  @override
  void dispose() {
    _reply.dispose();
    for (final controller in _answers.values) {
      controller.dispose();
    }
    for (final node in _answerFocus.values) {
      node.dispose();
    }
    super.dispose();
  }

  model.Ask get _ask => widget.ask;

  /// Whether the ask wants one answer per question, collected together.
  bool get _many => _ask.questions.length > 1;

  /// Whether this placement draws a lone question's offered answers as rows.
  bool get _listsHere => switch (widget.placement) {
    AskPlacement.inbox || AskPlacement.detail || AskPlacement.thread => true,
    AskPlacement.overview || AskPlacement.deck => false,
  };

  /// Whether [ask] is one question that offers answers, drawn as a list here.
  bool _loneOptions(model.Ask ask) =>
      ask.kind == model.AskKind.question &&
      ask.questions.length == 1 &&
      ask.questions.first.options.isNotEmpty &&
      _listsHere;

  /// Whether the ask's questions are drawn under the card as fields and lists.
  bool _fieldsShown(model.Ask ask) =>
      _many && widget.placement != AskPlacement.overview;

  Set<int> _chosenAt(int index) => _chosen.putIfAbsent(index, () => <int>{});

  bool _otherAt(int index) => _other[index] ?? false;

  bool _sending(model.Ask ask) => ask.state == model.AskState.sending || _busy;

  /// Whether [question] has an answer: a chosen row or words in its field.
  bool _questionAnswered(model.AskQuestion question, int index) {
    final text = _answerFields(index).text.trim();
    if (question.options.isEmpty) return text.isNotEmpty;
    final chosen = _chosen[index] ?? const <int>{};
    if (question.multi) {
      if (chosen.any((row) => row < question.options.length)) return true;
      return _otherAt(index) && text.isNotEmpty;
    }
    if (chosen.isEmpty) return false;
    final row = chosen.first;
    if (row < question.options.length) return true;
    return _otherAt(index) && text.isNotEmpty;
  }

  /// One question's answer as the agent reads it: chosen options' wire values
  /// in the options' order, then the typed words as one more answer.
  String _answerValue(model.AskQuestion question, int index) {
    final text = _answerFields(index).text.trim();
    if (question.options.isEmpty) return text;
    final chosen = _chosen[index] ?? const <int>{};
    if (question.multi) {
      return [
        for (var row = 0; row < question.options.length; row++)
          if (chosen.contains(row)) question.options[row].value,
        if (_otherAt(index) && text.isNotEmpty) text,
      ].join(', ');
    }
    if (chosen.isEmpty) return '';
    final row = chosen.first;
    if (row < question.options.length) return question.options[row].value;
    return _otherAt(index) ? text : '';
  }

  @override
  Widget build(BuildContext context) {
    final ask = _ask;
    final sending = ask.state == model.AskState.sending;
    final failed = ask.state == model.AskState.failed;
    final fields = _fieldsShown(ask);
    final lone = _loneOptions(ask);
    // On a narrow layout the card's source line is the first thing ellipsized
    // away, and the host that owns the ask is the one fact an answer must not
    // lose (F13). It is drawn above the card, and so above the approval's
    // actions, rather than inside them.
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (narrow && widget.namesHost)
          Padding(
            padding: const EdgeInsets.only(left: Space.s4, bottom: Space.s4),
            child: Text(
              'On ${ask.host}',
              key: const ValueKey('ask-host'),
              style: Ember.of(context).small.tint(Ember.of(context).muted),
            ),
          ),
        AskCard(
          kind: _kind(ask.kind),
          title: fields ? '${ask.questions.length} questions' : ask.title,
          body: fields || lone || ask.body.isEmpty ? null : ask.body,
          waiting: sending ? 'sending…' : relativeAge(ask.since, widget.now),
          waitingSince: exactTimeLabel(ask.since),
          source: ask.provenance,
          onOpenSource: widget.onOpenSource,
          placement: widget.placement,
          showHeader: widget.showHeader,
          actions: fields || lone ? const [] : _actions(ask),
        ),
        // The Overview has no room to collect them: it offers Open inbox
        // instead, so its fields are never drawn.
        if (fields) _questionFields(ask) else if (lone) _loneQuestion(ask),
        if (!lone && _replying) _replyField(ask),
        if (failed) _failure(ask),
      ],
    );
  }

  /// The card's action row: the one thing that differs by where it is drawn.
  ///
  /// A work item's four asks are answered in the item's own thread — they
  /// carry its version and its reviewed identity — so the Inbox shows them
  /// without a control that would do nothing, and the Overview opens the
  /// item. In their thread they keep the actions, because that is the place
  /// they are answered at. A request that asks several questions commits
  /// them together, under the fields that collect them, so its card carries
  /// no action row in the places that collect them.
  List<AskAction> _actions(model.Ask ask) {
    if (ask.answeredInThread) {
      return switch (widget.placement) {
        AskPlacement.overview => [
          AskAction(
            'Open in the factory',
            primary: true,
            onTap: widget.onOpenSource,
            note: ask.thread == null
                ? 'This ask names no work item to open.'
                : null,
          ),
        ],
        AskPlacement.inbox || AskPlacement.detail => [
          // The one thing the list can do with an ask it does not answer:
          // open where it is answered. A stop on known findings is drawn
          // this way, so the acceptance that needs the findings in view is
          // never offered here (design C5). An action that names another item
          // — a finish whose merge waits on a need — opens that item, so its
          // label and what it does agree (factory reliability 10).
          for (final action in ask.actions)
            if (action.kind == model.AskActionKind.open)
              AskAction(
                action.label,
                primary: action.primary,
                onTap: _openTap(action),
                note: _openNote(action),
              ),
        ],
        AskPlacement.thread => _offered(ask),
        AskPlacement.deck => const [],
      };
    }
    if (_many) {
      if (widget.placement == AskPlacement.overview) {
        // Several questions need an answer for each, and the Overview has no
        // room to collect them: the card sends the person to Needs you,
        // which draws every question of the request. Answering here would
        // post a partial shape, which the agent reads as declined
        // (internal/acp/questions.go).
        return [
          AskAction('Open Needs you', primary: true, onTap: widget.onOpenInbox),
        ];
      }
      // The fields under the card carry the actions that post them.
      return const [];
    }
    return _offered(ask);
  }

  /// The ask's own actions, each posting through the one answer path.
  List<AskAction> _offered(model.Ask ask) => [
    for (final action in ask.actions) _offeredAction(ask, action),
  ];

  AskAction _offeredAction(model.Ask ask, model.AskAction action) {
    final tap = _tap(ask, action);
    return AskAction(
      action.label,
      primary: action.primary,
      onTap: tap,
      note: tap != null
          ? null
          : widget.onAnswer == null
          ? 'This ask cannot be answered here'
          : _sending(ask)
          ? 'The answer is being sent'
          : 'Answer every question first',
    );
  }

  /// The questions of a multi-question ask, one answer each, and the actions
  /// that post them all.
  ///
  /// Every question is answered before anything is sent: the agent wants one
  /// answer per question, in the request's order, and reads a short list as
  /// a decline (`internal/acp/questions.go`), so a card that collected only
  /// some of them would silently lose the whole request. Each question's
  /// offered answers are rows (design-system.md §10, `OptionList`) with
  /// "Something else" last; a question that offers none keeps its field.
  Widget _questionFields(model.Ask ask) {
    return Padding(
      padding: const EdgeInsets.only(top: Space.s8, left: Space.s12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (final (index, question) in ask.questions.indexed) ...[
            if (index > 0) const SizedBox(height: Space.s12),
            _questionBlock(ask, question, index, showText: true),
          ],
          const SizedBox(height: Space.s12),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              for (final action in ask.actions)
                () {
                  final tap = _tap(ask, action);
                  final reason = tap != null
                      ? null
                      : widget.onAnswer == null
                      ? 'This ask cannot be answered here'
                      : _sending(ask)
                      ? 'The answer is being sent'
                      : 'Answer every question first';
                  return action.primary
                      ? Btn.primary(action.label, onTap: tap, reason: reason)
                      : Btn(action.label, onTap: tap, reason: reason);
                }(),
            ],
          ),
        ],
      ),
    );
  }

  /// One lone question that offers answers, with its rows under the card.
  Widget _loneQuestion(model.Ask ask) {
    return Padding(
      padding: const EdgeInsets.only(top: Space.s8, left: Space.s12),
      child: _questionBlock(
        ask,
        ask.questions.first,
        0,
        showText: false,
        lone: true,
      ),
    );
  }

  /// One question, drawn once: its words, its offered answers as rows with
  /// "Something else" last, and the field its own words go in.
  Widget _questionBlock(
    model.Ask ask,
    model.AskQuestion question,
    int index, {
    required bool showText,
    bool lone = false,
  }) {
    final e = Ember.of(context);
    // Without an answer path nothing here may change what is drawn as sent,
    // just as a card already sending may not be answered twice.
    final disabled = _sending(ask) || widget.onAnswer == null;
    if (question.options.isEmpty) {
      return Field(
        label: question.text,
        controller: _answerFields(index),
        enabled: !disabled,
        onChanged: (_) => setState(() {}),
      );
    }
    final children = <Widget>[
      if (showText) ...[
        Text(question.text, style: e.body),
        const SizedBox(height: Space.s8),
      ],
      OptionList(
        options: [
          for (final option in question.options)
            OptionItem(option.label, description: option.description),
          const OptionItem('Something else'),
        ],
        chosen: _chosenAt(index),
        several: question.multi,
        onChoose: disabled
            ? null
            : (row) => _chooseRow(ask, question, index, row, lone: lone),
      ),
    ];
    if (_otherAt(index)) {
      children.add(const SizedBox(height: Space.s8));
      children.add(
        Field(
          label: 'Your answer',
          controller: _answerFields(index),
          focusNode: _answerNode(index),
          enabled: !disabled,
          onChanged: (_) => setState(() {}),
          onSubmitted: (_) {
            if (lone && !question.multi) {
              _sendSomethingElse(ask, question, index);
            }
          },
        ),
      );
      if (lone && !question.multi) {
        children.add(const SizedBox(height: Space.s8));
        children.add(
          Align(
            alignment: Alignment.centerLeft,
            child: Btn.primary(
              'Send',
              onTap: disabled || !_questionAnswered(question, index)
                  ? null
                  : () => _sendSomethingElse(ask, question, index),
              reason: disabled
                  ? (widget.onAnswer == null
                        ? 'This ask cannot be answered here'
                        : 'The answer is being sent')
                  : !_questionAnswered(question, index)
                  ? 'Write an answer first'
                  : null,
            ),
          ),
        );
      }
    }
    if (lone && question.multi) {
      children.add(const SizedBox(height: Space.s8));
      children.add(
        Align(
          alignment: Alignment.centerLeft,
          child: Btn.primary(
            'Answer',
            onTap: disabled || !_questionAnswered(question, index)
                ? null
                : () => _sendLoneMulti(ask, question, index),
            reason: disabled
                ? (widget.onAnswer == null
                      ? 'This ask cannot be answered here'
                      : 'The answer is being sent')
                : !_questionAnswered(question, index)
                ? 'Choose an answer first'
                : null,
          ),
        ),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: children,
    );
  }

  /// A row of one question's list was pressed: an offered answer or
  /// "Something else".
  void _chooseRow(
    model.Ask ask,
    model.AskQuestion question,
    int index,
    int row, {
    required bool lone,
  }) {
    if (_sending(ask) || widget.onAnswer == null) return;
    final somethingElse = row >= question.options.length;
    setState(() {
      final chosen = _chosenAt(index);
      if (somethingElse) {
        if (question.multi) {
          if (_otherAt(index)) {
            _other[index] = false;
            chosen.remove(row);
          } else {
            _other[index] = true;
            chosen.add(row);
          }
        } else {
          chosen
            ..clear()
            ..add(row);
          _other[index] = true;
        }
      } else if (question.multi) {
        if (!chosen.remove(row)) chosen.add(row);
      } else {
        chosen
          ..clear()
          ..add(row);
        _other[index] = false;
      }
    });
    if (somethingElse && _otherAt(index)) {
      // The field has just been built under this question's list: the keyboard
      // goes to it rather than staying in another question's field.
      final node = _answerNode(index);
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && _otherAt(index)) node.requestFocus();
      });
    }
    if (lone && !question.multi && !somethingElse) {
      _sendLoneOption(ask, question, row);
    }
  }

  /// Choosing an answer of a lone single-choice question sends it at once,
  /// through the option action its button used.
  void _sendLoneOption(model.Ask ask, model.AskQuestion question, int row) {
    if (_sending(ask) || widget.onAnswer == null) return;
    final option = question.options[row];
    final action = ask.actions
        .where(
          (action) =>
              action.kind == model.AskActionKind.option &&
              action.label == option.label,
        )
        .firstOrNull;
    if (action == null) return;
    final tap = _tap(ask, action);
    if (tap == null) return;
    _markBusy();
    tap();
  }

  /// "Something else" on a lone single-choice question sends its typed words
  /// through the reply action.
  void _sendSomethingElse(
    model.Ask ask,
    model.AskQuestion question,
    int index,
  ) {
    if (_sending(ask) || widget.onAnswer == null) return;
    final text = _answerFields(index).text.trim();
    if (text.isEmpty) return;
    final reply = ask.actions
        .where((action) => action.kind == model.AskActionKind.reply)
        .firstOrNull;
    if (reply == null) return;
    _lastAction = reply;
    _lastReplyText = text;
    _markBusy();
    widget.onAnswer?.call(ask, reply, reply: text);
  }

  /// A lone question that takes several answers sends them all, joined, as
  /// one reply.
  void _sendLoneMulti(model.Ask ask, model.AskQuestion question, int index) {
    if (_sending(ask) ||
        widget.onAnswer == null ||
        !_questionAnswered(question, index)) {
      return;
    }
    final reply = ask.actions
        .where((action) => action.kind == model.AskActionKind.reply)
        .firstOrNull;
    if (reply == null) return;
    final text = _answerValue(question, index);
    _lastAction = reply;
    _lastReplyText = text;
    _markBusy();
    widget.onAnswer?.call(ask, reply, reply: text);
  }

  void _markBusy() {
    if (!mounted) return;
    setState(() => _busy = true);
  }

  /// What an open action leads to: the item it names when it names one, else
  /// the ask's own source.
  ///
  /// A finish that waits on another merge labels its primary with the need's
  /// short id, so opening the ask's own item there would be a control that
  /// says one thing and does another (factory reliability 10).
  VoidCallback? _openTap(model.AskAction action) {
    final opens = action.opens;
    if (opens != null && opens.isNotEmpty) {
      final open = widget.onOpenItem;
      // A host that cannot open an individual item draws none rather than a
      // label pointing at the wrong one.
      return open == null ? null : () => open(opens);
    }
    return widget.onOpenSource;
  }

  /// Why an open action cannot be pressed, from the condition that disabled it:
  /// an item named with no opener, or a source this screen cannot open (T5).
  String? _openNote(model.AskAction action) {
    if (_openTap(action) != null) return null;
    final opens = action.opens;
    if (opens != null && opens.isNotEmpty) {
      return 'This item cannot be opened here';
    }
    return 'This screen cannot open it';
  }

  /// What [action] does when it is tapped, or null when it cannot be: an ask
  /// with no answer path posts nothing, an ask being sent is not answered
  /// twice, and the collected answer is posted only once every question has
  /// one.
  VoidCallback? _tap(model.Ask ask, model.AskAction action) {
    // A place is not something a model holds: an ask that opens something is
    // the screen's to open, and posts nothing (F5 decision 6).
    if (action.kind == model.AskActionKind.open) {
      final tap = _openTap(action);
      if (tap != null) return tap;
    }
    if (widget.onAnswer == null) return null;
    if (_sending(ask)) return null;
    if (action.kind == model.AskActionKind.answer && !_complete(ask)) {
      return null;
    }
    return () => _choose(ask, action);
  }

  TextEditingController _answerFields(int index) =>
      _answers.putIfAbsent(index, TextEditingController.new);

  FocusNode _answerNode(int index) =>
      _answerFocus.putIfAbsent(index, FocusNode.new);

  /// Whether every question of [ask] has an answer.
  bool _complete(model.Ask ask) => [
    for (var i = 0; i < ask.questions.length; i++)
      _questionAnswered(ask.questions[i], i),
  ].every((answered) => answered);

  /// Posts the answer collected for every question, in the request's order.
  void _submit(model.Ask ask) {
    final action = ask.actions
        .where((action) => action.kind == model.AskActionKind.answer)
        .firstOrNull;
    if (action == null ||
        _sending(ask) ||
        widget.onAnswer == null ||
        !_complete(ask)) {
      return;
    }
    _lastAction = action;
    _markBusy();
    widget.onAnswer?.call(
      ask,
      action,
      answers: [
        for (var i = 0; i < ask.questions.length; i++)
          _answerValue(ask.questions[i], i),
      ],
    );
  }

  /// A chosen action: a reply opens its field, a collected answer posts every
  /// question's, and anything else is posted as it is.
  void _choose(model.Ask ask, model.AskAction action) {
    if (ask.kind == model.AskKind.question) {
      switch (action.kind) {
        case model.AskActionKind.reply:
          setState(() {
            _replying = true;
            _reply.clear();
          });
          return;
        case model.AskActionKind.answer:
          _submit(ask);
          return;
        case model.AskActionKind.decline:
        case model.AskActionKind.option:
          break;
        case model.AskActionKind.open:
        case model.AskActionKind.retry:
        case model.AskActionKind.dismiss:
        case model.AskActionKind.overrideBudget:
          // A pull request's ask offers these; a question's does not.
          return;
      }
    }
    _lastAction = action;
    _markBusy();
    widget.onAnswer?.call(ask, action);
  }

  /// The free reply, once it has words.
  Widget _replyField(model.Ask ask) {
    final reply = ask.actions.where(
      (action) => action.kind == model.AskActionKind.reply,
    );
    final disabled = _sending(ask) || widget.onAnswer == null;
    return Padding(
      padding: const EdgeInsets.only(top: Space.s8, left: Space.s12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Field(
            label: 'Your answer',
            controller: _reply,
            hint: 'What the agent should hear',
            enabled: !disabled,
            onSubmitted: (_) => _sendReply(ask, reply.firstOrNull),
          ),
          const SizedBox(height: Space.s8),
          Row(
            children: [
              Btn.primary(
                'Send',
                onTap: disabled
                    ? null
                    : () => _sendReply(ask, reply.firstOrNull),
              ),
              const SizedBox(width: Space.s8),
              Btn('Cancel', onTap: () => setState(() => _replying = false)),
            ],
          ),
        ],
      ),
    );
  }

  void _sendReply(model.Ask ask, model.AskAction? reply) {
    if (reply == null || _sending(ask) || widget.onAnswer == null) return;
    final text = _reply.text.trim();
    // An empty reply is not an answer: the model drops it without notifying,
    // which would leave this card busy with its field closed.
    if (text.isEmpty) return;
    _lastAction = reply;
    _lastReplyText = text;
    setState(() {
      _busy = true;
      _replying = false;
    });
    widget.onAnswer?.call(ask, reply, reply: text);
  }

  /// What went wrong, and the one action a failure offers: the same answer
  /// again.
  Widget _failure(model.Ask ask) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.only(top: Space.s8, left: Space.s12),
      child: Wrap(
        spacing: Space.s8,
        runSpacing: Space.s8,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          Text(
            ask.error ?? 'The answer did not go through.',
            style: e.small.tint(e.err),
          ),
          Btn('Try again', onTap: () => _retry(ask)),
        ],
      ),
    );
  }

  void _retry(model.Ask ask) {
    final action = _lastAction ?? ask.actions.firstOrNull;
    if (action == null || _sending(ask) || widget.onAnswer == null) return;
    if (action.kind == model.AskActionKind.answer) {
      // The fields still hold what was typed, so the collected answer is
      // rebuilt rather than posted half-empty.
      _submit(ask);
      return;
    }
    if (action.kind == model.AskActionKind.reply) {
      // A reply carries words, and the field still holds them: posting the
      // action alone would be an empty answer, which the model drops.
      final words = _lastReplyText ?? _reply.text;
      if (words.trim().isEmpty) return;
      _lastAction = action;
      _lastReplyText = words;
      _markBusy();
      widget.onAnswer?.call(ask, action, reply: words);
      return;
    }
    _lastAction = action;
    _markBusy();
    widget.onAnswer?.call(ask, action);
  }

  /// An ask's kind in the kit's vocabulary (§5: one card, every ask).
  ///
  /// A work item's four asks are drawn with the kit's existing kinds (F6):
  /// the card's title and body say what is being decided, and four new kinds
  /// would be a design-system change that says nothing more.
  static AskKind _kind(model.AskKind kind) => askKindOf(kind);
}

/// The kit's kind for [kind]: today's private `_kind`, made shared.
AskKind askKindOf(model.AskKind kind) => switch (kind) {
  model.AskKind.approval => AskKind.approval,
  model.AskKind.question => AskKind.question,
  model.AskKind.intake => AskKind.intake,
  model.AskKind.pull => AskKind.pull,
  model.AskKind.reviewDraft => AskKind.review,
  model.AskKind.network => AskKind.network,
  model.AskKind.approvalDraft => AskKind.approval,
  model.AskKind.decision => AskKind.decision,
  model.AskKind.recovery => AskKind.decision,
  model.AskKind.completion => AskKind.decision,
  model.AskKind.planChange => AskKind.decision,
  model.AskKind.budgetPaused => AskKind.budgetPaused,
  model.AskKind.plans => AskKind.decision,
};

/// One request a worker of a work item is parked on: which worker asks, and the
/// ask itself (factory reliability finding 7).
typedef WorkerAskView = ({String role, model.Ask ask});

/// The key of one worker's request card, where several are drawn together.
///
/// A request's id is unique only within its session — most agents' first call
/// is `ollama-0` — so two workers parked at once can report the same id. The
/// host and session are what an answer names too, so they disambiguate the
/// cards as they disambiguate the answers.
String workerAskKey(model.Ask ask) =>
    'worker-ask/${ask.host}/${ask.sessionId}/${ask.id}';

/// A worker's own request, drawn where the item is shown — the item's page and
/// the Floor's inspector alike.
///
/// The request is an [AnswerableAsk] here as it is in Needs you, so it is
/// answered one way wherever it appears (design-system.md §5); what this widget
/// adds is only the line naming the worker that is parked on it.
class WorkerAskCard extends StatelessWidget {
  const WorkerAskCard({
    super.key,
    required this.role,
    required this.ask,
    required this.now,
    this.onAnswer,
  });

  /// The worker's role on the item (implementer, reviewer, …), in the bridge's
  /// words.
  final String role;
  final model.Ask ask;
  final DateTime now;
  final AnswerAsk? onAnswer;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final words = roleWords(role.trim());
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.only(left: Space.s4),
          child: Text(
            words.isEmpty
                ? 'A worker is waiting on you'
                : '$words is waiting on you',
            style: e.small.tint(e.muted),
          ),
        ),
        const SizedBox(height: Space.s4),
        AnswerableAsk(
          ask: ask,
          // In its thread the card keeps its actions: the item's page and the
          // Floor are where the request is answered (design C5).
          placement: AskPlacement.thread,
          now: now,
          onAnswer: onAnswer,
        ),
      ],
    );
  }
}

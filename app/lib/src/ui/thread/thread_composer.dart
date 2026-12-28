import 'dart:async';

import '../../model/agent_options_model.dart';
import '../../model/child_thread_model.dart';
import '../../model/marshal_reference.dart';
import '../../model/composer_model.dart';
import '../../model/place.dart';
import '../../model/stack_store.dart';
import '../../model/thread_view_state.dart';
import '../kit/kit.dart';
import 'command_result.dart';

/// Where a thread's draft stands besides this device, in one line, or null when
/// the daemon keeps no copy at all (remote Studio plan 3 task 2).
///
/// A draft that is shared says nothing: it is the ordinary case, and narrating
/// it would be noise above every field. A draft that is *not* shared says so,
/// because that is the fact a person would otherwise be surprised by — they
/// typed on one device and expected it on the other.
///
/// It is a free function rather than a widget so the words a test asserts and
/// the words a screen draws are the same function.
String? sharingWords(ThreadViewState view) => switch (view.sharing) {
  DraftSharing.local => null,
  DraftSharing.shared => null,
  DraftSharing.saving => null,
  DraftSharing.failed => 'This reply is on this device only, not saved yet.',
  DraftSharing.conflict => 'Another device edited this reply.',
};

/// What became of the draft's last send, in the composer's and the receipt
/// model's own words (design.md D4): sending, sent, delivered, already sent,
/// not sent, delivery unknown or conflicting.
///
/// It is a free function, as [sharingWords] is, so the words a test asserts
/// and the line the composer draws are the same words. A submission is never
/// an acknowledgement: only the bridge's own answer says "Sent", and
/// "Delivered" is its own report that the send reached the runtime — a
/// receipt's `dispatched` or `completed`, which [ComposerModel.sendDelivered]
/// carries.
String sendStandingWords(PendingSend pending, {required bool delivered}) {
  if (pending.standing == SendStanding.accepted && delivered) {
    return 'Delivered';
  }
  return pending.standing.words;
}

/// A thread's composer (design-system.md §5): the kit's `Composer`, bound to
/// the thread's draft and to [ComposerModel]'s routes.
///
/// The draft lives in the thread's [ThreadViewState], so switching threads
/// keeps each draft and a reconnect loses none of it.
///
/// It names the recipient of the conversation above the field when the host
/// gives one — the project's agent here, **Marshal** for a coordinator thread
/// (agent-first Studio, task 5) — so a person reading a transcript always knows
/// who the next turn is addressed to. It is a parameter rather than a fact
/// derived here: this widget draws, and who a thread belongs to is the host's.
class ThreadComposer extends StatefulWidget {
  const ThreadComposer({
    this.talk = false,
    this.picks = const [],
    this.attachChoices = const [],
    this.autofocus = false,
    this.note,
    super.key,
    required this.model,
    required this.view,
    this.recipient,
    this.agentOptions,
    this.agentTitle,
    this.onMode,
    this.onModel,
    this.onOpenHost,
    this.referenceSlot,
    this.referenceBlock,
    this.onReferenceSent,
    this.hint,
    this.consume,
    this.quotes = const [],
    this.quoted,
    this.focusRequests,
    this.onSend,
    this.connection,
  });

  /// The transcript this composer writes under. While it is connecting, the
  /// field takes text, Send is off and Stop is not drawn. Null never blocks.
  final StackStore? connection;

  /// Comments the next message carries, drawn over the field.
  final List<ComposerQuote> quotes;

  /// The lines those comments are sent as, ahead of what is typed, and what
  /// marks them sent once the message is acknowledged.
  final ({String text, VoidCallback sent}) Function()? quoted;

  /// Each change puts the keyboard in the field.
  final Listenable? focusRequests;

  /// Told when a message is about to be sent.
  final VoidCallback? onSend;

  /// Drawn as a talk's box (marshal-threads T8): [picks] before the model,
  /// more on the paperclip, and the keyboard taken when it opens.
  final bool talk;
  final List<ComposerPick> picks;
  final List<MenuChoice> attachChoices;
  final bool autofocus;

  /// One quiet line under the chips, when the host's reading leaves something
  /// to say about the model the thread starts on.
  final String? note;

  final ComposerModel model;
  final ThreadViewState view;

  /// The model and effort options of the engine this thread runs on: the
  /// external agent's, or Marshal's own session options. The composer draws
  /// its chips from these and shows a refused change under the field.
  final AgentOptionsModel? agentOptions;

  /// The external agent's title, as its tooltips name it. Null on Marshal's
  /// own agent, whose tooltips say this conversation's.
  final String? agentTitle;

  /// The reference slot above the field: removable chips and the exact block
  /// a send carries (supervisor design D3). Null leaves the composer as it
  /// was before references existed.
  final Widget? referenceSlot;

  /// The bounded plain-text reference block the next send carries, or null
  /// when this composer carries none.
  final String Function()? referenceBlock;

  /// Called once a send carrying the reference block was acknowledged, so
  /// the chips are cleared only then and never on a failure.
  final VoidCallback? onReferenceSent;

  /// What the empty field says, for a conversation that asks for something else
  /// than a reply. Null keeps a thread's own words.
  final String? hint;

  /// Offered what is about to be sent, when it is the text alone. True says it
  /// was acted on here, so the field is cleared and nothing is sent.
  final bool Function(String text)? consume;

  /// Who the next turn is addressed to, named above the field. Null draws no
  /// name, which is what a host that does not know the recipient leaves.
  final String? recipient;

  /// Opens the permission-mode menu. The kit's composer posts the chosen mode
  /// through [ComposerModel.selectMode].
  final VoidCallback? onMode;

  /// Opens the model menu.
  final VoidCallback? onModel;

  /// Opens the host a receipt names — its daemon update in Settings — so the
  /// words "Queued on …" are a way there rather than a dead end. Null draws
  /// the receipt as a fact, because a build with no way to leave its place has
  /// nowhere to send the link.
  final void Function(Place place)? onOpenHost;

  @override
  State<ThreadComposer> createState() => _ThreadComposerState();
}

class _ThreadComposerState extends State<ThreadComposer> {
  late final TextEditingController _text = TextEditingController(
    text: widget.view.fieldText,
  );
  final _focus = FocusNode(debugLabel: 'composer');

  @override
  void initState() {
    super.initState();
    _hasWords = _text.text.trim().isNotEmpty;
    widget.view.addListener(_syncFromThread);
    widget.focusRequests?.addListener(_takeFocus);
    _text.addListener(_syncToThread);
    _focus.addListener(_onFocus);
    // Back restores focus to the field the person was typing in (D3): the
    // thread's screen leaves the field this to take, so the two orders do
    // not fight over the keyboard.
    if (widget.view.focusTarget == ThreadFocus.composer) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        _focus.requestFocus();
      });
    }
  }

  @override
  void didUpdateWidget(ThreadComposer old) {
    super.didUpdateWidget(old);
    if (old.focusRequests != widget.focusRequests) {
      old.focusRequests?.removeListener(_takeFocus);
      widget.focusRequests?.addListener(_takeFocus);
    }
    if (old.view != widget.view) {
      old.view.removeListener(_syncFromThread);
      widget.view.addListener(_syncFromThread);
      _syncFromThread();
    }
  }

  @override
  void dispose() {
    widget.focusRequests?.removeListener(_takeFocus);
    widget.view.removeListener(_syncFromThread);
    _focus.removeListener(_onFocus);
    _focus.dispose();
    _text
      ..removeListener(_syncToThread)
      ..dispose();
    super.dispose();
  }

  void _takeFocus() => _focus.requestFocus();

  /// Remembers where focus was when the person leaves this thread, so a
  /// return by Back puts the keyboard back in the draft they were writing.
  void _onFocus() {
    if (_focus.hasFocus) widget.view.rememberFocus(ThreadFocus.composer);
  }

  /// The composer's text follows the thread's draft (a clear after a send, a
  /// draft restored by another screen, the text Ask Marshal opens with).
  ///
  /// The caret goes after the text: a prefill is a question waiting for its
  /// rest, so the person types on from the end. A sync that would not change
  /// the text does nothing, so a caret moved while typing stays put.
  void _syncFromThread() {
    if (_text.text == widget.view.fieldText) return;
    _text
      ..text = widget.view.fieldText
      ..selection = TextSelection.collapsed(offset: _text.text.length);
  }

  void _syncToThread() {
    // The model derives the suggestion menu from the text, so it hears every
    // change: a "/" at the start opens the command menu, and typing after it
    // filters what that menu lists.
    widget.model.draftChanged(_text.text);
    // Whether Send is offered follows the words in the field, so the first
    // letter turns it on and emptying the field turns it off. Nothing else
    // about the box changes on a keystroke, so a rebuild is owed only when
    // that turns.
    final hasWords = _text.text.trim().isNotEmpty;
    if (hasWords != _hasWords) {
      _hasWords = hasWords;
      if (mounted) setState(() {});
    }
    if (widget.view.fieldText == _text.text) return;
    widget.view.draft = _text.text;
  }

  /// Whether the field has no visible words; whether Send is offered also
  /// depends on the chips and the quotes, which arrive with a rebuild.
  bool _hasWords = false;

  /// The block the reference chips would carry, trimmed.
  String get _reference => widget.referenceBlock?.call().trim() ?? '';

  /// The quote comments a send would carry; a command line sends none.
  String get _quoteComments => _text.text.trimLeft().startsWith('/')
      ? ''
      : (widget.quoted?.call().text ?? '').trim();

  /// Whether the mention and attachment chips ride this send. A steer carries
  /// text alone and leaves its chips for the next prompt, so a steer with no
  /// words has nothing to send.
  bool get _chipsTravel =>
      !widget.model.running &&
      (widget.model.mentions.isNotEmpty || widget.model.attachments.isNotEmpty);

  /// Whether pressing Send would send nothing: no words, no reference block,
  /// no quote comments and no chips this send carries. It is the same test
  /// [_send] makes, so the button is offered exactly when it does something.
  bool get _nothingToSend =>
      _text.text.trim().isEmpty &&
      _reference.isEmpty &&
      _quoteComments.isEmpty &&
      !_chipsTravel;

  /// Whether a send is already in flight: a second Send or Enter while the
  /// first is unacknowledged is a duplicate, not a send, so it must not clear
  /// the chips the first send still carries.
  bool _sending = false;

  /// Sends the draft through the existing message path with the reference
  /// block appended once, and clears the field and the reference chips only
  /// after the bridge acknowledged the send.
  ///
  /// A failed send keeps both the text and the chips, and the retry carries
  /// the identical block, because the block is built from the chips still
  /// attached and nothing else. A second send while one is in flight returns
  /// without sending or clearing anything.
  Future<void> _send() async {
    if (widget.connection?.connecting ?? false) return;
    final model = widget.model;
    if (model.readOnly || _sending) return;
    final text = _text.text;
    if (model.sending) return;
    final block = widget.referenceBlock?.call().trim() ?? '';
    // A command is a command only at the start of its line: the comments wait.
    final quoted = text.trimLeft().startsWith('/')
        ? null
        : widget.quoted?.call();
    final comments = quoted?.text ?? '';
    if (block.isEmpty &&
        comments.isEmpty &&
        model.mentions.isEmpty &&
        model.attachments.isEmpty &&
        (widget.consume?.call(text) ?? false)) {
      widget.view.draft = '';
      return;
    }
    final typed = comments.isEmpty
        ? text
        : [comments, text.trim()].where((part) => part.isNotEmpty).join('\n\n');
    final message = block.isEmpty
        ? typed
        : withMarshalReferenceBlock(typed, block);
    // A send with only an attachment or a mentioned file still carries them;
    // the same test the Send button makes.
    if (message.trim().isEmpty && !_chipsTravel) return;
    widget.onSend?.call();
    _sending = true;
    try {
      await model.send(message);
      if (model.failure != null) return;
      quoted?.sent();
      if (block.isEmpty && comments.isEmpty) return;
      // The composer did not clear the field, because the acknowledged message
      // carried more than it: the field still shows what the person typed.
      if (widget.view.draft.trim() == text.trim()) widget.view.draft = '';
      if (block.isNotEmpty) widget.onReferenceSent?.call();
    } finally {
      _sending = false;
    }
  }

  @override
  Widget build(BuildContext context) {
    // An on-screen keyboard takes the bottom of the window, so the composer
    // pads itself by that inset: the field and Send stay visible above it on a
    // phone-sized viewport.
    return Padding(
      padding: EdgeInsets.only(bottom: MediaQuery.viewInsetsOf(context).bottom),
      child: AnimatedBuilder(
        animation: Listenable.merge([
          widget.model,
          widget.view,
          if (widget.agentOptions != null) widget.agentOptions!,
          if (widget.connection != null) widget.connection!,
        ]),
        builder: (context, _) {
          final e = Ember.of(context);
          final model = widget.model;
          // Said once: under its message where a transcript draws it.
          final failure = model.failureOnMessage ? null : model.failure;
          final options = widget.agentOptions;
          final agentTitle = widget.agentTitle;
          final external = agentTitle != null;
          final hasOptions = options?.options.isNotEmpty ?? false;
          final modelOption = options?.options
              .where((option) => option.isModel)
              .firstOrNull;
          final effortOption = options?.options
              .where((option) => !option.isModel)
              .firstOrNull;
          final optionsFailure = options?.failure;
          final recipient = widget.recipient;
          final pending = widget.view.pendingSend;
          final receipt = model.draftReceipt;
          final sharing = sharingWords(widget.view);
          final conflict = widget.view.sharing == DraftSharing.conflict
              ? widget.view.draftConflict
              : null;
          final connecting = widget.connection?.connecting ?? false;
          // Nothing to send: no words, no reference, no quote, no chip.
          final nothingToSend = _nothingToSend;
          if (model.limitedTo case final name? when !model.readOnly) {
            return _LimitedComposer(name: name, model: model);
          }
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // The recipient is named above the field, so a thread that can
              // address more than one agent — a project agent here, Marshal in
              // a coordinator thread — never leaves the next turn's reader
              // guessing who it is for.
              if (recipient != null)
                Padding(
                  padding: const EdgeInsets.only(bottom: Space.s4),
                  child: CutText(
                    recipient,
                    style: e.small.tint(e.muted),
                    maxLines: 1,
                  ),
                ),
              if (widget.referenceSlot != null)
                Padding(
                  padding: const EdgeInsets.only(bottom: Space.s8),
                  child: widget.referenceSlot!,
                ),
              Composer(
                controller: _text,
                focusNode: _focus,
                talk: widget.talk,
                picks: widget.picks,
                quotes: widget.quotes,
                attachChoices: widget.attachChoices,
                autofocus: widget.autofocus,
                hint:
                    widget.hint ??
                    (model.running
                        ? 'Steer the agent…'
                        : 'Reply to the agent…'),
                running: model.running,
                readOnly: model.readOnly,
                readOnlyReason: model.readOnlyReason,
                mode: model.permissionMode.isEmpty
                    ? null
                    : model.permissionMode,
                model: external
                    ? modelOption?.chipLabel
                    : (hasOptions
                          ? (modelOption?.chipLabel ?? model.model)
                          : model.model),
                modelTooltip: external
                    ? "$agentTitle's model"
                    : 'The model used here',
                modelChoices: _choicesFor(options, modelOption),
                effort: external
                    ? effortOption?.chipLabel
                    : (hasOptions ? effortOption?.chipLabel : null),
                effortTooltip: external
                    ? "$agentTitle's effort"
                    : 'The effort used here',
                effortChoices: _choicesFor(options, effortOption),
                menuFooter: model.running
                    ? 'Applies from your next message'
                    : null,
                onSend: model.readOnly || connecting || nothingToSend
                    ? null
                    : () => unawaited(_send()),
                onStop: model.running && !connecting ? model.stop : null,
                sendBlocked: connecting
                    ? 'Connecting to the agent…'
                    : nothingToSend
                    ? 'Type a message first'
                    : null,
                onMode: widget.onMode,
                onModel: widget.onModel,
                suggestions: _suggestions(model),
                onSuggestionMove: (step) {
                  final menu = model.suggestions;
                  if (menu == null) return;
                  model.moveSuggestion(menu.selected + step);
                },
                onSuggestionChoose: () {
                  final menu = model.suggestions;
                  if (menu == null || menu.items.isEmpty) {
                    // Nothing to choose — a list that failed, or one still
                    // being read. Enter is the person asking for the line they
                    // typed, so it runs it rather than being swallowed by a
                    // menu with no rows.
                    model.dismissSuggestions();
                    if (!model.readOnly) unawaited(_send());
                    return;
                  }
                  unawaited(model.chooseSuggestion(menu.selected));
                },
                onSuggestionDismiss: model.dismissSuggestions,
                onAttach: model.pickAndAttach,
                chips: [
                  for (final path in model.mentions)
                    ComposerChip(
                      label: path,
                      tooltip: 'Mentioned file',
                      onRemove: () => model.removeMention(path),
                    ),
                  for (final (index, file) in model.attachments.indexed)
                    ComposerChip(
                      label:
                          '${file.name} · '
                          '${ComposerModel.sizeWords(ComposerModel.attachmentBytes(file))}',
                      tooltip: 'Attached text file',
                      onRemove: () => model.removeAttachment(index),
                    ),
                ],
              ),
              if (widget.note case final note? when note.isNotEmpty)
                Padding(
                  padding: const EdgeInsets.only(top: Space.s4),
                  child: Text(note, style: e.small.tint(e.muted)),
                ),
              // What a command answered: its text, or its panel of rows, drawn
              // read-only (composer decision 2). It sits under the field it was
              // run from, so the words it answers are beside the words that
              // asked.
              if (model.lastResult != null && model.lastResultCommand != null)
                Padding(
                  padding: const EdgeInsets.only(top: Space.s8),
                  child: CommandResultView(
                    name: model.lastResultCommand!,
                    result: model.lastResult!,
                    onDismiss: model.dismissResult,
                  ),
                ),
              // What became of the last send, in the bridge's own terms. The
              // three an operator must never confuse read differently and are
              // toned differently: admitted is quiet, a replay says nothing was
              // sent twice, and an outcome nobody can prove is a warning — not
              // a delivered message (remote Studio F12).
              if (pending != null)
                Padding(
                  padding: const EdgeInsets.only(top: Space.s4),
                  child: Text(
                    sendStandingWords(pending, delivered: model.sendDelivered),
                    style: e.small.tint(_standingTone(e, pending.standing)),
                  ),
                ),
              // A draft a daemon that is updating could not start now (durable
              // restart, plan 6 task 3). Only a send the daemon durably recorded
              // reads as queued; one it refused before its first side effect is
              // still this device's, and says so. Both name their host, and the
              // queued one opens its update, so "Queued on Strix" is a way there
              // rather than a dead end.
              if (receipt != null) _receiptLine(e, receipt),
              // A stop is a request: the session has not said the turn ended
              // yet, so the composer says what it is waiting for rather than
              // claiming the turn stopped.
              if (model.cancellationRequested && model.running)
                Padding(
                  padding: const EdgeInsets.only(top: Space.s4),
                  child: Text(
                    'Cancellation requested; waiting for it to stop.',
                    style: e.small.tint(e.muted),
                  ),
                ),
              // Where this draft is besides this device (remote Studio plan 3
              // task 2). Quiet when the daemon holds it, so a shared draft is
              // not an announcement; loud only when it is *not* shared, because
              // that is the case a person would otherwise be surprised by.
              if (sharing != null)
                Padding(
                  padding: const EdgeInsets.only(top: Space.s4),
                  child: Text(sharing, style: e.small.tint(e.muted)),
                ),
              // Two devices edited the same reply. Both texts are shown and the
              // person chooses; nothing is written over either until they do,
              // which is the only arrangement where a conflict cannot silently
              // lose someone's words.
              if (conflict != null)
                Padding(
                  padding: const EdgeInsets.only(top: Space.s4),
                  child: Box(
                    tone: BoxTone.attention,
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        Text(
                          'This reply was edited on another device',
                          style: e.small.tint(e.fg),
                        ),
                        const SizedBox(height: Space.s6),
                        Text(
                          'Elsewhere: ${conflict.text}',
                          style: e.small.tint(e.muted),
                        ),
                        const SizedBox(height: Space.s8),
                        Row(
                          children: [
                            Btn.primary(
                              'Keep this text',
                              onTap: () => widget.view.keepLocalDraft(),
                            ),
                            const SizedBox(width: Space.s8),
                            Btn(
                              'Use the other text',
                              onTap: () => widget.view.useSharedDraft(),
                            ),
                          ],
                        ),
                      ],
                    ),
                  ),
                ),
              if (failure != null)
                Padding(
                  padding: const EdgeInsets.only(top: Space.s4),
                  child: Text(failure, style: e.small.tint(e.err)),
                ),
              if (optionsFailure != null)
                Padding(
                  padding: const EdgeInsets.only(top: Space.s4),
                  child: Text(optionsFailure, style: e.small.tint(e.err)),
                ),
            ],
          );
        },
      ),
    );
  }

  /// The one line that says what became of a draft a daemon that is updating
  /// deferred (durable restart, plan 6 task 3).
  ///
  /// A send the daemon durably recorded reads as queued on its host, and names
  /// that host's update as a way there. One it refused before any side effect
  /// is still this device's, and says so — never as queued, because nothing was
  /// recorded and nothing will start when the update finishes.
  Widget _receiptLine(Ember e, DraftReceipt receipt) {
    final place = receipt.place;
    final open = widget.onOpenHost;
    final link = place != null && open != null;
    return Padding(
      padding: const EdgeInsets.only(top: Space.s4),
      child: Row(
        children: [
          Flexible(
            child: Text(
              receipt.words,
              style: e.small.tint(receipt.queued ? e.muted : e.warn),
            ),
          ),
          if (link) ...[
            const SizedBox(width: Space.s8),
            Btn('Open ${receipt.host}', onTap: () => open(place)),
          ],
        ],
      ),
    );
  }

  /// The choices an option's menu offers, in the agent's order, with the value
  /// in use marked. Null when there is no option to choose from.
  List<MenuChoice>? _choicesFor(
    AgentOptionsModel? options,
    AgentOptionView? option,
  ) {
    if (options == null || option == null) return null;
    return [
      for (final value in option.values)
        MenuChoice(
          value.name,
          value.description ?? '',
          selected: value.name == option.currentName,
          onSelect: () => unawaited(options.choose(option.id, value.value)),
        ),
    ];
  }

  /// The open suggestion menu, as the kit draws it, or null when none is open.
  ///
  /// A list that could not be read says so where its rows would be, because an
  /// empty menu and a failed one are different facts: one means nothing
  /// matched, the other means the session could not be asked.
  Widget? _suggestions(ComposerModel model) {
    final menu = model.suggestions;
    if (menu == null) return null;
    final error = menu.error;
    // The field keeps the keyboard and forwards the keys the menu listens for,
    // so the menu itself must not take focus here: a list that did would stop
    // the person typing the word it is completing.
    return Focus(
      canRequestFocus: false,
      descendantsAreFocusable: false,
      child: SuggestionMenu(
        items: [
          for (final item in menu.items)
            Suggestion(title: item.title, detail: item.detail),
        ],
        selected: menu.selected,
        loading: menu.loading,
        onChoose: (index) => unawaited(model.chooseSuggestion(index)),
        onMove: model.moveSuggestion,
        onCancel: model.dismissSuggestions,
        empty: error ?? 'No matches',
      ),
    );
  }

  /// How one send's standing is drawn.
  ///
  /// Three of them must never look alike: a send the bridge admitted is quiet,
  /// a replay says nothing was sent twice, and an outcome nobody can prove is a
  /// warning rather than a success (remote Studio F12).
  static Color _standingTone(Ember e, SendStanding standing) =>
      switch (standing) {
        SendStanding.accepted => e.muted,
        SendStanding.replayed => e.ok,
        SendStanding.unknown => e.warn,
        SendStanding.refused => e.err,
        SendStanding.conflict => e.err,
        SendStanding.sending => e.muted,
      };
}

/// A subagent's composer (agent control, decision 3): the kit's `Composer`
/// bound to the child's own steer route, under the words `Steer <label>`.
///
/// It sends one instruction, and stops being a field the moment the child
/// can no longer take one: a finished child's composer says why instead, with
/// the reason as its tooltip. Nothing here posts the parent's turn — steering
/// a child is its own call, and the parent's composer stays with the parent.
class ChildComposer extends StatefulWidget {
  const ChildComposer({super.key, required this.child, this.label});

  final ChildThreadModel child;

  /// What the field names as the child it steers, such as
  /// `#10 · Studio UI/UX` (D3): its ID and the assignment its starting
  /// row carried, so the target is explicit. Null names it by its label.
  final String? label;

  @override
  State<ChildComposer> createState() => _ChildComposerState();
}

class _ChildComposerState extends State<ChildComposer> {
  final _text = TextEditingController();

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  /// Why the child cannot take an instruction, in words.
  String get _whyNot => switch (widget.child.state) {
    ChildState.stopping => 'The subagent is stopping.',
    ChildState.finished => 'The subagent has finished.',
    ChildState.failed => 'The subagent has failed.',
    ChildState.running => 'The subagent cannot be steered.',
  };

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: widget.child,
      builder: (context, _) {
        final child = widget.child;
        final canSteer = child.canSteer;
        final composer = Composer(
          controller: _text,
          hint: 'Steer ${widget.label ?? child.label}…',
          readOnly: !canSteer,
          readOnlyReason: _whyNot,
          onSend: canSteer
              ? () {
                  final message = _text.text;
                  _text.clear();
                  unawaited(child.sendSteer(message));
                }
              : null,
        );
        // A field that cannot take an instruction is drawn as the reason, and
        // the tooltip says the same thing where a pointer is what is asking.
        // A draft typed before the child finished is kept readable beneath
        // it: the child can take no more instructions, and the person's words
        // were neither sent nor lost.
        if (!canSteer && _text.text.trim().isNotEmpty) {
          final e = Ember.of(context);
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Tip(message: _whyNot, child: composer),
              const SizedBox(height: Space.s8),
              Text(_text.text, style: e.body),
            ],
          );
        }
        return canSteer ? composer : Tip(message: _whyNot, child: composer);
      },
    );
  }
}

/// What stands where the field would be on an account only its owner sends on
/// (docs/team-accounts, T8): who that is, what the person can still do, and
/// Stop. The draft stays with the thread.
class _LimitedComposer extends StatelessWidget {
  const _LimitedComposer({required this.name, required this.model});

  final String name;
  final ComposerModel model;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Surface(
          level: SurfaceLevel.card,
          padding: const EdgeInsets.symmetric(
            horizontal: Space.s16,
            vertical: Space.s12,
          ),
          child: Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text('Only $name sends messages here', style: e.bodyStrong),
                    const SizedBox(height: Space.s2),
                    Text(
                      'You can read, stop it and answer its questions.',
                      style: e.small.tint(e.muted),
                    ),
                  ],
                ),
              ),
              if (model.running) ...[
                const SizedBox(width: Space.s12),
                Btn('Stop', onTap: () => unawaited(model.stop())),
              ],
            ],
          ),
        ),
        if (model.cancellationRequested && model.running)
          Padding(
            padding: const EdgeInsets.only(top: Space.s4),
            child: Text(
              'Cancellation requested; waiting for it to stop.',
              style: e.small.tint(e.muted),
            ),
          ),
        if (model.failure case final failure?)
          Padding(
            padding: const EdgeInsets.only(top: Space.s4),
            child: Text(failure, style: e.small.tint(e.err)),
          ),
      ],
    );
  }
}

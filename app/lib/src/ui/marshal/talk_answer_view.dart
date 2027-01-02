import 'dart:async';

import '../../model/inbox_model.dart' as inbox;
import '../../model/talk_answer.dart';
import '../../model/threads_model.dart'
    show TalkRefusal, ThreadUnsent, talkFailureWords;
import '../inbox/answerable_ask.dart' show AnswerAsk;
import '../kit/kit.dart';

/// What an open row shows under its line (marshal-page P11): a question's
/// choices and own-answer field, a failed message and *Send again*, the way to
/// the plans, or the one way into the thread.
class TalkAnswerView extends StatefulWidget {
  const TalkAnswerView({
    super.key,
    required this.answer,
    this.onAnswer,
    this.onResend,
    this.onOpen,
    this.controller,
  });

  final TalkAnswer answer;

  /// Posts an answer to a question; null draws it unanswerable.
  final AnswerAsk? onAnswer;

  /// Sends a failed message again; null draws no Send again.
  final Future<void> Function()? onResend;

  /// Opens the thread the row stands for; null draws it unopenable.
  final VoidCallback? onOpen;

  /// Where the person's own answer is kept while the list lives.
  final TextEditingController? controller;

  @override
  State<TalkAnswerView> createState() => _TalkAnswerViewState();
}

class _TalkAnswerViewState extends State<TalkAnswerView> {
  TextEditingController? _own;

  /// The choice pressed while its answer is on its way.
  int? _chosen;
  bool _resending = false;
  String? _refusal;

  TextEditingController get _answerText =>
      widget.controller ?? (_own ??= TextEditingController());

  @override
  void didUpdateWidget(TalkAnswerView old) {
    super.didUpdateWidget(old);
    if (_identity(old.answer) != _identity(widget.answer)) {
      _chosen = null;
      _resending = false;
      _refusal = null;
    }
  }

  /// What tells one answer from another across rebuilds: the state its
  /// controls hold belongs to one answer, and a different one starts fresh.
  static String _identity(TalkAnswer answer) => switch (answer) {
    TalkQuestion(:final ask) => 'question:${ask.key}',
    TalkFailed(:final unsent) =>
      'failed:${unsent.attachments ?? 0}:${unsent.text}',
    TalkPlansWait() => 'plans',
    TalkOpenOnly() => 'open',
  };

  @override
  void dispose() {
    _own?.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => switch (widget.answer) {
    TalkQuestion(:final ask) => _question(ask),
    TalkFailed(:final unsent) => _failed(unsent),
    TalkPlansWait() => _left('Read the plans'),
    TalkOpenOnly() => _left('Open the thread'),
  };

  /// A lone button on the left, for an open part that only leaves for the
  /// thread.
  Widget _left(String label) => Align(
    alignment: Alignment.centerLeft,
    child: Btn(
      label,
      onTap: widget.onOpen,
      reason: widget.onOpen == null
          ? 'This thread cannot be opened here'
          : null,
    ),
  );

  Widget _question(inbox.Ask ask) {
    final e = Ember.of(context);
    final question = ask.questions.first;
    final sending = ask.state == inbox.AskState.sending;
    final disabled = sending || widget.onAnswer == null;
    final reason = widget.onAnswer == null
        ? 'This ask cannot be answered here'
        : sending
        ? 'The answer is being sent'
        : null;
    final sendReason =
        reason ??
        (_answerText.text.trim().isEmpty ? 'Write an answer first' : null);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        for (final (i, option) in question.options.indexed) ...[
          if (i > 0) const SizedBox(height: Space.s8),
          Btn(
            sending && _chosen == i ? 'Sending…' : option.label,
            expand: true,
            onTap: disabled ? null : () => _choose(ask, i, option),
            reason: reason,
          ),
        ],
        if (question.options.isNotEmpty) const SizedBox(height: Space.s8),
        Row(
          children: [
            Expanded(
              child: Field(
                label: null,
                hint: 'Your own answer',
                controller: _answerText,
                enabled: !disabled,
                onChanged: (_) => setState(() {}),
                onSubmitted: (_) => _sendOwn(ask),
              ),
            ),
            const SizedBox(width: Space.s8),
            Btn(
              'Send',
              onTap: disabled || _answerText.text.trim().isEmpty
                  ? null
                  : () => _sendOwn(ask),
              reason: sendReason,
            ),
          ],
        ),
        if (ask.state == inbox.AskState.failed) ...[
          const SizedBox(height: Space.s8),
          Text(
            ask.error ?? 'The answer did not go through.',
            style: e.small.tint(e.err),
          ),
        ],
      ],
    );
  }

  inbox.AskAction? _optionAction(inbox.Ask ask, inbox.AskOption option) {
    for (final action in ask.actions) {
      if (action.kind == inbox.AskActionKind.option &&
          action.label == option.label) {
        return action;
      }
    }
    return null;
  }

  inbox.AskAction? _replyAction(inbox.Ask ask) {
    for (final action in ask.actions) {
      if (action.kind == inbox.AskActionKind.reply) return action;
    }
    return null;
  }

  void _choose(inbox.Ask ask, int index, inbox.AskOption option) {
    if (widget.onAnswer == null || ask.state == inbox.AskState.sending) {
      return;
    }
    final action = _optionAction(ask, option);
    if (action == null) return;
    setState(() => _chosen = index);
    widget.onAnswer!(ask, action);
  }

  void _sendOwn(inbox.Ask ask) {
    if (widget.onAnswer == null || ask.state == inbox.AskState.sending) {
      return;
    }
    final text = _answerText.text.trim();
    if (text.isEmpty) return;
    final action = _replyAction(ask);
    if (action == null) return;
    widget.onAnswer!(ask, action, reply: text);
  }

  Widget _failed(ThreadUnsent unsent) {
    final e = Ember.of(context);
    final attachments = unsent.attachments ?? 0;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        CutText('“${unsent.text}”', maxLines: 2, style: e.body.tint(e.muted)),
        if (attachments > 0) ...[
          const SizedBox(height: Space.s4),
          Text(
            attachments == 1 ? '1 attachment' : '$attachments attachments',
            style: e.small.tint(e.muted),
          ),
        ],
        const SizedBox(height: Space.s8),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              _resending ? 'Sending…' : 'Send again',
              onTap: _resending || widget.onResend == null
                  ? null
                  : () => unawaited(_resend()),
              reason: _resending
                  ? 'The message is being sent'
                  : widget.onResend == null
                  ? 'This message cannot be sent again here'
                  : null,
            ),
            Btn(
              'Open the thread',
              onTap: widget.onOpen,
              reason: widget.onOpen == null
                  ? 'This thread cannot be opened here'
                  : null,
            ),
          ],
        ),
        if (_refusal != null) ...[
          const SizedBox(height: Space.s8),
          Text(_refusal!, style: e.small.tint(e.err)),
        ],
      ],
    );
  }

  Future<void> _resend() async {
    final send = widget.onResend;
    if (_resending || send == null) return;
    setState(() {
      _resending = true;
      _refusal = null;
    });
    try {
      await send();
    } on TalkRefusal catch (refusal) {
      if (mounted) setState(() => _refusal = refusal.words);
    } catch (error) {
      if (mounted) setState(() => _refusal = talkFailureWords(error));
    } finally {
      if (mounted) setState(() => _resending = false);
    }
  }
}

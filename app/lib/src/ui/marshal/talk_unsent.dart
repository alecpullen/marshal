import 'dart:async';

import '../../model/threads_model.dart'
    show TalkRefusal, ThreadUnsent, talkFailureWords;
import '../kit/kit.dart';

/// A thread's failed message: the reason, the message and Send again (P4).
class TalkUnsent extends StatefulWidget {
  const TalkUnsent({
    super.key,
    required this.reason,
    required this.unsent,
    required this.onResend,
  });

  final String reason;
  final ThreadUnsent unsent;
  final Future<void> Function() onResend;

  @override
  State<TalkUnsent> createState() => _TalkUnsentState();
}

class _TalkUnsentState extends State<TalkUnsent> {
  bool _sending = false;
  String? _failure;

  @override
  void didUpdateWidget(covariant TalkUnsent oldWidget) {
    super.didUpdateWidget(oldWidget);
    // A new failed message or reason replaces the one the old error line was about.
    if (oldWidget.reason != widget.reason ||
        oldWidget.unsent.text != widget.unsent.text ||
        oldWidget.unsent.attachments != widget.unsent.attachments) {
      _failure = null;
    }
  }

  Future<void> _resend() async {
    if (_sending) return;
    setState(() {
      _sending = true;
      _failure = null;
    });
    try {
      await widget.onResend();
    } on TalkRefusal catch (refusal) {
      if (mounted) setState(() => _failure = refusal.words);
    } catch (error) {
      if (mounted) setState(() => _failure = talkFailureWords(error));
    } finally {
      if (mounted) setState(() => _sending = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final unsent = widget.unsent;
    final attachments = unsent.attachments ?? 0;
    return PendingMessage(
      message: TurnPrompt(text: unsent.text, maxLines: 2),
      failed: true,
      status: widget.reason,
      details: [
        if (attachments > 0)
          attachments == 1 ? '1 attachment' : '$attachments attachments',
        ?_failure,
      ],
      actions: [
        Btn(
          _sending ? 'Sending' : 'Send again',
          onTap: _sending ? null : () => unawaited(_resend()),
        ),
      ],
    );
  }
}

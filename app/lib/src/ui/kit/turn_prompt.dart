import 'dart:async';

import 'package:flutter/widgets.dart';

import '../tokens.dart';

import 'cut_text.dart';
import 'hairline.dart';

/// Marks words a transcript row draws that are not part of what it copies, so a
/// selection neither starts in them nor highlights them.
class NotCopied {
  const NotCopied();
}

/// The author of a Flat transcript message and its recorded local time.
class TranscriptSpeaker extends StatelessWidget {
  const TranscriptSpeaker(this.name, {super.key, this.at});

  final String name;
  final DateTime? at;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final time = at?.toLocal();
    String twoDigits(int value) => value.toString().padLeft(2, '0');
    return MetaData(
      metaData: const NotCopied(),
      child: Padding(
        padding: const EdgeInsets.only(bottom: Space.s4),
        child: Wrap(
          spacing: Space.s8,
          children: [
            Text(name, style: e.bodyStrong),
            if (time != null)
              Text(
                '${twoDigits(time.hour)}:${twoDigits(time.minute)}',
                style: e.small.tint(e.muted),
              ),
          ],
        ),
      ),
    );
  }
}

/// What a person typed: in a chat their bubble on the right, or — given a
/// [speaker] — a named full-width row of a log.
class TurnPrompt extends StatelessWidget {
  const TurnPrompt({
    super.key,
    required this.text,
    this.speaker,
    this.at,
    this.note,
    this.maxLines,
  });

  final String text;

  /// The most lines of [text] shown, where the words are only a reminder of
  /// what was sent.
  final int? maxLines;

  final String? speaker;
  final DateTime? at;

  /// Words over a bubble that say what kind of message it is, such as
  /// "You steered". A row with a [speaker] says it there instead.
  final String? note;

  Widget _words(Ember e) => maxLines == null
      ? Text(text, style: e.reading)
      : CutText(text, style: e.reading, maxLines: maxLines!);

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final speaker = this.speaker;
    // Words drawn under a pending message are its own.
    final followed =
        context.dependOnInheritedWidgetOfExactType<_Followed>()?.words ?? false;
    if (speaker != null) {
      return Padding(
        padding: EdgeInsets.only(bottom: followed ? 0 : Space.s12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const Hairline(),
            const SizedBox(height: Space.s12),
            TranscriptSpeaker(speaker, at: at),
            _words(e),
          ],
        ),
      );
    }
    final note = this.note;
    return Align(
      alignment: Alignment.centerRight,
      child: Padding(
        padding: EdgeInsets.only(
          left: Space.s32,
          // A note opens a message of another kind, apart from what is above.
          top: note == null ? 0 : Space.s8,
          bottom: followed ? 0 : Space.s16,
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.end,
          children: [
            if (note != null)
              MetaData(
                metaData: const NotCopied(),
                child: Padding(
                  padding: const EdgeInsets.only(bottom: Space.s2),
                  child: Text(note, style: e.small.tint(e.muted)),
                ),
              ),
            ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: Layout.bubble),
              child: DecoratedBox(
                decoration: BoxDecoration(
                  color: e.selected,
                  borderRadius: const BorderRadius.only(
                    topLeft: Radius.circular(Radii.sheet),
                    topRight: Radius.circular(Radii.sheet),
                    bottomLeft: Radius.circular(Radii.sheet),
                    bottomRight: Radius.circular(Radii.bar),
                  ),
                ),
                child: Padding(
                  padding: const EdgeInsets.symmetric(
                    horizontal: Space.s16,
                    vertical: Space.s8,
                  ),
                  child: _words(e),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Tells a [TurnPrompt] that words about it are drawn under it.
class _Followed extends InheritedWidget {
  const _Followed({required this.words, required super.child});

  final bool words;

  @override
  bool updateShouldNotify(_Followed old) => old.words != words;
}

/// What the agent said, in a chat: its bubble on the left, outlined on `card`
/// so it is never taken for the person's own.
///
/// The bubble pads its top and sides only: what it holds (`Narration`, a
/// `StepHeader`) ends with its own space.
class AgentBubble extends StatelessWidget {
  const AgentBubble({super.key, required this.child});

  final Widget child;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Align(
      alignment: Alignment.centerLeft,
      child: Padding(
        padding: const EdgeInsets.only(right: Space.s24, bottom: Space.s8),
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: Layout.bubble),
          child: DecoratedBox(
            decoration: BoxDecoration(
              color: e.card,
              border: Border.all(color: e.border, width: Sizes.border),
              borderRadius: const BorderRadius.only(
                topLeft: Radius.circular(Radii.sheet),
                topRight: Radius.circular(Radii.sheet),
                bottomRight: Radius.circular(Radii.sheet),
                bottomLeft: Radius.circular(Radii.bar),
              ),
            ),
            child: Padding(
              padding: const EdgeInsets.fromLTRB(
                Space.s16,
                Space.s12,
                Space.s16,
                0,
              ),
              child: child,
            ),
          ),
        ),
      ),
    );
  }
}

/// A message sent from here that the transcript does not hold yet: the
/// [message] as it will be drawn, what is happening to it under it, and, when
/// it [failed], a way to put it away. The one look for a message not yet
/// sent or not sent, wherever it is shown (design-system.md §5).
class PendingMessage extends StatefulWidget {
  const PendingMessage({
    super.key,
    required this.message,
    this.bubble = true,
    this.status,
    this.slow,
    this.failed = false,
    this.details = const [],
    this.actions = const [],
  });

  final Widget message;

  /// Whether [message] is a bubble, so the words under it sit on its side.
  final bool bubble;

  /// What is happening, said at once.
  final String? status;

  /// What is said only once it has taken more than a second.
  final String? slow;

  final bool failed;

  /// Quieter lines under the status: what goes with the message, or why
  /// trying again did not work.
  final List<String> details;

  /// What can be done about it, under the words.
  final List<Widget> actions;

  @override
  State<PendingMessage> createState() => _PendingMessageState();
}

class _PendingMessageState extends State<PendingMessage> {
  Timer? _timer;
  bool _late = false;

  @override
  void initState() {
    super.initState();
    if (widget.slow == null) return;
    _timer = Timer(const Duration(seconds: 1), () {
      if (mounted) setState(() => _late = true);
    });
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final status = widget.status ?? (_late ? widget.slow : null);
    final side = widget.bubble
        ? CrossAxisAlignment.end
        : CrossAxisAlignment.start;
    final words =
        status != null ||
        widget.details.isNotEmpty ||
        widget.actions.isNotEmpty;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.only(bottom: Space.s4),
          child: _Followed(words: words, child: widget.message),
        ),
        if (words)
          MetaData(
            metaData: const NotCopied(),
            child: Padding(
              padding: const EdgeInsets.only(bottom: Space.s12),
              child: Column(
                crossAxisAlignment: side,
                children: [
                  // The words and what can be done share a line where there
                  // is room, so a failed message takes little of a phone.
                  Wrap(
                    alignment: widget.bubble
                        ? WrapAlignment.end
                        : WrapAlignment.start,
                    crossAxisAlignment: WrapCrossAlignment.center,
                    spacing: Space.s8,
                    runSpacing: Space.s4,
                    children: [
                      if (status != null)
                        Text(
                          status,
                          style: e.small.tint(widget.failed ? e.err : e.muted),
                        ),
                      ...widget.actions,
                    ],
                  ),
                  for (final line in widget.details)
                    Text(line, style: e.small.tint(e.muted)),
                ],
              ),
            ),
          ),
      ],
    );
  }
}

import 'package:flutter/widgets.dart';

import '../tokens.dart';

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
  });

  final String text;
  final String? speaker;
  final DateTime? at;

  /// Words over a bubble that say what kind of message it is, such as
  /// "You steered". A row with a [speaker] says it there instead.
  final String? note;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final speaker = this.speaker;
    if (speaker != null) {
      return Padding(
        padding: const EdgeInsets.only(bottom: Space.s12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const Hairline(),
            const SizedBox(height: Space.s12),
            TranscriptSpeaker(speaker, at: at),
            Text(text, style: e.reading),
          ],
        ),
      );
    }
    final note = this.note;
    return Align(
      alignment: Alignment.centerRight,
      child: Padding(
        padding: const EdgeInsets.only(left: Space.s32, bottom: Space.s16),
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
                  child: Text(text, style: e.reading),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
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

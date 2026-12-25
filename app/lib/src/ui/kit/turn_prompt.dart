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

/// The user's prompt, with the same reading role in either transcript layout.
class TurnPrompt extends StatelessWidget {
  const TurnPrompt({
    super.key,
    required this.text,
    this.bubble = false,
    this.speaker,
    this.at,
  });

  final String text;
  final bool bubble;
  final String? speaker;
  final DateTime? at;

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
    return Align(
      alignment: Alignment.centerRight,
      child: Padding(
        padding: const EdgeInsets.only(left: Space.s32, bottom: Space.s16),
        child: DecoratedBox(
          decoration: BoxDecoration(
            color: bubble ? e.card : null,
            border: bubble
                ? null
                : Border.all(color: e.border, width: Sizes.border),
            borderRadius: BorderRadius.circular(
              bubble ? Radii.sheet : Radii.control,
            ),
          ),
          child: Padding(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.s12,
              vertical: Space.s8,
            ),
            child: Text(text, style: e.reading),
          ),
        ),
      ),
    );
  }
}

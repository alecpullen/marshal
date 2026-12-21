import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'ask_card.dart';
import 'btn.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// A stopped or failed item explaining itself (design-system.md §5, D12).
///
/// It is a `card`-filled block with a one-pixel border, `failing` for
/// [Status.failed], `attention` for [Status.needsYou] and `border` otherwise.
/// Its heading is `bodyStrong` in `err` or `warn`, and its sentence is
/// `reading`, with `**bold**` spans for emphasis.
class WhyBlock extends StatelessWidget {
  const WhyBlock({
    super.key,
    required this.status,
    required this.heading,
    required this.sentence,
    this.excerpt,
    this.actions = const [],
  });

  final Status status;

  /// "Why it stopped".
  final String heading;

  /// The bridge's sentence; `**bold**` marks emphasis.
  final String sentence;

  /// The evidence, in mono inside a `codeBg` block.
  final String? excerpt;

  final List<AskAction> actions;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final failed = status == Status.failed;
    final needsYou = status == Status.needsYou;
    final edge = failed
        ? e.failing
        : needsYou
        ? e.attention
        : e.border;
    final headingInk = failed
        ? e.err
        : needsYou
        ? e.warn
        : e.fg;
    final excerpt = this.excerpt;
    return DecoratedBox(
      decoration: BoxDecoration(
        color: e.card,
        border: Border.all(color: edge, width: Sizes.border),
        borderRadius: BorderRadius.circular(Radii.panel),
      ),
      child: Padding(
        padding: const EdgeInsets.all(Space.s20),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(heading, style: e.bodyStrong.tint(headingInk)),
            const SizedBox(height: Space.s8),
            Text.rich(TextSpan(children: emphasis(sentence, e.reading))),
            if (excerpt != null) ...[
              const SizedBox(height: Space.s12),
              Container(
                width: double.infinity,
                padding: const EdgeInsets.all(Space.s12),
                decoration: BoxDecoration(
                  color: e.codeBg,
                  borderRadius: BorderRadius.circular(Radii.control),
                ),
                child: Text(excerpt, style: e.mono),
              ),
            ],
            if (actions.isNotEmpty) ...[
              const SizedBox(height: Space.s16),
              Wrap(
                spacing: Space.s8,
                runSpacing: Space.s8,
                children: [for (final action in actions) _action(action)],
              ),
            ],
          ],
        ),
      ),
    );
  }

  Widget _action(AskAction action) {
    final button = action.primary
        ? Btn.primary(action.label, onTap: action.onTap)
        : Btn(action.label, onTap: action.onTap);
    final note = action.note;
    return note == null ? button : Tip(message: note, child: button);
  }
}

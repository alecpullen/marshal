import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'ask_card.dart';
import 'btn.dart';
import 'cut_text.dart';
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
    this.detail,
    this.waiting,
    this.footer,
    this.actions = const [],
  });

  final Status status;

  /// "Why it stopped".
  final String heading;

  /// The bridge's sentence; `**bold**` marks emphasis.
  final String sentence;

  /// The evidence, in mono inside a `codeBg` block.
  final String? excerpt;

  /// What the answer is read against, when the block is also the decision an
  /// item waits on: the findings, the merges that come first, the answer
  /// field, a form. It sits between the evidence and the actions.
  final Widget? detail;

  /// How long the item has waited on the person, short ("7m"), at the end of
  /// the heading line. Null draws nothing.
  final String? waiting;

  /// What follows the actions: a refusal, a confirmation, a pending note.
  final Widget? footer;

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
            Row(
              crossAxisAlignment: CrossAxisAlignment.baseline,
              textBaseline: TextBaseline.alphabetic,
              children: [
                Expanded(
                  child: Text(heading, style: e.bodyStrong.tint(headingInk)),
                ),
                if (waiting case final waiting?) ...[
                  const SizedBox(width: Space.s12),
                  Text('waiting $waiting', style: e.monoSmall.tint(e.muted)),
                ],
              ],
            ),
            const SizedBox(height: Space.s8),
            Text.rich(TextSpan(children: emphasis(sentence, e.reading))),
            if (excerpt != null) ...[
              const SizedBox(height: Space.s12),
              _Excerpt(excerpt),
            ],
            if (detail case final detail?) ...[
              const SizedBox(height: Space.s12),
              detail,
            ],
            if (actions.isNotEmpty) ...[
              const SizedBox(height: Space.s16),
              Wrap(
                spacing: Space.s8,
                runSpacing: Space.s8,
                children: [for (final action in actions) _action(action)],
              ),
            ],
            if (footer case final footer?) ...[
              const SizedBox(height: Space.s8),
              footer,
            ],
          ],
        ),
      ),
    );
  }

  Widget _action(AskAction action) {
    final reason = action.onTap == null ? action.note : null;
    final button = action.primary
        ? Btn.primary(action.label, onTap: action.onTap, reason: reason)
        : Btn(action.label, onTap: action.onTap, reason: reason);
    final note = action.onTap == null ? null : action.note;
    return note == null ? button : Tip(message: note, child: button);
  }
}

/// The evidence, in mono. A phone cuts it at six lines, with *Show all*.
class _Excerpt extends StatefulWidget {
  const _Excerpt(this.text);

  final String text;

  @override
  State<_Excerpt> createState() => _ExcerptState();
}

class _ExcerptState extends State<_Excerpt> {
  static const _lines = 6;
  bool _all = false;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(Space.s12),
      decoration: BoxDecoration(
        color: e.codeBg,
        borderRadius: BorderRadius.circular(Radii.control),
      ),
      child: LayoutBuilder(
        builder: (context, constraints) {
          if (!e.compact) return Text(widget.text, style: e.mono);
          final painter = TextPainter(
            text: TextSpan(text: widget.text, style: e.mono),
            textDirection: Directionality.of(context),
            textScaler: MediaQuery.textScalerOf(context),
            maxLines: _lines,
          )..layout(maxWidth: constraints.maxWidth);
          final cut = painter.didExceedMaxLines;
          painter.dispose();
          return Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              if (cut && !_all)
                // Show all sits directly under the excerpt (spec T3).
                CutText(
                  widget.text,
                  style: e.mono,
                  maxLines: _lines,
                  tip: false,
                )
              else
                Text(widget.text, style: e.mono),
              if (cut) ...[
                const SizedBox(height: Space.s8),
                Btn(
                  _all ? 'Show less' : 'Show all',
                  onTap: () => setState(() => _all = !_all),
                ),
              ],
            ],
          );
        },
      ),
    );
  }
}

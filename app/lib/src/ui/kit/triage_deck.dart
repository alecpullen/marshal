import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'ask_card.dart';
import 'btn.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// One ask in the triage deck (design-system.md §5, D20).
///
/// It is `card`-filled with a one-pixel `attention` border (or `failing` for
/// a failed item) and radius `Radii.sheet`, padded `Space.s20`. The eyebrow
/// is `caption` in its status colour with the age in `caption` mono `muted`
/// on one row; then the context in `small` `muted`, the title in `cardTitle`,
/// the body in `reading`, an optional `detail`, and the actions as `AskCard`'s
/// deck placement draws them.
class TriageCard extends StatelessWidget {
  const TriageCard({
    super.key,
    required this.eyebrow,
    required this.age,
    required this.context,
    required this.title,
    this.body,
    this.detail,
    required this.actions,
    required this.status,
  });

  /// "Question · implementer" or "Stopped".
  final String eyebrow;
  final String age;

  /// "Restack the capture branch · marshal".
  final String context;

  /// The question or the cause.
  final String title;

  final String? body;

  /// A WhyBlock excerpt or a command.
  final Widget? detail;

  /// Stacked, the primary first.
  final List<AskAction> actions;

  final Status status;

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
    final eyebrowInk = failed
        ? e.err
        : needsYou
        ? e.warn
        : e.muted;
    final body = this.body;
    final detail = this.detail;
    return DecoratedBox(
      decoration: BoxDecoration(
        color: e.card,
        border: Border.all(color: edge, width: Sizes.border),
        borderRadius: BorderRadius.circular(Radii.sheet),
      ),
      child: Padding(
        padding: const EdgeInsets.all(Space.s20),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Expanded(
                  child: Text(
                    eyebrow,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: e.caption.tint(eyebrowInk),
                  ),
                ),
                const SizedBox(width: Space.s8),
                Text(age, style: e.monoSmall.tint(e.muted)),
              ],
            ),
            const SizedBox(height: Space.s8),
            Text(this.context, style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s8),
            Text(title, style: e.cardTitle),
            if (body != null) ...[
              const SizedBox(height: Space.s12),
              Text(body, style: e.reading),
            ],
            if (detail != null) ...[const SizedBox(height: Space.s12), detail],
            if (actions.isNotEmpty) ...[
              const SizedBox(height: Space.s12),
              ..._deckActions(),
            ],
          ],
        ),
      ),
    );
  }

  /// The deck's actions: full width and stacked, the primary first and
  /// `Sizes.touch` tall; two secondaries may share a row.
  List<Widget> _deckActions() {
    final rows = <Widget>[];
    final rest = <AskAction>[];
    for (final action in actions) {
      if (action.primary) {
        rows.add(_deckAction(action, primary: true));
      } else {
        rest.add(action);
      }
    }
    for (var i = 0; i < rest.length; i += 2) {
      if (i + 1 < rest.length) {
        rows.add(
          Row(
            children: [
              Expanded(child: _deckAction(rest[i], primary: false)),
              const SizedBox(width: Space.s8),
              Expanded(child: _deckAction(rest[i + 1], primary: false)),
            ],
          ),
        );
      } else {
        rows.add(_deckAction(rest[i], primary: false));
      }
    }
    return [
      for (var i = 0; i < rows.length; i++) ...[
        if (i > 0) const SizedBox(height: Space.s8),
        rows[i],
      ],
    ];
  }

  Widget _deckAction(AskAction action, {required bool primary}) {
    final button = primary
        ? Btn.primary(action.label, expand: true, onTap: action.onTap)
        : Btn(action.label, expand: true, onTap: action.onTap);
    final note = action.note;
    return note == null ? button : Tip(message: note, child: button);
  }
}

/// The deck of everything that needs a person (design-system.md §5, D19,
/// D20): a header with the position and progress dots, one card, and the lip
/// of the next card peeking below it when there is one.
class TriageDeck extends StatelessWidget {
  const TriageDeck({
    super.key,
    required this.position,
    required this.total,
    required this.card,
    this.next,
  });

  /// 1-based.
  final int position;
  final int total;
  final TriageCard card;

  /// The lip of the next card; null at the last.
  final Widget? next;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final dots = total > 5 ? 5 : total;
    final current = (position - 1).clamp(0, dots - 1);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Expanded(
              child: Text(
                'Needs you · $position of $total',
                style: e.label.tint(e.warn),
              ),
            ),
            const SizedBox(width: Space.s8),
            Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                for (var i = 0; i < dots; i++) ...[
                  if (i > 0) const SizedBox(width: Space.s4),
                  Container(
                    width: i == current ? Space.s16 : Space.s4,
                    height: Space.s4,
                    decoration: BoxDecoration(
                      color: i == current ? e.warn : e.border,
                      borderRadius: BorderRadius.circular(
                        i == current ? Radii.bar : Radii.full,
                      ),
                    ),
                  ),
                ],
              ],
            ),
          ],
        ),
        const SizedBox(height: Space.s12),
        _DeckAdvance(card: card, next: next),
      ],
    );
  }
}

/// Animates a card advance with a slide and a fade at `Motion.emphasized`,
/// collapsed by `Motion.of`.
class _DeckAdvance extends StatefulWidget {
  const _DeckAdvance({required this.card, this.next});

  final TriageCard card;
  final Widget? next;

  @override
  State<_DeckAdvance> createState() => _DeckAdvanceState();
}

class _DeckAdvanceState extends State<_DeckAdvance>
    with SingleTickerProviderStateMixin {
  late final AnimationController _controller = AnimationController(
    vsync: this,
    duration: Motion.emphasized,
    value: 1,
  );
  late final Animation<double> _fade = CurvedAnimation(
    parent: _controller,
    curve: Motion.curve,
  );
  late final Animation<Offset> _slide = Tween(
    begin: const Offset(0, 0.08),
    end: Offset.zero,
  ).animate(CurvedAnimation(parent: _controller, curve: Motion.curve));

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _controller.duration = Motion.of(context, Motion.emphasized);
  }

  @override
  void didUpdateWidget(_DeckAdvance old) {
    super.didUpdateWidget(old);
    if (_sameCard(old.card, widget.card)) return;
    final duration = Motion.of(context, Motion.emphasized);
    _controller.duration = duration;
    if (duration == Duration.zero) {
      _controller.value = 1;
      return;
    }
    _controller
      ..value = 0
      ..forward();
  }

  bool _sameCard(TriageCard a, TriageCard b) =>
      a.eyebrow == b.eyebrow &&
      a.age == b.age &&
      a.context == b.context &&
      a.title == b.title &&
      a.body == b.body &&
      a.status == b.status;

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final next = widget.next;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        FadeTransition(
          opacity: _fade,
          child: SlideTransition(position: _slide, child: widget.card),
        ),
        if (next != null)
          SizedBox(
            height: Space.s12,
            child: ClipRect(
              child: OverflowBox(
                alignment: Alignment.topCenter,
                maxHeight: double.infinity,
                child: DecoratedBox(
                  decoration: BoxDecoration(
                    color: e.card,
                    border: Border.all(color: e.border, width: Sizes.border),
                    borderRadius: BorderRadius.circular(Radii.sheet),
                  ),
                  child: next,
                ),
              ),
            ),
          ),
      ],
    );
  }
}

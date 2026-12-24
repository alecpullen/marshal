import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'motion.dart';
import 'press.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// The mark of one thing a person chooses among several: a square, filled
/// with a check once chosen (design-system.md §10, `PickRow`). Its shape,
/// not its colour, says whether it is chosen.
class ChoiceMark extends StatelessWidget {
  const ChoiceMark({super.key, required this.chosen, this.enabled = true});

  final bool chosen;
  final bool enabled;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final edge = enabled || chosen ? e.muted : e.faint;
    return DecoratedBox(
      decoration: BoxDecoration(
        color: chosen ? e.muted : null,
        border: Border.all(color: edge, width: Sizes.border),
        borderRadius: BorderRadius.circular(Radii.bar),
      ),
      child: SizedBox.square(
        dimension: Sizes.iconRow,
        child: chosen
            ? Icon(Glyphs.checkmark, size: Sizes.iconInline, color: e.bg)
            : null,
      ),
    );
  }
}

/// A row that can be chosen and opens in place: a mark, a title, one line of
/// facts and, once open, its details (design-system.md §10).
///
/// The mark chooses and the rest of the row opens, so neither is done by
/// accident for the other.
class PickRow extends StatelessWidget {
  const PickRow({
    super.key,
    required this.title,
    required this.chosen,
    required this.onChoose,
    required this.expanded,
    required this.onExpand,
    this.meta = '',
    this.warn,
    this.refusal,
    this.details,
  });

  final String title;

  /// Where it is from, in words; empty draws no second line.
  final String meta;

  /// A word ahead of [meta] that asks for attention ("Should-fix").
  final String? warn;

  final bool chosen;

  /// Chooses or takes back. Null draws the mark disabled, and [refusal] says
  /// why.
  final VoidCallback? onChoose;
  final String? refusal;

  final bool expanded;
  final VoidCallback onExpand;

  /// What the open row shows under its facts.
  final Widget? details;

  /// How far the details are set in: the mark's target and the gap after it.
  static const double _indent = Sizes.touch;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final warn = this.warn;
    final tip = onChoose == null
        ? refusal ?? 'Cannot be chosen'
        : chosen
        ? 'Remove from the choice'
        : 'Choose';
    final mark = Tip(
      message: tip,
      child: Semantics(
        checked: chosen,
        child: Press(
          onTap: onChoose,
          semanticLabel: 'Choose $title',
          builder: (context, state) => ColoredBox(
            color: state.hovered ? e.hover : e.none,
            child: SizedBox.square(
              dimension: Sizes.touch,
              child: Center(
                child: ChoiceMark(chosen: chosen, enabled: onChoose != null),
              ),
            ),
          ),
        ),
      ),
    );
    final face = Press(
      onTap: onExpand,
      ringInside: true,
      builder: (context, state) => ColoredBox(
        color: state.hovered ? e.hover : e.none,
        child: Padding(
          padding: const EdgeInsets.symmetric(
            horizontal: Space.s4,
            vertical: Space.s12,
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(title, style: e.bodyStrong),
                    if (meta.isNotEmpty || warn != null) ...[
                      const SizedBox(height: Space.s4),
                      Text.rich(
                        TextSpan(
                          children: [
                            if (warn != null)
                              TextSpan(text: warn, style: e.small.tint(e.warn)),
                            if (warn != null && meta.isNotEmpty)
                              const TextSpan(text: ' · '),
                            TextSpan(text: meta),
                          ],
                        ),
                        style: e.small.tint(e.muted),
                      ),
                    ],
                  ],
                ),
              ),
              const SizedBox(width: Space.s8),
              Icon(
                expanded ? Glyphs.chevron_down : Glyphs.chevron_right,
                size: Sizes.iconRow,
                color: e.muted,
              ),
              const SizedBox(width: Space.s8),
            ],
          ),
        ),
      ),
    );
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            mark,
            Expanded(
              child: Semantics(expanded: expanded, child: face),
            ),
          ],
        ),
        Disclose(
          open: expanded && details != null,
          child: Padding(
            padding: const EdgeInsets.fromLTRB(
              _indent + Space.s4,
              0,
              Space.s8,
              Space.s12,
            ),
            child: details ?? const SizedBox.shrink(),
          ),
        ),
      ],
    );
  }
}

/// A row that opens a group of things: its name, how much it holds and, where
/// there is something to mind, a word for it (design-system.md §10).
class GroupRow extends StatelessWidget {
  const GroupRow({
    super.key,
    required this.name,
    required this.line,
    required this.onTap,
    this.warn,
  });

  final String name;
  final String line;

  /// A count that asks for attention ("3 should-fix").
  final String? warn;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final warn = this.warn;
    return Press(
      onTap: onTap,
      ringInside: true,
      builder: (context, state) => ColoredBox(
        color: state.hovered ? e.hover : e.none,
        child: Padding(
          padding: const EdgeInsets.symmetric(
            horizontal: Space.s8,
            vertical: Space.s12,
          ),
          child: Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(name, style: e.bodyStrong),
                    const SizedBox(height: Space.s4),
                    Text(line, style: e.small.tint(e.muted)),
                  ],
                ),
              ),
              if (warn != null) ...[
                const SizedBox(width: Space.s8),
                // As wide as its words, and wrapped once they are large.
                ConstrainedBox(
                  constraints: const BoxConstraints(
                    maxWidth: Sizes.propertyLabel,
                  ),
                  child: Text(warn, style: e.small.tint(e.warn)),
                ),
              ],
              const SizedBox(width: Space.s8),
              Icon(Glyphs.chevron_right, size: Sizes.iconRow, color: e.muted),
            ],
          ),
        ),
      ),
    );
  }
}

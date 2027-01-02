import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'box.dart';
import 'btn.dart';
import 'hairline.dart';
import 'meter.dart';
import 'press.dart';
import 'toggle.dart';

/// One row of a [GroupCard]: a provider's place in the group.
@immutable
class GroupCardRow {
  const GroupCardRow({
    required this.provider,
    required this.model,
    required this.words,
    this.fraction,
    this.lanes = 0,
    this.busy = 0,
    this.note = '',
    this.next = false,
    this.warning = '',
  });

  final String provider;

  /// The model reference, in mono.
  final String model;

  /// "34% of today’s share left", "No usage limit".
  final String words;

  /// A bar, null for none.
  final double? fraction;

  /// Drawn as short blocks, [busy] of them filled.
  final int lanes;
  final int busy;

  /// "2 working", at the right.
  final String note;

  /// Draws "Next turn" in place of [note].
  final bool next;

  /// Draws a line under the row with Keep it and Remove it.
  final String warning;
}

/// One model at several providers (design-system.md §5): its name, a row for
/// each provider with what is left there, a build that moved, and one switch.
class GroupCard extends StatelessWidget {
  const GroupCard({
    super.key,
    required this.name,
    required this.rows,
    required this.shared,
    this.onEdit,
    this.onShared,
    this.onKeep,
    this.onRemove,
  });

  final String name;
  final List<GroupCardRow> rows;
  final bool shared;
  final VoidCallback? onEdit;
  final ValueChanged<bool>? onShared;
  final void Function(int row)? onKeep;
  final void Function(int row)? onRemove;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Box.flush(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.s16,
              vertical: Space.s12,
            ),
            child: Row(
              children: [
                Expanded(child: Text(name, style: e.title)),
                if (onEdit != null) ...[
                  const SizedBox(width: Space.s12),
                  Btn('Edit', semanticLabel: 'Edit $name', onTap: onEdit),
                ],
              ],
            ),
          ),
          for (final (i, row) in rows.indexed) ...[
            const Hairline(),
            _row(context, i, row),
          ],
          const Hairline(),
          _share(context),
        ],
      ),
    );
  }

  Widget _row(BuildContext context, int index, GroupCardRow row) {
    final e = Ember.of(context);
    final note = row.next
        ? Text('Next turn', style: e.strong)
        : (row.note.isEmpty
              ? const SizedBox.shrink()
              : Text(row.note, style: e.small.tint(e.muted)));
    final names = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(row.provider, style: e.bodyStrong),
        const SizedBox(height: Space.s2),
        Text(row.model, style: e.mono.tint(e.muted)),
      ],
    );
    final figure = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(row.words, style: e.small.tint(e.muted)),
        if (row.fraction != null) ...[
          const SizedBox(height: Space.s6),
          _bar(e, row.fraction!),
        ],
        if (row.lanes > 0) ...[
          const SizedBox(height: Space.s6),
          _lanes(e, row.lanes, row.busy),
        ],
      ],
    );
    final label = [
      row.provider,
      row.model,
      row.words,
      if (row.next) 'Next turn' else if (row.note.isNotEmpty) row.note,
    ].join(', ');
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.symmetric(
            horizontal: Space.s16,
            vertical: Space.s12,
          ),
          child: Semantics(
            label: label,
            excludeSemantics: true,
            child: LayoutBuilder(
              builder: (context, constraints) {
                if (constraints.maxWidth < Layout.narrow) {
                  return Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Expanded(child: names),
                          const SizedBox(width: Space.s12),
                          note,
                        ],
                      ),
                      const SizedBox(height: Space.s8),
                      figure,
                    ],
                  );
                }
                return Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Expanded(flex: 5, child: names),
                    const SizedBox(width: Space.s16),
                    Expanded(flex: 5, child: figure),
                    const SizedBox(width: Space.s16),
                    ConstrainedBox(
                      constraints: const BoxConstraints(minWidth: Sizes.rowSet),
                      child: note,
                    ),
                  ],
                );
              },
            ),
          ),
        ),
        if (row.warning.isNotEmpty)
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Space.s16,
              0,
              Space.s16,
              Space.s12,
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(row.warning, style: e.small.tint(e.warn)),
                const SizedBox(height: Space.s8),
                Wrap(
                  spacing: Space.s8,
                  runSpacing: Space.s8,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    Btn(
                      'Keep it',
                      semanticLabel: 'Keep the build for ${row.provider}',
                      onTap: onKeep == null ? null : () => onKeep!(index),
                    ),
                    if (onRemove != null)
                      _QuietAction(
                        'Remove it',
                        semanticLabel: 'Remove ${row.provider} from the group',
                        onTap: () => onRemove!(index),
                      ),
                  ],
                ),
              ],
            ),
          ),
      ],
    );
  }

  Widget _bar(Ember e, double fraction) {
    final share = fraction.clamp(0.0, 1.0);
    return ClipRRect(
      borderRadius: BorderRadius.circular(Radii.bar),
      child: SizedBox(
        height: Meter.thickness,
        width: double.infinity,
        child: Stack(
          children: [
            Positioned.fill(child: ColoredBox(color: e.border)),
            FractionallySizedBox(
              widthFactor: share,
              heightFactor: 1,
              child: ColoredBox(color: e.muted),
            ),
          ],
        ),
      ),
    );
  }

  Widget _lanes(Ember e, int lanes, int busy) => Row(
    children: [
      for (var i = 0; i < lanes; i++) ...[
        if (i > 0) const SizedBox(width: Space.s4),
        DecoratedBox(
          decoration: BoxDecoration(
            color: i < busy ? e.active : e.border,
            borderRadius: BorderRadius.circular(Radii.bar),
          ),
          child: const SizedBox(width: Space.s12, height: Space.s4),
        ),
      ],
    ],
  );

  Widget _share(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s16,
        vertical: Space.s12,
      ),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('Share the work', style: e.bodyStrong),
                const SizedBox(height: Space.s2),
                Text(
                  shared
                      ? 'On: the next turn goes where most of today\u2019s '
                            'share is left'
                      : 'Off: the first provider is used until it is full',
                  style: e.small.tint(e.muted),
                ),
              ],
            ),
          ),
          const SizedBox(width: Space.s12),
          Toggle(value: shared, tooltip: 'Share the work', onChanged: onShared),
        ],
      ),
    );
  }
}

/// The quiet action: muted words alone, with a hover fill.
class _QuietAction extends StatelessWidget {
  const _QuietAction(this.label, {required this.semanticLabel, this.onTap});

  final String label;
  final String semanticLabel;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final onTap = this.onTap;
    return Press(
      onTap: onTap,
      radius: Radii.control,
      semanticLabel: semanticLabel,
      builder: (context, state) => Container(
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s8,
          vertical: Space.s6,
        ),
        decoration: BoxDecoration(
          color: state.hovered && onTap != null ? e.hover : null,
          borderRadius: BorderRadius.circular(Radii.control),
        ),
        child: Text(label, style: e.body.tint(onTap == null ? e.muted : e.fg)),
      ),
    );
  }
}

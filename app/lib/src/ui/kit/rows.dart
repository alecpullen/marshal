import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'box.dart';
import 'cut_text.dart';
import 'hairline.dart';
import 'press.dart';
import 'spark.dart';
import 'state_message.dart';
import 'vocabulary.dart';

/// A row's one-day spark: the values, and what they are of for assistive
/// technology (design-system.md §5, `Spark`).
@immutable
class RowSpark {
  const RowSpark(this.values, {required this.label});

  final List<double> values;

  /// What the shape is of, for a reader who cannot see it.
  final String label;
}

/// One row of a [Rows] list: a name, what it is, and its current value.
@immutable
class RowItem {
  /// A row that may open somewhere: with [onTap] it shows a chevron.
  const RowItem({
    required this.name,
    required this.description,
    this.value,
    this.valueTip,
    this.spark,
    this.trailing,
    this.control,
    this.onTap,
    this.mono = false,
    this.selected = false,
  }) : assert(value == null || control == null),
       planned = false;

  /// A capability that does not exist yet, drawn as a disabled row with
  /// [description] saying so (design-system.md §7).
  const RowItem.planned({required this.name, required this.description})
    : value = null,
      valueTip = null,
      spark = null,
      trailing = null,
      control = null,
      onTap = null,
      mono = false,
      selected = false,
      planned = true;

  final String name;
  final String description;
  final String? value;

  /// What the value means beyond its words, such as the exact time behind a
  /// relative age (design-system.md §8, §9). Null gives none.
  final String? valueTip;

  /// A day's readings, drawn beside the value: a watch's samples.
  final RowSpark? spark;

  /// A row-local control drawn under the description, such as a backlog
  /// entry's priority pill. Null draws nothing, so a row without one is
  /// unchanged.
  final Widget? trailing;

  /// A control at the row's right end, in the place of [value]: a `Toggle` that
  /// sets what the row names. A row gives a [value] or a control, never both.
  final Widget? control;

  final VoidCallback? onTap;

  /// Set the name in mono: for a row that names a path or another
  /// identifier (§3), as `Pill.mono` does for a chip.
  final bool mono;

  /// This row is the one the list is showing: it takes the `selected` fill,
  /// as a `NavRow` does.
  final bool selected;

  final bool planned;
}

/// A list of name, description and value in one `Box` (design-system.md
/// §5): every settings-style list.
class Rows extends StatelessWidget {
  const Rows(this.rows, {super.key});

  final List<RowItem> rows;

  @override
  Widget build(BuildContext context) {
    return Box.flush(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (var i = 0; i < rows.length; i++) ...[
            if (i > 0) const Hairline(),
            if (rows[i].planned)
              StateMessage.planned(
                name: rows[i].name,
                note: rows[i].description,
              )
            else
              _Row(rows[i]),
          ],
        ],
      ),
    );
  }
}

class _Row extends StatelessWidget {
  const _Row(this.row);

  final RowItem row;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final value = row.value;
    return Press(
      onTap: row.onTap,
      ringInside: true,
      selected: row.selected,
      builder: (context, state) => Container(
        color: row.selected ? e.selected : (state.hovered ? e.hover : null),
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s16,
          vertical: Space.s12,
        ),
        child: LayoutBuilder(
          builder: (context, constraints) {
            // The name is the row's one flexible child, so whatever trails it
            // — the value and the chevron — stays flush at the right edge. The
            // value is bounded instead of flexible: at most the sidebar's
            // width, and never more than half a row, so a long value
            // ellipsizes and a phone's row — or one read at 130% — still
            // leaves the name room (native apps 3, task 2). Half of an
            // unbounded width is infinity, which the sidebar's cap wins.
            // The trailing fixed children (a spark, the chevron and their
            // gaps) also come out of the row before the value gets its cap,
            // so a spark row cannot overflow at a very narrow width.
            final fixed =
                (row.spark != null ? Space.s12 + Sizes.touch * 2 : 0.0) +
                (value != null ? Space.s12 : 0.0) +
                (state.enabled ? Space.s8 + Sizes.iconInline : 0.0);
            final room = constraints.maxWidth - fixed;
            var maxValue = constraints.maxWidth * 0.5;
            if (Layout.sidebar < maxValue) maxValue = Layout.sidebar;
            if (room < maxValue) maxValue = room;
            if (maxValue < 0) maxValue = 0;
            return Row(
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      CutText(
                        row.name,
                        maxLines: 2,
                        style: row.mono ? e.mono : e.bodyStrong,
                      ),
                      if (row.description.isNotEmpty) ...[
                        const SizedBox(height: Space.s2),
                        CutText(
                          row.description,
                          maxLines: 1,
                          style: e.small.tint(e.muted),
                        ),
                      ],
                      if (row.trailing case final trailing?) ...[
                        const SizedBox(height: Space.s6),
                        Align(alignment: Alignment.centerLeft, child: trailing),
                      ],
                    ],
                  ),
                ),
                if (row.spark case final spark?) ...[
                  const SizedBox(width: Space.s12),
                  SizedBox(
                    width: Sizes.touch * 2,
                    child: Spark(spark.values, semanticLabel: spark.label),
                  ),
                ],
                if (value != null) ...[
                  const SizedBox(width: Space.s12),
                  ConstrainedBox(
                    constraints: BoxConstraints(maxWidth: maxValue),
                    child: CutText(
                      value,
                      maxLines: 1,
                      textAlign: TextAlign.end,
                      style: e.small.tint(e.muted),
                      tipMessage: row.valueTip,
                    ),
                  ),
                ],
                if (row.control case final control?) ...[
                  const SizedBox(width: Space.s12),
                  control,
                ],
                if (state.enabled) ...[
                  const SizedBox(width: Space.s8),
                  Icon(
                    Glyphs.chevron_right,
                    size: Sizes.iconInline,
                    color: e.faint,
                  ),
                ],
              ],
            );
          },
        ),
      ),
    );
  }
}

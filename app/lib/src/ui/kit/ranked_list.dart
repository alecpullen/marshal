import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'box.dart';
import 'hairline.dart';
import 'icon_btn.dart';
import 'label.dart';
import 'press.dart';
import 'surface.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// One row of a [RankedList]: where it ranks, what it is, and why it is there.
@immutable
class RankedItem {
  const RankedItem({
    required this.id,
    required this.rank,
    required this.title,
    this.reason,
    this.group,
    this.trailing,
    this.onTap,
  });

  /// The row's identity, which a move hands back unchanged.
  final String id;

  /// Its 1-based place in the list, shown as the row counts.
  final int rank;

  final String title;

  /// Why it sits where it does, in words: "Waiting for a lane".
  final String? reason;

  /// The section this row belongs to, or null when the list has no sections.
  /// When it is non-null and differs from the previous row's group, the list
  /// draws a quiet [Label] above the row. The rows stay one list: dragging or
  /// its arrows still cross the boundaries between groups.
  final String? group;

  /// A row-local control, such as the queue's priority picker. It sits
  /// between the title and the arrows on a wide row, and beneath the title on
  /// a narrow one, so it never steals the row's tap area.
  final Widget? trailing;

  /// Opens what the row is about. Null leaves the row a fact.
  final VoidCallback? onTap;
}

/// A ranked list of work, its order set by dragging a row or by its Move up
/// and Move down controls (design-system.md §5).
///
/// The list is a reader of someone else's order: it never sorts itself, and a
/// move is reported as `from` and `to` indices into [items], both of which the
/// caller turns into whatever its own order means. Ranking is drag and drop
/// with a keyboard path — a row's arrows — so it is never pointer only.
class RankedList extends StatelessWidget {
  const RankedList({
    super.key,
    required this.items,
    this.onMove,
    this.empty = 'Nothing here',
    this.gripTooltip = 'Drag to move this row',
  });

  final List<RankedItem> items;

  /// Told the row's index and the index it should take. Null makes the list a
  /// fact, with no handles and no arrows.
  final void Function(int from, int to)? onMove;

  /// What an empty list says in words.
  final String empty;

  /// What dragging one row's handle does, in words.
  final String gripTooltip;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    if (items.isEmpty) {
      return Padding(
        padding: const EdgeInsets.all(Space.s16),
        child: Text(empty, style: e.small.tint(e.muted)),
      );
    }
    final movable = onMove != null;
    return Box.flush(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (var i = 0; i < items.length; i++) ...[
            if (i > 0) const Hairline(),
            if (_startsGroup(i)) _groupHeader(context, items[i].group!),
            _rankedRow(context, i, movable),
          ],
        ],
      ),
    );
  }

  /// Whether the row at [index] opens a section: it names a group and the row
  /// before it named a different one (or there is no row before it).
  bool _startsGroup(int index) {
    final group = items[index].group;
    if (group == null) return false;
    return index == 0 || items[index - 1].group != group;
  }

  /// A quiet section header above the row that opens a group, in the kit's
  /// uppercase label (design-system.md §5). It is a fact about the rows, so
  /// it is never a drag target.
  Widget _groupHeader(BuildContext context, String group) => Padding(
    padding: const EdgeInsets.symmetric(
      horizontal: Space.s12,
      vertical: Space.s8,
    ),
    child: Label(group),
  );

  Widget _rankedRow(BuildContext context, int index, bool movable) {
    return DragTarget<int>(
      onWillAcceptWithDetails: (details) =>
          movable && details.data >= 0 && details.data != index,
      onAcceptWithDetails: (details) => onMove?.call(details.data, index),
      builder: (context, candidate, rejected) {
        final over = candidate.isNotEmpty;
        return Container(
          color: over ? Ember.of(context).selected : null,
          child: _rankedRowBody(context, index, movable),
        );
      },
    );
  }

  Widget _rankedRowBody(BuildContext context, int index, bool movable) {
    final e = Ember.of(context);
    final item = items[index];
    final reason = item.reason;
    return LayoutBuilder(
      builder: (context, constraints) {
        final narrow = constraints.maxWidth < Layout.narrow;
        final trailing = item.trailing;
        final content = Padding(
          padding: const EdgeInsets.symmetric(
            horizontal: Space.s12,
            vertical: Space.s8,
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              if (movable) ...[
                _grip(context, index),
                const SizedBox(width: Space.s8),
              ],
              SizedBox(
                width: Space.s24,
                child: Text('${item.rank}', style: e.mono.tint(e.faint)),
              ),
              const SizedBox(width: Space.s8),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(
                      item.title,
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                      style: e.bodyStrong,
                    ),
                    if (reason != null && reason.isNotEmpty) ...[
                      const SizedBox(height: Space.s2),
                      Text(
                        reason,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: e.small.tint(e.muted),
                      ),
                    ],
                    // Below `Layout.narrow` the row-local control wraps under
                    // the title rather than squeezing it: the row still fits
                    // a phone at twice the text size, and the arrows stay
                    // reachable.
                    if (narrow && trailing != null) ...[
                      const SizedBox(height: Space.s8),
                      trailing,
                    ],
                  ],
                ),
              ),
              if (!narrow && trailing != null) ...[
                const SizedBox(width: Space.s8),
                trailing,
              ],
              if (movable) ...[const SizedBox(width: Space.s8), _arrows(index)],
            ],
          ),
        );
        if (item.onTap == null) return content;
        return Press(
          onTap: item.onTap,
          ringInside: true,
          builder: (context, state) =>
              Container(color: state.hovered ? e.hover : null, child: content),
        );
      },
    );
  }

  /// The row's drag handle: the only part of the row a drag starts from, so a
  /// press on the rest of it still opens what the row is about.
  Widget _grip(BuildContext context, int index) {
    final e = Ember.of(context);
    final item = items[index];
    return Draggable<int>(
      data: index,
      affinity: Axis.vertical,
      feedback: Surface(
        level: SurfaceLevel.card,
        tone: SurfaceTone.active,
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s12,
          vertical: Space.s8,
        ),
        child: Text(item.title, style: e.bodyStrong),
      ),
      childWhenDragging: Icon(
        Glyphs.line_horizontal_3,
        size: Sizes.iconRow,
        color: e.faint,
      ),
      child: Tip(
        message: gripTooltip,
        child: Icon(
          Glyphs.line_horizontal_3,
          size: Sizes.iconRow,
          color: e.muted,
        ),
      ),
    );
  }

  /// The keyboard path: one place up, one place down, disabled at the ends.
  Widget _arrows(int index) {
    final up = index > 0;
    final down = index < items.length - 1;
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        IconBtn(
          Glyphs.chevron_up,
          tooltip: 'Move up',
          onTap: up ? () => onMove?.call(index, index - 1) : null,
        ),
        IconBtn(
          Glyphs.chevron_down,
          tooltip: 'Move down',
          onTap: down ? () => onMove?.call(index, index + 1) : null,
        ),
      ],
    );
  }
}

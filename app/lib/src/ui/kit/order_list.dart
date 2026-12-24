import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'box.dart';
import 'hairline.dart';
import 'icon_btn.dart';
import 'menu.dart';
import 'press.dart';
import 'surface.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// One row of an [OrderList].
@immutable
class OrderItem {
  const OrderItem({required this.id, required this.title, this.detail = ''});

  final String id;
  final String title;
  final String detail;
}

/// A short list a person puts in order (design-system.md §5): the providers a
/// priority's work tries, first to last. A row is moved by dragging its grip,
/// or from its menu, which also removes it, so no move needs a pointer. The
/// last row cannot be removed. [additions] are the rows that may be added.
class OrderList extends StatelessWidget {
  const OrderList({
    super.key,
    required this.name,
    required this.items,
    this.onMove,
    this.onRemove,
    this.additions = const [],
    this.addLabel = 'Add a provider',
  });

  /// Which list this is, so a drag stays in it and a menu says it: "High".
  final String name;
  final List<OrderItem> items;
  final void Function(int from, int to)? onMove;
  final void Function(int index)? onRemove;
  final List<MenuChoice> additions;
  final String addLabel;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Box.flush(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (var i = 0; i < items.length; i++) ...[
            if (i > 0) const Hairline(),
            _row(context, i),
          ],
          if (additions.isNotEmpty) ...[
            if (items.isNotEmpty) const Hairline(),
            Menu(
              choices: additions,
              anchor: (context, toggle) => Press(
                onTap: toggle,
                ringInside: true,
                builder: (context, state) => Container(
                  color: state.hovered ? e.hover : null,
                  padding: const EdgeInsets.symmetric(
                    horizontal: Space.s16,
                    vertical: Space.s12,
                  ),
                  alignment: Alignment.centerLeft,
                  child: Text(addLabel, style: e.bodyStrong.tint(e.accent)),
                ),
              ),
            ),
          ],
        ],
      ),
    );
  }

  Widget _row(BuildContext context, int index) {
    final onMove = this.onMove;
    return DragTarget<(String, int)>(
      onWillAcceptWithDetails: (d) =>
          onMove != null && d.data.$1 == name && d.data.$2 != index,
      onAcceptWithDetails: (d) => onMove?.call(d.data.$2, index),
      builder: (context, candidate, rejected) => Container(
        color: candidate.isEmpty ? null : Ember.of(context).selected,
        child: _body(context, index),
      ),
    );
  }

  Widget _body(BuildContext context, int index) {
    final e = Ember.of(context);
    final item = items[index];
    final onMove = this.onMove;
    final onRemove = this.onRemove;
    final grip = Icon(
      Glyphs.line_horizontal_3,
      size: Sizes.iconRow,
      color: e.faint,
    );
    return Padding(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s12,
        vertical: Space.s8,
      ),
      child: Row(
        children: [
          if (onMove != null) ...[
            Draggable<(String, int)>(
              data: (name, index),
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
              childWhenDragging: grip,
              child: Tip(message: 'Drag to move', child: grip),
            ),
            const SizedBox(width: Space.s12),
          ],
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(
                  item.title,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.bodyStrong,
                ),
                if (item.detail.isNotEmpty)
                  Text(
                    item.detail,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: e.small.tint(e.muted),
                  ),
              ],
            ),
          ),
          if (onMove != null || onRemove != null)
            Menu(
              icon: true,
              alignEnd: true,
              choices: [
                if (onMove != null) ...[
                  MenuChoice(
                    'Move up',
                    index == 0 ? 'It is first already' : '',
                    onSelect: index == 0
                        ? null
                        : () => onMove(index, index - 1),
                  ),
                  MenuChoice(
                    'Move down',
                    index == items.length - 1 ? 'It is last already' : '',
                    onSelect: index == items.length - 1
                        ? null
                        : () => onMove(index, index + 1),
                  ),
                ],
                if (onRemove != null)
                  MenuChoice(
                    'Remove',
                    items.length == 1
                        ? 'A list needs one provider'
                        : '$name priority work stops using it',
                    onSelect: items.length == 1 ? null : () => onRemove(index),
                  ),
              ],
              anchor: (context, toggle) => IconBtn(
                Glyphs.ellipsis,
                tooltip: 'Move or remove ${item.title} in $name',
                onTap: toggle,
              ),
            ),
        ],
      ),
    );
  }
}

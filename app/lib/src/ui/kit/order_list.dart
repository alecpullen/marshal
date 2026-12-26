import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'box.dart';
import 'hairline.dart';
import 'icon_btn.dart';
import 'menu.dart';
import 'pill.dart';
import 'press.dart';
import 'surface.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// One row of an [OrderList].
@immutable
class OrderItem {
  const OrderItem({
    required this.id,
    required this.title,
    this.detail = '',
    this.state = '',
    this.tight = false,
    this.next = false,
  });

  final String id;
  final String title;
  final String detail;

  /// What the row is doing now: "65% of the week used", "No lane free", or "".
  final String state;

  /// Whether [state] is drawn as a warning.
  final bool tight;

  /// Whether the next piece of work would take this row, which is marked
  /// *Next* at the title's right.
  final bool next;
}

/// A short list a person puts in order (design-system.md §5): the providers a
/// priority's work tries, first to last. A row is moved by dragging its grip,
/// or from its menu, which also removes it and changes its model, so no move
/// needs a pointer. The last row cannot be removed. [onAdd] opens the sheet
/// that adds a row to the list.
class OrderList extends StatelessWidget {
  const OrderList({
    super.key,
    required this.name,
    required this.items,
    this.onMove,
    this.onRemove,
    this.onAdd,
    this.onChange,
    this.addLabel = 'Add to this list',
  });

  /// Which list this is, so a drag stays in it and a menu says it: "High".
  final String name;
  final List<OrderItem> items;
  final void Function(int from, int to)? onMove;
  final void Function(int index)? onRemove;
  final VoidCallback? onAdd;

  /// Changes the model and effort of the row at the index.
  final void Function(int index)? onChange;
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
          if (onAdd case final add?) ...[
            if (items.isNotEmpty) const Hairline(),
            Press(
              onTap: add,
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
    final onChange = this.onChange;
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
            child: Semantics(
              label: [
                item.title,
                if (item.next) 'Next',
                item.detail,
                item.state,
              ].where((part) => part.isNotEmpty).join(', '),
              excludeSemantics: true,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Row(
                    children: [
                      Expanded(
                        child: Text(
                          item.title,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: e.bodyStrong,
                        ),
                      ),
                      if (item.next) ...[
                        const SizedBox(width: Space.s8),
                        const Pill('Next', status: Status.ready),
                      ],
                    ],
                  ),
                  if (item.detail.isNotEmpty)
                    Text(
                      item.detail,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: e.small.tint(e.muted),
                    ),
                  if (item.state.isNotEmpty)
                    Text(
                      item.state,
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                      style: e.small.tint(item.tight ? e.warn : e.muted),
                    ),
                ],
              ),
            ),
          ),
          if (onMove != null || onRemove != null || onChange != null)
            Menu(
              icon: true,
              alignEnd: true,
              choices: [
                if (onChange != null)
                  MenuChoice(
                    'Change model or effort',
                    '',
                    onSelect: () => onChange(index),
                  ),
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
                tooltip: 'Change, move or remove ${item.title} in $name',
                onTap: toggle,
              ),
            ),
        ],
      ),
    );
  }
}

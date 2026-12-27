import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'surface.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// The handle a ranked row is dragged by (design-system.md §5). [data] is what
/// the row it is dropped on is told; [title] is drawn under the pointer.
class RankGrip<T extends Object> extends StatelessWidget {
  const RankGrip({
    super.key,
    required this.data,
    required this.title,
    required this.tooltip,
  });

  final T data;
  final String title;
  final String tooltip;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Draggable<T>(
      data: data,
      affinity: Axis.vertical,
      feedback: Surface(
        level: SurfaceLevel.card,
        tone: SurfaceTone.active,
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s12,
          vertical: Space.s8,
        ),
        child: Text(title, style: e.bodyStrong),
      ),
      childWhenDragging: Icon(
        Glyphs.line_horizontal_3,
        size: Sizes.iconRow,
        color: e.faint,
      ),
      child: Tip(
        message: tooltip,
        child: Icon(
          Glyphs.line_horizontal_3,
          size: Sizes.iconRow,
          color: e.muted,
        ),
      ),
    );
  }
}

/// A row that takes another's place when that one is dropped on it. It is
/// drawn with `selected` while an accepted row is over it.
class RankTarget<T extends Object> extends StatelessWidget {
  const RankTarget({
    super.key,
    required this.accepts,
    required this.onDrop,
    required this.child,
  });

  final bool Function(T data) accepts;
  final ValueChanged<T> onDrop;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    return DragTarget<T>(
      onWillAcceptWithDetails: (details) => accepts(details.data),
      onAcceptWithDetails: (details) => onDrop(details.data),
      builder: (context, candidate, rejected) {
        final over = candidate.isNotEmpty;
        return Container(
          color: over ? Ember.of(context).selected : null,
          child: child,
        );
      },
    );
  }
}

import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';

/// Elevation fill level of a [Surface] (design-system.md §1, §2).
enum SurfaceLevel {
  /// Ground canvas (`e.bg`).
  bg,

  /// Structural chrome (`e.surface`).
  surface,

  /// Selectable object (`e.card`).
  card,
}

/// Border state tone of a [Surface] (design-system.md §2, §5).
enum SurfaceTone {
  /// Standard 1px border (`e.border`).
  plain,

  /// Selected item (`e.accent`).
  selected,

  /// Running work (`e.activeBorder`).
  active,

  /// Verified / ready (`e.okBorder`).
  ok,

  /// Needs decision (`e.attention`).
  attention,

  /// Failed check (`e.failing`).
  failing,
}

/// An elevated surface container (design-system.md §1, §5): the only kit
/// container permitted to carry a `bg`, `surface`, or `card` elevation fill.
///
/// When [onTap] is provided, wraps in [Press] so pointer cursor, hover fill,
/// keyboard focus ring, and narrow touch targets work uniformly.
class Surface extends StatelessWidget {
  const Surface({
    super.key,
    required this.child,
    this.level = SurfaceLevel.card,
    this.tone = SurfaceTone.plain,
    this.bordered = true,
    this.radius = Radii.panel,
    this.padding = const EdgeInsets.all(Space.s12),
    this.onTap,
  });

  const Surface.flush({
    super.key,
    required this.child,
    this.level = SurfaceLevel.surface,
    this.tone = SurfaceTone.plain,
    this.bordered = true,
    this.radius = Radii.panel,
    this.onTap,
  }) : padding = EdgeInsets.zero;

  final Widget child;
  final SurfaceLevel level;
  final SurfaceTone tone;
  final bool bordered;
  final double radius;
  final EdgeInsetsGeometry padding;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final bg = switch (level) {
      SurfaceLevel.bg => e.bg,
      SurfaceLevel.surface => e.surface,
      SurfaceLevel.card => e.card,
    };
    final edge = switch (tone) {
      SurfaceTone.plain => e.border,
      SurfaceTone.selected => e.accent,
      SurfaceTone.active => e.activeBorder,
      SurfaceTone.ok => e.okBorder,
      SurfaceTone.attention => e.attention,
      SurfaceTone.failing => e.failing,
    };

    Widget frame() => DecoratedBox(
      decoration: BoxDecoration(
        color: bg,
        border: bordered ? Border.all(color: edge, width: Sizes.border) : null,
        borderRadius: BorderRadius.circular(radius),
      ),
      child: ClipRRect(
        borderRadius: BorderRadius.circular(
          bordered ? radius - Sizes.border : radius,
        ),
        child: Padding(
          padding: bordered
              ? padding.add(const EdgeInsets.all(Sizes.border))
              : padding,
          child: child,
        ),
      ),
    );

    if (onTap == null) return frame();
    return Press(
      onTap: onTap,
      selected: tone == SurfaceTone.selected,
      radius: radius,
      builder: (context, state) {
        final base = frame();
        if (!state.hovered) return base;
        return DecoratedBox(
          position: DecorationPosition.foreground,
          decoration: BoxDecoration(
            color: e.hover,
            borderRadius: BorderRadius.circular(radius),
          ),
          child: base,
        );
      },
    );
  }
}

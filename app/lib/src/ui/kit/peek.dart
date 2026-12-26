import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/gestures.dart';
import 'package:flutter/widgets.dart';

import '../tokens.dart';

/// Where a [Peek]'s bubble opens.
enum PeekSide { beside, below }

/// A bubble with more than a line to say about the row beneath the pointer
/// (design-system.md §5). It opens as a [Tip] does, takes no pointer events,
/// and gives way to a [Tip] inside [child].
class Peek extends StatefulWidget {
  const Peek({
    super.key,
    required this.builder,
    required this.child,
    this.side = PeekSide.beside,
    this.onRest,
    this.listenable,
  });

  /// Draws what the bubble says. Built only while it is open.
  final WidgetBuilder builder;
  final Widget child;
  final PeekSide side;

  /// Called once the pointer has rested on [child] for 200 ms.
  final VoidCallback? onRest;

  /// Redraws the open bubble when it changes.
  final Listenable? listenable;

  @override
  State<Peek> createState() => _PeekState();
}

class _PeekState extends State<Peek> {
  Timer? _rest;

  @override
  void dispose() {
    _rest?.cancel();
    super.dispose();
  }

  void _enter(PointerEnterEvent event) {
    if (widget.onRest == null) return;
    _rest?.cancel();
    _rest = Timer(const Duration(milliseconds: 200), () {
      if (mounted) widget.onRest?.call();
    });
  }

  void _leave(PointerExitEvent event) {
    _rest?.cancel();
    _rest = null;
  }

  @override
  Widget build(BuildContext context) {
    return MouseRegion(
      onEnter: _enter,
      onExit: _leave,
      child: RawTooltip(
        semanticsTooltip: null,
        hoverDelay: const Duration(milliseconds: 500),
        dismissDelay: Duration.zero,
        ignorePointer: true,
        triggerMode: TooltipTriggerMode.manual,
        animationStyle: AnimationStyle.noAnimation,
        positionDelegate: (position) => _position(position, widget.side),
        tooltipBuilder: (context, animation) =>
            _PeekBubble(builder: widget.builder, listenable: widget.listenable),
        child: widget.child,
      ),
    );
  }

  static Offset _position(TooltipPositionContext context, PeekSide side) {
    const margin = Space.s8;
    final targetLeft = context.target.dx - context.targetSize.width / 2;
    final targetRight = context.target.dx + context.targetSize.width / 2;
    final targetTop = context.target.dy - context.targetSize.height / 2;
    final targetBottom = context.target.dy + context.targetSize.height / 2;
    final overlay = context.overlaySize;
    final bubble = context.tooltipSize;
    final maxX = math.max(margin, overlay.width - margin - bubble.width);
    final maxY = math.max(margin, overlay.height - margin - bubble.height);

    var below = side == PeekSide.below;
    double x;
    double y;
    if (side == PeekSide.beside) {
      final right = targetRight + margin;
      if (right + bubble.width <= overlay.width - margin) {
        x = right;
        y = targetTop;
      } else {
        below = true;
        x = targetLeft;
        y = targetBottom + margin;
      }
    } else {
      x = targetLeft;
      y = targetBottom + margin;
    }
    if (below && y + bubble.height > overlay.height - margin) {
      final above = targetTop - margin - bubble.height;
      if (above >= margin) y = above;
    }
    return Offset(
      x.clamp(margin, maxX).toDouble(),
      y.clamp(margin, maxY).toDouble(),
    );
  }
}

class _PeekBubble extends StatelessWidget {
  const _PeekBubble({required this.builder, required this.listenable});

  final WidgetBuilder builder;
  final Listenable? listenable;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final window = MediaQuery.sizeOf(context);
    final width = math.max(
      0.0,
      math.min(Layout.peek, window.width - Space.s8 * 2),
    );
    final maxHeight = math.max(0.0, window.height - Space.s8 * 2);
    final live = listenable;
    return SizedBox(
      width: width,
      child: ConstrainedBox(
        constraints: BoxConstraints(maxHeight: maxHeight),
        child: DecoratedBox(
          decoration: BoxDecoration(
            color: e.card,
            border: Border.all(color: e.border, width: Sizes.border),
            borderRadius: BorderRadius.circular(Radii.panel),
          ),
          child: ClipRRect(
            borderRadius: BorderRadius.circular(Radii.panel),
            child: SingleChildScrollView(
              physics: const NeverScrollableScrollPhysics(),
              padding: const EdgeInsets.all(Space.s12),
              child: live == null
                  ? builder(context)
                  : ListenableBuilder(
                      listenable: live,
                      builder: (context, _) => builder(context),
                    ),
            ),
          ),
        ),
      ),
    );
  }
}

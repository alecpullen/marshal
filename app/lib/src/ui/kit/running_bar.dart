import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'tip.dart';

/// A 2px sweeping activity bar shown exclusively on running cards, nodes, and
/// live rows (design-system.md §5, §9).
///
/// Sweeps continuously across the track while animations are enabled, and
/// settles to a centred static bar when reduced motion is active.
class RunningBar extends StatefulWidget {
  const RunningBar({super.key, this.tooltip = 'Running'});

  final String tooltip;

  @override
  State<RunningBar> createState() => _RunningBarState();
}

class _RunningBarState extends State<RunningBar>
    with SingleTickerProviderStateMixin {
  late final AnimationController _sweep = AnimationController(
    vsync: this,
    duration: const Duration(milliseconds: 1600),
  );

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _sync();
  }

  @override
  void didUpdateWidget(RunningBar old) {
    super.didUpdateWidget(old);
    _sync();
  }

  void _sync() {
    final still = MediaQuery.maybeDisableAnimationsOf(context) ?? false;
    if (!still) {
      if (!_sweep.isAnimating) _sweep.repeat(reverse: true);
    } else {
      _sweep
        ..stop()
        ..value = 0.5;
    }
  }

  @override
  void dispose() {
    _sweep.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final still = MediaQuery.maybeDisableAnimationsOf(context) ?? false;
    return Tip(
      message: widget.tooltip,
      child: Semantics(
        label: widget.tooltip,
        child: Row(
          children: [
            Expanded(
              child: SizedBox(
                height: Space.s2,
                child: AnimatedBuilder(
                  animation: _sweep,
                  builder: (context, _) => CustomPaint(
                    painter: _RunningBarPainter(
                      trackColor: e.border,
                      activeColor: e.active,
                      progress: still ? 0.5 : _sweep.value,
                    ),
                  ),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _RunningBarPainter extends CustomPainter {
  const _RunningBarPainter({
    required this.trackColor,
    required this.activeColor,
    required this.progress,
  });

  final Color trackColor;
  final Color activeColor;
  final double progress;

  @override
  void paint(Canvas canvas, Size size) {
    final track = RRect.fromRectAndRadius(
      Offset.zero & size,
      const Radius.circular(Radii.bar),
    );
    canvas.drawRRect(track, Paint()..color = trackColor);
    if (size.width <= 0 || size.height <= 0) return;

    final segmentWidth = size.width / 3;
    final left = (size.width - segmentWidth) * progress;
    canvas.drawRRect(
      RRect.fromRectAndRadius(
        Rect.fromLTWH(left, 0, segmentWidth, size.height),
        const Radius.circular(Radii.bar),
      ),
      Paint()..color = activeColor,
    );
  }

  @override
  bool shouldRepaint(_RunningBarPainter old) =>
      old.trackColor != trackColor ||
      old.activeColor != activeColor ||
      old.progress != progress;
}

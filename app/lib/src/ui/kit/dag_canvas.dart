import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'dot.dart';
import 'running_bar.dart';
import 'surface.dart';
import 'vocabulary.dart';

/// One node in a [DagCanvas].
@immutable
class DagNodeData {
  const DagNodeData({
    required this.id,
    required this.badge,
    required this.title,
    required this.status,
    required this.layer,
    required this.index,
    required this.workerLabel,
    required this.metricLabel,
    this.selected = false,
    this.onTap,
  });

  final String id;
  final String badge;
  final String title;
  final Status status;
  final int layer;
  final int index;
  final String workerLabel;
  final String metricLabel;
  final bool selected;
  final VoidCallback? onTap;
}

/// One directed dependency edge in a [DagCanvas].
@immutable
class DagEdgeData {
  const DagEdgeData({
    required this.from,
    required this.to,
    required this.status,
  });

  final String from;
  final String to;
  final Status status;
}

/// Interactive layered dependency DAG canvas on the `canvasDot` grid
/// (factory-floor.md §5).
///
/// Never creates a horizontal [Scrollable]: fits dependency columns evenly
/// within available width at `>= Layout.narrow` and stacks vertically in
/// topological order below `Layout.narrow`.
class DagCanvas extends StatelessWidget {
  const DagCanvas({
    super.key,
    required this.nodes,
    required this.edges,
    this.empty = 'Select a work order to inspect its pipeline',
  });

  final List<DagNodeData> nodes;
  final List<DagEdgeData> edges;
  final String empty;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    if (nodes.isEmpty) {
      return Surface.flush(
        level: SurfaceLevel.bg,
        child: CustomPaint(
          painter: _DotGridPainter(color: e.canvasDot, step: Space.s20),
          child: ConstrainedBox(
            constraints: const BoxConstraints(minHeight: Layout.dagNodeHeight),
            child: Padding(
              padding: const EdgeInsets.all(Space.s16),
              child: Center(
                child: Text(
                  empty,
                  textAlign: TextAlign.center,
                  style: e.body.tint(e.muted),
                ),
              ),
            ),
          ),
        ),
      );
    }

    return Surface.flush(
      level: SurfaceLevel.bg,
      child: CustomPaint(
        painter: _DotGridPainter(color: e.canvasDot, step: Space.s20),
        child: Padding(
          padding: const EdgeInsets.all(Space.s16),
          child: LayoutBuilder(
            builder: (context, constraints) {
              if (constraints.maxWidth < Layout.narrow - Space.s32) {
                return _NarrowDag(nodes: nodes, edges: edges);
              }
              return _LayeredDag(
                nodes: nodes,
                edges: edges,
                maxWidth: constraints.maxWidth,
              );
            },
          ),
        ),
      ),
    );
  }
}

class _NarrowDag extends StatelessWidget {
  const _NarrowDag({required this.nodes, required this.edges});

  final List<DagNodeData> nodes;
  final List<DagEdgeData> edges;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final ordered = [...nodes]
      ..sort((a, b) {
        final byLayer = a.layer.compareTo(b.layer);
        return byLayer != 0 ? byLayer : a.index.compareTo(b.index);
      });
    final edgeMap = {
      for (final edge in edges) '${edge.from}->${edge.to}': edge.status,
    };

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        for (var i = 0; i < ordered.length; i++) ...[
          if (i > 0) ...[
            const SizedBox(height: Space.s4),
            Center(
              child: SizedBox(
                width: Space.s16,
                height: Space.s12,
                child: CustomPaint(
                  painter: _VerticalConnectorPainter(
                    color: _edgeColor(
                      e,
                      edgeMap['${ordered[i - 1].id}->${ordered[i].id}'] ??
                          ordered[i].status,
                    ),
                  ),
                ),
              ),
            ),
            const SizedBox(height: Space.s4),
          ],
          ConstrainedBox(
            constraints: const BoxConstraints(minHeight: Layout.dagNodeHeight),
            child: _DagNodeCard(ordered[i]),
          ),
        ],
      ],
    );
  }
}

class _LayeredDag extends StatefulWidget {
  const _LayeredDag({
    required this.nodes,
    required this.edges,
    required this.maxWidth,
  });

  final List<DagNodeData> nodes;
  final List<DagEdgeData> edges;
  final double maxWidth;

  @override
  State<_LayeredDag> createState() => _LayeredDagState();
}

class _LayeredDagState extends State<_LayeredDag>
    with SingleTickerProviderStateMixin {
  late final AnimationController _flow = AnimationController(
    vsync: this,
    duration: const Duration(milliseconds: 1200),
  );

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _sync();
  }

  @override
  void didUpdateWidget(_LayeredDag old) {
    super.didUpdateWidget(old);
    _sync();
  }

  void _sync() {
    final still = MediaQuery.maybeDisableAnimationsOf(context) ?? false;
    final hasRunning = widget.edges.any((e) => e.status == Status.running);
    if (hasRunning && !still) {
      if (!_flow.isAnimating) _flow.repeat();
    } else {
      _flow
        ..stop()
        ..value = 0;
    }
  }

  @override
  void dispose() {
    _flow.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final still = MediaQuery.maybeDisableAnimationsOf(context) ?? false;
    final columns =
        widget.nodes.map((n) => n.layer).reduce((a, b) => a > b ? a : b) + 1;
    final rows =
        widget.nodes.map((n) => n.index).reduce((a, b) => a > b ? a : b) + 1;
    final nodeHeight = MediaQuery.textScalerOf(context)
        .scale(Layout.dagNodeHeight);
    final columnWidth =
        ((widget.maxWidth - Space.s24 * (columns - 1)) / columns)
            .clamp(0.0, Layout.dagNodeWidth)
            .toDouble();
    final totalWidth = columns * columnWidth + (columns - 1) * Space.s24;
    final totalHeight = rows * nodeHeight + (rows - 1) * Space.s16;
    final places = {for (final n in widget.nodes) n.id: n};

    return Align(
      alignment: Alignment.topLeft,
      child: SizedBox(
        width: totalWidth,
        height: totalHeight,
        child: Stack(
          children: [
            Positioned.fill(
              child: AnimatedBuilder(
                animation: _flow,
                builder: (context, _) => CustomPaint(
                  painter: _ConduitPainter(
                    edges: widget.edges,
                    places: places,
                    columnWidth: columnWidth,
                    nodeHeight: nodeHeight,
                    colors: {
                      for (final s in Status.values) s: _edgeColor(e, s),
                    },
                    activeBorderColor: e.activeBorder,
                    phase: still ? 0 : _flow.value,
                  ),
                ),
              ),
            ),
            for (final node in widget.nodes)
              Positioned(
                left: node.layer * (columnWidth + Space.s24),
                top: node.index * (nodeHeight + Space.s16),
                width: columnWidth,
                height: nodeHeight,
                child: _DagNodeCard(node),
              ),
          ],
        ),
      ),
    );
  }
}

class _DagNodeCard extends StatelessWidget {
  const _DagNodeCard(this.node);

  final DagNodeData node;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Surface(
      level: SurfaceLevel.card,
      tone: node.selected ? SurfaceTone.selected : _toneOf(node.status),
      padding: const EdgeInsets.all(Space.s8),
      onTap: node.onTap,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisAlignment: MainAxisAlignment.spaceBetween,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  node.badge,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.monoSmall.tint(e.muted),
                ),
              ),
              const SizedBox(width: Space.s6),
              Dot(node.status, tooltip: '${node.badge} · ${node.status.word}'),
            ],
          ),
          Text(
            node.title,
            style: e.bodyStrong,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
          ),
          Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Expanded(
                    flex: 2,
                    child: Text(
                      node.workerLabel,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: e.monoSmall.tint(e.muted),
                    ),
                  ),
                  const SizedBox(width: Space.s6),
                  Flexible(
                    flex: 1,
                    child: Text(
                      node.metricLabel,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      textAlign: TextAlign.end,
                      style: e.monoSmall.tint(e.muted),
                    ),
                  ),
                ],
              ),
              if (node.status == Status.running) ...[
                const SizedBox(height: Space.s4),
                RunningBar(tooltip: '${node.badge} running'),
              ],
            ],
          ),
        ],
      ),
    );
  }
}

SurfaceTone _toneOf(Status status) => switch (status) {
  Status.running => SurfaceTone.active,
  Status.ready => SurfaceTone.ok,
  Status.needsYou => SurfaceTone.attention,
  Status.failed => SurfaceTone.failing,
  Status.idle => SurfaceTone.plain,
};

Color _edgeColor(Ember e, Status status) => switch (status) {
  Status.running => e.active,
  Status.ready => e.ok,
  Status.needsYou => e.warn,
  Status.failed => e.err,
  Status.idle => e.border,
};

class _DotGridPainter extends CustomPainter {
  const _DotGridPainter({required this.color, required this.step});

  final Color color;
  final double step;

  @override
  void paint(Canvas canvas, Size size) {
    final paint = Paint()
      ..color = color
      ..style = PaintingStyle.fill;
    for (var x = step / 2; x < size.width; x += step) {
      for (var y = step / 2; y < size.height; y += step) {
        canvas.drawRect(Rect.fromLTWH(x, y, Sizes.border, Sizes.border), paint);
      }
    }
  }

  @override
  bool shouldRepaint(_DotGridPainter old) =>
      old.color != color || old.step != step;
}

class _VerticalConnectorPainter extends CustomPainter {
  const _VerticalConnectorPainter({required this.color});

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final x = size.width / 2;
    final paint = Paint()
      ..color = color
      ..strokeWidth = Sizes.border
      ..style = PaintingStyle.stroke;
    canvas.drawLine(Offset(x, 0), Offset(x, size.height), paint);
    canvas.drawCircle(
      Offset(x, size.height - Space.s2),
      Space.s2,
      Paint()
        ..color = color
        ..style = PaintingStyle.fill,
    );
  }

  @override
  bool shouldRepaint(_VerticalConnectorPainter old) => old.color != color;
}

class _ConduitPainter extends CustomPainter {
  const _ConduitPainter({
    required this.edges,
    required this.places,
    required this.columnWidth,
    required this.nodeHeight,
    required this.colors,
    required this.activeBorderColor,
    required this.phase,
  });

  final List<DagEdgeData> edges;
  final Map<String, DagNodeData> places;
  final double columnWidth;
  final double nodeHeight;
  final Map<Status, Color> colors;
  final Color activeBorderColor;
  final double phase;

  @override
  void paint(Canvas canvas, Size size) {
    for (final edge in edges) {
      final from = places[edge.from];
      final to = places[edge.to];
      if (from == null || to == null) continue;
      final color = colors[edge.status]!;
      final start = Offset(
        from.layer * (columnWidth + Space.s24) + columnWidth,
        from.index * (nodeHeight + Space.s16) + nodeHeight / 2,
      );
      final end = Offset(
        to.layer * (columnWidth + Space.s24),
        to.index * (nodeHeight + Space.s16) + nodeHeight / 2,
      );
      final dx = (end.dx - start.dx) / 2;
      final path = Path()
        ..moveTo(start.dx, start.dy)
        ..cubicTo(start.dx + dx, start.dy, end.dx - dx, end.dy, end.dx, end.dy);

      if (edge.status == Status.running) {
        canvas.drawPath(
          path,
          Paint()
            ..color = activeBorderColor
            ..strokeWidth = Sizes.border
            ..style = PaintingStyle.stroke,
        );
        final dashPaint = Paint()
          ..color = color
          ..strokeWidth = Space.s2
          ..style = PaintingStyle.stroke
          ..strokeCap = StrokeCap.round;
        final step = Space.s8 + Space.s6;
        final shift = phase * step;
        for (final metric in path.computeMetrics()) {
          for (var d = shift - step; d < metric.length; d += step) {
            final dashStart = d < 0 ? 0.0 : d;
            final dashEnd = d + Space.s8 > metric.length
                ? metric.length
                : d + Space.s8;
            if (dashEnd > dashStart) {
              canvas.drawPath(
                metric.extractPath(dashStart, dashEnd),
                dashPaint,
              );
            }
          }
        }
      } else {
        canvas.drawPath(
          path,
          Paint()
            ..color = color
            ..strokeWidth = Sizes.border
            ..style = PaintingStyle.stroke,
        );
      }
      canvas.drawCircle(
        end,
        Space.s2,
        Paint()
          ..color = color
          ..style = PaintingStyle.fill,
      );
    }
  }

  @override
  bool shouldRepaint(_ConduitPainter old) =>
      old.edges != edges ||
      old.places != places ||
      old.columnWidth != columnWidth ||
      old.nodeHeight != nodeHeight ||
      old.colors != colors ||
      old.activeBorderColor != activeBorderColor ||
      old.phase != phase;
}

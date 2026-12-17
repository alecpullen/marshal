import 'dart:math' as math;

import 'package:flutter/gestures.dart';
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'dot.dart';
import 'icon_btn.dart';
import 'running_bar.dart';
import 'surface.dart';
import 'tip.dart';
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
    this.statusWord,
    this.chain = const {},
    this.selected = false,
    this.onOpen,
  });

  final String id;
  final String badge;
  final String title;
  final Status status;

  /// The column it sits in, and its row within that column. The caller lays
  /// the columns out (see `queue_graph_layout.dart`): a lower layer is
  /// further left.
  final int layer;
  final int index;

  final String workerLabel;
  final String metricLabel;

  /// The status in words beside its dot: the caller's own words ("Waiting for
  /// a lane", "Blocked"), or the status's own when null.
  final String? statusWord;

  /// The ids of this item's chain — itself, what it needs and what needs it,
  /// transitively — highlighted when it is focused or selected. Empty means
  /// the node alone.
  final Set<String> chain;

  final bool selected;

  /// Opens the item: the card's own open control, never its tap.
  final VoidCallback? onOpen;
}

/// One directed dependency edge in a [DagCanvas].
@immutable
class DagEdgeData {
  const DagEdgeData({
    required this.from,
    required this.to,
    required this.status,
    this.tracks = const [],
  });

  final String from;
  final String to;
  final Status status;

  /// The track the edge takes in each gap it crosses, from the gap after
  /// [from]'s column: one per gap between two columns, and one in the gap
  /// after the column for an edge within one column. Empty lets the canvas
  /// give each edge its own track in the order the edges are listed.
  final List<int> tracks;
}

/// Interactive layered dependency DAG canvas on the `canvasDot` grid
/// (design-system.md §5, and "A readable `DagCanvas`" in §10).
///
/// - Each node card carries its status dot, its status in words and its own
///   open control; tapping the card (or activating it from the keyboard)
///   highlights its chain and fades the rest, and tapping it again or tapping
///   the background clears it.
/// - The gap after each column is the caller's (the layout's), and each edge
///   runs on its own track in every gap it crosses.
/// - Columns never narrow below `Layout.dagNodeMinWidth`: when they do not
///   fit at that width the canvas pans horizontally inside its own frame, and
///   a chevron at the frame's edge says there is more.
/// - Below `Layout.narrow` it draws one item's chain — its needs above, the
///   item, and its dependents below — and says to pick an item when nothing
///   is selected.
class DagCanvas extends StatefulWidget {
  const DagCanvas({
    super.key,
    required this.nodes,
    required this.edges,
    this.gaps = const [],
    this.selected,
    this.onSelected,
    this.empty = 'Select a work item to inspect its pipeline',
    this.pick = 'Pick an item to see its chain',
  });

  final List<DagNodeData> nodes;
  final List<DagEdgeData> edges;

  /// The width of the gap to the right of each column, in logical pixels:
  /// `gaps[c]` separates column `c` from `c + 1`, and the last trails the last
  /// column for the edges within it. Missing entries fall back to
  /// `Space.s24`.
  final List<double> gaps;

  /// The node whose chain is highlighted (wide) or drawn (narrow), or null
  /// for none. The caller controls it with [onSelected]; without
  /// [onSelected] the canvas keeps its own.
  final String? selected;

  /// Called with the id a tap selects, or null when the selection clears.
  final ValueChanged<String?>? onSelected;

  /// What an empty graph says, and what the narrow chain says with nothing
  /// selected.
  final String empty;
  final String pick;

  @override
  State<DagCanvas> createState() => _DagCanvasState();
}

class _DagCanvasState extends State<DagCanvas> {
  String? _selected;
  String? _hovered;

  @override
  void initState() {
    super.initState();
    _selected = widget.selected;
  }

  @override
  void didUpdateWidget(DagCanvas old) {
    super.didUpdateWidget(old);
    if (old.selected != widget.selected) _selected = widget.selected;
    if (_hovered != null && !widget.nodes.any((n) => n.id == _hovered)) {
      _hovered = null;
    }
  }

  void _toggle(String id) {
    final next = _selected == id ? null : id;
    setState(() => _selected = next);
    widget.onSelected?.call(next);
  }

  void _select(String id) {
    if (_selected == id) return;
    setState(() => _selected = id);
    widget.onSelected?.call(id);
  }

  void _clear() {
    if (_selected == null) return;
    setState(() => _selected = null);
    widget.onSelected?.call(null);
  }

  void _hover(String id, bool hovered) {
    if (hovered) {
      if (_hovered == id) return;
      setState(() => _hovered = id);
    } else {
      if (_hovered != id) return;
      setState(() => _hovered = null);
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    if (widget.nodes.isEmpty) {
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
                  widget.empty,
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
              // The window's own width, the same measure the Floor's rows use
              // to decide whether tapping a row opens it or picks its chain,
              // so the narrow chain and the row's pick never disagree.
              if (MediaQuery.sizeOf(context).width < Layout.narrow) {
                return _NarrowChain(
                  nodes: widget.nodes,
                  edges: widget.edges,
                  selected: _selected,
                  pick: widget.pick,
                  onSelect: _select,
                );
              }
              return _LayeredDag(
                nodes: widget.nodes,
                edges: widget.edges,
                gaps: widget.gaps,
                maxWidth: constraints.maxWidth,
                selected: _selected,
                hovered: _hovered,
                onToggle: _toggle,
                onClear: _clear,
                onHover: _hover,
              );
            },
          ),
        ),
      ),
    );
  }
}

/// One item's chain on the narrow layout: its needs above, the item, then its
/// dependents below (factory queue page D3).
class _NarrowChain extends StatelessWidget {
  const _NarrowChain({
    required this.nodes,
    required this.edges,
    required this.selected,
    required this.pick,
    required this.onSelect,
  });

  final List<DagNodeData> nodes;
  final List<DagEdgeData> edges;
  final String? selected;
  final String pick;
  final ValueChanged<String> onSelect;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final byId = {for (final node in nodes) node.id: node};
    final chosen = selected == null ? null : byId[selected];
    if (chosen == null) {
      return ConstrainedBox(
        constraints: const BoxConstraints(minHeight: Layout.dagNodeHeight),
        child: Center(
          child: Text(
            pick,
            textAlign: TextAlign.center,
            style: e.body.tint(e.muted),
          ),
        ),
      );
    }

    final chain = {chosen.id, ...chosen.chain};
    final shown =
        [
          for (final node in nodes)
            if (chain.contains(node.id)) node,
        ]..sort((a, b) {
          final byLayer = a.layer.compareTo(b.layer);
          return byLayer != 0 ? byLayer : a.index.compareTo(b.index);
        });
    final statusOf = <String, Status>{};
    for (final edge in edges) {
      statusOf['${edge.from}>${edge.to}'] = edge.status;
      statusOf['${edge.to}>${edge.from}'] = edge.status;
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        for (var i = 0; i < shown.length; i++) ...[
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
                      statusOf['${shown[i - 1].id}>${shown[i].id}'] ??
                          shown[i].status,
                    ),
                  ),
                ),
              ),
            ),
            const SizedBox(height: Space.s4),
          ],
          ConstrainedBox(
            constraints: const BoxConstraints(minHeight: Layout.dagNodeHeight),
            child: _DagNodeCard(
              shown[i],
              focused: shown[i].id == chosen.id,
              selected: shown[i].id == chosen.id,
              onTap: () => onSelect(shown[i].id),
            ),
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
    required this.gaps,
    required this.maxWidth,
    required this.selected,
    required this.hovered,
    required this.onToggle,
    required this.onClear,
    required this.onHover,
  });

  final List<DagNodeData> nodes;
  final List<DagEdgeData> edges;
  final List<double> gaps;
  final double maxWidth;
  final String? selected;
  final String? hovered;
  final ValueChanged<String> onToggle;
  final VoidCallback onClear;
  final void Function(String id, bool hovered) onHover;

  @override
  State<_LayeredDag> createState() => _LayeredDagState();
}

class _LayeredDagState extends State<_LayeredDag>
    with SingleTickerProviderStateMixin {
  late final AnimationController _flow = AnimationController(
    vsync: this,
    duration: const Duration(milliseconds: 1200),
  );

  /// How far the frame is panned right, and how far it can pan: the graph's
  /// width less the frame's. The canvas moves the graph inside its own frame
  /// itself rather than through a scrollable, so no screen scrolls sideways
  /// (design-system.md §4): a drag, a horizontal wheel or an edge chevron pans
  /// the frame, and it is clipped at its edges.
  double _offset = 0;
  double _extent = 0;

  /// How far a chevron at the frame's edge pans: a column and a gap.
  double _page = Layout.dagNodeWidth + Space.s24;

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

  /// Pans the graph [delta] to the right inside its frame, as far as it goes.
  void _panTo(double delta) {
    final next = (_offset + delta).clamp(0.0, _extent).toDouble();
    if (next == _offset) return;
    setState(() => _offset = next);
  }

  /// A chevron at the frame's edge while there is more of the graph that way.
  Widget _panEdge(BuildContext context, {required bool right}) {
    final more = right ? _offset < _extent - 1 : _offset > 1;
    if (!more) return const SizedBox.shrink();
    return Center(
      child: IconBtn(
        right ? Glyphs.chevron_right : Glyphs.chevron_left,
        tooltip: right
            ? 'Show the columns to the right'
            : 'Show the columns to the left',
        onTap: () => _panTo(right ? _page : -_page),
      ),
    );
  }

  Widget _node(
    DagNodeData node, {
    required double left,
    required double top,
    required double width,
    required double height,
    required String? focusId,
    required Set<String>? chain,
  }) {
    final card = _DagNodeCard(
      node,
      focused: focusId == node.id,
      selected: widget.selected == node.id,
      onTap: () => widget.onToggle(node.id),
      onHover: (hovered) => widget.onHover(node.id, hovered),
    );
    return Positioned(
      left: left,
      top: top,
      width: width,
      height: height,
      child: chain != null && !chain.contains(node.id)
          ? Opacity(
              // A node outside the focused chain fades to 30%: a plain
              // opacity, not a spacing measure, so it stays out of §4's scales.
              opacity: 0.3,
              child: card,
            )
          : card,
    );
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final still = MediaQuery.maybeDisableAnimationsOf(context) ?? false;
    final places = {for (final node in widget.nodes) node.id: node};
    final columns = widget.nodes.map((n) => n.layer).reduce(math.max) + 1;
    final rows = widget.nodes.map((n) => n.index).reduce(math.max) + 1;
    final nodeHeight = MediaQuery.textScalerOf(context)
        .scale(Layout.dagNodeHeight);

    // The gaps each edge uses, and the edges using each gap: an edge within
    // one column uses the gap after that column, and one between columns uses
    // every gap between them.
    final edgeGaps = <int, List<int>>{};
    final inGap = <int, List<int>>{};
    final srcOf = <int, DagNodeData>{};
    final dstOf = <int, DagNodeData>{};
    for (final (i, edge) in widget.edges.indexed) {
      final from = places[edge.from], to = places[edge.to];
      if (from == null || to == null) continue;
      final (src, dst) =
          from.layer < to.layer ||
              (from.layer == to.layer && from.index <= to.index)
          ? (from, to)
          : (to, from);
      srcOf[i] = src;
      dstOf[i] = dst;
      final a = src.layer, b = dst.layer;
      final gapList = a == b ? [a] : [for (var g = a; g < b; g++) g];
      edgeGaps[i] = gapList;
      for (final g in gapList) {
        inGap.putIfAbsent(g, () => []).add(i);
      }
    }

    // The gap after each column: the caller's layout, or the plain gap
    // between two columns when none was given.
    final gaps = <double>[
      for (var c = 0; c < columns; c++)
        if (c < widget.gaps.length)
          widget.gaps[c]
        else if (c < columns - 1 || (inGap[c]?.isNotEmpty ?? false))
          Space.s24
        else
          0,
    ];
    final gapTotal = gaps.take(columns - 1).fold<double>(0, (a, b) => a + b);
    final columnWidth = ((widget.maxWidth - gapTotal) / columns)
        .clamp(Layout.dagNodeMinWidth, Layout.dagNodeWidth)
        .toDouble();
    final columnLeft = <double>[];
    var x = 0.0;
    for (var c = 0; c < columns; c++) {
      columnLeft.add(x);
      x += columnWidth + gaps[c];
    }
    final totalWidth = x;
    final totalHeight = rows * nodeHeight + (rows - 1) * Space.s16;
    _page = columnWidth + Space.s24;

    // How many tracks each gap carries and the track each edge takes.
    final gapTracks = <int, int>{};
    final edgeTracks = <int, List<int>>{};
    for (final MapEntry(key: i, value: gapList) in edgeGaps.entries) {
      final given = widget.edges[i].tracks;
      final list = <int>[];
      for (var j = 0; j < gapList.length; j++) {
        final gap = gapList[j];
        final track = j < given.length ? given[j] : inGap[gap]!.indexOf(i);
        list.add(track);
        if (track + 1 > (gapTracks[gap] ?? 0)) gapTracks[gap] = track + 1;
      }
      edgeTracks[i] = list;
    }
    double trackX(int gap, int track) {
      final count = gapTracks[gap] ?? 1;
      return columnLeft[gap] +
          columnWidth +
          gaps[gap] * (track + 1) / (count + 1);
    }

    // An edge spanning more than two columns crosses the columns between.
    // Give each such edge its own level across every intermediate column, so
    // two long edges never coincide there either.
    final throughIn = <int, List<int>>{};
    for (final MapEntry(key: i, value: _) in edgeGaps.entries) {
      final a = srcOf[i]!.layer, b = dstOf[i]!.layer;
      for (var c = a + 1; c < b; c++) {
        throughIn.putIfAbsent(c, () => []).add(i);
      }
    }
    double rowTop(int row) => row * (nodeHeight + Space.s16);
    final throughTrack = <int, Map<int, int>>{};
    for (final MapEntry(key: c, value: edges) in throughIn.entries) {
      edges.sort((i, j) {
        final p = srcOf[i]!, q = srcOf[j]!;
        final byFromRow = p.index.compareTo(q.index);
        if (byFromRow != 0) return byFromRow;
        final byToRow = dstOf[i]!.index.compareTo(dstOf[j]!.index);
        if (byToRow != 0) return byToRow;
        final byFrom = widget.edges[i].from.compareTo(widget.edges[j].from);
        if (byFrom != 0) return byFrom;
        final byTo = widget.edges[i].to.compareTo(widget.edges[j].to);
        if (byTo != 0) return byTo;
        return i.compareTo(j);
      });
      throughTrack[c] = {for (final (track, i) in edges.indexed) i: track};
    }
    double throughY(int column, int edge) {
      final tracks = throughTrack[column]!;
      return totalHeight * (tracks[edge]! + 1) / (tracks.length + 1);
    }

    // Where an edge meets its node: across the card's edge on its track's own
    // band, so two edges never share a port.
    double portY(DagNodeData node, int gap, int track) {
      final count = gapTracks[gap] ?? 1;
      return rowTop(node.index) + nodeHeight * (track + 1) / (count + 1);
    }

    final focusId = widget.hovered ?? widget.selected;
    final focusNode = focusId == null ? null : places[focusId];
    final chain = focusNode == null
        ? null
        : <String>{focusNode.id, ...focusNode.chain};

    final geometries = <_EdgeGeometry>[];
    for (final (i, edge) in widget.edges.indexed) {
      final src = srcOf[i], dst = dstOf[i], tracks = edgeTracks[i];
      if (src == null || dst == null || tracks == null) continue;
      final a = src.layer, b = dst.layer;
      final gapList = edgeGaps[i]!;
      final points = <Offset>[];
      final Offset end;
      if (a == b) {
        final gap = gapList.first;
        final track = tracks.first;
        final tx = trackX(gap, track);
        final right = columnLeft[a] + columnWidth;
        final y0 = portY(src, gap, track);
        final y1 = portY(dst, gap, track);
        points.addAll([
          Offset(right, y0),
          Offset(tx, y0),
          Offset(tx, y1),
          Offset(right, y1),
        ]);
        end = Offset(right, y1);
      } else {
        final count = gapList.length;
        final y0 = portY(src, gapList.first, tracks.first);
        final y1 = portY(dst, gapList.last, tracks.last);
        points.add(Offset(columnLeft[a] + columnWidth, y0));
        for (var k = 0; k < count; k++) {
          final gap = gapList[k];
          final tx = trackX(gap, tracks[k]);
          // Enter this gap's track at the source port, or at the level the
          // edge took across the column before it; leave it at the level it
          // will take across the next column, or at the target port on the
          // last gap. A long edge therefore stays on its own track in every
          // gap and its own level across every intermediate column.
          final enter = k == 0 ? y0 : throughY(a + k, i);
          final leave = k == count - 1 ? y1 : throughY(a + k + 1, i);
          points.add(Offset(tx, enter));
          points.add(Offset(tx, leave));
        }
        points.add(Offset(columnLeft[b], y1));
        end = Offset(columnLeft[b], y1);
      }
      final faded =
          chain != null && !(chain.contains(src.id) && chain.contains(dst.id));
      geometries.add(
        _EdgeGeometry(
          path: _roundedPath(points, Space.s8),
          end: end,
          status: edge.status,
          faded: faded,
        ),
      );
    }

    final content = SizedBox(
      width: totalWidth,
      height: totalHeight,
      child: Stack(
        children: [
          Positioned.fill(
            child: GestureDetector(
              behavior: HitTestBehavior.opaque,
              onTap: widget.onClear,
              child: AnimatedBuilder(
                animation: _flow,
                builder: (context, _) => CustomPaint(
                  painter: _ConduitPainter(
                    edges: geometries,
                    colors: {
                      for (final s in Status.values) s: _edgeColor(e, s),
                    },
                    faintColor: e.faint,
                    activeBorderColor: e.activeBorder,
                    phase: still ? 0 : _flow.value,
                  ),
                ),
              ),
            ),
          ),
          for (final node in widget.nodes)
            _node(
              node,
              left: columnLeft[node.layer],
              top: rowTop(node.index),
              width: columnWidth,
              height: nodeHeight,
              focusId: focusId,
              chain: chain,
            ),
        ],
      ),
    );

    if (totalWidth <= widget.maxWidth + 0.5) {
      _extent = 0;
      _offset = 0;
      return Align(alignment: Alignment.topLeft, child: content);
    }

    // The columns do not fit at their least width: the graph keeps its width
    // and the frame pans over it, clipped at its edges. A drag, a horizontal
    // wheel or an edge chevron moves it.
    final extent = totalWidth - widget.maxWidth;
    _extent = extent;
    _offset = _offset.clamp(0.0, extent).toDouble();
    return SizedBox(
      width: widget.maxWidth,
      height: totalHeight,
      child: Listener(
        onPointerSignal: (event) {
          if (event is PointerScrollEvent) _panTo(event.scrollDelta.dx);
        },
        child: GestureDetector(
          behavior: HitTestBehavior.opaque,
          onHorizontalDragUpdate: (details) => _panTo(-details.delta.dx),
          child: Stack(
            clipBehavior: Clip.hardEdge,
            children: [
              Positioned(
                left: -_offset,
                top: 0,
                width: totalWidth,
                height: totalHeight,
                child: content,
              ),
              Positioned(
                left: 0,
                top: 0,
                bottom: 0,
                child: _panEdge(context, right: false),
              ),
              Positioned(
                right: 0,
                top: 0,
                bottom: 0,
                child: _panEdge(context, right: true),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _DagNodeCard extends StatelessWidget {
  const _DagNodeCard(
    this.node, {
    required this.focused,
    required this.onTap,
    this.selected = false,
    this.onHover,
  });

  final DagNodeData node;
  final bool focused;

  /// Whether this node is the one the chain is focused on, as distinct from
  /// merely hovered: the tooltip says what a tap will do, so it keys off the
  /// selection rather than the hover highlight.
  final bool selected;
  final VoidCallback? onTap;
  final void Function(bool hovered)? onHover;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final word = node.statusWord ?? node.status.word;
    final card = Surface(
      level: SurfaceLevel.card,
      tone: node.selected || focused
          ? SurfaceTone.selected
          : _toneOf(node.status),
      padding: const EdgeInsets.all(Space.s8),
      onTap: onTap,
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
              Dot(node.status, tooltip: '${node.badge} · $word'),
              const SizedBox(width: Space.s4),
              Flexible(
                flex: 3,
                child: Text(
                  word,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.caption.tint(e.muted),
                ),
              ),
            ],
          ),
          Text(
            node.title,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: e.bodyStrong,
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
                  if (node.metricLabel.isNotEmpty) ...[
                    const SizedBox(width: Space.s6),
                    Flexible(
                      child: Text(
                        node.metricLabel,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        textAlign: TextAlign.end,
                        style: e.monoSmall.tint(e.muted),
                      ),
                    ),
                  ],
                  if (node.onOpen != null) ...[
                    const SizedBox(width: Space.s4),
                    IconBtn(
                      Glyphs.arrow_up_right,
                      tooltip: 'Open ${node.title}',
                      onTap: node.onOpen,
                    ),
                  ],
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
    final tip = Tip(
      message: selected ? 'Clear this chain' : 'Highlight its chain',
      child: card,
    );
    final hover = onHover;
    if (hover == null) return tip;
    return MouseRegion(
      onEnter: (_) => hover(true),
      onExit: (_) => hover(false),
      child: tip,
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

/// One edge's drawn route: the path, where it arrives, the status it is
/// painted in, and whether a focused chain has faded it.
class _EdgeGeometry {
  const _EdgeGeometry({
    required this.path,
    required this.end,
    required this.status,
    required this.faded,
  });

  final Path path;
  final Offset end;
  final Status status;
  final bool faded;
}

/// An orthogonal route through [points] with rounded corners of at most
/// [radius], so a line turns rather than kinks.
Path _roundedPath(List<Offset> points, double radius) {
  final pts = <Offset>[];
  for (final p in points) {
    if (pts.isEmpty || (pts.last - p).distance > 0.01) pts.add(p);
  }
  final path = Path();
  if (pts.isEmpty) return path;
  path.moveTo(pts.first.dx, pts.first.dy);
  if (pts.length < 2) return path;
  for (var i = 1; i < pts.length - 1; i++) {
    final prev = pts[i - 1], corner = pts[i], next = pts[i + 1];
    final inDir = corner - prev;
    final outDir = next - corner;
    final r = math.min(
      radius,
      math.min(inDir.distance / 2, outDir.distance / 2),
    );
    if (r <= 0.01) {
      path.lineTo(corner.dx, corner.dy);
      continue;
    }
    final before = corner - inDir / inDir.distance * r;
    final after = corner + outDir / outDir.distance * r;
    path.lineTo(before.dx, before.dy);
    path.quadraticBezierTo(corner.dx, corner.dy, after.dx, after.dy);
  }
  path.lineTo(pts.last.dx, pts.last.dy);
  return path;
}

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
    required this.colors,
    required this.faintColor,
    required this.activeBorderColor,
    required this.phase,
  });

  final List<_EdgeGeometry> edges;
  final Map<Status, Color> colors;
  final Color faintColor;
  final Color activeBorderColor;
  final double phase;

  @override
  void paint(Canvas canvas, Size size) {
    final faint = Paint()
      ..color = faintColor
      ..strokeWidth = Sizes.border
      ..style = PaintingStyle.stroke;
    for (final edge in edges) {
      if (edge.faded) {
        canvas.drawPath(edge.path, faint);
        continue;
      }
      final color = colors[edge.status]!;
      if (edge.status == Status.running) {
        canvas.drawPath(
          edge.path,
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
        for (final metric in edge.path.computeMetrics()) {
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
          edge.path,
          Paint()
            ..color = color
            ..strokeWidth = Sizes.border
            ..style = PaintingStyle.stroke,
        );
      }
      canvas.drawCircle(
        edge.end,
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
      old.colors != colors ||
      old.faintColor != faintColor ||
      old.activeBorderColor != activeBorderColor ||
      old.phase != phase;
}

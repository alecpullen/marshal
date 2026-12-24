import 'package:flutter/scheduler.dart';
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'motion.dart';

/// What a [RowMotion] is doing with its row.
enum RowMove { rest, leaving, arriving }

/// A row joining, leaving or moving between the groups of a list
/// (design-system.md §9): it fades and closes up where it was, then opens and
/// fades in where it went, so the rows around it slide rather than jump.
///
/// It stays in the tree while at rest, so a row keeps its state as it starts
/// to move, and it holds no controller until it first moves. Under Reduce
/// Motion nothing moves: the row is drawn whole until the list puts it
/// elsewhere.
class RowMotion extends StatefulWidget {
  const RowMotion({
    super.key,
    required this.move,
    required this.child,
    this.duration = Motion.emphasized,
    this.onGone,
  });

  final RowMove move;

  /// How long the move takes: [Motion.emphasized] for a row that goes from
  /// one group to another, [Motion.base] for one that is added or removed.
  final Duration duration;

  /// Called once a leaving row has closed up.
  final VoidCallback? onGone;
  final Widget child;

  @override
  State<RowMotion> createState() => _RowMotionState();
}

class _RowMotionState extends State<RowMotion>
    with SingleTickerProviderStateMixin {
  AnimationController? _shown;
  CurvedAnimation? _curve;
  bool _started = false;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (_started) return;
    _started = true;
    _play();
  }

  @override
  void didUpdateWidget(RowMotion old) {
    super.didUpdateWidget(old);
    if (old.move != widget.move) _play();
  }

  AnimationController _controller() {
    final existing = _shown;
    if (existing != null) return existing;
    final shown = AnimationController(vsync: this, value: 1)
      ..addStatusListener(_settled);
    _curve = CurvedAnimation(parent: shown, curve: Motion.curve);
    return _shown = shown;
  }

  /// Rebuilds at rest, so the clip comes off, and says a row has gone.
  void _settled(AnimationStatus status) {
    if (status.isAnimating || !mounted) return;
    setState(() {});
    if (status == AnimationStatus.dismissed) widget.onGone?.call();
  }

  void _play() {
    final duration = Motion.of(context, widget.duration);
    final still = duration == Duration.zero;
    switch (widget.move) {
      case RowMove.leaving when !still:
        _controller()
          ..duration = duration
          ..reverse(from: 1);
      case RowMove.arriving when !still:
        _controller()
          ..duration = duration
          ..forward(from: 0);
      case _:
        _shown?.value = 1;
    }
  }

  @override
  void dispose() {
    _curve?.dispose();
    _shown?.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final curve = _curve ?? kAlwaysCompleteAnimation;
    final moving = (_shown?.value ?? 1) < 1 || (_shown?.isAnimating ?? false);
    return IgnorePointer(
      ignoring: widget.move == RowMove.leaving,
      // At rest nothing is clipped, so a focus ring outside the row is whole.
      child: ClipRect(
        clipBehavior: moving ? Clip.hardEdge : Clip.none,
        child: AnimatedBuilder(
          animation: curve,
          builder: (context, child) => Align(
            alignment: Alignment.topCenter,
            heightFactor: curve.value,
            child: child,
          ),
          child: FadeTransition(
            opacity: curve,
            alwaysIncludeSemantics: true,
            child: widget.child,
          ),
        ),
      ),
    );
  }
}

/// One entry of a list [RowChanges] draws: a [MotionRow] or a [MotionGroup].
sealed class MotionItem {
  const MotionItem(this.key, {this.move = RowMove.rest});

  /// What the entry is, apart from where it is drawn. Within one group no two
  /// entries share a key.
  final Object key;

  /// A move the caller has already chosen (a merge in flight). Left at rest,
  /// [RowChanges] chooses.
  final RowMove move;
}

/// A row of a list.
class MotionRow extends MotionItem {
  const MotionRow(super.key, this.child, {this.wrap, super.move});

  final Widget child;

  /// Wraps the row while it is live, with what only one copy of it may carry:
  /// a `GlobalKey` to scroll to. A row drawn as it leaves does not have it.
  final Widget Function(Widget row)? wrap;
}

/// A heading and the rows under it, which [open] discloses.
class MotionGroup extends MotionItem {
  const MotionGroup(
    super.key, {
    required this.heading,
    required this.items,
    this.open = true,
    this.footer,
    super.move,
  });

  final Widget heading;

  /// Every row of the group, folded or not, so that folding adds and removes
  /// none.
  final List<MotionItem> items;
  final bool open;

  /// Drawn under the rows, open or closed: the space before the next group.
  final Widget? footer;
}

/// What changed in a list since it was last drawn, and so what moves
/// (design-system.md §9). A state object keeps one and passes it every row;
/// it answers with the widgets to draw, each in a [RowMotion].
///
/// A row that is new opens, and one that has gone closes up where it was. A
/// row that changed group does both. Nothing moves:
///
/// - the first time, or when the list held no row (a load);
/// - when [scope] differs: a filter, a grouping, a host answering again;
/// - while [still]: the data is stale or not read;
/// - when more than [most] rows came and went at once: the list was replaced;
/// - under Reduce Motion, where [RowMotion] holds still and a row that has
///   gone is simply not drawn.
///
/// Rows that only change order do not move.
class RowChanges {
  RowChanges({required this.onSettled});

  /// Asks the owner to draw the list again, once a row that left has gone.
  final VoidCallback onSettled;

  /// The most keys that may appear and disappear in one change and still
  /// move: two rows changing group.
  static const int most = 4;

  /// The largest group a lazy list discloses as one block. A larger one opens
  /// at once, so that its rows are still built only as they are seen.
  static const int mostDisclosed = 30;

  _Level? _last;
  Object? _scope;
  bool _wasStill = true;

  /// The widgets for [items]. [lazy] says the list builds its children as
  /// they are scrolled to, which a large group must not undo.
  List<Widget> draw(
    BuildContext context,
    List<MotionItem> items, {
    Object? scope,
    bool still = false,
    bool lazy = false,
  }) {
    final next = _Level.of(items);
    final last = _last;
    var animate =
        last != null &&
        !still &&
        !_wasStill &&
        scope == _scope &&
        Motion.of(context, Motion.base) != Duration.zero;
    if (animate) {
      final before = last.rowPaths(includeGone: false);
      final after = next.rowPaths(includeGone: false);
      final changed =
          before.difference(after).length + after.difference(before).length;
      animate = before.isNotEmpty && changed <= most;
    }
    if (animate) {
      next.follow(last!, SchedulerBinding.instance.currentFrameTimeStamp);
    }
    _last = next;
    _scope = scope;
    _wasStill = still;
    return _widgets(next, lazy);
  }

  /// [under] says an entry above these has gone, so they have gone with it.
  List<Widget> _widgets(_Level level, bool lazy, {bool under = false}) => [
    for (final node in level.nodes) ..._node(level, node, lazy, under),
  ];

  List<Widget> _node(_Level level, _Node node, bool lazy, bool under) {
    final item = node.item;
    final left = node.goneAt != null;
    final gone = left || under;
    final move = left
        ? RowMove.leaving
        : under
        ? RowMove.rest
        : item.move != RowMove.rest
        ? item.move
        : node.arrivedAt != null
        ? RowMove.arriving
        : RowMove.rest;
    Widget moving(Widget child, {Key? key}) => RowMotion(
      key: key,
      move: move,
      // A move the caller chose keeps the pace it has always had.
      duration: item.move != RowMove.rest ? Motion.emphasized : Motion.base,
      onGone: left
          ? () {
              level.nodes.remove(node);
              onSettled();
            }
          : null,
      // One shape live or gone, so the row's own state is kept as it leaves.
      child: ExcludeSemantics(
        excluding: left,
        child: ExcludeFocus(excluding: left, child: child),
      ),
    );
    switch (item) {
      case MotionRow():
        var row = item.child;
        if (!gone) row = item.wrap?.call(row) ?? row;
        return [
          moving(
            SizedBox(width: double.infinity, child: row),
            key: ValueKey(('motion-row', item.key)),
          ),
        ];
      case MotionGroup():
        final rows = _widgets(node.children!, lazy, under: gone);
        final footer = item.footer;
        // A lazy list keeps a large group's rows as its own children.
        if (lazy && rows.length > mostDisclosed) {
          return [
            moving(item.heading, key: ValueKey(('motion-head', item.key))),
            if (item.open) ...rows,
            ?footer,
          ];
        }
        return [
          moving(
            SizedBox(
              width: double.infinity,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                mainAxisSize: MainAxisSize.min,
                children: [
                  item.heading,
                  Disclose(
                    open: item.open,
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      mainAxisSize: MainAxisSize.min,
                      children: rows,
                    ),
                  ),
                  ?footer,
                ],
              ),
            ),
            key: ValueKey(('motion-group', item.key)),
          ),
        ];
    }
  }
}

/// One level of a list as it was drawn.
class _Level {
  _Level(this.nodes);

  factory _Level.of(List<MotionItem> items) =>
      _Level([for (final item in items) _Node(item)]);

  final List<_Node> nodes;

  /// Every row under this level, by the keys that lead to it, so that a row
  /// in another group is another row.
  Set<String> rowPaths({required bool includeGone, String under = ''}) => {
    for (final node in nodes)
      if (includeGone || node.goneAt == null)
        ...switch (node.item) {
          MotionRow(:final key) => {'$under/$key'},
          MotionGroup(:final key) => node.children!.rowPaths(
            includeGone: includeGone,
            under: '$under/$key',
          ),
        },
  };

  /// Marks what is new since [last], and puts back what has gone where it was.
  void follow(_Level last, Duration now) {
    // A move is remembered a little longer than it lasts, so that a second
    // draw in the middle of it does not end it.
    bool recent(Duration at) => now - at < Motion.emphasized;
    final before = {for (final node in last.nodes) node.item.key: node};
    final keys = {for (final node in nodes) node.item.key};
    for (final node in nodes) {
      final was = before[node.item.key];
      if (was == null || was.goneAt != null) {
        node.arrivedAt = now;
      } else {
        final arrived = was.arrivedAt;
        if (arrived != null && recent(arrived)) node.arrivedAt = arrived;
        final children = node.children;
        final old = was.children;
        if (children != null && old != null) children.follow(old, now);
      }
    }
    var at = 0;
    for (final node in last.nodes) {
      final key = node.item.key;
      if (keys.contains(key)) {
        at = nodes.indexWhere((each) => each.item.key == key) + 1;
        continue;
      }
      // A row the caller has already closed up is not closed up again.
      if (node.item.move == RowMove.leaving) continue;
      final gone = node.goneAt;
      if (gone != null && !recent(gone)) continue;
      nodes.insert(at, node.leaving(gone ?? now));
      at++;
    }
  }
}

class _Node {
  _Node(this.item)
    : children = switch (item) {
        MotionGroup(:final items) => _Level.of(items),
        MotionRow() => null,
      };

  _Node._(this.item, this.children, this.goneAt);

  final MotionItem item;
  final _Level? children;
  Duration? arrivedAt;
  Duration? goneAt;

  _Node leaving(Duration at) => _Node._(item, children, at);
}

/// A column that keeps its own [RowChanges]: a list drawn by a widget with no
/// state of its own to keep one in. It builds every row, so it is for a list
/// that is not lazy already.
class MotionColumn extends StatefulWidget {
  const MotionColumn({
    super.key,
    required this.items,
    this.scope,
    this.still = false,
  });

  final List<MotionItem> items;

  /// See [RowChanges.draw].
  final Object? scope;
  final bool still;

  @override
  State<MotionColumn> createState() => _MotionColumnState();
}

class _MotionColumnState extends State<MotionColumn> {
  late final _changes = RowChanges(onSettled: () => setState(() {}));

  @override
  Widget build(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    mainAxisSize: MainAxisSize.min,
    children: _changes.draw(
      context,
      widget.items,
      scope: widget.scope,
      still: widget.still,
    ),
  );
}

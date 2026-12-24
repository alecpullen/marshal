import 'package:flutter/widgets.dart';

import '../tokens.dart';

/// What a [RowMotion] is doing with its row.
enum RowMove { rest, leaving, arriving }

/// A row moving from one group of a list to another (design-system.md §9): it
/// fades and closes up where it was, then opens and fades in where it went, so
/// the rows around it slide rather than jump.
///
/// It stays in the tree while at rest, so a row keeps its state as it starts
/// to move. Under Reduce Motion nothing moves: the row is drawn whole until
/// the list puts it elsewhere.
class RowMotion extends StatefulWidget {
  const RowMotion({super.key, required this.move, required this.child});

  final RowMove move;
  final Widget child;

  @override
  State<RowMotion> createState() => _RowMotionState();
}

class _RowMotionState extends State<RowMotion>
    with SingleTickerProviderStateMixin {
  late final _shown = AnimationController(
    vsync: this,
    duration: Motion.emphasized,
    value: 1,
  );
  late final _curve = CurvedAnimation(parent: _shown, curve: Motion.curve);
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

  void _play() {
    final still = Motion.of(context, Motion.emphasized) == Duration.zero;
    switch (widget.move) {
      case RowMove.leaving when !still:
        _shown.reverse(from: 1);
      case RowMove.arriving when !still:
        _shown.forward(from: 0);
      case _:
        _shown.value = 1;
    }
  }

  @override
  void dispose() {
    _curve.dispose();
    _shown.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => IgnorePointer(
    ignoring: widget.move == RowMove.leaving,
    child: SizeTransition(
      sizeFactor: _curve,
      alignment: Alignment.topCenter,
      child: FadeTransition(
        opacity: _curve,
        alwaysIncludeSemantics: true,
        child: widget.child,
      ),
    ),
  );
}

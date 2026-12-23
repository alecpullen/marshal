import 'package:flutter/semantics.dart';
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';
import 'vocabulary.dart';

/// One action a [SwipeRow] reveals or commits (design-system.md §5, D17).
@immutable
class SwipeAction {
  const SwipeAction(
    this.label, {
    required this.onTap,
    this.status,
    this.primary = false,
    this.destructive = false,
    this.icon,
  });

  final String label;
  final VoidCallback onTap;

  /// The fill's status colour, when it is not [primary]; `muted` without one.
  final Status? status;

  /// Filled with `accent`.
  final bool primary;

  /// Whether taking it cannot be undone: a full swipe never runs it.
  final bool destructive;
  final IconData? icon;
}

/// A row that reveals up to two trailing actions on a left swipe and
/// commits its leading action on a full right swipe (design-system.md §5,
/// D17).
///
/// Each revealed action is [Sizes.swipeAction] wide and fills the row's
/// height, in its status colour with its label in `onAccent` `caption`. A
/// left swipe snaps open at 40% of the revealed width and closed below it, and
/// one past 60% of the row's width runs the primary action unless it is
/// destructive; a right swipe past 60% runs [leading]. Under Reduce Motion a
/// drag of any length opens the actions with no slide, and nothing runs.
class SwipeRow extends StatefulWidget {
  const SwipeRow({
    super.key,
    required this.child,
    this.leading,
    this.trailing = const [],
  }) : assert(trailing.length <= 2, 'A SwipeRow reveals at most two actions.');

  final Widget child;

  /// Full swipe right commits it.
  final SwipeAction? leading;

  /// At most two, revealed by a swipe left; the primary is on the outside.
  final List<SwipeAction> trailing;

  @override
  State<SwipeRow> createState() => _SwipeRowState();
}

class _SwipeRowState extends State<SwipeRow>
    with SingleTickerProviderStateMixin {
  late final AnimationController _controller = AnimationController(
    vsync: this,
    duration: Motion.base,
  )..addListener(_tick);
  Animation<double>? _slide;
  double _offset = 0;
  double _start = 0;
  double _drag = 0;
  double _width = 0;

  void _tick() {
    final slide = _slide;
    if (slide == null) return;
    setState(() => _offset = slide.value);
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _controller.duration = Motion.of(context, Motion.base);
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  void _animateTo(double target) {
    final duration = Motion.of(context, Motion.base);
    _controller.stop();
    if (duration == Duration.zero || _offset == target) {
      _slide = null;
      setState(() => _offset = target);
      return;
    }
    _slide = Tween(
      begin: _offset,
      end: target,
    ).animate(CurvedAnimation(parent: _controller, curve: Motion.curve));
    _controller
      ..duration = duration
      ..forward(from: 0);
  }

  double get _revealed => widget.trailing.length * Sizes.swipeAction;

  /// The action a full left swipe runs: the primary, which is outermost, when
  /// it can be undone. Choices with no primary are equals, so none runs.
  SwipeAction? get _committable {
    final last = widget.trailing.lastOrNull;
    return last == null || !last.primary || last.destructive ? null : last;
  }

  void _startDrag(DragStartDetails details) {
    _controller.stop();
    _slide = null;
    _start = _offset;
    _drag = 0;
  }

  void _updateDrag(DragUpdateDetails details) {
    final dx = details.delta.dx;
    _drag += dx;
    final revealed = _revealed;
    if (MediaQuery.maybeDisableAnimationsOf(context) ?? false) {
      if (dx < 0 && revealed > 0 && _offset != -revealed) {
        setState(() => _offset = -revealed);
      } else if (dx > 0 && revealed > 0 && _offset != 0) {
        setState(() => _offset = 0);
      }
      return;
    }
    if (revealed == 0) return;
    final limit = _committable == null ? revealed : _width;
    final next = (_start + _drag).clamp(-limit, 0.0);
    if (next != _offset) setState(() => _offset = next);
  }

  void _endDrag(DragEndDetails details) {
    final leading = widget.leading;
    if (leading != null && _drag > _width * 0.6 && _start == 0) {
      leading.onTap();
      _drag = 0;
      _animateTo(0);
      return;
    }
    final revealed = _revealed;
    final reduce = MediaQuery.maybeDisableAnimationsOf(context) ?? false;
    final full = _committable;
    final commit = !reduce && full != null && -_drag > _width * 0.6;
    _drag = 0;
    if (revealed == 0) return;
    if (commit) {
      full.onTap();
      _animateTo(0);
      return;
    }
    if (reduce) {
      final target = _offset < 0 ? -revealed : 0.0;
      _slide = null;
      setState(() => _offset = target);
      return;
    }
    final target = -_offset >= revealed * 0.4 ? -revealed : 0.0;
    _animateTo(target);
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final revealed = _revealed;
    final trailing = widget.trailing;
    final showActions = trailing.isNotEmpty && _offset != 0;
    final semantics = <CustomSemanticsAction, VoidCallback>{
      if (widget.leading case final leading?)
        CustomSemanticsAction(label: leading.label): leading.onTap,
      for (final action in trailing)
        CustomSemanticsAction(label: action.label): action.onTap,
    };
    return Semantics(
      customSemanticsActions: semantics,
      child: LayoutBuilder(
        builder: (context, constraints) {
          _width = constraints.maxWidth;
          return GestureDetector(
            behavior: HitTestBehavior.opaque,
            onHorizontalDragStart: _startDrag,
            onHorizontalDragUpdate: _updateDrag,
            onHorizontalDragEnd: _endDrag,
            child: ClipRect(
              child: Stack(
                children: [
                  if (showActions)
                    Positioned.fill(
                      child: Align(
                        alignment: Alignment.centerRight,
                        child: Row(
                          mainAxisSize: MainAxisSize.min,
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            for (final (index, action) in trailing.indexed)
                              // The outermost follows the finger, so a full
                              // swipe shows what it is about to run.
                              _button(
                                action,
                                e,
                                width: index == trailing.length - 1
                                    ? Sizes.swipeAction +
                                          (-_offset - revealed).clamp(
                                            0.0,
                                            double.infinity,
                                          )
                                    : Sizes.swipeAction,
                              ),
                          ],
                        ),
                      ),
                    ),
                  Transform.translate(
                    offset: Offset(
                      _offset.clamp(
                        _committable == null ? -revealed : -_width,
                        0.0,
                      ),
                      0,
                    ),
                    child: widget.child,
                  ),
                ],
              ),
            ),
          );
        },
      ),
    );
  }

  Widget _button(SwipeAction action, Ember e, {required double width}) => Press(
    onTap: () {
      _animateTo(0);
      action.onTap();
    },
    semanticLabel: action.label,
    builder: (context, state) => Container(
      width: width,
      decoration: BoxDecoration(
        color: action.primary ? e.accent : action.status?.color(e) ?? e.muted,
      ),
      alignment: Alignment.center,
      padding: const EdgeInsets.symmetric(horizontal: Space.s4),
      child: Column(
        mainAxisAlignment: MainAxisAlignment.center,
        children: [
          if (action.icon case final icon?) ...[
            Icon(icon, size: Sizes.iconRow, color: e.onAccent),
            const SizedBox(height: Space.s4),
          ],
          Text(
            action.label,
            maxLines: 3,
            overflow: TextOverflow.ellipsis,
            textAlign: TextAlign.center,
            style: e.caption.tint(e.onAccent),
          ),
        ],
      ),
    ),
  );
}

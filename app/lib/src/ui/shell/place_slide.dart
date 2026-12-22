import 'package:flutter/widgets.dart';

import '../../model/place.dart';
import '../tokens.dart';

/// The order the sidebar lists the top-level places in: the direction a switch
/// slides follows it, so Now to Work moves the page one way and Work to Now the
/// other. A place the sidebar does not list sorts after them, by kind.
int placeRank(PlaceKind kind) => switch (kind) {
  PlaceKind.now => 0,
  PlaceKind.floor => 1,
  PlaceKind.pulls => 2,
  PlaceKind.marshal => 3,
  _ => 10 + kind.index,
};

bool _listed(int rank) => rank <= placeRank(PlaceKind.marshal);

/// Slides the shell's content across when the place changes kind, and does
/// nothing when it only changes what it shows: selecting an item, opening a
/// view or a link inside a place keeps [placeKey], so nothing moves.
///
/// The page the person leaves slides out as the new one slides in, in the
/// direction the sidebar order gives. A second switch before the first has
/// finished starts from where the first one is: the page on its way in becomes
/// the one on its way out. Only the four places the sidebar lists slide among
/// themselves. [Motion.of] is zero for reduced motion, and then the
/// page changes at once.
class PlaceSlide extends StatefulWidget {
  const PlaceSlide({
    super.key,
    required this.placeKey,
    required this.rank,
    required this.child,
  });

  /// What identifies the place apart from its content: its kind.
  final Object placeKey;

  /// Where the place sits in the sidebar order ([placeRank]).
  final int rank;
  final Widget child;

  @override
  State<PlaceSlide> createState() => _PlaceSlideState();
}

class _PlaceSlideState extends State<PlaceSlide>
    with SingleTickerProviderStateMixin {
  late final AnimationController _controller = AnimationController(vsync: this)
    ..addStatusListener((status) {
      if (status == AnimationStatus.completed && _outgoing != null) {
        setState(() => _outgoing = null);
      }
    });

  Widget? _outgoing;
  Object? _outgoingKey;

  /// +1 when the new page comes from the right (a later place), -1 from the
  /// left.
  int _direction = 1;

  @override
  void didUpdateWidget(PlaceSlide old) {
    super.didUpdateWidget(old);
    if (old.placeKey == widget.placeKey) return;
    // Only the places the sidebar lists slide. A thread, a project or Settings
    // is reached from inside one of them and changes at once.
    if (!_listed(old.rank) || !_listed(widget.rank)) {
      _controller.stop();
      _outgoing = null;
      return;
    }
    final duration = Motion.of(context, Motion.base);
    if (duration == Duration.zero) {
      _controller.stop();
      _outgoing = null;
      return;
    }
    _direction = widget.rank >= old.rank ? 1 : -1;
    _outgoing = old.child;
    _outgoingKey = old.placeKey;
    _controller.duration = duration;
    _controller.forward(from: 0);
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final outgoing = _outgoing;
    if (outgoing == null) {
      return KeyedSubtree(
        key: ValueKey<Object>(widget.placeKey),
        child: widget.child,
      );
    }
    return ClipRect(
      child: AnimatedBuilder(
        animation: _controller,
        builder: (context, _) {
          final t = Motion.curve.transform(_controller.value);
          return Stack(
            fit: StackFit.expand,
            children: [
              KeyedSubtree(
                key: ValueKey<Object>(_outgoingKey!),
                child: FractionalTranslation(
                  translation: Offset(-_direction * t, 0),
                  child: IgnorePointer(
                    child: ExcludeSemantics(child: outgoing),
                  ),
                ),
              ),
              KeyedSubtree(
                key: ValueKey<Object>(widget.placeKey),
                child: FractionalTranslation(
                  translation: Offset(_direction * (1 - t), 0),
                  child: widget.child,
                ),
              ),
            ],
          );
        },
      ),
    );
  }
}

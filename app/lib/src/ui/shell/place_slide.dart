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
/// direction the sidebar order gives. A page is mounted once and keeps its
/// state until it has left: the tree has one shape at rest and while sliding.
/// A second switch before the first has finished carries on from where every
/// page is, and a switch back to a page still leaving turns it round. Only the four places the sidebar lists slide among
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

/// One page on the stage: where it was when the last switch began and where it
/// is going, as fractions of the stage's width (0 is centred, 1 is one width to
/// the right).
class _Page {
  _Page(this.key, this.rank, this.child);

  final Object key;
  final int rank;
  Widget child;
  double from = 0;
  double to = 0;
}

class _PlaceSlideState extends State<PlaceSlide>
    with SingleTickerProviderStateMixin {
  late final AnimationController _controller = AnimationController(
    vsync: this,
    value: 1,
  )..addStatusListener(_settled);

  late final List<_Page> _pages = [
    _Page(widget.placeKey, widget.rank, widget.child),
  ];

  double _at(_Page page) =>
      page.from +
      (page.to - page.from) * Motion.curve.transform(_controller.value);

  void _settled(AnimationStatus status) {
    if (status != AnimationStatus.completed) return;
    setState(() {
      _pages.removeWhere((page) => page.to != 0);
      for (final page in _pages) {
        page.from = 0;
      }
    });
  }

  @override
  void didUpdateWidget(PlaceSlide old) {
    super.didUpdateWidget(old);
    final active = _pages.firstWhere((page) => page.key == old.placeKey);
    if (old.placeKey == widget.placeKey) {
      active.child = widget.child;
      return;
    }
    final duration = Motion.of(context, Motion.base);
    // Only the places the sidebar lists slide. A thread, a project or Settings
    // is reached from inside one of them and changes at once.
    if (duration == Duration.zero ||
        !_listed(old.rank) ||
        !_listed(widget.rank)) {
      _controller.value = 1;
      _pages
        ..clear()
        ..add(_Page(widget.placeKey, widget.rank, widget.child));
      return;
    }
    final direction = widget.rank >= old.rank ? 1.0 : -1.0;
    final positions = {for (final page in _pages) page: _at(page)};
    final arriving = _pages.where((page) => page.key == widget.placeKey);
    final target = arriving.isEmpty
        ? (_Page(widget.placeKey, widget.rank, widget.child)..from = direction)
        : arriving.first;
    if (arriving.isEmpty) {
      _pages.add(target);
    } else {
      positions[target] = _at(target);
    }
    for (final page in _pages) {
      page.from = positions[page] ?? page.from;
      page.to = identical(page, target)
          ? 0
          : (widget.rank >= page.rank ? -1.0 : 1.0);
    }
    target.child = widget.child;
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
    // The page on show is drawn last, so it is above one that is leaving.
    final ordered = [
      ..._pages.where((page) => page.key != widget.placeKey),
      ..._pages.where((page) => page.key == widget.placeKey),
    ];
    return AnimatedBuilder(
      animation: _controller,
      builder: (context, _) => ClipRect(
        child: Stack(
          fit: StackFit.expand,
          children: [
            for (final page in ordered)
              KeyedSubtree(
                key: ValueKey<Object>(page.key),
                child: FractionalTranslation(
                  translation: Offset(_at(page), 0),
                  child: IgnorePointer(
                    ignoring: page.key != widget.placeKey,
                    child: ExcludeSemantics(
                      excluding: page.key != widget.placeKey,
                      child: page.key == widget.placeKey
                          ? widget.child
                          : page.child,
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

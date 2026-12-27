import 'dart:math' as math;

import 'package:flutter/rendering.dart' show ScrollDirection;
import 'package:flutter/widgets.dart';

import '../tokens.dart';

/// The transcript's scroll controller. A notch of a mouse's wheel is one jump
/// of about a hundred pixels, which Flutter applies in a single frame; this
/// glides there instead, the way a browser's own page does. A trackpad and a
/// finger report every small movement of the hand and are followed exactly.
class TranscriptScrollController extends ScrollController {
  /// How long a notch's glide lasts, or zero to move at once: for a trackpad,
  /// and for a person who asked for less motion.
  Duration glide = Duration.zero;

  @override
  ScrollPosition createScrollPosition(
    ScrollPhysics physics,
    ScrollContext context,
    ScrollPosition? oldPosition,
  ) => _TranscriptPosition(
    this,
    physics: physics,
    context: context,
    oldPosition: oldPosition,
  );
}

class _TranscriptPosition extends ScrollPositionWithSingleContext {
  _TranscriptPosition(
    this._owner, {
    required super.physics,
    required super.context,
    super.oldPosition,
  });

  final TranscriptScrollController _owner;

  /// Where the glide under way ends, so notches that come faster than it add
  /// up rather than each starting again from where the list has got to.
  double? _target;

  /// The glide [_target] belongs to: a later one must not lose its target when
  /// an earlier one is cut short.
  int _glides = 0;

  @override
  void pointerScroll(double delta) {
    final glide = _owner.glide;
    if (delta == 0 || glide == Duration.zero) {
      _target = null;
      super.pointerScroll(delta);
      return;
    }
    final target = math.min(
      math.max((_target ?? pixels) + delta, minScrollExtent),
      maxScrollExtent,
    );
    if (target == pixels) return;
    _target = target;
    final mine = ++_glides;
    updateUserScrollDirection(
      delta < 0 ? ScrollDirection.forward : ScrollDirection.reverse,
    );
    animateTo(target, duration: glide, curve: Motion.curve).whenComplete(() {
      if (mine == _glides) _target = null;
    });
  }
}

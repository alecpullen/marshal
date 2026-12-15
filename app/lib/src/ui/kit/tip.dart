import 'package:flutter/widgets.dart';

import '../tokens.dart';

/// The one tooltip (design-system.md §9). The kit's icon-only controls,
/// dots, chips with icons, bars and strips put one on themselves; a screen
/// uses this for anything else it must explain, such as the exact time
/// behind a relative one (§8).
///
/// It names the control or states the consequence, and does not repeat
/// visible text. It appears after a short hover or on a touch screen, where
/// there is no hover: a tap opens it, or a long press where [onTapOwned].
/// The bubble sits outside its target when there is room and lets pointer
/// events pass through. It closes when the mouse leaves the target or on a
/// tap elsewhere.
class Tip extends StatelessWidget {
  const Tip({
    super.key,
    required this.message,
    required this.child,
    this.onTapOwned = true,
  });

  final String message;
  final Widget child;

  /// Whether [child] already acts on a tap, so the tip must open on a long
  /// press instead and leave the tap to it.
  ///
  /// True by default, and that is the safe way round: a pressable child wins
  /// the tap against a tap-mode tooltip — the press reaches the button and the
  /// bubble never draws — so a tap-mode default would leave every control with
  /// no tip at all on a touch screen, and a tip inside a pressable row would
  /// take the row's tap instead of opening it. Most tips sit on or inside a
  /// control (`IconBtn`, `PrCard`'s buttons, a `ThreadRow`'s icon). Pass false
  /// for a target that does not act on a tap — plain text, a `Dot`, a `Chart`
  /// bar, a `TimeTrack` span without an `onTap` — which then opens its tip on
  /// the tap itself (§9).
  final bool onTapOwned;

  @override
  Widget build(BuildContext context) {
    return RawTooltip(
      semanticsTooltip: message,
      hoverDelay: const Duration(milliseconds: 500),
      dismissDelay: Duration.zero,
      ignorePointer: true,
      triggerMode: onTapOwned
          ? TooltipTriggerMode.longPress
          : TooltipTriggerMode.tap,
      animationStyle: AnimationStyle.noAnimation,
      positionDelegate: _position,
      tooltipBuilder: (context, animation) => _Bubble(message),
      child: child,
    );
  }

  static Offset _position(TooltipPositionContext context) {
    final position = positionDependentBox(
      size: context.overlaySize,
      childSize: context.tooltipSize,
      target: context.target,
      preferBelow: true,
      verticalOffset: context.targetSize.height / 2 + Space.s8,
      margin: Space.s8,
    );
    // Keep the bubble on screen even if neither side has room for the gap.
    return Offset(
      position.dx,
      position.dy
          .clamp(0.0, context.overlaySize.height - context.tooltipSize.height)
          .toDouble(),
    );
  }
}

class _Bubble extends StatelessWidget {
  const _Bubble(this.message);

  final String message;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return ConstrainedBox(
      // A tooltip is a line or two, never wider than the sidebar.
      constraints: const BoxConstraints(maxWidth: Layout.sidebar),
      child: DecoratedBox(
        decoration: BoxDecoration(
          color: e.bg,
          border: Border.all(color: e.border, width: Sizes.border),
          borderRadius: BorderRadius.circular(Radii.control),
        ),
        child: Padding(
          padding: const EdgeInsets.symmetric(
            horizontal: Space.s8,
            vertical: Space.s4,
          ),
          child: Text(message, style: e.small),
        ),
      ),
    );
  }
}

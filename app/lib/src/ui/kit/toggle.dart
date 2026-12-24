import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';
import 'tip.dart';

/// An on or off switch (design-system.md §5), for a rule that is one or the
/// other. A value that can also inherit is a `ChoiceRow`. With no [onChanged]
/// it is disabled and [tooltip] says why.
class Toggle extends StatelessWidget {
  const Toggle({
    super.key,
    required this.value,
    required this.onChanged,
    required this.tooltip,
  });

  final bool value;
  final ValueChanged<bool>? onChanged;

  /// What the switch turns on, in words.
  final String tooltip;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final onChanged = this.onChanged;
    return Tip(
      message: tooltip,
      child: Semantics(
        toggled: value,
        child: Press(
          onTap: onChanged == null ? null : () => onChanged(!value),
          radius: Radii.full,
          semanticLabel: tooltip,
          builder: (context, state) => AnimatedContainer(
            duration: Motion.of(context, Motion.fast),
            width: Space.s32 + Space.s8,
            height: Space.s24,
            padding: const EdgeInsets.all(Space.s4),
            alignment: value ? Alignment.centerRight : Alignment.centerLeft,
            decoration: BoxDecoration(
              color: value && state.enabled ? e.accent : e.border,
              borderRadius: BorderRadius.circular(Radii.full),
            ),
            child: SizedBox(
              width: Space.s16,
              height: Space.s16,
              child: DecoratedBox(
                decoration: BoxDecoration(
                  shape: BoxShape.circle,
                  color: value && state.enabled ? e.onAccent : e.muted,
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

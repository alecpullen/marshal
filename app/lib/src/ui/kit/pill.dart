import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'motion.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// A small outlined chip (design-system.md §5): a fact or a setting, never
/// an action that leaves the screen.
///
/// [Pill] is words alone. [Pill.icon] leads with an icon, and because an
/// icon needs naming (§9) its tooltip is required.
class Pill extends StatelessWidget {
  /// A chip of words, with an optional tooltip.
  const Pill(
    this.label, {
    super.key,
    this.tooltip,
    this.mono = false,
    this.status,
  }) : icon = null;

  /// A chip led by an icon, which its [tooltip] names.
  const Pill.icon(
    this.label, {
    super.key,
    required IconData this.icon,
    required String this.tooltip,
    this.mono = false,
    this.status,
  });

  final String label;
  final IconData? icon;
  final String? tooltip;

  /// Set the label in mono: for an identifier such as a branch or a model.
  final bool mono;

  /// Tints the label and its border in the status's colour (D11).
  final Status? status;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final status = this.status;
    final ink = status == null ? e.muted : status.color(e);
    final pill = Container(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s8,
        vertical: Space.s2,
      ),
      decoration: BoxDecoration(
        border: Border.all(
          color: status == null ? e.border : ink,
          width: Sizes.border,
        ),
        borderRadius: BorderRadius.circular(Radii.full),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (icon != null) ...[
            Icon(icon, size: Sizes.iconInline, color: ink),
            const SizedBox(width: Space.s4),
          ],
          Flexible(
            child: Text(
              label,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: (mono ? e.monoSmall : e.caption).tint(ink),
            ),
          ),
        ],
      ),
    );
    // A chip whose status changes fades in as what it has become.
    final shown = FadeOnChange(on: status, duration: Motion.base, child: pill);
    final tip = tooltip;
    return tip == null ? shown : Tip(message: tip, child: shown);
  }
}

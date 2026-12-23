import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';
import 'tip.dart';

/// A labelled bar for capacity and quota (design-system.md §5). The bar is
/// `muted`; [Meter.fault] draws it in `err` for a meter that reports a
/// fault, whose [value] then says what the fault is in words.
class Meter extends StatelessWidget {
  const Meter({
    super.key,
    required this.label,
    required this.value,
    required this.fraction,
    this.tooltip,
    this.onTap,
  }) : fault = false;

  const Meter.fault({
    super.key,
    required this.label,
    required this.value,
    required this.fraction,
    this.tooltip,
    this.onTap,
  }) : fault = true;

  /// What is measured: a host, the disk.
  final String label;

  /// The reading in words: "6 of 8 slots", "unreachable 4m".
  final String value;

  /// How full, from 0 to 1.
  final double fraction;

  /// The bar's tooltip; by default the fraction as a percentage.
  final String? tooltip;

  final bool fault;

  /// Opens what the meter summarises. Null draws a plain reading.
  final VoidCallback? onTap;

  /// The bar's thickness.
  static const double thickness = Space.s4;

  @override
  Widget build(BuildContext context) {
    final open = onTap;
    if (open == null) return _meter(context);
    return Press(
      onTap: open,
      semanticLabel: tooltip ?? '$label $value',
      builder: (context, state) => _meter(context),
    );
  }

  Widget _meter(BuildContext context) {
    final e = Ember.of(context);
    final share = fraction.clamp(0.0, 1.0);
    final tip = tooltip ?? '${(share * 100).round()}% used';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          children: [
            Expanded(
              child: Text(
                label,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: e.body,
              ),
            ),
            const SizedBox(width: Space.s8),
            Text(value, style: e.monoSmall.tint(fault ? e.err : e.muted)),
          ],
        ),
        const SizedBox(height: Space.s6),
        Tip(
          message: tip,
          child: Semantics(
            label: tip,
            child: _Bar(fraction: share, fault: fault),
          ),
        ),
      ],
    );
  }
}

/// A meter's bar alone.
class _Bar extends StatelessWidget {
  const _Bar({required this.fraction, required this.fault});

  final double fraction;
  final bool fault;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return ClipRRect(
      borderRadius: BorderRadius.circular(Radii.bar),
      child: SizedBox(
        height: Meter.thickness,
        width: double.infinity,
        child: Stack(
          children: [
            Positioned.fill(child: ColoredBox(color: e.border)),
            FractionallySizedBox(
              widthFactor: fraction,
              heightFactor: 1,
              child: ColoredBox(color: fault ? e.err : e.muted),
            ),
          ],
        ),
      ),
    );
  }
}

/// A meter on one line, for a bar: the icon, a short bar and the reading. The
/// whole of it opens what it summarises, and its tooltip says it in words.
class LineMeter extends StatelessWidget {
  const LineMeter({
    super.key,
    required this.icon,
    required this.value,
    required this.fraction,
    required this.tooltip,
    required this.onTap,
    this.fault = false,
  });

  final String icon;
  final String value;
  final double fraction;
  final String tooltip;
  final VoidCallback onTap;
  final bool fault;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Tip(
      message: tooltip,
      child: Press(
        onTap: onTap,
        semanticLabel: tooltip,
        builder: (context, state) => SizedBox(
          height: Sizes.control,
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(icon, style: e.small.tint(e.muted)),
              const SizedBox(width: Space.s6),
              SizedBox(
                width: Space.s32,
                child: _Bar(fraction: fraction.clamp(0.0, 1.0), fault: fault),
              ),
              const SizedBox(width: Space.s6),
              Text(value, style: e.monoSmall.tint(fault ? e.err : e.muted)),
            ],
          ),
        ),
      ),
    );
  }
}

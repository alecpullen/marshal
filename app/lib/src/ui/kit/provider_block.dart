import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'vocabulary.dart';

/// One plan window of a provider: its name, how full it is from 0 to 1, and —
/// when it is nearly or wholly full — the status that says so.
@immutable
class ProviderBar {
  const ProviderBar({required this.label, required this.fraction, this.tone});

  final String label;
  final double fraction;
  final Status? tone;
}

/// What a [ProviderBlock] draws of one provider.
@immutable
class ProviderReading {
  const ProviderReading({
    required this.name,
    this.tag = '',
    this.bars = const [],
    this.lanesBusy = 0,
    this.lanes = 0,
    this.notes = const [],
    this.problem,
  });

  final String name;

  /// What stands at the name's right: "3 working", or the plan's name.
  final String tag;

  final List<ProviderBar> bars;

  /// The full-speed lanes of a provider with no quota; 0 draws none.
  final int lanes;
  final int lanesBusy;

  /// Quiet lines under the bars: when the windows reset, a balance.
  final List<String> notes;

  /// Why the newest read failed, beside the last good reading.
  final String? problem;
}

/// One provider's plan in the *Inference* panel and page (design-system.md
/// §5): its name, a line for each window or for its lanes, and when it resets.
class ProviderBlock extends StatelessWidget {
  const ProviderBlock(this.reading, {super.key});

  final ProviderReading reading;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final problem = reading.problem;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Row(
          crossAxisAlignment: CrossAxisAlignment.baseline,
          textBaseline: TextBaseline.alphabetic,
          children: [
            Expanded(
              child: Text(
                reading.name,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: e.title,
              ),
            ),
            if (reading.tag.isNotEmpty) ...[
              const SizedBox(width: Space.s8),
              ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: Space.s32 * 5),
                child: Text(
                  reading.tag,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.small.tint(e.muted),
                ),
              ),
            ],
          ],
        ),
        for (final bar in reading.bars) ...[
          const SizedBox(height: Space.s8),
          _line(
            context,
            bar.label,
            _Track(
              fraction: bar.fraction,
              colour: bar.tone?.color(e) ?? e.muted,
            ),
            '${(bar.fraction.clamp(0.0, 1.0) * 100).round()}%',
          ),
        ],
        if (reading.lanes > 0) ...[
          const SizedBox(height: Space.s8),
          _line(
            context,
            'Lanes',
            _Lanes(busy: reading.lanesBusy, total: reading.lanes),
            '${reading.lanesBusy.clamp(0, reading.lanes)}/${reading.lanes}',
          ),
        ],
        for (final note in reading.notes) ...[
          const SizedBox(height: Space.s8),
          Text(note, style: e.small.tint(e.faint)),
        ],
        if (problem != null && problem.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text('The last read failed: $problem', style: e.small.tint(e.err)),
        ],
      ],
    );
  }

  Widget _line(BuildContext context, String label, Widget mid, String value) {
    final e = Ember.of(context);
    final scaler = MediaQuery.textScalerOf(context);
    return Semantics(
      label: '${reading.name}, $label $value',
      excludeSemantics: true,
      child: Row(
        children: [
          SizedBox(
            width: scaler.scale(Space.s32 * 3),
            child: Text(
              label,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: e.small.tint(e.muted),
            ),
          ),
          const SizedBox(width: Space.s8),
          Expanded(child: mid),
          const SizedBox(width: Space.s8),
          SizedBox(
            width: scaler.scale(Space.s32 + Space.s12),
            child: Text(
              value,
              textAlign: TextAlign.end,
              maxLines: 1,
              style: e.monoSmall.tint(e.muted),
            ),
          ),
        ],
      ),
    );
  }
}

class _Track extends StatelessWidget {
  const _Track({required this.fraction, required this.colour});

  final double fraction;
  final Color colour;

  @override
  Widget build(BuildContext context) => ClipRRect(
    borderRadius: BorderRadius.circular(Radii.bar),
    child: SizedBox(
      height: Space.s4,
      child: Stack(
        children: [
          Positioned.fill(child: ColoredBox(color: Ember.of(context).border)),
          FractionallySizedBox(
            widthFactor: fraction.clamp(0.0, 1.0),
            heightFactor: 1,
            child: ColoredBox(color: colour),
          ),
        ],
      ),
    ),
  );
}

/// One chip for each full-speed lane: the busy ones `active`.
class _Lanes extends StatelessWidget {
  const _Lanes({required this.busy, required this.total});

  final int busy;
  final int total;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Wrap(
      spacing: Space.s4,
      runSpacing: Space.s4,
      children: [
        for (var i = 0; i < total; i++)
          ClipRRect(
            borderRadius: BorderRadius.circular(Radii.full),
            child: SizedBox(
              width: Space.s20,
              height: Space.s6,
              child: ColoredBox(color: i < busy ? e.active : e.border),
            ),
          ),
      ],
    );
  }
}

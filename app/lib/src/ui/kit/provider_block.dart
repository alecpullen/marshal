import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'btn.dart';
import 'cut_text.dart';
import 'press.dart';
import 'share_week.dart';
import 'state_message.dart';
import 'vocabulary.dart';

/// One plan window of a provider: its name, how full it is from 0 to 1, and —
/// when it is nearly or wholly full — the status that says so.
@immutable
class ProviderBar {
  const ProviderBar({
    required this.label,
    required this.fraction,
    this.tone,
    this.value,
    this.mark,
  });

  final String label;
  final double fraction;
  final Status? tone;

  /// What stands at the right in place of the percentage: "15/30%".
  final String? value;

  /// Where on the bar a small upright mark stands, from 0 to 1; null draws
  /// none.
  final double? mark;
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
    this.days = const [],
    this.notes = const [],
    this.warnNote = false,
    this.actions = const [],
    this.failure,
    this.problem,
  });

  final String name;

  /// What stands at the name's right: "3 working", or the plan's name.
  final String tag;

  final List<ProviderBar> bars;

  /// The full-speed lanes of a provider with no quota; 0 draws none.
  final int lanes;
  final int lanesBusy;

  /// The plan's days, drawn when the block is given room for them.
  final List<ShareDay> days;

  /// Quiet lines under the bars: when the windows reset, a balance.
  final List<String> notes;

  /// Whether the first note is drawn in `warn`.
  final bool warnNote;

  /// What can be done about today's share, under the notes. The first is a
  /// plain button and the rest are quiet.
  final List<StateAction> actions;

  /// Why the last choice about today's share was refused, in `err` under the
  /// actions.
  final String? failure;

  /// Why the newest read failed, beside the last good reading.
  final String? problem;
}

/// One provider's plan in the *Inference* panel and page (design-system.md
/// §5): its name, a line for each window or for its lanes, and when it resets.
class ProviderBlock extends StatelessWidget {
  const ProviderBlock(this.reading, {super.key, this.showDays = false});

  final ProviderReading reading;

  /// Whether to draw [ProviderReading.days].
  final bool showDays;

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
            Expanded(child: CutText(reading.name, maxLines: 1, style: e.title)),
            if (reading.tag.isNotEmpty) ...[
              const SizedBox(width: Space.s8),
              ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: Space.s32 * 5),
                child: CutText(
                  reading.tag,
                  maxLines: 1,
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
              mark: bar.mark,
            ),
            bar.value ?? '${(bar.fraction.clamp(0.0, 1.0) * 100).round()}%',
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
        if (showDays && reading.days.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          ShareWeek(days: reading.days),
        ],
        for (final (i, note) in reading.notes.indexed) ...[
          const SizedBox(height: Space.s8),
          Text(
            note,
            style: e.small.tint(reading.warnNote && i == 0 ? e.warn : e.faint),
          ),
        ],
        if (reading.actions.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              for (final (i, action) in reading.actions.indexed)
                i == 0
                    ? Btn(
                        action.label,
                        onTap: action.enabled ? action.onTap : null,
                        reason: action.enabled ? null : 'Sending\u2026',
                      )
                    : _QuietAction(action),
            ],
          ),
        ],
        if (reading.failure case final failure? when failure.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text(failure, style: e.small.tint(e.err)),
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
            child: CutText(label, maxLines: 1, style: e.small.tint(e.muted)),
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

/// A quiet action: the muted words alone, with a hover fill, like the quiet
/// way out of a card.
class _QuietAction extends StatelessWidget {
  const _QuietAction(this.action);

  final StateAction action;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Press(
      onTap: action.enabled ? action.onTap : null,
      builder: (context, state) => Container(
        constraints: const BoxConstraints(minHeight: Sizes.control),
        padding: const EdgeInsets.symmetric(horizontal: Space.s12),
        decoration: BoxDecoration(
          color: state.hovered ? e.hover : null,
          borderRadius: BorderRadius.circular(Radii.control),
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Flexible(
              child: Text(
                action.label,
                style: e.body.tint(action.enabled ? e.muted : e.faint),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _Track extends StatelessWidget {
  const _Track({required this.fraction, required this.colour, this.mark});

  final double fraction;
  final Color colour;
  final double? mark;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final at = mark;
    return ClipRRect(
      borderRadius: BorderRadius.circular(Radii.bar),
      child: SizedBox(
        height: Space.s4,
        child: Stack(
          children: [
            Positioned.fill(child: ColoredBox(color: e.border)),
            FractionallySizedBox(
              widthFactor: fraction.clamp(0.0, 1.0),
              heightFactor: 1,
              child: ColoredBox(color: colour),
            ),
            if (at != null)
              Align(
                alignment: Alignment(at.clamp(0.0, 1.0) * 2 - 1, 0),
                child: SizedBox(
                  width: Space.s2,
                  height: Space.s4,
                  child: ColoredBox(color: e.fg),
                ),
              ),
          ],
        ),
      ),
    );
  }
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

import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'hairline.dart';
import 'label.dart';
import 'vocabulary.dart';

/// Where one step of a plan's checklist stands: done (`ok`), stopped (`err`)
/// or pending (`faint`).
enum PlanStepState { done, stopped, pending }

/// One plan step as the checklist draws it: its title, where it stands and,
/// when the bridge reports one, its duration.
@immutable
class PlanStep {
  const PlanStep(
    this.title, {
    this.state = PlanStepState.pending,
    this.duration,
  });

  final String title;
  final PlanStepState state;

  /// How long the step took, already in words: "8m". Null draws no duration.
  final String? duration;
}

/// A work item's plan as a checklist (design-system.md §5, D11): a `label`
/// "Plan" with "N of M done" in `muted`, then one row per step — a glyph
/// (`ok` done, `err` stopped, `faint` pending), the step in `body` (`muted`
/// when pending) and its duration in mono, right-aligned.
///
/// Hairlines separate the rows and each row is `Sizes.row` + `Space.s8` tall.
class PlanChecklist extends StatelessWidget {
  const PlanChecklist({super.key, required this.steps, this.label = 'Plan'});

  final List<PlanStep> steps;

  /// The heading's word: "Plan".
  final String label;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final done = steps.where((step) => step.state == PlanStepState.done).length;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Text(label, style: e.label.tint(e.muted)),
            const SizedBox(width: Space.s8),
            Text(
              '$done of ${steps.length} done',
              style: e.small.tint(e.muted),
            ),
          ],
        ),
        const SizedBox(height: Space.s4),
        for (final (index, step) in steps.indexed) ...[
          if (index > 0) const Hairline(),
          _StepRow(step),
        ],
      ],
    );
  }
}

class _StepRow extends StatelessWidget {
  const _StepRow(this.step);

  final PlanStep step;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final pending = step.state == PlanStepState.pending;
    final (glyph, ink) = switch (step.state) {
      PlanStepState.done => (Glyphs.checkmark, e.ok),
      PlanStepState.stopped => (Glyphs.xmark, e.err),
      PlanStepState.pending => (Glyphs.circle, e.faint),
    };
    final duration = step.duration;
    return SizedBox(
      height: Sizes.row + Space.s8,
      child: Row(
        children: [
          SizedBox(
            width: Space.s16,
            child: Align(
              alignment: Alignment.centerLeft,
              child: Icon(glyph, size: Sizes.iconInline, color: ink),
            ),
          ),
          Expanded(
            child: Text(
              step.title,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: pending ? e.body.tint(e.muted) : e.body,
            ),
          ),
          if (duration != null) ...[
            const SizedBox(width: Space.s12),
            Text(duration, style: e.mono.tint(e.muted)),
          ],
        ],
      ),
    );
  }
}

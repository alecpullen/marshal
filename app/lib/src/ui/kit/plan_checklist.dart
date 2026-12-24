import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'hairline.dart';
import 'press.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// Where one step of a plan's checklist stands: done (`ok`), being done
/// (`active`), stopped (`err`), left for later or not confirmed (`warn`), or
/// pending (`faint`).
enum PlanStepState { done, doing, stopped, left, unconfirmed, pending }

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

/// The words a step's state needs beside its glyph, or null where the glyph
/// and the row say enough.
String? planStepWords(PlanStepState state) => switch (state) {
  PlanStepState.left => 'left',
  PlanStepState.unconfirmed => 'not confirmed',
  _ => null,
};

/// A work item's plan as a checklist (design-system.md §5, D11): a `label`
/// "Plan" with "N of M done" in `muted`, then one row per step — a glyph,
/// the step in `body` (`muted` when pending) and, at the right, what its state
/// needs saying ("left", "not confirmed") and its duration in mono.
///
/// Hairlines separate the rows and each row is at least `Sizes.row` +
/// `Space.s8` tall. With [fold], a plan whose steps are all done is one row,
/// "All N steps done" with [total], that opens and closes the steps.
class PlanChecklist extends StatefulWidget {
  const PlanChecklist({
    super.key,
    required this.steps,
    this.label = 'Plan',
    this.fold = false,
    this.total,
  });

  final List<PlanStep> steps;

  /// The heading's word: "Plan".
  final String label;

  /// Whether a finished plan folds into one line.
  final bool fold;

  /// How long the whole plan took, in words, for the folded line.
  final String? total;

  @override
  State<PlanChecklist> createState() => _PlanChecklistState();
}

class _PlanChecklistState extends State<PlanChecklist> {
  bool _open = false;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final steps = widget.steps;
    final done = steps.where((step) => step.state == PlanStepState.done).length;
    final folds = widget.fold && steps.isNotEmpty && done == steps.length;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Text(widget.label, style: e.label.tint(e.muted)),
            if (!folds) ...[
              const SizedBox(width: Space.s8),
              Text(
                '$done of ${steps.length} done',
                style: e.small.tint(e.muted),
              ),
            ],
          ],
        ),
        const SizedBox(height: Space.s4),
        if (folds) ...[
          Tip(
            message: _open ? 'Hide the steps' : 'Show the steps',
            child: Press(
              onTap: () => setState(() => _open = !_open),
              ringInside: true,
              builder: (context, state) => Container(
                color: state.hovered ? e.hover : null,
                child: _StepRow(
                  PlanStep(
                    steps.length == 1
                        ? 'The 1 step is done'
                        : 'All ${steps.length} steps done',
                    state: PlanStepState.done,
                    duration: widget.total,
                  ),
                  chevron: _open ? Glyphs.chevron_up : Glyphs.chevron_down,
                ),
              ),
            ),
          ),
          if (_open) const Hairline(),
        ],
        if (!folds || _open)
          for (final (index, step) in steps.indexed) ...[
            if (index > 0) const Hairline(),
            _StepRow(step),
          ],
      ],
    );
  }
}

class _StepRow extends StatelessWidget {
  const _StepRow(this.step, {this.chevron});

  final PlanStep step;
  final IconData? chevron;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final pending = step.state == PlanStepState.pending;
    final (glyph, ink, word) = switch (step.state) {
      PlanStepState.done => (Glyphs.checkmark_circle, e.ok, 'Done'),
      PlanStepState.doing => (
        Glyphs.circle_righthalf_fill,
        e.active,
        'Being done',
      ),
      PlanStepState.stopped => (Glyphs.xmark_circle, e.err, 'Stopped'),
      PlanStepState.left => (Glyphs.minus_circle, e.warn, 'Left'),
      PlanStepState.unconfirmed => (
        Glyphs.question_circle,
        e.warn,
        'Not confirmed',
      ),
      PlanStepState.pending => (Glyphs.circle, e.faint, 'Not started'),
    };
    final said = planStepWords(step.state);
    final duration = step.duration;
    final chevron = this.chevron;
    return ConstrainedBox(
      constraints: const BoxConstraints(minHeight: Sizes.row + Space.s8),
      child: Padding(
        padding: const EdgeInsets.symmetric(vertical: Space.s6),
        child: Row(
          children: [
            SizedBox(
              width: Space.s16,
              child: Align(
                alignment: Alignment.centerLeft,
                child: Tip(
                  message: word,
                  child: Icon(
                    glyph,
                    size: Sizes.iconRow,
                    color: ink,
                    semanticLabel: word,
                  ),
                ),
              ),
            ),
            const SizedBox(width: Space.s8),
            Expanded(
              child: Text(
                step.title,
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
                style: pending ? e.body.tint(e.muted) : e.body,
              ),
            ),
            if (said != null) ...[
              const SizedBox(width: Space.s12),
              Text(said, style: e.small.tint(e.warn)),
            ],
            if (duration != null) ...[
              const SizedBox(width: Space.s12),
              Text(duration, style: e.monoSmall.tint(e.muted)),
            ],
            if (chevron != null) ...[
              const SizedBox(width: Space.s8),
              Icon(chevron, size: Sizes.iconInline, color: e.muted),
            ],
          ],
        ),
      ),
    );
  }
}

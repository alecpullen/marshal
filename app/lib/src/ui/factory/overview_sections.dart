/// The Overview's own sections (work-item-overview O1–O6): the goal, the one
/// thing happening now, what changed, the plan, the rounds and the workers.
/// Every sentence is the daemon's; what its answer leaves out is left out
/// (O12).
library;

import '../../model/age.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/item_overview_store.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../kit/kit.dart';

/// [text] with its Markdown code marks taken out, for a line that draws plain
/// words only.
String withoutCodeMarks(String text) => text.replaceAll('`', '');

/// What the plan is for (O1).
class OverviewGoal extends StatelessWidget {
  const OverviewGoal(this.goal, {super.key});

  final String goal;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Align(
      alignment: Alignment.centerLeft,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: Layout.reading),
        child: Text.rich(
          TextSpan(children: emphasis(goal, e.reading, code: e.mono)),
        ),
      ),
    );
  }
}

/// The one thing happening now (O2): a sentence, a line of detail and how
/// long. A ready item's box says so, in the ready border.
class NowBox extends StatelessWidget {
  const NowBox({super.key, required this.happening, required this.now});

  final FactoryOverviewNow happening;

  /// What the time it began is measured against.
  final DateTime now;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final ready = happening.kind == 'ready';
    final since = overviewTime(happening.since);
    final detail = happening.detail?.trim() ?? '';
    final age = since == null ? null : durationWords(now.difference(since));
    final waits = ready || happening.kind == 'person';
    return Surface(
      tone: ready ? SurfaceTone.ok : SurfaceTone.plain,
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s16,
        vertical: Space.s12,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  ready ? 'Ready for you' : 'Now',
                  style: e.label.tint(e.muted),
                ),
              ),
              if (age != null)
                Tip(
                  // The exact time the wait began (design-system.md §8, T6).
                  message: exactTimeLabel(since!),
                  child: Text(
                    waits ? 'waiting $age' : age,
                    style: e.monoSmall.tint(e.muted),
                  ),
                ),
            ],
          ),
          const SizedBox(height: Space.s4),
          Text(happening.title, style: e.title),
          if (detail.isNotEmpty) ...[
            const SizedBox(height: Space.s4),
            Text(detail, style: e.small.tint(e.muted)),
          ],
        ],
      ),
    );
  }
}

/// What changed, in the worker's words, and the report it came from (O3).
class OverviewChanged extends StatelessWidget {
  const OverviewChanged(this.changed, {super.key});

  final FactoryOverviewChanged changed;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const Label('What changed'),
        const SizedBox(height: Space.s6),
        Narration(text: changed.text),
        if (changed.round > 0) ...[
          Text(
            'From the implementer\u2019s report, round ${changed.round}',
            style: e.small.tint(e.muted),
          ),
        ],
      ],
    );
  }
}

/// The plan's steps as the checklist draws them (O4).
class OverviewPlan extends StatelessWidget {
  const OverviewPlan(this.steps, {super.key});

  final List<FactoryOverviewStep> steps;

  @override
  Widget build(BuildContext context) {
    final total = steps.fold<int>(0, (sum, step) => sum + (step.seconds ?? 0));
    return PlanChecklist(
      fold: true,
      total: total > 0 ? durationWords(Duration(seconds: total)) : null,
      steps: [
        for (final step in steps)
          PlanStep(
            step.title,
            state: switch (step.state) {
              'done' => PlanStepState.done,
              'doing' => PlanStepState.doing,
              'left' => PlanStepState.left,
              'unconfirmed' => PlanStepState.unconfirmed,
              _ => PlanStepState.pending,
            },
            duration: _stepTime(step),
          ),
      ],
    );
  }

  static String? _stepTime(FactoryOverviewStep step) {
    final seconds = step.seconds ?? 0;
    if (seconds <= 0) return null;
    final words = durationWords(Duration(seconds: seconds));
    return step.state == 'doing' ? '$words so far' : words;
  }
}

/// A span in the rounds' words: "under 1m" rather than "<1m".
String _spanWords(int seconds) =>
    seconds < 60 ? 'under 1m' : durationWords(Duration(seconds: seconds));

/// The time a round's work took: build, checks and review. Waiting on a
/// person is not work, and is named apart.
int roundWorkSeconds(FactoryOverviewRound round) =>
    round.buildSeconds + round.checksSeconds + round.reviewSeconds;

/// The rounds, newest first as the daemon sends them (O5).
class OverviewRounds extends StatelessWidget {
  const OverviewRounds(this.rounds, {super.key});

  final List<FactoryOverviewRound> rounds;

  @override
  Widget build(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      const Label('Rounds'),
      const SizedBox(height: Space.s8),
      for (final (index, round) in rounds.indexed) ...[
        if (index > 0) ...[
          const SizedBox(height: Space.s8),
          const Hairline(),
          const SizedBox(height: Space.s8),
        ],
        _round(context, round),
      ],
    ],
  );

  Widget _round(BuildContext context, FactoryOverviewRound round) {
    final e = Ember.of(context);
    final running = overviewTime(round.endedAt) == null;
    final total = roundWorkSeconds(round);
    final phases = [
      (Phase.build, 'Build', 'build', round.buildSeconds),
      (Phase.checks, 'Checks', 'checks', round.checksSeconds),
      (Phase.review, 'Review', 'review', round.reviewSeconds),
    ];
    final words = [
      for (final (_, name, wire, seconds) in phases)
        if (seconds > 0 || (running && round.phase == wire))
          '$name ${_spanWords(seconds)}',
    ].join(' \u00B7 ');
    final line = round.line?.trim() ?? '';
    return Column(
      key: ValueKey('overview-round-${round.number}'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Expanded(child: Text('Round ${round.number}', style: e.bodyStrong)),
            if (total > 0)
              Text(
                '${_spanWords(total)}${running ? ' so far' : ''}',
                style: e.monoSmall.tint(e.muted),
              ),
          ],
        ),
        if (words.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          PhaseBar(
            tooltip: words,
            open: running && round.phase != 'review',
            spans: [
              for (final (phase, _, wire, seconds) in phases)
                PhaseSpan(
                  phase,
                  seconds,
                  running: running && round.phase == wire,
                ),
            ],
          ),
          const SizedBox(height: Space.s6),
          Text(words, style: e.small.tint(e.muted)),
        ],
        if (round.personSeconds > 0) ...[
          const SizedBox(height: Space.s2),
          Text(
            'Waiting on a person ${_spanWords(round.personSeconds)}',
            style: e.small.tint(e.warn),
          ),
        ],
        if (line.isNotEmpty) ...[
          const SizedBox(height: Space.s4),
          Text(line, style: e.body),
        ],
      ],
    );
  }
}

/// The workers, newest first as the daemon sends them (O6).
class OverviewWorkers extends StatelessWidget {
  const OverviewWorkers(this.workers, {super.key, this.openOf});

  final List<FactoryOverviewWorker> workers;

  /// What opens a worker's transcript, or null where it cannot be opened.
  final VoidCallback? Function(FactoryOverviewWorker worker)? openOf;

  @override
  Widget build(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      const Label('Workers'),
      const SizedBox(height: Space.s4),
      for (final (index, worker) in workers.indexed) ...[
        if (index > 0) const Hairline(),
        WorkerLine(
          key: ValueKey('overview-worker-${worker.agentID}'),
          name: _name(worker),
          line: worker.line,
          // One that waits is still on the work; only a finished one is idle.
          status: worker.state == 'finished' ? Status.idle : Status.running,
          statusWord: switch (worker.state) {
            'working' => 'Working',
            'waiting' => 'Waiting',
            _ => 'Finished',
          },
          time: worker.seconds > 0 ? _spanWords(worker.seconds) : null,
          onTap: openOf?.call(worker),
        ),
      ],
    ],
  );

  /// "Implementer", "Reviewer, round 2": an implementer's line already names
  /// its round.
  static String _name(FactoryOverviewWorker worker) {
    final role = worker.role.trim();
    final word = role.isEmpty
        ? 'Worker'
        : '${role[0].toUpperCase()}${role.substring(1)}';
    final round = worker.round ?? 0;
    return role == 'implementer' || round <= 0 ? word : '$word, round $round';
  }
}

/// The Review part (skip the review when everything passes): one switch, what
/// it asks for, the plan's own commands when the factory will run them, and
/// what happened at the newest round. A refusal is shown here in the daemon's
/// words and the switch goes back.
class OverviewReview extends StatefulWidget {
  const OverviewReview({
    super.key,
    required this.review,
    this.onChanged,
    this.busy = false,
    this.onSendingChanged,
  });

  final FactoryOverviewReview review;
  final Future<void> Function(bool skipIfClean)? onChanged;

  /// Whether a change to the same choice is already being sent, from this
  /// switch or the other place the page draws it, so it cannot be sent twice.
  final bool busy;
  final ValueChanged<bool>? onSendingChanged;

  @override
  State<OverviewReview> createState() => _OverviewReviewState();
}

class _OverviewReviewState extends State<OverviewReview> {
  bool _sending = false;
  bool? _pending;
  String? _error;

  @override
  void didUpdateWidget(OverviewReview oldWidget) {
    super.didUpdateWidget(oldWidget);
    // The switch shows the choice it sent until the daemon's answer arrives;
    // a refused change already put it back.
    if (_pending != null && widget.review.skipIfClean == _pending) {
      _pending = null;
    }
  }

  Future<void> _toggle(bool value) async {
    final onChanged = widget.onChanged;
    if (onChanged == null || _sending || widget.busy) return;
    setState(() {
      _sending = true;
      _pending = value;
      _error = null;
    });
    widget.onSendingChanged?.call(true);
    try {
      await onChanged(value);
    } catch (error) {
      if (mounted) {
        setState(() {
          _pending = null;
          _error = describeFailure(error);
        });
      }
    } finally {
      widget.onSendingChanged?.call(false);
      if (mounted) setState(() => _sending = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final review = widget.review;
    final canChange = review.canChange;
    final enabled =
        canChange && widget.onChanged != null && !_sending && !widget.busy;
    final commands = review.commands ?? const <String>[];
    final unrunnable = review.unrunnable ?? const <String>[];
    final line = review.line?.trim() ?? '';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const Label('Review'),
        const SizedBox(height: Space.s8),
        Row(
          children: [
            Expanded(
              child: Text(
                'Skip the review if everything passes',
                style: e.body,
              ),
            ),
            const SizedBox(width: Space.s8),
            Toggle(
              value: _pending ?? review.skipIfClean,
              onChanged: enabled ? _toggle : null,
              tooltip: canChange
                  ? 'Skip the review if everything passes'
                  : 'This cannot change once the item is ready.',
            ),
          ],
        ),
        if (!canChange) ...[
          const SizedBox(height: Space.s4),
          Text(
            'This cannot change once the item is ready.',
            style: e.small.tint(e.muted),
          ),
        ],
        const SizedBox(height: Space.s6),
        Text(
          'Every step done, only files named in the plan changed, nothing left '
          'out, and the checks pass. Otherwise it is reviewed as usual.',
          style: e.small.tint(e.muted),
        ),
        if (review.suggested ?? false) ...[
          const SizedBox(height: Space.s6),
          Text('The plan suggests this.', style: e.small.tint(e.muted)),
        ],
        if (commands.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text('The factory will run:', style: e.small.tint(e.muted)),
          for (final command in commands)
            Padding(
              padding: const EdgeInsets.only(top: Space.s4),
              child: Text(command, style: e.mono),
            ),
        ],
        if (unrunnable.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text(
            'These cannot run by themselves, so it would be reviewed:',
            style: e.small.tint(e.muted),
          ),
          for (final command in unrunnable)
            Padding(
              padding: const EdgeInsets.only(top: Space.s4),
              child: Text(command, style: e.mono),
            ),
        ],
        if (line.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text(line, style: e.body),
        ],
        if (_error != null) ...[
          const SizedBox(height: Space.s8),
          Text(_error!, style: e.small.tint(e.err)),
        ],
      ],
    );
  }
}

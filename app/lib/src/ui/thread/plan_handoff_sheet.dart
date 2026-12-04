import 'dart:async';

import '../../model/handoff_model.dart';
import '../../model/plan_handoff_model.dart';
import '../../model/plan_snapshot.dart';
import '../factory/handoff_sheet.dart';
import '../kit/kit.dart';

/// Opens the handoff review a plan was frozen for: the review model, built from
/// what the capture froze. The caller builds it because what a review inherits
/// is the project's settings, which only the host that owns them reads.
typedef PlanReview = Future<HandoffModel> Function(PlanSnapshot snapshot);

/// Runs a planning thread's handoff (external agents plan 5, task 7) and
/// answers the item it created, if it created one.
///
/// It collects the plan, the specification and the files, freezes exactly what
/// the person left in the fields, shows every path the capture refused, and
/// then opens the review that exists bound to what was frozen. A review refused
/// because its files' target branch moved offers the plan without them, which
/// freezes the same text again with no files and reviews that capture.
///
/// Nothing is frozen by itself: every freeze here is a press.
Future<String?> showPlanHandoffSheet(
  BuildContext context,
  PlanHandoffModel model, {
  required PlanReview review,
  String host = '',
}) async {
  var frozen = await _collect(context, model, host: host);
  while (frozen != null) {
    if (!context.mounted) return null;
    final handoff = await review(frozen);
    // What the review inherits is read before the sheet opens, so the place may
    // be gone by now: it is disposed rather than opened on a dead context.
    if (!context.mounted) {
      handoff.dispose();
      return null;
    }
    final answer = await Sheet.show<HandoffAnswer>(
      context,
      handoffSheet(handoff, plansOffWithoutFiles: true),
    );
    handoff.dispose();
    if (answer is HandoffCreated) return answer.id;
    if (answer is! HandoffWithoutFiles) return null;
    if (!context.mounted) return null;
    frozen = await _withoutFiles(context, model, host: host);
  }
  return null;
}

/// The form, and then the paths the capture refused: each one is read with its
/// reason, and the person decides between reviewing what was captured and
/// going back to change the selection. Nothing is dropped silently.
Future<PlanSnapshot?> _collect(
  BuildContext context,
  PlanHandoffModel model, {
  required String host,
}) async {
  while (true) {
    if (!context.mounted) return null;
    final frozen = await Sheet.show<PlanSnapshot>(
      context,
      planHandoffSheet(model, host: host),
    );
    if (frozen == null) return null;
    if (!context.mounted) return null;
    if (frozen.rejected.isEmpty) return frozen;
    final review = await Sheet.show<bool>(context, planRefusalsSheet(frozen));
    if (review == true) return frozen;
    // Back: the form again, with the text and the selection as they were.
  }
}

/// Freezes the same text with none of the files, and answers the capture: the
/// bridge's way out of files changed against a branch that has moved.
Future<PlanSnapshot?> _withoutFiles(
  BuildContext context,
  PlanHandoffModel model, {
  required String host,
}) async {
  for (final path in model.selected.toList(growable: false)) {
    model.toggle(path);
  }
  final frozen = await model.freeze();
  if (frozen != null) return frozen;
  if (!context.mounted) return null;
  // The freeze itself was refused: the form says why, with everything kept.
  return _collect(context, model, host: host);
}

/// The plan handoff sheet as the kit's `Sheet`, ready for `Sheet.show`.
///
/// [state] is the one a fixture pumps the sheet in (§7); a sheet opened for a
/// person has none, and the model is what it says.
Sheet planHandoffSheet(
  PlanHandoffModel model, {
  StateKind? state,
  String host = '',
}) {
  final ready = state == null || state == StateKind.stale;
  return Sheet(
    title: 'Hand to the factory',
    actions: [
      _FreezeAction(model: model, enabled: ready),
      Builder(
        builder: (context) =>
            Btn('Cancel', onTap: () => Navigator.of(context).maybePop()),
      ),
    ],
    child: PlanHandoffForm(model: model, state: state, host: host),
  );
}

/// The paths a capture refused, with each reason: a selected path is either
/// captured or named here (plan 5, task 4).
Sheet planRefusalsSheet(PlanSnapshot snapshot) {
  return Sheet(
    title: 'Hand to the factory',
    actions: [
      Builder(
        builder: (context) => Btn.primary(
          'Review without them',
          onTap: () => Navigator.of(context).maybePop(true),
        ),
      ),
      Builder(
        builder: (context) =>
            Btn('Back', onTap: () => Navigator.of(context).maybePop(false)),
      ),
    ],
    child: Builder(
      builder: (context) {
        final e = Ember.of(context);
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            Label('Not captured', count: snapshot.rejected.length),
            const SizedBox(height: Space.s8),
            for (final rejected in snapshot.rejected)
              Padding(
                padding: const EdgeInsets.only(bottom: Space.s8),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(rejected.path, style: e.monoSmall),
                    const SizedBox(height: Space.s2),
                    Text(rejected.reason, style: e.small.tint(e.muted)),
                  ],
                ),
              ),
            const SizedBox(height: Space.s4),
            Text(
              'These files are not in the snapshot. Reviewing without them '
              'hands off the plan and the files that were captured.',
              style: e.small.tint(e.muted),
            ),
          ],
        );
      },
    ),
  );
}

/// One changed file's hunks, and the choice the row's tap leads to: include it
/// in the freeze, or leave it out (plan 5, task 7 step 2).
///
/// The diff is the thread's own, read once when the sheet opened. A file the
/// bridge counted but did not draw says so rather than showing nothing.
Sheet planFileDiffSheet(
  PlanHandoffModel model,
  String path, {
  required bool included,
}) {
  return Sheet(
    title: path,
    actions: [
      Builder(
        builder: (context) => Btn.primary(
          included ? 'Remove from the selection' : 'Include this file',
          onTap: () {
            model.toggle(path);
            Navigator.of(context).maybePop();
          },
        ),
      ),
      Builder(
        builder: (context) =>
            Btn('Close', onTap: () => Navigator.of(context).maybePop()),
      ),
    ],
    child: Builder(
      builder: (context) {
        final e = Ember.of(context);
        final diff = model.diffFor(path);
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            const Label('Diff'),
            const SizedBox(height: Space.s8),
            if (diff.isEmpty)
              Text(
                'The thread reported this file without its diff.',
                style: e.small.tint(e.muted),
              )
            else
              OutputBlock(text: diff),
          ],
        );
      },
    ),
  );
}

/// The sheet's one action: freezing exactly what the fields hold and opening
/// the review of it, disabled while the model says what stops it.
class _FreezeAction extends StatelessWidget {
  const _FreezeAction({required this.model, required this.enabled});

  final PlanHandoffModel model;

  /// Whether the sheet is showing its form at all: a case that is a data state
  /// (§7) has nothing to freeze.
  final bool enabled;

  @override
  Widget build(BuildContext context) => AnimatedBuilder(
    animation: model,
    builder: (context, _) => _build(context),
  );

  Widget _build(BuildContext context) {
    final blocker = enabled ? model.problem : null;
    final freeze = Btn.primary(
      'Freeze and review',
      onTap: blocker != null || !enabled
          ? null
          : () async {
              final frozen = await model.freeze();
              if (frozen != null && context.mounted) {
                Navigator.of(context).maybePop(frozen);
              }
            },
    );
    if (blocker == null) return freeze;
    return Tip(message: blocker, child: freeze);
  }
}

/// The sheet's body: the plan, the specification and the files, each as the
/// person left it, with what the model says about them beside it.
class PlanHandoffForm extends StatefulWidget {
  const PlanHandoffForm({
    super.key,
    required this.model,
    this.state,
    this.host = '',
  });

  final PlanHandoffModel model;

  /// The data state a fixture pumps this sheet in (§7).
  final StateKind? state;

  /// The host the thread's plan lives on, for the unavailable case.
  final String host;

  @override
  State<PlanHandoffForm> createState() => _PlanHandoffFormState();
}

class _PlanHandoffFormState extends State<PlanHandoffForm> {
  late final _plan = TextEditingController(text: widget.model.plan);
  late final _spec = TextEditingController(text: widget.model.spec);

  @override
  void initState() {
    super.initState();
    widget.model.addListener(_changed);
  }

  @override
  void dispose() {
    widget.model.removeListener(_changed);
    _plan.dispose();
    _spec.dispose();
    super.dispose();
  }

  void _changed() {
    if (!mounted) return;
    // Taking a newer answer replaces the plan text: the field follows it, as
    // the person's own typing is what put the old one there.
    if (_plan.text != widget.model.plan) _plan.text = widget.model.plan;
    setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final state = widget.state;
    if (state != null && state != StateKind.stale) {
      return _stateMessage(state);
    }
    final model = widget.model;
    final files = model.files;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (state == StateKind.stale) ...[
          const StateMessage.stale(
            age: '4m',
            detail: 'The thread may have answered again',
          ),
          const SizedBox(height: Space.s16),
        ],
        Field.multiline(
          label: 'Plan',
          controller: _plan,
          hint: 'What the agent should build',
          onChanged: (text) => model.setPlan(text),
        ),
        const SizedBox(height: Space.s4),
        // What the plan is, in one line, read from the text as it stands.
        Text(planSummary(model.plan), style: e.small.tint(e.muted)),
        if (model.newerAnswer) ...[
          const SizedBox(height: Space.s8),
          Row(
            children: [
              Expanded(
                child: Text(
                  'The agent has answered again.',
                  style: e.small.tint(e.muted),
                ),
              ),
              const SizedBox(width: Space.s8),
              Btn(
                'Use its latest answer',
                onTap: () => unawaited(_takeAnswer()),
              ),
            ],
          ),
        ],
        const SizedBox(height: Space.s16),
        Row(
          children: [
            Expanded(
              child: Text('Specification', style: e.small.tint(e.muted)),
            ),
            Text('Optional', style: e.caption.tint(e.muted)),
          ],
        ),
        const SizedBox(height: Space.s6),
        Field.multiline(
          // The row above names it, and marks it optional.
          label: null,
          controller: _spec,
          hint: 'What must be true when the work is done',
          onChanged: (text) => model.setSpec(text),
        ),
        if (files.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          Label('Files to include', count: files.length),
          const SizedBox(height: Space.s8),
          Rows([
            for (final file in files)
              RowItem(
                name: file.path,
                // A path is an identifier, so it is set in mono (§3).
                mono: true,
                // A file's changed lines, as the capture would take them.
                description: '${file.added} added, ${file.removed} removed',
                // Selection is never colour alone (§2): the row says which
                // side of the freeze it is on.
                value: model.selected.contains(file.path)
                    ? 'Included'
                    : 'Not included',
                selected: model.selected.contains(file.path),
                // A row opens its own hunks, so the person selects what they
                // have read rather than a name (plan 5, task 7 step 2): the
                // diff sheet is where it is included or left out.
                onTap: () => _showDiff(file.path),
              ),
          ]),
          const SizedBox(height: Space.s8),
          Text(
            'The factory starts from the target branch. Files you select are '
            'applied to it exactly as they are now, and you will see each one '
            'before you approve.',
            style: e.small.tint(e.muted),
          ),
        ],
        if (model.failure != null) ...[
          const SizedBox(height: Space.s12),
          Text(model.failure!, style: e.small.tint(e.err)),
        ],
      ],
    );
  }

  /// Opens one changed file's hunks, where the person includes it or leaves it
  /// out: a selection is made on what was read, not on a name alone (plan 5,
  /// task 7 step 2).
  Future<void> _showDiff(String path) async {
    final model = widget.model;
    await Sheet.show<void>(
      context,
      planFileDiffSheet(model, path, included: model.selected.contains(path)),
    );
  }

  /// Takes the thread's newest answer, asking first when the person has edited
  /// the plan: their text is theirs to keep.
  Future<void> _takeAnswer() async {
    final model = widget.model;
    if (model.edited) {
      final take = await Sheet.show<bool>(
        context,
        Sheet(
          title: 'Use the latest answer',
          actions: [
            Builder(
              builder: (context) => Btn.primary(
                'Use it',
                onTap: () => Navigator.of(context).maybePop(true),
              ),
            ),
            Builder(
              builder: (context) => Btn(
                'Keep my text',
                onTap: () => Navigator.of(context).maybePop(false),
              ),
            ),
          ],
          child: Builder(
            builder: (context) => Text(
              'Your edits to the plan are replaced by what the agent has just '
              'written.',
              style: Ember.of(context).body,
            ),
          ),
        ),
      );
      if (take != true) return;
    }
    model.takeAnswer();
  }

  Widget _stateMessage(StateKind state) {
    final back = StateAction(
      'Back',
      onTap: () => Navigator.of(context).maybePop(),
    );
    return switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 4),
      StateKind.empty => StateMessage.empty(
        message: 'The agent has not written a plan yet.',
        action: back,
      ),
      StateKind.stale => const StateMessage.stale(age: '4m'),
      StateKind.error => StateMessage.error(
        message: widget.model.failure ?? 'The plan could not be frozen.',
        retry: StateAction('Freeze again', onTap: () {}),
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.unavailable => StateMessage.unavailable(
        host: widget.host,
        lastSeen: '4m',
        action: back,
      ),
      StateKind.planned => StateMessage.planned(
        name: 'Hand to the factory',
        note: 'Not built yet',
      ),
    };
  }
}

import '../../model/stack_merge.dart';
import '../kit/kit.dart';
import '../kit/press.dart';

/// Shows the confirmation that merges the stack [model] covers: its rows in
/// merge order, what can be left off, the merge style and the one press.
Future<void> showStackMergeSheet(
  BuildContext context,
  StackMergeModel model,
) async {
  await Sheet.showLive<void>(
    context,
    listenable: model,
    build: (context) => StackMergeSheet(model: model).sheet(context),
  );
  // A sheet dismissed while its press is still on the wire keeps the model
  // alive until the answer is read, so a conflict still re-reads the preview.
  await model.settled;
}

/// The sheet's own frame, for a fixture that draws it without opening a route.
class StackMergeSheet extends StatelessWidget {
  const StackMergeSheet({super.key, required this.model});

  final StackMergeModel model;

  @override
  Widget build(BuildContext context) => sheet(context);

  Sheet sheet(BuildContext context) {
    final kept = model.kept;
    final title = model.loading || model.rows.isEmpty || kept.isEmpty
        ? 'Merge pull requests in order'
        : kept.length == 1
        ? 'Merge 1 pull request in order'
        : 'Merge ${kept.length} pull requests in order';
    return Sheet(
      title: title,
      actions: _actions(context),
      child: _body(context),
    );
  }

  List<Widget> _actions(BuildContext context) {
    if (model.unavailable) return const [];
    if (model.loading) return const [];
    if (model.failure != null && model.rows.isEmpty) return const [];
    final kept = model.kept;
    final label = kept.length <= 1
        ? 'Merge and complete'
        : 'Merge ${kept.length} and complete';
    final blocked = model.sending ? 'Sending…' : model.blocked;
    final primary = Btn.primary(
      label,
      onTap: blocked == null ? () => _press(context) : null,
    );
    return [
      if (blocked != null) Tip(message: blocked, child: primary) else primary,
      Btn(
        'Cancel',
        onTap: model.sending ? null : () => Navigator.of(context).maybePop(),
      ),
    ];
  }

  Future<void> _press(BuildContext context) async {
    final accepted = await model.press();
    if (accepted && context.mounted) {
      Navigator.of(context).maybePop();
    }
  }

  Widget _body(BuildContext context) {
    final e = Ember.of(context);
    if (model.loading) {
      return const StateMessage.loading(shape: LoadingShape.rows, lines: 2);
    }
    if (model.unavailable) {
      return const StateMessage.empty(message: noStackMergeRoute);
    }
    if (model.rows.isEmpty && model.failure != null) {
      return StateMessage.error(
        message: model.failure!,
        retry: StateAction('Try again', onTap: model.reload),
      );
    }
    final rows = model.rows;
    final kept = model.kept;
    final failure = model.failure;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(_intro(kept), style: e.small.tint(e.muted)),
        if (failure != null) ...[
          const SizedBox(height: Space.s8),
          Text(failure, style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s12),
        for (final (index, row) in rows.indexed) ...[
          if (index > 0) const Hairline(),
          _row(context, row),
        ],
        const Hairline(),
        Padding(
          padding: const EdgeInsets.symmetric(vertical: Space.s12),
          child: Wrap(
            spacing: Space.s12,
            runSpacing: Space.s8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Text('Merge style', style: e.small.tint(e.muted)),
              Segmented(
                labels: const ['Squash', 'Merge', 'Rebase'],
                index: switch (model.strategy) {
                  'merge' => 1,
                  'rebase' => 2,
                  _ => 0,
                },
                onChanged: (index) => model.strategy = switch (index) {
                  1 => 'merge',
                  2 => 'rebase',
                  _ => 'squash',
                },
              ),
            ],
          ),
        ),
        Text(
          'It stops if a rebase changes the reviewed work or a check fails. '
          'What has merged stays merged.',
          style: e.small.tint(e.muted),
        ),
      ],
    );
  }

  String _intro(List<FactoryStackPreviewRow> kept) {
    if (kept.isEmpty) return '';
    if (kept.length == 1) {
      return 'Marshal merges #${kept.single.number} and completes the work '
          'item.';
    }
    if (kept.length == 2) {
      return 'Marshal rebases #${kept.last.number} after #${kept.first.number} '
          'merges, waits for its checks, then merges it.';
    }
    return 'Marshal merges #${kept.first.number} first, then rebases each '
        'later pull request onto the branch and waits for its checks.';
  }

  Widget _row(BuildContext context, FactoryStackPreviewRow row) {
    final e = Ember.of(context);
    final off = model.isOff(row.itemID);
    final blocked = (row.blocked ?? '').trim();
    final kept = model.kept;
    final needers = [
      for (final other in kept)
        if (other.itemID != row.itemID &&
            (other.needs ?? const <String>[]).contains(row.itemID))
          other,
    ];
    final status = blocked.isNotEmpty || row.checks == 'failed'
        ? Status.failed
        : row.checks == 'pending' || row.checks == 'none'
        ? Status.running
        : Status.ready;
    final subline = [
      row.findings == 0
          ? 'Review passed'
          : row.findings == 1
          ? 'Review passed, 1 small note'
          : 'Review passed, ${row.findings} small notes',
      _checksWords(row.checks),
    ].join(' \u00B7 ');
    return Opacity(
      opacity: off ? 0.55 : 1,
      child: Padding(
        padding: const EdgeInsets.symmetric(vertical: Space.s12),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Padding(
              padding: const EdgeInsets.only(top: Space.s4),
              child: Dot(
                off ? Status.idle : status,
                tooltip: blocked.isNotEmpty
                    ? blocked
                    : off
                    ? 'Left off'
                    : _checksWords(row.checks),
              ),
            ),
            const SizedBox(width: Space.s8),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(row.title, style: e.bodyStrong),
                  const SizedBox(height: Space.s2),
                  Text(subline, style: e.small.tint(e.muted)),
                  if (blocked.isNotEmpty) ...[
                    const SizedBox(height: Space.s4),
                    Text(blocked, style: e.small.tint(e.err)),
                  ] else if (needers.isNotEmpty) ...[
                    const SizedBox(height: Space.s4),
                    Text(_goesFirst(needers), style: e.small.tint(e.muted)),
                  ] else if (model.canLeaveOff(row.itemID)) ...[
                    const SizedBox(height: Space.s6),
                    Press(
                      onTap: () => model.toggle(row.itemID),
                      builder: (context, state) => Text(
                        off ? 'Put it back' : 'Leave it off',
                        style: e.small.tint(state.hovered ? e.fg : e.accent),
                      ),
                    ),
                  ],
                ],
              ),
            ),
            const SizedBox(width: Space.s8),
            Text('#${row.number}', style: e.monoSmall.tint(e.muted)),
          ],
        ),
      ),
    );
  }

  static String _goesFirst(List<FactoryStackPreviewRow> needers) {
    final names = [for (final row in needers) '#${row.number}'].join(', ');
    final one = needers.length == 1;
    return 'Goes first: $names ${one ? 'needs' : 'need'} it';
  }

  static String _checksWords(String checks) => switch (checks) {
    'passed' => 'checks passed',
    'pending' => 'checks pending',
    'failed' => 'checks failed',
    'none' => 'no checks',
    _ => checks,
  };
}

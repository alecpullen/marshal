import 'dart:async';

import '../../model/work_item_model.dart';
import '../kit/kit.dart';

/// The work item's Checks tab (F6 decision 6): the CI observed on the current
/// head, and what the reviewer found.
///
/// The checks are the forge's own, in its order; a check whose conclusion has
/// not arrived is pending rather than failed. The review's findings are the
/// last round's, each with the file it names, and each can be sent to the
/// project's backlog (queue spec §6.4): tapping one opens the finding and the
/// one action that takes it there, which says where it went.
class ChecksTab extends StatefulWidget {
  const ChecksTab({super.key, required this.item, this.onAddToBacklog});

  final WorkItemView item;

  /// Sends one finding to the project's backlog, and answers where it went in
  /// words. Null leaves the findings as facts: a host that wires no backlog
  /// gets no action that could only fail.
  final Future<({String words, bool ok})> Function(
    WorkItemFinding finding,
    int index,
  )?
  onAddToBacklog;

  @override
  State<ChecksTab> createState() => _ChecksTabState();
}

class _ChecksTabState extends State<ChecksTab> {
  /// The finding whose sheet is open, by its index in the round, or null.
  int? _open;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final item = widget.item;
    if (!item.hasRound) {
      return StateMessage.empty(
        message: 'No check yet: they are observed once the first round runs.',
        action: StateAction('Nothing to do', onTap: () {}),
      );
    }
    final checks = [for (final check in item.checks) _check(check)];
    final criteria = item.criteria;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label('Checks', count: checks.length),
        const SizedBox(height: Space.s6),
        if (checks.isEmpty)
          Text(
            'No check was observed on this head.',
            style: e.body.tint(e.muted),
          )
        else ...[
          CheckStrip(checks),
          const SizedBox(height: Space.s8),
          Rows([
            for (final check in checks)
              RowItem(
                name: check.name,
                description: check.state.word,
                value: check.state == CheckState.failed ? 'Failed' : null,
              ),
          ]),
        ],
        const SizedBox(height: Space.s12),
        Label('Acceptance', count: criteria.length),
        const SizedBox(height: Space.s6),
        if (criteria.isEmpty)
          Text(
            'No acceptance criterion has run on this candidate.',
            style: e.body.tint(e.muted),
          )
        else ...[
          Rows([
            for (final criterion in criteria)
              RowItem(
                name: criterion.assertion,
                description:
                    '${criterion.modeWord} · ${criterion.stateWord}'
                    '${criterion.stale ? ' · stale result' : ''}',
              ),
          ]),
          for (final criterion in criteria)
            if (criterion.reason.isNotEmpty || criterion.artifacts.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(top: Space.s8),
                child: Box(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Text(criterion.assertion, style: e.bodyStrong),
                      if (criterion.reason.isNotEmpty) ...[
                        const SizedBox(height: Space.s4),
                        Text(criterion.reason, style: e.small.tint(e.muted)),
                      ],
                      if (criterion.artifacts.isNotEmpty) ...[
                        const SizedBox(height: Space.s4),
                        Text(
                          'Artifacts: ${criterion.artifacts.join(', ')}',
                          style: e.small.tint(e.muted),
                        ),
                      ],
                    ],
                  ),
                ),
              ),
        ],
        if (item.decisionKind == 'verification_failed' &&
            item.decisionReason.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Notice(text: item.decisionReason),
        ],
        const SizedBox(height: Space.s12),
        Label('Review', count: item.findings.length),
        const SizedBox(height: Space.s6),
        if (item.findings.isEmpty)
          Text('The reviewer found nothing.', style: e.body.tint(e.muted))
        else
          Rows([
            for (final (index, finding) in item.findings.indexed)
              RowItem(
                name: finding.title,
                description: finding.detail,
                onTap: widget.onAddToBacklog == null
                    ? null
                    : () => setState(() => _open = index),
              ),
          ]),
        if (_open case final index?)
          _finding(context, index, item.findings[index]),
      ],
    );
  }

  /// One finding's sheet, drawn where the finding is: what it says and the one
  /// action that sends it to the backlog, with where it went after that.
  Widget _finding(BuildContext context, int index, WorkItemFinding finding) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.only(top: Space.s12),
      child: Box(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Expanded(child: Text(finding.title, style: e.bodyStrong)),
                const SizedBox(width: Space.s8),
                IconBtn(
                  Glyphs.xmark,
                  tooltip: 'Close the finding',
                  onTap: () => setState(() => _open = null),
                ),
              ],
            ),
            const SizedBox(height: Space.s4),
            Text(finding.detail, style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s12),
            _action(context, index, finding),
          ],
        ),
      ),
    );
  }

  /// The one action a finding offers: send it to the backlog, which says where
  /// it went.
  Widget _action(BuildContext context, int index, WorkItemFinding finding) {
    final e = Ember.of(context);
    final add = widget.onAddToBacklog;
    if (add == null) {
      return Text(
        'The backlog is not wired in this build.',
        style: e.small.tint(e.muted),
      );
    }
    final note = _note;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            _adding ? 'Adding…' : 'Add to backlog',
            onTap: _adding || note != null
                ? null
                : () => unawaited(_add(add, index, finding)),
          ),
        ),
        if (note != null) ...[
          const SizedBox(height: Space.s8),
          Text(note, style: e.small.tint(e.muted)),
        ],
        if (_failure != null) ...[
          const SizedBox(height: Space.s8),
          Text(_failure!, style: e.small.tint(e.err)),
        ],
      ],
    );
  }

  /// Whether the add is in flight.
  bool _adding = false;

  /// Where the last add went, in the words the host answered with.
  String? _note;

  /// Why it did not go, in the bridge's words.
  String? _failure;

  /// Sends one finding to the backlog.
  Future<void> _add(
    Future<({String words, bool ok})> Function(
      WorkItemFinding finding,
      int index,
    )
    add,
    int index,
    WorkItemFinding finding,
  ) async {
    setState(() {
      _adding = true;
      _note = null;
      _failure = null;
    });
    final answer = await add(finding, index);
    if (!mounted) return;
    setState(() {
      _adding = false;
      if (answer.ok) {
        _note = answer.words;
      } else {
        _failure = answer.words;
      }
    });
  }

  /// One model check in the kit's vocabulary.
  static Check _check(WorkItemCheck check) =>
      Check(check.name, switch (check.state) {
        WorkItemCheckState.passed => CheckState.passed,
        WorkItemCheckState.failed => CheckState.failed,
        WorkItemCheckState.running => CheckState.running,
        WorkItemCheckState.pending => CheckState.pending,
      });
}

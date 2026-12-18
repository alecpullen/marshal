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
///
/// Open Code Review's shadow evidence is a separate section below the verdict
/// (factory OCR D4): its coverage, exclusions, engine, model, cost and findings
/// are shown beside the reviewer's, and nothing in it is offered to the backlog
/// or reads as the review's result.
class ChecksTab extends StatefulWidget {
  const ChecksTab({
    super.key,
    required this.item,
    this.state,
    this.onAddToBacklog,
    this.onOpenOcrLocation,
  });

  final WorkItemView item;

  /// The data state a fixture pumps this tab in (§7). Null is the tab a person
  /// opened, which says what the round says.
  final StateKind? state;

  /// Sends one finding to the project's backlog, and answers where it went in
  /// words. Null leaves the findings as facts: a host that wires no backlog
  /// gets no action that could only fail.
  final Future<({String words, bool ok})> Function(
    WorkItemFinding finding,
    int index,
  )?
  onAddToBacklog;

  /// Opens the location a shadow finding names, when the evidence covers the
  /// range on screen and the finding names a real place. Null leaves every
  /// shadow finding as a fact, which is what a host with no diff view gets.
  final void Function(WorkItemOcrFinding finding)? onOpenOcrLocation;

  @override
  State<ChecksTab> createState() => _ChecksTabState();
}

class _ChecksTabState extends State<ChecksTab> {
  /// A finding's identity across polls: the round and the text the reviewer
  /// wrote, which the poll rebuilds into a new list every time.
  static String _keyOf(WorkItemFinding finding) =>
      '${finding.round}\u0000${finding.title}\u0000${finding.detail}';

  /// The finding whose sheet is open, by its key, or null.
  String? _openKey;

  /// Each finding's last add, by its key: whether it is in flight, where it
  /// went, and why it did not go.
  final Map<String, ({bool adding, String? note, String? failure})> _sends =
      {};

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final state = widget.state;
    if (state != null) return _stateOnly(state);
    final item = widget.item;
    if (!item.hasRound) {
      return StateMessage.empty(
        message: 'No check yet: they are observed once the first round runs.',
        action: StateAction('Nothing to do', onTap: () {}),
      );
    }
    final checks = [for (final check in item.checks) _check(check)];
    final criteria = item.criteria;
    final findings = item.findings;
    final keys = [for (final finding in findings) _keyOf(finding)];
    final openAt = _openKey == null ? -1 : keys.indexOf(_openKey!);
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
        Label('Review', count: findings.length),
        const SizedBox(height: Space.s6),
        if (findings.isEmpty)
          Text('The reviewer found nothing.', style: e.body.tint(e.muted))
        else
          Rows([
            for (final (index, finding) in findings.indexed)
              RowItem(
                name: finding.title,
                description: [
                  finding.detail,
                  if (finding.attributionWords.isNotEmpty)
                    'From ${finding.attributionWords}',
                ].join(' — '),
                onTap: widget.onAddToBacklog == null
                    ? null
                    : () => setState(() => _openKey = keys[index]),
              ),
          ]),
        if (openAt >= 0)
          _finding(context, keys[openAt], openAt, findings[openAt]),
        if (item.ocr case final ocr?) _ocr(context, ocr),
      ],
    );
  }

  /// The round's Open Code Review shadow evidence, beside the verdict and never
  /// part of it (factory OCR D3, D4): its state and coverage, what it excluded,
  /// the engine and destination that produced it, its cost, and its findings
  /// with the severities the engine stated.
  ///
  /// A skipped, failed, unavailable or stale run says so in words and never
  /// reads as a clean result; nothing here offers the backlog, because shadow
  /// evidence stays outside the backlog, the pull request and the repair loop.
  Widget _ocr(BuildContext context, WorkItemOcr ocr) {
    final e = Ember.of(context);
    final open = widget.onOpenOcrLocation;
    final facts = <({String name, String value})>[
      if (ocr.engineVersion.isNotEmpty)
        (name: 'Engine', value: ocr.engineVersion),
      if (ocr.destinationWords.isNotEmpty)
        (name: 'Model', value: ocr.destinationWords),
      if (ocr.coverageWords.isNotEmpty)
        (name: 'Coverage', value: ocr.coverageWords),
      if (ocr.excluded > 0) (name: 'Excluded', value: '${ocr.excluded}'),
      if (ocr.reused > 0) (name: 'Reused', value: '${ocr.reused}'),
      if (ocr.totalTokens case final tokens?)
        (
          name: 'Tokens',
          value: ocr.budgetExceeded ? '$tokens (budget reached)' : '$tokens',
        ),
      if (ocr.elapsedWords.isNotEmpty)
        (name: 'Elapsed', value: ocr.elapsedWords),
      if (ocr.repairRange.isNotEmpty)
        (name: 'Repair range', value: ocr.repairRange),
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const SizedBox(height: Space.s20),
        Row(
          children: [
            Expanded(
              child: Label('Open Code Review', count: ocr.findings.length),
            ),
            const SizedBox(width: Space.s8),
            Pill(ocr.assisted ? 'Assisted' : 'Shadow'),
          ],
        ),
        const SizedBox(height: Space.s6),
        Text(ocr.summaryWords, style: e.small.tint(ocr.clean ? e.muted : e.fg)),
        if (ocr.assisted && ocr.stale)
          Padding(
            padding: const EdgeInsets.only(top: Space.s4),
            child: Text(
              'The reviewer\'s decisions below described another range.',
              style: e.small.tint(e.muted),
            ),
          ),
        if (facts.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Rows([
            for (final fact in facts)
              RowItem(
                name: fact.name,
                description: fact.name == 'Coverage'
                    ? 'Eligible files the shadow run read'
                    : '',
                value: fact.value,
              ),
          ]),
        ],
        if (ocr.excludedPaths.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text('Excluded paths', style: e.bodyStrong),
          const SizedBox(height: Space.s4),
          Rows([
            for (final path in ocr.excludedPaths)
              RowItem(
                name: path,
                description: 'Not eligible for review',
                mono: true,
              ),
          ]),
        ],
        if (ocr.failures.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text('Why files were left out', style: e.bodyStrong),
          const SizedBox(height: Space.s4),
          Rows([
            for (final failure in ocr.failures)
              RowItem(name: failure.words, description: ''),
          ]),
        ],
        if (ocr.findings.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Rows([
            for (final finding in ocr.findings)
              RowItem(
                name: finding.category.isEmpty
                    ? finding.severity
                    : '${finding.severity} · ${finding.category}',
                description: [
                  if (finding.locationWords.isNotEmpty) finding.locationWords,
                  if (finding.explanation.isNotEmpty) finding.explanation,
                  if (ocr.attributionWords(finding).isNotEmpty)
                    ocr.attributionWords(finding),
                ].join(' — '),
                mono: finding.locationWords.isNotEmpty,
                onTap: open == null || !ocr.navigable(finding)
                    ? null
                    : () => open(finding),
              ),
          ]),
        ],
        if (ocr.dispositions.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text('Reviewer decisions', style: e.bodyStrong),
          const SizedBox(height: Space.s4),
          Rows([
            for (final disposition in ocr.dispositions)
              RowItem(
                name: disposition.evidenceID,
                description: [
                  disposition.words,
                  if (disposition.linked &&
                      disposition.finding <= widget.item.findings.length)
                    'Linked to finding ${disposition.finding}: '
                        '${widget.item.findings[disposition.finding - 1].title}',
                ].join(' — '),
                onTap: open == null
                    ? null
                    : () {
                        for (final finding in ocr.findings) {
                          if (finding.id == disposition.evidenceID &&
                              ocr.navigable(finding)) {
                            open(finding);
                            return;
                          }
                        }
                      },
              ),
          ]),
        ],
        if (ocr.comparison case final comparison?) ...[
          const SizedBox(height: Space.s8),
          Text('Comparison', style: e.bodyStrong),
          const SizedBox(height: Space.s4),
          if (!comparison.available)
            Text(comparison.unavailableWords, style: e.small.tint(e.muted))
          else ...[
            Text(comparison.words, style: e.small.tint(e.muted)),
            for (final (label, findings) in [
              ('New', comparison.fresh),
              ('Persisting', comparison.persisting),
              ('Resolved', comparison.resolved),
              ('Not reviewed', comparison.notReviewed),
            ])
              if (findings.isNotEmpty) ...[
                const SizedBox(height: Space.s6),
                Text('$label (${findings.length})', style: e.small),
                Rows([
                  for (final finding in findings)
                    RowItem(
                      name: finding.category.isEmpty
                          ? finding.severity
                          : '${finding.severity} · ${finding.category}',
                      description: finding.words,
                      mono: finding.hasLocation,
                    ),
                ]),
              ],
          ],
        ],
      ],
    );
  }

  /// One §7 state, shown where the checks and the verdict would be: a fixture
  /// pumps a tab in a state a host can refuse to read its checks in.
  Widget _stateOnly(StateKind state) => switch (state) {
    StateKind.loading => const StateMessage.loading(lines: 6),
    StateKind.empty => StateMessage.empty(
      message: 'No check yet: they are observed once the first round runs.',
      action: StateAction('Nothing to do', onTap: () {}),
    ),
    StateKind.stale => const StateMessage.stale(
      age: '4m',
      detail: 'The checks may be behind',
    ),
    StateKind.error => StateMessage.error(
      message: 'The checks could not be read.',
      retry: StateAction('Try again', onTap: () {}),
    ),
    StateKind.unauthorized => const StateMessage.unauthorized(),
    StateKind.unavailable => StateMessage.unavailable(
      host: 'The bridge',
      lastSeen: '4m',
      action: StateAction('Try again', onTap: () {}),
    ),
    StateKind.planned => const StateMessage.planned(
      name: 'A history of checks',
      note: 'This phase reads the current head only',
    ),
  };

  /// One finding's sheet, drawn where the finding is: what it says and the one
  /// action that sends it to the backlog, with where it went after that.
  Widget _finding(
    BuildContext context,
    String key,
    int index,
    WorkItemFinding finding,
  ) {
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
                  onTap: () => setState(() => _openKey = null),
                ),
              ],
            ),
            const SizedBox(height: Space.s4),
            Text(finding.detail, style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s12),
            _action(context, key, index, finding),
          ],
        ),
      ),
    );
  }

  /// The one action a finding offers: send it to the backlog, which says where
  /// it went.
  Widget _action(
    BuildContext context,
    String key,
    int index,
    WorkItemFinding finding,
  ) {
    final e = Ember.of(context);
    final add = widget.onAddToBacklog;
    if (add == null) {
      return Text(
        'The backlog is not wired in this build.',
        style: e.small.tint(e.muted),
      );
    }
    final send = _sends[key];
    final adding = send?.adding ?? false;
    final note = send?.note;
    final failure = send?.failure;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            adding ? 'Adding…' : 'Add to backlog',
            onTap: adding || note != null
                ? null
                : () => unawaited(_add(add, key, index, finding)),
          ),
        ),
        if (note != null) ...[
          const SizedBox(height: Space.s8),
          Text(note, style: e.small.tint(e.muted)),
        ],
        if (failure != null) ...[
          const SizedBox(height: Space.s8),
          Text(failure, style: e.small.tint(e.err)),
        ],
      ],
    );
  }

  /// Sends one finding to the backlog.
  Future<void> _add(
    Future<({String words, bool ok})> Function(
      WorkItemFinding finding,
      int index,
    )
    add,
    String key,
    int index,
    WorkItemFinding finding,
  ) async {
    setState(() {
      _sends[key] = (adding: true, note: null, failure: null);
    });
    final answer = await add(finding, index);
    if (!mounted) return;
    setState(() {
      _sends[key] = answer.ok
          ? (adding: false, note: answer.words, failure: null)
          : (adding: false, note: null, failure: answer.words);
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

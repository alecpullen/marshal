import 'dart:async';

import '../../model/hooks_model.dart';
import '../../model/stack_store.dart';
import '../kit/kit.dart';

/// One turn's hook evidence, hook activity and blocked-completion card,
/// drawn beside the turn's report. Silent turns draw nothing.
class HookTurn extends StatelessWidget {
  const HookTurn({super.key, required this.turn, required this.hooks});

  final WireNode turn;
  final HooksModel? hooks;

  @override
  Widget build(BuildContext context) {
    final hasEvidence = turn.hookEvidence != null;
    final hasActivity = (turn.hookActivity ?? const []).isNotEmpty;
    final hasBlocked = turn.blockedCompletion != null;
    if (!hasEvidence && !hasActivity && !hasBlocked) {
      return const SizedBox.shrink();
    }
    return _HookTurnBody(turn: turn, hooks: hooks);
  }
}

class _HookTurnBody extends StatefulWidget {
  const _HookTurnBody({required this.turn, required this.hooks});

  final WireNode turn;
  final HooksModel? hooks;

  @override
  State<_HookTurnBody> createState() => _HookTurnBodyState();
}

class _HookTurnBodyState extends State<_HookTurnBody> {
  bool _checksOpen = false;
  bool _draftOpen = false;

  String get _visibility => widget.hooks?.visibility ?? 'normal';

  static String _summaryWord(String summary) => switch (summary) {
    'failed' => 'Checks failed',
    'unverified' => 'Checks unverified',
    'passed' => 'Checks passed',
    'not_applicable' => 'Checks not applicable',
    _ => summary.trim().isEmpty ? 'Checks not recorded' : summary,
  };

  static String _freshnessWord(String freshness) => switch (freshness) {
    'fresh' => 'Fresh',
    'stale' => 'Stale',
    'changed' => 'Changed',
    'unknown' => 'Unknown',
    _ => freshness.trim().isEmpty ? 'Unknown' : freshness,
  };

  static String _checkOutcome(HookCheck check) {
    final outcome = (check.outcome ?? '').trim();
    if (outcome.isEmpty) return 'Unknown';
    if (check.superseded) return 'Superseded ($outcome)';
    return outcome[0].toUpperCase() + outcome.substring(1);
  }

  bool _showActivity(HookActivity record) {
    final category = (record.category ?? '').trim().toLowerCase();
    final enforcement =
        category == 'block' ||
        category == 'halt' ||
        category == 'error' ||
        category == 'timeout' ||
        category == 'unavailable' ||
        category == 'failed' ||
        category == 'warn' ||
        category == 'warning';
    final minimal = enforcement || record.intervention;
    if (minimal) return true;
    final visibility = _visibility;
    if (visibility == 'minimal') return false;
    final silentNative =
        record.source == 'builtin' &&
        !record.intervention &&
        (category == 'pass' || category == 'success' || category.isEmpty);
    if (silentNative) return visibility == 'detailed';
    // Normal mode, and any visibility value this build does not know, shows
    // the remaining non-silent records.
    return true;
  }

  @override
  Widget build(BuildContext context) {
    final hooks = widget.hooks;
    if (hooks == null) return _content(context);
    // The card reads the model's busy, error and visibility state: rebuild
    // whenever the model changes so a pending retry disables its button and
    // a refusal shows its reason.
    return AnimatedBuilder(
      animation: hooks,
      builder: (context, _) => _content(context),
    );
  }

  Widget _content(BuildContext context) {
    final e = Ember.of(context);
    final evidence = widget.turn.hookEvidence;
    final activity = [
      for (final record in widget.turn.hookActivity ?? const <HookActivity>[])
        if (_showActivity(record)) record,
    ];
    final blocked = widget.turn.blockedCompletion;
    if (evidence == null && activity.isEmpty && blocked == null) {
      // Everything this turn recorded was filtered out by the visibility
      // mode: draw no padded empty column.
      return const SizedBox.shrink();
    }
    final visibility = _visibility;
    final checks = evidence?.checks ?? const <HookCheck>[];
    return Padding(
      padding: const EdgeInsets.only(top: Space.s8, bottom: Space.s8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (evidence != null) ...[
            Row(
              children: [
                Expanded(
                  child: Text(
                    _summaryWord(evidence.summary),
                    style: e.small.tint(
                      evidence.summary == 'failed'
                          ? e.err
                          : evidence.summary == 'passed'
                          ? e.ok
                          : e.muted,
                    ),
                  ),
                ),
                if (checks.isNotEmpty) ...[
                  const SizedBox(width: Space.s8),
                  Btn(
                    _checksOpen ? 'Hide checks' : 'Show checks',
                    onTap: () => setState(() => _checksOpen = !_checksOpen),
                  ),
                ],
              ],
            ),
            const SizedBox(height: Space.s4),
            Text(
              'Freshness: ${_freshnessWord(evidence.freshness)}'
              '${evidence.changesKnown ? '' : '  ·  changes unknown'}',
              style: e.small.tint(e.muted),
            ),
            if (evidence.changesKnown &&
                (evidence.changesSince ?? const <String>[]).isNotEmpty) ...[
              const SizedBox(height: Space.s4),
              Text(
                'Changed since checks: ${evidence.changesSince!.join(' · ')}',
                style: e.small.tint(e.muted),
              ),
            ],
            if (_checksOpen && checks.isNotEmpty) ...[
              const SizedBox(height: Space.s8),
              Rows([
                for (final check in checks)
                  RowItem(
                    name: check.displayCommand?.trim().isNotEmpty == true
                        ? check.displayCommand!.trim()
                        : (check.identity?.trim().isNotEmpty == true
                              ? check.identity!.trim()
                              : '${check.tool ?? 'check'} step ${check.step}'),
                    description: [
                      if ((check.tool ?? '').trim().isNotEmpty) check.tool!,
                      if ((check.directory ?? '').trim().isNotEmpty)
                        check.directory!,
                      if (check.durationMS == null)
                        'duration unknown'
                      else
                        '${check.durationMS} ms',
                      if (check.exitCode == null)
                        'exit unknown'
                      else
                        'exit ${check.exitCode}',
                      if (!check.pathsKnown)
                        'paths unknown'
                      else if ((check.paths ?? const <String>[]).isNotEmpty)
                        check.paths!.join(', '),
                      if (check.superseded) 'superseded',
                    ].join('  ·  '),
                    value: _checkOutcome(check),
                  ),
              ]),
            ],
          ],
          if (activity.isNotEmpty) ...[
            if (evidence != null) const SizedBox(height: Space.s8),
            for (final record in activity) ...[
              Text(
                '${record.source}:${record.id}  ·  ${record.event}  ·  '
                '${record.category?.trim().isNotEmpty == true ? record.category : 'recorded'}'
                '${record.intervention ? '  ·  intervened' : ''}'
                '${visibility == 'detailed' ? '  ·  step ${record.step}  ·  ${record.durationMS} ms  ·  budget ${record.used}/${record.limit}' : ''}',
                style: e.small.tint(
                  (record.category ?? '').trim().toLowerCase() == 'error' ||
                          (record.category ?? '').trim().toLowerCase() ==
                              'timeout'
                      ? e.err
                      : e.muted,
                ),
              ),
              if ((record.reason ?? '').trim().isNotEmpty)
                Padding(
                  padding: const EdgeInsets.only(top: Space.s2),
                  child: Text(
                    record.reason!.trim(),
                    style: e.small.tint(e.muted),
                  ),
                ),
              if (widget.hooks != null)
                Align(
                  alignment: Alignment.centerLeft,
                  child: Btn(
                    'View ${record.id}',
                    onTap: () => widget.hooks!.requestOpen(
                      source: record.source,
                      id: record.id,
                    ),
                  ),
                ),
              const SizedBox(height: Space.s4),
            ],
          ],
          if (blocked != null) ...[
            const SizedBox(height: Space.s8),
            Box(
              tone: BoxTone.failing,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      Expanded(
                        child: Text(
                          'Blocked${(blocked.cause ?? '').trim().isEmpty ? '' : ' · ${blocked.cause!.trim()}'}',
                          style: e.bodyStrong,
                        ),
                      ),
                      const SizedBox(width: Space.s8),
                      const Pill('Blocked', status: Status.failed),
                    ],
                  ),
                  if ((blocked.failed ?? const <HookSelection>[])
                      .isNotEmpty) ...[
                    const SizedBox(height: Space.s4),
                    Text(
                      'Failed hooks: ${blocked.failed!.map((s) => '${s.source}:${s.id}').join(' · ')}',
                      style: e.small,
                    ),
                  ],
                  if ((blocked.preservedChanges ?? const <String>[])
                      .isNotEmpty) ...[
                    const SizedBox(height: Space.s4),
                    Text(
                      'Preserved changes: ${blocked.preservedChanges!.join(' · ')}',
                      style: e.small.tint(e.muted),
                    ),
                  ],
                  if (!blocked.changesKnown) ...[
                    const SizedBox(height: Space.s4),
                    Text(
                      'Workspace changes are unknown; evaluation must run again.',
                      style: e.small.tint(e.warn),
                    ),
                  ],
                  if ((blocked.freshness ?? '').trim().isNotEmpty &&
                      blocked.freshness != 'fresh') ...[
                    const SizedBox(height: Space.s4),
                    Text(
                      'Freshness: ${blocked.freshness}. Review before retrying.',
                      style: e.small.tint(e.warn),
                    ),
                  ],
                  if ((blocked.draft ?? '').trim().isNotEmpty) ...[
                    const SizedBox(height: Space.s8),
                    Btn(
                      _draftOpen ? 'Hide draft' : 'Show draft',
                      onTap: () => setState(() => _draftOpen = !_draftOpen),
                    ),
                    if (_draftOpen) ...[
                      const SizedBox(height: Space.s8),
                      Text(blocked.draft!.trim(), style: e.small),
                    ],
                  ],
                  const SizedBox(height: Space.s8),
                  Wrap(
                    spacing: Space.s8,
                    runSpacing: Space.s8,
                    children: [
                      if (blocked.canRetry && widget.hooks != null)
                        Btn.primary(
                          'Retry check',
                          reason: widget.hooks!.busy
                              ? 'Wait for the current hook action to finish'
                              : null,
                          onTap: widget.hooks!.busy
                              ? null
                              : () => unawaited(
                                  widget.hooks!.retry(turnID: blocked.turnID),
                                ),
                        ),
                      if ((blocked.failed ?? const <HookSelection>[])
                              .isNotEmpty &&
                          widget.hooks != null)
                        Btn(
                          'View hook',
                          onTap: () {
                            final first = blocked.failed!.first;
                            widget.hooks!.requestOpen(
                              source: first.source,
                              id: first.id,
                            );
                          },
                        ),
                      if (widget.hooks != null)
                        Btn(
                          'Manage hooks',
                          onTap: () => widget.hooks!.requestOpen(),
                        ),
                    ],
                  ),
                  if (widget.hooks?.error != null &&
                      widget.hooks!.errorAction == 'retry') ...[
                    const SizedBox(height: Space.s8),
                    Text(widget.hooks!.error!, style: e.small.tint(e.err)),
                  ],
                ],
              ),
            ),
          ],
        ],
      ),
    );
  }
}

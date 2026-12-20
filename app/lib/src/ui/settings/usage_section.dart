import 'dart:async';

import '../../model/provider_usage_model.dart';
import '../../model/usage_model.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';

/// Settings' Usage and audit section (F7 decision 7): cost and tokens by
/// project, role or model over a window, the audit log, and the disk with the
/// prune that frees it.
///
/// The chart above the rows is the design's second exception to the one
/// pattern (decision 8): one kit [Chart], `fg` for the single series, its bars
/// labelled directly.
class UsageSection extends StatelessWidget {
  const UsageSection({
    super.key,
    required this.model,
    this.state,
    this.plans,
    this.host,
  });

  final UsageModel model;

  /// The state the shell knows, when it knows more than the model does.
  final StateKind? state;

  /// The plan-usage readings (usage UI design §2.6): the *Plans* group above
  /// the spend chart. Null draws no group at all, which is also what a build
  /// with no plan reader shows.
  final ProviderUsageModel? plans;

  /// The host whose readings the group draws.
  final String? host;

  @override
  Widget build(BuildContext context) {
    final plans = this.plans;
    final host = this.host;
    return SectionPage<UsageRow>(
      title: 'Usage and audit',
      subtitle: 'What the fleet spent, what it did, and the disk it took',
      model: model,
      state: state,
      readOnly: true,
      emptyMessage: 'No spend has been recorded yet.',
      header: [
        if (plans != null && host != null)
          _Plans(plans: plans, host: host, model: model),
        _SeriesChart(model: model),
      ],
      row: (row, onTap) => RowItem(
        name: row.name,
        description: row.description,
        value: row.value,
        onTap: onTap,
      ),
      detail: (context, row) => _UsageDetail(model: model, row: row),
    );
  }
}

/// The *Plans* group above the spend chart (usage UI design §2.6): one row per
/// provider and host, the fullest window in the value column, and the window's
/// reset, the reading's age and the provider's error in the detail.
///
/// Loading, empty and error are `StateMessage`s in place of the rows. A group
/// with nothing to report draws no row, never an empty meter.
class _Plans extends StatelessWidget {
  const _Plans({
    required this.plans,
    required this.host,
    required this.model,
  });

  final ProviderUsageModel plans;
  final String host;
  final UsageModel model;

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: plans,
      builder: (context, _) {
        final rows = planUsageRows(
          [?plans.usageFor(host)],
          plans.now,
        );
        final List<Widget> body;
        if (rows.isNotEmpty) {
          body = [
            Rows([
              for (final row in rows)
                RowItem(
                  name: row.name,
                  description: row.description,
                  value: row.value,
                  onTap: () => _open(context, row),
                ),
            ]),
          ];
        } else if (plans.error case final error? when error.isNotEmpty) {
          body = [
            StateMessage.error(
              message: error,
              retry: StateAction(
                'Try again',
                onTap: () => unawaited(plans.read()),
              ),
            ),
          ];
        } else if (!plans.loaded) {
          body = const [StateMessage.loading(lines: 3)];
        } else {
          body = const [
            StateMessage.empty(message: 'No provider reports plan usage.'),
          ];
        }
        return Padding(
          padding: const EdgeInsets.only(bottom: Space.s20),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              const Label('Plans'),
              const SizedBox(height: Space.s8),
              ...body,
            ],
          ),
        );
      },
    );
  }

  void _open(BuildContext context, UsageRow row) => openSectionDetail<UsageRow>(
    context,
    model: model,
    detail: (context, row) => _UsageDetail(model: model, row: row),
    item: row,
    title: row.name,
    readOnly: true,
  );
}

/// The window's series as one chart: cost per key, in `fg`, each bar labelled
/// with its own name and value.
class _SeriesChart extends StatelessWidget {
  const _SeriesChart({required this.model});

  final UsageModel model;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return AnimatedBuilder(
      animation: model,
      builder: (context, _) {
        final series = model.chartSeries;
        if (series.isEmpty) return const SizedBox.shrink();
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              'Cost by ${model.by == 'item' ? 'work item' : model.by}',
              style: e.small.tint(e.muted),
            ),
            const SizedBox(height: Space.s8),
            Chart(
              unit: 'usd',
              // A day's series is as long as its window; any other grouping
              // can have a bar per project or work item, so its tail folds.
              limit: model.by == 'day' ? null : 8,
              bars: [
                for (final (key, cost) in series)
                  ChartBar(label: key, value: cost),
              ],
            ),
          ],
        );
      },
    );
  }
}

/// One row's detail: the filter's choices, what a total or an event holds, or
/// the disk and its prune.
class _UsageDetail extends StatelessWidget {
  const _UsageDetail({required this.model, required this.row});

  final UsageModel model;
  final UsageRow row;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    switch (row.kind) {
      case UsageRowKind.filter:
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text('Window', style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s8),
            Rows([
              for (final (value, label) in usageRanges)
                RowItem(
                  name: label,
                  description: value == '7d'
                      ? 'A week of spend'
                      : 'A month of spend',
                  value: model.range == value ? 'Current' : null,
                  selected: model.range == value,
                  onTap: () => model.setRange(value),
                ),
            ]),
            const SizedBox(height: Space.s20),
            Text('Grouping', style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s8),
            Rows([
              for (final (value, label) in usageGroupings)
                RowItem(
                  name: label,
                  description:
                      'One series entry per ${value == 'item' ? 'work item' : value}',
                  value: model.by == value ? 'Current' : null,
                  selected: model.by == value,
                  onTap: () => model.groupBy(value),
                ),
            ]),
            const SizedBox(height: Space.s20),
            Text('Audit kind', style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s8),
            Rows([
              RowItem(
                name: 'Every kind',
                description: 'The whole audit log, newest first',
                value: model.auditKind.isEmpty ? 'Current' : null,
                selected: model.auditKind.isEmpty,
                onTap: () => model.filterAudit(''),
              ),
              for (final kind in model.auditKinds)
                RowItem(
                  name: kind,
                  description: 'Only $kind records',
                  value: model.auditKind == kind ? 'Current' : null,
                  selected: model.auditKind == kind,
                  onTap: () => model.filterAudit(kind),
                ),
            ]),
          ],
        );
      case UsageRowKind.plan:
      case UsageRowKind.disk:
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Box(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  for (final (term, meaning) in row.facts) _Fact(term, meaning),
                ],
              ),
            ),
            const SizedBox(height: Space.s16),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn('Prune…', onTap: () => _prune(context)),
            ),
          ],
        );
      case UsageRowKind.spend:
      case UsageRowKind.series:
      case UsageRowKind.audit:
        return Box(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              for (final (term, meaning) in row.facts) _Fact(term, meaning),
            ],
          ),
        );
    }
  }

  /// Confirms the prune, naming what goes and what stays, and then runs it.
  Future<void> _prune(BuildContext context) async {
    final confirmed = await Sheet.show<bool>(
      context,
      Sheet(
        title: 'Prune the disk',
        actions: [Btn('Cancel', onTap: () => Navigator.maybePop(context))],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('Prune removes only what nothing refers to:'),
            const SizedBox(height: Space.s8),
            Text('· mirror checkouts no project names any more'),
            Text('· work directories whose agent is gone'),
            const SizedBox(height: Space.s8),
            Text('What a project, an agent or a pool still uses is kept.'),
            const SizedBox(height: Space.s16),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn.primary(
                'Prune',
                onTap: () => Navigator.maybePop(context, true),
              ),
            ),
          ],
        ),
      ),
    );
    if (confirmed != true) return;
    try {
      await model.prune();
    } catch (_) {
      // A prune the bridge refused freed nothing: the disk is read again so
      // the section says what the bridge says, rather than the tap's future
      // escaping unhandled.
      await model.load();
    }
  }
}

/// One named fact of a total, a series entry or a disk.
class _Fact extends StatelessWidget {
  const _Fact(this.term, this.meaning);

  final String term;
  final String meaning;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(term, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s2),
          Text(meaning, style: e.body),
        ],
      ),
    );
  }
}

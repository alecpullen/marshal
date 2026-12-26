import '../../model/disk_model.dart';
import '../../model/factory_review_stats_model.dart';
import '../../model/factory_settings_model.dart';
import '../../model/host_grants_model.dart';
import '../kit/kit.dart';
import 'disk_block.dart';
import 'host_grants_block.dart';

/// Settings' Factory section (F7 decision 7, queue plan 5): how many work items
/// this host works on at once — its lanes — as a stepper from one lane to the
/// host's agent slots, saved against the version it was read with.
///
/// A lane is one work item being worked on at a time. The host runs as many at
/// once as it has lanes and never more than it has agent slots, so the count
/// stops at the limit the bridge reports, which is written beside it.
///
/// It is the host's own Settings, so its owner also sees there the factory
/// work other homes are granted on this host, per origin and project, and can
/// grant it or revoke it (multi-host factory design H9, decision 4).
class FactorySection extends StatelessWidget {
  const FactorySection({
    super.key,
    required this.model,
    this.state,
    this.grants,
    this.reviewStats,
    this.disk,
  });

  /// The host's disk use and its prune, or null in a build that shows none.
  final DiskModel? disk;

  final FactorySettingsModel model;

  /// The state the shell knows, when it knows more than the model does.
  final StateKind? state;

  /// The factory work this host's owner grants other homes, or null in a
  /// build that hands the section none.
  final HostGrantsModel? grants;

  /// The per reviewer model review statistics, or null in a build that shows
  /// no table.
  final FactoryReviewStatsModel? reviewStats;

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: model,
      builder: (context, _) => PageBody(
        title: 'Factory',
        subtitle: 'How many work items this host works on at once',
        width: PageWidth.list,
        actions: const [],
        children: [
          ..._content(context),
          if (reviewStats case final reviewStats?) ...[
            const SizedBox(height: Space.s24),
            _reviewStats(context, reviewStats),
          ],
          if (disk case final disk?) ...[
            const SizedBox(height: Space.s24),
            DiskBlock(model: disk),
          ],
          if (grants case final grants?) ...[
            const SizedBox(height: Space.s24),
            HostGrantsBlock(model: grants, state: state),
          ],
        ],
      ),
    );
  }

  /// The lanes, or the §7 state that stands in for them.
  List<Widget> _content(BuildContext context) {
    final retry = StateAction('Read the settings again', onTap: model.load);
    switch (state) {
      case StateKind.loading:
        return const [
          StateMessage.loading(shape: LoadingShape.fields, lines: 3),
        ];
      case StateKind.empty:
        return [
          StateMessage.empty(
            message:
                'This host reports no agent slots, so no lane can run in it.',
            action: retry,
          ),
        ];
      case StateKind.error:
        return [
          StateMessage.error(
            message: model.error ?? 'The factory settings could not be read.',
            retry: retry,
          ),
        ];
      case StateKind.unauthorized:
        return const [StateMessage.unauthorized()];
      case StateKind.unavailable:
        return [
          StateMessage.unavailable(
            host: 'The daemon',
            lastSeen: 'a minute',
            action: retry,
          ),
        ];
      case StateKind.planned:
        return [
          StateMessage.planned(
            name: 'Factory',
            note: 'Lanes are not set on this host yet.',
          ),
        ];
      case StateKind.stale:
        return [
          const StateMessage.stale(age: 'a minute'),
          const SizedBox(height: Space.s16),
          ..._lanes(context),
        ];
      case null:
        break;
    }
    if (!model.loaded) {
      final error = model.error;
      if (error != null) {
        return [StateMessage.error(message: error, retry: retry)];
      }
      return const [StateMessage.loading(shape: LoadingShape.fields, lines: 3)];
    }
    return _lanes(context);
  }

  /// The sentence on what a lane is, then the stepper and what saves it.
  List<Widget> _lanes(BuildContext context) {
    final e = Ember.of(context);
    final chosen = model.chosen;
    final limit = model.ceiling;
    final slots = model.slotLimit;
    final reason = model.effectiveReason;
    final note = model.note;
    final failure = model.saveError;
    return [
      Text(
        'A lane works on one work item at a time. This host runs that many at '
        'once, and never more than its agent slots can hold.',
        style: e.body.tint(e.muted),
      ),
      const SizedBox(height: Space.s20),
      Box(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text('Lanes', style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s8),
            Wrap(
              crossAxisAlignment: WrapCrossAlignment.center,
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [
                IconBtn(
                  Glyphs.minus,
                  tooltip: 'One lane fewer',
                  onTap: chosen > 1 ? () => model.choose(chosen - 1) : null,
                ),
                Text('$chosen', style: e.title),
                IconBtn(
                  Glyphs.plus,
                  tooltip: 'One lane more',
                  onTap: chosen < limit ? () => model.choose(chosen + 1) : null,
                ),
                Text(_rangeWords(limit, slots), style: e.body.tint(e.muted)),
              ],
            ),
            if (reason != null) ...[
              const SizedBox(height: Space.s8),
              Text(reason, style: e.small.tint(e.muted)),
            ],
          ],
        ),
      ),
      // The lanes the home stores per host: the operator sets each host's
      // count here on the home (multi-host factory design H6, H9 decision 5).
      // The block is drawn even when the home stores none yet, so a host's
      // lanes can be added for a host the home has not stored.
      const SizedBox(height: Space.s16),
      Box(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text('Lanes per host', style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s8),
            if (model.hostLaneHosts.isEmpty) ...[
              Text(
                'No host has its own lanes yet. Add one below, or the count '
                'above is the one this home runs.',
                style: e.small.tint(e.muted),
              ),
              const SizedBox(height: Space.s8),
            ],
            for (final host in model.hostLaneHosts) ...[
              Wrap(
                crossAxisAlignment: WrapCrossAlignment.center,
                spacing: Space.s8,
                runSpacing: Space.s8,
                children: [
                  Text(host, style: e.bodyStrong),
                  IconBtn(
                    Glyphs.minus,
                    tooltip: 'One lane fewer on $host',
                    onTap: model.hostLaneChosen(host) > 1
                        ? () => model.chooseHostLane(
                            host,
                            model.hostLaneChosen(host) - 1,
                          )
                        : null,
                  ),
                  Text('${model.hostLaneChosen(host)}', style: e.title),
                  IconBtn(
                    Glyphs.plus,
                    tooltip: 'One lane more on $host',
                    onTap: model.hostLaneChosen(host) < limit
                        ? () => model.chooseHostLane(
                            host,
                            model.hostLaneChosen(host) + 1,
                          )
                        : null,
                  ),
                ],
              ),
              const SizedBox(height: Space.s8),
            ],
            _AddHostLanes(model: model),
          ],
        ),
      ),
      const SizedBox(height: Space.s16),
      Align(
        alignment: Alignment.centerLeft,
        child: Btn.primary(
          model.saving ? 'Saving…' : 'Save the lanes',
          onTap:
              (model.hasUnsavedEdits || model.hasUnsavedHostEdits) &&
                  !model.saving
              ? model.save
              : null,
          reason: model.hasUnsavedEdits || model.hasUnsavedHostEdits
              ? null
              : 'Nothing has changed',
        ),
      ),
      if (note != null) ...[
        const SizedBox(height: Space.s12),
        Text(note, style: e.small.tint(e.muted)),
      ],
      if (failure != null) ...[
        const SizedBox(height: Space.s12),
        Text(failure, style: e.small.tint(e.err)),
      ],
      // The host's provider pools and caps: a bridge that omits pool support
      // carries none, and the section then shows the lanes alone.
      if (model.hasPools) ...[
        const SizedBox(height: Space.s24),
        ..._pools(context),
      ],
    ];
  }

  /// The Settings › Factory review-stats table: each reviewer model is one row
  /// with reviews, sends back per review, clean %, fixed %, CI escapes, and
  /// median and p90 as `Xm`. It renders loading, empty, stale, error and
  /// unavailable with `StateMessage`.
  Widget _reviewStats(
    BuildContext context,
    FactoryReviewStatsModel model,
  ) => AnimatedBuilder(
    animation: model,
    builder: (context, _) {
      final e = Ember.of(context);
      final retry = StateAction(
        'Read the review statistics again',
        onTap: model.load,
      );
      final children = <Widget>[];
      switch (model.state) {
        case FactoryReviewStatsState.loading:
          children.add(const StateMessage.loading(lines: 3));
        case FactoryReviewStatsState.empty:
          children.add(
            StateMessage.empty(
              message: 'No reviewer model has reviews in this window.',
              action: retry,
            ),
          );
        case FactoryReviewStatsState.error:
          children.add(
            StateMessage.error(
              message:
                  model.error ?? 'The review statistics could not be read.',
              retry: retry,
            ),
          );
        case FactoryReviewStatsState.unavailable:
          children.add(
            StateMessage.unavailable(
              host: 'The daemon',
              lastSeen: 'a minute',
              action: retry,
            ),
          );
        case FactoryReviewStatsState.unauthorized:
          children.add(const StateMessage.unauthorized());
        case FactoryReviewStatsState.stale:
          children.add(const StateMessage.stale(age: 'a minute'));
          children.add(const SizedBox(height: Space.s16));
          children.addAll(_reviewStatsRows(context, model.stats));
        case FactoryReviewStatsState.planned:
          children.add(
            const StateMessage.planned(
              name: 'Review statistics',
              note: 'Review statistics are not shown on this host yet.',
            ),
          );
        case null:
          children.addAll(_reviewStatsRows(context, model.stats));
      }
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text('Reviewer models', style: e.title),
          const SizedBox(height: Space.s8),
          Text(
            'How each reviewer model\'s reviews perform over the last 7 days.',
            style: e.body.tint(e.muted),
          ),
          const SizedBox(height: Space.s12),
          ...children,
        ],
      );
    },
  );

  List<Widget> _reviewStatsRows(
    BuildContext context,
    List<FactoryReviewStats> stats,
  ) {
    final e = Ember.of(context);
    return [
      for (final stat in stats) ...[
        Box(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(stat.model, style: e.bodyStrong),
              const SizedBox(height: Space.s8),
              PropertyList(
                properties: [
                  Property('Reviews', '${stat.reviews}'),
                  Property(
                    'Sends back / review',
                    stat.sendBackPerReview.toStringAsFixed(2),
                    mono: true,
                  ),
                  Property('Clean', _percentWords(stat.cleanRate), mono: true),
                  Property('Fixed', _percentWords(stat.fixedRate), mono: true),
                  Property('CI escapes', '${stat.ciEscapes}', mono: true),
                  Property(
                    'Median',
                    '${(stat.medianSeconds / 60).round()}m',
                    mono: true,
                  ),
                  Property(
                    'P90',
                    '${(stat.p90Seconds / 60).round()}m',
                    mono: true,
                  ),
                ],
              ),
            ],
          ),
        ),
        const SizedBox(height: Space.s12),
      ],
    ];
  }

  static String _percentWords(double value) => '${(value * 100).round()}%';

  /// The host's provider pools and per-profile caps (factory provider pools
  /// design): each pool's ordered routes, and each capped profile's turns,
  /// requests and capacity error codes.
  List<Widget> _pools(BuildContext context) {
    final e = Ember.of(context);
    final caps = model.providerBudgetLines;
    return [
      Text(
        'Implementer pools. A turn takes the first route whose provider has '
        'room: the primary first, then the overflow.',
        style: e.body.tint(e.muted),
      ),
      for (final pool in model.providerPools) ...[
        const SizedBox(height: Space.s20),
        Box(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(pool.name, style: e.small.tint(e.muted)),
              const SizedBox(height: Space.s8),
              for (final route in pool.routes) ...[
                Text(
                  route.thinking == null || route.thinking!.isEmpty
                      ? route.model
                      : '${route.model} · ${route.thinking}',
                  style: e.body,
                ),
                const SizedBox(height: Space.s4),
              ],
            ],
          ),
        ),
      ],
      if (caps.isNotEmpty) ...[
        const SizedBox(height: Space.s20),
        Box(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text('Provider caps', style: e.small.tint(e.muted)),
              const SizedBox(height: Space.s8),
              for (final cap in caps) ...[
                Text(cap, style: e.body),
                const SizedBox(height: Space.s4),
              ],
            ],
          ),
        ),
      ],
    ];
  }

  /// What the count on screen may go up to: the slots, when a lane may take one,
  /// and otherwise the fewer lanes those slots can run, with the slots named so
  /// the smaller number is not a mystery.
  static String _rangeWords(int ceiling, int slots) {
    if (ceiling == slots) {
      return slots == 1 ? 'of 1 agent slot' : 'of $slots agent slots';
    }
    final lanes = ceiling == 1 ? '1 lane' : '$ceiling lanes';
    return 'of $lanes on $slots agent ${slots == 1 ? 'slot' : 'slots'}';
  }
}

/// Adds a host's lanes the home stores none for yet (multi-host factory
/// design H6, H9 decision 5): the home's operator names a host — one a
/// multi-host home has not stored lanes for, or any host on a home that
/// stores no per-host lanes at all — and its count starts at one lane, which
/// the section's own steppers then change.
class _AddHostLanes extends StatefulWidget {
  const _AddHostLanes({required this.model});

  final FactorySettingsModel model;

  @override
  State<_AddHostLanes> createState() => _AddHostLanesState();
}

class _AddHostLanesState extends State<_AddHostLanes> {
  final _host = TextEditingController();

  @override
  void dispose() {
    _host.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final model = widget.model;
    final name = _host.text.trim();
    final ready =
        name.isNotEmpty && !model.hostLaneHosts.contains(name) && !model.saving;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Field(
          label: 'Host',
          hint: 'a host this home names',
          controller: _host,
          enabled: !model.saving,
          onChanged: (_) => setState(() {}),
          onSubmitted: (_) {
            if (ready) _add();
          },
        ),
        const SizedBox(height: Space.s8),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            'Add the host\'s lanes',
            onTap: ready ? _add : null,
            reason: ready
                ? null
                : model.saving
                ? 'The lanes are being saved'
                : name.isEmpty
                ? 'Type a host name first'
                : 'That host already has lanes here',
          ),
        ),
      ],
    );
  }

  void _add() {
    widget.model.addHostLane(_host.text);
    _host.clear();
    setState(() {});
  }
}

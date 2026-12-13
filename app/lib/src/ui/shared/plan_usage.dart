import 'package:flutter/foundation.dart' show setEquals;

import '../../model/age.dart';
import '../../model/plan_usage_model.dart';
import '../kit/kit.dart';

/// Watches the plan readings of [hosts] while it is mounted: the model reads
/// them once and again each minute, and stops when no view is open (subscription
/// usage design decision 1).
///
/// One of these is mounted at a time — a Settings section, or the Overview —
/// because a place is drawn one at a time, so closing it stops the reads.
class PlanUsageScope extends StatefulWidget {
  const PlanUsageScope({
    super.key,
    required this.model,
    required this.hosts,
    required this.child,
  });

  /// The readings to watch. Null draws [child] without watching anything: a
  /// build with no bridge reads nothing rather than promising a reading.
  final PlanUsageModel? model;

  final Set<String> hosts;
  final Widget child;

  @override
  State<PlanUsageScope> createState() => _PlanUsageScopeState();
}

class _PlanUsageScopeState extends State<PlanUsageScope> {
  @override
  void initState() {
    super.initState();
    widget.model?.watch(widget.hosts, owner: this);
  }

  @override
  void didUpdateWidget(PlanUsageScope old) {
    super.didUpdateWidget(old);
    if (old.model != widget.model) {
      old.model?.stop(owner: this);
      widget.model?.watch(widget.hosts, owner: this);
      return;
    }
    if (!setEquals(old.hosts, widget.hosts)) {
      widget.model?.watch(widget.hosts, owner: this);
    }
  }

  @override
  void dispose() {
    widget.model?.stop(owner: this);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => widget.child;
}

/// One provider's plan, drawn from a reading (design decision 2): one meter per
/// window, a line per balance, and the reading's age.
///
/// A stale reading keeps its numbers under the kit's stale treatment, and an
/// error is a line beside the last good numbers — never a reason to hide them.
class PlanUsageCard extends StatelessWidget {
  const PlanUsageCard({
    super.key,
    required this.reading,
    required this.now,
    this.showHost = false,
  });

  final PlanReading reading;

  /// What a relative age and a reset time are measured against.
  final DateTime now;

  /// Name the host beside the provider, where more than one is in scope.
  final bool showHost;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final stale = reading.staleAt(now);
    final age = stale ? null : planAgeWords(reading, now);
    final observed = reading.observedAt;
    final lines = [
      for (final balance in reading.balances) balance.words,
    ];
    return Box(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  reading.provider,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.bodyStrong,
                ),
              ),
              const SizedBox(width: Space.s8),
              if (reading.plan case final plan? when plan.isNotEmpty)
                Pill(plan),
            ],
          ),
          if (showHost) ...[
            const SizedBox(height: Space.s2),
            Text(reading.host, style: e.small.tint(e.muted)),
          ],
          if (stale && observed != null) ...[
            const SizedBox(height: Space.s8),
            StateMessage.stale(age: relativeAge(observed, now)),
          ],
          for (final window in reading.windows) ...[
            const SizedBox(height: Space.s12),
            Meter(
              label: window.meterLabel(now),
              value: window.share,
              fraction: window.fraction,
            ),
          ],
          for (final line in lines) ...[
            const SizedBox(height: Space.s6),
            Text(line, style: e.monoSmall.tint(e.muted)),
          ],
          if (age != null) ...[
            const SizedBox(height: Space.s8),
            Text('Read $age ago', style: e.small.tint(e.muted)),
          ],
          if (reading.error case final sentence? when sentence.isNotEmpty) ...[
            const SizedBox(height: Space.s8),
            Text(
              'The last read failed: $sentence',
              style: e.small.tint(e.err),
            ),
          ],
        ],
      ),
    );
  }
}

/// Every reading that reports something, one [PlanUsageCard] each, under an
/// optional section label (design decision 3). A reading that reports nothing
/// draws nothing: the Studio never draws an empty meter (decision 5).
class PlanUsagePlans extends StatelessWidget {
  const PlanUsagePlans({
    super.key,
    required this.readings,
    required this.now,
    this.title,
    this.showHost = false,
  });

  final List<PlanReading> readings;
  final DateTime now;

  /// The group's label. Null draws the cards with no label above them.
  final String? title;

  final bool showHost;

  @override
  Widget build(BuildContext context) {
    final shown = [
      for (final reading in readings)
        if (reading.reports) reading,
    ];
    if (shown.isEmpty) return const SizedBox.shrink();
    final title = this.title;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (title != null) ...[
          Label(title),
          const SizedBox(height: Space.s8),
        ],
        for (var i = 0; i < shown.length; i++) ...[
          if (i > 0) const SizedBox(height: Space.s8),
          PlanUsageCard(
            reading: shown[i],
            now: now,
            showHost: showHost,
          ),
        ],
      ],
    );
  }
}

/// The Overview's warning for each window at or above the threshold
/// (design decision 4): the provider, the host and the reset, and a way into
/// the Connections section that holds the readings.
class PlanUsageWarnings extends StatelessWidget {
  const PlanUsageWarnings({
    super.key,
    required this.warnings,
    required this.now,
    this.onOpen,
  });

  final List<PlanWarning> warnings;
  final DateTime now;

  /// Opens the host's Connections section. Null draws the warning as a fact.
  final void Function(String host)? onOpen;

  @override
  Widget build(BuildContext context) {
    if (warnings.isEmpty) return const SizedBox.shrink();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (var i = 0; i < warnings.length; i++) ...[
          if (i > 0) const SizedBox(height: Space.s8),
          _Warning(warning: warnings[i], now: now, onOpen: onOpen),
        ],
      ],
    );
  }
}

class _Warning extends StatelessWidget {
  const _Warning({
    required this.warning,
    required this.now,
    required this.onOpen,
  });

  final PlanWarning warning;
  final DateTime now;
  final void Function(String host)? onOpen;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final reading = warning.reading;
    final window = warning.window;
    final reset = window.resetAt;
    final host = reading.host;
    final open = onOpen;
    return Box(
      tone: BoxTone.attention,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            '${reading.provider} is at ${window.share} of its ${window.label} '
            'window on $host',
            style: e.body,
          ),
          const SizedBox(height: Space.s2),
          Text(
            reset == null
                ? 'The provider reports no reset time'
                : 'Resets ${resetWords(reset, now)}',
            style: e.small.tint(e.muted),
          ),
          if (open != null) ...[
            const SizedBox(height: Space.s12),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn('Open Connections', onTap: () => open(host)),
            ),
          ],
        ],
      ),
    );
  }
}

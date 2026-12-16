import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';

/// The state of an item's usage section on its screen.
enum FactoryUsageKind { loading, empty, ready, stale, error, unavailable }

/// One row of the item's cost and time breakdown: a phase or a journal fact.
@immutable
class FactoryUsageRow {
  const FactoryUsageRow({
    required this.name,
    required this.description,
    required this.value,
  });

  final String name;
  final String description;
  final String value;
}

/// One item's measured usage, projected for the Studio.
///
/// The estimate is in micro-USD and is never a billed total; an unpriced model
/// reads "Unpriced" rather than free, and each gap the bridge reported is a
/// note so partial numbers never read as complete.
@immutable
class FactoryUsageView {
  const FactoryUsageView({
    required this.kind,
    this.rows = const [],
    this.totalDescription = '',
    this.totalValue = '',
    this.notes = const [],
    this.staleAge,
    this.failure,
    this.reason,
  });

  const FactoryUsageView.loading()
    : kind = FactoryUsageKind.loading,
      rows = const [],
      totalDescription = '',
      totalValue = '',
      notes = const [],
      staleAge = null,
      failure = null,
      reason = null;

  const FactoryUsageView.unavailable({
    this.reason = 'This bridge does not report item usage.',
  }) : kind = FactoryUsageKind.unavailable,
       rows = const [],
       totalDescription = '',
       totalValue = '',
       notes = const [],
       staleAge = null,
       failure = null;

  const FactoryUsageView.error(this.failure)
    : kind = FactoryUsageKind.error,
      rows = const [],
      totalDescription = '',
      totalValue = '',
      notes = const [],
      staleAge = null,
      reason = null;

  factory FactoryUsageView.of(
    FactoryItemUsage usage, {
    bool stale = false,
    String? staleAge,
  }) {
    final rows = <FactoryUsageRow>[
      for (final phase in usage.phases)
        FactoryUsageRow(
          name: factoryUsagePhaseLabel(phase.phase),
          description: factoryUsageTotalsDescription(phase.totals),
          value: factoryUsageTotalsValue(phase.totals),
        ),
      ...factoryUsageTimelineRows(usage.timeline),
    ];
    final hasUsage =
        usage.totals.turns > 0 ||
        (usage.totals.synthesisCalls ?? 0) > 0 ||
        usage.phases.isNotEmpty;
    return FactoryUsageView(
      kind: stale
          ? FactoryUsageKind.stale
          : (hasUsage ? FactoryUsageKind.ready : FactoryUsageKind.empty),
      rows: rows,
      totalDescription: factoryUsageTotalsDescription(usage.totals),
      totalValue: factoryUsageTotalsValue(usage.totals),
      notes: factoryUsageNotes(usage.totals, usage.gaps),
      staleAge: staleAge,
    );
  }

  final FactoryUsageKind kind;
  final List<FactoryUsageRow> rows;
  final String totalDescription;
  final String totalValue;
  final List<String> notes;
  final String? staleAge;
  final String? failure;
  final String? reason;
}

/// Formats a micro-USD estimate for a person: sub-cent estimates keep their
/// precision ("\$0.0015"), a whole amount keeps two decimals ("\$0.25"), and
/// the value is an estimate rather than a billed total.
String formatUsageMicroUSD(int micro) {
  final negative = micro < 0;
  final value = negative ? -micro : micro;
  final major = value ~/ 1000000;
  final remainder = value % 1000000;
  final sign = negative ? '-' : '';
  if (remainder == 0) return '$sign\$$major.00';
  var fraction = remainder.toString().padLeft(6, '0');
  while (fraction.length > 2 && fraction.endsWith('0')) {
    fraction = fraction.substring(0, fraction.length - 1);
  }
  return '$sign\$$major.$fraction';
}

/// Formats a measured duration compactly: "400ms", "1.2s", "3m 20s", "2h".
String formatUsageDurationMs(int ms) {
  if (ms <= 0) return '0s';
  if (ms < 1000) return '${ms}ms';
  if (ms < 60000) {
    final seconds = (ms / 1000).toStringAsFixed(1);
    final trimmed = seconds.endsWith('.0')
        ? seconds.substring(0, seconds.length - 2)
        : seconds;
    return '${trimmed}s';
  }
  final totalSeconds = ms ~/ 1000;
  final hours = totalSeconds ~/ 3600;
  final minutes = (totalSeconds % 3600) ~/ 60;
  final seconds = totalSeconds % 60;
  if (hours > 0) {
    return minutes == 0 ? '${hours}h' : '${hours}h ${minutes}m';
  }
  return seconds == 0 ? '${minutes}m' : '${minutes}m ${seconds}s';
}

/// A phase's name in words.
String factoryUsagePhaseLabel(String phase) => switch (phase) {
  'implement' => 'Implementation',
  'review' => 'Review',
  'synthesis' => 'Report synthesis',
  'unattributed' => 'Unattributed',
  _ => phase,
};

/// What one totals bucket counts, in words: turns, synthesis calls, measured
/// requests and the partial marks that say a number excludes something.
String factoryUsageTotalsDescription(FactoryUsageTotals totals) {
  final parts = <String>[];
  if (totals.turns > 0) {
    parts.add(totals.turns == 1 ? '1 turn' : '${totals.turns} turns');
  }
  final synthesis = totals.synthesisCalls ?? 0;
  if (synthesis > 0) {
    parts.add(synthesis == 1 ? '1 synthesis' : '$synthesis syntheses');
  }
  final requestsPartial = totals.requestsPartial ?? false;
  parts.add(
    requestsPartial
        ? '${totals.requests}+ requests'
        : (totals.requests == 1 ? '1 request' : '${totals.requests} requests'),
  );
  if (totals.tokensPartial ?? false) parts.add('partial tokens');
  final unpriced = totals.unpricedTurns ?? 0;
  if (unpriced > 0) {
    parts.add(unpriced == 1 ? '1 unpriced' : '$unpriced unpriced');
  }
  return parts.join(' · ');
}

/// One bucket's estimate and measured time: "Unpriced · 1.2s" when the model
/// has no known price, otherwise the micro-USD estimate and the duration.
String factoryUsageTotalsValue(FactoryUsageTotals totals) {
  final unpriced = totals.unpricedTurns ?? 0;
  final String cost;
  if (totals.costMicroUSD != 0) {
    cost = formatUsageMicroUSD(totals.costMicroUSD);
  } else if (unpriced > 0) {
    cost = 'Unpriced';
  } else {
    cost = formatUsageMicroUSD(0);
  }
  final costText = unpriced > 0 && totals.costMicroUSD != 0
      ? '$cost + $unpriced unpriced'
      : cost;
  return '$costText · ${formatUsageDurationMs(totals.durationMs)}';
}

/// The journal-time facts the read projected: CI wait, pre-push check time and
/// failures, and recorded repairs with their causes.
List<FactoryUsageRow> factoryUsageTimelineRows(FactoryUsageTimeline timeline) {
  final rows = <FactoryUsageRow>[];
  if (timeline.ciWaitSeconds > 0) {
    rows.add(
      FactoryUsageRow(
        name: 'CI wait',
        description: 'Waiting on the forge checks',
        value: formatUsageDurationMs(timeline.ciWaitSeconds * 1000),
      ),
    );
  }
  final prePushMillis = timeline.prePushMillis ?? 0;
  final prePushFailures = timeline.prePushFailures ?? 0;
  if (prePushMillis > 0 || prePushFailures > 0) {
    final parts = <String>[
      if (prePushMillis > 0) formatUsageDurationMs(prePushMillis),
      if (prePushFailures > 0)
        prePushFailures == 1 ? '1 failure' : '$prePushFailures failures',
    ];
    rows.add(
      FactoryUsageRow(
        name: 'Pre-push check',
        description: 'The check before a push',
        value: parts.join(' · '),
      ),
    );
  }
  final repairs = timeline.repairs ?? 0;
  if (repairs > 0) {
    final causes = timeline.repairCauses ?? const [];
    final causeText = causes.isEmpty
        ? ''
        : ' · ${causes.map((cause) => '${cause.kind} ×${cause.count}').join(', ')}';
    rows.add(
      FactoryUsageRow(
        name: 'Repairs',
        description: 'Recorded in the journal',
        value: '$repairs$causeText',
      ),
    );
  }
  return rows;
}

/// What the usage read could not measure, in plain words. Each note is a gap
/// the numbers above exclude or mark partial, so a missing count or price
/// never reads as a zero.
List<String> factoryUsageNotes(
  FactoryUsageTotals totals,
  FactoryUsageGaps gaps,
) {
  final notes = <String>[];
  final unknownRequests = gaps.unknownRequestTurns ?? 0;
  if (unknownRequests > 0) {
    notes.add(
      'Request counts are unknown for $unknownRequests '
      '${unknownRequests == 1 ? 'turn' : 'turns'}; the request total is partial.',
    );
  } else if (totals.requestsPartial ?? false) {
    notes.add('The request total is partial: some turns were not measured.');
  }
  final missingUsage = gaps.missingUsageRequests ?? 0;
  if (missingUsage > 0) {
    notes.add(
      '$missingUsage observed ${missingUsage == 1 ? 'request' : 'requests'} '
      'reported no token usage; token totals are partial.',
    );
  } else if (totals.tokensPartial ?? false) {
    notes.add('Token totals are partial: some requests reported no usage.');
  }
  final unpriced = gaps.unpricedTurns ?? 0;
  if (unpriced > 0) {
    notes.add(
      '$unpriced ${unpriced == 1 ? 'turn has' : 'turns have'} no known price; '
      'their cost is not included in the estimate.',
    );
  }
  final unattributed = gaps.unattributedTurns ?? 0;
  if (unattributed > 0) {
    notes.add(
      '$unattributed manual or older '
      '${unattributed == 1 ? 'turn is' : 'turns are'} charged to no effect.',
    );
  }
  final stale = gaps.staleTurns ?? 0;
  if (stale > 0) {
    notes.add(
      '$stale ${stale == 1 ? 'turn' : 'turns'} ran under an older approval '
      'revision; they are still counted.',
    );
  }
  return notes;
}

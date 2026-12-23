// The one warning a work item's row says, chosen and worded from the bridge's
// early warnings. Pure model code.

import '../client/factory_summary.dart' show FactorySignalInfo;

export '../client/factory_summary.dart' show FactorySignalInfo;

/// A row's warning in words. [usual] is set for a turn running long alone: the
/// part of it that says what is usual, which the row draws apart.
typedef RowWarningWords = ({String words, String? usual});

/// The one warning [signals] make a row say, or null when there are none: the
/// most serious, and among those as serious a turn running long, then a
/// repeated finding, then the last repair round.
///
/// A daemon that sends a warning without its facts has its sentence said as it
/// is.
RowWarningWords? rowWarningOf(List<FactorySignalInfo> signals) {
  if (signals.isEmpty) return null;
  int kindRank(FactorySignalInfo s) => switch (s.kind) {
    'slow_turn' => 0,
    'finding_repeat' => 1,
    'round_budget' => 2,
    _ => 3,
  };
  final first = signals.reduce((a, b) {
    if (a.warn != b.warn) return a.warn ? a : b;
    final kind = kindRank(a).compareTo(kindRank(b));
    if (kind != 0) return kind < 0 ? a : b;
    // Of two repeated findings, the one raised more often.
    return b.reviews > a.reviews ? b : a;
  });
  return switch (first.kind) {
    'slow_turn' when first.elapsedMinutes > 0 && first.usualMinutes > 0 => (
      words: '${_doing(first.role)} for ${_minutes(first.elapsedMinutes)}',
      usual: 'usually ${_minutes(first.usualMinutes)}',
    ),
    'finding_repeat' when first.reviews > 0 => (
      words: 'same finding in ${first.reviews} reviews',
      usual: null,
    ),
    'round_budget' => (words: 'last repair round', usual: null),
    _ => (words: first.text, usual: null),
  };
}

String _doing(String role) => switch (role) {
  'reviewer' => 'Reviewing',
  'implementer' => 'Implementing',
  _ => 'Working',
};

String _minutes(int minutes) {
  final hours = minutes ~/ 60;
  final rest = minutes % 60;
  if (hours == 0) return '${rest}m';
  return rest == 0 ? '${hours}h' : '${hours}h ${rest}m';
}

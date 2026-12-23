// The one warning a work item's row says, chosen and worded from the bridge's
// early warnings. Pure model code.

import '../client/factory_summary.dart' show FactorySignalInfo;

export '../client/factory_summary.dart' show FactorySignalInfo;

/// A row's warning in words. [usual] and [time] are set for a turn running
/// long alone: the part that says what is usual, which the row draws apart,
/// and how long it has run without saying who is doing what, for a row too
/// narrow for [words].
typedef RowWarningWords = ({String words, String? usual, String? time});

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
      time: _minutes(first.elapsedMinutes),
    ),
    'finding_repeat' when first.reviews > 0 => (
      words: 'same finding in ${first.reviews} reviews',
      usual: null,
      time: null,
    ),
    'round_budget' => (words: 'last repair round', usual: null, time: null),
    _ => (words: first.text, usual: null, time: null),
  };
}

/// Everything [signals] warn of, in whole sentences, for the item's own page:
/// in the bridge's order, and in the rows' words. The repeated findings are
/// one sentence, as the facts do not tell one from another.
///
/// A warning sent without its facts has the daemon's own words made a
/// sentence.
List<String> signalSentences(List<FactorySignalInfo> signals) {
  final repeats = [
    for (final s in signals)
      if (s.kind == 'finding_repeat' && s.reviews > 0) s.reviews,
  ];
  var saidRepeats = false;
  final out = <String>[];
  for (final s in signals) {
    switch (s.kind) {
      case 'slow_turn' when s.elapsedMinutes > 0 && s.usualMinutes > 0:
        out.add(
          '${_doing(s.role)} for ${_minutes(s.elapsedMinutes)}. '
          'This usually takes ${_minutes(s.usualMinutes)}.',
        );
      case 'finding_repeat' when s.reviews > 0:
        if (saidRepeats) continue;
        saidRepeats = true;
        final most = repeats.reduce((a, b) => a > b ? a : b);
        out.add(
          repeats.length == 1
              ? 'The same finding has come back in $most reviews.'
              : '${repeats.length} findings have come back, '
                    'in as many as $most reviews.',
        );
      case 'round_budget':
        out.add('This is the last repair round.');
      default:
        final text = s.text.trim();
        if (text.isEmpty) continue;
        out.add(
          '${text[0].toUpperCase()}${text.substring(1)}'
          '${text.endsWith('.') ? '' : '.'}',
        );
    }
  }
  return out;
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

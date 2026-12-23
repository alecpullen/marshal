import 'package:flutter/foundation.dart';

import 'contract.g.dart';

/// One item a list carried that this Studio could not decode.
///
/// It keeps the raw id and title when the JSON carried them, and the decoding
/// error, so one unreadable item is one row on the Floor rather than an empty
/// list.
class UnreadableFactoryItem {
  const UnreadableFactoryItem({
    required this.id,
    this.title = '',
    required this.error,
  });

  /// The id the raw JSON named, or "" when it carried none.
  final String id;

  /// The title the raw JSON named, or "" when it carried none.
  final String title;

  /// Why the item could not be decoded.
  final String error;
}

/// One early warning on an item: its kind, the bridge's words, and whether it
/// is a warning (severity "warn") or info.
///
/// The rest are the facts [text] words, each on the kind it belongs to and
/// empty or zero from a daemon that sends none: who is running a slow turn,
/// for how long and how long it usually takes, and how many reviews raised a
/// repeated finding.
@immutable
class FactorySignalInfo {
  const FactorySignalInfo({
    required this.kind,
    required this.text,
    this.warn = false,
    this.role = '',
    this.elapsedMinutes = 0,
    this.usualMinutes = 0,
    this.reviews = 0,
  });

  final String kind;
  final String text;
  final bool warn;
  final String role;
  final int elapsedMinutes;
  final int usualMinutes;
  final int reviews;
}

/// The answer to a read of the summary list.
class FactoryItemList {
  const FactoryItemList({
    required this.items,
    required this.etag,
    this.closedWorkerIDs = const {},
    this.unreadable = const [],
    this.signals = const {},
    this.unchanged = false,
  });

  /// The items, each read from its summary. Empty when [unchanged].
  final List<FactoryItem> items;

  /// Each item's early warnings, keyed by item id.
  final Map<String, List<FactorySignalInfo>> signals;

  /// The items in the answer that this Studio could not decode, beside the
  /// readable ones.
  final List<UnreadableFactoryItem> unreadable;

  /// The list's validator, to name back on the next read. Empty when the
  /// bridge sent none.
  final String etag;

  /// The agents that were workers of the closed items the list leaves out: they
  /// are still the factory's own agents.
  final Set<String> closedWorkerIDs;

  /// The bridge still holds the list the caller named: nothing was sent, and
  /// the caller keeps what it has.
  final bool unchanged;
}

/// One page of closed items.
class FactoryItemPageRead {
  const FactoryItemPageRead({
    required this.items,
    required this.unreadable,
    required this.nextBefore,
    required this.total,
  });

  final List<FactoryItem> items;

  /// The items on this page that this Studio could not decode.
  final List<UnreadableFactoryItem> unreadable;

  /// The cursor for the next page, empty on the last.
  final String nextBefore;

  /// How many closed items the bridge holds.
  final int total;
}

/// Reads one summary as the item shape the models draw from.
///
/// A summary (contract.FactoryItemSummary) has an item's fields with the heavy
/// ones cut down, so it parses as an item once what was cut is stood in for:
///
///  * `rounds` holds the latest round only and `roundCount` says how many
///    there are. The earlier ones become empty placeholder rounds, numbered,
///    so a model that counts rounds or reads the latest one gets the truth;
///    nothing that reads an earlier round's content belongs on a list.
///  * `planHead` and `planTasks` stand for the plan text: the first line that
///    is not a heading, then a `## Task N` heading per task, which is all a
///    list reads of a plan (its summary line and its task count). They are set
///    as the plan of the draft and of the latest approval.
///
/// A record without those fields (a whole item, from a bridge that predates
/// the summary view) is read as it is.
Map<String, dynamic> hydrateFactorySummary(Map<String, dynamic> json) {
  final out = Map<String, dynamic>.of(json);
  final count = (json['roundCount'] as num?)?.toInt();
  final rounds = (json['rounds'] as List<dynamic>?) ?? const [];
  if (count != null && count > rounds.length) {
    final missing = count - rounds.length;
    out['rounds'] = [
      for (var n = 1; n <= missing; n++) _placeholderRound(n),
      ...rounds,
    ];
  }
  final head = json['planHead'];
  if (head is String) {
    final tasks = (json['planTasks'] as List<dynamic>?) ?? const [];
    final plan = [
      head,
      for (final n in tasks) '## Task $n',
    ].where((line) => line.isNotEmpty).join('\n');
    final draft = json['draft'];
    if (draft is Map<String, dynamic>) {
      out['draft'] = {...draft, 'plan': plan};
    }
    final approvals = json['approvals'];
    if (approvals is List<dynamic> && approvals.isNotEmpty) {
      out['approvals'] = [
        for (var i = 0; i < approvals.length; i++)
          i == approvals.length - 1
              ? {...(approvals[i] as Map<String, dynamic>), 'plan': plan}
              : approvals[i],
      ];
    }
  }
  return out;
}

Map<String, dynamic> _placeholderRound(int number) => {
  'number': number,
  'approvalRevision': 0,
  'implementEffectId': '',
  'baseSha': '',
  'headSha': '',
  'treeSha': '',
  'ci': null,
  'implementation': null,
  'review': null,
  'startedAt': '',
  'finishedAt': '',
};

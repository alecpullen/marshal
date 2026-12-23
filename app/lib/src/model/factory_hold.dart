/// One person or agent has a work item (factory hold D1 to D18): who it is, in
/// words, what the caller may do about it, and why the rest is refused.
///
/// The bridge is the rule (`web/bridge/factory_hold.go`); this only words it.
library;

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'age.dart';

export '../client/contract.g.dart' show Actor, FactoryReleaseMode;

/// What a list groups held items under (D8).
const heldGroupTitle = 'Held';

/// What a held item's chip says.
const heldWord = 'Held';

/// Why a control that would start the factory is disabled for the owner (D7).
const releaseFirstNote =
    'Release the hold first: this would start the factory on the item';

/// What the Studio says where nobody is named (D16).
const namesOffWords =
    'Names are off, so the factory cannot tell who holds an item. An unnamed '
    'reader may Release or Extend it, and is asked to confirm.';

/// How to name the people who use this Studio (who-did-what D1).
const turnNamesOnWords =
    'To turn names on, set web_identity_header under [daemon] to the header '
    'your proxy sends, then restart the daemon. docs/DEPLOYMENT.md has the '
    'setup.';

/// Whether [owner] is [caller], by the bridge's own rule
/// (`factoryHoldOwnedBy`): an unnamed owner matches nobody.
bool holdOwnedBy(Actor owner, Actor caller) {
  if (owner.kind != caller.kind) return false;
  if (owner.kind == 'owner') return true;
  if (ownerUnnamed(owner)) return false;
  return owner.name == caller.name;
}

/// Whether a hold's owner has no name to be told apart by. The owner and the
/// factory are named by their kind, so neither is unnamed (matching
/// `factoryHoldUnnamedPair`).
bool ownerUnnamed(Actor owner) =>
    owner.kind != 'owner' &&
    owner.kind != 'factory' &&
    (owner.kind == 'unidentified' || (owner.name ?? '').trim().isEmpty);

/// Who holds [hold], as words that follow "Held by".
String holderWords(FactoryItemHold hold) {
  final owner = hold.owner;
  if (owner.kind == 'owner') return 'the owner';
  if (ownerUnnamed(owner)) return 'someone unnamed';
  final name = owner.name!.trim();
  final behalf = (hold.for_ ?? '').trim();
  return owner.kind != 'person' && behalf.isNotEmpty
      ? '$name for $behalf'
      : name;
}

/// The instant [raw] names, or null when it names none the Studio can show.
DateTime? holdTime(String? raw) {
  final at = DateTime.tryParse(raw ?? '');
  return at == null || at.year <= 1 ? null : at;
}

/// Whether the hold's end time has passed, or the factory already asked (D13).
bool holdOverdue(FactoryItemHold hold, DateTime now) {
  if (holdTime(hold.askedAt) != null) return true;
  final until = holdTime(hold.until);
  return until != null && !now.isBefore(until);
}

/// A held item's one line in a list: who has it and why.
String holdRowWords(FactoryItemHold hold, DateTime now) {
  final overdue = holdOverdue(hold, now) ? ', end time passed' : '';
  return 'Held by ${holderWords(hold)}$overdue: ${hold.reason.trim()}';
}

/// Who holds it and why, for a refused command's "now held by".
String holdNowWords(FactoryItemHold? hold) => hold == null
    ? 'Nobody holds it now.'
    : 'Now held by ${holderWords(hold)}: ${hold.reason.trim()}';

/// The bridge's words for an item that waits on a held one (factory hold D9),
/// or empty when it does not.
String waitingOnHeldWords(FactoryItemStatus? status) {
  final reason = (status?.waitingReason ?? '').trim();
  return (status?.waitingOn ?? '').trim() == 'need' &&
          reason.contains(', held by ')
      ? reason
      : '';
}

/// Whether the Studio knows who it is being read by.
enum CallerState { loading, known, failed }

/// The end times a person can choose, in the order they are offered. Null is no
/// end time.
const holdDurations = <(String, Duration?)>[
  ('No end time', null),
  ('1 hour', Duration(hours: 1)),
  ('4 hours', Duration(hours: 4)),
  ('1 day', Duration(days: 1)),
  ('3 days', Duration(days: 3)),
  ('1 week', Duration(days: 7)),
];

/// The hold on one item, as the screen of one caller draws it.
@immutable
class HoldView {
  const HoldView({
    required this.hold,
    this.caller,
    this.callerState = CallerState.loading,
    this.actions = const [],
    this.statusRead = false,
    this.wait = '',
    this.branch = '',
    this.checkout = '',
    this.prNumber = 0,
    this.moves = 0,
  });

  /// The hold on [item], or null when nobody has it. [status] is what the
  /// bridge derived and [caller] who it says is asking.
  static HoldView? of(
    FactoryItem item,
    FactoryItemStatus? status, {
    Actor? caller,
    CallerState callerState = CallerState.loading,
  }) {
    final hold = item.hold;
    if (hold == null) return null;
    final mine = caller != null && holdOwnedBy(hold.owner, caller);
    // An unnamed caller may let an unnamed hold go or extend it (D1), and the
    // bridge lists that under the owner's actions: read those, not what
    // anyone may do.
    final unnamedPair =
        caller?.kind == 'unidentified' && ownerUnnamed(hold.owner);
    final handover = status?.handover;
    final since = holdTime(hold.since);
    return HoldView(
      hold: hold,
      caller: caller,
      callerState: callerState,
      actions:
          (mine || unnamedPair ? status?.ownerActions : status?.actions) ??
          const [],
      statusRead: status != null,
      wait: handover?.wait ?? '',
      branch: handover?.branch ?? item.branch,
      checkout: handover?.checkout ?? '',
      prNumber: handover?.prNumber ?? 0,
      moves: item.history.where((event) {
        if (event.kind != 'hold_pushed') return false;
        final at = DateTime.tryParse(event.at);
        return since == null || at == null || !at.isBefore(since);
      }).length,
    );
  }

  final FactoryItemHold hold;
  final Actor? caller;
  final CallerState callerState;

  /// The kinds the bridge serves this caller now.
  final List<String> actions;

  /// Whether the bridge's status has been read: without it nothing is offered.
  final bool statusRead;

  /// Why the owner must not push yet, empty once the hold is in force.
  final String wait;
  final String branch;
  final String checkout;
  final int prNumber;

  /// How many times the branch was seen to move under this hold.
  final int moves;

  String get id => hold.id;
  String get holder => holderWords(hold);
  String get reason => hold.reason.trim();
  DateTime? get since => holdTime(hold.since);
  DateTime? get until => holdTime(hold.until);
  DateTime? get pushedAt => holdTime(hold.pushedAt);
  bool get taking => hold.state == FactoryHoldState.factoryHoldTaking;
  bool get mine => caller != null && holdOwnedBy(hold.owner, caller!);
  bool get unnamed => ownerUnnamed(hold.owner);

  /// Whether this caller has no name, so no unnamed hold can be told apart.
  bool get callerUnnamed => caller?.kind == 'unidentified';

  /// Whether the owner and the caller are both unnamed, so the caller may
  /// release or extend the hold after confirming (D1, D4).
  bool get unnamedPair => unnamed && callerUnnamed;

  /// Whether everyone is asked to confirm, because the owner cannot be told
  /// from anyone else (D16).
  bool get confirmEveryone => unnamedPair;

  String get heading {
    final who = mine ? 'you' : holder;
    return taking ? 'Held by $who, taking effect' : 'Held by $who';
  }

  bool admits(String kind) => actions.contains(kind);

  /// Why the hold command [kind] is disabled, or null when it is offered.
  String? holdNote(String kind) {
    if (admits(kind)) return null;
    if (!statusRead || callerState == CallerState.loading) {
      return 'Reading what you may do';
    }
    final verb = kind == 'extend_hold' ? 'extend' : 'release';
    if (kind == 'take_over') return 'The factory does not offer this now';
    if (unnamed) {
      if (kind == 'release_hold' || kind == 'extend_hold') {
        return 'Names are off, so only an unnamed caller may $verb this hold';
      }
      return 'Names are off, so the factory refuses this until the hold is released';
    }
    return mine
        ? 'The factory does not offer this now'
        : 'Only $holder can $verb this hold';
  }

  /// Why every other change to the item is refused for this caller, or null for
  /// the owner (D6).
  String? get refusal => mine
      ? null
      : '$holder holds this item: $reason. Take it over to act on it.';

  /// The end time's words.
  String untilWords(DateTime now) {
    final end = until;
    if (end == null) return 'No end time';
    if (!now.isBefore(end)) return 'Passed ${relativeAge(end, now)} ago';
    return 'In ${relativeAge(now, end)}';
  }

  /// What has been pushed since the hold began, as far as the bridge reports it.
  String pushedWords(DateTime now) {
    final at = pushedAt;
    if (at == null) return 'Nothing pushed since';
    final head = (hold.pushedHead ?? '').trim();
    final last = [
      '${relativeAge(at, now)} ago',
      if (head.isNotEmpty)
        'at ${head.length > 7 ? head.substring(0, 7) : head}',
    ].join(' ');
    return moves > 1 ? '$moves pushes, the last $last' : 'Last push $last';
  }

  /// What the block says once the end time has passed (D13), or null.
  String? overdueWords(DateTime now) {
    if (!holdOverdue(hold, now)) return null;
    if (mine) {
      return 'The end time has passed. Extend the hold, release it, or let it '
          'go: a day after asking, anyone may release it.';
    }
    if (confirmEveryone) {
      return 'The end time has passed. Extend the hold, release it, or let it '
          'go.';
    }
    if (admits('release_hold')) {
      return 'The end time passed over a day ago, so anyone may release it.';
    }
    return unnamed
        ? 'The end time has passed. A day after asking, anyone may release it.'
        : 'The end time has passed. $holder is asked to extend or release it.';
  }
}

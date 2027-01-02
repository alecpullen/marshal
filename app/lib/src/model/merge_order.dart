import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';

/// The form a person sees a work item's id in: its first eight characters.
///
/// It is the bridge's own form (`factoryShortNeedID`,
/// web/bridge/factory_stack.go), so a need named here and a need named in a
/// refusal read the same: an item is never called by its 32-character id, and
/// never by the branch it happens to be on.
String shortItemID(String id) {
  final trimmed = id.trim();
  return trimmed.length > 8 ? trimmed.substring(0, 8) : trimmed;
}

/// What a ready item's merge waits for.
///
/// The rule mirrors `factoryMergeOrderRefusal`
/// (web/bridge/factory_completion_batch.go), which is the authority: a
/// dependent's delivery pull request merges into the branch of the need it was
/// built on, so merging it now would land its work in that need rather than in
/// the target, ahead of the need it was built on (queue spec §4.5). A change to
/// the Go rule is looked for here, and the other way round.
enum MergeOrderKind {
  /// The delivery pull request merges into the target branch: nothing comes
  /// first.
  none,

  /// It merges into a need's branch, so that need's merge comes first.
  blocked,

  /// Every need has merged and the pull request has not been moved onto the
  /// target branch yet: it waits for the bridge's own retarget, not for a
  /// merge (spec §4.5).
  retargeting,
}

/// A need whose merge comes before this item's, named as a person reads it.
@immutable
class MergeOrderNeed {
  const MergeOrderNeed({required this.id, required this.title});

  final String id;

  /// The need's title, or "" when the list the caller gave did not hold it.
  final String title;

  String get shortID => shortItemID(id);

  /// How it is named in a sentence: its title with the short id, or the short
  /// id alone when the need is not loaded.
  String get label => title.isEmpty || title == id || title == shortID
      ? shortID
      : '\u201c$title\u201d ($shortID)';

  /// The title alone in quotation marks, or the short ID when it is not
  /// loaded.
  String get name => title.isEmpty || title == id || title == shortID
      ? shortID
      : '\u201c$title\u201d';

  @override
  bool operator ==(Object other) =>
      other is MergeOrderNeed && other.id == id && other.title == title;

  @override
  int get hashCode => Object.hash(id, title);

  @override
  String toString() => 'MergeOrderNeed($shortID)';
}

/// What comes before an item's merge, read from the item's own record.
@immutable
class MergeOrder {
  const MergeOrder._({
    required this.kind,
    required this.baseRef,
    required this.targetBranch,
    this.needs = const [],
  });

  /// The merge waits on nothing: the pull request lands on the target branch.
  const MergeOrder.none({required this.baseRef, required this.targetBranch})
    : kind = MergeOrderKind.none,
      needs = const [];

  final MergeOrderKind kind;

  /// The branch the delivery pull request merges into, as the item records
  /// it: the stack's base, or the pull request's own base.
  final String baseRef;

  /// The branch the work is meant to land on.
  final String targetBranch;

  /// The needs whose merges come first, in the item's own order. Empty for an
  /// item that waits on none, and for the retarget window.
  final List<MergeOrderNeed> needs;

  /// Whether the item's merge is blocked by order.
  bool get blocked => kind == MergeOrderKind.blocked;

  /// Whether the item is only waiting for the bridge to move its pull request
  /// onto the target branch.
  bool get retargeting => kind == MergeOrderKind.retargeting;

  /// Whether the merge waits on anything at all.
  bool get waits => kind != MergeOrderKind.none;

  /// The first merge that comes first: what the card's primary action opens.
  MergeOrderNeed? get first => needs.isEmpty ? null : needs.first;

  /// The needs as a sentence names them, or "" when none do.
  String get names => _andList([for (final need in needs) need.label]);

  /// Why Merge and complete must not be pressed, in one sentence, or null when
  /// it may be.
  ///
  /// It says what brings the merge — the pull request moves onto the target
  /// branch by itself — rather than only what cannot be pressed now, so a
  /// disabled control is a wait and not a dead end.
  String? get mergeNote => switch (kind) {
    MergeOrderKind.none => null,
    MergeOrderKind.retargeting =>
      'This pull request still merges into a need\u2019s branch. It moves onto '
          '$targetBranch by itself now that its needs have merged, so the '
          'merge waits for that.',
    MergeOrderKind.blocked =>
      'This pull request merges into the branch of $names, so '
          '${needs.length == 1 ? 'that merge comes' : 'those merges come'} '
          'first. It moves onto $targetBranch by itself once '
          '${needs.length == 1 ? 'that merge lands' : 'those merges land'}.',
  };
}

/// The title of a ready item's card when everything under it is ready too.
String stackReadyTitle(MergeOrder order) {
  final names = _andList([for (final need in order.needs) need.name]);
  final one = order.needs.length == 1;
  return 'It is built on $names, which ${one ? 'has' : 'have'} not merged yet';
}

/// The sentence under [stackReadyTitle].
String stackReadyBody(MergeOrder order) {
  final one = order.needs.length == 1;
  return '${one ? 'That one is' : 'Those are'} ready too. '
      'Merge stack merges them in order.';
}

/// What comes before [item]'s merge, read from the item and the items the
/// store holds.
///
/// [items] is the repository's own list, so a need is named by its title; a
/// need that is not in it is named by its short id alone, which is what the
/// card can still say. The rule is the bridge's own
/// (`factoryMergeOrderRefusal`, web/bridge/factory_completion_batch.go): the
/// pull request's base differs from the target branch, and the unmerged entries
/// of `stack.needs` are the merges that come first. A base that is not the
/// target while none of them is left is the pull request waiting for the
/// retarget of spec §4.5, and it is said that way rather than naming a merge
/// already made.
MergeOrder mergeOrderOf(
  FactoryItem item, {
  List<FactoryItem> items = const [],
}) {
  final target = _targetBranchOf(item);
  final base = _baseRefOf(item, target);
  if (base.isEmpty || target.isEmpty || base == target) {
    return MergeOrder.none(baseRef: base, targetBranch: target);
  }
  final waiting = [
    for (final need in item.stack?.needs ?? const <FactoryStackNeed>[])
      if (need.merged != true) need.itemID,
  ];
  if (waiting.isEmpty) {
    return MergeOrder._(
      kind: MergeOrderKind.retargeting,
      baseRef: base,
      targetBranch: target,
    );
  }
  final byID = {for (final each in items) each.id: each};
  return MergeOrder._(
    kind: MergeOrderKind.blocked,
    baseRef: base,
    targetBranch: target,
    needs: List.unmodifiable([
      for (final id in waiting)
        MergeOrderNeed(id: id, title: (byID[id]?.title ?? '').trim()),
    ]),
  );
}

/// The items [item]'s own merge unblocks: the ready and in-progress work
/// stacked on it.
///
/// It is the reverse of [mergeOrderOf], read from the same two fields: an item
/// lists the work it needs, and a stack records the needs its base was made
/// from. Work that has ended, and a draft nobody has started, does not wait on
/// anything.
List<MergeOrderNeed> dependentsOf(
  FactoryItem item, {
  List<FactoryItem> items = const [],
}) => List.unmodifiable([
  for (final other in items)
    if (other.id != item.id &&
        _stacksOn(other, item.id) &&
        !_endedStates.contains(other.state))
      MergeOrderNeed(id: other.id, title: other.title.trim()),
]);

/// What the items waiting on [dependents]' merge means for the need's own
/// finish: the person sees what merging it unblocks.
String dependentsNote(List<MergeOrderNeed> dependents) {
  final names = _andList([for (final dependent in dependents) dependent.label]);
  final one = dependents.length == 1;
  return '$names ${one ? 'is' : 'are'} stacked on this work: the merge '
      'unblocks ${one ? 'it' : 'them'}.';
}

/// The bridge's order refusal in the Studio's words, or null when [message] is
/// the refusal of something else.
///
/// The refusal is the bridge's own sentence, built from branch names, and a
/// person reading it has to decode a 32-character id out of one. This says the
/// same thing with the needs the item records, so the rare case that still
/// arrives — a need that merged between the read and the press — reads like
/// the card did. The bridge's own text is kept as [MergeOrderRefusal.bridge],
/// shown below the sentence rather than thrown away.
MergeOrderRefusal? mergeOrderRefusalOf(String message, MergeOrder order) {
  final text = message.trim();
  if (!_isOrderRefusal(text)) return null;
  final words = order.mergeNote ?? _orderRefusalWords(text, order);
  if (words == null) return null;
  return MergeOrderRefusal(words: words, bridge: text);
}

/// Whether [text] is the bridge's refusal of a merge for order, as
/// `factoryMergeOrderRefusal` words it.
bool _isOrderRefusal(String text) =>
    text.isNotEmpty &&
    text.contains('merges into') &&
    (text.contains('first') || text.contains('retarget it before'));

/// The Studio's words for an order refusal the item no longer records: a need
/// that merged between the read that drew the card and the press that was
/// refused, so the card has no need to name and the bridge's own sentence is
/// the only place the ids are.
///
/// The ids are the bridge's, so they are named by their short form alone: the
/// list this build drew from no longer holds their titles.
String? _orderRefusalWords(String text, MergeOrder order) {
  if (order.targetBranch.isEmpty) return null;
  final match = RegExp(r'merge (.+?) first').firstMatch(text);
  final ids = match == null
      ? const <String>[]
      : [
          for (final id in match.group(1)!.split(','))
            if (id.trim().isNotEmpty) id.trim(),
        ];
  if (ids.isNotEmpty) {
    return MergeOrder._(
      kind: MergeOrderKind.blocked,
      baseRef: order.baseRef,
      targetBranch: order.targetBranch,
      needs: [for (final id in ids) MergeOrderNeed(id: id, title: '')],
    ).mergeNote;
  }
  if (text.contains('retarget it before merging')) {
    return MergeOrder._(
      kind: MergeOrderKind.retargeting,
      baseRef: order.baseRef,
      targetBranch: order.targetBranch,
    ).mergeNote;
  }
  return null;
}

/// The Studio's words for the bridge's order refusal, and the bridge's own
/// sentence kept beside them.
@immutable
class MergeOrderRefusal {
  const MergeOrderRefusal({required this.words, required this.bridge});

  /// What the person reads: the needs named by short id and title.
  final String words;

  /// The bridge's own text, as it answered: the detail behind [words].
  final String bridge;
}

/// The branch the item's work is meant to land on, as the approved revision
/// froze it; the draft's own config when the item is not approved yet, which is
/// what the screen shows.
String _targetBranchOf(FactoryItem item) {
  final approvals = item.approvals;
  if (approvals.isNotEmpty) return approvals.last.config.targetBranch;
  return item.draft.config.targetBranch;
}

/// The branch the delivery pull request merges into: the pull request's own
/// base when it holds one, else the stack's base, else the target.
///
/// A pull request's base is where a merge would actually land, which is why it
/// is read first: a stack whose base was already rebuilt on the target while
/// the forge still reports the need's branch is the retarget window of spec
/// §4.5, and the item must say so before anything is pressed.
String _baseRefOf(FactoryItem item, String target) {
  for (final pr in item.pRs.reversed) {
    if (pr.state != 'open') continue;
    final base = pr.baseRef.trim();
    if (base.isNotEmpty) return base;
  }
  final stack = item.stack?.baseBranch.trim() ?? '';
  return stack.isEmpty ? target : stack;
}

/// Whether [item] is stacked on [needID], by either of the two fields that
/// record it.
bool _stacksOn(FactoryItem item, String needID) {
  if ((item.needs ?? const <String>[]).contains(needID)) return true;
  for (final need in item.stack?.needs ?? const <FactoryStackNeed>[]) {
    if (need.itemID == needID) return true;
  }
  return false;
}

/// The states in which an item no longer waits on what it was built on. A draft
/// has not started, so its merge is not waiting either.
const _endedStates = {'draft', 'closed', 'discarded', 'stopped'};

/// The labels as a sentence joins them: "A", "A and B", or "A, B and C".
String _andList(List<String> labels) {
  if (labels.isEmpty) return '';
  if (labels.length == 1) return labels.first;
  return '${labels.take(labels.length - 1).join(', ')} and ${labels.last}';
}

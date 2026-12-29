// Merging a stack of work items with one press (factory-merge-stack spec
// M1–M13). What the sheet says, what an item's finish offers and where a
// running stack stands are all read from the items and their statuses here, so
// the screens draw facts instead of inventing them.

import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeFailure;
import 'factory_store.dart' show FactoryStore;
import 'fleet_store.dart' show describeFailure;
import 'merge_phase.dart' show itemIsMerged;
import 'merge_order.dart' show shortItemID;
import 'merge_target.dart'
    show
        MergeTarget,
        mergeRunStop,
        mergeTargetOf,
        noMergeTargetNote,
        runActiveOfItem;
import 'request_id.dart';

export '../client/contract.g.dart'
    show
        FactoryItem,
        FactoryStackMerge,
        FactoryStackMergeAnswer,
        FactoryStackMergeEntry,
        FactoryStackMergeItem,
        FactoryStackMergeRequest,
        FactoryStackMergeState,
        FactoryStackPreview,
        FactoryStackPreviewRow;

/// The checks of [item]'s newest round: how many passed and how many ran.
///
/// Only checks reported for the round's own head count: a round restacked
/// onto a new head still carries the old head's CI, and the bridge reads that
/// as no checks reported for the new head (factoryStackRowChecks).
({int passed, int total}) stackChecksOf(FactoryItem item) {
  if (item.rounds.isEmpty) return (passed: 0, total: 0);
  final round = item.rounds.last;
  final ci = round.ci;
  if (ci == null || round.headSHA.isEmpty || ci.headSHA != round.headSHA) {
    return (passed: 0, total: 0);
  }
  final checks = ci.checks;
  var passed = 0;
  for (final check in checks) {
    final conclusion = check.conclusion.trim().toLowerCase();
    if (check.status == 'completed' &&
        (conclusion == 'success' ||
            conclusion == 'neutral' ||
            conclusion == 'skipped')) {
      passed++;
    }
  }
  return (passed: passed, total: checks.length);
}

/// The unmerged needs of [item], in the item's own order: the queue's edges
/// first, else the needs its stack was made from. Mirrors
/// `factoryStackUnmergedNeedIDs` on the bridge.
List<String> unmergedNeedsOf(
  FactoryItem item, {
  List<FactoryItem> items = const [],
}) {
  final byID = {for (final each in items) each.id: each};
  final edges = item.needs ?? const <String>[];
  if (edges.isNotEmpty) {
    return [
      for (final id in edges)
        if (byID[id] == null || !itemIsMerged(byID[id]!)) id,
    ];
  }
  return [
    for (final need in item.stack?.needs ?? const <FactoryStackNeed>[])
      if (need.merged != true) need.itemID,
  ];
}

/// The ready items [item] would merge with, in merge order and itself
/// included: what it is built on, and what is built on it. Empty when there
/// are fewer than two, or when one it is built on is not ready.
List<FactoryItem> readyStackOf(
  FactoryItem item, {
  required List<FactoryItem> items,
  required bool Function(FactoryItem item) ready,
}) {
  // The repository's own list, with the item itself when it is missing.
  final byID = {for (final each in items) each.id: each};
  byID[item.id] = item;
  bool sameRepo(FactoryItem each) =>
      each.projectRoot == item.projectRoot && each.repoID == item.repoID;

  final inStack = <String>{item.id};
  // Down: every unmerged need, transitively.
  final down = <String>[item.id];
  while (down.isNotEmpty) {
    final current = down.removeAt(0);
    final it = byID[current];
    if (it == null) continue;
    for (final needID in unmergedNeedsOf(it, items: items)) {
      final need = byID[needID];
      if (need == null || !sameRepo(need)) continue;
      if (inStack.add(needID)) down.add(needID);
    }
  }
  // Up: ready items built on any row whose every unmerged need is a row. A
  // dependent that is not ready is left out rather than emptying those below
  // it: the stack of what is ready can still be merged.
  var changed = true;
  while (changed) {
    changed = false;
    for (final other in items) {
      if (inStack.contains(other.id)) continue;
      if (other.state != 'ready' || !sameRepo(other) || !ready(other)) {
        continue;
      }
      final needs = unmergedNeedsOf(other, items: items);
      if (needs.isEmpty) continue;
      var builtOnRow = false;
      var allIn = true;
      for (final id in needs) {
        if (!inStack.contains(id)) {
          allIn = false;
          break;
        }
        builtOnRow = true;
      }
      if (!builtOnRow || !allIn) continue;
      inStack.add(other.id);
      changed = true;
    }
  }
  final rows = [for (final id in inStack) ?byID[id]];
  if (rows.length < 2) return const [];
  // Every item of the stack has to be ready, or nothing can be pressed.
  for (final each in rows) {
    if (!ready(each)) return const [];
  }
  return List.unmodifiable(_orderStackRows(rows, items: items));
}

/// Orders stack [rows] as the bridge does: each after its unmerged needs, and
/// by queue rank where that leaves a choice (`factoryStackOrderRows`).
List<FactoryItem> _orderStackRows(
  List<FactoryItem> rows, {
  required List<FactoryItem> items,
}) {
  final byID = {for (final each in rows) each.id: each};
  final remaining = {for (final each in rows) each.id};
  final out = <FactoryItem>[];
  while (remaining.isNotEmpty) {
    FactoryItem? pick;
    for (final id in remaining) {
      final row = byID[id]!;
      final needs = unmergedNeedsOf(row, items: items);
      if (needs.any(remaining.contains)) continue;
      if (pick == null || _rankBefore(row, pick)) pick = row;
    }
    if (pick == null) {
      // A cycle: keep the queue's order for what is left.
      final rest = [for (final id in remaining) byID[id]!]
        ..sort((a, b) => _rankBefore(a, b) ? -1 : (a.id == b.id ? 0 : 1));
      out.addAll(rest);
      break;
    }
    remaining.remove(pick.id);
    out.add(pick);
  }
  return out;
}

bool _rankBefore(FactoryItem a, FactoryItem b) {
  final ar = a.rank;
  final br = b.rank;
  if (ar != null && br != null && ar != br) return ar.compareTo(br) < 0;
  if (ar != null && br == null) return true;
  if (ar == null && br != null) return false;
  final byApproved = a.approvedAt.compareTo(b.approvedAt);
  if (byApproved != 0) return byApproved < 0;
  return a.id.compareTo(b.id) < 0;
}

/// Where a stack stands, read from the items it covers.
@immutable
class StackProgress {
  const StackProgress({
    required this.id,
    required this.rows,
    required this.merged,
    required this.state,
    required this.line,
    this.reason = '',
  });

  final String id;
  final List<
    ({
      String itemID,
      String title,
      int number,
      FactoryStackMergeState state,
      String line,
    })
  >
  rows;
  final int merged;

  /// running, stopped or done.
  final StackProgressState state;

  /// "Merged 1 of 2. Waiting for checks on #17."
  final String line;
  final String reason;

  /// How many items the stack covers.
  int get total => rows.length;

  /// "Merged 1 of 2", "The stack stopped after 1 of 2" or "Both are merged".
  String get heading => switch (state) {
    StackProgressState.running => 'Merged $merged of $total',
    StackProgressState.stopped => 'The stack stopped after $merged of $total',
    StackProgressState.done =>
      total == 2 ? 'Both are merged' : 'All $total are merged',
  };

  /// The one sentence under the heading.
  String get sentence {
    switch (state) {
      case StackProgressState.done:
        return total == 2
            ? 'Both pull requests are merged.'
            : 'All $total pull requests are merged.';
      case StackProgressState.stopped:
        if (reason.trim().toLowerCase().contains('you stopped')) {
          return 'You stopped the stack. What has merged stays merged.';
        }
        final next = rows
            .where(
              (row) =>
                  row.state != FactoryStackMergeState.factoryStackMergeMerged,
            )
            .firstOrNull;
        if (next == null) {
          return 'The stack stopped. What has merged stays merged.';
        }
        return '#${next.number} is reviewed again after the repair. You then '
            'merge it yourself.';
      case StackProgressState.running:
        final next = rows
            .where(
              (row) =>
                  row.state != FactoryStackMergeState.factoryStackMergeMerged,
            )
            .firstOrNull;
        if (next == null) return 'The stack is merging.';
        final line = next.line;
        if (line.startsWith('Waiting for checks') ||
            line.contains('checks passed')) {
          return 'Waiting for checks on #${next.number}. It then merges by '
              'itself.';
        }
        if (line.startsWith('Rebasing')) {
          return 'Rebasing #${next.number}. It then merges by itself.';
        }
        if (line == 'Waiting.') return 'Waiting on #${next.number}.';
        return 'Merging #${next.number}.';
    }
  }
}

enum StackProgressState { running, stopped, done }

/// The stack [item] is part of, or null.
StackProgress? stackProgressOf(
  FactoryItem item, {
  required List<FactoryItem> items,
  FactoryItemStatus? Function(String itemID)? status,
}) {
  final stack = item.completion?.stack;
  if (stack == null) return null;
  final byID = {for (final each in items) each.id: each};
  byID[item.id] = item;
  final states = <String, FactoryStackMergeState>{};
  String reason = '';
  for (final entry in stack.items) {
    final each = byID[entry.itemID];
    final own = each?.completion?.stack;
    if (own != null && own.id == stack.id) {
      states[entry.itemID] = own.state;
      if (own.state == FactoryStackMergeState.factoryStackMergeStopped &&
          (own.reason ?? '').trim().isNotEmpty &&
          reason.isEmpty) {
        reason = own.reason!.trim();
      }
    } else if (each != null &&
        itemIsMerged(each) &&
        (own == null || own.id == stack.id)) {
      // An item whose merge landed before the stack record was copied is
      // merged by its own record; one that is gone is not assumed merged.
      states[entry.itemID] = FactoryStackMergeState.factoryStackMergeMerged;
    } else {
      states[entry.itemID] = FactoryStackMergeState.factoryStackMergeWaiting;
    }
  }
  if (reason.isEmpty) {
    for (final entry in stack.items) {
      final own = byID[entry.itemID]?.completion?.stack;
      if (own != null && own.id == stack.id) {
        final text = (own.reason ?? '').trim();
        if (text.isNotEmpty) {
          reason = text;
          break;
        }
      }
    }
  }
  final merged = states.values
      .where((state) => state == FactoryStackMergeState.factoryStackMergeMerged)
      .length;
  final stopped = states.values.any(
    (state) => state == FactoryStackMergeState.factoryStackMergeStopped,
  );
  // An unknown state is not finished, and neither is a stack that names no
  // items: both stay open rather than claiming every item has merged.
  final running =
      states.isEmpty ||
      states.values.any(
        (state) =>
            state == FactoryStackMergeState.factoryStackMergeWaiting ||
            state == FactoryStackMergeState.factoryStackMergeMerging ||
            state == FactoryStackMergeState.unknown,
      );
  final progressState = stopped
      ? StackProgressState.stopped
      : running
      ? StackProgressState.running
      : StackProgressState.done;

  final rows =
      <
        ({
          String itemID,
          String title,
          int number,
          FactoryStackMergeState state,
          String line,
        })
      >[];
  var firstUnmerged = true;
  for (final (index, entry) in stack.items.indexed) {
    final each = byID[entry.itemID];
    final state = states[entry.itemID]!;
    final passedChecks = each == null
        ? (passed: 0, total: 0)
        : stackChecksOf(each);
    final waitingOn = _waitingOnOf(
      each,
      (status?.call(entry.itemID)?.waitingOn ?? '').trim().toLowerCase(),
      index: index,
      firstUnmerged: firstUnmerged,
    );
    String line;
    switch (state) {
      case FactoryStackMergeState.factoryStackMergeMerged:
        line = 'Merged';
      case FactoryStackMergeState.factoryStackMergeStopped:
        final own = each?.completion?.stack;
        final ownReason = own != null && own.id == stack.id
            ? (own.reason ?? '').trim()
            : '';
        line = ownReason.isNotEmpty
            ? ownReason
            : (reason.isNotEmpty ? reason : 'Stopped with the stack.');
      case FactoryStackMergeState.factoryStackMergeMerging:
        final checks = waitingOn == 'checks' || waitingOn == 'forge';
        // The first item merges straight onto the target branch: only a later
        // item is rebased, and the bridge says "worker" for an active batch.
        final rebasing = waitingOn == 'worker' && index > 0;
        if (checks) {
          line = _checksLine(passedChecks, index > 0);
        } else if (rebasing) {
          line = 'Rebasing onto the target branch. Its checks come next.';
        } else {
          line = 'Merging.';
        }
      case FactoryStackMergeState.factoryStackMergeWaiting:
        if (stopped) {
          line = 'Stopped with the stack.';
        } else if (!firstUnmerged) {
          line = 'Waiting for its turn.';
        } else if (waitingOn == 'checks' || waitingOn == 'forge') {
          line = _checksLine(passedChecks, index > 0);
        } else if (waitingOn == 'worker' && index > 0) {
          line = 'Rebasing onto the target branch. Its checks come next.';
        } else {
          line = 'Merging.';
        }
      case FactoryStackMergeState.unknown:
        line = 'Waiting.';
    }
    if (state != FactoryStackMergeState.factoryStackMergeMerged &&
        state != FactoryStackMergeState.factoryStackMergeStopped) {
      firstUnmerged = false;
    }
    rows.add((
      itemID: entry.itemID,
      title: entry.title,
      number: entry.number,
      state: state,
      line: line,
    ));
  }

  final line = _progressLine(
    state: progressState,
    merged: merged,
    total: rows.length,
    rows: rows,
    reason: reason,
  );
  return StackProgress(
    id: stack.id,
    rows: List.unmodifiable(rows),
    merged: merged,
    state: progressState,
    line: line,
    reason: reason,
  );
}

/// What an unmerged row waits for: the bridge's word when it served one, else
/// read from the item itself so a page that holds only its own status still
/// names the wait instead of guessing.
String _waitingOnOf(
  FactoryItem? each,
  String waitingOn, {
  required int index,
  required bool firstUnmerged,
}) {
  if (waitingOn.isNotEmpty) return waitingOn;
  if (each == null) return '';
  if (index > 0 && each.effects.isNotEmpty) {
    final kind = each.effects.last.kind;
    if (kind == 'restack' || kind == 'update') return 'worker';
  }
  final checks = stackChecksOf(each);
  if (checks.total > 0 && checks.passed < checks.total) return 'checks';
  if (checks.total > 0) return 'merge';
  if (firstUnmerged && index > 0) return 'checks';
  return '';
}

String _checksLine(({int passed, int total}) checks, bool rebased) {
  final rebase = rebased ? 'Rebased without changes. ' : '';
  if (checks.total <= 0) return 'Waiting for checks.';
  return '$rebase${checks.passed} of ${checks.total} checks passed.';
}

String _progressLine({
  required StackProgressState state,
  required int merged,
  required int total,
  required List<
    ({
      String itemID,
      String title,
      int number,
      FactoryStackMergeState state,
      String line,
    })
  >
  rows,
  required String reason,
}) {
  switch (state) {
    case StackProgressState.done:
      return total == 2 ? 'Both are merged.' : 'All $total are merged.';
    case StackProgressState.stopped:
      final next = rows
          .where(
            (row) =>
                row.state != FactoryStackMergeState.factoryStackMergeMerged,
          )
          .firstOrNull;
      if (next == null) {
        return 'The stack stopped after $merged of $total. What has merged '
            'stays merged.';
      }
      if (reason.toLowerCase().contains('you stopped')) {
        return 'You stopped the stack. What has merged stays merged.';
      }
      return 'The stack stopped after $merged of $total. #${next.number} is '
          'reviewed again after the repair.';
    case StackProgressState.running:
      final next = rows
          .where(
            (row) =>
                row.state != FactoryStackMergeState.factoryStackMergeMerged,
          )
          .firstOrNull;
      if (next == null) return 'Merged $merged of $total.';
      final phrase =
          next.line.startsWith('Waiting for checks') ||
              next.line.contains('checks passed')
          ? 'Waiting for checks on #${next.number}.'
          : next.line.startsWith('Rebasing')
          ? 'Rebasing #${next.number}.'
          : next.line == 'Waiting.'
          ? 'Waiting on #${next.number}.'
          : 'Merging #${next.number}.';
      return 'Merged $merged of $total. $phrase';
  }
}

/// The sheet's model: the preview, what is left off, the style, and the press.
class StackMergeModel extends ChangeNotifier {
  StackMergeModel({
    required this.itemID,
    required this.preview,
    required this.merge,
    FactoryStackPreview? initialPreview,
    String? initialFailure,
    bool initialUnavailable = false,
    bool initialLoading = false,
  }) {
    if (initialPreview != null) {
      _rows = List.unmodifiable(initialPreview.rows);
      _blocked = (initialPreview.blocked ?? '').trim();
      _previewBlocked = _blocked.isNotEmpty;
      _loading = false;
    } else if (initialFailure != null) {
      _failure = initialFailure;
      _loading = false;
    } else if (initialUnavailable) {
      _unavailable = true;
      _loading = false;
    } else if (initialLoading) {
      _loading = true;
    } else {
      _read();
    }
  }

  final String itemID;
  final Future<FactoryStackPreview> Function(String itemID) preview;
  final Future<FactoryStackMergeAnswer> Function(FactoryStackMergeRequest)
  merge;

  List<FactoryStackPreviewRow> _rows = const [];
  String _blocked = '';
  bool _previewBlocked = false;
  bool _loading = true;
  bool _unavailable = false;
  String? _failure;
  final Set<String> _off = {};
  String _strategy = 'squash';
  bool _sending = false;
  bool _disposed = false;

  List<FactoryStackPreviewRow> get rows => _rows;
  bool get loading => _loading;
  bool get unavailable => _unavailable;
  bool get sending => _sending;
  String? get failure => _failure;
  String get strategy => _strategy;
  set strategy(String value) {
    if (_strategy == value) return;
    _strategy = value;
    _notify();
  }

  bool isOff(String itemID) => _off.contains(itemID);

  /// Whether a row can be left off or put back: no kept row needs it.
  bool canLeaveOff(String itemID) {
    if (isOff(itemID)) return true;
    if (!_rows.any((row) => row.itemID == itemID)) return false;
    // Never leave the sheet with nothing to merge.
    final kept = this.kept;
    if (kept.length <= 1) return false;
    for (final row in kept) {
      if (row.itemID == itemID) continue;
      if ((row.needs ?? const <String>[]).contains(itemID)) return false;
    }
    return true;
  }

  void toggle(String itemID) {
    if (isOff(itemID)) {
      _off.remove(itemID);
    } else {
      if (!canLeaveOff(itemID)) return;
      _off.add(itemID);
    }
    _notify();
  }

  /// Why it cannot be pressed, or null.
  String? get blocked {
    if (_loading) return null;
    if (_unavailable) return noStackMergeRoute;
    if (_failure != null && _rows.isEmpty) return _failure;
    final kept = this.kept;
    if (kept.isEmpty) return 'Choose at least one item to merge.';
    for (final row in kept) {
      final why = (row.blocked ?? '').trim();
      if (why.isNotEmpty) return why;
    }
    if (_previewBlocked && _blocked.trim().isNotEmpty) {
      final why = _blocked.trim();
      // The preview's sentence is the first blocked row's own: leaving that
      // row off the press lifts it when every kept row is clear (M3).
      final fromOffRow = _rows.any(
        (row) => _off.contains(row.itemID) && (row.blocked ?? '').trim() == why,
      );
      // A stack of one is pressed as that item's ordinary merge, so the
      // preview's block on the stack as a stack ("The stack has only one
      // item.") does not stop it; a kept row's own block was returned above.
      if (kept.length < 2) return null;
      if (!fromOffRow) return why;
    }
    return null;
  }

  /// The rows the press covers, in merge order.
  List<FactoryStackPreviewRow> get kept => [
    for (final row in _rows)
      if (!_off.contains(row.itemID)) row,
  ];

  Future<void> reload() => _read();

  Future<void> _read() async {
    _loading = true;
    _notify();
    try {
      final preview = await this.preview(itemID);
      if (_disposed) return;
      _rows = List.unmodifiable(preview.rows);
      _blocked = (preview.blocked ?? '').trim();
      _previewBlocked = _blocked.isNotEmpty;
      _unavailable = false;
      _failure = null;
      // Drop an item left off that the preview no longer holds.
      final ids = {for (final row in _rows) row.itemID};
      _off.removeWhere((id) => !ids.contains(id));
      _loading = false;
      _notify();
    } on BridgeFailure catch (error) {
      if (_disposed) return;
      _loading = false;
      if (error.status == 404) {
        _unavailable = true;
        _rows = const [];
        _failure = null;
      } else {
        _failure = describeFailure(error);
      }
      _notify();
    } catch (error) {
      if (_disposed) return;
      _loading = false;
      _failure = describeFailure(error);
      _notify();
    }
  }

  Future<bool>? _pressing;

  /// Completes once any press in flight has settled, so a sheet that closed
  /// while its press was still on the wire keeps its model alive until the
  /// answer is read (a conflict re-reads the preview).
  Future<void> get settled =>
      _pressing?.then((_) {}, onError: (_) {}) ?? Future.value();

  Future<bool> press() {
    if (_sending) return Future.value(false);
    final future = _press();
    _pressing = future;
    return future.whenComplete(() {
      if (identical(_pressing, future)) _pressing = null;
    });
  }

  Future<bool> _press() async {
    if (_sending) return false;
    if (blocked != null) return false;
    final rows = kept;
    if (rows.isEmpty) return false;
    _sending = true;
    _failure = null;
    _notify();
    final request = FactoryStackMergeRequest(
      requestID: mintRequestId('stack-merge'),
      strategy: _strategy,
      items: [
        for (final row in rows)
          FactoryStackMergeEntry(
            itemID: row.itemID,
            expectedVersion: row.version,
            headSHA: row.headSHA,
          ),
      ],
    );
    try {
      await merge(request);
      if (_disposed) return true;
      _sending = false;
      _failure = null;
      _notify();
      return true;
    } on _StackPressCancelled {
      if (_disposed) return false;
      _sending = false;
      _notify();
      return false;
    } on BridgeFailure catch (error) {
      if (_disposed) return false;
      _sending = false;
      final conflict = error.status == 409;
      final failure = describeFailure(error);
      if (conflict) {
        await _read();
        if (_disposed) return false;
        // The refreshed preview stays open with the bridge's sentence that
        // names what changed, so the person knows where to look.
        _failure = failure;
        _notify();
      } else {
        _failure = failure;
        _notify();
      }
      return false;
    } catch (error) {
      if (_disposed) return false;
      _sending = false;
      _failure = describeFailure(error);
      _notify();
      return false;
    }
  }

  void _notify() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}

/// Builds the sheet's model for an item's stack on [host]: it reads the
/// preview from the host, sends the press, and sends an ordinary merge when
/// one row is left. Every settled write refreshes the host's list so the item
/// pages and the Work list follow the stack.
StackMergeModel stackMergeModelFor(
  FactoryStore factory,
  String host,
  String itemID, {
  Future<String> Function(MergeTarget target)? runChoiceOf,
}) => StackMergeModel(
  itemID: itemID,
  preview: (id) async {
    final client = factory.clientFor(host);
    if (client == null) throw StateError('The host is not reachable.');
    return client.factoryStackPreview(id);
  },
  merge: (request) async {
    final client = factory.clientFor(host);
    if (client == null) throw StateError('The host is not reachable.');
    final FactoryStackMergeAnswer answer;
    if (request.items.length == 1) {
      final entry = request.items.single;
      final current = factory.byId(host, entry.itemID);
      if (current == null) {
        throw StateError('The work item is no longer listed.');
      }
      final target = mergeTargetOf(current);
      if (target == null) throw StateError(noMergeTargetNote);
      // The ordinary merge names the item's own reviewed identity, so the
      // sheet's guards have to hold at press time: a version or head that
      // moved since the preview is refused rather than merged unseen (M5).
      // The preview's head is the item's newest pull request (the same one
      // the bridge reads), not whichever PR the ordinary merge targets.
      final ownHead = current.pRs.isEmpty ? '' : current.pRs.last.headSHA;
      if (current.version != entry.expectedVersion ||
          ownHead != entry.headSHA) {
        throw BridgeFailure(
          409,
          'The pull request changed after the sheet was read.',
        );
      }
      var runChoice = '';
      if (runActiveOfItem(current)) {
        // A run still in a turn needs the person's answer before the merge is
        // sent, exactly as the item page's own merge asks (factory
        // reliability, finding 3).
        runChoice = runChoiceOf == null
            ? mergeRunStop
            : await runChoiceOf(target);
        if (runChoice.isEmpty) throw const _StackPressCancelled();
      }
      final item = await factory.mergeAndComplete(
        host,
        entry.itemID,
        strategy: request.strategy,
        runChoice: runChoice,
      );
      answer = FactoryStackMergeAnswer(id: request.requestID, items: [item]);
    } else {
      answer = await client.mergeFactoryStack(request);
    }
    unawaited(factory.refresh(host));
    return answer;
  },
);

/// The person closed the run-choice sheet without choosing: the press sends
/// nothing and the stack sheet stays open.
class _StackPressCancelled implements Exception {
  const _StackPressCancelled();
}

/// What the sheet says on a host whose daemon has no stack-merge route.
const noStackMergeRoute = 'Update Marshal on this host to merge a stack.';

/// The short id of [itemID], for a sheet row that names another item.
String stackShortID(String itemID) => shortItemID(itemID);

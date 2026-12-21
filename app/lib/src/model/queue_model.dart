import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import '../client/host.dart';
import '../client/transport.dart';
import 'factory_priority.dart';
import 'factory_store.dart';
import 'fleet_store.dart' show describeFailure;

/// One queued item as a screen draws it (queue spec §8): the bridge's queue
/// entry joined with the item the factory store holds, so a row can name the
/// work, not just its id, and show the edges a person set.
///
/// The entry is the queue's own answer and is kept whole: a lane, a rank and a
/// waiting reason are the scheduler's, and nothing here derives them a second
/// way that could disagree.
@immutable
class QueueRow {
  const QueueRow({
    required this.entry,
    required this.item,
    required this.on,
    this.inheritedFromTitle,
  });

  /// The place in the queue the bridge reported, in rank order.
  final FactoryQueueEntry entry;

  /// The item the store holds, or null before the store has read it.
  final FactoryItem? item;

  /// The items a `need` or a `not_alongside` wait names, by id. Every other
  /// waiting reason names none.
  final List<String> on;

  /// The title of the item whose priority raised this one's, resolved by the
  /// model when it built the row, or null when nothing raised it.
  final String? inheritedFromTitle;

  /// The item's own priority and the effective tier the scheduler uses, as
  /// the bridge derived them (factory queue priority D2). Never re-derived
  /// here: a row reads the bridge's answer or shows `normal`.
  PriorityInfo get priority => PriorityInfo.fromWire(
    priority: entry.priority,
    effectivePriority: entry.effectivePriority,
    inheritedFrom: entry.inheritedFrom,
    inheritedFromTitle: inheritedFromTitle,
  );

  /// The item this row is about.
  String get itemID => entry.itemID;

  /// The rank the queue is ordered by, or null for an item that has none yet.
  String? get rank => entry.rank;

  /// Whether the item holds a lane now.
  bool get lane => entry.lane;

  /// Why it is waiting — `lane`, `disk`, `slot`, `need`, `not_alongside`,
  /// `provider`, `ci` or `person` — or null when it is not waiting.
  ///
  /// `slot` is a step whose lane was free and whose host had no agent slot for
  /// it: it waits for a worker to finish, not for a person or a lane.
  ///
  /// The words a screen shows are the screen's (the Floor's queue view says
  /// "Waiting for a lane", "Waiting for *title*"), so the reason travels as
  /// the scheduler names it.
  String? get waiting => entry.waiting;

  /// The request the item's worker agent is parked on when the wait is a
  /// person's and the item holds no decision, else null.
  FactoryWorkerAsk? get ask => entry.ask;

  /// The title to show, or the id when the store has not read the item.
  String get title {
    final name = item?.title.trim() ?? '';
    return name.isEmpty ? itemID : name;
  }

  /// The items this one needs, in the order the item lists them.
  List<String> get needs => item?.needs ?? const [];

  /// The items this one is not alongside, in the order the item lists them.
  List<String> get notAlongside => item?.notAlongside ?? const [];
}

/// What one item did in an "approve together" programme (spec §5.3).
@immutable
class ProgrammeStep {
  const ProgrammeStep({
    required this.itemID,
    required this.state,
    this.failure,
  });

  /// The item the step is about.
  final String itemID;

  /// Whether it is still waiting its turn, was approved, or was refused.
  final ProgrammeStepState state;

  /// Why the bridge refused it, in its words, when [state] is
  /// [ProgrammeStepState.refused].
  final String? failure;
}

/// Where an item stands in a programme: waiting its turn, approved, or refused
/// — in which case the programme stops and the rest stay waiting.
enum ProgrammeStepState { waiting, approved, refused }

/// One host's factory queue (queue spec §8): its lanes, how many an item holds
/// now, and the owned items in rank order with what they are waiting for.
///
/// It is a reader of the bridge's queue route joined with the items
/// [FactoryStore] already holds, so a row shows a title and the edges a person
/// set without a second read of every item. The queue itself is derived from
/// the journal on every call (web/bridge/factory_controller.go's Queue), so the
/// order and the reasons here are the scheduler's, never this model's.
///
/// The two writes it offers — a move and a set of edges — are commands on the
/// item, sent with the version on hand, so the bridge refuses one decided
/// against an item that has moved rather than applying it to another version.
/// A refusal is kept per item, in the bridge's words, for the screen to show.
class QueueModel extends ChangeNotifier {
  QueueModel(
    this._hosts,
    this._factory, {
    required this.host,
    DateTime Function()? now,
    this.rereadAfter = const Duration(milliseconds: 100),
  }) : _now = now ?? DateTime.now {
    _factory.addListener(_itemsChanged);
    _seen = _stamp();
    _apply();
  }

  /// How long a change to the store's items settles before the queue is read
  /// again. A burst of item updates — one poll moves several items — is one
  /// read, and the wait is what lets it be.
  final Duration rereadAfter;

  final HostRegistry _hosts;
  final FactoryStore _factory;

  /// The host whose queue this is: a queue, its lanes and the items holding
  /// them belong to one daemon.
  final String host;

  final DateTime Function() _now;

  FactoryQueueStatus? _queue;
  bool _nextKnown = false;
  List<QueueRow> _rows = const [];
  String? _readFailure;
  bool _readUnavailable = false;
  bool _loaded = false;
  bool _reading = false;
  bool _again = false;
  bool _disposed = false;
  int _requests = 0;

  /// The items as they stood when the queue was last matched to them: id,
  /// version and state of each. A lane, a held count and a waiting reason are
  /// the scheduler's answer about those items, so an answer is stale exactly
  /// when this changes.
  Map<String, String> _seen = const {};
  Timer? _reread;

  /// What a command answered, by item id: the store's copy is only as fresh as
  /// its last poll, so the answer is what the next command is decided against
  /// until the store catches up. [FactoryStore] stays the one reader of the
  /// item list; this is a receipt, not a second list.
  final _answered = <String, FactoryItem>{};

  /// Why a command for an item was refused, by item id, in the bridge's words.
  final _writeFailures = <String, String>{};

  /// The programme being run: its action id and the items it covers, in the
  /// order it runs them.
  String? _action;
  List<String> _order = const [];
  final _steps = <String, ProgrammeStep>{};

  /// The commands a programme already had approved, by request id. They are
  /// kept verbatim because a repeat sends them again — that is what makes the
  /// bridge replay an approval it made instead of refusing a second one — and
  /// a command names the version it was sent against, which has moved since.
  final _sent = <String, FactoryCommand>{};

  /// How many lanes the host runs. Zero before the first read answered.
  int get lanes => _queue?.lanes ?? 0;

  /// How many lanes an item holds now.
  int get held => _queue?.held ?? 0;

  /// How many lanes are free right now, as the bridge counted them.
  int get free => _queue?.free ?? 0;

  /// How many agent slots sit idle while no queued item can start on them, as
  /// the bridge counted them (idle-slot backfill D3). Zero when the capacity
  /// has an eligible item, and when an older bridge omits the field: the health
  /// line then names no idle slot rather than guessing one.
  int get idleSlots => _queue?.idleSlots ?? 0;

  /// The bridge's claim order: the items that would take the next freed lanes,
  /// in the order the scheduler hands them out (factory queue page D1). Empty
  /// when [nextKnown] is false.
  List<FactoryQueueNext> get next =>
      List.unmodifiable(_queue?.next ?? const <FactoryQueueNext>[]);

  /// Whether the bridge served the claim order at all. An older daemon omits
  /// it, and the queue page leaves Up next out rather than guessing it (D1).
  bool get nextKnown => _nextKnown;

  /// Whether a person has halted the host's factory (factory-pause). Lanes are
  /// unchanged by a pause: it admits no new step rather than pretending the
  /// host has fewer lanes.
  bool get paused => _queue?.paused ?? false;

  /// Every owned item, in the rank order the queue is read in.
  List<QueueRow> get rows => _rows;

  /// Whether the queue has been read at least once.
  bool get loaded => _loaded;

  /// Why the last read failed, in the bridge's words, or null.
  String? get failure => _readFailure;

  /// Whether the last read failed because the bridge cannot serve the queue at
  /// all — no such route (404), not implemented (501), or unavailable (503) —
  /// rather than because its answer could not be read.
  ///
  /// A live host that answers that way does not offer the queue here, which is
  /// a different thing from a failure this Studio cannot explain.
  bool get unavailable => _readUnavailable;

  /// One row, or null when the queue does not list the item.
  QueueRow? rowOf(String itemID) {
    for (final row in _rows) {
      if (row.itemID == itemID) return row;
    }
    return null;
  }

  /// The title of [itemID]: the queue's row when it lists the item — which
  /// covers the work the store may not have polled yet — else the store's item,
  /// else the id itself.
  String titleOf(String itemID) {
    final row = rowOf(itemID);
    if (row != null && row.item != null) return row.title;
    final item = _itemOf(itemID);
    final name = item?.title.trim() ?? '';
    return name.isEmpty ? itemID : name;
  }

  /// Why the last command for [itemID] was refused, in the bridge's words, or
  /// null when it was not. A successful command clears it.
  String? failureOf(String itemID) => _writeFailures[itemID];

  String? _moveFailure;

  /// Why the last move in the queue was refused, in the bridge's words, or
  /// null when it was not: the Floor says it above the rows, because a drag
  /// that did nothing looks like a drag that was not made. The next move
  /// clears it.
  String? get moveFailure => _moveFailure;

  /// Reads the host's queue once.
  ///
  /// A read that fails keeps the rows it has and says why: a host being away is
  /// not a claim that its queue is empty.
  Future<void> refresh() async {
    if (_disposed) return;
    if (_reading) {
      // One follow-up is enough however many callers ask while a read is in
      // flight: the read at the end of this loop takes the latest stamp.
      _again = true;
      return;
    }
    _reading = true;
    try {
      do {
        _again = false;
        _consumeReread();
        await _read();
      } while (_again && !_disposed);
    } finally {
      _reading = false;
    }
  }

  /// Moves [itemID] in the queue with the `rank` command: beside [before] or
  /// [after], or — naming neither — to the bottom of the queue (spec §5.1).
  ///
  /// A placement sits beside one neighbour, never two, so naming both is
  /// refused here rather than by the bridge.
  Future<void> move(String itemID, {String? before, String? after}) async {
    if (before != null && after != null) {
      throw ArgumentError(
        'a move names the neighbour it goes before or after, not both',
      );
    }
    _moveFailure = null;
    await _send(
      itemID,
      'rank',
      queue: FactoryQueueCommand(before: before, after: after),
    );
    if (_disposed) return;
    final refused = failureOf(itemID);
    if (refused != null) {
      _moveFailure = refused;
      notifyListeners();
    }
  }

  /// Sets [itemID]'s needs and not-alongside edges with the `set_edges`
  /// command (spec §5.1). Both lists are sent whole: the command replaces the
  /// edges rather than adding to them.
  ///
  /// The bridge refuses a cycle, a cross-repository edge, and changing the
  /// needs of an item that has started; a refusal is kept in
  /// [failureOf].
  Future<void> setEdges(
    String itemID, {
    Iterable<String> needs = const [],
    Iterable<String> notAlongside = const [],
  }) => _send(
    itemID,
    'set_edges',
    queue: FactoryQueueCommand(
      itemID: itemID,
      needs: [...needs],
      notAlongside: [...notAlongside],
    ),
  );

  /// Moves [itemID] to the top of its effective priority tier with the `rank`
  /// command, naming the first item of that tier as its neighbour (factory
  /// queue page D2).
  ///
  /// An item already first in its tier has nowhere to go: no command is sent.
  Future<void> moveToTop(String itemID) async {
    final neighbour = _tierEdge(itemID, top: true);
    if (neighbour == null) return;
    await move(itemID, before: neighbour);
  }

  /// Moves [itemID] to the bottom of its effective priority tier with the
  /// `rank` command, naming the last item of that tier as its neighbour
  /// (factory queue page D2).
  ///
  /// An item already last in its tier has nowhere to go: no command is sent.
  Future<void> moveToBottom(String itemID) async {
    final neighbour = _tierEdge(itemID, top: false);
    if (neighbour == null) return;
    await move(itemID, after: neighbour);
  }

  /// The first or last item of [itemID]'s effective tier that [itemID] can be
  /// placed beside, or null when it is already there or the queue does not
  /// list it.
  String? _tierEdge(String itemID, {required bool top}) {
    QueueRow? moving;
    for (final row in _rows) {
      if (row.itemID == itemID) {
        moving = row;
        break;
      }
    }
    if (moving == null) return null;
    final tier = moving.priority.effective;
    final peers = [
      for (final row in _rows)
        if (row.priority.effective == tier) row,
    ];
    if (peers.isEmpty) return null;
    final edge = top ? peers.first : peers.last;
    if (edge.itemID == itemID) return null;
    return edge.itemID;
  }

  /// Moves [itemID] into [priority] with the `set_priority` command (factory
  /// queue priority D5). The bridge re-ranks the item at the bottom of the
  /// tier and records a `priority_changed` event when it moved.
  ///
  /// A refusal — a terminal state, a stale version, or a tier below the
  /// item's inherited floor — is kept in [failureOf] and surfaced in
  /// [moveFailure], as a refused move is.
  Future<void> setPriority(
    String itemID,
    FactoryPriority priority, {
    String? reason,
  }) async {
    _moveFailure = null;
    await _send(
      itemID,
      'set_priority',
      queue: FactoryQueueCommand(priority: priority.wire),
      reason: reason,
    );
    if (_disposed) return;
    final refused = failureOf(itemID);
    if (refused != null) {
      _moveFailure = refused;
      notifyListeners();
    }
  }

  /// Moves [itemIDs] into [priority] in one all-or-nothing request (D5), for a
  /// submission or a selection whose items a screen without a per-row picker
  /// sets together.
  ///
  /// Every item's version is sent as the one on hand, so a stale item refuses
  /// the whole batch rather than moving work somebody else touched. The items
  /// the bridge answered are kept as receipts; the queue is read again after
  /// them. It returns the failure in the bridge's words on error, or null when
  /// every item moved.
  Future<String?> setPriorityBatch(
    List<String> itemIDs,
    FactoryPriority priority, {
    String? reason,
  }) async {
    final owner = _ownerOf(host);
    if (owner == null) return _noHostWords;
    final trimmed = (reason ?? '').trim();
    final request = FactorySetPriorityRequest(
      requestID: _requestID(),
      priority: priority.wire,
      reason: trimmed.isEmpty ? null : trimmed,
      items: [
        for (final id in itemIDs)
          FactorySetPriorityItem(
            id: id,
            expectedVersion: _itemOf(id)?.version ?? 0,
          ),
      ],
    );
    _moveFailure = null;
    try {
      final result = await owner.client.factorySetPriority(request);
      for (final item in result.items) {
        _answered[item.id] = item;
        _writeFailures.remove(item.id);
      }
      notifyListeners();
    } on BridgeFailure catch (failure) {
      _moveFailure = describeFailure(failure);
      notifyListeners();
      return _moveFailure;
    } catch (error) {
      _moveFailure = describeFailure(error);
      notifyListeners();
      return _moveFailure;
    }
    await refresh();
    return null;
  }

  /// Approves [ids] together: one `approve` command per item, needs first
  /// (spec §5.3).
  ///
  /// The order is a topological one over the selected items' needs, with ties
  /// kept in [ids]' own order, so a plan that needs a later one is approved
  /// after it. Each command's request id is the action id and the item's.
  ///
  /// The action id is the ordered ids themselves, so running the same
  /// programme again replays the approvals it already made — the bridge answers
  /// what it stored rather than refusing a second approval — and continues with
  /// the rest. It stops at the first refusal and leaves the rest waiting, so a
  /// person fixes what was refused and starts the same programme again.
  ///
  /// One step is emitted per item as it is decided; the rest are left waiting
  /// in [steps].
  ///
  /// [versions] is the version the person reviewed each id at, when a review
  /// confined the programme to a set they read (plan 06-proposals task 2). A
  /// command then carries the version that was reviewed rather than whatever
  /// version is on hand, so an item that moved after the review is refused by
  /// the bridge instead of being approved unseen. An id the queue no longer
  /// holds is refused before anything is sent, because the approval would
  /// carry no reviewed version at all.
  Stream<ProgrammeStep> approveTogether(
    List<String> ids, {
    Map<String, int>? versions,
  }) async* {
    final order = _programmeOrder(ids);
    final action = 'app-programme-${order.join('+')}';
    _action = action;
    _order = List.unmodifiable(order);
    _steps
      ..clear()
      ..addEntries([
        for (final id in order)
          MapEntry(
            id,
            ProgrammeStep(itemID: id, state: ProgrammeStepState.waiting),
          ),
      ]);
    notifyListeners();

    final owner = _ownerOf(host);
    if (owner == null) {
      for (final id in order) {
        final step = ProgrammeStep(
          itemID: id,
          state: ProgrammeStepState.refused,
          failure: _noHostWords,
        );
        _steps[id] = step;
        yield step;
      }
      notifyListeners();
      return;
    }

    for (final id in order) {
      final requestID = '$action:$id';
      // An approval this programme already made is sent again exactly as it
      // was, so the bridge replays it; anything else is decided afresh against
      // the reviewed version, or the one on hand for a programme that named
      // none.
      final sent = _sent[requestID];
      if (sent == null && versions != null && _itemOf(id) == null) {
        // The queue no longer holds the item the review approved, so no
        // reviewed version can be sent: it is refused rather than decided
        // against a version nobody reviewed.
        final step = ProgrammeStep(
          itemID: id,
          state: ProgrammeStepState.refused,
          failure: 'The queue no longer holds $id.',
        );
        _steps[id] = step;
        notifyListeners();
        yield step;
        return;
      }
      final command = sent ?? _approveCommand(requestID, id, versions?[id]);
      ProgrammeStep step;
      try {
        final answered = await owner.client.factoryCommand(id, command);
        _answered[id] = answered;
        _sent[requestID] = command;
        step = ProgrammeStep(itemID: id, state: ProgrammeStepState.approved);
      } catch (error) {
        _sent.remove(requestID);
        step = ProgrammeStep(
          itemID: id,
          state: ProgrammeStepState.refused,
          failure: describeFailure(error),
        );
      }
      _steps[id] = step;
      notifyListeners();
      yield step;
      if (step.state == ProgrammeStepState.refused) return;
    }
    await refresh();
  }

  /// Every step of the programme being run, in the order it runs them.
  List<ProgrammeStep> get steps => List.unmodifiable([
    for (final id in _order)
      _steps[id] ??
          ProgrammeStep(itemID: id, state: ProgrammeStepState.waiting),
  ]);

  /// The action id the programme being run is under, or null before one.
  String? get action => _action;

  /// The order [ids] are approved in: every need of a selected item that is
  /// itself selected comes first, and ties keep [ids]' own order.
  ///
  /// A need outside the selection is not part of the programme, so it does not
  /// order it. A cycle among the selection — which the bridge refuses — falls
  /// back to the list's order rather than looping: a programme that never
  /// starts would show the person nothing to fix.
  List<String> _programmeOrder(List<String> ids) {
    final selected = <String>[];
    final seen = <String>{};
    for (final id in ids) {
      if (id.isEmpty || !seen.add(id)) continue;
      selected.add(id);
    }
    final within = selected.toSet();
    final placed = <String>{};
    final order = <String>[];
    while (order.length < selected.length) {
      var progressed = false;
      for (final id in selected) {
        if (placed.contains(id)) continue;
        final needs = _itemOf(id)?.needs ?? const <String>[];
        if (needs.any(
          (need) => within.contains(need) && !placed.contains(need),
        )) {
          continue;
        }
        order.add(id);
        placed.add(id);
        progressed = true;
      }
      if (progressed) continue;
      for (final id in selected) {
        if (placed.add(id)) order.add(id);
      }
    }
    return order;
  }

  /// The `approve` command for one item of a programme, decided against the
  /// version on hand so the bridge refuses an approval of an item that moved.
  ///
  /// [reviewed] is the version a review read the item at, when the programme
  /// is confined to that reviewed set: the command carries it instead, so an
  /// item that moved after the review is refused rather than approved unseen.
  FactoryCommand _approveCommand(
    String requestID,
    String itemID, [
    int? reviewed,
  ]) => _command(
    requestID: requestID,
    kind: 'approve',
    expectedVersion: reviewed ?? _itemOf(itemID)?.version ?? 0,
  );

  /// One command with every field the wire requires, so a caller names only
  /// what it decided (the shape `FactoryStore` sends its commands in).
  static FactoryCommand _command({
    required String requestID,
    required String kind,
    required int expectedVersion,
    FactoryQueueCommand? queue,
    String? reason,
  }) => FactoryCommand.fromJson({
    'requestId': requestID,
    'kind': kind,
    'decisionId': '',
    'answer': '',
    'reason': reason ?? '',
    'expectedVersion': expectedVersion,
    'additionalRounds': 0,
    'replacement': null,
    'implementerRouting': null,
    'reviewerRouting': null,
    'confirmPreviousWorkerStopped': false,
    if (queue != null) 'queue': queue.toJson(),
  });

  /// Sends one queue command for [itemID], keeping what it answered and, when
  /// the queue itself moved, reading it again.
  Future<void> _send(
    String itemID,
    String kind, {
    FactoryQueueCommand? queue,
    String? reason,
  }) async {
    final owner = _ownerOf(host);
    if (owner == null) throw StateError(_noHostWords);
    final command = _command(
      requestID: _requestID(),
      kind: kind,
      expectedVersion: _itemOf(itemID)?.version ?? 0,
      queue: queue,
      reason: reason,
    );
    _writeFailures.remove(itemID);
    try {
      final answered = await owner.client.factoryCommand(itemID, command);
      _answered[itemID] = answered;
      notifyListeners();
    } on BridgeFailure catch (failure) {
      _writeFailures[itemID] = describeFailure(failure);
      notifyListeners();
      return;
    } catch (error) {
      _writeFailures[itemID] = describeFailure(error);
      notifyListeners();
      return;
    }
    // The rank is the order and the edges are the reasons, so both are read
    // again: what moved is the queue, not this one item's fields.
    await refresh();
  }

  /// Cancels a settled wait that this read already covers.
  ///
  /// The read starts after whatever store change armed the wait, so it sees
  /// that change's stamp too. Without this, a write's explicit refresh would
  /// be followed by the timer it had already made unnecessary.
  void _consumeReread() {
    final timer = _reread;
    if (timer == null) return;
    timer.cancel();
    _reread = null;
  }

  /// Reads the host's queue and joins it with the items the store holds.
  Future<void> _read() async {
    final owner = _ownerOf(host);
    if (owner == null) {
      _readFailure = _noHostWords;
      _apply();
      notifyListeners();
      return;
    }
    try {
      final read = await owner.client.factoryQueue();
      if (_disposed) return;
      _queue = read.status;
      _nextKnown = read.nextKnown;
      _loaded = true;
      _readFailure = null;
      _readUnavailable = false;
    } catch (error) {
      if (_disposed) return;
      _readFailure = describeFailure(error);
      _readUnavailable = _servesNoQueue(error);
    }
    _apply();
    notifyListeners();
  }

  /// Whether [error] is a bridge that cannot serve the queue at all, rather
  /// than one whose answer this Studio could not read.
  static bool _servesNoQueue(Object error) =>
      error is BridgeFailure &&
      (error.status == 404 || error.status == 501 || error.status == 503);

  /// Rebuilds the rows from the last queue read and the store's items.
  void _apply() {
    final status = _queue;
    if (status == null) {
      _rows = const [];
      return;
    }
    final items = {
      for (final item in _factory.items(host: host)) item.id: item,
    };
    // The donor's title, when the entry says another item raised it: the
    // store's copy when it holds one, else the id itself. The queue entry
    // names no title, and a row that cannot name the donor shows its id rather
    // than inventing one.
    String? donorTitle(String? id) {
      final donor = (id ?? '').trim();
      if (donor.isEmpty) return null;
      final name = items[donor]?.title.trim() ?? '';
      return name.isEmpty ? donor : name;
    }

    _rows = List.unmodifiable([
      for (final entry in status.items)
        QueueRow(
          entry: entry,
          item: items[entry.itemID],
          on: List.unmodifiable(entry.on ?? const <String>[]),
          inheritedFromTitle: donorTitle(entry.inheritedFrom),
        ),
    ]);
  }

  /// The item [itemID] as the freshest source has it: what a command answered,
  /// or what the store polled.
  FactoryItem? _itemOf(String itemID) {
    final answered = _answered[itemID];
    final held = _factory.byId(host, itemID);
    if (answered == null) return held;
    if (held != null && held.version >= answered.version) return held;
    return answered;
  }

  /// The store's items changed: the rows' titles and edges follow them, and a
  /// receipt the store has caught up with is dropped.
  void _itemsChanged() {
    if (_disposed) return;
    _scheduleReread();
    for (final id in _answered.keys.toList(growable: false)) {
      final held = _factory.byId(host, id);
      if (held != null && held.version >= _answered[id]!.version) {
        _answered.remove(id);
      }
    }
    _apply();
    notifyListeners();
  }

  /// The id, version and state of every item the store holds for this host.
  Map<String, String> _stamp() => {
    for (final item in _factory.items(host: host))
      item.id: '${item.version}/${item.state}',
  };

  /// Reads the queue again once the store's items have settled, when they
  /// changed in a way the queue can answer differently: an item appeared or
  /// went, or its version or state moved.
  ///
  /// The queue read does not feed back into this — it changes this model, not
  /// the store — and [refresh] never runs two reads at once, so a burst is one
  /// read and a quiet store is none.
  void _scheduleReread() {
    final now = _stamp();
    if (mapEquals(now, _seen)) return;
    _seen = now;
    // The first change opens a fixed window. Later changes in it are already
    // covered by that read, so they must not postpone it: a stream of changes
    // that never lets the wait expire would never read the queue at all.
    if (_reread != null) return;
    _reread = Timer(rereadAfter, () {
      _reread = null;
      if (_disposed) return;
      unawaited(refresh());
    });
  }

  String _requestID() =>
      'app-queue-${_now().microsecondsSinceEpoch}-${_requests++}';

  static const _noHostWords =
      'This window does not reach the host its queue belongs to.';

  Host? _ownerOf(String name) {
    for (final owner in _hosts.hosts) {
      if (owner.name == name) return owner;
    }
    return null;
  }

  @override
  void dispose() {
    if (_disposed) return;
    _disposed = true;
    _reread?.cancel();
    _factory.removeListener(_itemsChanged);
    super.dispose();
  }

  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }
}

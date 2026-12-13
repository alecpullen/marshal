import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import '../client/host.dart';
import '../client/transport.dart';
import 'expected_checks.dart';
import 'factory_change.dart';
import 'fleet_store.dart' show describeFailure;
import 'merge_target.dart';
import 'model_choices.dart';
import 'plan_progress.dart';
import 'work_item_model.dart' show commandOutcomeOf;

/// Every factory work item the app knows, per host (F6 decision 14).
///
/// It is the one reader of the item list and the only poller: a screen
/// projects from here and never fetches an item of its own. The bridge has no
/// stream for items, so the store polls — every five seconds while any item is
/// live, every minute otherwise (F6 plan 1) — and reads the item again after a
/// command answered or a version conflict.
///
/// A failed read keeps the items it has and says why: a host being away is not
/// a claim that its work items are gone.
class FactoryStore extends ChangeNotifier {
  FactoryStore(
    this._hosts, {
    this.activePoll = const Duration(seconds: 5),
    this.idlePoll = const Duration(seconds: 60),
    DateTime Function()? now,
    Future<void> Function(Duration)? wait,
  }) : _now = now ?? DateTime.now,
       _wait = wait ?? ((duration) => Future<void>.delayed(duration)) {
    _hosts.addListener(_hostsChanged);
    _hostsChanged();
  }

  final HostRegistry _hosts;

  /// How often the list is read while an item is live.
  final Duration activePoll;

  /// How often it is read when every item has finished.
  final Duration idlePoll;

  final DateTime Function() _now;
  final Future<void> Function(Duration) _wait;

  /// The deadline of the one pending recovery tick, or null when none is
  /// armed. A refresh recomputes it from the read it just finished, so a host
  /// discovered with live work replaces an idle deadline that was armed when
  /// there were no hosts at all.
  DateTime? _nextPollAt;

  /// Invalidates a wake-up left over from a stopped or restarted store.
  int _pollEpoch = 0;
  final _items = <String, List<FactoryItem>>{};
  // The derived status of each item, per host (legibility spec D1). It is read
  // beside the items and never merged into them: a status is what the bridge
  // derived at that read, not part of the journal record, and a host whose
  // statuses could not be read keeps the ones it had while its items stay
  // readable.
  final _statuses = <String, Map<String, FactoryItemStatus>>{};
  // How the factory's own machinery is doing, per host (legibility spec D8):
  // the scheduler, the forge's pause, the items that cannot be read, and any
  // new build waiting to load. It is read beside the statuses and kept the same
  // way: a failed read leaves what was last served, and a bridge too old to
  // answer says nothing rather than claiming a healthy factory.
  final _health = <String, FactoryHealth>{};
  final _failure = <String, String>{};
  final _loaded = <String>{};
  final _lastRead = <String, DateTime>{};
  final _conflicts = <String, String>{};
  // What a command that changed nothing left on its card, per host and item,
  // with the item version it was recorded at (factory-legibility D5). A newer
  // version clears it: the line is about that answer, not about the item for
  // ever.
  final _outcomes = <String, ({int version, String text})>{};
  final _generations = <String, int>{};
  Timer? _timer;
  bool _reading = false;

  /// What the bridge last said about each implementer's committed plan tasks,
  /// by host and item, with the item version and the time it was read at.
  final _progress =
      <String, ({int version, DateTime at, FactoryWorkerProgress? read})>{};
  bool _progressing = false;
  bool _progressAgain = false;

  /// How long an implementing item's commit count is trusted before it is read
  /// again: the item's version does not move while one turn commits task after
  /// task, so the count would otherwise freeze at the first read.
  static const _progressStale = Duration(seconds: 15);

  /// Whether [start] has been called: a host that appears after it is read at
  /// once, rather than at the next poll.
  bool _started = false;

  /// Whether a read was asked for while one was running. It runs again when
  /// that one ends, so a host that appeared mid-read is not left for a poll.
  bool _again = false;
  bool _disposed = false;
  int _requests = 0;

  /// The hosts the app reaches, in discovery order.
  List<String> get hosts =>
      List.unmodifiable([for (final owner in _hosts.hosts) owner.name]);

  /// The items every host reported, or one host's, or one project's.
  ///
  /// The bridge's order is kept: it is the order the factory screen sorts, and
  /// a second sort here could disagree with it.
  List<FactoryItem> items({String? host, String? projectRoot}) {
    final all = [
      for (final name in (host != null ? [host] : hosts)) ...?_items[name],
    ];
    if (projectRoot == null) return List.unmodifiable(all);
    return List.unmodifiable([
      for (final item in all)
        if (item.projectRoot == projectRoot) item,
    ]);
  }

  /// One item, or null when no host has it.
  FactoryItem? byId(String host, String id) {
    for (final item in _items[host] ?? const <FactoryItem>[]) {
      if (item.id == id) return item;
    }
    return null;
  }

  /// What [host]'s bridge derived about one item, or null when it said nothing
  /// (legibility spec D1): an older bridge, a host that has not answered yet, or
  /// a statuses read that failed while the item itself stayed readable.
  FactoryItemStatus? statusOf(String host, String id) => _statuses[host]?[id];

  /// How [host]'s factory itself is doing, or null when its bridge said nothing
  /// (legibility spec D8): an older bridge, a host that has not answered yet, or
  /// a health read that failed while the host stayed readable. A null health is
  /// "nothing to report", never "healthy", so the Floor draws no block for it.
  FactoryHealth? healthOf(String host) => _health[host];

  /// Whether a daemon update holds [id]'s next step on [host]: the bridge has
  /// recorded the step and its drain admits no new one until the daemon is
  /// replaced. Such an item is waiting, not running. False when the bridge said
  /// nothing, which an older one never does.
  bool isHeld(String host, String id) =>
      statusOf(host, id)?.held?.reason == 'daemon_update';

  /// Every item [host]s hold, as the (host, id) pairs the models read.
  Set<(String, String)> get heldItems => {
    for (final host in hosts)
      for (final entry in (_statuses[host] ?? const {}).entries)
        if (isHeld(host, entry.key)) (host, entry.key),
  };

  /// Every check this project's recorded work has observed, newest first and
  /// deduped by (kind, name, appID): the evidence an editor may suggest.
  ///
  /// The greatest [FactoryCheck.observedAt] of a check wins; two stamped alike
  /// are equal, and the first one the bridge's order offers is kept, so the
  /// answer is stable rather than whichever the map happened to see last.
  ///
  /// The source is the items this store already holds — read when a host was
  /// polled — so it makes no request, asks no forge and changes nothing. An
  /// editor offers what it returns as recorded evidence only: a check that
  /// appeared once is not a statement of what the forge requires, and a
  /// project with no recorded work yields an empty list rather than a guess.
  List<ObservedCheck> observedChecks({
    required String projectRoot,
    String repoID = '',
  }) {
    final newest = <ExpectedCheck, ObservedCheck>{};
    for (final item in items(projectRoot: projectRoot)) {
      if (repoID.isNotEmpty && item.repoID != repoID) continue;
      for (final round in item.rounds) {
        final ci = round.ci;
        if (ci == null) continue;
        for (final check in ci.checks) {
          final observed = ObservedCheck(
            check: ExpectedCheck.of(check.key),
            observedAt: check.observedAt,
            revision: round.number,
          );
          final held = newest[observed.check];
          // The bridge stamps UTC, so an RFC3339 string sorts as text and the
          // latest observation of a check is the greatest one; an equal stamp
          // keeps the first seen, which is the bridge's own order.
          if (held == null ||
              held.observedAt.compareTo(observed.observedAt) < 0) {
            newest[observed.check] = observed;
          }
        }
      }
    }
    final all = newest.values.toList()
      ..sort((a, b) {
        final byTime = b.observedAt.compareTo(a.observedAt);
        if (byTime != 0) return byTime;
        final byName = a.check.name.compareTo(b.check.name);
        if (byName != 0) return byName;
        return a.check.appID.compareTo(b.check.appID);
      });
    return List.unmodifiable(all);
  }

  /// Every agent that is a worker of any item, ever (F6 decision 13).
  ///
  /// A historical worker counts: an agent that implemented one item and was
  /// started again by hand is still the factory's, and listing it twice would
  /// make one agent look like two.
  Set<String> get workerAgentIds {
    final ids = <String>{};
    for (final item in items()) {
      for (final worker in item.workers) {
        if (worker.agentID.isNotEmpty) ids.add(worker.agentID);
      }
    }
    return ids;
  }

  /// Whether [host]'s list has been read at least once.
  bool loaded(String host) => _loaded.contains(host);

  /// Why [host]'s last read failed, in the bridge's words, or null.
  String? failure(String host) => _failure[host];

  /// When [host] last answered, or null when it never has.
  ///
  /// Only a read that worked moves it: a failure keeps the time of the last
  /// one that did, because that is what makes "3m old" true.
  DateTime? lastReadAt(String host) => _lastRead[host];

  /// Whether any item is still working: the store polls faster while one is.
  bool get hasActiveItems => items().any(isActiveItem);

  /// Why [id] on [host] could not be commanded, when it conflicted: the item
  /// changed underneath, so what was on screen is no longer what is there.
  String? conflictOf(String host, String id) => _conflicts[_key(host, id)];

  /// What a command that changed nothing left on [id]'s card, or null when
  /// the item moved or the line has been cleared (factory-legibility D5).
  String? outcomeOf(String host, String id) => _outcomes[_key(host, id)]?.text;

  /// Forgets a conflict once the person has seen it.
  void clearConflict(String host, String id) {
    if (_conflicts.remove(_key(host, id)) == null) return;
    notifyListeners();
  }

  /// Starts polling. It is idempotent, and the first read happens at once so a
  /// screen is not blank for a poll interval. A start while a read is still in
  /// flight (a restart after a stop) asks that read to make one fresh pass,
  /// rather than arming a second poller beside it.
  void start() {
    if (_disposed || _started) return;
    _started = true;
    if (_reading) {
      _again = true;
      return;
    }
    _schedule(Duration.zero);
  }

  /// Stops polling. A read in flight finishes and is kept, but the tick it
  /// was going to arm is discarded: the store cannot restart itself from an
  /// answer to a world where it was already stopped.
  void stop() {
    _started = false;
    _again = false;
    _pollEpoch++;
    _nextPollAt = null;
    _timer?.cancel();
    _timer = null;
  }

  /// Reads [host]'s items now, or every host's when [host] is null.
  Future<void> refresh([String? host]) async {
    if (_disposed) return;
    if (_reading) {
      _again = true;
      return;
    }
    _reading = true;
    try {
      var names = host != null ? [host] : hosts;
      do {
        _again = false;
        await _read(names);
        names = hosts;
      } while (_again && !_disposed);
    } finally {
      _reading = false;
    }
    if (_disposed) return;
    notifyListeners();
    unawaited(_readProgress());
    // The tick is armed from the read that just finished, not from the one
    // that armed this call: a host discovered while there were no items must
    // pull the deadline in from idle to active now, not a minute later.
    if (_started) _schedule(hasActiveItems ? activePoll : idlePoll);
  }

  /// What the bridge last said about how many of [id]'s plan tasks its
  /// implementer has committed, or null when it has not been asked, could not
  /// say, or the item has no implementer to ask about.
  FactoryWorkerProgress? progressOf(String host, String id) =>
      _progress[_key(host, id)]?.read;

  /// Whether [item] has plan-task progress worth reading: it is under way, has
  /// an implementer, and its plan names tasks to count.
  bool _wantsProgress(FactoryItem item) {
    if (item.state == 'closed' || item.state == 'stopped') return false;
    if (item.state == 'draft' || item.state == 'queued') return false;
    if (!item.workers.any((w) => w.role == 'implementer')) return false;
    return planTaskNumbers(planOf(item)).isNotEmpty;
  }

  /// Reads each wanted item's progress once, one request at a time, for the
  /// items whose version moved or whose reading has gone stale. A read that
  /// fails is kept as unknown, never as zero.
  Future<void> _readProgress() async {
    if (_progressing) {
      _progressAgain = true;
      return;
    }
    _progressing = true;
    var changed = false;
    try {
      do {
        _progressAgain = false;
        for (final name in hosts) {
          final owner = _ownerOf(name);
          if (owner == null) continue;
          for (final item in List.of(_items[name] ?? const <FactoryItem>[])) {
            if (_disposed) return;
            if (!_wantsProgress(item)) continue;
            final key = _key(name, item.id);
            final held = _progress[key];
            final live =
                item.state == 'implementing' || item.state == 'repairing';
            if (held != null &&
                held.version == item.version &&
                !(live && _now().difference(held.at) >= _progressStale)) {
              continue;
            }
            FactoryWorkerProgress? read;
            try {
              read = await owner.client.factoryWorkerProgress(item.id);
            } catch (_) {
              read = null;
            }
            if (_disposed) return;
            if (held?.read?.known != read?.known ||
                !listEquals(held?.read?.tasksDone, read?.tasksDone)) {
              changed = true;
            }
            _progress[key] = (version: item.version, at: _now(), read: read);
          }
        }
      } while (_progressAgain && !_disposed);
    } finally {
      _progressing = false;
    }
    if (changed && !_disposed) notifyListeners();
  }

  /// Reads each of [names] once, keeping what answered and why the rest did
  /// not.
  ///
  /// Each host's items go up as soon as they answer, before its statuses are
  /// asked for. The items are what the screens draw; a status is derived beside
  /// them and costs the bridge a git read per item, so a queue must not hold
  /// the list back behind it.
  Future<void> _read(List<String> names) async {
    for (final name in names) {
      final owner = _ownerOf(name);
      if (owner == null) continue;
      final generation = (_generations[name] ?? 0) + 1;
      _generations[name] = generation;
      try {
        final items = await owner.client.factoryItems();
        if (_disposed || _generations[name] != generation) continue;
        _items[name] = List.unmodifiable(items);
        // A newer version has moved past whatever a command answered, so the
        // line it left describes an answer that no longer applies
        // (factory-legibility D5).
        for (final item in items) {
          final key = _key(name, item.id);
          final held = _outcomes[key];
          if (held != null && item.version > held.version) {
            _outcomes.remove(key);
          }
        }
        _loaded.add(name);
        _lastRead[name] = _now();
        _failure.remove(name);
      } catch (error) {
        if (_disposed || _generations[name] != generation) continue;
        _failure[name] = describeFailure(error);
        continue;
      }
      notifyListeners();
      // The statuses are a second read of the same host, and they are not what
      // makes the items readable: a bridge that fails only this one leaves the
      // items and the statuses it already served in place, and never marks the
      // host failed for it.
      try {
        final statuses = await owner.client.factoryStatuses();
        if (_disposed || _generations[name] != generation) continue;
        _statuses[name] = statuses;
      } catch (_) {
        // Kept as it was: an outage says nothing about what was last derived.
      }
      // Health is a third read of the same host and is kept the same way: an
      // older bridge answers null (nothing to say, not "healthy"), and a failed
      // read leaves what was last served rather than clearing the rows.
      try {
        final health = await owner.client.factoryHealth();
        if (_disposed || _generations[name] != generation) continue;
        if (health == null) {
          _health.remove(name);
        } else {
          _health[name] = health;
        }
      } catch (_) {
        // Kept as it was: a health read that failed says nothing new.
      }
    }
  }

  /// Sends one command for [host]'s item and keeps what it answered.
  ///
  /// The command names the version on screen as its expected version and a
  /// fresh request id, so the bridge refuses a decision made against an item
  /// that has moved. Every refusal reads the item again at once, so each
  /// surface shows the item as it is and not the card the person pressed on.
  /// A conflict — 409 — is then said in words: what changed when the item moved
  /// on ([changeWords]), or the bridge's own reason when it did not, because
  /// nothing about the item is different and only the reason tells the person
  /// what to do. The caller keeps the action it offered, and the person can
  /// decide again on what is there now. Any other refusal is thrown for the
  /// screen to say in its own words, after the same re-read.
  ///
  /// [rethrowConflict] makes a 409 the caller's answer rather than the store's
  /// record: the item is still read again, and then those words are thrown. An
  /// acceptance is answered that way, because a person deciding again on it
  /// needs the bridge's own words, not [conflictWords] (design C5).
  Future<FactoryItem> command(
    String host,
    String id,
    FactoryCommand command, {
    bool rethrowConflict = false,
  }) async {
    final owner = _ownerOf(host);
    if (owner == null) throw StateError('no host named $host');
    final current = byId(host, id);
    final request = FactoryCommand.fromJson({
      ...command.toJson(),
      'requestId': _requestID(),
      'expectedVersion': current?.version ?? command.expectedVersion,
    });
    _conflicts.remove(_key(host, id));
    try {
      final item = await owner.client.factoryCommand(id, request);
      // What the command answered is compared with what was on screen: a
      // command the bridge took but that left the decision as it was says so
      // on its card (factory-legibility D5).
      final outcome = current == null ? null : commandOutcomeOf(current, item);
      if (outcome == null) {
        _outcomes.remove(_key(host, id));
      } else {
        _outcomes[_key(host, id)] = (version: item.version, text: outcome);
      }
      _apply(host, item);
      // A merge answers with the item still ready and its batch under way: the
      // item closes a moment later, and a minute is too long to show it ready.
      if (_started && isActiveItem(item)) _schedule(activePoll);
      notifyListeners();
      return item;
    } on BridgeFailure catch (failure) {
      if (failure is Unauthorized) rethrow;
      // The refusal is the answer to what was on screen, so what is on screen
      // is read again before anything is said: a read that fails changes
      // nothing, and the person still hears the refusal.
      FactoryItem? item;
      try {
        item = await owner.client.factoryItem(id);
        _apply(host, item);
      } catch (_) {
        item = null;
      }
      if (failure.status != 409) {
        if (item != null) notifyListeners();
        rethrow;
      }
      final words = item == null
          ? conflictWords
          : _refusalWords(failure, current, item, request.expectedVersion);
      if (item != null) notifyListeners();
      if (rethrowConflict) throw BridgeFailure(failure.status, words);
      _conflicts[_key(host, id)] = words;
      notifyListeners();
      return item ??
          current ??
          (throw BridgeFailure(failure.status, describeFailure(failure)));
    }
  }

  /// What a 409 says. When the item's version moved past the one the command
  /// was made against, what changed on it; when it did not, nothing changed and
  /// the bridge's reason is the whole answer.
  ///
  /// A moved item whose change cannot be named says the bridge's reason when
  /// the refusal was a rule's (an acceptance the findings forbid), and the
  /// general words when it was only the stale version, whose reason is a pair
  /// of version numbers.
  static String _refusalWords(
    BridgeFailure failure,
    FactoryItem? before,
    FactoryItem after,
    int expectedVersion,
  ) {
    final reason = refusalReason(failure);
    final stale = _isStale(failure);
    if (after.version != expectedVersion) {
      final changed = changeWords(before, after);
      if (changed != null) return changed;
      return stale || reason.isEmpty ? conflictWords : reason;
    }
    return reason.isEmpty ? conflictWords : reason;
  }

  /// Whether the bridge's 409 was only the command's version being behind.
  static bool _isStale(BridgeFailure failure) {
    try {
      final decoded = jsonDecode(failure.message);
      return decoded is Map<String, dynamic> && decoded['stale'] == true;
    } catch (_) {
      return false;
    }
  }

  /// The reason a bridge's 409 gave: its `reason` field, else its `error`
  /// text without the sentinel's own words, else ''.
  static String refusalReason(BridgeFailure failure) {
    try {
      final decoded = jsonDecode(failure.message);
      if (decoded is Map<String, dynamic>) {
        final reason = decoded['reason'];
        if (reason is String && reason.trim().isNotEmpty) {
          return _sentence(reason.trim());
        }
        final error = decoded['error'];
        if (error is String) {
          final text = error.trim().replaceFirst(_sentinel, '');
          if (text.isNotEmpty && text != 'conflict') return _sentence(text);
        }
      }
    } catch (_) {
      // Not JSON: the body is the words, if it has any.
      final text = failure.message.trim().replaceFirst(_sentinel, '');
      if (text.isNotEmpty && text != 'conflict') return _sentence(text);
    }
    return '';
  }

  static final _sentinel = RegExp(r'^factory conflict:?\s*');

  /// [text] as a sentence: capitalised, and ended.
  static String _sentence(String text) {
    final first = text[0].toUpperCase() + text.substring(1);
    return first.endsWith('.') ? first : '$first.';
  }

  /// Creates a work item from a handoff review and keeps it (F6 decision 8).
  ///
  /// The draft is the sheet's own: this store only posts it and folds the
  /// item it made into the list, so the work item's thread opens from the
  /// same data every other item comes from.
  Future<FactoryItem> create(String host, FactoryCreate draft) async {
    final owner = _ownerOf(host);
    if (owner == null) throw StateError('no host named $host');
    final item = await owner.client.createFactoryItem(draft);
    _apply(host, item);
    notifyListeners();
    return item;
  }

  /// Creates a work item from a reviewed capture and keeps it: the bridge's
  /// frozen plan, specification and verified files are what the draft is built
  /// from, so the evidence the person reviewed is the evidence the item runs
  /// on.
  ///
  /// It posts through the planning thread's own handoff route — the thread is
  /// the capture's, so the bridge checks the selection against the worktree it
  /// was taken from — and answers the item the bridge made, including the item
  /// a replayed request already made. Folding it into the list exactly as
  /// [create] does is what lets the work item's thread open from the same data
  /// every other item comes from.
  Future<FactoryItem> handoff(
    String host,
    String agentID,
    String snapshotID,
    FactoryCreate draft,
  ) async {
    final owner = _ownerOf(host);
    if (owner == null) throw StateError('no host named $host');
    final item = await owner.client.handOffPlan(agentID, snapshotID, draft);
    _apply(host, item);
    notifyListeners();
    return item;
  }

  // The commands a screen sends (F6 decision 5). Each names what the person
  // decided, never a wire payload: `ui/` reads `model/` and never touches
  // `client/` (F1's boundary), and a command is built here where the wire is.

  /// Approves a draft and starts it.
  Future<FactoryItem> approve(String host, String id) =>
      command(host, id, _command({'kind': 'approve'}));

  /// Answers the decision the item is blocked on.
  Future<FactoryItem> answerDecision(
    String host,
    String id, {
    required String decisionID,
    required String answer,
  }) => command(
    host,
    id,
    _command({'kind': 'answer', 'decisionId': decisionID, 'answer': answer}),
  );

  /// Retries the failure the item is blocked on: the decision that recorded
  /// it, more rounds allowed, and optionally another `{model, thinking}` for
  /// the implementer alone.
  ///
  /// A retry answers a known failure, so it names the item's decision and the
  /// bridge continues from it. An item with no decision has no failure to
  /// retry — [reconcile] is the command for an unknown outcome (decision 7) —
  /// and nothing is sent.
  Future<FactoryItem> retry(
    String host,
    String id, {
    required String reason,
    required int rounds,
    RouteSpec? implementerRoute,
  }) {
    final decision = byId(host, id)?.decision;
    if (decision == null) {
      throw StateError('the item holds no decision to retry');
    }
    final route = implementerRoute ?? const RouteSpec();
    return command(
      host,
      id,
      _command({
        'kind': 'retry',
        'decisionId': decision.id,
        'reason': reason,
        'additionalRounds': rounds,
        if (!route.isEmpty) 'implementerRouting': route.toJson(),
      }),
    );
  }

  /// Re-points the named model routes on every in-flight item of [host]
  /// (factory-model-routes): one durable write per item, and one outcome per
  /// item, so a refused item is retried on its own rather than with the rest.
  ///
  /// It is not a command on an item: the answer is the whole operation's, so
  /// the floor is read again afterwards rather than folded from one item. A
  /// turn already running keeps the route it started with, and a question
  /// waiting for a person still waits, which is the bridge's rule and not this
  /// store's to enforce.
  Future<FactoryRouteChangeResult> changeRoutes(
    String host,
    FactoryRouteChangeRequest request,
  ) async {
    final owner = _ownerOf(host);
    if (owner == null) throw StateError('no host named $host');
    final result = await owner.client.factoryRoutes(request);
    await refresh(host);
    return result;
  }

  /// Halts [host]'s factory with the person's reason (factory-pause): no new
  /// step is prepared into dispatch, work already in flight settles normally,
  /// and only a person resumes it.
  ///
  /// The bridge's answer is the state, so nothing here is set optimistically: a
  /// local flag would contradict the floor's own read the moment the two
  /// disagreed.
  Future<void> pause(String host, {String reason = '', String by = ''}) async {
    final owner = _ownerOf(host);
    if (owner == null) throw StateError('no host named $host');
    await owner.client.pauseFactory(reason: reason, by: by);
    await refresh(host);
  }

  /// Ends [host]'s pause, with the person's reason when they gave one.
  Future<void> resume(String host, {String reason = ''}) async {
    final owner = _ownerOf(host);
    if (owner == null) throw StateError('no host named $host');
    await owner.client.resumeFactory(reason: reason);
    await refresh(host);
  }

  /// Re-points the models of the roles the person named on every work item of
  /// [host] that is already in flight, and answers what happened in words a
  /// screen reads (factory-model-routes).
  ///
  /// It is [changeRoutes] with the wire types taken out: `ui/` reads `model/`
  /// and never `client/` (F1's boundary), so a screen names roles and routes
  /// and this builds the request. Only the roles given change — an absent role
  /// keeps the route the item's approval holds — which is why the caller sends
  /// the roles that moved rather than all three.
  Future<RouteChangeReport> repointRoutes(
    String host, {
    required Map<RouteRole, RouteSpec> roles,
    String reason = '',
    String? projectRoot,
  }) async {
    final result = await changeRoutes(
      host,
      FactoryRouteChangeRequest(
        requestID: _requestID(),
        routes: FactoryRouteSet(
          implementer: roles[RouteRole.implementer]?.toJson(),
          reviewer: roles[RouteRole.reviewer]?.toJson(),
          followUpReviewer: roles[RouteRole.followUpReviewer]?.toJson(),
        ),
        projectRoot: projectRoot,
        reason: reason.trim().isEmpty ? null : reason.trim(),
      ),
    );
    return RouteChangeReport.of(result);
  }

  /// Accepts the known findings the item stopped on (design C4, C5): it
  /// answers the decision it stopped on and marks the reviewed head ready.
  ///
  /// The bridge decides whether the acceptance is allowed — the newest round
  /// reviewed under the current approval, no blocking finding, checks passed —
  /// so a refusal is its answer to the person. Its reason is thrown rather than
  /// recorded as [conflictWords], because the card explains the bridge's rule.
  Future<FactoryItem> accept(
    String host,
    String id,
    String decisionId,
    String reason,
  ) => command(
    host,
    id,
    _command({'kind': 'accept', 'decisionId': decisionId, 'reason': reason}),
    rethrowConflict: true,
  );

  /// Adopts the head the item's pull request stands on now, as the person's own
  /// work (web/bridge/factory_adopt_head.go): the ownership conflict a hand
  /// rebase leaves, where the forge reports a head the journal did not record.
  ///
  /// It answers the conflict decision the item is stopped on, with the reason
  /// the journal keeps beside the head it replaces. The bridge re-reads the
  /// pull request from the forge and refuses the adoption unless the decision,
  /// the pull request and the open head all still agree, so a refusal is its
  /// answer to the person: it is thrown rather than recorded as
  /// [conflictWords], because the sheet explains the bridge's rule and keeps
  /// the reason to send again.
  Future<FactoryItem> adoptHead(
    String host,
    String id,
    String decisionId,
    String reason,
  ) => command(
    host,
    id,
    _command({
      'kind': 'adopt_head',
      'decisionId': decisionId,
      'reason': reason,
    }),
    rethrowConflict: true,
  );

  /// Says what the continued run does once its delivery pull request merged
  /// (web/bridge/factory_controller.go): finish here, keep going in a new pull
  /// request, or hand over to a new item, with the person's brief for the
  /// round or the new item when there is one.
  ///
  /// It answers the delivery decision the item is stopped on. The bridge
  /// refuses a choice the item's state cannot take, so a refusal is its
  /// answer to the person: it is thrown rather than recorded as
  /// [conflictWords], because the card and the sheet show the bridge's own
  /// words and keep the brief to send again.
  Future<FactoryItem> deliveryChoice(
    String host,
    String id,
    String decisionId,
    String choice, {
    String brief = '',
  }) => command(
    host,
    id,
    _command({
      'kind': 'delivery_choice',
      'decisionId': decisionId,
      'delivery': {'choice': choice, if (brief.isNotEmpty) 'brief': brief},
    }),
    rethrowConflict: true,
  );

  /// Reconciles an item whose outcome is not known: the bridge reads what
  /// actually happened rather than trusting what was recorded.
  ///
  /// [stoppedWorker] attests that the worker is no longer running. The bridge
  /// accepts that attestation only when the reason names that worker, so the
  /// reason is built here from the id the person confirmed.
  Future<FactoryItem> reconcile(
    String host,
    String id, {
    String? stoppedWorker,
  }) {
    final worker = stoppedWorker?.trim() ?? '';
    return command(
      host,
      id,
      _command({
        'kind': 'recover',
        'reason': worker.isEmpty
            ? 'Continue'
            : 'The worker $worker has stopped',
        if (worker.isNotEmpty) 'confirmPreviousWorkerStopped': true,
      }),
    );
  }

  /// Proposes a plan revision against the approved one (F6 plan 1, task 5).
  ///
  /// The candidate is named by its exact bytes and the revision and hash it
  /// was written against, so a proposal made against a plan that has moved is
  /// refused instead of silently rebasing.
  Future<FactoryItem> proposeRevision(
    String host,
    String id, {
    required String plan,
    required String spec,
    required int baseRevision,
    required String baseHash,
    bool autoAssess = true,
  }) => command(
    host,
    id,
    _command({
      'kind': 'revision_propose',
      'revision': {
        'plan': plan,
        'spec': spec,
        'baseRevision': baseRevision,
        'baseHash': baseHash,
        'autoAssess': autoAssess,
      },
    }),
  );

  /// Says the work counts as done.
  Future<FactoryItem> complete(String host, String id) =>
      command(host, id, _command({'kind': 'complete'}));

  /// Reopens a completed item. The records that called it done stay.
  Future<FactoryItem> reopen(String host, String id) =>
      command(host, id, _command({'kind': 'reopen'}));

  /// Stops the work, keeping what it produced. It is destructive and the
  /// screen confirms it first. It is not [stop], which stops the poller.
  Future<FactoryItem> stopItem(String host, String id, {String reason = ''}) =>
      command(host, id, _command({'kind': 'stop', 'reason': reason}));

  /// Drops one of the item's needs (queue spec §4.1): how a `need_failed`
  /// decision is resolved, so the dependent stops waiting for an item that
  /// failed. The need is named in the queue payload, which is where the
  /// bridge's `drop_need` reads it. Nothing else about the item changes: it is
  /// not started, stopped or re-approved here.
  Future<FactoryItem> dropNeed(String host, String id, String needID) =>
      command(
        host,
        id,
        _command({
          'kind': 'drop_need',
          'queue': {'itemId': needID},
        }),
      );

  /// Merges the reviewed pull request and completes the item.
  ///
  /// The reviewed identity is the item's own record of the pull request the
  /// person was shown — the node id, the reviewed head and the base it lands
  /// on — never a value the surface assembled (F6 decision 5). The bridge
  /// refuses a blank node id (400) and a merge that leaves the item's active
  /// run undecided (409), so both are resolved here: [mergeTargetOf] finds the
  /// identity and [runActiveOfItem] decides whether a run choice must be named.
  Future<FactoryItem> mergeAndComplete(
    String host,
    String id, {
    String strategy = 'squash',
  }) {
    final item = byId(host, id);
    final target = item == null ? null : mergeTargetOf(item);
    if (target == null) throw StateError(noMergeTargetNote);
    return command(
      host,
      id,
      _command({
        'kind': 'merge_and_complete',
        'completion': {
          'prs': [
            {
              'repoId': target.repoID,
              'number': target.number,
              'nodeId': target.nodeID,
              'headSha': target.headSHA,
              'baseRef': target.baseRef,
            },
          ],
          'strategy': strategy,
          'completeAfter': true,
          if (runActiveOfItem(item!)) 'runChoice': mergeRunChoice,
        },
      }),
    );
  }

  /// One command with every field the wire requires, so a screen names only
  /// what it decided. The request id and the expected version are the store's
  /// (see [command]).
  static FactoryCommand _command(Map<String, Object?> fields) =>
      FactoryCommand.fromJson({
        'requestId': '',
        'kind': '',
        'decisionId': '',
        'answer': '',
        'reason': '',
        'expectedVersion': 0,
        'additionalRounds': 0,
        'replacement': null,
        'implementerRouting': null,
        'reviewerRouting': null,
        'confirmPreviousWorkerStopped': false,
        ...fields,
      });

  /// What a version conflict says (F6 plan 1): not an error the person made.
  static const conflictWords = 'This changed while you were deciding';

  /// Reads one item again, for the screen that opened it: the list route is
  /// small, and the drill-in needs the whole item.
  Future<FactoryItem> read(String host, String id) async {
    final owner = _ownerOf(host);
    if (owner == null) throw StateError('no host named $host');
    final item = await owner.client.factoryItem(id);
    _apply(host, item);
    notifyListeners();
    return item;
  }

  /// Puts [item] in [host]'s list, replacing the copy it supersedes or adding
  /// it when the list has not seen it.
  void _apply(String host, FactoryItem item) {
    final held = _items[host] ?? const <FactoryItem>[];
    final at = held.indexWhere((each) => each.id == item.id);
    final next = at < 0
        ? [...held, item]
        : [for (var i = 0; i < held.length; i++) i == at ? item : held[i]];
    _items[host] = List.unmodifiable(next);
    _loaded.add(host);
    _lastRead[host] = _now();
    _failure.remove(host);
  }

  /// Arms the next recovery poll unless an earlier deadline is already pending.
  ///
  /// The deadline is computed from the read that armed this call, so work
  /// discovered after an idle tick pulls the next tick in at once. A wake-up
  /// that outlives a stop or restart carries an old epoch and is ignored.
  void _schedule(Duration delay) {
    if (_disposed || !_started) return;
    final next = _now().add(delay);
    final pending = _nextPollAt;
    if (pending != null && !next.isBefore(pending)) return;
    _nextPollAt = next;
    final epoch = _pollEpoch;
    unawaited(_wait(delay).then((_) {
      if (_disposed || epoch != _pollEpoch) return;
      if (_nextPollAt != next) return;
      _nextPollAt = null;
      unawaited(refresh());
    }));
  }

  String _requestID() =>
      'app-factory-${_now().microsecondsSinceEpoch}-${_requests++}';

  static String _key(String host, String id) => '$host|$id';

  Host? _ownerOf(String host) {
    for (final owner in _hosts.hosts) {
      if (owner.name == host) return owner;
    }
    return null;
  }

  /// The registry changed: every host it lists has an item list, and a host it
  /// has forgotten takes its list with it (spec D9).
  void _hostsChanged() {
    if (_disposed) return;
    final listed = {for (final owner in _hosts.hosts) owner.name};
    var dropped = false;
    for (final name in _items.keys.toList(growable: false)) {
      if (listed.contains(name)) continue;
      _items.remove(name);
      // What described that list describes nothing now: a host that is added
      // again is read afresh rather than opening on the list this one left.
      // Dropping the generation also discards a read still in flight.
      _loaded.remove(name);
      _lastRead.remove(name);
      _failure.remove(name);
      _generations.remove(name);
      _conflicts.removeWhere((key, _) => key.startsWith('$name|'));
      // A line a command left describes one host's item, so a host that is
      // added again must not open on it.
      _outcomes.removeWhere((key, _) => key.startsWith('$name|'));
      // A status describes one item of one host, so a host that is added again
      // must not open on what the host it replaced derived: an id that repeats
      // — the same repository, the same worker — would otherwise draw another
      // host's cause and unpushed work until the next statuses read.
      _statuses.remove(name);
      // Health is per host too, and about that host's daemon: a host added
      // again must not open on the troubles the host it replaced reported.
      _health.remove(name);
      dropped = true;
    }
    var added = false;
    for (final owner in _hosts.hosts) {
      if (_items.containsKey(owner.name)) continue;
      _items[owner.name] = const [];
      added = true;
    }
    if (dropped) notifyListeners();
    // In a browser the hosts are discovered after the store starts, so the
    // first read finds none. Without this, a page showed no work item until the
    // next poll, up to a minute later, and a person looking for one saw
    // nothing.
    if (added && _started) unawaited(refresh());
  }

  @override
  void dispose() {
    _disposed = true;
    stop();
    _hosts.removeListener(_hostsChanged);
    super.dispose();
  }
}

/// One item a bulk model change refused, and why, in the bridge's own words
/// (factory-model-routes): each is retried on its own, so each is named.
@immutable
class RouteChangeRefusal {
  const RouteChangeRefusal({required this.itemID, required this.reason});

  final String itemID;

  /// What the bridge said, as a sentence; a refusal that carried no words
  /// still says it was refused rather than reading as an empty line.
  final String reason;
}

/// What one bulk model change did, as a screen reads it
/// (factory-model-routes): four counts and every item the bridge refused.
@immutable
class RouteChangeReport {
  const RouteChangeReport({
    required this.changed,
    required this.unchanged,
    required this.skipped,
    required this.refused,
    required this.refusals,
  });

  /// [report] as a screen reads it, taking each refusal's own words.
  factory RouteChangeReport.of(FactoryRouteChangeResult report) =>
      RouteChangeReport(
        changed: report.changed,
        unchanged: report.unchanged,
        skipped: report.skipped,
        refused: report.refused,
        refusals: List.unmodifiable([
          for (final change in report.results)
            if (change.outcome == 'refused')
              RouteChangeRefusal(
                itemID: change.itemID,
                reason: (change.error ?? '').trim().isEmpty
                    ? 'The bridge refused it'
                    : change.error!.trim(),
              ),
        ]),
      );

  final int changed;
  final int unchanged;
  final int skipped;
  final int refused;

  /// The items the bridge refused, with its reason for each.
  final List<RouteChangeRefusal> refusals;

  /// How many work items the change reached, changed or not.
  int get items => changed + unchanged + skipped + refused;
}

/// Whether an item is still doing something (web/ui/src/lib/studio/model.ts's
/// `isFactoryActive`): a draft, a ready review, a state waiting on a person
/// and a terminal one are not live, and every other state — including one this
/// build does not know — is, because a poller that stops on an unknown state
/// goes stale silently.
bool isActiveItem(FactoryItem item) => switch (item.state) {
  // A ready item whose merge is under way — or just completed and awaiting
  // closure — is read every few seconds until it closes, not once a minute.
  'ready' =>
    item.completion?.batch?.state == 'active' ||
        (item.completion?.batch?.state == 'complete' && item.pRs.isNotEmpty),
  'draft' || 'needs_input' || 'stopped' || 'closed' => false,
  _ => true,
};
